package api

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
)

const statusTestRepo = "example-org/acme"

// statusManifest is the house shape for one surface: a Project document, then a
// Service document with a domain and the given `status:` block.
func statusManifest(statusBlock string) string {
	return `
apiVersion: enclii.dev/v1
kind: Project
metadata:
  name: acme
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-landing
  project: acme
spec:
  domains:
    - name: acme.example.test
` + statusBlock
}

const (
	statusOffWithEntries = `
  status:
    enabled: false
    entries:
      - name: acme-landing
        url: https://acme.example.test/health
        group: Acme
`
	statusOffWithoutEntries = `
  status:
    enabled: false
`
	statusOmittedWithEntries = `
  status:
    entries:
      - name: acme-landing
        url: https://acme.example.test/health
        group: Acme
`
)

// A manifest whose landing is off while the API beside it stays on.
const oneSurfaceOffManifest = `
apiVersion: enclii.dev/v1
kind: Project
metadata:
  name: acme
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-landing
  project: acme
spec:
  domains:
    - name: acme.example.test
  status:
    enabled: false
    entries:
      - name: acme-landing
        url: https://acme.example.test/health
        group: Acme
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-api
  project: acme
spec:
  domains:
    - name: api.acme.example.test
  status:
    enabled: true
    entries:
      - name: acme-api
        url: https://api.acme.example.test/health
        group: Acme
`

// A Project document that is off, over Service documents that say nothing (whose
// domains would otherwise be listed) and one that says the opposite.
const wholeProjectOffManifest = `
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-landing
  project: acme
spec:
  domains:
    - name: acme.example.test
---
apiVersion: enclii.dev/v1
kind: Project
metadata:
  name: acme
spec:
  status:
    enabled: false
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-api
  project: acme
spec:
  domains:
    - name: api.acme.example.test
  status:
    enabled: true
    entries:
      - name: acme-api
        url: https://api.acme.example.test/health
        group: Acme
`

func statusEntryNames(entries []statusServiceEntry) []string {
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

// Both readers take the same manifest, so both are checked against it. They
// differ in one place only: with no `status:` block at all, the live reader
// lists the domains and the snapshot saves nothing, as before.
func TestStatusEnabledIsReadTheSameWayByBothReaders(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
		live     []string
		saved    []string
	}{
		{"off, entries written out", statusManifest(statusOffWithEntries), []string{}, []string{}},
		{"off, no entries, a domain declared", statusManifest(statusOffWithoutEntries), []string{}, []string{}},
		{"omitted, entries written out", statusManifest(statusOmittedWithEntries), []string{"acme-landing"}, []string{"acme-landing"}},
		{"omitted, no entries", statusManifest("\n  status: {}\n"), []string{}, []string{}},
		{"on, no entries", statusManifest("\n  status:\n    enabled: true\n"), []string{"acme.example.test"}, []string{"acme.example.test"}},
		{"no status block", statusManifest(""), []string{"acme.example.test"}, []string{}},
		{"one surface off, its neighbour on", oneSurfaceOffManifest, []string{"acme-api"}, []string{"acme-api"}},
		{"the Project document is off", wholeProjectOffManifest, []string{}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			documents := mustParseDocuments(t, tc.manifest)
			require.Equal(t, tc.live, statusEntryNames(statusEntriesForDocuments(documents, statusTestRepo)), "live reader")

			h := &Handler{logger: newNopLogger()}
			saved, err := h.registerStatusEntriesForDocuments(context.Background(), "acme", documents)
			require.NoError(t, err)
			require.Equal(t, tc.saved, statusEntryNames(saved), "onboarding snapshot")
		})
	}
}

type statusRoundTripper func(*http.Request) (*http.Response, error)

func (f statusRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// serveManifest answers every enclii.yaml read of this test. The manifest client
// uses http.DefaultTransport, so callers must not run in parallel.
func serveManifest(t *testing.T, answer func() (int, string, error)) {
	t.Helper()
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = statusRoundTripper(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/repos/"+statusTestRepo+"/contents/enclii.yaml", req.URL.Path)
		code, body, err := answer()
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
}

var statusOnboardingColumns = []string{
	"id", "project_id", "repo_full_name", "webhook_id", "webhook_secret", "argocd_app_name",
	"onboard_status", "config_snapshot", "error_message", "created_at", "updated_at",
}

const savedLandingSnapshot = `{"namespace":"acme","status_entries":[{"name":"acme-landing","url":"https://acme.example.test/health","group":"Acme"}]}`

func statusOnboardingRow(projectID uuid.UUID, snapshot string) *sqlmock.Rows {
	now := time.Now()
	return sqlmock.NewRows(statusOnboardingColumns).AddRow(
		uuid.New(), projectID, statusTestRepo, nil, nil, nil, "completed", []byte(snapshot), nil, now, now)
}

// The snapshot is for a manifest that could not be read. A manifest that was
// read has answered, and "nothing" is one of the answers.
func TestStatusSnapshotIsUsedOnlyWhenTheManifestCannotBeRead(t *testing.T) {
	unreachable := errors.New("connection refused")
	for _, tc := range []struct {
		name          string
		code          int
		body          string
		err           error
		fromSnapshot  bool
		withdrawsSite bool
	}{
		{name: "read, off with entries", code: 200, body: statusManifest(statusOffWithEntries), withdrawsSite: true},
		{name: "read, off without entries", code: 200, body: statusManifest(statusOffWithoutEntries), withdrawsSite: true},
		{name: "read, entries removed", code: 200, body: statusManifest("\n  status: {}\n")},
		{name: "GitHub unreachable", err: unreachable, fromSnapshot: true},
		{name: "GitHub error", code: 503, body: "unavailable", fromSnapshot: true},
		{name: "token refused", code: 401, body: "bad credentials", fromSnapshot: true},
		{name: "missing, or private with no access", code: 404, body: "not found", fromSnapshot: true},
		{name: "empty file", code: 200, body: "", fromSnapshot: true},
		{name: "parse error", code: 200, body: "{{{ not yaml", fromSnapshot: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer database.Close()
			mock.ExpectQuery(`FROM onboarding_registrations`).WillReturnRows(statusOnboardingRow(uuid.New(), savedLandingSnapshot))
			serveManifest(t, func() (int, string, error) { return tc.code, tc.body, tc.err })
			h := &Handler{
				logger: newNopLogger(),
				config: &config.Config{},
				repos:  &db.Repositories{Onboardings: db.NewOnboardingRepository(database)},
			}

			services, withdrawals := h.buildServiceListForSite(context.Background(), statusSiteMadfam)
			require.Equal(t, tc.fromSnapshot, containsByName(services, "acme-landing"))
			require.False(t, containsByName(services, "acme.example.test"), "nothing may be derived from the domain")
			require.Len(t, services, len(coreEncliiServicesForMadfamSite())+map[bool]int{true: 1}[tc.fromSnapshot])
			require.Equal(t, tc.withdrawsSite, withdrawals.covers(statusServiceEntry{
				Name: "acme-landing", URL: "https://acme.example.test/health", Group: "Acme",
			}))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// What is withdrawn from the published page, and what must stay.
func TestStatusWithdrawalsRemoveOnlyTheTurnedOffRows(t *testing.T) {
	_, disabled := manifest.SplitStatusDocuments(mustParseDocuments(t, oneSurfaceOffManifest))
	require.Len(t, disabled, 1)
	withdrawals := newStatusWithdrawals()
	withdrawals.addDocument(disabled[0])
	withdrawals.addEntry(statusServiceEntry{Name: "Acme shared check", URL: "https://shared.example.test/acme", Group: "Acme"})

	existing := []statusServiceEntry{
		{Name: "ACME-Landing", URL: "https://old.example.test/health", Group: "acme"},              // same identity
		{Name: "Acme (renamed)", URL: "https://acme.example.test/health/", Group: "Other"},         // same URL
		{Name: "Acme home", URL: "https://ACME.example.test/", Group: "Other"},                     // declared hostname
		{Name: "Acme probe", URL: "https://probe.example.test", Href: "https://acme.example.test"}, // links to it
		{Name: "acme-api", URL: "https://api.acme.example.test/health", Group: "Acme"},             // the neighbour, on
		{Name: "Someone else", URL: "https://shared.example.test/other", Group: "Else"},            // shares a check host only
		{Name: "Legacy", URL: "https://legacy.example.test/health", Group: "Legacy"},               // nobody declares it
	}
	existingBytes, err := generateStatusConfigmap(statusSiteMadfam, existing, nil)
	require.NoError(t, err)
	generated := []statusServiceEntry{{Name: "acme-api", URL: "https://api.acme.example.test/health", Group: "Acme"}}

	merged, preserved, withdrawn, err := mergePreserveExistingStatusEntries(generated, existingBytes, withdrawals)
	require.NoError(t, err)
	require.Equal(t, []string{"acme-api", "Someone else", "Legacy"}, statusEntryNames(merged))
	require.Equal(t, 2, preserved)
	require.Equal(t, 4, withdrawn)

	// An entry something else declares today is not anyone's to withdraw.
	merged, _, withdrawn, err = mergePreserveExistingStatusEntries(existing[:1], existingBytes, withdrawals)
	require.NoError(t, err)
	require.Equal(t, "ACME-Landing", merged[0].Name)
	require.Equal(t, 3, withdrawn)
}

func statusPageRows(t *testing.T, client *k8sfake.Clientset) []statusServiceEntry {
	t.Helper()
	cm, err := client.CoreV1().ConfigMaps(defaultStatusConfigNamespace).Get(context.Background(), statusSiteMadfam.configmapName(), metav1.GetOptions{})
	require.NoError(t, err)
	var rows []statusServiceEntry
	require.NoError(t, json.Unmarshal([]byte(cm.Data["services-config"]), &rows))
	return rows
}

// The whole path, over the real endpoint: a listed entry leaves on the next
// regenerate after its project turns it off, the shrink guard lets it go, and an
// outage neither empties the page nor removes anything.
func TestRegenerateStatusConfigDropsATurnedOffEntry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	published := coreEncliiServicesForMadfamSite()
	for i := 0; i < minimumMadfamStatusServiceCount; i++ {
		published = append(published, statusServiceEntry{
			Name: fmt.Sprintf("Legacy %02d", i), URL: fmt.Sprintf("https://legacy-%02d.example.test/health", i), Group: "Legacy",
		})
	}
	withoutLanding := len(published)
	published = append(published, statusServiceEntry{Name: "acme-landing", URL: "https://acme.example.test/health", Group: "Acme"})
	rows, err := json.Marshal(published)
	require.NoError(t, err)

	client := k8sfake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: statusSiteMadfam.configmapName(), Namespace: defaultStatusConfigNamespace},
		Data:       map[string]string{"site-name": "Status", "services-config": string(rows)},
	})
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer database.Close()

	code, body, fetchErr := 200, "", error(nil)
	serveManifest(t, func() (int, string, error) { return code, body, fetchErr })
	h := &Handler{
		logger:    newNopLogger(),
		config:    &config.Config{StatusProjectionMode: statusProjectionModeRuntime, StatusConfigNamespace: defaultStatusConfigNamespace},
		repos:     &db.Repositories{Onboardings: db.NewOnboardingRepository(database)},
		k8sClient: &k8sclient.Client{KubeClient: client},
	}
	router := gin.New()
	router.POST("/v1/admin/status/regenerate", h.RegenerateStatusConfig)
	regenerate := func() regenerateSiteResult {
		t.Helper()
		mock.ExpectQuery(`FROM onboarding_registrations`).WillReturnRows(statusOnboardingRow(uuid.New(), savedLandingSnapshot))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/admin/status/regenerate", nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var decoded regenerateStatusConfigResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &decoded))
		return decoded.Targets[string(statusSiteMadfam)]
	}

	// GitHub is down: the entry stays, from the snapshot.
	fetchErr = errors.New("connection refused")
	result := regenerate()
	require.Zero(t, result.Withdrawn)
	require.Len(t, statusPageRows(t, client), withoutLanding+1)
	require.True(t, containsByName(statusPageRows(t, client), "acme-landing"))

	// `enabled` left out: listed, as today.
	fetchErr, body = nil, statusManifest(statusOmittedWithEntries)
	result = regenerate()
	require.Zero(t, result.Withdrawn)
	require.True(t, containsByName(statusPageRows(t, client), "acme-landing"))

	// Turned off, and the entries deleted with it: gone, and nothing else is.
	body = statusManifest(statusOffWithoutEntries)
	result = regenerate()
	require.True(t, result.Changed)
	require.Equal(t, 1, result.Withdrawn)
	require.Len(t, statusPageRows(t, client), withoutLanding)
	require.False(t, containsByName(statusPageRows(t, client), "acme-landing"))
	require.False(t, containsByName(statusPageRows(t, client), "acme.example.test"))

	// And it stays gone.
	result = regenerate()
	require.Zero(t, result.Withdrawn)
	require.Len(t, statusPageRows(t, client), withoutLanding)
	require.NoError(t, mock.ExpectationsWereMet())
}

// Turning entries off is not a way around the safety floor.
func TestRegenerateStatusConfigKeepsTheFloorForWithdrawnEntries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	published := coreEncliiServicesForMadfamSite()
	for i := len(published); i < minimumMadfamStatusServiceCount-1; i++ {
		published = append(published, statusServiceEntry{
			Name: fmt.Sprintf("Legacy %02d", i), URL: fmt.Sprintf("https://legacy-%02d.example.test/health", i), Group: "Legacy",
		})
	}
	published = append(published, statusServiceEntry{Name: "acme-landing", URL: "https://acme.example.test/health", Group: "Acme"})
	rows, err := json.Marshal(published)
	require.NoError(t, err)
	client := k8sfake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: statusSiteMadfam.configmapName(), Namespace: defaultStatusConfigNamespace},
		Data:       map[string]string{"services-config": string(rows)},
	})
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer database.Close()
	mock.ExpectQuery(`FROM onboarding_registrations`).WillReturnRows(statusOnboardingRow(uuid.New(), savedLandingSnapshot))
	serveManifest(t, func() (int, string, error) { return 200, statusManifest(statusOffWithEntries), nil })
	h := &Handler{
		logger:    newNopLogger(),
		config:    &config.Config{StatusProjectionMode: statusProjectionModeRuntime, StatusConfigNamespace: defaultStatusConfigNamespace},
		repos:     &db.Repositories{Onboardings: db.NewOnboardingRepository(database)},
		k8sClient: &k8sclient.Client{KubeClient: client},
	}
	router := gin.New()
	router.POST("/v1/admin/status/regenerate", h.RegenerateStatusConfig)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/admin/status/regenerate", nil))

	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "below safety floor")
	require.Contains(t, response.Body.String(), `"withdrawn":1`)
	require.Len(t, statusPageRows(t, client), minimumMadfamStatusServiceCount, "a refused regenerate must write nothing")
}

// jsonbMerge captures the snapshot `ensure` writes and applies what Postgres does
// with `config_snapshot || $3`: keys in the new object replace the saved ones,
// keys it leaves out survive.
type jsonbMerge struct{ saved map[string]interface{} }

func (m jsonbMerge) Match(value driver.Value) bool {
	raw, ok := value.([]byte)
	if !ok {
		return false
	}
	var written map[string]interface{}
	if json.Unmarshal(raw, &written) != nil {
		return false
	}
	for key, item := range written {
		m.saved[key] = item
	}
	return true
}

// ensureTestCluster is a client `ensure` accepts as connected, answered by a
// fake. The kubeconfig is only there because validity needs a loaded config.
func ensureTestCluster(t *testing.T) *k8sclient.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(path, []byte(`apiVersion: v1
kind: Config
clusters: [{name: fake, cluster: {server: "http://127.0.0.1:1"}}]
contexts: [{name: fake, context: {cluster: fake, user: fake}}]
users: [{name: fake, user: {}}]
current-context: fake
`), 0o600))
	client, err := k8sclient.NewClient(path, "")
	require.NoError(t, err)
	client.KubeClient = k8sfake.NewSimpleClientset()
	return client
}

// Hostname provisioning has its own tests and needs a service registry, so the
// manifests here declare none.
var declaredTestDomains = regexp.MustCompile(`(?m)^  domains:\n(    - name: .*\n)+`)

func TestEnsureOnboardingClearsSavedStatusEntries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		code int
		body string
		want []string
	}{
		{"off with entries", 200, statusManifest(statusOffWithEntries), []string{}},
		{"off without entries", 200, statusManifest(statusOffWithoutEntries), []string{}},
		{"on, declaring none", 200, statusManifest("\n  status: {}\n"), []string{}},
		{"no status block", 200, statusManifest(""), []string{}},
		{"one surface off", 200, oneSurfaceOffManifest, []string{"acme-api"}},
		{"manifest unreadable", 503, "unavailable", []string{"acme-landing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer database.Close()
			projectID, now := uuid.New(), time.Now()
			merged := jsonbMerge{saved: map[string]interface{}{}}
			require.NoError(t, json.Unmarshal([]byte(savedLandingSnapshot), &merged.saved))

			mock.ExpectQuery(`FROM onboarding_registrations WHERE repo_full_name`).WillReturnRows(statusOnboardingRow(projectID, savedLandingSnapshot))
			mock.ExpectQuery(`FROM projects WHERE slug`).WillReturnRows(
				sqlmock.NewRows([]string{"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at"}).AddRow(projectID, "acme", "acme", "", now, now))
			mock.ExpectExec(`UPDATE onboarding_registrations`).
				WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), merged, sqlmock.AnyArg()).
				WillReturnResult(sqlmock.NewResult(0, 1))
			cluster := ensureTestCluster(t)
			body := declaredTestDomains.ReplaceAllString(tc.body, "")
			serveManifest(t, func() (int, string, error) { return tc.code, body, nil })

			h := &Handler{
				logger:    newNopLogger(),
				config:    &config.Config{},
				repos:     &db.Repositories{Onboardings: db.NewOnboardingRepository(database), Projects: db.NewProjectRepository(database)},
				k8sClient: cluster,
			}
			router := gin.New()
			router.POST("/ensure", h.EnsureOnboarding)
			request := httptest.NewRequest(http.MethodPost, "/ensure", bytes.NewBufferString(`{"repo_full_name":"`+statusTestRepo+`","project_name":"acme"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			require.NoError(t, mock.ExpectationsWereMet(), response.Body.String())
			require.Equal(t, tc.want, statusEntryNames(savedStatusEntries(merged.saved)))
		})
	}
}
