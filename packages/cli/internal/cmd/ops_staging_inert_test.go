package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func inertStatusFixture(id uuid.UUID) map[string]any {
	return map[string]any{
		"schema": "enclii-janua-inert-native-observation-v1", "runtime_qualified": false,
		"authority": map[string]any{"id": id.String(), "activation_held": true, "plan_sha256": strings.Repeat("a", 64),
			"observed_at": time.Now().UTC().Format(time.RFC3339Nano), "private_extra": "private-upstream-value"},
	}
}

func inertDiagnosticFixture() map[string]any {
	objects := []any{}
	for _, coordinate := range januaRetirementOrder {
		parts := strings.Split(coordinate, "/")
		objects = append(objects, map[string]any{"kind": parts[0], "namespace": parts[1], "name": parts[2], "receipt_recorded": false, "observation": "unretained_match"})
	}
	return map[string]any{"journal_state": "prepared", "objects": objects, "private_extra": "private-upstream-value"}
}

func inertPreflightFixture(id uuid.UUID) map[string]any {
	rows := []any{}
	for i, coordinate := range januaRetirementOrder {
		parts := strings.Split(coordinate, "/")
		rows = append(rows, map[string]any{"ordinal": i + 1, "kind": parts[0], "namespace": parts[1], "name": parts[2],
			"observation": "unretained_match", "deleting": false, "finalizers": 0, "owner_references": 0, "ready": true, "blockers": []string{},
			"private_uid": "private-upstream-value"})
	}
	return map[string]any{
		"schema": "enclii-janua-inert-retirement-preflight-v1", "operation_id": id.String(), "journal_state": "prepared",
		"fingerprint_sha256": strings.Repeat("c", 64), "observed_at": "2026-12-06T12:00:00Z", "expires_at": "2026-12-06T12:10:00Z",
		"ready": true, "retirement_authorized": false, "delete_capability": false, "rows": rows,
		"guards": map[string]any{"ready": true, "blockers": []string{}, "pods": 0},
	}
}

func TestStagingInertCLIReadsExactRoutesWithoutQueryOrBody(t *testing.T) {
	for _, tc := range []struct {
		verb, suffix string
		fixture      func(uuid.UUID) map[string]any
		want         string
	}{
		{"status", "", inertStatusFixture, "enclii-janua-inert-native-observation-v1"},
		{"diagnostic", "/diagnostic", func(uuid.UUID) map[string]any { return inertDiagnosticFixture() }, `"journal_state":"prepared"`},
		{"retirement-preflight", "/retirement-preflight", inertPreflightFixture, `"retirement_authorized":false`},
	} {
		for _, jsonOut := range []bool{true, false} {
			t.Run(tc.verb, func(t *testing.T) {
				id := uuid.New()
				calls := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					require.Equal(t, http.MethodGet, r.Method)
					require.Equal(t, "/v1/admin/projects/janua/environments/staging/inert-materialization/"+id.String()+tc.suffix, r.URL.Path)
					require.Empty(t, r.URL.RawQuery)
					require.Zero(t, r.ContentLength)
					require.Equal(t, "Bearer explicit-fixture", r.Header.Get("Authorization"))
					_ = json.NewEncoder(w).Encode(tc.fixture(id))
				}))
				defer server.Close()
				cmd := NewOpsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "explicit-fixture"})
				var output bytes.Buffer
				cmd.SetOut(&output)
				cmd.SetErr(&output)
				args := []string{"apps", "staging-inert", tc.verb, id.String(), "--project", "janua"}
				if jsonOut {
					args = append(args, "--json")
				}
				cmd.SetArgs(args)
				require.NoError(t, cmd.Execute())
				require.Equal(t, 1, calls)
				if jsonOut {
					require.Contains(t, output.String(), tc.want)
				}
				require.NotContains(t, output.String(), "private-upstream-value")
				require.NotContains(t, output.String(), "explicit-fixture")
			})
		}
	}
}

func TestStagingInertCLIRejectsBeforeNetwork(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()
	id := uuid.NewString()
	for _, verb := range []string{"status", "diagnostic", "retirement-preflight"} {
		for _, args := range [][]string{
			{verb, id},
			{verb, id, "--project", "other"},
			{verb, "--project", "janua"},
			{verb, strings.ToUpper(id), "--project", "janua"},
			{verb, "not-a-uuid", "--project", "janua"},
			{verb, uuid.Nil.String(), "--project", "janua"},
			{verb, id, id, "--project", "janua"},
			{verb, id, "--project", "janua", "--apply"},
			{verb, id, "--project", "janua", "--namespace", "janua-staging"},
		} {
			cmd := newJanuaStagingInertCommand(&config.Config{APIEndpoint: server.URL, APIToken: "fixture"})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(args)
			require.Error(t, cmd.Execute(), args)
		}
	}
	cmd := newJanuaStagingInertCommand(&config.Config{APIEndpoint: server.URL})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"status", id, "--project", "janua"})
	require.ErrorContains(t, cmd.Execute(), "login required")
	require.Zero(t, calls)
}

func TestStagingInertCLIMapsErrorsWithoutEchoingBodies(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusNotFound, "not found"},
		{http.StatusConflict, "unconfirmed"},
		{http.StatusServiceUnavailable, "adapter unavailable"},
		{http.StatusBadGateway, "read unavailable"},
		{http.StatusBadRequest, "read unavailable"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":"private-node postgres://private-credential"}`))
			}))
			defer server.Close()
			cmd := newJanuaStagingInertCommand(&config.Config{APIEndpoint: server.URL, APIToken: "fixture"})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"retirement-preflight", uuid.NewString(), "--project", "janua"})
			err := cmd.Execute()
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "private")
			require.NotContains(t, out.String(), "private-credential")
		})
	}
}

func TestStagingInertCLIRefusesAuthorityClaimsAndForeignShapes(t *testing.T) {
	for _, scenario := range []string{"authorized", "delete-capability", "wrong-id", "wrong-order", "bad-fingerprint", "ready-with-blocker", "free-observation", "free-schema", "ready-without-guards"} {
		t.Run(scenario, func(t *testing.T) {
			id := uuid.New()
			body := inertPreflightFixture(id)
			rows := body["rows"].([]any)
			switch scenario {
			case "authorized":
				body["retirement_authorized"] = true
			case "delete-capability":
				body["delete_capability"] = true
			case "wrong-id":
				body["operation_id"] = uuid.NewString()
			case "wrong-order":
				rows[0], rows[5] = rows[5], rows[0]
			case "bad-fingerprint":
				body["fingerprint_sha256"] = "private-node"
			case "ready-with-blocker":
				rows[2].(map[string]any)["blockers"] = []string{"pods_present"}
			case "free-observation":
				rows[1].(map[string]any)["observation"] = "private-node"
			case "free-schema":
				body["schema"] = "private-node"
			case "ready-without-guards":
				body["guards"] = map[string]any{"ready": false}
			}
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			cmd := newJanuaStagingInertCommand(&config.Config{})
			var out bytes.Buffer
			cmd.SetOut(&out)
			err = emitJanuaRetirementPreflight(cmd, raw, id, true)
			require.Error(t, err)
			require.Empty(t, out.String())
			require.NotContains(t, err.Error(), "private")
		})
	}
	for _, scenario := range []string{"qualified", "wrong-id", "free-schema"} {
		t.Run("status-"+scenario, func(t *testing.T) {
			id := uuid.New()
			body := inertStatusFixture(id)
			switch scenario {
			case "qualified":
				body["runtime_qualified"] = true
			case "wrong-id":
				body["authority"].(map[string]any)["id"] = uuid.NewString()
			case "free-schema":
				body["schema"] = "private-node"
			}
			raw, _ := json.Marshal(body)
			cmd := newJanuaStagingInertCommand(&config.Config{})
			var out bytes.Buffer
			cmd.SetOut(&out)
			require.Error(t, emitJanuaInertStatus(cmd, raw, id, true))
			require.Empty(t, out.String())
		})
	}
	t.Run("diagnostic-free-observation", func(t *testing.T) {
		body := inertDiagnosticFixture()
		body["objects"].([]any)[0].(map[string]any)["observation"] = "private-node"
		raw, _ := json.Marshal(body)
		cmd := newJanuaStagingInertCommand(&config.Config{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		require.Error(t, emitJanuaInertDiagnostic(cmd, raw, uuid.New(), true))
		require.Empty(t, out.String())
	})
}
