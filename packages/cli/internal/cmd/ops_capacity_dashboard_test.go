package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func TestCapacityDashboard(t *testing.T) {
	in := effectiveFixture(t)
	const name = "</script><script>alert(1)</script>"
	in.Data.Nodes[0].Name = name
	in.Data.Pods[0].Node = name
	data, err := json.Marshal(in)
	require.NoError(t, err)
	topology, volumes := string(data), placementFixture
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req operationRequest
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || !req.DryRun {
			t.Error("expected a dry run")
			return
		}
		switch r.URL.Path {
		case "/v1/ops/inventory/topology":
			fmt.Fprint(w, topology)
		case "/v1/ops/inventory/volumes":
			fmt.Fprint(w, volumes)
		default:
			t.Error("unexpected read")
		}
	}))
	defer server.Close()
	run := func(path string) error {
		c := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		c.SetArgs([]string{"capacity", "dashboard", "--output", path})
		return c.Execute()
	}
	file := filepath.Join(t.TempDir(), "report.html")
	require.NoError(t, run(file))
	info, err := os.Stat(file)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	page, err := os.ReadFile(file)
	require.NoError(t, err)
	for _, needle := range []string{"__SNAPSHOT__", "__WORDMARK__", name, "private-four", "rep-7"} {
		require.NotContains(t, string(page), needle)
	}
	require.Contains(t, string(page), `\u003c/script\u003e`)
	require.Equal(t, 1, strings.Count(string(page), "</script>"))
	require.Contains(t, string(page), "default-src 'none'")
	require.ErrorIs(t, run(file), os.ErrExist)
	require.Error(t, run("-"))
	volumes = "{}"
	require.Error(t, run(file+".partial"))
	require.NoFileExists(t, file+".partial")
	topology = capacityFixture
	volumes = placementFixture
	require.ErrorContains(t, run(file+".old"), "effective requests unavailable")
	require.NoFileExists(t, file+".old")
}

// The snapshot is drawn in Enclii's ASCII language (DESIGN.md).
func TestCapacityPage_FollowsTheVisualLanguage(t *testing.T) {
	for _, c := range []struct{ property, colour string }{
		{"accent", "lamp-green"}, {"warn", "lamp-amber"}, {"loss", "lamp-red"},
		{"steel", "steel"}, {"dim", "dim"}, {"cyan", "cyan"}, {"blue", "blue"}, {"violet", "violet"},
	} {
		require.Contains(t, capacityPage, "--"+c.property+": "+asciiart.ColourNamed(c.colour).Dark.Hex()+";")
	}
	require.Contains(t, capacityPage, "--ground: "+asciiart.DarkGround.Hex()+";")
	// The wordmark is spans too, so no rule may reach every span of the header.
	require.NotContains(t, capacityPage, "header span {")
	for _, departure := range []string{"border-radius", "box-shadow", "system-ui", "sans-serif", "<svg"} {
		require.NotContains(t, capacityPage, departure)
	}
}
