package api

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// ops.storage.backup-target reads what Longhorn does against its off-site
// backup store: the backup settings (the poll interval among them), the
// BackupTarget, every backup volume held in the store with its backup count,
// and the recurring jobs. Read-only: it lists custom resources in
// longhorn-system and changes nothing, in the cluster or in the store.
//
// It exists because the store's object-storage bill is made of listings, and
// Longhorn (v1.7.2 source) lists in two places:
//
//   - every poll: 6 + L1 + L2 + 3N listings for N backup volumes spread over
//     L1 and L2 hashed directories (backup target and backup volume
//     controllers, plus one connection-test listing per engine call);
//   - every backup deletion, which `retain` causes after each recurring run:
//     7 + D1 + D2 listings, one per directory of that volume's block tree.
//
// The read returns the inputs of both, and an estimate built from them that is
// labelled as an estimate. Nothing else in Enclii read these settings or the
// backup volumes before (the Longhorn read returned volumes only).
var (
	longhornBackupTargetGVR = schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "backuptargets"}
	longhornBackupVolumeGVR = schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "backupvolumes"}
	longhornBackupGVR       = schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "backups"}
	longhornRecurringJobGVR = schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "recurringjobs"}
)

const (
	longhornPollIntervalSetting        = "backupstore-poll-interval"
	longhornPollIntervalDefaultSeconds = 300
	longhornBackupVolumeLabel          = "backup-volume"
	longhornRecurringGroupLabelPrefix  = "recurring-job-group.longhorn.io/"
	longhornRecurringJobLabelPrefix    = "recurring-job.longhorn.io/"
	longhornDefaultRecurringGroup      = "default"
	longhornBackupBlockBytes           = 2 * 1024 * 1024
)

// longhornBackupSettings are the settings that decide how often and how
// widely Longhorn talks to the backup store. backup-target-credential-secret
// is the NAME of a Secret, never its content.
var longhornBackupSettings = []string{
	"allow-recurring-job-while-volume-detached",
	"backup-compression-method",
	"backup-concurrent-limit",
	"backup-target",
	"backup-target-credential-secret",
	longhornPollIntervalSetting,
	"failed-backup-ttl",
	"recurring-failed-jobs-history-limit",
	"recurring-job-max-retention",
	"recurring-successful-jobs-history-limit",
	"restore-concurrent-limit",
	"restore-volume-recurring-jobs",
}

type longhornBackupVolumeRow struct {
	Name    string `json:"name"`
	Backups int    `json:"backups"`
	// Completion evidence comes from non-deleting Backup CRs. Null means
	// unknown. A count of zero means no observed completed backup. Even a
	// dated completion is not a restore test.
	CompletedBackups *int       `json:"completed_backups"`
	LastCompletedAt  *time.Time `json:"last_completed_at"`
	LastBackupAt     string     `json:"last_backup_at,omitempty"`
	LastSyncedAt     string     `json:"last_synced_at,omitempty"`
	DataStoredBytes  int64      `json:"data_stored_bytes"`
	Blocks           int64      `json:"blocks"`
	VolumeState      string     `json:"volume_state"` // attached | detached | absent | <other Longhorn state>
	RecurringGroups  []string   `json:"recurring_groups,omitempty"`
}

type longhornRecurringJobRow struct {
	Name        string   `json:"name"`
	Task        string   `json:"task"`
	Cron        string   `json:"cron"`
	Retain      int64    `json:"retain"`
	Concurrency int64    `json:"concurrency"`
	Groups      []string `json:"groups,omitempty"`
	// Volumes is how many attached volumes the job selects today.
	Volumes int `json:"attached_volumes_selected"`
	// EstimatedListingsPerRun is set for backup jobs only: one deletion per
	// selected volume that already holds `retain` backups.
	EstimatedListingsPerRun int64 `json:"estimated_listings_per_run,omitempty"`
}

// longhornStoreVolumePath mirrors backupstore's getVolumePath: the first four
// hex characters of the SHA-512 of the volume name are its two directory
// layers under backupstore/volumes/.
func longhornStoreVolumeLayers(volume string) (string, string) {
	sum := sha512.Sum512([]byte(volume))
	hexed := hex.EncodeToString(sum[:])
	return hexed[0:2], hexed[0:4]
}

// expectedOccupied is the expected number of non-empty directories when
// `items` hashed names fall uniformly into `slots` directories.
func expectedOccupied(items int64, slots float64) int64 {
	if items <= 0 {
		return 0
	}
	return int64(math.Round(slots * (1 - math.Pow(1-1/slots, float64(items)))))
}

// longhornDeleteListings estimates the listings one backup deletion makes for
// a volume holding `blocks` blocks: 7 fixed, one per first-level and one per
// second-level directory of blocks/<xx>/<yy>/.
func longhornDeleteListings(blocks int64) int64 {
	return 7 + expectedOccupied(blocks, 256) + expectedOccupied(blocks, 65536)
}

func nestedStringOr(obj map[string]any, fallback string, fields ...string) string {
	if v, ok, _ := unstructured.NestedString(obj, fields...); ok {
		return v
	}
	return fallback
}

func nestedIntOr(obj map[string]any, fields ...string) int64 {
	if v, ok, _ := unstructured.NestedInt64(obj, fields...); ok {
		return v
	}
	if v, ok, _ := unstructured.NestedFloat64(obj, fields...); ok {
		return int64(v)
	}
	if v, ok, _ := unstructured.NestedString(obj, fields...); ok {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// longhornVolumeGroups returns the recurring-job groups and directly bound
// jobs of a volume. A volume with neither is in the default group.
func longhornVolumeGroups(labels map[string]string) ([]string, []string) {
	var groups, jobs []string
	for key, value := range labels {
		if value != "enabled" {
			continue
		}
		if g, ok := strings.CutPrefix(key, longhornRecurringGroupLabelPrefix); ok {
			groups = append(groups, g)
		}
		if j, ok := strings.CutPrefix(key, longhornRecurringJobLabelPrefix); ok {
			jobs = append(jobs, j)
		}
	}
	if len(groups) == 0 && len(jobs) == 0 {
		groups = []string{longhornDefaultRecurringGroup}
	}
	sort.Strings(groups)
	sort.Strings(jobs)
	return groups, jobs
}

func (h *Handler) listLonghorn(ctx context.Context, gvr schema.GroupVersionResource) ([]unstructured.Unstructured, error) {
	list, err := h.k8sClient.DynamicClient.Resource(gvr).Namespace(longhornSystemNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (h *Handler) readLonghornBackupTarget(ctx context.Context, operation, domain, action string) operatorOperationResponse {
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		return operatorReadUnavailable(operation, domain, action, "kubernetes dynamic client is not configured on switchyard-api")
	}
	var unreadable []gin.H
	read := func(name string, gvr schema.GroupVersionResource) ([]unstructured.Unstructured, bool) {
		items, err := h.listLonghorn(ctx, gvr)
		if err != nil {
			unreadable = append(unreadable, gin.H{"resource": name, "error": err.Error()})
			return nil, false
		}
		return items, true
	}

	settingValues, settingsErr := h.loadLonghornSettingValues(ctx)
	if settingsErr != nil {
		unreadable = append(unreadable, gin.H{"resource": "settings", "error": settingsErr.Error()})
	}
	targets, _ := read("backuptargets", longhornBackupTargetGVR)
	backupVolumes, _ := read("backupvolumes", longhornBackupVolumeGVR)
	backups, backupsReadable := read("backups", longhornBackupGVR)
	jobs, _ := read("recurringjobs", longhornRecurringJobGVR)
	volumes, _ := read("volumes", longhornVolumeGVR)
	if len(unreadable) == 6 {
		return operatorReadFailed(operation, domain, action, fmt.Errorf("no Longhorn resource could be read: %v", unreadable[0]["error"]))
	}

	// Settings and the poll interval.
	settings := make([]gin.H, 0, len(longhornBackupSettings))
	for _, name := range longhornBackupSettings {
		if value, ok := settingValues[name]; ok {
			settings = append(settings, gin.H{"name": name, "value": value})
		}
	}
	poll := gin.H{"setting": longhornPollIntervalSetting, "default_seconds": longhornPollIntervalDefaultSeconds, "known": false}
	pollSeconds := int64(-1)
	if raw, ok := settingValues[longhornPollIntervalSetting]; ok {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			pollSeconds = n
			poll["known"], poll["seconds"], poll["polling_enabled"] = true, n, n > 0
		} else {
			poll["value"] = raw
		}
	}

	targetRows := make([]gin.H, 0, len(targets))
	for _, item := range targets {
		row := gin.H{
			"name":           item.GetName(),
			"url":            nestedStringOr(item.Object, "", "spec", "backupTargetURL"),
			"poll_interval":  nestedStringOr(item.Object, "", "spec", "pollInterval"),
			"last_synced_at": nestedStringOr(item.Object, "", "status", "lastSyncedAt"),
		}
		if available, ok, _ := unstructured.NestedBool(item.Object, "status", "available"); ok {
			row["available"] = available
		}
		targetRows = append(targetRows, row)
	}

	// Volumes in the cluster: state and recurring groups.
	type clusterVolume struct {
		state  string
		groups []string
		jobs   []string
	}
	cluster := map[string]clusterVolume{}
	volumeStates := map[string]int{}
	for _, item := range volumes {
		state := nestedStringOr(item.Object, "unknown", "status", "state")
		groups, direct := longhornVolumeGroups(item.GetLabels())
		cluster[item.GetName()] = clusterVolume{state: state, groups: groups, jobs: direct}
		volumeStates[state]++
	}

	// Backups per backup volume.
	backupCount := map[string]int{}
	backupStates := map[string]int{}
	type completionSummary struct {
		count       int
		latest      time.Time
		missingTime bool
	}
	completed := map[string]completionSummary{}
	ambiguous := map[string]bool{}
	now := time.Now()
	for _, item := range backups {
		volume := item.GetLabels()[longhornBackupVolumeLabel]
		statusVolume := nestedStringOr(item.Object, "", "status", "volumeName")
		if volume == "" {
			volume = statusVolume
		}
		backupCount[volume]++
		state := nestedStringOr(item.Object, "unknown", "status", "state")
		backupStates[state]++
		if state != "Completed" || item.GetDeletionTimestamp() != nil {
			continue
		}
		// Preserve the legacy listing estimate above. Conflicting identities
		// prevent us from attributing a completion to either volume.
		if volume == "" || (statusVolume != "" && statusVolume != volume) {
			ambiguous[volume], ambiguous[statusVolume] = true, true
			continue
		}
		c := completed[volume]
		c.count++
		at, err := time.Parse(time.RFC3339Nano, nestedStringOr(item.Object, "", "status", "backupCreatedAt"))
		if err != nil || at.IsZero() || at.After(now) {
			c.missingTime = true
		} else if at.After(c.latest) {
			c.latest = at.UTC()
		}
		completed[volume] = c
	}

	rows := make([]longhornBackupVolumeRow, 0, len(backupVolumes))
	byState := map[string]int{}
	blocksByVolume := map[string]int64{}
	layer1, layer2 := map[string]bool{}, map[string]bool{}
	var totalBackups int
	var totalStored int64
	for _, item := range backupVolumes {
		name := item.GetName()
		stored := nestedIntOr(item.Object, "status", "dataStored")
		row := longhornBackupVolumeRow{
			Name:            name,
			Backups:         backupCount[name],
			LastBackupAt:    nestedStringOr(item.Object, "", "status", "lastBackupAt"),
			LastSyncedAt:    nestedStringOr(item.Object, "", "status", "lastSyncedAt"),
			DataStoredBytes: stored,
			Blocks:          stored / longhornBackupBlockBytes,
			VolumeState:     "absent",
		}
		// An unbound completion could belong to any row. A single undated
		// completion makes the latest instant unknowable for its volume.
		if backupsReadable && !ambiguous[""] && !ambiguous[name] {
			c := completed[name]
			row.CompletedBackups = &c.count
			if c.count > 0 && !c.missingTime {
				row.LastCompletedAt = &c.latest
			}
		}
		if v, ok := cluster[name]; ok {
			row.VolumeState, row.RecurringGroups = v.state, v.groups
		}
		l1, l2 := longhornStoreVolumeLayers(name)
		layer1[l1], layer2[l2] = true, true
		blocksByVolume[name] = row.Blocks
		byState[row.VolumeState]++
		totalBackups += row.Backups
		totalStored += stored
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].DataStoredBytes != rows[j].DataStoredBytes {
			return rows[i].DataStoredBytes > rows[j].DataStoredBytes
		}
		return rows[i].Name < rows[j].Name
	})

	// Recurring jobs and what each one selects.
	allowDetached := strings.EqualFold(settingValues["allow-recurring-job-while-volume-detached"], "true")
	jobRows := make([]longhornRecurringJobRow, 0, len(jobs))
	for _, item := range jobs {
		groups, _, _ := unstructured.NestedStringSlice(item.Object, "spec", "groups")
		row := longhornRecurringJobRow{
			Name:        item.GetName(),
			Task:        nestedStringOr(item.Object, "", "spec", "task"),
			Cron:        nestedStringOr(item.Object, "", "spec", "cron"),
			Retain:      nestedIntOr(item.Object, "spec", "retain"),
			Concurrency: nestedIntOr(item.Object, "spec", "concurrency"),
			Groups:      groups,
		}
		inGroups := map[string]bool{}
		for _, g := range groups {
			inGroups[g] = true
		}
		for name, v := range cluster {
			if v.state != "attached" && !allowDetached {
				continue
			}
			selected := false
			for _, g := range v.groups {
				selected = selected || inGroups[g]
			}
			for _, j := range v.jobs {
				selected = selected || j == row.Name
			}
			if !selected {
				continue
			}
			row.Volumes++
			if strings.HasPrefix(row.Task, "backup") && int64(backupCount[name]) >= row.Retain {
				row.EstimatedListingsPerRun += longhornDeleteListings(blocksByVolume[name])
			}
		}
		jobRows = append(jobRows, row)
	}
	sort.Slice(jobRows, func(i, j int) bool { return jobRows[i].Name < jobRows[j].Name })

	n := int64(len(backupVolumes))
	perPoll := 6 + int64(len(layer1)) + int64(len(layer2)) + 3*n
	estimate := gin.H{
		"basis":                   "Longhorn v1.7.2 source: a poll with nothing changed makes 6 + L1 + L2 + 3N listings (N backup volumes in L1 and L2 hashed directories, plus one per system-backup version directory, not counted here) and 4N HEAD requests; deleting one backup makes 7 + D1 + D2 listings over that volume's block directories, estimated from data_stored_bytes. Estimates, not readings: compare with providers.cloudflare.r2",
		"backup_volumes":          n,
		"store_layer1_dirs":       len(layer1),
		"store_layer2_dirs":       len(layer2),
		"listings_per_poll":       perPoll,
		"head_requests_per_poll":  4 * n,
		"listings_per_day_polled": nil,
	}
	if pollSeconds > 0 {
		estimate["polls_per_day"] = 86400 / pollSeconds
		estimate["listings_per_day_polled"] = perPoll * (86400 / pollSeconds)
	} else if pollSeconds == 0 {
		estimate["polls_per_day"], estimate["listings_per_day_polled"] = 0, 0
	}

	data := gin.H{
		"namespace":      longhornSystemNamespace,
		"settings":       settings,
		"poll_interval":  poll,
		"backup_targets": targetRows,
		"backup_volumes": gin.H{
			"count":             len(rows),
			"by_volume_state":   byState,
			"backups":           totalBackups,
			"data_stored_bytes": totalStored,
			"rows":              rows,
		},
		"backups":        gin.H{"count": len(backups), "by_state": backupStates},
		"recurring_jobs": jobRows,
		"volumes":        gin.H{"count": len(volumes), "by_state": volumeStates},
		"estimate":       estimate,
	}
	resp := operatorReadSuccess(operation, domain, action, data)
	if len(unreadable) > 0 {
		data["unreadable"] = unreadable
		resp.Status = "partial"
		resp.Summary = "storage.backup-target read completed in part through Enclii"
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("%d Longhorn resource(s) could not be read; see data.unreadable (a forbidden answer means the switchyard-api ClusterRole of this build has not rolled out yet)", len(unreadable)))
	}
	return resp
}
