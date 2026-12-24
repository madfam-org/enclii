package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

const walQueueQuery = `{job="postgres",__name__=~"pg_archive_queue_(ready_files|ready_bytes|unmatched_files|oldest_seconds|position_bytes|observed_seconds)"}[15m]`

type walQueueSample struct {
	Observed time.Time `json:"observed_at"`
	Files    int64     `json:"ready_files"`
	Bytes    int64     `json:"ready_bytes"`
	Age      int64     `json:"oldest_seconds"`
}
type walQueueResult struct {
	Status   string          `json:"status"`
	Current  *walQueueSample `json:"current,omitempty"`
	Interval int64           `json:"interval_seconds,omitempty"`
	Peak     *int64          `json:"peak_sampled_bytes_per_second,omitempty"`
}

func (h *Handler) walQueue(ctx context.Context) walQueueResult {
	return parseWALQueue(h.backupMetrics(ctx, walQueueQuery))
}

// Preserve fresh depth during warmup. Only publish peak throughput for a
// contiguous window. LSN advances include padding from WAL segment switches.
func parseWALQueue(body []byte, now time.Time) walQueueResult {
	bad := walQueueResult{Status: "unknown"}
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
	n := len(env.Data.Result[0].Values)
	if n == 0 {
		return bad
	}
	instance := ""
	rows := map[string]backupSamples{}
	for _, s := range env.Data.Result {
		m := s.Metric
		if !strings.HasPrefix(m["__name__"], "pg_archive_queue_") || m["job"] != "postgres" || m["instance"] == "" || (instance != "" && instance != m["instance"]) || len(s.Values) != n {
			return bad
		}
		instance = m["instance"]
		rows[strings.TrimPrefix(m["__name__"], "pg_archive_queue_")] = s
	}
	var first, previous, lsn, peak int64
	var current walQueueSample
	for i := 0; i < n; i++ {
		var stamp time.Time
		var values [6]int64
		for j, k := range []string{"ready_files", "ready_bytes", "oldest_seconds", "unmatched_files", "observed_seconds", "position_bytes"} {
			s, ok := rows[k]
			if !ok {
				return bad
			}
			t, v, ok := (storageDiskSeries{Values: s.Values[i : i+1]}).latest()
			if !ok || t.After(now) || now.Sub(t) > 15*time.Minute || (j > 0 && !t.Equal(stamp)) {
				return bad
			}
			stamp = t
			values[j] = v
		}
		count, size, age, lost, ts, pos := values[0], values[1], values[2], values[3], values[4], values[5]
		if lost != 0 || (count == 0 && (size != 0 || age != 0)) || (count > 0 && size == 0) || pos == 0 || ts > stamp.Unix()+5 || ts < stamp.Unix()-10 {
			return bad
		}
		if i == 0 {
			first = ts
		} else {
			dt := ts - previous
			if dt <= 0 || dt > 75 || pos < lsn {
				return bad
			}
			if rate := (pos - lsn + dt - 1) / dt; rate > peak {
				peak = rate
			}
		}
		previous, lsn = ts, pos
		current = walQueueSample{Observed: time.Unix(ts, 0).UTC(), Files: count, Bytes: size, Age: age}
	}
	if now.Sub(current.Observed) > 90*time.Second || now.Sub(current.Observed) < -5*time.Second {
		return bad
	}
	out := walQueueResult{Status: "warming", Current: &current, Interval: previous - first}
	if out.Interval >= 780 {
		out.Status = "observed"
		out.Peak = &peak
	}
	return out
}
