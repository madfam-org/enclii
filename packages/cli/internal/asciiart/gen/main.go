// Command gen writes the drawings as a TypeScript module for the dashboard.
// It is run by `go generate ./internal/asciiart`.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

func main() {
	out := flag.String("out", "", "file to write")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "gen: -out is required")
		os.Exit(2)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, []byte(asciiart.TypeScript()), 0o644); err != nil { // #nosec G306 -- a source file, readable like the rest of the repository
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}
