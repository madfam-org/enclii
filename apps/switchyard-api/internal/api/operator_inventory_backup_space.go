package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Fixed server-side scope. No selectors, labels or upstream errors from callers.
const backupSpaceQuery = `{job="kubernetes-nodes",namespace="data",persistentvolumeclaim=~"postgres-pvc|pgbackrest-spool-pvc",__name__=~"kubelet_volume_stats_(capacity|available|used)_bytes"}[15m]`

type backupSpaceResult struct {
	Status      string                      `json:"status"`
	Filesystems map[string]backupFilesystem `json:"filesystems,omitempty"`
}
type backupFilesystem struct {
	AsOf      time.Time `json:"as_of"`
	Capacity  int64     `json:"capacity_bytes"`
	Available int64     `json:"available_bytes"`
	Used      int64     `json:"used_bytes"`
	Minimum   int64     `json:"min_available_bytes"`
	Elapsed   int64     `json:"interval_seconds"`
	Change    int64     `json:"available_delta_bytes"`
}

func (h *Handler) backupSpace(ctx context.Context) backupSpaceResult {
	body, now := h.backupMetrics(ctx, backupSpaceQuery)
	return parseBackupSpace(body, now)
}

// Only the built-in range selectors can reach the configured monitoring service.
func (h *Handler) backupMetrics(ctx context.Context, query string) ([]byte, time.Time) {
	if query != backupSpaceQuery && query != walQueueQuery && query != writeActivityQuery {
		return nil, time.Time{}
	}
	if h.config == nil {
		return nil, time.Time{}
	}
	u, e := url.Parse(strings.TrimSpace(h.config.LoggingDeliveryPrometheusURL))
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, time.Time{}
	}
	now := time.Now().UTC()
	u.Path = "/api/v1/query"
	u.RawQuery = url.Values{"query": {query}, "timeout": {"4s"}, "time": {now.Format(time.RFC3339Nano)}}.Encode()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return nil, time.Time{}
	}
	res, e := loggingDeliveryHTTP.Do(req)
	if e != nil {
		return nil, time.Time{}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, time.Time{}
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, maxDeliveryBody+1))
	if e != nil || len(body) > maxDeliveryBody {
		return nil, time.Time{}
	}
	return body, now
}

type backupSamples struct {
	Metric map[string]string   `json:"metric"`
	Values [][]json.RawMessage `json:"values"`
}

// Gross filesystem observations only. Never infer WAL rates or authorize a rollout.
func parseBackupSpace(body []byte, now time.Time) backupSpaceResult {
	bad := backupSpaceResult{Status: "unknown"}
	var env struct {
		Status          string
		Warnings, Infos []string
		Data            struct {
			ResultType string
			Result     []backupSamples
		}
	}
	if json.Unmarshal(body, &env) != nil || env.Status != "success" || len(env.Warnings)+len(env.Infos) != 0 || env.Data.ResultType != "matrix" || len(env.Data.Result) != 6 {
		return bad
	}
	by := map[string]map[string]backupSamples{"postgres-pvc": {}, "pgbackrest-spool-pvc": {}}
	instance := ""
	for _, s := range env.Data.Result {
		m := s.Metric
		group := by[m["persistentvolumeclaim"]]
		if group == nil || m["namespace"] != "data" || m["job"] != "kubernetes-nodes" || m["instance"] == "" || (instance != "" && instance != m["instance"]) {
			return bad
		}
		instance = m["instance"]
		key := m["__name__"]
		if _, ok := group[key]; ok {
			return bad
		}
		group[key] = s
	}
	out := backupSpaceResult{Status: "observed", Filesystems: map[string]backupFilesystem{}}
	for claim, group := range by {
		f, ok := backupWindow(group, now)
		if !ok {
			return bad
		}
		out.Filesystems[claim] = f
	}
	return out
}

func backupWindow(group map[string]backupSamples, now time.Time) (backupFilesystem, bool) {
	var f backupFilesystem
	var first time.Time
	var initial int64
	n := len(group["kubelet_volume_stats_available_bytes"].Values)
	for i := 0; i < n; i++ {
		var stamp time.Time
		var b [3]int64
		for j, name := range []string{"capacity", "available", "used"} {
			vals := group["kubelet_volume_stats_"+name+"_bytes"].Values
			if len(vals) != n {
				return f, false
			}
			t, v, ok := (storageDiskSeries{Values: vals[i : i+1]}).latest()
			if !ok || t.After(now) || now.Sub(t) > 15*time.Minute || (j > 0 && !stamp.Equal(t)) {
				return f, false
			}
			stamp = t
			b[j] = v
		}
		if b[0] <= 0 || b[1]+b[2] > b[0] {
			return f, false
		}
		if i == 0 {
			first = stamp
			initial = b[1]
			f.Minimum = b[1]
			f.Capacity = b[0]
		} else if !stamp.After(f.AsOf) || stamp.Sub(f.AsOf) > 90*time.Second || f.Capacity != b[0] {
			return f, false
		}
		if b[1] < f.Minimum {
			f.Minimum = b[1]
		}
		f.AsOf = stamp
		f.Available = b[1]
		f.Used = b[2]
	}
	f.Elapsed = int64(f.AsOf.Sub(first) / time.Second)
	f.Change = f.Available - initial
	return f, f.Elapsed >= 780 && now.Sub(f.AsOf) <= 90*time.Second
}
