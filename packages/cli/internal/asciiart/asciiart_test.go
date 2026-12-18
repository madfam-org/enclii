package asciiart

import (
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEveryDrawingLoads(t *testing.T) {
	assert.Equal(t, []string{"buffer", "day", "headlight", "lamp", "mark", "night", "signal", "track", "train", "wordmark"}, Names())
	for _, name := range Names() {
		s, err := Load(name)
		require.NoError(t, err, name)
		assert.Positive(t, s.Height(), name)
		assert.Positive(t, s.Width(), name)
		assert.Equal(t, s, MustLoad(name))
	}
	_, err := Load("nothing")
	assert.EqualError(t, err, `asciiart: no drawing named "nothing"`)
	assert.Panics(t, func() { MustLoad("nothing") })
}

func TestParse(t *testing.T) {
	s, err := Parse("A comment.\n\nglyphs\n|  ab   \n|c\npaint\n|  s\n\nmore words\n")
	require.NoError(t, err)
	assert.Equal(t, Sprite{Glyphs: []string{"  ab", "c"}, Paint: []string{"  s"}}, s)
	assert.Equal(t, 4, s.Width())
	assert.Equal(t, 2, s.Height())

	// A row keeps everything after its first '|', including another '|'.
	s, err = Parse("glyphs\n||x|\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"|x|"}, s.Glyphs)
}

func TestParse_Refuses(t *testing.T) {
	for text, want := range map[string]string{
		"just words\n":                       "no glyph rows",
		"|row\n":                             `line 1: a row before "glyphs" or "paint"`,
		"glyphs\n|caf\xc3\xa9\n":             `glyph row 1 column 4: 'Ã' is not printable ASCII`,
		"glyphs\n|a\tb\n":                    `glyph row 1 column 2: '\t' is not printable ASCII`,
		"glyphs\n|ab\npaint\n|sz\n":          `paint row 1 column 2: unknown paint key 'z'`,
		"glyphs\n|ab\npaint\n|sss\n":         "paint row 1 is wider than its glyphs",
		"glyphs\n|ab\npaint\n|s\n|s\n":       "2 paint rows for 1 glyph rows",
		"bands gc\nglyphs\n|ab\n":            `cannot read the rule "bands gc"`,
		"bands gc 0\nglyphs\n|ab\n":          `cannot read the rule "bands gc 0"`,
		"bands gc 2 stripes\nglyphs\n|ab\n":  `cannot read the rule "bands gc 2 stripes"`,
		"fill ## gc 2\nglyphs\n|ab\n":        `cannot read the rule "fill ## gc 2"`,
		"fill # gc wide\nglyphs\n|ab\n":      `cannot read the rule "fill # gc wide"`,
		"bands gz 2\nglyphs\n|abcd\n":        `paint row 1 column 3: unknown paint key 'z'`,
		"glyphs\n|ab\npaint\n|#s\n":          `paint row 1 column 1: unknown paint key '#'`,
		"fill # gc 2\nglyphs\n|ab\npaint\n|": "",
	} {
		_, err := Parse(text)
		if want == "" {
			assert.NoError(t, err, text)
			continue
		}
		assert.EqualError(t, err, want, text)
	}
}

func TestBandPaint(t *testing.T) {
	s := Sprite{Glyphs: []string{"aaaaaa", "a aa a"}}
	assert.Equal(t, []string{"ggccgg", "gccggc"}, BandPaint(s, "gc", 2, false).Paint)
	// With whole runs, each unbroken run takes the band its first cell is in.
	assert.Equal(t, []string{"gggggg", "gcccgc"}, BandPaint(s, "gc", 2, true).Paint)
}

func TestWordmark_NoStrokeIsSplitBetweenTwoColours(t *testing.T) {
	mark := MustLoad("wordmark")
	colours := map[byte]bool{}
	for y, row := range mark.Glyphs {
		for x := 0; x < len(row); x++ {
			if row[x] == ' ' {
				continue
			}
			colours[mark.Paint[y][x]] = true
			if x > 0 && row[x-1] != ' ' {
				assert.Equal(t, mark.Paint[y][x-1], mark.Paint[y][x], "row %d col %d", y, x)
			}
		}
	}
	assert.Equal(t, map[byte]bool{'g': true, 'c': true, 'b': true, 'v': true}, colours)
}

func TestTrain_FillRuleReplacesEveryMark(t *testing.T) {
	train := MustLoad("train")
	body := 0
	for y, row := range train.Paint {
		assert.NotContains(t, row, "#", "paint row %d", y)
		for x := 0; x < len(row); x++ {
			if train.Glyphs[y][x] == '#' {
				assert.Contains(t, "bv", string(row[x]), "row %d col %d", y, x)
				body++
			}
		}
	}
	assert.Positive(t, body)
}

func TestLitSignal(t *testing.T) {
	for key, row := range map[byte]int{'R': 1, 'A': 2, 'G': 3} {
		s := LitSignal(key)
		for y := 1; y <= 3; y++ {
			if y == row {
				assert.Equal(t, "| (@@@) |", s.Glyphs[y], "%c row %d", key, y)
				assert.Equal(t, "s "+strings.Repeat(string([]byte{key}), 5)+" s", s.Paint[y])
			} else {
				assert.Equal(t, "| (   ) |", s.Glyphs[y], "%c row %d", key, y)
			}
		}
	}
	// Unlit, it is the signal drawing itself (a canvas pads its rows).
	dark := LitSignal(0)
	for y, row := range MustLoad("signal").Glyphs {
		assert.Equal(t, row, strings.TrimRight(dark.Glyphs[y], " "), "row %d", y)
	}
	for _, row := range dark.Paint {
		assert.False(t, strings.ContainsAny(row, "GAR"))
	}
}

func TestCanvas_SpriteRoundTrips(t *testing.T) {
	train := MustLoad("train")
	again := Of(Of(train).Sprite())
	assert.Equal(t, Of(train).HTML(), again.HTML())
}

func TestRepaint(t *testing.T) {
	lamp := MustLoad("lamp")
	assert.Equal(t, []string{"LLLLL"}, lamp.Paint)
	assert.Equal(t, []string{"RRRRR"}, lamp.Repaint(LampPlaceholder, 'R').Paint)
	assert.Equal(t, []string{"LLLLL"}, lamp.Paint, "the original is untouched")
}

func TestTile(t *testing.T) {
	s := Sprite{Glyphs: []string{"=", "ab ", "", "xyz"}, Paint: []string{"s", "d"}}
	tiled := s.Tile(7)
	assert.Equal(t, []string{"=======", "ab ab a", "", "xyzxyzx"}, tiled.Glyphs)
	assert.Equal(t, []string{"sssssss", "d  d  d", "", "       "}, tiled.Paint)
}

func TestCanvas_DrawClipsAndKeepsSpacesTransparent(t *testing.T) {
	c := NewCanvas(4, 2)
	c.Draw(Sprite{Glyphs: []string{"####", "####"}}, 0, 0)
	c.Draw(Sprite{Glyphs: []string{"a a", "bbbbbbbb", "cccc"}}, 2, 0)
	c.Draw(Sprite{Glyphs: []string{"zz"}}, -1, 1)
	assert.Equal(t, []string{"##a#", "z#bb"}, c.Rows())
}

func TestCanvas_HTMLEscapesGlyphsAndGroupsRuns(t *testing.T) {
	c := NewCanvas(8, 2)
	c.Draw(Sprite{Glyphs: []string{`<&> "'`, `ab  cd`}, Paint: []string{`rrr ss`, `gg  gg`}}, 1, 0)

	// Spaces inside a run are painted with it; spaces after it are not.
	assert.Equal(t, ` <span class="r">&lt;&amp;&gt;</span> <span class="s">&#34;&#39;</span> `+"\n"+` <span class="g">ab  cd</span> `, string(c.HTML()))
	assert.Equal(t, []Run{{" ", 0}, {"ab  cd", 'g'}, {" ", 0}}, c.Runs()[1])
}

func TestCanvas_UnknownAndDefaultPaintIsInk(t *testing.T) {
	c := Of(Sprite{Glyphs: []string{"abcd"}, Paint: []string{".L s"}})
	assert.Equal(t, `abc<span class="s">d</span>`, string(c.HTML()))
}

func TestClass(t *testing.T) {
	assert.Equal(t, "s", Class('s'))
	assert.Equal(t, "lit g", Class('G'))
	assert.Equal(t, "lit r", Class('R'))
	assert.Equal(t, "", Class('L'))
	assert.Equal(t, "", Class(0))
}

func TestPalette(t *testing.T) {
	keys := map[byte]bool{}
	for _, c := range Palette {
		assert.False(t, keys[c.Key], "key %q is listed twice", c.Key)
		keys[c.Key] = true
		assert.NotEmpty(t, c.Name)
		assert.NotEmpty(t, c.Use)
		assert.Regexp(t, `^#[0-9a-f]{6}$`, c.Dark.Hex())
		// Art is held to 3:1 against its ground in both schemes.
		assert.GreaterOrEqual(t, contrast(c.Dark, DarkGround), 3.0, "%s on dark", c.Name)
		assert.GreaterOrEqual(t, contrast(c.Light, LightGround), 3.0, "%s on light", c.Name)
	}
	assert.False(t, keys[LampPlaceholder])
	assert.Equal(t, "#00ff9d", colourOf['g'].Dark.Hex())
	assert.Equal(t, colourOf['g'].Dark, colourOf['G'].Dark, "a lit lamp is the same hue as its plain key")
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b RGB) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(c RGB) float64 {
	channel := func(v int) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	r, g, b := c.split()
	return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestANSI_NoColourIsThePlainDrawing(t *testing.T) {
	c := Of(MustLoad("wordmark"))
	plain := c.ANSI(NoColour, Dark)
	lines := strings.Split(plain, "\n")
	require.Len(t, lines, 8)
	assert.Equal(t, "                        ##", lines[0])
	assert.Equal(t, " ####   ##  ##   ####   ### ##  ##", lines[7])
	assert.NotContains(t, plain, "\x1b")
	for _, line := range lines {
		assert.Equal(t, strings.TrimRight(line, " "), line)
	}
}

func TestANSI_ColourNeverMovesAGlyph(t *testing.T) {
	for _, name := range Names() {
		c := Of(MustLoad(name))
		plain := c.ANSI(NoColour, Dark)
		for _, p := range []Profile{ANSI256, TrueColour} {
			for _, s := range []Scheme{Dark, Light} {
				coloured := c.ANSI(p, s)
				assert.Equal(t, plain, ansi.ReplaceAllString(coloured, ""), "%s profile %d scheme %d", name, p, s)
				assert.Equal(t, strings.Count(coloured, "\x1b[1;"), strings.Count(coloured, "\x1b[0m"), "%s: every colour is reset", name)
			}
		}
	}
}

func TestANSI_Sequences(t *testing.T) {
	c := Of(Sprite{Glyphs: []string{"ab cd  ", "(@)"}, Paint: []string{"ss .c", "GGG"}})

	assert.Equal(t,
		"\x1b[1;38;2;138;156;166mab\x1b[0m c\x1b[1;38;2;57;224;224md\x1b[0m\n"+
			"\x1b[1;38;2;11;14;19;48;2;0;255;157m(@)\x1b[0m",
		c.ANSI(TrueColour, Dark))
	assert.Equal(t,
		"\x1b[1;38;2;81;99;91mab\x1b[0m c\x1b[1;38;2;0;143;166md\x1b[0m\n"+
			"\x1b[1;38;2;242;247;244;48;2;0;156;98m(@)\x1b[0m",
		c.ANSI(TrueColour, Light))
	assert.Equal(t,
		"\x1b[1;38;5;109mab\x1b[0m c\x1b[1;38;5;80md\x1b[0m\n"+
			"\x1b[1;38;5;233;48;5;49m(@)\x1b[0m",
		c.ANSI(ANSI256, Dark))
}

func TestXterm256(t *testing.T) {
	for colour, want := range map[RGB]int{
		0x000000: 16,
		0xffffff: 231,
		0xff0000: 196,
		0x00ff00: 46,
		0x0000ff: 21,
		0x808080: 244,
		0x121212: 233,
		0x5f87af: 67,
		0x00ff9d: 49,
		0x8a9ca6: 109,
	} {
		assert.Equal(t, want, xterm256(colour), colour.Hex())
	}
}

func TestDetectProfile(t *testing.T) {
	env := func(pairs ...string) func(string) string {
		return func(key string) string {
			for i := 0; i+1 < len(pairs); i += 2 {
				if pairs[i] == key {
					return pairs[i+1]
				}
			}
			return ""
		}
	}
	assert.Equal(t, ANSI256, DetectProfile(true, env()))
	assert.Equal(t, ANSI256, DetectProfile(true, env("TERM", "xterm-256color")))
	assert.Equal(t, TrueColour, DetectProfile(true, env("COLORTERM", "truecolor")))
	assert.Equal(t, TrueColour, DetectProfile(true, env("COLORTERM", "24bit")))
	assert.Equal(t, NoColour, DetectProfile(false, env("COLORTERM", "truecolor")), "not a terminal")
	assert.Equal(t, NoColour, DetectProfile(true, env("COLORTERM", "truecolor", "NO_COLOR", "1")))
	assert.Equal(t, NoColour, DetectProfile(true, env("NO_COLOR", "0")), "any value of NO_COLOR turns colour off")
	assert.Equal(t, NoColour, DetectProfile(true, env("TERM", "dumb")))
}

func TestDetectScheme(t *testing.T) {
	for value, want := range map[string]Scheme{"": Dark, "15;0": Dark, "0;15": Light, "0;default;7": Light, "12;8": Dark, "junk": Dark} {
		assert.Equal(t, want, DetectScheme(func(string) string { return value }), value)
	}
}

func TestTypeScript(t *testing.T) {
	ts := TypeScript()
	assert.True(t, strings.HasPrefix(ts, "// Code generated by packages/cli/internal/asciiart/gen. DO NOT EDIT.\n"))
	assert.Contains(t, ts, `  "steel": { dark: "#8a9ca6", light: "#51635b" },`)
	assert.Equal(t, 1, strings.Count(ts, `"lamp-green":`), "a lit key adds no second palette entry")
	assert.Contains(t, ts, `export type AsciiColour = "steel" | "dim" | "cyan" | "blue" | "violet" | "moss" | "gold" | "lamp-green" | "lamp-amber" | "lamp-red";`)
	for _, name := range append(Names(), "signalGreen", "signalAmber", "signalRed") {
		assert.Contains(t, ts, "export const "+name+": AsciiSprite = {", name)
	}
	assert.Contains(t, ts, `["(@@@)", "lamp-red", true]`, "a lit lamp is exported as a lit run")
	assert.Contains(t, ts, `    [["`+strings.Repeat(" ", 24)+`", ""], ["##", "lamp-green"]],`, "the first row of the wordmark")
	assert.Contains(t, ts, `["\\", "steel"]`, "a backslash is escaped")
	assert.Equal(t, ts, TypeScript(), "the output is deterministic")
}

// The dashboard draws from a checked-in copy of TypeScript(). If this fails,
// run `go generate ./internal/asciiart` in packages/cli and commit the result.
func TestGeneratedTypeScriptIsCurrent(t *testing.T) {
	const generated = "../../../../apps/switchyard-ui/lib/ascii-art/art.generated.ts"
	if _, err := os.Stat("../../../../apps/switchyard-ui"); os.IsNotExist(err) {
		t.Skip("the dashboard is not part of this checkout")
	}
	onDisk, err := os.ReadFile(generated)
	require.NoError(t, err, "the dashboard's generated art module is missing")
	assert.Equal(t, TypeScript(), string(onDisk), "the dashboard's art module is out of date")
}
