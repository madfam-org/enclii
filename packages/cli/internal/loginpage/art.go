package loginpage

import (
	"html"
	"html/template"
	"strings"
)

// The pages are illustrated with ASCII art that is painted cell by cell. A
// sprite is a block of glyphs with a parallel paint map: the character at the
// same row and column of paint names the colour of that glyph. Every glyph is
// 7-bit ASCII, so the art lines up in any monospace font the browser falls
// back to; nothing here depends on a font having box-drawing characters.
//
// Paint keys:
//
//	s steel (structure)   c cyan     b blue    v violet
//	m moss (plants)       y gold (the sun)     d dim (unlit, far away)
//	g green               a amber              r red
//	G A R                 the lit lamp, in green, amber or red
//	. or space            default ink
//
// Bright green, amber and red, and the '@' glyph, belong to the signal lamp:
// no other drawing uses them, so the lamp is the one thing on the page that
// says how the login went.
type sprite struct {
	glyphs []string
	paint  []string
}

// paintClass maps a paint key to the CSS class that colours it.
var paintClass = map[byte]string{
	's': "s", 'c': "c", 'b': "b", 'v': "v", 'm': "m", 'y': "y", 'd': "d",
	'g': "g", 'a': "a", 'r': "r",
	'G': "lit g", 'A': "lit a", 'R': "lit r",
}

func (s sprite) width() int {
	w := 0
	for _, row := range s.glyphs {
		if len(row) > w {
			w = len(row)
		}
	}
	return w
}

type cell struct {
	glyph byte
	paint byte
}

// canvas is a fixed grid of cells that sprites are drawn onto.
type canvas [][]cell

func newCanvas(width, height int) canvas {
	c := make(canvas, height)
	for y := range c {
		c[y] = make([]cell, width)
		for x := range c[y] {
			c[y][x] = cell{glyph: ' '}
		}
	}
	return c
}

// draw places a sprite with its top left corner at column x, row y. Spaces in
// the sprite are transparent; cells that fall outside the canvas are dropped.
func (c canvas) draw(s sprite, x, y int) {
	for dy, row := range s.glyphs {
		if y+dy < 0 || y+dy >= len(c) {
			continue
		}
		for dx := 0; dx < len(row); dx++ {
			if row[dx] == ' ' || x+dx < 0 || x+dx >= len(c[y+dy]) {
				continue
			}
			var p byte
			if dy < len(s.paint) && dx < len(s.paint[dy]) {
				p = s.paint[dy][dx]
			}
			c[y+dy][x+dx] = cell{glyph: row[dx], paint: p}
		}
	}
}

// html renders the canvas for a <pre>: one line per row, runs of equally
// painted glyphs wrapped in one span, and every glyph HTML-escaped.
func (c canvas) html() template.HTML {
	var b strings.Builder
	for y, row := range c {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := 0; x < len(row); {
			class := paintClass[row[x].paint]
			if row[x].glyph == ' ' {
				class = ""
			}
			end := x
			var run strings.Builder
			for end < len(row) {
				next := paintClass[row[end].paint]
				if row[end].glyph == ' ' {
					// A space inside a run takes the run's colour.
					next = class
				}
				if next != class {
					break
				}
				run.WriteByte(row[end].glyph)
				end++
			}
			// A painted run stops at its last glyph: the spaces after it are
			// left unpainted, so a filled cell such as the lit lamp is no
			// wider than what is drawn in it.
			text := run.String()
			if class != "" {
				text = strings.TrimRight(text, " ")
				end = x + len(text)
			}
			if class == "" {
				b.WriteString(html.EscapeString(text))
			} else {
				b.WriteString(`<span class="` + class + `">` + html.EscapeString(text) + `</span>`)
			}
			x = end
		}
	}
	return template.HTML(b.String()) // #nosec G203 -- built from the constant sprites in this file, each glyph escaped above
}

// Scene geometry, in character cells.
const (
	sceneWidth  = 50
	sceneHeight = 10
	trainX      = 0
	signalX     = 41
)

// wordmark is the Enclii name in block letters. The l stands a row taller
// than the dots of the two i's and has a foot, so "lii" does not read as three
// i's. Its colours are not hand painted: see brandMark.
var wordmark = sprite{glyphs: []string{
	`                        ##`,
	`                        ##  ##  ##`,
	`                        ##`,
	` ####   #####    ####   ##  ##  ##`,
	`##  ##  ##  ##  ##      ##  ##  ##`,
	`######  ##  ##  ##      ##  ##  ##`,
	`##      ##  ##  ##      ##  ##  ##`,
	` ####   ##  ##   ####   ### ##  ##`,
}}

// bandPaint paints a sprite with diagonal bands, each bandWidth columns wide
// and leaning one column per row, cycling through keys. With wholeRuns, every
// unbroken run of glyphs takes the band its first cell falls in, so a stroke
// is never split between two colours.
func bandPaint(s sprite, keys string, bandWidth int, wholeRuns bool) sprite {
	painted := sprite{glyphs: s.glyphs, paint: make([]string, len(s.glyphs))}
	for y, row := range s.glyphs {
		line := make([]byte, len(row))
		for x := range line {
			if wholeRuns && x > 0 && row[x] != ' ' && row[x-1] != ' ' {
				line[x] = line[x-1]
				continue
			}
			line[x] = keys[((x+y)/bandWidth)%len(keys)]
		}
		painted.paint[y] = string(line)
	}
	return painted
}

// brandMark is the wordmark in bands of the brand hues.
func brandMark() sprite {
	return bandPaint(wordmark, "gcbv", 6, true)
}

// train is an electric locomotive in Enclii livery, facing right. The body
// is filled so it reads as a solid shape; trainLivery paints the fill.
var train = sprite{
	glyphs: []string{
		`           __/\__`,
		`.=========/======\=========.__`,
		`|##[  ][  ][  ]##|# enclii ###'=.`,
		`|################|###############\`,
		`|================|================)`,
		`'-(o)=(o)-----------------(o)=(o)-'`,
	},
	paint: []string{
		`           ssssss`,
		`ssssssssssssssssssssssssssssss`,
		`s##c  cc  cc  c##s#        ###sss`,
		`s################s###############s`,
		`sccccccccccccccccsccccccccccccccccs`,
		`sssssssssssssssssssssssssssssssssss`,
	},
}

// trainLivery replaces the '#' marks in the train's paint map with bands of
// blue and violet, so the body is coloured without painting it by hand.
func trainLivery() sprite {
	bands := bandPaint(train, "bbv", 4, false)
	painted := sprite{glyphs: train.glyphs, paint: make([]string, len(train.paint))}
	for y, row := range train.paint {
		line := []byte(row)
		for x := range line {
			if line[x] == '#' && x < len(bands.paint[y]) {
				line[x] = bands.paint[y][x]
			}
		}
		painted.paint[y] = string(line)
	}
	return painted
}

// headlight is drawn in front of the train when it has a clear road.
var headlight = sprite{
	glyphs: []string{`==- -`},
	paint:  []string{`ccccc`},
}

// aspect is what the signal shows.
type aspect int

const (
	aspectDark  aspect = iota // no lamp lit: nothing is waiting for this signal
	aspectGreen               // proceed
	aspectAmber               // wait
	aspectRed                 // stop
)

// signal draws a three-lamp colour-light signal: red on top, amber in the
// middle, green at the bottom. The lit lamp differs by position and glyph as
// well as by colour, so the aspect does not depend on telling hues apart.
func signal(a aspect) sprite {
	s := sprite{
		glyphs: []string{`.-------.`},
		paint:  []string{`sssssssss`},
	}
	for _, lamp := range []struct {
		lit bool
		key string
	}{{a == aspectRed, "R"}, {a == aspectAmber, "A"}, {a == aspectGreen, "G"}} {
		if lamp.lit {
			s.glyphs = append(s.glyphs, `| (@@@) |`)
			s.paint = append(s.paint, `s `+strings.Repeat(lamp.key, 5)+` s`)
		} else {
			s.glyphs = append(s.glyphs, `| (   ) |`)
			s.paint = append(s.paint, `s ddddd s`)
		}
	}
	s.glyphs = append(s.glyphs, `'---+---'`, `    |`, `    |`, `    |`, `   _|_`)
	s.paint = append(s.paint, `sssssssss`, `    s`, `    s`, `    s`, `   sss`)
	return s
}

// night is the sky of the dark scheme: a full moon and stars. Below its
// first row the sky stays left of the signal, which is drawn over it.
var night = sprite{
	glyphs: []string{
		`    .        +          .              *        .`,
		`         *                .-.`,
		`  +              .       (   )      +`,
		`        .                 '-'    .`,
	},
	paint: []string{
		`    d        c          d              v        d`,
		`         v`,
		`  c              d                  c`,
		`        d                        d`,
	},
}

// day is the sky of the light scheme: the sun and a cloud.
var day = sprite{
	glyphs: []string{
		`    \ | /              .--.`,
		`   - (O) -          .-(    ).`,
		`    / | \          (___.__)__)`,
	},
	paint: []string{
		`    y y y              cccc`,
		`   y yyy y          ccc    cc`,
		`    y y y          ccccccccccc`,
	},
}

// scene is the illustration for one page: a sky and a signal that stand
// still, and a train that is its own layer so the page can roll it in.
type scene struct {
	Night template.HTML // stars, for the dark scheme
	Day   template.HTML // clouds, for the light scheme
	Still template.HTML // the signal
	Train template.HTML // empty when the scene has no train
}

func newScene(a aspect, withTrain bool) scene {
	layer := func(draw func(canvas)) template.HTML {
		c := newCanvas(sceneWidth, sceneHeight)
		draw(c)
		return c.html()
	}
	sc := scene{
		Night: layer(func(c canvas) { c.draw(night, 0, 0) }),
		Day:   layer(func(c canvas) { c.draw(day, 0, 0) }),
		Still: layer(func(c canvas) {
			sig := signal(a)
			c.draw(sig, signalX, sceneHeight-len(sig.glyphs))
		}),
	}
	if withTrain {
		sc.Train = layer(func(c canvas) {
			livery := trainLivery()
			c.draw(livery, trainX, sceneHeight-len(livery.glyphs))
			if a == aspectGreen {
				c.draw(headlight, trainX+livery.width()+1, sceneHeight-3)
			}
		})
	}
	return sc
}

// The track runs the full width of the window, so it is rendered far wider
// than any column and clipped by the page.
const trackColumns = 480

func repeatTo(pattern string, n int) string {
	return strings.Repeat(pattern, n/len(pattern)+1)[:n]
}

// track is the rail, the sleepers under it, and the grass and flowers that
// grow along the ballast.
func track() template.HTML {
	rows := []struct{ glyphs, paint string }{
		{`=`, `s`},
		{`_|__|_`, `d`},
		{`  ,   .;.    ,,   *   ,;   ,    v;,   ,.   *   ,  `, `  m   mmm    mm   v   mm   m    mmm   mm   b   m  `},
	}
	strip := sprite{}
	for _, row := range rows {
		strip.glyphs = append(strip.glyphs, repeatTo(row.glyphs, trackColumns))
		strip.paint = append(strip.paint, repeatTo(row.paint, trackColumns))
	}
	c := newCanvas(trackColumns, len(rows))
	c.draw(strip, 0, 0)
	return c.html()
}
