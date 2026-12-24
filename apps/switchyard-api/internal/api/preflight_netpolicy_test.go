package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

const netpolServiceManifest = `apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme
  project: acme
spec:
  runtime:
    port: 8080
`

const netpolDeclaredManifest = netpolServiceManifest + `  network:
    services:
      - name: acme
        port: 8080
        ingress: [cloudflare-tunnel]
        egress: [dns]
    custom:
      - name: Proxy to backend
        from: { app: acme }
        to: { app: backend }
        port: 9000
        direction: both
`

func netpolObject(name, namespace string) admissionObject {
	item := preflightObject("network.yaml", "networking.k8s.io/v1", "NetworkPolicy", name)
	if namespace != "" {
		item.Object["metadata"].(map[string]interface{})["namespace"] = namespace
	}
	return item
}

func TestEncliiPolicyNamesAreTheOnesOnboardingWrites(t *testing.T) {
	documents, err := manifest.ParseEncliiYAMLDocuments([]byte(netpolDeclaredManifest))
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		network *manifest.EncliiYAMLNetwork
		want    []string
	}{
		{"no network section", nil, []string{"default-deny"}},
		{"network section", manifest.MergedNetwork(documents), []string{
			"acme-egress", "acme-ingress", "default-deny", "default-deny-egress", "default-deny-ingress",
			"proxy-to-backend-custom-egress", "proxy-to-backend-custom-ingress"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names, err := encliiPolicyNames("acme", "acme", tc.network)
			require.NoError(t, err)
			got := make([]string, 0, len(names))
			for name := range names {
				got = append(got, name)
			}
			sort.Strings(got)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestPreflightRefusesOnlyNetworkPoliciesThatClash(t *testing.T) {
	for _, tc := range []struct {
		name     string
		code     int
		manifest string
		fetchErr error
		policy   admissionObject
		want     string // part of the violation; empty means it passes
	}{
		{name: "the project's own name", code: 200, manifest: netpolDeclaredManifest, policy: netpolObject("acme-db", "")},
		{name: "its own namespace, written out", code: 200, manifest: netpolDeclaredManifest, policy: netpolObject("acme-db", "acme")},
		{name: "a generated name", code: 200, manifest: netpolDeclaredManifest, policy: netpolObject("acme-ingress", ""), want: policySourceGenerated},
		{name: "the same name when nothing is generated", code: 200, manifest: netpolServiceManifest, policy: netpolObject("acme-ingress", "")},
		{name: "the namespace's deny rule", code: 200, manifest: netpolServiceManifest, policy: netpolObject(k8s.DefaultDenyPolicyName, ""), want: policySourceNamespace},
		{name: "another namespace", code: 200, manifest: netpolDeclaredManifest, policy: netpolObject("acme-db", "neighbour"), want: `targets namespace "neighbour"`},
		{name: "no enclii.yaml", code: 404, manifest: "not found", policy: netpolObject("acme-ingress", "")},
		{name: "no enclii.yaml, the deny rule", code: 404, manifest: "not found", policy: netpolObject(k8s.DefaultDenyPolicyName, ""), want: policySourceNamespace},
		// Unknown is not "no clash".
		{name: "GitHub error", code: 503, manifest: "unavailable", policy: netpolObject("acme-db", ""), want: "cannot be ruled out"},
		{name: "GitHub unreachable", fetchErr: errors.New("connection refused"), policy: netpolObject("acme-db", ""), want: "cannot be ruled out"},
		{name: "parse error", code: 200, manifest: "{{{ not yaml", policy: netpolObject("acme-db", ""), want: "cannot be ruled out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serveManifest(t, func() (int, string, error) { return tc.code, tc.manifest, tc.fetchErr })
			h := &Handler{config: &config.Config{}}
			got := h.checkProjectNetworkPolicies(context.Background(), statusTestRepo, "acme", "acme", append(cleanPreflightObjects(), tc.policy))
			if tc.want == "" {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.Contains(t, got[0].Message, tc.want)
		})
	}
}

func TestPreflightReportsEveryClash(t *testing.T) {
	serveManifest(t, func() (int, string, error) { return 200, netpolDeclaredManifest, nil })
	h := &Handler{config: &config.Config{}}
	got := h.checkProjectNetworkPolicies(context.Background(), statusTestRepo, "acme", "acme", []admissionObject{
		netpolObject("acme-ingress", ""), netpolObject("acme-db", ""), netpolObject("default-deny", ""),
	})
	require.Len(t, got, 2)
	require.Equal(t, []string{"acme-ingress", "default-deny"}, []string{got[0].Name, got[1].Name})
	require.Equal(t, "network.yaml", got[0].File)
	require.Equal(t, "NetworkPolicy", got[0].Kind)
}

func TestPreflightWithoutNetworkPoliciesDoesNotReadTheManifest(t *testing.T) {
	serveManifest(t, func() (int, string, error) {
		t.Error("enclii.yaml was read although no NetworkPolicy needs it")
		return 200, netpolDeclaredManifest, nil
	})
	h := &Handler{config: &config.Config{}}
	require.Empty(t, h.checkProjectNetworkPolicies(context.Background(), statusTestRepo, "acme", "acme", cleanPreflightObjects()))
}

// The endpoint end to end, for a project that is not onboarded yet: GitHub and
// the cluster are fakes that answer only what the preflight should ask.
func TestPreflightEndpointAppliesTheNetworkPolicyRule(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := preflightDiscovery[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(cluster.Close)
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
current-context: fake
contexts: [{name: fake, context: {cluster: fake, user: fake}}]
clusters: [{name: fake, cluster: {server: "`+cluster.URL+`"}}]
users: [{name: fake, user: {}}]
`), 0o600))
	client, err := k8s.NewClient(kubeconfig, "")
	require.NoError(t, err)

	run := func(t *testing.T, policyName string) types.PreflightResult {
		t.Helper()
		files := map[string]string{
			"kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nnamespace: acme\nresources: [config.yaml, network.yaml]\n",
			"config.yaml":        "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: acme}\n",
			"network.yaml":       "apiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata: {name: " + policyName + "}\nspec: {podSelector: {}, policyTypes: [Egress]}\n",
		}
		previous := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = previous })
		http.DefaultTransport = statusRoundTripper(func(req *http.Request) (*http.Response, error) {
			respond := func(body string) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			}
			const root = "/repos/" + statusTestRepo + "/contents/"
			switch asked := strings.TrimPrefix(req.URL.Path, root); {
			case asked == "enclii.yaml":
				return respond(netpolDeclaredManifest)
			case asked == "infra/k8s/production":
				return respond(`[{"name":"kustomization.yaml","type":"file"},{"name":"config.yaml","type":"file"},{"name":"network.yaml","type":"file"}]`)
			case files[path.Base(asked)] != "":
				encoded := base64.StdEncoding.EncodeToString([]byte(files[path.Base(asked)]))
				return respond(`{"content":"` + encoded + `","encoding":"base64","sha":"0"}`)
			}
			t.Errorf("unexpected read of %s", req.URL.Path)
			return respond("{}")
		})

		h := &Handler{config: &config.Config{GitHubToken: "synthetic"}, logger: newNopLogger(), k8sClient: client}
		recorder := httptest.NewRecorder()
		_, engine := gin.CreateTestContext(recorder)
		engine.POST("/v1/admin/onboard/preflight", h.PreflightOnboard)
		request := httptest.NewRequest(http.MethodPost, "/v1/admin/onboard/preflight", strings.NewReader(`{"repo_full_name":"`+statusTestRepo+`","project_name":"acme"}`))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var result types.PreflightResult
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		return result
	}

	t.Run("its own policy passes", func(t *testing.T) {
		result := run(t, "acme-db")
		require.True(t, result.Pass, "%+v", result.Violations)
		require.Len(t, result.Notes, 1) // the namespace does not exist yet
	})
	t.Run("a clash fails", func(t *testing.T) {
		result := run(t, "acme-egress")
		require.False(t, result.Pass)
		require.Len(t, result.Violations, 1)
		require.Equal(t, "acme-egress", result.Violations[0].Name)
	})
}
