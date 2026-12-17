package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/provisioning"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

// Fixture data only: ids, names and hosts are placeholders, never the estate's.
const (
	cfeAccount        = "acct-fixture"
	cfePlatformTunnel = "00000000-0000-4000-8000-000000000001"
	cfeOtherTunnel    = "00000000-0000-4000-8000-000000000002"
	cfeAccessApp      = "00000000-0000-4000-8000-0000000000a1"
	cfeBucket         = "backups-fixture"
	cfeOriginIP       = "192.0.2.10"              // TEST-NET-1: must never reach a response
	cfeAPIToken       = "cf-api-token-fixture"    // pragma: allowlist secret -- test fixture, not a credential
	cfeAnalyticsToken = "analytics-token-fixture" // pragma: allowlist secret -- test fixture, not a credential
)

// cfeCloudflare is the Cloudflare REST and GraphQL API for one account.
type cfeCloudflare struct {
	mu          sync.Mutex
	refuse      map[string]int // path suffix -> status to answer with
	gets        []string
	managedOn   bool
	graphqlSeen []string
}

func (f *cfeCloudflare) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := r.URL.Path
		if r.Method == http.MethodPost && path == "/graphql" {
			f.graphql(w, r)
			return
		}
		require.Equal(t, http.MethodGet, r.Method, "the estate reads only read: %s %s", r.Method, path)
		f.gets = append(f.gets, path)
		for suffix, status := range f.refuse {
			if strings.HasSuffix(path, suffix) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`)
				return
			}
		}
		base := "/accounts/" + cfeAccount
		ok := func(result string) {
			_, _ = io.WriteString(w, `{"success":true,"errors":[],"messages":[],"result":`+result+`}`)
		}
		tunnel := func(id, name, status string, clients ...string) string {
			conns := []string{}
			for _, c := range clients {
				conns = append(conns, `{"colo_name":"AAA","client_id":"`+c+`","origin_ip":"`+cfeOriginIP+`"}`)
			}
			return `{"id":"` + id + `","name":"` + name + `","status":"` + status + `","created_at":"2026-01-01T00:00:00Z",
				"remote_config":true,"tun_type":"cfd_tunnel","connections":[` + strings.Join(conns, ",") + `]}`
		}
		switch path {
		case base + "/cfd_tunnel":
			require.Equal(t, "false", r.URL.Query().Get("is_deleted"))
			_, _ = io.WriteString(w, `{"success":true,"result":[`+
				tunnel(cfeOtherTunnel, "edge-b", "down")+","+
				tunnel(cfePlatformTunnel, "edge-a", "healthy", "client-1", "client-1", "client-2")+
				`],"result_info":{"page":1,"per_page":100,"count":2,"total_count":2}}`)
		case base + "/cfd_tunnel/" + cfePlatformTunnel:
			ok(tunnel(cfePlatformTunnel, "edge-a", "healthy", "client-1", "client-2"))
		case base + "/cfd_tunnel/" + cfeOtherTunnel:
			ok(tunnel(cfeOtherTunnel, "edge-b", "down"))
		case base + "/cfd_tunnel/" + cfePlatformTunnel + "/connections":
			conn := func(colo string, pending bool) string {
				p := "false"
				if pending {
					p = "true"
				}
				return `{"id":"conn-` + colo + `","colo_name":"` + colo + `","is_pending_reconnect":` + p +
					`,"opened_at":"2026-12-16T00:00:00Z","origin_ip":"` + cfeOriginIP + `","client_version":"2026.1.0"}`
			}
			ok(`[{"id":"client-1","arch":"linux_amd64","version":"2026.1.0","config_version":7,"run_at":"2026-12-15T00:00:00Z",
				"conns":[` + conn("AAA", false) + `,` + conn("BBB", false) + `]},
				{"id":"client-2","arch":"linux_arm64","version":"2026.1.0","config_version":6,
				"conns":[` + conn("AAA", false) + `,` + conn("CCC", true) + `]}]`)
		case base + "/cfd_tunnel/" + cfeOtherTunnel + "/connections":
			ok(`[]`)
		case base + "/cfd_tunnel/" + cfePlatformTunnel + "/configurations", base + "/cfd_tunnel/" + cfeOtherTunnel + "/configurations":
			ok(`{"tunnel_id":"` + cfePlatformTunnel + `","version":7,"source":"cloudflare","created_at":"2026-12-14T00:00:00Z",
				"config":{"ingress":[
					{"hostname":"App.example.test","service":"http://web.tenant-a.svc.cluster.local:8080"},
					{"hostname":"api.example.test","path":"/v1","service":"http://api.tenant-a.svc.cluster.local:80"},
					{"hostname":"legacy.example.test","service":"https://origin.example.test"},
					{"service":"http_status:404"}]}}`)
		case base + "/cfd_tunnel/00000000-0000-4000-8000-0000000000ff":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":1003,"message":"Tunnel not found"}]}`)
		case base + "/r2/buckets":
			_, _ = io.WriteString(w, `{"success":true,"result":{"buckets":[
				{"name":"`+cfeBucket+`","creation_date":"2026-01-01T00:00:00Z","location":"enam","storage_class":"Standard"},
				{"name":"assets-fixture","creation_date":"2026-02-01T00:00:00Z","location":"weur","storage_class":"Standard"}]},
				"result_info":{"cursor":""}}`)
		case base + "/r2/buckets/" + cfeBucket:
			ok(`{"name":"` + cfeBucket + `","creation_date":"2026-01-01T00:00:00Z","location":"enam","jurisdiction":"default","storage_class":"Standard"}`)
		case base + "/r2/buckets/" + cfeBucket + "/domains/managed":
			on := "false"
			if f.managedOn {
				on = "true"
			}
			ok(`{"bucketId":"b","domain":"pub-fixture.r2.dev","enabled":` + on + `}`)
		case base + "/r2/buckets/" + cfeBucket + "/domains/custom":
			ok(`{"domains":[{"domain":"files.example.test","enabled":true,"zoneName":"example.test","status":{"ownership":"active","ssl":"active"}}]}`)
		case base + "/r2/buckets/missing-fixture":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":10006,"message":"The specified bucket does not exist."}]}`)
		case base + "/access/apps":
			_, _ = io.WriteString(w, `{"success":true,"result":[
				{"id":"`+cfeAccessApp+`","name":"Ops console","type":"self_hosted","domain":"ops.example.test",
				 "destinations":[{"type":"public","uri":"ops.example.test"},{"type":"public","uri":"ops.example.test/admin"}],
				 "policies":[{"id":"p1","name":"staff","decision":"allow"}]},
				{"id":"00000000-0000-4000-8000-0000000000a2","name":"Assets","type":"self_hosted","domain":"assets.example.test"}],
				"result_info":{"page":1,"per_page":100,"count":2,"total_count":2}}`)
		case base + "/access/apps/" + cfeAccessApp:
			ok(`{"id":"` + cfeAccessApp + `","name":"Ops console","type":"self_hosted","domain":"ops.example.test",
				"destinations":[{"type":"public","uri":"App.example.test"},{"type":"public","uri":"unrouted.example.test/admin"}],
				"session_duration":"24h","allowed_idps":["idp-1"],"auto_redirect_to_identity":true,"app_launcher_visible":false,
				"created_at":"2026-03-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z",
				"policies":[
					{"id":"p2","name":"health checks","decision":"bypass","precedence":2,"include":[{"everyone":{}}]},
					{"id":"p1","name":"staff","decision":"allow","precedence":1,
					 "include":[{"email_domain":{"domain":"example.test"}},{"group":{"id":"g1"}}],"require":[{"login_method":{"id":"idp-1"}}]}]}`)
		default:
			t.Errorf("unexpected Cloudflare call GET %s", path)
			w.WriteHeader(http.StatusTeapot)
		}
	})
}

// graphql answers the R2 analytics queries the bucket page makes.
func (f *cfeCloudflare) graphql(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.graphqlSeen = append(f.graphqlSeen, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	account := func(alias, rows string) {
		_, _ = io.WriteString(w, `{"data":{"viewer":{"accounts":[{"`+alias+`":`+rows+`}]}},"errors":null}`)
	}
	ops := func(put, get int) string {
		return `[{"sum":{"requests":` + itoa(put) + `},"dimensions":{"actionType":"PutObject","actionStatus":"success"}},
			{"sum":{"requests":` + itoa(get) + `},"dimensions":{"actionType":"GetObject","actionStatus":"success"}}]`
	}
	switch {
	case strings.Contains(body.Query, "query R2ClassCounts") && body.Variables["bucket"] != nil:
		account("g", ops(100, 1000))
	case strings.Contains(body.Query, "query R2ClassCounts"):
		account("g", ops(400, 4000))
	case strings.Contains(body.Query, "query R2Storage"):
		account("s", `[{"max":{"objectCount":12,"uploadCount":1,"payloadSize":5000,"metadataSize":50},"dimensions":{"datetime":"2026-12-16T09:00:00Z"}}]`)
	case strings.Contains(body.Query, "query R2AccountStorage"):
		account("s", `[
			{"max":{"objectCount":12,"payloadSize":5000},"dimensions":{"bucketName":"`+cfeBucket+`","datetime":"2026-12-16T09:00:00Z"}},
			{"max":{"objectCount":3,"payloadSize":2000},"dimensions":{"bucketName":"assets-fixture","datetime":"2026-12-16T08:00:00Z"}},
			{"max":{"objectCount":11,"payloadSize":4000},"dimensions":{"bucketName":"`+cfeBucket+`","datetime":"2026-12-16T08:00:00Z"}}]`)
	default:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"data":null,"errors":[{"message":"unexpected query"}]}`)
	}
}

// cfeRoutes is the platform tunnel's routes service.
type cfeRoutes struct{ routes []services.IngressRule }

func (r *cfeRoutes) AddRoute(context.Context, *services.RouteSpec) error {
	return errors.New("read-only fixture")
}
func (r *cfeRoutes) RemoveRoute(context.Context, string) error {
	return errors.New("read-only fixture")
}
func (r *cfeRoutes) ListRoutes(context.Context) ([]services.IngressRule, error) {
	return r.routes, nil
}
func (r *cfeRoutes) RouteExists(context.Context, string) (bool, error) { return false, nil }

type cfeFixture struct {
	router *gin.Engine
	fake   *cfeCloudflare
	vault  *hetznerVault
	h      *Handler
}

func newCFEFixture(t *testing.T) *cfeFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := &cfeCloudflare{refuse: map[string]int{}}
	srv := httptest.NewServer(fake.handler(t))
	t.Cleanup(srv.Close)
	cfClient, err := cloudflare.NewClient(&cloudflare.Config{
		APIToken: cfeAPIToken, AccountID: cfeAccount, ZoneID: "zone-fixture", TunnelID: cfePlatformTunnel, BaseURL: srv.URL,
	})
	require.NoError(t, err)
	logger, err := logging.NewStructuredLogger(&logging.LogConfig{Level: "error", Format: "json", Output: filepath.Join(t.TempDir(), "api.log")})
	require.NoError(t, err)
	vault := &hetznerVault{data: map[string]map[string]any{"secret/enclii": {
		"cloudflare_analytics_read_token_id": "token-id-fixture",
		"cloudflare_analytics_read_token":    cfeAnalyticsToken,
	}}}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "app-r2", Namespace: "tenant-a", Annotations: map[string]string{
			provisioning.AnnotationR2Bucket: cfeBucket, provisioning.AnnotationR2Project: "project-a",
		}},
		Data: map[string][]byte{
			provisioning.SecretKeyR2Bucket:          []byte(cfeBucket),
			provisioning.SecretKeyR2AccessKeyID:     []byte("key-id-fixture"),
			provisioning.SecretKeyR2SecretAccessKey: []byte("key-fixture"), // pragma: allowlist secret -- test fixture
		},
	}
	other := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "other-r2", Namespace: "tenant-b"},
		Data:       map[string][]byte{provisioning.SecretKeyR2Bucket: []byte("assets-fixture")},
	}
	conf := "[global]\nrepo1-type=s3\nrepo1-s3-bucket=" + cfeBucket + "\nrepo1-path=/pgbackrest/main\nrepo2-type=s3\nrepo2-s3-bucket=assets-fixture\n"
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		longhornBackupTargetGVR: "BackupTargetList",
	}, longhornObject("longhorn.io/v1beta2", "BackupTarget", "default", nil, map[string]any{
		"spec": map[string]any{"backupTargetURL": "s3://" + cfeBucket + "@auto/longhorn"},
	}))
	h := &Handler{
		config:              &config.Config{CloudflareTunnelID: cfePlatformTunnel},
		domainSyncService:   services.NewDomainSyncService(cfClient, nil, logrus.New()),
		tunnelRoutesService: &cfeRoutes{routes: []services.IngressRule{{Hostname: "app.example.test", Service: "http://web.tenant-a.svc.cluster.local:8080"}}},
		r2Provisioner:       provisioning.NewR2ProvisionerWithBaseURL(cfeAPIToken, cfeAccount, srv.URL, logger),
		vaultClient:         vault,
		k8sClient: &k8sclient.Client{
			KubeClient:    kubefake.NewSimpleClientset(pgbackrestConfigMap(conf), secret, other),
			DynamicClient: dyn,
		},
	}
	previous, prevDeclared, prevAccess := r2ReadNow, estateDeclaredHostnamesRead, estateAccessDomainsRead
	r2ReadNow = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	estateDeclaredHostnamesRead = func(_ context.Context, hosts []string) (map[string][]string, error) {
		out := map[string][]string{}
		for _, host := range hosts {
			if host == "app.example.test" {
				out[host] = []string{"junction"}
			}
		}
		return out, nil
	}
	estateAccessDomainsRead = func(_ context.Context, appID string) ([]string, error) {
		if appID == cfeAccessApp {
			return []string{"app.example.test"}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() {
		r2ReadNow, estateDeclaredHostnamesRead, estateAccessDomainsRead = previous, prevDeclared, prevAccess
	})
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", h.HandleProviderOperation)
	return &cfeFixture{router: router, fake: fake, vault: vault, h: h}
}

func (f *cfeFixture) call(t *testing.T, action, target string) (map[string]any, string) {
	t.Helper()
	req := operatorOperationRequest{DryRun: true}
	if target != "" {
		req.Args = map[string]string{"target": target}
	}
	body, err := json.Marshal(req)
	require.NoError(t, err)
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/providers/cloudflare/"+action, bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httpReq)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	for _, secret := range []string{cfeAPIToken, cfeAnalyticsToken, cfeOriginIP, "key-id-fixture"} {
		require.NotContains(t, rec.Body.String(), secret, "no credential and no host address in a response")
	}
	return resp, rec.Body.String()
}

func TestCloudflareTunnelListsTheAccountsTunnelsPlatformFirst(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "tunnel", "")
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	require.EqualValues(t, 2, data["count"])
	rows := data["tunnels"].([]any)
	first := rows[0].(map[string]any)
	require.Equal(t, cfePlatformTunnel, first["id"])
	require.Equal(t, true, first["platform"])
	require.EqualValues(t, 2, first["connectors"], "distinct cloudflared processes, not connections")
	require.Equal(t, false, rows[1].(map[string]any)["platform"])
	limit := data["limits"].(map[string]any)["tunnels_per_account"].(map[string]any)
	require.EqualValues(t, 2, limit["used"])
	require.EqualValues(t, cloudflareTunnelsPerAccount, limit["limit"])
	require.Contains(t, resp["summary"], "2 tunnel(s) in the account, 1 healthy")
}

func TestCloudflareTunnelReadsOneTunnelSectionBySection(t *testing.T) {
	t.Setenv(opsRestartNamespacesEnv, "logging,cloudflare-tunnel")
	f := newCFEFixture(t)
	resp, _ := f.call(t, "tunnel", strings.ToUpper(cfePlatformTunnel))
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	require.Equal(t, true, data["platform"])

	health := data["health"].(map[string]any)
	require.Equal(t, "healthy", health["status"])
	require.EqualValues(t, 2, health["connectors"])
	require.EqualValues(t, 3, health["connections"])
	require.EqualValues(t, 1, health["pending_reconnect"])
	require.Equal(t, []any{"AAA", "BBB"}, health["colos"], "a pending connection's data centre is not counted")
	require.EqualValues(t, 1, health["connectors_behind_config"])

	limits := data["limits"].(map[string]any)
	require.EqualValues(t, 2, limits["replicas"].(map[string]any)["used"])
	require.EqualValues(t, cloudflareReplicasPerTunnel, limits["replicas"].(map[string]any)["limit"])
	require.Greater(t, limits["configuration_bytes"].(map[string]any)["used"].(float64), float64(100))

	routes := data["routes"].(map[string]any)
	require.EqualValues(t, 3, routes["count"])
	require.Equal(t, "http_status:404", routes["catch_all"])
	require.EqualValues(t, 1, routes["declared_count"])
	require.EqualValues(t, 2, routes["undeclared_count"])
	app := routes["items"].([]any)[0].(map[string]any)
	require.Equal(t, "app.example.test", app["hostname"], "hostnames are lowercased")
	require.Equal(t, map[string]any{"service": "web", "namespace": "tenant-a", "port": float64(8080)}, app["backend"])
	require.Equal(t, []any{"junction"}, app["declared_by"])
	require.Nil(t, routes["items"].([]any)[2].(map[string]any)["backend"], "an external origin has no cluster backend")

	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "1 connector(s) run an older configuration than version 7")
	require.Contains(t, string(warnings), "2 route(s) on the platform tunnel serve a hostname no junction or custom domain declares")

	ops := map[string]map[string]any{}
	for _, raw := range data["operations"].([]any) {
		op := raw.(map[string]any)
		ops[op["action"].(string)] = op
	}
	require.Equal(t, true, ops["tunnels-apply"]["available"])
	require.Equal(t, "cli", ops["tunnels-apply"]["mode"])
	require.Equal(t, true, ops["pods-restart"]["available"])
	require.Equal(t, "enclii ops pods restart deployment/cloudflared -n cloudflare-tunnel", ops["pods-restart"]["command"])
}

func TestCloudflareTunnelOperationsFollowTheTunnelAndTheAllowlist(t *testing.T) {
	t.Setenv(opsRestartNamespacesEnv, "logging")
	f := newCFEFixture(t)
	resp, _ := f.call(t, "tunnel", cfePlatformTunnel)
	for _, raw := range resp["data"].(map[string]any)["operations"].([]any) {
		op := raw.(map[string]any)
		if op["action"] == "pods-restart" {
			require.Equal(t, false, op["available"])
			require.Contains(t, op["detail"], "not in the restart allowlist")
		}
	}

	resp, _ = f.call(t, "tunnel", cfeOtherTunnel)
	data := resp["data"].(map[string]any)
	require.Equal(t, false, data["platform"])
	for _, raw := range data["operations"].([]any) {
		require.Equal(t, false, raw.(map[string]any)["available"], "Enclii operates the platform tunnel only")
	}
	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "Cloudflare reports the tunnel down")
	require.NotContains(t, string(warnings), "serve a hostname no junction", "only the platform tunnel's routes are Enclii's to keep")
}

func TestCloudflareTunnelRejectsABadOrUnknownTunnel(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "tunnel", "edge-a")
	require.Equal(t, "invalid_request", resp["status"])
	resp, _ = f.call(t, "tunnel", "00000000-0000-4000-8000-0000000000ff")
	require.Equal(t, "invalid_request", resp["status"])
	require.Contains(t, resp["warnings"].([]any)[0], "no tunnel")
}

func TestCloudflareEstateNamesThePermissionWhenTheTokenIsRefused(t *testing.T) {
	f := newCFEFixture(t)
	f.fake.refuse["/cfd_tunnel"] = http.StatusForbidden
	resp, _ := f.call(t, "tunnel", "")
	require.Equal(t, "failed", resp["status"])
	require.Contains(t, resp["next"].([]any)[0], cloudflareTunnelPermission)
}

func TestCloudflareEstateIsUnconfiguredWithoutAClient(t *testing.T) {
	h := &Handler{}
	for _, action := range []string{"tunnel", "r2-bucket", "access"} {
		resp := h.handleCloudflareEstateRead(context.Background(), "cloudflare", action, "providers.cloudflare."+action, operatorOperationRequest{})
		require.Equal(t, "adapter_unconfigured", resp.Status, action)
		require.NotEmpty(t, resp.Next)
	}
}

func TestCloudflareEstateReadsAreAdvertisedAndReadOnly(t *testing.T) {
	for _, action := range []string{"tunnel", "r2-bucket", "access"} {
		require.True(t, operationSupported("cloudflare", action, providerCapabilities), action)
		require.True(t, isReadOnlyOperatorAction("providers", "cloudflare", action), action)
		require.True(t, isCloudflareEstateAction(action), action)
	}
	require.False(t, isCloudflareEstateAction("tunnels"), "the existing tunnels read keeps its guard")
}

func TestIsCloudflareUUID(t *testing.T) {
	require.True(t, isCloudflareUUID(cfePlatformTunnel))
	require.True(t, isCloudflareUUID(strings.ToUpper(cfeAccessApp)))
	for _, bad := range []string{"", "edge-a", "00000000-0000-4000-8000-00000000000", "00000000_0000-4000-8000-000000000001", "0000000g-0000-4000-8000-000000000001"} {
		require.False(t, isCloudflareUUID(bad), bad)
	}
}
