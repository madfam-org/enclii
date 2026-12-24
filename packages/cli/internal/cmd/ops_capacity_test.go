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

const capacityFixture = `{"status":"succeeded","data":{"synced_at":"2026-12-01T00:00:00Z","totals":{"nodes":1,"pods":2},
"pods":[{"phase":"Running"},{"phase":"Pending"}],"nodes":[{"name":"node-a","role":"worker","status":"Ready","taints":[],
"conditions":[{"type":"Ready","status":"True"},{"type":"DiskPressure","status":"False"}],
"labels":{"irrelevant":"private-value"},"allocatable":{"cpu_millicores":2000,"memory_bytes":4294967296,"pods":11},
"used":{"cpu_millicores":500,"memory_bytes":1073741824,"pod_count":1}}]}}`

func TestCapacityCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ops/inventory/topology" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("wrong inventory request")
		}
		var req operationRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || !req.DryRun || req.Operation != "ops.inventory.topology" {
			t.Error("expected a read-only operation")
		}
		fmt.Fprint(w, capacityFixture)
	}))
	defer server.Close()
	c := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
	buf := new(bytes.Buffer)
	c.SetOut(buf)
	c.SetArgs([]string{"capacity", "--json"})
	require.NoError(t, c.Execute())
	require.NotContains(t, buf.String(), "private-value")
	var got capacityResult
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	require.Equal(t, 1, got.Pending)
	require.Equal(t, int64(6), got.Fit) // min(10 CPU, 8 RAM, 7 slots) minus 1 surge
	require.Nil(t, findSubcommand(c, "capacity").Flags().Lookup("apply"))
}

func TestCapacityPerWorker(t *testing.T) {
	var input capacityInput
	require.NoError(t, json.Unmarshal([]byte(capacityFixture), &input))
	second := input.Data.Nodes[0]
	second.Name = "node-b"
	input.Data.Nodes = append(input.Data.Nodes, second)
	input.Data.Totals.Nodes = 2
	input.Data.Pods[1].Phase = "Running"
	for _, tt := range []struct {
		s    capacityScenario
		want int64
	}{
		{capacityScenario{25, 300, 128, 1}, 5}, // fractional CPU cannot be pooled
		{capacityScenario{25, 100, 1024, 1}, 3},
		{capacityScenario{100, 1, 1, 1}, 0},
		{capacityScenario{0, 1, 1, 0}, 20},
		{capacityScenario{25, 1, 1, 100}, 0},
	} {
		report, err := workerCapacity(input, tt.s)
		require.NoError(t, err)
		require.Equal(t, tt.want, report.Fit)
	}
}

func TestCapacityExclusions(t *testing.T) {
	for _, pair := range [][2]string{
		{"worker", "builder"}, {"worker", "control-plane"}, {"worker", "unknown"},
		{`"taints":[]`, `"taints":[{"effect":"PreferNoSchedule"}]`},
		{`"DiskPressure","status":"False"`, `"DiskPressure","status":"True"`},
		{`"Ready","status":"True"`, `"Ready","status":"Unknown"`},
		{`"status":"Ready"`, `"status":"NotReady"`},
	} {
		var in capacityInput
		require.NoError(t, json.Unmarshal([]byte(strings.Replace(capacityFixture, pair[0], pair[1], 1)), &in))
		got, err := workerCapacity(in, capacityScenario{25, 100, 256, 1})
		require.NoError(t, err)
		require.Zero(t, got.Eligible)
		require.Zero(t, got.Fit)
		require.NotEmpty(t, got.Nodes[0].Exclusion)
	}
}

func TestCapacityRefusesIncompleteEvidence(t *testing.T) {
	for _, pair := range [][2]string{
		{"succeeded", "unavailable"}, {"synced_at", "missing"}, {"500,", "null,"}, {"pod_count", "missing"},
		{`"nodes":1`, `"nodes":2`}, {"Running", "Pending"}, {"taints", "missing"}, {"conditions", "missing"},
	} {
		var in capacityInput
		require.NoError(t, json.Unmarshal([]byte(strings.Replace(capacityFixture, pair[0], pair[1], 1)), &in))
		_, err := workerCapacity(in, capacityScenario{25, 100, 256, 1})
		require.Error(t, err, pair)
	}
}
func TestCapacityCommandErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-value", http.StatusForbidden)
	}))
	defer server.Close()
	for _, arg := range []string{"--cpu-m=0", "--memory-mib=-1", "--reserve-percent=101", "--surge=-1", "--json"} {
		c := newOpsCapacityCommand(&config.Config{APIEndpoint: server.URL})
		c.SetArgs([]string{arg})
		c.SilenceUsage = true
		c.SilenceErrors = true
		err := c.Execute()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-value")
		if arg == "--json" {
			require.ErrorContains(t, err, "inventory unavailable")
		} else {
			require.ErrorContains(t, err, "reserve")
		}
	}
}
