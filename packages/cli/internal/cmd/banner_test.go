package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
)

func noEnv(string) string { return "" }

func TestBanner_OnlyOnATerminal(t *testing.T) {
	assert.Empty(t, banner(&bytes.Buffer{}, noEnv), "a buffer is not a terminal")

	file, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	assert.Empty(t, banner(file, noEnv), "a file is not a terminal")
}

func TestRenderBanner(t *testing.T) {
	plain := renderBanner(asciiart.NoColour, asciiart.Dark)
	lines := strings.Split(plain, "\n")
	require.Len(t, lines, 10, "eight rows, a blank line, and the end of the last line")
	assert.Equal(t, " ####   ##  ##   ####   ### ##  ##", lines[7])
	assert.Equal(t, []string{"", ""}, lines[8:])
	assert.NotContains(t, plain, "\x1b")

	coloured := renderBanner(asciiart.TrueColour, asciiart.Dark)
	assert.Contains(t, coloured, "\x1b[1;38;2;0;255;157m##\x1b[0m", "the l starts in brand green")
	assert.True(t, strings.HasSuffix(coloured, "\x1b[0m\n\n"))
}

// Captured output must not change: scripts read `enclii version`.
func TestVersionCommand_OutputIsUnchangedWhenNotATerminal(t *testing.T) {
	for _, env := range []string{"", "truecolor"} {
		t.Setenv("COLORTERM", env)
		var out bytes.Buffer
		cmd := NewVersionCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(nil)
		require.NoError(t, cmd.Execute())
		assert.Equal(t, "enclii version "+Version+"\nCommit:     "+Commit+"\nBuild date: "+BuildDate+"\n", out.String())
	}

	var out bytes.Buffer
	cmd := NewVersionCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--json"})
	require.NoError(t, cmd.Execute())
	assert.Equal(t, `{"version":"`+Version+`","commit":"`+Commit+`","build_date":"`+BuildDate+`"}`+"\n", out.String())
}
