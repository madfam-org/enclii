// Command gen writes the art, the stylesheet and the drawing components of
// every web application that shows Enclii's ASCII art (see
// asciiart.WebFiles). It is run by `go generate ./internal/asciiart`.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

func main() {
	root := flag.String("root", "", "the repository root")
	flag.Parse()
	if *root == "" {
		fmt.Fprintln(os.Stderr, "gen: -root is required")
		os.Exit(2)
	}
	if err := write(*root); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func write(root string) error {
	files, err := asciiart.WebFiles(root)
	if err != nil {
		return err
	}
	for name, text := range files {
		out := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, []byte(text), 0o644); err != nil { // #nosec G306 -- a source file, readable like the rest of the repository
			return err
		}
	}
	return nil
}
