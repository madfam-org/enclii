package loginpage

import (
	"html/template"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

// The pages are illustrated with Enclii's coloured ASCII art (package
// asciiart): a railway signal, a locomotive and a track, composed here into
// one scene per page.

// Scene geometry, in character cells.
const (
	sceneWidth  = 50
	sceneHeight = 10
	trainX      = 0
	signalX     = 41
)

// aspect is what the signal shows.
type aspect int

const (
	aspectDark  aspect = iota // no lamp lit: nothing is waiting for this signal
	aspectGreen               // proceed
	aspectAmber               // wait
	aspectRed                 // stop
)

// lampKeys is the paint key of the lit lamp for each aspect. The dark aspect
// has none.
var lampKeys = map[aspect]byte{aspectRed: 'R', aspectAmber: 'A', aspectGreen: 'G'}

// drawSignal draws the signal showing an aspect, with its top left corner at
// column x, row y.
func drawSignal(c asciiart.Canvas, a aspect, x, y int) {
	c.Draw(asciiart.LitSignal(lampKeys[a]), x, y)
}

// scene is the illustration for one page: a sky and a signal that stand
// still, and a train that is its own layer so the page can roll it in.
type scene struct {
	Night template.HTML // moon and stars, for the dark scheme
	Day   template.HTML // sun and cloud, for the light scheme
	Still template.HTML // the signal
	Train template.HTML // empty when the scene has no train
}

func newScene(a aspect, withTrain bool) scene {
	layer := func(draw func(asciiart.Canvas)) template.HTML {
		c := asciiart.NewCanvas(sceneWidth, sceneHeight)
		draw(c)
		return c.HTML()
	}
	signal := asciiart.MustLoad("signal")
	train := asciiart.MustLoad("train")
	sc := scene{
		Night: layer(func(c asciiart.Canvas) { c.Draw(asciiart.MustLoad("night"), 0, 0) }),
		Day:   layer(func(c asciiart.Canvas) { c.Draw(asciiart.MustLoad("day"), 0, 0) }),
		Still: layer(func(c asciiart.Canvas) { drawSignal(c, a, signalX, sceneHeight-signal.Height()) }),
	}
	if withTrain {
		sc.Train = layer(func(c asciiart.Canvas) {
			c.Draw(train, trainX, sceneHeight-train.Height())
			if a == aspectGreen {
				c.Draw(asciiart.MustLoad("headlight"), trainX+train.Width()+1, sceneHeight-3)
			}
		})
	}
	return sc
}

// The track runs the full width of the window, so it is rendered far wider
// than any column and clipped by the page.
const trackColumns = 480

// track is the rail, the sleepers under it, and the grass and flowers that
// grow along the ballast.
func track() template.HTML {
	return asciiart.Of(asciiart.MustLoad("track").Tile(trackColumns)).HTML()
}

// brandMark is the Enclii wordmark.
func brandMark() template.HTML {
	return asciiart.Of(asciiart.MustLoad("wordmark")).HTML()
}
