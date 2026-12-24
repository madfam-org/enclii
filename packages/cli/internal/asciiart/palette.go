package asciiart

import "fmt"

// RGB is a colour as 0xRRGGBB.
type RGB uint32

// Hex is the colour as a CSS value, such as "#00ff9d".
func (c RGB) Hex() string { return fmt.Sprintf("#%06x", uint32(c)) }

func (c RGB) split() (r, g, b int) {
	return int(c >> 16 & 0xff), int(c >> 8 & 0xff), int(c & 0xff)
}

// Colour is one paint key: what it is for and its value on a dark and on a
// light ground.
type Colour struct {
	Key  byte
	Name string // the token name, as in the CSS custom property --ascii-<name>
	Use  string
	Dark RGB
	// Light is brighter than text could be on a light ground. The art is
	// decorative, so it is held to 3:1 against the ground, not 4.5:1.
	Light RGB
	// Lit marks the keys of a lit lamp: the cell is filled with the colour
	// and the glyph drawn in the ground colour.
	Lit bool
}

// LampPlaceholder is the paint key of a lamp whose colour is not decided yet.
// A page repaints it with one of the lit keys before drawing.
const LampPlaceholder = 'L'

// Palette is every paint key, in the order the documentation lists them.
//
// Green, amber and red, plain or lit, belong to status: a signal lamp, or a
// mark that says whether something passed. No scenery uses them, so on any
// page they are the one thing that says how it went. Brand green is the
// exception the wordmark keeps.
var Palette = []Colour{
	{Key: 's', Name: "steel", Use: "structure: housings, rails, outlines", Dark: 0x8a9ca6, Light: 0x51635b},
	{Key: 'd', Name: "dim", Use: "unlit lamps, distant stars, sleepers", Dark: 0x5b6b74, Light: 0x7f9288},
	{Key: 'c', Name: "cyan", Use: "glass, light beams, clouds", Dark: 0x39e0e0, Light: 0x008fa6},
	{Key: 'b', Name: "blue", Use: "livery, flowers", Dark: 0x5cabff, Light: 0x1668f2},
	{Key: 'v', Name: "violet", Use: "livery, flowers, stars", Dark: 0xb792ff, Light: 0x7a45e6},
	{Key: 'm', Name: "moss", Use: "plants", Dark: 0x4fae6b, Light: 0x3f8f52},
	{Key: 'y', Name: "gold", Use: "the sun", Dark: 0xffd166, Light: 0xad8200},
	{Key: 'g', Name: "lamp-green", Use: "status: clear, passed; also the brand green of the wordmark", Dark: 0x00ff9d, Light: 0x009c62},
	{Key: 'a', Name: "lamp-amber", Use: "status: wait", Dark: 0xffb347, Light: 0xd67400},
	{Key: 'r', Name: "lamp-red", Use: "status: stop, failed", Dark: 0xff5c5c, Light: 0xe5283f},
	{Key: 'G', Name: "lamp-green", Use: "a lit green lamp", Dark: 0x00ff9d, Light: 0x009c62, Lit: true},
	{Key: 'A', Name: "lamp-amber", Use: "a lit amber lamp", Dark: 0xffb347, Light: 0xd67400, Lit: true},
	{Key: 'R', Name: "lamp-red", Use: "a lit red lamp", Dark: 0xff5c5c, Light: 0xe5283f, Lit: true},
}

// Ground and ink are the colours a lit cell and an unpainted glyph use.
const (
	DarkGround  RGB = 0x0b0e13
	LightGround RGB = 0xf2f7f4
	DarkInk     RGB = 0xe4efe9
	LightInk    RGB = 0x0b1a14
)

var colourOf = func() map[byte]Colour {
	byKey := make(map[byte]Colour, len(Palette))
	for _, c := range Palette {
		byKey[c.Key] = c
	}
	return byKey
}()

// ColourNamed returns the palette colour with a token name, such as
// "lamp-green". It panics on a name the palette does not have.
func ColourNamed(name string) Colour {
	for _, c := range Palette {
		if c.Name == name {
			return c
		}
	}
	panic("asciiart: no colour named " + name)
}

// Scheme is the ground a drawing is shown on.
type Scheme int

const (
	Dark Scheme = iota
	Light
)

func (c Colour) on(s Scheme) RGB {
	if s == Light {
		return c.Light
	}
	return c.Dark
}
