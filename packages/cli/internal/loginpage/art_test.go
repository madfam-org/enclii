package loginpage

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

var tag = regexp.MustCompile(`<[^>]+>`)

// grid turns a rendered layer back into its rows of glyphs.
func grid(layer string) []string {
	return strings.Split(html.UnescapeString(tag.ReplaceAllString(layer, "")), "\n")
}

var allAspects = []aspect{aspectDark, aspectGreen, aspectAmber, aspectRed}

func TestScene_LayersShareOneGridAndNeverCollide(t *testing.T) {
	for _, a := range allAspects {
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
	train, signal := asciiart.MustLoad("train"), asciiart.MustLoad("signal")
	assert.LessOrEqual(t, trainX+train.Width()+1+asciiart.MustLoad("headlight").Width(), signalX)
	assert.LessOrEqual(t, train.Height(), sceneHeight)
	assert.LessOrEqual(t, signalX+signal.Width(), sceneWidth)
	assert.LessOrEqual(t, signal.Height(), sceneHeight)
	assert.LessOrEqual(t, asciiart.MustLoad("night").Width(), sceneWidth)
	assert.LessOrEqual(t, asciiart.MustLoad("day").Width(), sceneWidth)
}

func TestScene_WithoutTrain(t *testing.T) {
	assert.Empty(t, newScene(aspectRed, false).Train)
	assert.NotEmpty(t, newScene(aspectRed, true).Train)
}

// The lit lamp is told apart by its position and glyph, not only its colour.
func TestSignal_OneLampLitPerAspect(t *testing.T) {
	litRow := map[aspect]int{aspectRed: 1, aspectAmber: 2, aspectGreen: 3}
	litClass := map[aspect]string{aspectRed: "lit r", aspectAmber: "lit a", aspectGreen: "lit g"}
	for _, a := range allAspects {
		c := asciiart.NewCanvas(9, 9)
		drawSignal(c, a, 0, 0)
		rows := c.Rows()
		for y := 1; y <= 3; y++ {
			want := "| (   ) |"
			if litRow[a] == y {
				want = "| (@@@) |"
			}
			assert.Equal(t, want, rows[y], "aspect %d lamp row %d", a, y)
		}
		rendered := string(c.HTML())
		if class := litClass[a]; class != "" {
			assert.Equal(t, 1, strings.Count(rendered, `class="lit`), "aspect %d", a)
			assert.Contains(t, rendered, `<span class="`+class+`">(@@@)</span>`)
		} else {
			assert.NotContains(t, rendered, `class="lit`)
		}
	}
}

// The lamp alone says how the login went: no other drawing on the page is
// lit, drawn with '@', or painted in the lamp's green, amber or red. The
// wordmark keeps the brand green.
func TestOnlyTheSignalUsesTheLampGlyphAndColours(t *testing.T) {
	for _, name := range []string{"train", "headlight", "night", "day", "track", "signal", "buffer"} {
		s := asciiart.MustLoad(name)
		for y, row := range s.Glyphs {
			assert.NotContains(t, row, "@", "%s row %d", name, y)
		}
		for y, row := range s.Paint {
			assert.False(t, strings.ContainsAny(row, "garGARL"), "%s paint row %d uses a lamp colour: %q", name, y, row)
		}
	}
	for _, layer := range []string{string(track()), string(newScene(aspectDark, true).Train), string(newScene(aspectDark, true).Night), string(newScene(aspectDark, true).Day)} {
		for _, class := range []string{`class="g"`, `class="a"`, `class="r"`, `class="lit`} {
			assert.NotContains(t, layer, class)
		}
	}
	assert.NotContains(t, string(brandMark()), `class="lit`, "the wordmark is not lit")
}

func TestTrack_IsWiderThanAnyWindow(t *testing.T) {
	rows := grid(string(track()))
	require.Len(t, rows, 3)
	for _, row := range rows {
		assert.Len(t, row, trackColumns)
	}
	assert.Equal(t, strings.Repeat("=", trackColumns), rows[0])
}

// The tab icon is a lamp too: square, and in the palette's colours.
func TestFavicon_IsASquareLampInThePalette(t *testing.T) {
	for a, lamp := range map[aspect]string{aspectGreen: "00ff9d", aspectAmber: "ffb347", aspectRed: "ff5c5c", aspectDark: "5b6b74"} {
		icon := string(favicon(a))
		assert.Contains(t, icon, "fill='%230b0e13'", "the night ground")
		assert.Contains(t, icon, "fill='%23"+lamp+"'")
		assert.NotContains(t, icon, "rx=")
		assert.NotContains(t, icon, "circle")
	}
}
