package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAlertRulesReadOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req operationRequest
		if r.Method != "POST" || r.URL.Path != "/v1/ops/inventory/alert-rules" || json.NewDecoder(r.Body).Decode(&req) != nil || !req.DryRun || req.Operation != "ops.inventory.alert-rules" || len(req.Args) > 0 || len(req.Scope) > 0 {
			t.Error("unexpected request")
		}
		_, _ = w.Write([]byte(`{"status":"succeeded","dry_run":true,"data":{"status":"unknown"}}`))
	}))
	defer server.Close()
	for _, arg := range []string{"--json", "--apply", "other", "--namespace=data", "--query=up"} {
		c := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		c.SetArgs([]string{"inventory", "alert-rules", arg})
		err := c.Execute()
		if arg == "--json" {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
}
