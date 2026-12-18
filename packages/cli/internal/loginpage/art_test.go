package loginpage

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var tag = regexp.MustCompile(`<[^>]+>`)

// grid turns a rendered layer back into its rows of glyphs.
func grid(layer string) []string {
	return strings.Split(html.UnescapeString(tag.ReplaceAllString(layer, "")), "\n")
}

func allSprites() map[string]sprite {
	return map[string]sprite{
		"wordmark":  wordmark,
		"brandMark": brandMark(),
		"train":     trainLivery(),
		"headlight": headlight,
		"night":     night,
		"day":       day,
		"dark":      signal(aspectDark),
		"green":     signal(aspectGreen),
		"amber":     signal(aspectAmber),
		"red":       signal(aspectRed),
	}
}

// Pure ASCII keeps the drawings aligned in whichever monospace font the
// browser has, and every painted cell must name a colour the page defines.
func TestSprites_AreASCIIAndPaintedWithKnownColours(t *testing.T) {
	for name, s := range allSprites() {
		require.NotEmpty(t, s.glyphs, name)
		assert.LessOrEqual(t, len(s.paint), len(s.glyphs), "%s: no paint row without glyphs", name)
		for y, row := range s.glyphs {
			for x := 0; x < len(row); x++ {
				assert.True(t, row[x] >= ' ' && row[x] <= '~', "%s row %d col %d: %q is not printable ASCII", name, y, x, row[x])
			}
		}
		for y, row := range s.paint {
			assert.LessOrEqual(t, len(row), len(s.glyphs[y]), "%s row %d: paint is wider than the glyphs", name, y)
			for x := 0; x < len(row) && x < len(s.glyphs[y]); x++ {
				if row[x] == ' ' || row[x] == '.' {
					continue
				}
				_, known := paintClass[row[x]]
				assert.True(t, known, "%s row %d col %d: unknown paint key %q", name, y, x, row[x])
			}
		}
	}
}

func TestCanvas_EscapesGlyphsAndGroupsRuns(t *testing.T) {
	c := newCanvas(8, 2)
	c.draw(sprite{glyphs: []string{`<&> "'`, `ab  cd`}, paint: []string{`rrr ss`, `gg  gg`}}, 1, 0)
	out := string(c.html())

	// Spaces inside a run are painted with it; spaces after it are not.
	assert.Equal(t, ` <span class="r">&lt;&amp;&gt;</span> <span class="s">&#34;&#39;</span> `+"\n"+` <span class="g">ab  cd</span> `, out)
	assert.Equal(t, []string{` <&> "' `, ` ab  cd `}, grid(out))
}

func TestCanvas_DrawClipsAndKeepsSpacesTransparent(t *testing.T) {
	c := newCanvas(4, 2)
	c.draw(sprite{glyphs: []string{"####", "####"}}, 0, 0)
	c.draw(sprite{glyphs: []string{"a a", "bbbbbbbb", "cccc"}}, 2, 0)
	c.draw(sprite{glyphs: []string{"zz"}}, -1, 1)
	assert.Equal(t, []string{"##a#", "z#bb"}, grid(string(c.html())))
}

func TestScene_LayersShareOneGridAndNeverCollide(t *testing.T) {
	for _, a := range []aspect{aspectDark, aspectGreen, aspectAmber, aspectRed} {
		sc := newScene(a, true)
		layers := map[string][]string{
			"night": grid(string(sc.Night)),
			"day":   grid(string(sc.Day)),
			"still": grid(string(sc.Still)),
			"train": grid(string(sc.Train)),
		}
		for name, rows := range layers {
			require.Len(t, rows, sceneHeight, name)
			for y, row := range rows {
				assert.Len(t, row, sceneWidth, "%s row %d", name, y)
			}
		}

		// The layers are stacked on the page, so a cell drawn by two of them
		// would show one glyph through another. Night and day are never
		// shown together.
		pairs := [][2]string{{"night", "still"}, {"night", "train"}, {"day", "still"}, {"day", "train"}, {"still", "train"}}
		for _, pair := range pairs {
			for y := 0; y < sceneHeight; y++ {
				for x := 0; x < sceneWidth; x++ {
					if layers[pair[0]][y][x] != ' ' && layers[pair[1]][y][x] != ' ' {
						t.Errorf("aspect %d: %s and %s both draw row %d col %d", a, pair[0], pair[1], y, x)
					}
				}
			}
		}
	}
}

func TestScene_NothingIsCutOffByTheCanvas(t *testing.T) {
	livery := trainLivery()
	assert.LessOrEqual(t, trainX+livery.width()+headlight.width(), sceneWidth)
	assert.LessOrEqual(t, len(livery.glyphs), sceneHeight)
	for _, a := range []aspect{aspectDark, aspectGreen, aspectAmber, aspectRed} {
		sig := signal(a)
		assert.LessOrEqual(t, signalX+sig.width(), sceneWidth)
		assert.LessOrEqual(t, len(sig.glyphs), sceneHeight)
	}
	assert.LessOrEqual(t, night.width(), sceneWidth)
	assert.LessOrEqual(t, day.width(), sceneWidth)
}

func TestScene_WithoutTrain(t *testing.T) {
	assert.Empty(t, newScene(aspectRed, false).Train)
	assert.NotEmpty(t, newScene(aspectRed, true).Train)
}

// The lit lamp is told apart by its position and glyph, not only its colour.
func TestSignal_OneLampLitPerAspect(t *testing.T) {
	litRow := map[aspect]int{aspectRed: 1, aspectAmber: 2, aspectGreen: 3}
	for _, a := range []aspect{aspectDark, aspectGreen, aspectAmber, aspectRed} {
		s := signal(a)
		for y := 1; y <= 3; y++ {
			want := "(   )"
			if litRow[a] == y {
				want = "(@@@)"
			}
			assert.Contains(t, s.glyphs[y], want, "aspect %d lamp row %d", a, y)
		}
	}
}

func TestBrandMark_NeverSplitsAStrokeBetweenTwoColours(t *testing.T) {
	mark := brandMark()
	assert.Equal(t, wordmark.glyphs, mark.glyphs)
	colours := map[byte]bool{}
	for y, row := range mark.glyphs {
		for x := 1; x < len(row); x++ {
			if row[x] != ' ' && row[x-1] != ' ' {
				assert.Equal(t, mark.paint[y][x-1], mark.paint[y][x], "row %d col %d", y, x)
			}
			if row[x] != ' ' {
				colours[mark.paint[y][x]] = true
			}
		}
	}
	assert.Len(t, colours, 4, "all four brand hues are used")
}

// The lamp alone says how the login went: nothing else on the page is lit,
// drawn with '@', or painted in the lamp's green, amber or red.
func TestOnlyTheSignalUsesTheLampGlyphAndColours(t *testing.T) {
	for name, s := range allSprites() {
		isSignal := name == "dark" || name == "green" || name == "amber" || name == "red"
		for y, row := range s.glyphs {
			for x := 0; x < len(row); x++ {
				var key byte
				if y < len(s.paint) && x < len(s.paint[y]) {
					key = s.paint[y][x]
				}
				if isSignal || name == "wordmark" || name == "brandMark" {
					continue
				}
				assert.NotEqual(t, byte('@'), row[x], "%s row %d col %d", name, y, x)
				assert.NotContains(t, "garGAR", string([]byte{key}), "%s row %d col %d", name, y, x)
			}
		}
	}
	for _, row := range brandMark().paint {
		assert.NotContains(t, row, "G", "the wordmark is not lit")
	}
	assert.NotContains(t, string(track()), `class="g"`)
	assert.NotContains(t, string(track()), `class="a"`)
	assert.NotContains(t, string(track()), `class="r"`)
}

func TestTrack_IsWiderThanAnyWindow(t *testing.T) {
	rows := grid(string(track()))
	require.Len(t, rows, 3)
	for _, row := range rows {
		assert.Len(t, row, trackColumns)
	}
	assert.Equal(t, strings.Repeat("=", trackColumns), rows[0])
}
