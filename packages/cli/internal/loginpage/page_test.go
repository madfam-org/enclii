package loginpage

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

var allOutcomes = map[string]Outcome{
	"SignedIn":       SignedIn,
	"Pending":        Pending,
	"Denied":         Denied,
	"ProviderError":  ProviderError,
	"StateMismatch":  StateMismatch,
	"MissingCode":    MissingCode,
	"ExchangeFailed": ExchangeFailed,
	"SaveFailed":     SaveFailed,
	"TimedOut":       TimedOut,
	"NotFound":       NotFound,
}

func render(t *testing.T, o Outcome, d Detail) string {
	t.Helper()
	body, err := Render(o, d)
	require.NoError(t, err)
	return plain(string(body))
}

// plain undoes the no-break wrapping of "sign-in", so tests can look for the
// sentences as they read.
func plain(body string) string {
	return strings.NewReplacer(`<span class="nb">sign-in</span>`, "sign-in", `<span class="nb">Sign-in</span>`, "Sign-in").Replace(body)
}

// sceneOf returns the part of a page that holds the signal scene.
func sceneOf(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<div class="scene`)
	end := strings.Index(body, "<h1>")
	require.True(t, start >= 0 && end > start, "the scene comes before the heading")
	scene := body[start:end]
	require.Contains(t, scene[:strings.Index(scene, ">")], `aria-hidden="true"`, "the scene is hidden from screen readers")
	return scene
}

func TestWrite_StatusHeadingAndHeaders(t *testing.T) {
	cases := []struct {
		outcome Outcome
		status  int
		heading string
		lamp    string // class of the lit lamp, "" when the signal is dark
	}{
		{SignedIn, http.StatusOK, "You&#39;re signed in.", "lit g"},
		{Pending, http.StatusAccepted, "The CLI is still finishing your sign-in.", "lit a"},
		{Denied, http.StatusForbidden, "The sign-in was declined.", "lit r"},
		{ProviderError, http.StatusBadGateway, "The sign-in service reported an error.", "lit r"},
		{StateMismatch, http.StatusBadRequest, "This response is not for the login in your terminal.", "lit r"},
		{MissingCode, http.StatusBadRequest, "The sign-in came back incomplete.", "lit r"},
		{ExchangeFailed, http.StatusBadGateway, "The CLI could not finish the sign-in.", "lit r"},
		{SaveFailed, http.StatusInternalServerError, "The session could not be saved.", "lit r"},
		{TimedOut, http.StatusGone, "This login attempt has expired.", "lit r"},
		{NotFound, http.StatusNotFound, "There is nothing at this address.", ""},
	}
	require.Len(t, cases, len(allOutcomes), "every outcome has a case")

	headings := map[string]bool{}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		Write(rec, tc.outcome, Detail{})
		body := plain(rec.Body.String())

		assert.Equal(t, tc.status, rec.Code, tc.heading)
		assert.Equal(t, tc.status, Status(tc.outcome), tc.heading)
		assert.Contains(t, body, "<h1>"+tc.heading+"</h1>")
		assert.Equal(t, 1, strings.Count(body, "<h1>"), tc.heading)
		headings[tc.heading] = true

		drawing := sceneOf(t, body)
		for _, lamp := range []string{"lit g", "lit a", "lit r"} {
			if lamp == tc.lamp {
				assert.Equal(t, 1, strings.Count(drawing, `class="`+lamp+`"`), "%s: one %s lamp", tc.heading, lamp)
			} else {
				assert.NotContains(t, drawing, `class="`+lamp+`"`, tc.heading)
			}
		}

		assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		csp := rec.Header().Get("Content-Security-Policy")
		assert.Contains(t, csp, "default-src 'none'")
		assert.NotContains(t, csp, "script-src")
		assert.NotContains(t, csp, "http")
	}
	assert.Len(t, headings, len(cases), "every outcome has its own heading")
}

// The page must render with no network: one document, nothing fetched.
func TestRender_IsSelfContained(t *testing.T) {
	for name, o := range allOutcomes {
		body := render(t, o, Detail{ProviderCode: "server_error", ProviderDescription: "It broke."})
		lower := strings.ToLower(body)

		assert.True(t, strings.HasPrefix(body, "<!DOCTYPE html>"), name)
		assert.Contains(t, body, `<html lang="en">`, name)
		assert.Contains(t, body, `<meta name="viewport"`, name)
		assert.Contains(t, lower, "prefers-color-scheme: dark", name)
		assert.Contains(t, lower, "prefers-reduced-motion: no-preference", name)

		assert.NotContains(t, lower, "<script", name)
		assert.NotContains(t, lower, "javascript:", name)
		assert.NotContains(t, lower, "<iframe", name)
		assert.NotContains(t, lower, "<img", name)
		assert.NotContains(t, lower, "@import", name)
		assert.NotContains(t, lower, "@font-face", name)
		assert.NotContains(t, lower, "url(", name)
		assert.NotContains(t, lower, " src=", name)
		assert.NotContains(t, lower, " onload=", name)

		// The only address in the document is the SVG namespace inside the
		// inline icon, which names a format and is never fetched.
		withoutNamespace := strings.ReplaceAll(lower, "http://www.w3.org/2000/svg", "")
		assert.NotContains(t, withoutNamespace, "http:", name)
		assert.NotContains(t, withoutNamespace, "https:", name)
		assert.Equal(t, 1, strings.Count(lower, " href="), "%s: the inline icon is the only link", name)
		// html/template writes the "+" of the media type as a character reference.
		assert.Contains(t, lower, `<link rel="icon" href="data:image/svg&#43;xml,`, name)
	}
}

func TestRender_ProviderWordsAreEscapedAndShortened(t *testing.T) {
	d := Detail{
		ProviderCode:        `server_error"><script>alert(1)</script>`,
		ProviderDescription: "<img src=x onerror=alert(2)> & 'quotes' \"double\"\n\tsecond line\x00\x1b[31m " + strings.Repeat("long ", 200),
	}
	body := render(t, ProviderError, d)

	assert.NotContains(t, body, "<script>")
	assert.NotContains(t, body, "<img")
	assert.NotContains(t, body, "\x00")
	assert.NotContains(t, body, "\x1b")
	assert.Contains(t, body, "server_error&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;")
	assert.Contains(t, body, "&lt;img src=x onerror=alert(2)&gt; &amp; &#39;quotes&#39; &#34;double&#34; second line")
	assert.Contains(t, body, "The sign-in service said:")

	// The command comes before the service's words, so a long quotation
	// cannot push the next step off the first screen.
	assert.Less(t, strings.Index(body, "<code>enclii login</code>"), strings.Index(body, "The sign-in service said:"))
	assert.Less(t, strings.Index(body, "The sign-in service said:"), strings.Index(body, "If the same error comes back"))
	assert.Less(t, strings.Count(body, "long "), 60, "the description is cut")
	assert.Contains(t, body, "...</pre>")
}

func TestRender_ProviderWordsOnlyOnTheProviderErrorPage(t *testing.T) {
	d := Detail{ProviderCode: "PROVIDER-CODE", ProviderDescription: "PROVIDER-DESCRIPTION"}
	for name, o := range allOutcomes {
		body := render(t, o, d)
		if o == ProviderError {
			assert.Contains(t, body, "PROVIDER-CODE: PROVIDER-DESCRIPTION", name)
			continue
		}
		assert.NotContains(t, body, "PROVIDER-CODE", name)
		assert.NotContains(t, body, "PROVIDER-DESCRIPTION", name)
		assert.NotContains(t, body, "The sign-in service said:", name)
	}
}

func TestReported(t *testing.T) {
	assert.Equal(t, "", reported(Detail{}))
	assert.Equal(t, "server_error", reported(Detail{ProviderCode: "server_error"}))
	assert.Equal(t, "It broke.", reported(Detail{ProviderDescription: "It broke."}))
	assert.Equal(t, "server_error: It broke.", reported(Detail{ProviderCode: " server_error ", ProviderDescription: "It\r\nbroke."}))
}

func TestRender_Command(t *testing.T) {
	failures := []Outcome{Denied, ProviderError, StateMismatch, MissingCode, ExchangeFailed, SaveFailed, TimedOut, NotFound}
	for _, o := range failures {
		assert.Contains(t, render(t, o, Detail{}), "<code>enclii login</code>")
		assert.Contains(t, render(t, o, Detail{Command: "enclii --profile admin login"}), "<code>enclii --profile admin login</code>")
	}

	// Nothing is left to run once the sign-in worked or is still finishing.
	for _, o := range []Outcome{SignedIn, Pending} {
		assert.NotContains(t, render(t, o, Detail{Command: "enclii --profile admin login"}), "<code>")
	}

	long := "enclii --profile " + strings.Repeat("operations_", 40) + " login"
	assert.Contains(t, render(t, Denied, Detail{Command: long}), "<code>"+long+"</code>", "a long command is shown whole")

	body := render(t, Denied, Detail{Command: `enclii --profile "<b>" login`})
	assert.NotContains(t, body, "<b>")
	assert.Contains(t, body, "&lt;b&gt;")
}

func TestRender_Checks(t *testing.T) {
	cases := []struct {
		outcome                      Outcome
		ok, failed, waiting, skipped int
		stoppedAt                    string // label of the check that failed or is waiting
	}{
		{SignedIn, 5, 0, 0, 0, ""},
		{Pending, 3, 0, 1, 1, "Session issued"},
		{StateMismatch, 0, 1, 0, 4, "Belongs to this login"},
		{Denied, 1, 1, 0, 3, "Sign-in approved"},
		{ProviderError, 1, 1, 0, 3, "Sign-in approved"},
		{MissingCode, 2, 1, 0, 2, "Code received"},
		{ExchangeFailed, 3, 1, 0, 1, "Session issued"},
		{SaveFailed, 4, 1, 0, 0, "Session saved"},
		{TimedOut, 0, 0, 0, 0, ""},
		{NotFound, 0, 0, 0, 0, ""},
	}
	require.Len(t, cases, len(allOutcomes), "every outcome has a case")

	for _, tc := range cases {
		body := render(t, tc.outcome, Detail{})
		assert.Equal(t, tc.ok, strings.Count(body, `<li class="ok">`), "ok on %v", tc.outcome)
		assert.Equal(t, tc.failed, strings.Count(body, `<li class="failed">`), "failed on %v", tc.outcome)
		assert.Equal(t, tc.waiting, strings.Count(body, `<li class="waiting">`), "waiting on %v", tc.outcome)
		assert.Equal(t, tc.skipped, strings.Count(body, `<li class="skipped">`), "skipped on %v", tc.outcome)

		total := tc.ok + tc.failed + tc.waiting + tc.skipped
		assert.Equal(t, total > 0, strings.Contains(body, "What the CLI checked"), "list shown on %v", tc.outcome)
		if tc.failed > 0 {
			assert.Contains(t, body, `<li class="failed"><span>`+tc.stoppedAt+`</span>`)
		}
		if tc.waiting > 0 {
			assert.Contains(t, body, `<li class="waiting"><span>`+tc.stoppedAt+`</span>`)
		}
	}
}

// A screen reader gets the page's meaning from text: the drawings are hidden
// from it and every status token has a spoken form.
func TestRender_Accessibility(t *testing.T) {
	for name, o := range allOutcomes {
		body := render(t, o, Detail{})
		assert.Contains(t, body, "<main>", name)
		assert.Contains(t, body, `<p class="sr">Enclii CLI</p>`, name)
		// The wordmark is the one drawing outside the scene, and it is hidden too.
		outside := strings.Replace(body, sceneOf(t, body), "", 1)
		assert.Equal(t, 1, strings.Count(outside, "<pre"), name)
		assert.Contains(t, outside, `<pre class="art" aria-hidden="true">`, name)
		assert.Equal(t, strings.Count(body, `<span class="state">`), strings.Count(body, `<span class="sr">`), name)
		assert.Contains(t, body, " · Enclii CLI</title>", name)
	}
	assert.Contains(t, render(t, ExchangeFailed, Detail{}), `<span aria-hidden="true">[FAILED]</span><span class="sr">failed</span>`)
	assert.Contains(t, render(t, ExchangeFailed, Detail{}), `<span aria-hidden="true">[  --  ]</span><span class="sr">not reached</span>`)
	assert.Contains(t, render(t, Pending, Detail{}), `<span aria-hidden="true">[ WAIT ]</span><span class="sr">still in progress</span>`)
	assert.Contains(t, render(t, SignedIn, Detail{}), `<span aria-hidden="true">[  OK  ]</span><span class="sr">passed</span>`)
}

func TestRender_SignInIsNeverSplitAtItsHyphen(t *testing.T) {
	for name, o := range allOutcomes {
		raw, err := Render(o, Detail{ProviderCode: "x", ProviderDescription: "the sign-in <b>broke</b>"})
		require.NoError(t, err)
		body := string(raw)
		// Outside the title and the service's own words, every "sign-in" is wrapped.
		body = strings.NewReplacer(`<span class="nb">sign-in</span>`, "", `<span class="nb">Sign-in</span>`, "").Replace(body)
		body = strings.ToLower(body[strings.Index(body, "</title>"):])
		if o == ProviderError {
			assert.Equal(t, 1, strings.Count(body, "sign-in"), name)
			assert.Contains(t, body, "x: the sign-in &lt;b&gt;broke&lt;/b&gt;", name)
			continue
		}
		assert.NotContains(t, body, "sign-in", name)
	}
	assert.Equal(t, template.HTML(`a &lt;b&gt; <span class="nb">sign-in</span>`), nobreak("a <b> sign-in"))
}

// The sky is tinted with the lamp's colour, so the outcome reads at a glance.
func TestRender_SceneToneFollowsTheLamp(t *testing.T) {
	assert.Contains(t, render(t, SignedIn, Detail{}), `<div class="scene tone-g" aria-hidden="true">`)
	assert.Contains(t, render(t, Pending, Detail{}), `<div class="scene tone-a" aria-hidden="true">`)
	assert.Contains(t, render(t, ExchangeFailed, Detail{}), `<div class="scene tone-r" aria-hidden="true">`)
	assert.Contains(t, render(t, NotFound, Detail{}), `<div class="scene" aria-hidden="true">`)
}

// The page's stylesheet and the art package must name the same colours: the
// terminal and the dashboard draw the same art from the package's palette.
func TestStylesheetMatchesTheArtPalette(t *testing.T) {
	light, dark, found := strings.Cut(pageHTML, "@media (prefers-color-scheme: dark)")
	require.True(t, found)
	dark = dark[:strings.Index(dark, "* { box-sizing")]
	for _, c := range asciiart.Palette {
		assert.Contains(t, light, "--"+c.Name+": "+c.Light.Hex()+";", "light %s", c.Name)
		assert.Contains(t, dark, "--"+c.Name+": "+c.Dark.Hex()+";", "dark %s", c.Name)
	}
	assert.Contains(t, light, "--ground: "+asciiart.LightGround.Hex()+";")
	assert.Contains(t, dark, "--ground: "+asciiart.DarkGround.Hex()+";")
	assert.Contains(t, light, "--ink: "+asciiart.LightInk.Hex()+";")
	assert.Contains(t, dark, "--ink: "+asciiart.DarkInk.Hex()+";")

	// Every class the art can be painted with has a rule.
	for _, c := range asciiart.Palette {
		for _, class := range strings.Fields(asciiart.Class(c.Key)) {
			assert.Contains(t, pageHTML, "\n."+class+" {", "no rule for .%s", class)
		}
	}
}

func TestRender_UnknownOutcomeFallsBackToNotFound(t *testing.T) {
	body := render(t, Outcome(999), Detail{})
	assert.Contains(t, body, "There is nothing at this address.")
	assert.Equal(t, http.StatusInternalServerError, Status(Outcome(999)))
}

func TestTidy(t *testing.T) {
	assert.Equal(t, "", tidy(" \n\t ", 10))
	assert.Equal(t, "a b c", tidy("  a\r\n b\x00\x07c  ", 10))
	assert.Equal(t, "abcde...", tidy("abcdefgh", 5))
	assert.Equal(t, "ééé...", tidy("éééééé", 3))
	assert.Equal(t, "abcde", tidy("abcde", 5))
}
