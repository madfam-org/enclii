package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPostgresBackupsReadOnly(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req operationRequest
		if r.Method != "POST" || r.URL.Path != "/v1/ops/storage/postgres-backups" ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.Operation != "ops.storage.postgres-backups" || !req.DryRun ||
			len(req.Scope) != 1 || req.Scope["namespace"] != "demo" || len(req.Args) != 1 || req.Args["target"] != "demo-db" {
			t.Error("unexpected backup request")
		}
		_, _ = w.Write([]byte(`{"status":"succeeded","dry_run":true,"data":{"status":"unknown"}}`))
	}))
	defer server.Close()
	for i, args := range [][]string{{"demo-db", "-n", "demo", "--json"}, {"demo-db"}, {"-n", "demo"}, {"demo-db", "extra", "-n", "demo"}, {"demo-db", "-n", "demo", "--apply"}, {"demo-db", "-n", "demo", "--project", "x"}} {
		c := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		c.SetArgs(append([]string{"storage", "postgres-backups"}, args...))
		err := c.Execute()
		if i == 0 {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
	require.Equal(t, int32(1), requests.Load())
}
