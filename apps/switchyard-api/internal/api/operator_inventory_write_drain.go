package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const writeActivityQuery = `{job="postgres",__name__=~"pg_drain_activity_(observed_seconds|row_changes|database_count|reset_sum|started_seconds|open_transactions|assigned_transactions|prepared_transactions|observable)"}[3m]`

type drainResult struct {
	Claim    claimObservation    `json:"claim"`
	Activity activityObservation `json:"activity"`
}

type claimObservation struct {
	Status     string `json:"status"`
	Requested  int64  `json:"requested_bytes,omitempty"`
	Capacity   int64  `json:"capacity_bytes,omitempty"`
	PVCapacity int64  `json:"volume_bytes,omitempty"`
	Expansion  bool   `json:"class_allows_expansion"`
	Filesystem string `json:"filesystem,omitempty"`
}

type activityObservation struct {
	Status string          `json:"status"`
	Window *activityWindow `json:"window,omitempty"`
}
type activityWindow struct {
	Observed time.Time `json:"observed_at"`
	Seconds  int64     `json:"seconds"`
	Changes  int64     `json:"row_changes"`
	Open     int64     `json:"max_open_transactions"`
	Assigned int64     `json:"max_assigned_transactions"`
	Prepared int64     `json:"max_prepared_transactions"`
}

func (h *Handler) writeDrain(ctx context.Context) drainResult {
	claim := readDatabaseClaim(ctx, h.opsKubeClient())
	body, now := h.backupMetrics(ctx, writeActivityQuery)
	return drainResult{Claim: claim, Activity: parseWriteActivity(body, now)}
}

// An observed match is a prerequisite only. Driver health, storage capacity,
// backups, maintenance authority and actual filesystem growth are separate.
func readDatabaseClaim(ctx context.Context, c kubernetes.Interface) claimObservation {
	bad := claimObservation{Status: "unknown"}
	if c == nil {
		return bad
	}
	pvc, err := c.CoreV1().PersistentVolumeClaims("data").Get(ctx, "postgres-pvc", metav1.GetOptions{})
	if err != nil || pvc.Name != "postgres-pvc" || pvc.Namespace != "data" || pvc.UID == "" || pvc.DeletionTimestamp != nil || pvc.Status.Phase != core.ClaimBound || pvc.Spec.VolumeName == "" || pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != "longhorn" || pvc.Spec.VolumeMode == nil || *pvc.Spec.VolumeMode != core.PersistentVolumeFilesystem {
		return bad
	}
	pv, err := c.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
	if err != nil || pv.Name != pvc.Spec.VolumeName || pv.DeletionTimestamp != nil || pv.Status.Phase != core.VolumeBound || pv.Spec.StorageClassName != "longhorn" || pv.Spec.VolumeMode == nil || *pv.Spec.VolumeMode != core.PersistentVolumeFilesystem {
		return bad
	}
	ref := pv.Spec.ClaimRef
	if ref == nil || ref.UID != pvc.UID || ref.Name != pvc.Name || ref.Namespace != pvc.Namespace {
		return bad
	}
	sc, err := c.StorageV1().StorageClasses().Get(ctx, "longhorn", metav1.GetOptions{})
	if err != nil || sc.Name != "longhorn" || sc.Provisioner != "driver.longhorn.io" || sc.DeletionTimestamp != nil {
		return bad
	}
	driver := pv.Spec.CSI
	if driver == nil || driver.Driver != sc.Provisioner || driver.VolumeHandle == "" || driver.ReadOnly {
		return bad
	}
	v := claimObservation{Status: "observed", Requested: pvc.Spec.Resources.Requests.Storage().Value(), Capacity: pvc.Status.Capacity.Storage().Value(), PVCapacity: pv.Spec.Capacity.Storage().Value(), Expansion: sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion}
	if v.Capacity <= 0 || v.Requested <= 0 || v.PVCapacity <= 0 {
		return bad
	}
	switch driver.FSType {
	case "ext4", "xfs":
		v.Filesystem = driver.FSType
	default:
		return bad
	}
	if v.Capacity != v.Requested || v.PVCapacity != v.Capacity || len(pvc.Status.Conditions) != 0 || len(pvc.Status.AllocatedResourceStatuses) != 0 {
		v.Status = "unsettled"
	}
	return v
}

// Never attest that producers have stopped. A sampled quiet interval does not
// cover every possible write or transaction between samples.
func parseWriteActivity(body []byte, now time.Time) activityObservation {
	bad := activityObservation{Status: "unknown"}
	var env struct {
		Status          string
		Warnings, Infos []string
		Data            struct {
			ResultType string
			Result     []backupSamples
		}
	}
	keys := []string{"observed_seconds", "row_changes", "database_count", "reset_sum", "started_seconds", "open_transactions", "assigned_transactions", "prepared_transactions", "observable"}
	if json.Unmarshal(body, &env) != nil || env.Status != "success" || len(env.Warnings)+len(env.Infos) > 0 || env.Data.ResultType != "matrix" || len(env.Data.Result) != len(keys) {
		return bad
	}
	series := map[string]backupSamples{}
	n := len(env.Data.Result[0].Values)
	instance := ""
	for _, s := range env.Data.Result {
		m := s.Metric
		key, ok := strings.CutPrefix(m["__name__"], "pg_drain_activity_")
		if !ok || m["job"] != "postgres" || m["instance"] == "" || (instance != "" && instance != m["instance"]) || n == 0 || len(s.Values) != n {
			return bad
		}
		instance = m["instance"]
		series[key] = s
	}
	var w activityWindow
	var first, previous [9]int64
	for i := 0; i < n; i++ {
		var v [9]int64
		var stamp time.Time
		for j, k := range keys {
			s, present := series[k]
			if !present {
				return bad
			}
			ts, val, valid := (storageDiskSeries{Values: s.Values[i : i+1]}).latest()
			if !valid || ts.After(now) || now.Sub(ts) > 3*time.Minute || (j > 0 && !ts.Equal(stamp)) {
				return bad
			}
			stamp = ts
			v[j] = val
		}
		if v[0] < stamp.Unix()-10 || v[0] > stamp.Unix()+5 || v[2] == 0 || v[4] == 0 || v[4] > v[0] || v[8] != 1 || v[6] > v[5] {
			return bad
		}
		if i == 0 {
			first = v
		} else if v[0] <= previous[0] || v[0]-previous[0] > 50 || v[1] < previous[1] || v[2] != first[2] || v[3] != first[3] || v[4] != first[4] {
			return bad
		}
		w.Open = max(w.Open, v[5])
		w.Assigned = max(w.Assigned, v[6])
		w.Prepared = max(w.Prepared, v[7])
		previous = v
	}
	w.Observed = time.Unix(previous[0], 0).UTC()
	if now.Sub(w.Observed) > 50*time.Second || now.Sub(w.Observed) < -5*time.Second {
		return bad
	}
	w.Seconds = previous[0] - first[0]
	w.Changes = previous[1] - first[1]
	if w.Seconds < 120 {
		return activityObservation{Status: "warming"}
	}
	return activityObservation{Status: "observed", Window: &w}
}
