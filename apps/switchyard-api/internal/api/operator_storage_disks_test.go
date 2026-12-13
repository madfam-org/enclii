package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func diskFixtureSeries(node string, at int64) []string {
	var series []string
	for i, name := range []string{"up", "longhorn_disk_capacity_bytes", "longhorn_disk_usage_bytes", "longhorn_disk_reservation_bytes"} {
		extra := ""
		if i != 0 {
			extra = `,"disk":"private-disk","exported_node":"` + node + `"`
		}
		series = append(series, fmt.Sprintf(`{"metric":{"__name__":%q,"node":%q,"job":"longhorn","instance":"private-%s"%s},"values":[[%d,"0"],[%d,"%d"]]}`, name, node, node, extra, at-30, at, []int{1, 100, 40, 25}[i]))
	}
	return series
}

func diskFixtureBody(series []string) string {
	return `{"status":"success","data":{"resultType":"matrix","result":[` + strings.Join(series, ",") + `]}}`
}

func TestInventoryStorageDisksBoundedAndRedacted(t *testing.T) {
	h, _, dyn := inventoryFixture()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/query", r.URL.Path)
		q := r.URL.Query()
		assert.Len(t, q, 3)
		assert.Equal(t, `{job="longhorn",__name__=~"up|longhorn_disk_(capacity|usage|reservation)_bytes"}[2m]`, q.Get("query"))
		assert.Equal(t, "4s", q.Get("timeout"))
		now, err := time.Parse(time.RFC3339Nano, q.Get("time"))
		assert.NoError(t, err)
		series := diskFixtureSeries("node-a", now.Unix()-10)
		other := diskFixtureSeries("node-unlisted", now.Unix()-20)
		other[2] = strings.Replace(other[2], `"40"`, `"90"`, 1)
		fmt.Fprint(w, diskFixtureBody(append(series, other...)))
	}))
	t.Cleanup(server.Close)
	h.config = &config.Config{LoggingDeliveryPrometheusURL: server.URL}
	got, err := h.readInventoryVolumes(t.Context(), longhornSystemNamespace)
	require.NoError(t, err)
	require.Len(t, dyn.Actions(), 2)
	require.Equal(t, 3, got.Summary.Total)
	disks := got.DiskObservation
	require.NotNil(t, disks)
	require.Equal(t, "observed", disks.Status, disks)
	require.NotNil(t, disks.OldestSampleAt)
	require.WithinDuration(t, time.Now().Add(-20*time.Second), *disks.OldestSampleAt, 3*time.Second)
	require.Equal(t, []storageDisk{
		{Capacity: 100, Usage: 90, Reservation: 25, Available: 10},
		{Node: "node-a", Capacity: 100, Usage: 40, Reservation: 25, Available: 60},
	}, disks.Disks)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"disk_observation"`)
	require.NotContains(t, string(raw), "private-")
	require.NotContains(t, string(raw), "node-unlisted")
	other, err := h.readInventoryVolumes(t.Context(), "other")
	require.NoError(t, err)
	require.Nil(t, other.DiskObservation)
	require.Equal(t, int32(1), requests.Load())
}

func TestInventoryStorageDisksMissingPrometheusPreservesVolumes(t *testing.T) {
	h, _, _ := inventoryFixture()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/query", r.URL.Path)
		http.Redirect(w, r, "/private-location", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	oversize := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("time"))
		assert.NoError(t, err)
		fmt.Fprint(w, diskFixtureBody(diskFixtureSeries("node-a", now.Unix()-1)), strings.Repeat(" ", maxDeliveryBody))
	}))
	t.Cleanup(oversize.Close)
	for _, tc := range []struct{ url, reason string }{
		{"", "prometheus_unconfigured"},
		{server.URL + "/?query=private", "prometheus_invalid_url"},
		{server.URL, "prometheus_unavailable"},
		{oversize.URL, "invalid_response"},
	} {
		h.config = &config.Config{LoggingDeliveryPrometheusURL: tc.url}
		got, err := h.readInventoryVolumes(t.Context(), longhornSystemNamespace)
		require.NoError(t, err)
		require.Len(t, got.Volumes, 3)
		require.Equal(t, unknownStorageDisks(tc.reason), got.DiskObservation)
	}
}

func TestStorageDisksRejectUnreliableSeries(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	series := diskFixtureSeries("node-a", 990)
	body := diskFixtureBody(series)
	change := func(before, after string) string { return strings.Replace(body, before, after, 1) }
	for _, tc := range []struct{ name, body, reason string }{
		{"empty", diskFixtureBody(nil), "missing_series"},
		{"stale", diskFixtureBody(diskFixtureSeries("node-a", 909)), "stale_sample"},
		{"future", diskFixtureBody(diskFixtureSeries("node-a", 1001)), "invalid_sample"},
		{"uncovered replica", diskFixtureBody(diskFixtureSeries("node-b", 990)), "missing_series"},
		{"missing gauge", diskFixtureBody(series[:3]), "missing_series"},
		{"missing target", diskFixtureBody(series[1:]), "missing_series"},
		{"unhealthy target", change(`"1"`, `"0"`), "scrape_unhealthy"},
		{"duplicate", diskFixtureBody(append(series, series[2])), "duplicate_series"},
		{"mixed scrapes", change(`[990,`, `[980,`), "inconsistent_series"},
		{"repeated manager", strings.ReplaceAll(diskFixtureBody(append(series, diskFixtureSeries("node-b", 990)...)), "private-node-b", "private-node-a"), "inconsistent_series"},
		{"mixed targets", change("private-node-a", "private-node-b"), "inconsistent_series"},
		{"conflicting labels", change(`"exported_node":"node-a"`, `"exported_node":"node-b"`), "inconsistent_series"},
		{"oversized usage", change(`"40"`, `"101"`), "inconsistent_series"},
		{"oversized reservation", change(`"25"`, `"101"`), "inconsistent_series"},
		{"invalid number", change(`"100"`, `"NaN"`), "invalid_sample"},
		{"negative number", change(`"100"`, `"-1"`), "invalid_sample"},
		{"fractional number", change(`"100"`, `"1.5"`), "invalid_sample"},
		{"invalid response", `{}`, "invalid_response"},
		{"warning", change(`"data":`, `"warnings":["private"],"data":`), "invalid_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseStorageDisks([]byte(tc.body), now, map[string]bool{"node-a": true})
			require.Equal(t, unknownStorageDisks(tc.reason), got)
		})
	}
}
