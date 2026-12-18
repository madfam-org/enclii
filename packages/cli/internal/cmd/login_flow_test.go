package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

// syncBuffer collects the command's output while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// loginRun is one `enclii login --no-browser` running against a stand-in
// sign-in service, with the test playing the browser.
type loginRun struct {
	t        *testing.T
	out      *syncBuffer
	done     chan error
	callback string // the local callback URL, without a query
	state    string
}

var printedAuthURL = regexp.MustCompile(`https?://\S+/api/v1/oauth/authorize\?\S+`)

// startLogin runs runLogin with HOME pointed at home and the token endpoint
// answered by tokenEndpoint, and waits until it has printed its login URL.
func startLogin(t *testing.T, home string, tokenEndpoint http.HandlerFunc) *loginRun {
	t.Helper()
	t.Setenv("HOME", home)

	// One free port instead of the registered 8080 and 3000, which may be in
	// use on the machine running the tests.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := probe.Addr().(*net.TCPAddr).Port
	require.NoError(t, probe.Close())
	original := loginCallbackPorts
	loginCallbackPorts = []int{port}
	t.Cleanup(func() { loginCallbackPorts = original })

	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != tokenPath {
			http.NotFound(w, r)
			return
		}
		tokenEndpoint(w, r)
	}))
	t.Cleanup(issuer.Close)

	run := &loginRun{t: t, out: &syncBuffer{}, done: make(chan error, 1)}
	command := &cobra.Command{}
	command.SetOut(run.out)
	command.SetErr(run.out)
	go func() {
		run.done <- runLogin(command, &config.Config{}, issuer.URL, "test-client", "", true)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if printed := printedAuthURL.FindString(run.out.String()); printed != "" {
			authURL, err := url.Parse(printed)
			require.NoError(t, err)
			run.state = authURL.Query().Get("state")
			run.callback = authURL.Query().Get("redirect_uri")
			break
		}
		select {
		case err := <-run.done:
			t.Fatalf("login ended before printing its URL: %v\n%s", err, run.out.String())
		default:
		}
		require.True(t, time.Now().Before(deadline), "login never printed its URL")
		time.Sleep(5 * time.Millisecond)
	}
	require.NotEmpty(t, run.state)
	require.True(t, strings.HasPrefix(run.callback, "http://127.0.0.1:"), run.callback)
	return run
}

// visit plays the browser being redirected back to the CLI.
func (r *loginRun) visit(query url.Values) (int, string) {
	r.t.Helper()
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(r.callback + "?" + query.Encode())
	require.NoError(r.t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(r.t, err)
	return resp.StatusCode, readable(string(body))
}

func (r *loginRun) wait() error {
	r.t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(30 * time.Second):
		r.t.Fatal("login did not return")
		return nil
	}
}

func issueTokens(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(TokenResponse{
		AccessToken:  "ACCESS-TOKEN-b7Qd",
		RefreshToken: "REFRESH-TOKEN-x2Lm",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
	})
}

func assertNoSecrets(t *testing.T, body, state string) {
	t.Helper()
	for _, secret := range []string{state, testCode, "ACCESS-TOKEN-b7Qd", "REFRESH-TOKEN-x2Lm"} {
		assert.NotContains(t, body, secret)
	}
}

func TestRunLogin_BrowserIsShownTheSavedSession(t *testing.T) {
	home := t.TempDir()
	run := startLogin(t, home, issueTokens)

	status, body := run.visit(url.Values{"state": {run.state}, "code": {testCode}})

	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "<h1>You&#39;re signed in.</h1>")
	assertNoSecrets(t, body, run.state)

	require.NoError(t, run.wait())
	out := run.out.String()
	assert.Contains(t, out, "✓ Authorization code received")
	assert.Contains(t, out, "✅ Successfully logged in!")

	// The page said "saved" only after the file was written.
	saved, err := os.ReadFile(filepath.Join(home, ".enclii", "credentials.json"))
	require.NoError(t, err)
	assert.Contains(t, string(saved), "ACCESS-TOKEN-b7Qd")
}

func TestRunLogin_BrowserIsShownAFailedExchange(t *testing.T) {
	home := t.TempDir()
	run := startLogin(t, home, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"RAW-PROVIDER-BODY"}`))
	})

	status, body := run.visit(url.Values{"state": {run.state}, "code": {testCode}})

	assert.Equal(t, http.StatusBadGateway, status)
	assert.Contains(t, body, "<h1>The CLI could not finish the sign-in.</h1>")
	assert.NotContains(t, body, "RAW-PROVIDER-BODY")
	assert.NotContains(t, body, "invalid_grant")
	assertNoSecrets(t, body, run.state)

	err := run.wait()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to exchange code for tokens: invalid_grant: RAW-PROVIDER-BODY")
	assert.NoFileExists(t, filepath.Join(home, ".enclii", "credentials.json"))
}

func TestRunLogin_BrowserIsShownAnUnsavedSession(t *testing.T) {
	// HOME is a file, so the credentials directory cannot be created.
	home := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(home, nil, 0o600))
	run := startLogin(t, home, issueTokens)

	status, body := run.visit(url.Values{"state": {run.state}, "code": {testCode}})

	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Contains(t, body, "<h1>The session could not be saved.</h1>")
	assertNoSecrets(t, body, run.state)

	err := run.wait()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to save credentials")
}

func TestRunLogin_BrowserIsShownARejectedResponse(t *testing.T) {
	home := t.TempDir()
	var exchanged atomic.Bool
	run := startLogin(t, home, func(w http.ResponseWriter, r *http.Request) {
		exchanged.Store(true)
		issueTokens(w, r)
	})

	status, body := run.visit(url.Values{"state": {"not-" + run.state}, "code": {testCode}})

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, body, "<h1>This response is not for the login in your terminal.</h1>")
	assertNoSecrets(t, body, run.state)

	err := run.wait()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "authentication failed: state mismatch - possible CSRF attack")
	assert.False(t, exchanged.Load(), "a rejected response must not reach the token endpoint")
	assert.NoFileExists(t, filepath.Join(home, ".enclii", "credentials.json"))
}
