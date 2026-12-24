package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/loginpage"
)

// Values that must never reach a page. They are distinctive so a leak shows
// up as a plain substring of the response body.
const (
	testState = "STATE-kq3ZrVw8"
	testCode  = "CODE-9fT2mXcL"
)

func newTestCallback() *loginCallback {
	return newLoginCallback(testState, "enclii login", make(chan struct{}))
}

func callbackURL(params map[string]string) string {
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	return "/callback?" + q.Encode()
}

func serve(c *loginCallback, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// readable undoes the page's no-break wrapping of "sign-in", so tests can
// look for sentences as they read.
func readable(body string) string {
	return strings.NewReplacer(`<span class="nb">sign-in</span>`, "sign-in", `<span class="nb">Sign-in</span>`, "Sign-in").Replace(body)
}

// assertPage checks that a response is one complete HTML page that gives
// away neither the code nor the state.
func assertPage(t *testing.T, rec *httptest.ResponseRecorder, status int, heading string) string {
	t.Helper()
	body := readable(rec.Body.String())
	assert.Equal(t, status, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'none'")
	assert.True(t, strings.HasPrefix(body, "<!DOCTYPE html>"))
	assert.Contains(t, body, "<h1>"+heading+"</h1>")
	assert.NotContains(t, body, testState)
	assert.NotContains(t, body, testCode)
	assert.NotContains(t, strings.ToLower(body), "<script")
	return body
}

func receiveError(t *testing.T, c *loginCallback) error {
	t.Helper()
	select {
	case err := <-c.errors:
		return err
	default:
		t.Fatal("the handler reported no error to runLogin")
		return nil
	}
}

func assertNothingSent(t *testing.T, c *loginCallback) {
	t.Helper()
	select {
	case code := <-c.codes:
		t.Fatalf("unexpected code handed to runLogin: %q", code)
	case err := <-c.errors:
		t.Fatalf("unexpected error handed to runLogin: %v", err)
	default:
	}
}

func TestLoginCallback_SignedIn(t *testing.T) {
	c := newTestCallback()
	c.finish(loginpage.SignedIn)

	rec := serve(c, callbackURL(map[string]string{"state": testState, "code": testCode}))

	body := assertPage(t, rec, http.StatusOK, "You&#39;re signed in.")
	assert.Contains(t, body, "close this tab")
	assert.Equal(t, testCode, <-c.codes)
}

// The page is the result of the whole login, not of the redirect alone: the
// browser is held until runLogin says whether the code became a session.
func TestLoginCallback_WaitsForTheLoginToFinish(t *testing.T) {
	for _, tc := range []struct {
		result  loginpage.Outcome
		status  int
		heading string
	}{
		{loginpage.SignedIn, http.StatusOK, "You&#39;re signed in."},
		{loginpage.ExchangeFailed, http.StatusBadGateway, "The CLI could not finish the sign-in."},
		{loginpage.SaveFailed, http.StatusInternalServerError, "The session could not be saved."},
	} {
		c := newTestCallback()
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			answered <- serve(c, callbackURL(map[string]string{"state": testState, "code": testCode}))
		}()

		// runLogin has the code while the browser is still waiting.
		select {
		case code := <-c.codes:
			assert.Equal(t, testCode, code)
		case <-time.After(5 * time.Second):
			t.Fatal("the code never reached runLogin")
		}
		select {
		case <-answered:
			t.Fatal("the browser was answered before the login finished")
		case <-time.After(20 * time.Millisecond):
		}

		c.finish(tc.result)

		select {
		case rec := <-answered:
			assertPage(t, rec, tc.status, tc.heading)
		case <-time.After(5 * time.Second):
			t.Fatal("the browser was never answered")
		}
	}
}

func TestLoginCallback_PendingWhenTheLoginTakesTooLong(t *testing.T) {
	c := newTestCallback()
	c.finishWait = 10 * time.Millisecond

	rec := serve(c, callbackURL(map[string]string{"state": testState, "code": testCode}))

	body := assertPage(t, rec, http.StatusAccepted, "The CLI is still finishing your sign-in.")
	assert.Contains(t, body, "your terminal")
	assert.Equal(t, testCode, <-c.codes)
}

// Only the first result counts, and a reloaded tab is shown that same result.
func TestLoginCallback_ReloadShowsTheSameResult(t *testing.T) {
	c := newTestCallback()
	c.finish(loginpage.ExchangeFailed)
	c.finish(loginpage.SignedIn)

	target := callbackURL(map[string]string{"state": testState, "code": testCode})
	assertPage(t, serve(c, target), http.StatusBadGateway, "The CLI could not finish the sign-in.")
	assertPage(t, serve(c, target), http.StatusBadGateway, "The CLI could not finish the sign-in.")
}

func TestLoginCallback_StateMismatch(t *testing.T) {
	for name, params := range map[string]map[string]string{
		"wrong state":   {"state": "someone-elses-state", "code": testCode},
		"missing state": {"code": testCode},
		"wrong state with an error": {
			"state": "someone-elses-state", "error": "access_denied", "error_description": "DESCRIPTION-SHOULD-NOT-SHOW",
		},
	} {
		c := newTestCallback()
		rec := serve(c, callbackURL(params))

		body := assertPage(t, rec, http.StatusBadRequest, "This response is not for the login in your terminal.")
		assert.NotContains(t, body, "someone-elses-state", name)
		assert.NotContains(t, body, "DESCRIPTION-SHOULD-NOT-SHOW", name)
		assert.Contains(t, body, "<code>enclii login</code>", name)
		assert.EqualError(t, receiveError(t, c), "state mismatch - possible CSRF attack", name)
		assertNothingSent(t, c)
	}
}

func TestLoginCallback_Denied(t *testing.T) {
	c := newTestCallback()
	rec := serve(c, callbackURL(map[string]string{
		"state": testState, "error": "access_denied", "error_description": "The user denied the request",
	}))

	body := assertPage(t, rec, http.StatusForbidden, "The sign-in was declined.")
	assert.NotContains(t, body, "The user denied the request")
	assert.EqualError(t, receiveError(t, c), "OAuth error: access_denied - The user denied the request")
	assertNothingSent(t, c)
}

func TestLoginCallback_ProviderError(t *testing.T) {
	c := newTestCallback()
	rec := serve(c, callbackURL(map[string]string{
		"state":             testState,
		"error":             "server_error",
		"error_description": `<script>alert("x")</script> upstream is down`,
		"code":              testCode,
	}))

	body := assertPage(t, rec, http.StatusBadGateway, "The sign-in service reported an error.")
	assert.Contains(t, body, "server_error: &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; upstream is down")
	assert.NotContains(t, body, "<script>alert")
	assert.EqualError(t, receiveError(t, c), `OAuth error: server_error - <script>alert("x")</script> upstream is down`)
	assertNothingSent(t, c)
}

func TestLoginCallback_MissingCode(t *testing.T) {
	c := newTestCallback()
	rec := serve(c, callbackURL(map[string]string{"state": testState}))

	assertPage(t, rec, http.StatusBadRequest, "The sign-in came back incomplete.")
	assert.EqualError(t, receiveError(t, c), "no authorization code received")
	assertNothingSent(t, c)
}

func TestLoginCallback_TimedOut(t *testing.T) {
	expired := make(chan struct{})
	close(expired)
	c := newLoginCallback(testState, "enclii login", expired)

	rec := serve(c, callbackURL(map[string]string{"state": testState, "code": testCode}))

	assertPage(t, rec, http.StatusGone, "This login attempt has expired.")
	assertNothingSent(t, c)
}

func TestLoginCallback_OtherPaths(t *testing.T) {
	for _, target := range []string{"/", "/favicon.ico", "/callback/extra", "/other?state=" + testState + "&code=" + testCode} {
		c := newTestCallback()
		rec := serve(c, target)

		assertPage(t, rec, http.StatusNotFound, "There is nothing at this address.")
		assertNothingSent(t, c)
	}
}

func TestLoginCallback_RetryCommandFollowsTheProfile(t *testing.T) {
	c := newLoginCallback(testState, "enclii --profile admin login", make(chan struct{}))
	rec := serve(c, callbackURL(map[string]string{"state": testState}))

	body := assertPage(t, rec, http.StatusBadRequest, "The sign-in came back incomplete.")
	assert.Contains(t, body, "<code>enclii --profile admin login</code>")
}

// runLogin acts on the first failure only. A later one must still get its
// page instead of blocking on a channel nobody reads.
func TestLoginCallback_RepeatedFailuresDoNotBlock(t *testing.T) {
	c := newTestCallback()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 3; i++ {
			rec := serve(c, callbackURL(map[string]string{"state": "wrong"}))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a repeated failure blocked the handler")
	}
	require.EqualError(t, receiveError(t, c), "state mismatch - possible CSRF attack")
	assertNothingSent(t, c)
}

func TestLoginCallback_ClosedTabStopsWaiting(t *testing.T) {
	c := newTestCallback()
	req := httptest.NewRequest(http.MethodGet, callbackURL(map[string]string{"state": testState, "code": testCode}), nil)
	ctx, cancel := context.WithCancel(req.Context())
	cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler kept waiting for a browser that had gone")
	}
	assert.Equal(t, testCode, <-c.codes)
}
