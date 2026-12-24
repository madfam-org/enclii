package asciiart

import (
	"fmt"
	"strings"
)

// Profile is how much colour a terminal can show.
type Profile int

const (
	// NoColour prints the glyphs alone.
	NoColour Profile = iota
	// ANSI256 uses the 256-colour palette most terminals have.
	ANSI256
	// TrueColour uses 24-bit colour.
	TrueColour
)

// DetectProfile decides how to colour output from whether it goes to a
// terminal and from the environment. Colour is off when the output is not a
// terminal, when NO_COLOR is set to anything (https://no-color.org), and for
// TERM=dumb. COLORTERM=truecolor or 24bit selects 24-bit colour.
func DetectProfile(isTerminal bool, getenv func(string) string) Profile {
	if !isTerminal || getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return NoColour
	}
	switch strings.ToLower(getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return TrueColour
	}
	return ANSI256
}

// DetectScheme guesses the terminal's ground. Terminals that set COLORFGBG
// say which background colour they use; 7 and 15 are the light ones. Anything
// else, and no hint at all, is taken as dark.
func DetectScheme(getenv func(string) string) Scheme {
	fields := strings.Split(getenv("COLORFGBG"), ";")
	switch fields[len(fields)-1] {
	case "7", "15":
		return Light
	}
	return Dark
}

// ANSI renders the canvas for a terminal: one line per row, without trailing
// spaces and without a final newline. Painted glyphs are bold in their
// colour; a lit cell is filled with its colour.
func (c Canvas) ANSI(p Profile, s Scheme) string {
	if p == NoColour {
		rows := c.Rows()
		for y := range rows {
			rows[y] = strings.TrimRight(rows[y], " ")
		}
		return strings.Join(rows, "\n")
	}

	ground := DarkGround
	if s == Light {
		ground = LightGround
	}
	var b strings.Builder
	for y, runs := range c.Runs() {
		if y > 0 {
			b.WriteByte('\n')
		}
		// Drop the unpainted spaces that end a row.
		if last := len(runs) - 1; last >= 0 && runs[last].Key == 0 {
			runs[last].Text = strings.TrimRight(runs[last].Text, " ")
		}
		for _, run := range runs {
			colour, painted := colourOf[run.Key]
			switch {
			case !painted:
				b.WriteString(run.Text)
			case colour.Lit:
				b.WriteString("\x1b[1;" + sgr(p, 38, ground) + ";" + sgr(p, 48, colour.on(s)) + "m" + run.Text + "\x1b[0m")
			default:
				b.WriteString("\x1b[1;" + sgr(p, 38, colour.on(s)) + "m" + run.Text + "\x1b[0m")
			}
		}
	}
	return b.String()
}

// sgr is the colour part of an escape sequence: layer is 38 for the glyph
// and 48 for the cell behind it.
func sgr(p Profile, layer int, c RGB) string {
	if p == TrueColour {
		r, g, b := c.split()
		return fmt.Sprintf("%d;2;%d;%d;%d", layer, r, g, b)
	}
	return fmt.Sprintf("%d;5;%d", layer, xterm256(c))
}

// xterm256 is the entry of the 256-colour palette nearest to c: one of the
// 216 cube colours (16 to 231) or one of the 24 greys (232 to 255).
func xterm256(c RGB) int {
	r, g, b := c.split()
	levels := [6]int{0, 95, 135, 175, 215, 255}
	nearest := func(v int) int {
		best := 0
		for i, level := range levels {
			if abs(v-level) < abs(v-levels[best]) {
				best = i
			}
		}
		return best
	}
	ri, gi, bi := nearest(r), nearest(g), nearest(b)
	cube := 16 + 36*ri + 6*gi + bi
	cubeDistance := square(r-levels[ri]) + square(g-levels[gi]) + square(b-levels[bi])

	grey := (r + g + b) / 3
	step := (grey - 8 + 5) / 10
	if step < 0 {
		step = 0
	}
	if step > 23 {
		step = 23
	}
	level := 8 + 10*step
	if square(r-level)+square(g-level)+square(b-level) < cubeDistance {
		return 232 + step
	}
	return cube
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func square(v int) int { return v * v }
