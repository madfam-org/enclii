package cmd

import (
	"io"
	"os"

	"golang.org/x/term"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

// banner is the Enclii wordmark for a terminal, with a blank line after it.
// It is empty when out is not a terminal, so piped and captured output stays
// exactly what it was. On a terminal it is coloured unless NO_COLOR is set or
// TERM is "dumb".
func banner(out io.Writer, getenv func(string) string) string {
	file, isFile := out.(*os.File)
	if !isFile || !term.IsTerminal(int(file.Fd())) {
		return ""
	}
	return renderBanner(asciiart.DetectProfile(true, getenv), asciiart.DetectScheme(getenv))
}

func renderBanner(profile asciiart.Profile, scheme asciiart.Scheme) string {
	return asciiart.Of(asciiart.MustLoad("wordmark")).ANSI(profile, scheme) + "\n\n"
}
