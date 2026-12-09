//go:build depot_native

package depotidentity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// This explicitly invoked test creates an isolated Docker network and two
// disposable containers. The only listening host port is random and loopback.
func TestNativeMemberReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	password := uuid.NewString()
	env := []string{"POSTGRES_PASSWORD=" + password}
	docker := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "docker %s: %s", args[0], strings.ReplaceAll(string(out), password, "[fixture]"))
		return strings.TrimSpace(string(out))
	}
	unique := "depot-proof-" + uuid.NewString()[:8]
	db, reader := unique+"-pg", unique+"-api"
	docker("", "network", "create", unique)
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", unique).Run() })
	docker("", "run", "--rm", "-d", "--network", unique, "--name", db, "-e", "POSTGRES_PASSWORD", "postgres:16-alpine")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", db).Run() })
	require.Eventually(t, func() bool {
		return exec.CommandContext(ctx, "docker", "exec", db, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").Run() == nil
	}, 45*time.Second, time.Second)

	fixtureSQL, err := os.ReadFile("testdata/member_tables.sql")
	require.NoError(t, err)
	guard, err := os.ReadFile("../addons/depot_member_guard.sql")
	require.NoError(t, err)
	docker(string(fixtureSQL)+"\n"+string(guard), "exec", "-i", db, "psql", "-v", "ON_ERROR_STOP=1", "-v", "password="+password, "-U", "postgres")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "native", Use: "sig", Algorithm: "RS256"}}})
	require.NoError(t, err)
	env = append(env, "PGRST_DB_URI=postgres://depot_fixture:"+password+"@"+db+":5432/postgres", "PGRST_JWT_SECRET="+string(jwks))
	args := []string{"run", "--rm", "-d", "--network", unique, "--name", reader, "-e", "PGRST_DB_URI", "-e", "PGRST_JWT_SECRET", "-e", "PGRST_DB_CONFIG=false", "-e", "PGRST_JWT_AUD=" + fixture.Audience(), "-e", "PGRST_DB_PRE_REQUEST=enclii_depot_guard.member_read"}
	native := "http://postgrest"
	dataClient := &http.Client{Timeout: 5 * time.Second}
	if runtime.GOOS == "linux" {
		dir := t.TempDir()
		args = append(args, "--user", strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()), "-v", dir+":"+MemberSocketDir, "-e", "PGRST_SERVER_UNIX_SOCKET="+MemberSocket, "-e", "PGRST_SERVER_UNIX_SOCKET_MODE=600")
		dataClient = socketClient(filepath.Join(dir, "postgrest.sock"))
	} else {
		// Docker Desktop runs in a VM; its Unix sockets are not host sockets.
		args = append(args, "-p", "127.0.0.1::3000")
	}
	docker("", append(args, "postgrest/postgrest:v12.2.3")...)

	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "25", reader).CombinedOutput()
			t.Log(strings.ReplaceAll(string(out), password, "[fixture]"))
		}
		_ = exec.Command("docker", "rm", "-f", reader).Run()
	})
	if runtime.GOOS != "linux" {
		port := strings.TrimPrefix(docker("", "port", reader, "3000/tcp"), "127.0.0.1:")
		native = "http://127.0.0.1:" + port
	}
	client := &http.Client{Timeout: 2 * time.Second}
	require.Eventually(t, func() bool {
		out, err := exec.CommandContext(ctx, "docker", "logs", reader).CombinedOutput()
		return err == nil && strings.Contains(string(out), "Schema cache loaded")
	}, 30*time.Second, 300*time.Millisecond)

	const sub = "613a50e7-c96b-4062-85b9-98177804b562"
	var authority atomic.Int32
	authority.Store(200)
	var bearer string
	janua := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/jwks.json":
			_, _ = w.Write(jwks)
		case "/api/v1/oauth/data-api/membership":
			if r.Header.Get("Authorization") != "Bearer "+bearer || r.URL.RawQuery != "" {
				w.WriteHeader(401)
				return
			}
			if status := int(authority.Load()); status != 200 {
				w.WriteHeader(status)
				return
			}
			_ = json.NewEncoder(w).Encode(membership{true, sub, fixture.TenantID, fixture.ClientID, fixture.Audience()})
		default:
			w.WriteHeader(404)
		}
	}))
	defer janua.Close()
	issued := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": janua.URL, "aud": fixture.Audience(), "sub": sub, "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "scope": "openid data-api", "type": "access", "role": "authenticated", "tenant_id": fixture.TenantID, "client_id": fixture.ClientID})
	issued.Header["kid"] = "native"
	bearer, err = issued.SignedString(key)
	require.NoError(t, err)
	keys := &keySet{url: janua.URL + "/.well-known/jwks.json", client: janua.Client()}
	m := &memberReader{issuer: janua.URL, client: janua.Client(), upstream: native, dataClient: dataClient, schemas: []string{"public"}}
	served := httptest.NewServer(handoff(fixture, janua.URL, keys, http.NotFoundHandler(), m))
	defer served.Close()
	request := func(method, path string, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, served.URL+path, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, want, resp.StatusCode, fmt.Sprintf("%s %s: %s", method, path, body))
		return string(body)
	}
	authority.Store(403)
	request("GET", "/member_rows", 403)
	authority.Store(200)
	require.JSONEq(t, `[{"label":"mine"}]`, request("GET", "/member_rows?select=label", 200))
	require.JSONEq(t, "[]", request("GET", "/no_policy", 200))
	for _, table := range []string{"unenforced", "unforced", "member_view", "no_permission"} {
		request("GET", "/"+table, 403)
	}
	request("GET", "/member_rows?select=member_view(label)", 400)
	request("GET", "/member_rows?select=computed_label", 403)
	request("POST", "/member_rows", 405)
	request("GET", "/rpc/change", 403)
	authority.Store(403)
	request("GET", "/member_rows", 403)
	authority.Store(503)
	request("GET", "/member_rows", 403)
}
