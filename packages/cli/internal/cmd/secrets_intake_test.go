package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

func TestNewSecretsCommand_IncludesIntake(t *testing.T) {
	cfg := &config.Config{APIEndpoint: "https://api.test.dev", APIToken: "tok"}
	cmd := NewSecretsCommand(cfg)
	intake := findSubcommand(cmd, "intake")
	require.NotNil(t, intake)

	names := make([]string, 0, len(intake.Commands()))
	for _, sub := range intake.Commands() {
		names = append(names, sub.Name())
	}
	assert.Contains(t, names, "targets")
	assert.Contains(t, names, "submit")
	assert.Contains(t, names, "status")
	assert.Contains(t, names, "group")

	provision := findSubcommand(cmd, "provision")
	require.NotNil(t, provision)
	oidc := findSubcommand(provision, "oidc")
	require.NotNil(t, oidc)
}

func TestStagingIntakeRefusesOldServerMetadataBeforePromptOrPost(t *testing.T) {
	for _, target := range []string{"janua-staging/runtime-crypto", "janua-staging/redis", "janua-staging/database", "janua-staging/database-ca"} {
		t.Run(target, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "/v1/secrets/intake/targets", r.URL.Path)
				// Original deployed API knows the ID and keys but has no typed
				// generation metadata. This must never reach its generic minting.
				require.NoError(t, json.NewEncoder(w).Encode(map[string]interface{}{
					"targets": []interface{}{map[string]interface{}{"id": target, "keys": []string{"fixture_key"}}},
				}))
			}))
			defer server.Close()
			_, err := collectIntakeValues(&config.Config{APIEndpoint: server.URL}, target, "", false, []string{"fixture_key"})
			require.Error(t, err)
			require.Contains(t, err.Error(), "upgrade and verify Switchyard first")
			require.Equal(t, 1, requests)
		})
	}
}

func TestTypedIntakeValidatesMetadataBeforePromptingOrReadingValues(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		keys         []string
		file         string
		stdin        bool
		fails        bool
	}{
		{"typed complete", `{"profile":"janua-staging-redis-v1"}`, []string{"redis_password", "redis_url"}, "", false, false},
		{"typed partial", `{"profile":"janua-staging-redis-v1"}`, []string{"redis_password"}, "", false, true},
		{"typed supplied file", `{"profile":"janua-staging-redis-v1"}`, []string{"redis_password", "redis_url"}, "/not-read", false, true},
		{"typed stdin", `{"profile":"janua-staging-redis-v1"}`, []string{"redis_password", "redis_url"}, "", true, true},
		{"supplied-only", `{"disabled":true}`, []string{"redis_password", "redis_url"}, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/v1/secrets/intake/targets", r.URL.Path)
				_, _ = w.Write([]byte(`{"targets":[{"id":"stage","keys":["redis_password","redis_url"],"generation":` + tc.policy + `}]}`))
			}))
			defer server.Close()
			values, err := collectIntakeValues(&config.Config{APIEndpoint: server.URL}, "stage", tc.file, tc.stdin, tc.keys)
			if tc.fails {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Empty(t, values)
			}
		})
	}
}

func TestParseKeyValueLines(t *testing.T) {
	out, err := parseKeyValueLines([]string{
		"# comment",
		"",
		"VAST_API_KEY=abc123",
		" OTHER = spaced ",
	})
	require.NoError(t, err)
	assert.Equal(t, "abc123", out["VAST_API_KEY"])
	assert.Equal(t, "spaced", out["OTHER"])

	_, err = parseKeyValueLines([]string{"not-a-pair"})
	require.Error(t, err)

	// A raw value without its KEY= prefix must never be echoed back.
	_, err = parseKeyValueLines([]string{"# header", "raw-value-from-clipboard"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "raw-value-from-clipboard")
	assert.Contains(t, err.Error(), "line 2")

	_, err = parseKeyValueLines([]string{"", "# only comments"})
	require.Error(t, err)
}

func TestParseGenerateKeys(t *testing.T) {
	out, err := parseGenerateKeys("internal_api_key")
	require.NoError(t, err)
	assert.Equal(t, []string{"internal_api_key"}, out)

	out, err = parseGenerateKeys(" map_absence_feed_key , map_absence_feed_url ")
	require.NoError(t, err)
	assert.Equal(t, []string{"map_absence_feed_key", "map_absence_feed_url"}, out)

	// Unset is not an error — it just means "generate nothing".
	out, err = parseGenerateKeys("")
	require.NoError(t, err)
	assert.Nil(t, out)

	// Duplicates are rejected case-insensitively: the server would 400 anyway,
	// and failing here happens before any secret is prompted for.
	_, err = parseGenerateKeys("internal_api_key,INTERNAL_API_KEY")
	require.Error(t, err)

	// A flag that was set but names nothing is a typo, not a no-op.
	_, err = parseGenerateKeys(" , ")
	require.Error(t, err)
}

func TestSecretsIntakeSubmit_HasGenerateFlag(t *testing.T) {
	cfg := &config.Config{APIEndpoint: "https://api.test.dev", APIToken: "tok"}
	submit := findSubcommand(findSubcommand(NewSecretsCommand(cfg), "intake"), "submit")
	require.NotNil(t, submit)

	flag := submit.Flags().Lookup("generate")
	require.NotNil(t, flag, "submit must expose --generate")
	assert.Equal(t, "", flag.DefValue)
	assert.Contains(t, submit.Long, "--generate")
}

func TestSharedGroupMemberRefusedBeforePromptOrRead(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		require.Equal(t, http.MethodGet, r.Method)
		require.NoError(t, json.NewEncoder(w).Encode(map[string]interface{}{
			"targets": []interface{}{map[string]interface{}{
				"id": "kalya/phynd-crm-lead-intake", "keys": []string{"phynd_crm_lead_intake_secret"},
				"generation": map[string]interface{}{"group": "phynd-crm/lead-intake-hmac"},
			}},
		}))
	}))
	defer server.Close()
	// A value file that does not exist proves the refusal precedes any read.
	_, err := collectIntakeValues(&config.Config{APIEndpoint: server.URL}, "kalya/phynd-crm-lead-intake", "/nonexistent/value-file", false, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "enclii secrets intake group phynd-crm/lead-intake-hmac")
	require.Equal(t, 1, requests)
}

func TestSecretsIntakeGroupPostsGroupAndRotate(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		var got map[string]interface{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/v1/secrets/intake/groups", r.URL.Path)
			raw, _ := io.ReadAll(r.Body)
			require.NoError(t, json.Unmarshal(raw, &got))
			_, _ = w.Write([]byte(`{"intake_id":"int_1","status":"ready","value_source":"generated","members":[{"target_id":"a/x","result":"written"}]}`))
		}))
		cmd := newSecretsIntakeGroupCommand(&config.Config{APIEndpoint: server.URL, APIToken: "tok"})
		args := []string{"phynd-crm/lead-intake-hmac", "--reason", "test"}
		if rotate {
			args = append(args, "--rotate")
		}
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		server.Close()
		assert.Equal(t, "phynd-crm/lead-intake-hmac", got["group"])
		assert.Equal(t, "test", got["reason"])
		if rotate {
			assert.Equal(t, true, got["rotate"])
		} else {
			assert.NotContains(t, got, "rotate", "rotation is never the default")
		}
	}
}

func TestSecretsIntakeGroupPartialFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`{"intake_id":"int_1","status":"partial","message":"writing b/y failed","members":[{"target_id":"a/x","result":"written"},{"target_id":"b/y","result":"failed"}]}`))
	}))
	defer server.Close()
	cmd := newSecretsIntakeGroupCommand(&config.Config{APIEndpoint: server.URL, APIToken: "tok"})
	cmd.SetArgs([]string{"g/one", "--reason", "test"})
	err := cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "writing b/y failed")
}
