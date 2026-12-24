package asciiart

import (
	"html"
	"html/template"
	"strings"
)

type cell struct {
	glyph byte
	paint byte
}

// Canvas is a fixed grid of cells that sprites are drawn onto.
type Canvas [][]cell

// NewCanvas returns an empty canvas.
func NewCanvas(width, height int) Canvas {
	c := make(Canvas, height)
	for y := range c {
		c[y] = make([]cell, width)
		for x := range c[y] {
			c[y][x] = cell{glyph: ' '}
		}
	}
	return c
}

// Of returns a canvas that holds exactly one sprite.
func Of(s Sprite) Canvas {
	c := NewCanvas(s.Width(), s.Height())
	c.Draw(s, 0, 0)
	return c
}

// Draw places a sprite with its top left corner at column x, row y. Spaces in
// the sprite are transparent; cells that fall outside the canvas are dropped.
func (c Canvas) Draw(s Sprite, x, y int) {
	for dy, row := range s.Glyphs {
		if y+dy < 0 || y+dy >= len(c) {
			continue
		}
		for dx := 0; dx < len(row); dx++ {
			if row[dx] == ' ' || x+dx < 0 || x+dx >= len(c[y+dy]) {
				continue
			}
			c[y+dy][x+dx] = cell{glyph: row[dx], paint: s.paintAt(dx, dy)}
		}
	}
}

// Sprite returns what is drawn on the canvas as one sprite, so a composed
// picture can be drawn again or exported.
func (c Canvas) Sprite() Sprite {
	s := Sprite{Glyphs: c.Rows(), Paint: make([]string, len(c))}
	for y, row := range c {
		line := make([]byte, len(row))
		for x, cell := range row {
			line[x] = ' '
			if _, known := colourOf[cell.paint]; known && cell.glyph != ' ' {
				line[x] = cell.paint
			}
		}
		s.Paint[y] = string(line)
	}
	return s
}

// Rows returns the canvas as text, one string per row, without colour.
func (c Canvas) Rows() []string {
	rows := make([]string, len(c))
	for y, row := range c {
		line := make([]byte, len(row))
		for x, cell := range row {
			line[x] = cell.glyph
		}
		rows[y] = string(line)
	}
	return rows
}

// Run is a stretch of one row in a single colour. Key is 0 for default ink.
type Run struct {
	Text string
	Key  byte
}

// Runs groups each row into runs of equally painted glyphs. A space inside a
// run takes the run's colour, so a painted stretch is one piece; a painted run
// stops at its last glyph, so a filled cell such as a lit lamp is no wider
// than what is drawn in it.
func (c Canvas) Runs() [][]Run {
	rows := make([][]Run, len(c))
	for y, row := range c {
		for x := 0; x < len(row); {
			key := paintKey(row[x])
			end := x
			for end < len(row) {
				next := paintKey(row[end])
				if row[end].glyph == ' ' {
					next = key
				}
				if next != key {
					break
				}
				end++
			}
			text := glyphs(row[x:end])
			if key != 0 {
				text = strings.TrimRight(text, " ")
				end = x + len(text)
			}
			rows[y] = append(rows[y], Run{Text: text, Key: key})
			x = end
		}
	}
	return rows
}

// paintKey is a cell's colour: 0 for a space, for default ink, and for a key
// the palette does not have.
func paintKey(c cell) byte {
	if c.glyph == ' ' {
		return 0
	}
	if _, known := colourOf[c.paint]; !known {
		return 0
	}
	return c.paint
}

func glyphs(cells []cell) string {
	text := make([]byte, len(cells))
	for i, c := range cells {
		text[i] = c.glyph
	}
	return string(text)
}

// Class is the CSS class a page gives a run painted with key: the key itself,
// and "lit" before the lower-case key for a lit lamp.
func Class(key byte) string {
	colour, known := colourOf[key]
	switch {
	case !known:
		return ""
	case colour.Lit:
		return "lit " + strings.ToLower(string([]byte{key}))
	default:
		return string([]byte{key})
	}
}

// HTML renders the canvas for a <pre>: one line per row, each painted run in
// a span whose class is Class of its key, and every glyph HTML-escaped.
func (c Canvas) HTML() template.HTML {
	var b strings.Builder
	for y, runs := range c.Runs() {
		if y > 0 {
			b.WriteByte('\n')
		}
		for _, run := range runs {
			text := html.EscapeString(run.Text)
			if run.Key == 0 {
				b.WriteString(text)
			} else {
				b.WriteString(`<span class="` + Class(run.Key) + `">` + text + `</span>`)
			}
		}
	}
	return template.HTML(b.String()) // #nosec G203 -- built from the embedded drawings, each glyph escaped above
}
