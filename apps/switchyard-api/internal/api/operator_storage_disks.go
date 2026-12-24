package api

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// One instant query with a short range selector preserves original scrape
// timestamps. The production Longhorn job scrapes every 30 seconds.
const storageDiskQuery = `{job="longhorn",__name__=~"up|longhorn_disk_(capacity|usage|reservation)_bytes"}[2m]`

type storageDiskObservation struct {
	Status         string        `json:"status"`
	Reason         string        `json:"reason,omitempty"`
	OldestSampleAt *time.Time    `json:"oldest_sample_at,omitempty"`
	Disks          []storageDisk `json:"disks,omitempty"`
}

type storageDisk struct {
	Node        string `json:"node"`
	Capacity    int64  `json:"capacity_bytes"`
	Usage       int64  `json:"usage_bytes"`
	Reservation int64  `json:"reservation_bytes"`
	// Raw free bytes. Scheduling also depends on placement, reservations
	// and Longhorn thresholds, none of which can be inferred from free space.
	Available int64 `json:"available_bytes"`
}

func unknownStorageDisks(reason string) *storageDiskObservation {
	return &storageDiskObservation{Status: "unknown", Reason: reason}
}

func (h *Handler) readStorageDisks(ctx context.Context, volumes []inventoryVolume) *storageDiskObservation {
	if h.config == nil || strings.TrimSpace(h.config.LoggingDeliveryPrometheusURL) == "" {
		return unknownStorageDisks("prometheus_unconfigured")
	}
	// Reuse the fixed logging delivery service and its bounded, no-redirect
	// client. No caller-supplied strings enter this request.
	endpoint, err := url.Parse(strings.TrimSpace(h.config.LoggingDeliveryPrometheusURL))
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return unknownStorageDisks("prometheus_invalid_url")
	}
	now := time.Now().UTC()
	endpoint.Path = "/api/v1/query"
	endpoint.RawQuery = url.Values{"query": {storageDiskQuery}, "timeout": {"4s"}, "time": {now.Format(time.RFC3339Nano)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return unknownStorageDisks("prometheus_invalid_url")
	}
	res, err := loggingDeliveryHTTP.Do(req)
	if err != nil {
		return unknownStorageDisks("prometheus_unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return unknownStorageDisks("prometheus_unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxDeliveryBody+1))
	if err != nil || len(body) > maxDeliveryBody {
		return unknownStorageDisks("invalid_response")
	}
	replicaNodes := map[string]bool{}
	for _, volume := range volumes {
		for _, replica := range volume.Replicas {
			if replica.Node != "" {
				replicaNodes[replica.Node] = true
			}
		}
	}
	return parseStorageDisks(body, now, replicaNodes)
}

type storageDiskSeries struct {
	Metric struct {
		Name         string `json:"__name__"`
		Job          string `json:"job"`
		Node         string `json:"node"`
		ExportedNode string `json:"exported_node"`
		Instance     string `json:"instance"`
		Disk         string `json:"disk"`
	} `json:"metric"`
	Values [][]json.RawMessage `json:"values"`
}

func (s storageDiskSeries) latest() (time.Time, int64, bool) {
	if len(s.Values) == 0 {
		return time.Time{}, 0, false
	}
	pair := s.Values[len(s.Values)-1]
	var timestamp float64
	var raw string
	if len(pair) != 2 || json.Unmarshal(pair[0], &timestamp) != nil || timestamp <= 0 || timestamp > 1e10 || json.Unmarshal(pair[1], &raw) != nil {
		return time.Time{}, 0, false
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || value < 0 || value >= 1<<53 || value != math.Trunc(value) {
		return time.Time{}, 0, false
	}
	return time.UnixMilli(int64(math.Round(timestamp * 1000))).UTC(), int64(value), true
}

func parseStorageDisks(body []byte, now time.Time, replicaNodes map[string]bool) *storageDiskObservation {
	var result struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
		Data     struct {
			ResultType string              `json:"resultType"`
			Result     []storageDiskSeries `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &result) != nil || result.Status != "success" || len(result.Warnings) != 0 || result.Data.ResultType != "matrix" {
		return unknownStorageDisks("invalid_response")
	}
	if len(result.Data.Result) == 0 {
		return unknownStorageDisks("missing_series")
	}
	// Require a single healthy manager scrape per node and all three
	// readings from that same scrape per disk. Keep labels local.
	type scrape struct {
		at       time.Time
		instance string
		up       bool
		disks    map[string]map[string]int64
	}
	nodes := map[string]*scrape{}
	managers := map[string]bool{}
	oldest := now
	for _, series := range result.Data.Result {
		m := series.Metric
		if m.Job != "longhorn" || m.Node == "" || m.Instance == "" || (m.ExportedNode != "" && m.ExportedNode != m.Node) {
			return unknownStorageDisks("inconsistent_series")
		}
		at, value, ok := series.latest()
		if !ok || at.After(now) {
			return unknownStorageDisks("invalid_sample")
		}
		if now.Sub(at) > 90*time.Second {
			return unknownStorageDisks("stale_sample")
		}
		if at.Before(oldest) {
			oldest = at
		}
		n := nodes[m.Node]
		if n == nil {
			if managers[m.Instance] {
				return unknownStorageDisks("inconsistent_series")
			}
			managers[m.Instance] = true
			n = &scrape{at: at, instance: m.Instance, disks: map[string]map[string]int64{}}
			nodes[m.Node] = n
		}
		if n.instance != m.Instance || !n.at.Equal(at) {
			return unknownStorageDisks("inconsistent_series")
		}
		switch m.Name {
		case "up":
			if n.up {
				return unknownStorageDisks("duplicate_series")
			}
			if value != 1 || m.Disk != "" {
				return unknownStorageDisks("scrape_unhealthy")
			}
			n.up = true
		case "longhorn_disk_capacity_bytes", "longhorn_disk_usage_bytes", "longhorn_disk_reservation_bytes":
			if m.Disk == "" {
				return unknownStorageDisks("missing_series")
			}
			if n.disks[m.Disk] == nil {
				n.disks[m.Disk] = map[string]int64{}
			}
			if _, duplicate := n.disks[m.Disk][m.Name]; duplicate {
				return unknownStorageDisks("duplicate_series")
			}
			n.disks[m.Disk][m.Name] = value
		default:
			return unknownStorageDisks("invalid_response")
		}
	}
	for node := range replicaNodes {
		if nodes[node] == nil {
			return unknownStorageDisks("missing_series")
		}
	}
	out := &storageDiskObservation{Status: "observed", OldestSampleAt: &oldest}
	for node, n := range nodes {
		if !n.up || len(n.disks) == 0 {
			return unknownStorageDisks("missing_series")
		}
		for _, gauges := range n.disks {
			if len(gauges) != 3 {
				return unknownStorageDisks("missing_series")
			}
			d := storageDisk{Capacity: gauges["longhorn_disk_capacity_bytes"], Usage: gauges["longhorn_disk_usage_bytes"], Reservation: gauges["longhorn_disk_reservation_bytes"]}
			if d.Capacity == 0 || d.Usage > d.Capacity || d.Reservation > d.Capacity {
				return unknownStorageDisks("inconsistent_series")
			}
			if replicaNodes[node] {
				d.Node = node
			}
			d.Available = d.Capacity - d.Usage
			out.Disks = append(out.Disks, d)
		}
	}
	sort.Slice(out.Disks, func(i, j int) bool {
		a, b := out.Disks[i], out.Disks[j]
		if a.Available != b.Available {
			return a.Available < b.Available
		}
		if a.Node != b.Node {
			return a.Node < b.Node
		}
		if a.Capacity != b.Capacity {
			return a.Capacity < b.Capacity
		}
		return a.Reservation < b.Reservation
	})
	return out
}
