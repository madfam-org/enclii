package cmd

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/madfam-org/enclii/packages/cli/internal/loginpage"
)

// callbackFinishWait is how long the browser is kept waiting for the CLI to
// turn an authorization code into a saved session before it is shown the
// "still finishing" page instead of the result.
const callbackFinishWait = 15 * time.Second

// loginCallback is the local listener's handler for the redirect that ends
// the browser step of `enclii login`. It checks the response, hands the
// authorization code (or the reason there is none) to runLogin, and answers
// the browser with the page for what happened.
//
// A response that carries a code is not answered at once: the handler waits
// for runLogin to report, through finish, whether the code became a saved
// session, so the page says what really happened to the login.
type loginCallback struct {
	state string
	// retry is the command a failure page tells the user to run again.
	retry string
	// expired is closed when runLogin stops waiting for the redirect.
	expired <-chan struct{}
	// finishWait bounds the wait for finish. Tests shorten it.
	finishWait time.Duration

	codes  chan string // the authorization code, sent once
	errors chan error  // why no code will arrive, sent once

	once     sync.Once
	finished chan struct{} // closed by finish
	result   loginpage.Outcome
}

func newLoginCallback(state, retry string, expired <-chan struct{}) *loginCallback {
	return &loginCallback{
		state:      state,
		retry:      retry,
		expired:    expired,
		finishWait: callbackFinishWait,
		codes:      make(chan string, 1),
		errors:     make(chan error, 1),
		finished:   make(chan struct{}),
	}
}

// finish records how the login ended once the code was received, and
// releases every browser request waiting to show it. Only the first call
// counts.
func (c *loginCallback) finish(result loginpage.Outcome) {
	c.once.Do(func() {
		c.result = result
		close(c.finished)
	})
}

// fail reports why this login will not get a code. A second failure is
// dropped instead of blocking: runLogin acts on the first one.
func (c *loginCallback) fail(err error) {
	select {
	case c.errors <- err:
	default:
	}
}

func (c *loginCallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	detail := loginpage.Detail{Command: c.retry}

	if r.URL.Path != "/callback" {
		loginpage.Write(w, loginpage.NotFound, detail)
		return
	}

	select {
	case <-c.expired:
		loginpage.Write(w, loginpage.TimedOut, detail)
		return
	default:
	}

	query := r.URL.Query()

	// Verify state
	if query.Get("state") != c.state {
		c.fail(fmt.Errorf("state mismatch - possible CSRF attack"))
		loginpage.Write(w, loginpage.StateMismatch, detail)
		return
	}

	// Check for error
	if errMsg := query.Get("error"); errMsg != "" {
		errDesc := query.Get("error_description")
		c.fail(fmt.Errorf("OAuth error: %s - %s", errMsg, errDesc))
		if errMsg == "access_denied" {
			loginpage.Write(w, loginpage.Denied, detail)
			return
		}
		detail.ProviderCode = errMsg
		detail.ProviderDescription = errDesc
		loginpage.Write(w, loginpage.ProviderError, detail)
		return
	}

	// Get authorization code
	code := query.Get("code")
	if code == "" {
		c.fail(fmt.Errorf("no authorization code received"))
		loginpage.Write(w, loginpage.MissingCode, detail)
		return
	}

	// Only the first code is handed over; a reloaded tab waits for the same
	// result as the request before it.
	select {
	case c.codes <- code:
	default:
	}

	wait := time.NewTimer(c.finishWait)
	defer wait.Stop()
	select {
	case <-c.finished:
		loginpage.Write(w, c.result, detail)
	case <-wait.C:
		loginpage.Write(w, loginpage.Pending, detail)
	case <-r.Context().Done():
		// The tab was closed; there is nobody to answer.
	}
}
