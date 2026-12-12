package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const placementFixture = `{"status":"succeeded","data":{"synced_at":"2026-12-01T00:00:00Z","summary":{"total":7},"volumes":[
 {"name":"private-one","state":"attached","replica_count_target":2,"attached_to_node":"consumer-only","replicas":[
  {"name":"rep-1","node":"node-b","running":true},{"name":"rep-2","node":"node-b","running":true},{"name":"rep-3","node":"node-a","running":false}]},
 {"name":"private-two","state":"attached","replica_count_target":2,"replicas":[
  {"name":"rep-4","node":"node-a","running":true},{"name":"rep-5","node":"node-b","running":true}]},
 {"name":"private-three","state":"detached","replica_count_target":1,"replicas":[{"name":"rep-6","node":"node-a","running":false}]},
 {"name":"private-four","state":"detached","replica_count_target":2,"replicas":[]},
 {"name":"private-five","state":"attached","replica_count_target":2,"replicas":[
  {"name":"rep-7","node":"node-a","running":true},{"name":"rep-8","node":"","running":true}]},
 {"name":"private-six","state":"attached","replica_count_target":1,"replicas":[{"name":"rep-9","node":"node-b","running":false}]},
 {"name":"private-seven","state":"creating","replica_count_target":0,"replicas":[]}
]}}`

func TestReplicaPlacementCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ops/inventory/volumes" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("unexpected inventory request")
		}
		var req operationRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || !req.DryRun || req.Operation != "ops.inventory.volumes" {
			t.Error("expected a read-only operation")
		}
		fmt.Fprint(w, placementFixture)
	}))
	defer server.Close()
	for _, asJSON := range []bool{true, false} {
		cmd := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		out := new(bytes.Buffer)
		cmd.SetOut(out)
		cmd.SetArgs([]string{"storage", "replica-placement", fmt.Sprintf("--json=%t", asJSON)})
		require.NoError(t, cmd.Execute())
		require.NotContains(t, out.String(), "private-")
		require.NotContains(t, out.String(), "rep-1")
		require.NotContains(t, out.String(), "consumer-only")
		if !asJSON {
			require.Contains(t, out.String(), "ASSIGNED HOSTS")
			require.Contains(t, out.String(), "node-b")
			continue
		}
		var got placementReport
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		require.Equal(t, 7, got.Volumes)
		require.Equal(t, 2, got.AttachedUnknown)
		require.Equal(t, 1, got.DetachedUnknown)
		require.Equal(t, 1, got.Other)
		require.Equal(t, []placementLoss{
			{Host: "node-a", AttachedHere: 2, DetachedHere: 1, Detached: 1},
			{Host: "node-b", AttachedHere: 2, Attached: 1},
		}, got.Loss)
		require.Contains(t, got.Groups, placementGroup{"attached", 2, 2, 1, 0, 1})
		require.Contains(t, got.Groups, placementGroup{"attached", 2, 2, 2, 0, 1})
		require.Contains(t, got.Groups, placementGroup{"attached", 2, 1, 1, 1, 1})
	}
}

func TestReplicaPlacementMultiHostDependencies(t *testing.T) {
	const volumes = `{"status":"succeeded","data":{"synced_at":"2026-12-01T00:00:00Z","summary":{"total":2},"volumes":[
      {"name":"vol-1","state":"attached","replica_count_target":2,"replicas":[
        {"name":"a","node":"node-b","running":true},{"name":"b","node":"node-a","running":true}]},
      {"name":"vol-2","state":"detached","replica_count_target":2,"replicas":[
        {"name":"c","node":"node-b","running":false},{"name":"d","node":"node-a","running":false}]}
    ]}}`
	var in placementInput
	require.NoError(t, json.Unmarshal([]byte(volumes), &in))
	got, err := summarizePlacement(in)
	require.NoError(t, err)
	require.Equal(t, []placementLoss{
		{Host: "node-a", AttachedHere: 1, DetachedHere: 1},
		{Host: "node-b", AttachedHere: 1, DetachedHere: 1},
	}, got.Loss)
}

func TestReplicaPlacementRejectsIncompleteInventory(t *testing.T) {
	for _, pair := range [][2]string{
		{"succeeded", "partial"}, {"synced_at", "missing"}, {`"total":7`, `"total":6`},
		{"private-two", "private-one"}, {"rep-2", "rep-1"}, {"replica_count_target", "missing"},
		{`"running":true`, `"running":null`}, {`"replicas":[]`, `"replicas":null`}, {"node-b", `node\nb`},
	} {
		var input placementInput
		require.NoError(t, json.Unmarshal([]byte(strings.Replace(placementFixture, pair[0], pair[1], 1)), &input))
		_, err := summarizePlacement(input)
		require.Error(t, err, pair)
	}
}

func TestReplicaPlacementRejectsFlagsAndPrivateErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-value", http.StatusForbidden)
	}))
	defer server.Close()
	for _, arg := range []string{"--apply", "--namespace=x", "unexpected", "--json"} {
		c := newOpsStorageReplicaPlacementCommand(&config.Config{APIEndpoint: server.URL})
		c.SetArgs([]string{arg})
		c.SilenceErrors = true
		c.SilenceUsage = true
		err := c.Execute()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-value")
		if arg == "--json" {
			require.ErrorContains(t, err, "inventory unavailable")
		}
	}
}
