// Package asciiart is Enclii's coloured ASCII art: the drawings themselves, as
// plain-text files under art/, and the code that loads, composes and renders
// them for a web page or a terminal.
//
// A sprite is a block of glyphs with a parallel paint map: the character at
// the same row and column of the paint map names the colour of that glyph.
// Every glyph is 7-bit ASCII, so a drawing lines up in any monospace font and
// needs no box-drawing characters.
//
// The art files are the one source for every surface. The dashboard reads
// them through a generated TypeScript module; see Export and the gen command.
package asciiart

import (
	"embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed art/*.art
var artFiles embed.FS

// Sprite is one drawing: rows of glyphs and, in the same positions, the paint
// key of each glyph. A paint row may be shorter than its glyph row; cells it
// does not reach, and cells painted ' ' or '.', take the default ink.
type Sprite struct {
	Glyphs []string
	Paint  []string
}

// Width is the length of the sprite's longest row.
func (s Sprite) Width() int {
	w := 0
	for _, row := range s.Glyphs {
		if len(row) > w {
			w = len(row)
		}
	}
	return w
}

// Height is the number of rows.
func (s Sprite) Height() int { return len(s.Glyphs) }

// paintAt is the paint key of one cell, or 0 where the map has none.
func (s Sprite) paintAt(x, y int) byte {
	if y < len(s.Paint) && x < len(s.Paint[y]) {
		return s.Paint[y][x]
	}
	return 0
}

// Repaint returns a copy in which every cell painted from is painted to.
func (s Sprite) Repaint(from, to byte) Sprite {
	out := Sprite{Glyphs: s.Glyphs, Paint: make([]string, len(s.Paint))}
	for y, row := range s.Paint {
		out.Paint[y] = strings.ReplaceAll(row, string([]byte{from}), string([]byte{to}))
	}
	return out
}

// LampInset is how many columns inside the signal housing a lit lamp sits.
const LampInset = 2

// lampRows says which row of the signal each lit key lights: red on top,
// amber in the middle, green at the bottom.
var lampRows = map[byte]int{'R': 1, 'A': 2, 'G': 3}

// LitSignal returns the signal with one lamp lit. key is 'R', 'A' or 'G'; any
// other key returns the signal with no lamp lit. The lit lamp differs from an
// unlit one by position and glyph as well as by colour, so the aspect does
// not depend on telling hues apart.
func LitSignal(key byte) Sprite {
	c := Of(MustLoad("signal"))
	if row, lit := lampRows[key]; lit {
		c.Draw(MustLoad("lamp").Repaint(LampPlaceholder, key), LampInset, row)
	}
	return c.Sprite()
}

// Tile returns a sprite of the given width in which every row is its own
// pattern repeated. Rows may have different periods, as the rail, the
// sleepers and the grass of a track do.
func (s Sprite) Tile(width int) Sprite {
	out := Sprite{Glyphs: make([]string, len(s.Glyphs)), Paint: make([]string, len(s.Glyphs))}
	for y, row := range s.Glyphs {
		if row == "" {
			continue
		}
		paint := ""
		if y < len(s.Paint) {
			paint = s.Paint[y]
		}
		paint += strings.Repeat(" ", len(row)-len(paint))
		out.Glyphs[y] = repeatTo(row, width)
		out.Paint[y] = repeatTo(paint, width)
	}
	return out
}

func repeatTo(pattern string, n int) string {
	return strings.Repeat(pattern, n/len(pattern)+1)[:n]
}

// Names lists the drawings that can be loaded.
func Names() []string {
	entries, err := artFiles.ReadDir("art")
	if err != nil {
		panic(err) // the directory is embedded; it cannot be missing
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), ".art"))
	}
	return names
}

// Load reads one drawing by name, painted as its file says.
func Load(name string) (Sprite, error) {
	data, err := artFiles.ReadFile("art/" + name + ".art")
	if err != nil {
		return Sprite{}, fmt.Errorf("asciiart: no drawing named %q", name)
	}
	s, err := Parse(string(data))
	if err != nil {
		return Sprite{}, fmt.Errorf("asciiart: %s.art: %w", name, err)
	}
	return s, nil
}

// MustLoad is Load for the drawings built into the binary, which the tests
// check; it panics on one that does not parse.
func MustLoad(name string) Sprite {
	s, err := Load(name)
	if err != nil {
		panic(err)
	}
	return s
}

// Parse reads the art file format.
//
// A line that starts with '|' is a row of the current section; the row is
// everything after that first '|', so leading spaces count and trailing ones
// do not have to be kept. The line "glyphs" or "paint" starts a section.
// Two more lines paint by rule instead of by hand:
//
//	bands <keys> <width> [runs]   paint the whole drawing with diagonal bands
//	fill <mark> <keys> <width>    replace the cells painted <mark> with bands
//
// Any other line is commentary.
func Parse(text string) (Sprite, error) {
	var s Sprite
	var rules [][]string
	section := ""
	for number, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case strings.HasPrefix(line, "|"):
			row := line[1:]
			switch section {
			case "glyphs":
				s.Glyphs = append(s.Glyphs, row)
			case "paint":
				s.Paint = append(s.Paint, row)
			default:
				return Sprite{}, fmt.Errorf("line %d: a row before \"glyphs\" or \"paint\"", number+1)
			}
		case line == "glyphs" || line == "paint":
			section = line
		case strings.HasPrefix(line, "bands ") || strings.HasPrefix(line, "fill "):
			rules = append(rules, strings.Fields(line))
		}
	}
	if len(s.Glyphs) == 0 {
		return Sprite{}, fmt.Errorf("no glyph rows")
	}
	for _, rule := range rules {
		painted, err := applyRule(s, rule)
		if err != nil {
			return Sprite{}, err
		}
		s = painted
	}
	return s, validate(s)
}

func applyRule(s Sprite, rule []string) (Sprite, error) {
	bad := fmt.Errorf("cannot read the rule %q", strings.Join(rule, " "))
	switch rule[0] {
	case "bands":
		if len(rule) < 3 || len(rule) > 4 || (len(rule) == 4 && rule[3] != "runs") {
			return Sprite{}, bad
		}
		width, err := strconv.Atoi(rule[2])
		if err != nil || width < 1 {
			return Sprite{}, bad
		}
		return BandPaint(s, rule[1], width, len(rule) == 4), nil
	case "fill":
		if len(rule) != 4 || len(rule[1]) != 1 {
			return Sprite{}, bad
		}
		width, err := strconv.Atoi(rule[3])
		if err != nil || width < 1 {
			return Sprite{}, bad
		}
		bands := BandPaint(s, rule[2], width, false)
		out := Sprite{Glyphs: s.Glyphs, Paint: make([]string, len(s.Paint))}
		for y, row := range s.Paint {
			line := []byte(row)
			for x := range line {
				if line[x] == rule[1][0] && x < len(bands.Paint[y]) {
					line[x] = bands.Paint[y][x]
				}
			}
			out.Paint[y] = string(line)
		}
		return out, nil
	}
	return Sprite{}, bad
}

// BandPaint paints a sprite with diagonal bands, each width columns wide and
// leaning one column per row, cycling through keys. With wholeRuns, every
// unbroken run of glyphs takes the band its first cell falls in, so a stroke
// is never split between two colours.
func BandPaint(s Sprite, keys string, width int, wholeRuns bool) Sprite {
	out := Sprite{Glyphs: s.Glyphs, Paint: make([]string, len(s.Glyphs))}
	for y, row := range s.Glyphs {
		line := make([]byte, len(row))
		for x := range line {
			if wholeRuns && x > 0 && row[x] != ' ' && row[x-1] != ' ' {
				line[x] = line[x-1]
				continue
			}
			line[x] = keys[((x+y)/width)%len(keys)]
		}
		out.Paint[y] = string(line)
	}
	return out
}

// validate holds a drawing to the rules every surface relies on.
func validate(s Sprite) error {
	if len(s.Paint) > len(s.Glyphs) {
		return fmt.Errorf("%d paint rows for %d glyph rows", len(s.Paint), len(s.Glyphs))
	}
	for y, row := range s.Glyphs {
		for x := 0; x < len(row); x++ {
			if row[x] < ' ' || row[x] > '~' {
				return fmt.Errorf("glyph row %d column %d: %q is not printable ASCII", y+1, x+1, row[x])
			}
		}
	}
	for y, row := range s.Paint {
		if len(row) > len(s.Glyphs[y]) {
			return fmt.Errorf("paint row %d is wider than its glyphs", y+1)
		}
		for x := 0; x < len(row); x++ {
			key := row[x]
			if key == ' ' || key == '.' || key == LampPlaceholder {
				continue
			}
			if _, known := colourOf[key]; !known {
				return fmt.Errorf("paint row %d column %d: unknown paint key %q", y+1, x+1, key)
			}
		}
	}
	return nil
}
