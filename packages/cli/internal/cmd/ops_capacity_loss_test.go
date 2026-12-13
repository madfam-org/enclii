package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

func effectiveFixture(t *testing.T) capacityInput {
	t.Helper()
	var in capacityInput
	require.NoError(t, json.Unmarshal([]byte(capacityFixture), &in))
	cordoned := false
	in.Data.Nodes[0].Unschedulable = &cordoned
	in.Data.Pods[0].Node = "node-a"
	for i := range in.Data.Pods {
		cpu, mem := int64(700), int64(1<<30)
		in.Data.Pods[i].Effective = map[string]*int64{"cpu_millicores": &cpu, "memory_bytes": &mem}
	}
	return in
}

func TestCapacityBoundDemand(t *testing.T) {
	in := effectiveFixture(t)
	s := capacityScenario{25, 100, 256, 1}
	got, err := workerCapacity(in, s)
	require.NoError(t, err)
	require.True(t, got.Effective)
	require.Equal(t, capacityVector{700, 1 << 30, 1}, *got.Unassigned)
	require.Equal(t, int64(6), got.Fit)
	require.Equal(t, capacityVector{-700, -1 << 30, -1}, got.Loss[0].Raw)
	in.Data.Pods[1].Node = "node-a"
	for _, phase := range []string{"Pending", "Unknown", "Failed", "Succeeded"} {
		in.Data.Pods[1].Phase = phase
		got, err = workerCapacity(in, s)
		require.NoError(t, err)
		require.Zero(t, *got.Unassigned)
		if phase == "Pending" || phase == "Unknown" {
			require.Zero(t, got.Fit)
			require.Equal(t, capacityVector{1400, 2 << 30, 2}, got.Nodes[0].Requests)
		} else {
			require.Equal(t, int64(6), got.Fit)
		}
	}
	cordoned := true
	in.Data.Nodes[0].Unschedulable = &cordoned
	got, err = workerCapacity(in, s)
	require.NoError(t, err)
	require.Zero(t, got.Fit)
	require.Empty(t, got.Loss)
	require.Equal(t, "cordoned", got.Nodes[0].Exclusion)
}

func TestCapacityLossRetainsExcludedDemand(t *testing.T) {
	nodes := []capacityNode{
		{Name: "node-a", Role: "worker", Allocatable: capacityVector{2000, 4000, 10}, Requests: capacityVector{900, 1400, 4}, Balance: capacityVector{600, 1600, 3}},
		{Name: "node-b", Role: "worker", Allocatable: capacityVector{1000, 2000, 7}, Requests: capacityVector{800, 1500, 3}, Balance: capacityVector{-50, 0, 2}},
		{Name: "node-c", Role: "worker", Exclusion: "cordoned", Requests: capacityVector{100, 500, 1}},
		{Name: "node-d", Role: "builder", Exclusion: "non-worker", Requests: capacityVector{8000, 30000, 40}},
	}
	got, err := workerLossScenarios(nodes)
	require.NoError(t, err)
	require.Equal(t, []workerLoss{
		{"node-a", 1, capacityVector{-800, -1400, -1}, capacityVector{-1050, -1900, -3}},
		{"node-b", 1, capacityVector{200, 600, 2}, capacityVector{-300, -400, -1}},
	}, got)
	nodes[2].Requests.CPU = math.MaxInt64
	_, err = workerLossScenarios(nodes)
	require.Error(t, err)
}

func TestCapacityEffectiveRejectsPartial(t *testing.T) {
	for _, bad := range []func(*capacityInput){
		func(in *capacityInput) { in.Data.Pods[0].Node = "missing" },
		func(in *capacityInput) { in.Data.Pods[0].Node = "" },
		func(in *capacityInput) { in.Data.Pods[0].Effective = nil },
		func(in *capacityInput) { in.Data.Nodes[0].Unschedulable = nil },
		func(in *capacityInput) { delete(in.Data.Pods[0].Effective, "memory_bytes") },
		func(in *capacityInput) { *in.Data.Pods[1].Effective["cpu_millicores"] = -1 },
		func(in *capacityInput) {
			in.Data.Pods[1].Node = "node-a"
			*in.Data.Pods[1].Effective["memory_bytes"] = math.MaxInt64
		},
	} {
		in := effectiveFixture(t)
		bad(&in)
		_, err := workerCapacity(in, capacityScenario{25, 100, 256, 1})
		require.Error(t, err)
	}
}

func TestCapacityStrictAndLegacy(t *testing.T) {
	raw, err := json.Marshal(effectiveFixture(t))
	require.NoError(t, err)
	for _, tt := range []struct {
		body    string
		strict  bool
		wantErr bool
		marker  string
	}{
		{capacityFixture, true, true, ""},
		{capacityFixture, false, false, "Legacy inventory"},
		{string(raw), true, false, "Unassigned across all roles"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tt.body) }))
		cmd := newOpsCapacityCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{fmt.Sprintf("--require-effective=%t", tt.strict)})
		err := cmd.Execute()
		server.Close()
		if tt.wantErr {
			require.ErrorContains(t, err, "effective requests unavailable")
			require.Empty(t, buf.String())
		} else {
			require.NoError(t, err)
			require.Contains(t, buf.String(), tt.marker)
			require.Contains(t, strings.Join(strings.Fields(buf.String()), " "), "LOST WORKER SURVIVORS")
		}
	}
}
