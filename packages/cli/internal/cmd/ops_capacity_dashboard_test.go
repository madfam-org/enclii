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
	for _, needle := range []string{"__SNAPSHOT__", name, "private-four", "rep-7"} {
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
