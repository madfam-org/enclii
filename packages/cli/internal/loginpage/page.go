// Package loginpage renders the pages the CLI's local listener shows in the
// browser at the end of `enclii login`: one for a completed sign-in and one
// for each way it can fail.
//
// Every page is a single self-contained document. It has no script, loads no
// font, image or stylesheet, and is served with a Content-Security-Policy that
// forbids any request, so it renders the same with or without a network.
//
// A page never shows the authorization code, a token or the state value. The
// only text on it that comes from outside the CLI is the error the sign-in
// service put in its redirect, which is shortened and HTML-escaped.
package loginpage

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"strings"
	"unicode"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

// Outcome is one result of the browser step of `enclii login`.
type Outcome int

const (
	// SignedIn: the session was issued and saved.
	SignedIn Outcome = iota
	// Pending: the sign-in came back, but the CLI has not finished turning it
	// into a session within the time the browser is kept waiting.
	Pending
	// Denied: the sign-in service answered access_denied.
	Denied
	// ProviderError: the sign-in service answered with any other error.
	ProviderError
	// StateMismatch: the response does not carry this login's state value.
	StateMismatch
	// MissingCode: the response carries neither an error nor a code.
	MissingCode
	// ExchangeFailed: the code could not be exchanged for a session.
	ExchangeFailed
	// SaveFailed: the session was issued but could not be written to disk.
	SaveFailed
	// TimedOut: the response arrived after the CLI stopped waiting.
	TimedOut
	// NotFound: the listener was asked for something other than the redirect.
	NotFound
)

// Detail carries the few values a page shows that are not fixed copy.
type Detail struct {
	// Command starts the login again, such as "enclii --profile admin login".
	// Empty means "enclii login".
	Command string
	// ProviderCode and ProviderDescription are the error and
	// error_description of the sign-in service's redirect. They are shown on
	// the ProviderError page only.
	ProviderCode        string
	ProviderDescription string
}

// Status is the HTTP status the page for an outcome is served with.
func Status(o Outcome) int {
	switch o {
	case SignedIn:
		return http.StatusOK
	case Pending:
		return http.StatusAccepted
	case Denied:
		return http.StatusForbidden
	case ProviderError, ExchangeFailed:
		return http.StatusBadGateway
	case StateMismatch, MissingCode:
		return http.StatusBadRequest
	case TimedOut:
		// Not 408: browsers may silently repeat a request answered with it.
		return http.StatusGone
	case NotFound:
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

// contentSecurityPolicy allows the inline stylesheet and the inline icon and
// nothing else: no script, no request to any host, no framing.
const contentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Write sends the page for an outcome, with its status and headers.
func Write(w http.ResponseWriter, o Outcome, d Detail) {
	body, err := Render(o, d)
	if err != nil {
		http.Error(w, "The Enclii CLI could not draw this page. Your terminal shows the result of the login.", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(Status(o))
	_, _ = w.Write(body)
}

// Render returns the page for an outcome as an HTML document.
func Render(o Outcome, d Detail) ([]byte, error) {
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, newView(o, d)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("page").Funcs(template.FuncMap{"nobreak": nobreak}).Parse(pageHTML))

var signIn = strings.NewReplacer(
	"sign-in", `<span class="nb">sign-in</span>`,
	"Sign-in", `<span class="nb">Sign-in</span>`,
)

// nobreak escapes text for HTML and keeps "sign-in" on one line, so the word
// is never split at its hyphen.
func nobreak(text string) template.HTML {
	escaped := template.HTMLEscapeString(text)
	// #nosec G203 -- the text is escaped on the line above; the only markup added is this constant span
	return template.HTML(signIn.Replace(escaped))
}

// pageCopy is the fixed wording of one page.
type pageCopy struct {
	title   string // browser tab
	heading string
	body    string
	next    string // introduces the command; empty when there is nothing to run
	after   string // follows the sign-in service's own words, on the page that quotes them
	aspect  aspect
	train   bool
	// failedAt is the index in checkLabels of the check that failed, or
	// noCheck when the page shows no list of checks.
	failedAt int
}

const (
	noCheck   = -2
	allPassed = -1
)

// checkLabels are the checks the CLI makes, in the order it makes them.
var checkLabels = []string{
	"Belongs to this login",
	"Sign-in approved",
	"Code received",
	"Session issued",
	"Session saved",
}

var pages = map[Outcome]pageCopy{
	SignedIn: {
		title:    "Signed in",
		heading:  "You're signed in.",
		body:     "The Enclii CLI saved your session on this computer. You can close this tab and carry on in your terminal.",
		aspect:   aspectGreen,
		train:    true,
		failedAt: allPassed,
	},
	Pending: {
		title:    "Finishing sign-in",
		heading:  "The CLI is still finishing your sign-in.",
		body:     "The browser part is done. The CLI is now exchanging it for a session, and that is taking longer than usual. The result will appear in your terminal, so you can close this tab.",
		aspect:   aspectAmber,
		train:    true,
		failedAt: 3,
	},
	Denied: {
		title:    "Sign-in declined",
		heading:  "The sign-in was declined.",
		body:     "The sign-in service reported that access was not granted, so the CLI is not signed in.",
		next:     "If that was a mistake, start again from your terminal:",
		aspect:   aspectRed,
		train:    true,
		failedAt: 1,
	},
	ProviderError: {
		title:    "Sign-in failed",
		heading:  "The sign-in service reported an error.",
		body:     "It sent you back here with an error instead of a sign-in, so the CLI is not signed in.",
		next:     "To try again:",
		after:    "If the same error comes back, pass it on to whoever runs your sign-in service.",
		aspect:   aspectRed,
		train:    true,
		failedAt: 1,
	},
	StateMismatch: {
		title:    "Sign-in rejected",
		heading:  "This response is not for the login in your terminal.",
		body:     "The CLI stopped this login and is not signed in. Each login carries a one-time check value, and this response came back with a different one. That usually means a tab from an earlier attempt finished late, though a forged response would look the same.",
		next:     "Close this tab, then start a new login and use the page it opens:",
		aspect:   aspectRed,
		train:    true,
		failedAt: 0,
	},
	MissingCode: {
		title:    "Sign-in failed",
		heading:  "The sign-in came back incomplete.",
		body:     "The sign-in service sent you back here without the authorization code the CLI needs, so the CLI is not signed in.",
		next:     "Start again from your terminal:",
		aspect:   aspectRed,
		train:    true,
		failedAt: 2,
	},
	ExchangeFailed: {
		title:    "Sign-in not completed",
		heading:  "The CLI could not finish the sign-in.",
		body:     "The CLI is not signed in. Your browser sign-in worked, but the CLI could not exchange it for a session: either it could not reach the sign-in service, or the service refused the request. Your terminal shows which.",
		next:     "If the CLI could not connect, check that a firewall is not blocking it. Then start again:",
		aspect:   aspectRed,
		train:    true,
		failedAt: 3,
	},
	SaveFailed: {
		title:    "Session not saved",
		heading:  "The session could not be saved.",
		body:     "The CLI is not signed in. The sign-in service issued a session, but the CLI could not write it to its credentials file on this computer. Your terminal shows the reason.",
		next:     "Once that is fixed, start again:",
		aspect:   aspectRed,
		train:    true,
		failedAt: 4,
	},
	TimedOut: {
		title:    "Login expired",
		heading:  "This login attempt has expired.",
		body:     "The CLI waits five minutes for a sign-in to come back, and this one arrived after that. The CLI is not signed in.",
		next:     "Start a new login from your terminal:",
		aspect:   aspectRed,
		failedAt: noCheck,
	},
	NotFound: {
		title:    "Nothing here",
		heading:  "There is nothing at this address.",
		body:     "This is the temporary listener the Enclii CLI opens on your computer while a login waits for the browser. It only answers the sign-in redirect.",
		next:     "To sign in, run this in your terminal:",
		aspect:   aspectDark,
		failedAt: noCheck,
	},
}

// check is one row of the list of checks.
type check struct {
	Label  string
	Class  string // ok, failed, waiting or skipped
	Token  string // the bracketed status that is drawn
	Spoken string // the same status for a screen reader
}

func checksFor(o Outcome, c pageCopy) []check {
	if c.failedAt == noCheck {
		return nil
	}
	rows := make([]check, len(checkLabels))
	for i, label := range checkLabels {
		row := check{Label: label}
		switch {
		case c.failedAt == allPassed || i < c.failedAt:
			row.Class, row.Token, row.Spoken = "ok", "[  OK  ]", "passed"
		case i > c.failedAt:
			row.Class, row.Token, row.Spoken = "skipped", "[  --  ]", "not reached"
		case o == Pending:
			row.Class, row.Token, row.Spoken = "waiting", "[ WAIT ]", "still in progress"
		default:
			row.Class, row.Token, row.Spoken = "failed", "[FAILED]", "failed"
		}
		rows[i] = row
	}
	return rows
}

// view is what the template draws.
type view struct {
	Title    string
	Heading  string
	Body     string
	Next     string
	Command  string
	Reported string
	After    string
	Checks   []check
	Leaders  string
	Tone     string // g, a or r for the lit lamp; empty when the signal is dark
	Mark     template.HTML
	Scene    scene
	Track    template.HTML
	Favicon  template.URL
}

const defaultCommand = "enclii login"

// Limits on the sign-in service's own words, which arrive in a URL.
const (
	maxProviderCode        = 64
	maxProviderDescription = 240
)

func newView(o Outcome, d Detail) view {
	c, known := pages[o]
	if !known {
		c = pages[NotFound]
	}
	// The command is the CLI's own text and is shown whole: a cut command
	// would be a wrong one to run.
	command := strings.Join(strings.Fields(d.Command), " ")
	if command == "" {
		command = defaultCommand
	}
	v := view{
		Title:   c.title,
		Heading: c.heading,
		Body:    c.body,
		Next:    c.next,
		Command: command,
		Checks:  checksFor(o, c),
		Leaders: strings.Repeat(".", 80),
		Tone:    map[aspect]string{aspectGreen: "g", aspectAmber: "a", aspectRed: "r"}[c.aspect],
		Mark:    markHTML,
		Scene:   newScene(c.aspect, c.train),
		Track:   trackHTML,
		Favicon: favicon(c.aspect),
	}
	if o == ProviderError {
		v.Reported = reported(d)
		v.After = c.after
	}
	return v
}

var (
	markHTML  = brandMark()
	trackHTML = track()
)

// reported joins the sign-in service's error code and description into one
// line for display. The template escapes it.
func reported(d Detail) string {
	code := tidy(d.ProviderCode, maxProviderCode)
	description := tidy(d.ProviderDescription, maxProviderDescription)
	switch {
	case code != "" && description != "":
		return code + ": " + description
	case code != "":
		return code
	default:
		return description
	}
}

// tidy makes text from outside the CLI fit on one line: control characters
// and runs of white space become a single space, and anything past limit
// characters is cut.
func tidy(s string, limit int) string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
	runes := []rune(strings.Join(fields, " "))
	if len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit])) + "..."
	}
	return string(runes)
}

// favicon is a lit lamp in the colour of the page's aspect, a filled square
// cell on the night ground, as an inline SVG so the browser has nothing to
// fetch. A tab bar has no scheme the page could follow, so it is always the
// night colour.
func favicon(a aspect) template.URL {
	name := map[aspect]string{aspectGreen: "lamp-green", aspectAmber: "lamp-amber", aspectRed: "lamp-red"}[a]
	if name == "" {
		name = "dim"
	}
	hex := func(c asciiart.RGB) string { return strings.Replace(c.Hex(), "#", "%23", 1) }
	// #nosec G203 -- constant markup; the only variable parts are colours of the art palette
	return template.URL("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'%3E%3Crect width='16' height='16' fill='" + hex(asciiart.DarkGround) +
		"'/%3E%3Crect x='3.5' y='3.5' width='9' height='9' fill='" + hex(asciiart.ColourNamed(name).Dark) + "'/%3E%3C/svg%3E")
}
