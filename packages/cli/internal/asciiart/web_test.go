package asciiart

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const repoRoot = "../../../.."

// Every web application draws from checked-in copies. If this fails, run
// `go generate ./internal/asciiart` in packages/cli and commit the result.
func TestWebFilesAreCurrent(t *testing.T) {
	if _, err := os.Stat(filepath.Join(repoRoot, WebApps[0].Dir)); os.IsNotExist(err) {
		t.Skip("the web applications are not part of this checkout")
	}
	files, err := WebFiles(repoRoot)
	require.NoError(t, err)
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(repoRoot, name))
		if assert.NoError(t, err, "a generated file is missing") {
			assert.Equal(t, want, string(got), "%s is out of date", name)
		}
	}
}

func TestWebFiles_EveryApplicationGetsTheArtTheRulesAndTheComponents(t *testing.T) {
	if _, err := os.Stat(filepath.Join(repoRoot, WebApps[0].Dir)); os.IsNotExist(err) {
		t.Skip("the web applications are not part of this checkout")
	}
	files, err := WebFiles(repoRoot)
	require.NoError(t, err)
	assert.Len(t, files, 1+2+(len(WebApps)-1)*(2+len(webComponents)), "the email wordmark, then each application; the dashboard holds the components' source, so it gets no copy")
	docs := files["apps/docs-site/src/components/ascii-art/ascii-art.tsx"]
	assert.Contains(t, docs, `from "@site/src/lib/utils"`)
	assert.NotContains(t, docs, `"@/`)
}

func TestWebFiles_ReportsAMissingComponent(t *testing.T) {
	root := t.TempDir()
	for _, app := range WebApps[:2] {
		require.NoError(t, os.MkdirAll(filepath.Join(root, app.Dir), 0o755))
	}
	_, err := WebFiles(root)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestStylesheet(t *testing.T) {
	for _, app := range WebApps {
		css := app.Stylesheet()
		light, rest, found := strings.Cut(css, "\n}\n")
		require.True(t, found, app.Dir)
		dark, rules, found := strings.Cut(rest, "\n}\n")
		require.True(t, found, app.Dir)

		assert.Contains(t, light, "--ascii-ground: "+app.Ground+";")
		assert.Contains(t, light, "--ascii-glow: none;", "nothing glows by day")
		for _, c := range Palette {
			assert.Contains(t, light, "--ascii-"+c.Name+": "+c.Light.Hex()+";", app.Dir)
			assert.Contains(t, dark, "--ascii-"+c.Name+": "+c.Dark.Hex()+";", app.Dir)
			assert.Contains(t, rules, ".ascii-"+c.Name+" { color: var(--ascii-"+c.Name+"); }", app.Dir)
		}
		// The frame is drawn in the scheme's dim.
		assert.Contains(t, light, "stroke='%237f9288'")
		assert.Contains(t, dark, "stroke='%235b6b74'")
		assert.NotContains(t, css, "%3Ctext", "Chrome 156 drops the edges of a frame made of SVG text")
	}
}

// The rules hold the language's promises: square, flat but for a lit lamp,
// and still for a reader who asked for less motion.
func TestRules(t *testing.T) {
	assert.Contains(t, rulesCSS, "border-radius: 0 !important;")
	assert.Equal(t, 1, strings.Count(rulesCSS, "box-shadow"))

	// The only colours are the palette's, by name.
	assert.Empty(t, regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindAllString(rulesCSS, -1))

	still := regexp.MustCompile(`(?s)@media \(prefers-reduced-motion: no-preference\) \{\n.*?\n\}\n`).ReplaceAllString(rulesCSS, "")
	assert.NotContains(t, still, "animation:", "motion runs only where the reader has not asked for less")

	// Rows differ in length, so centring them would shear a drawing, and
	// Tailwind's text-* utilities set a line-height after this rule.
	art := regexp.MustCompile(`(?s)\.ascii-art \{(.*?)\}`).FindString(rulesCSS)
	assert.Contains(t, art, "text-align: left;")
	assert.Contains(t, art, "line-height: 1.2 !important;")
	assert.Contains(t, art, "white-space: pre;")
}

func TestColourNamed(t *testing.T) {
	assert.Equal(t, "#00ff9d", ColourNamed("lamp-green").Dark.Hex())
	assert.Panics(t, func() { ColourNamed("chartreuse") })
}

func TestEmailHTML(t *testing.T) {
	got := EmailHTML(Sprite{Glyphs: []string{"# <"}, Paint: []string{"g  "}})
	assert.Contains(t, got, `<span style="color:#009c62;">#</span>`, "the day colour, on the span itself")
	assert.Contains(t, got, "&lt;")
	assert.NotContains(t, got, "class=")
}
