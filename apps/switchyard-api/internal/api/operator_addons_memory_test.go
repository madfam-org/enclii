package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOpsAddonsMemoryIsAnAdvertisedPlatformOperation(t *testing.T) {
	require.True(t, operationSupported("addons", "memory", opsCapabilities))
	require.True(t, operationSupported("addons", "cpu-request", opsCapabilities), "the existing addon actions stay")
}

func TestOpsAddonsMemoryClosedRequest(t *testing.T) {
	h := &Handler{}
	addon := uuid.NewString()
	scope := map[string]string{"project": "fixture"}
	for name, req := range map[string]operatorOperationRequest{
		"no project":      {DryRun: true, Args: map[string]string{"target": addon, "memory": "512Mi"}},
		"no target":       {DryRun: true, Scope: scope, Args: map[string]string{"memory": "512Mi"}},
		"no memory":       {DryRun: true, Scope: scope, Args: map[string]string{"target": addon}},
		"target not uuid": {DryRun: true, Scope: scope, Args: map[string]string{"target": "pg-fixture", "memory": "512Mi"}},
		"apply no plan":   {Reason: "r", IdempotencyKey: "k", Scope: scope, Args: map[string]string{"target": addon, "memory": "512Mi"}},
		"apply no key":    {Reason: "r", Scope: scope, Args: map[string]string{"target": addon, "memory": "512Mi", "expected_plan": "h"}},
		"apply no reason": {IdempotencyKey: "k", Scope: scope, Args: map[string]string{"target": addon, "memory": "512Mi", "expected_plan": "h"}},
	} {
		resp, status := h.handleOpsAddonsMemory(context.Background(), req, opsActor{})
		require.Equal(t, http.StatusBadRequest, status, name)
		require.Equal(t, "failed", resp.Status, name)
		require.Equal(t, opsAddonsMemoryOperation, resp.Operation)
	}
	// A well-formed request without its adapters is unavailable, not silently planned.
	_, status := h.handleOpsAddonsMemory(context.Background(), operatorOperationRequest{DryRun: true, Scope: scope, Args: map[string]string{"target": addon, "memory": "512Mi"}}, opsActor{})
	require.Equal(t, http.StatusServiceUnavailable, status)
}
