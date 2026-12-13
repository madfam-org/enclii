package cmd

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const placementBasis = "Longhorn replica records by distinct host. Target 0 means unknown. Each host counts attached volumes with running replicas and detached volumes with assignments. Isolation counts only volumes losing their last such host, excluding incomplete evidence. Logical bytes count each exposed volume once per host, including isolated volumes. Raw observed free space on other hosts includes reservations and ignores placement. Neither metric proves recovery or rebuild capacity."

// Ignore consumer attachments and tenant metadata. Replica hosts come from
// replica.spec.nodeID, independently of which node mounted the volume.
type placementInput struct {
	Status string
	Data   struct {
		At      time.Time `json:"synced_at"`
		Summary struct{ Total *int }
		Disk    *placementDiskInput `json:"disk_observation"`
		Volumes []struct {
			Name, State string
			Size        int64 `json:"size_bytes"`
			Target      *int  `json:"replica_count_target"`
			Replicas    []struct {
				Name    string
				Node    *string
				Running *bool
			}
		}
	}
}

type placementGroup struct {
	State    string `json:"state"`
	Target   int    `json:"replica_target"`
	Assigned int    `json:"assigned_hosts"`
	Running  int    `json:"running_hosts"`
	Unplaced int    `json:"unplaced_replicas"`
	Volumes  int    `json:"volumes"`
}
type placementLoss struct {
	Host         string `json:"host"`
	AttachedHere int    `json:"attached_running_here"`
	DetachedHere int    `json:"detached_assigned_here"`
	Attached     int    `json:"attached_without_running_host"`
	Detached     int    `json:"detached_without_assigned_host"`
}
type placementReport struct {
	At              time.Time        `json:"synced_at"`
	Basis           string           `json:"basis"`
	Volumes         int              `json:"volumes"`
	AttachedUnknown int              `json:"attached_unknown"`
	DetachedUnknown int              `json:"detached_unknown"`
	Other           int              `json:"other_states"`
	Groups          []placementGroup `json:"groups"`
	Loss            []placementLoss  `json:"host_loss"`
	Recovery        []hostRecovery   `json:"recovery"`
	DiskStatus      string           `json:"disk_status"`
	OldestSample    *time.Time       `json:"oldest_disk_sample_at,omitempty"`
}

func newOpsStorageReplicaPlacementCommand(cfg *config.Config) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use: "replica-placement", Args: cobra.NoArgs,
		Short: "Count Longhorn replica hosts and exposure to each single-host loss",
		Long:  "Read the platform volume inventory once. " + placementBasis,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var reply placementInput
			if err := readCapacityInventory(cmd, cfg, "volumes", &reply); err != nil {
				return err
			}
			report, err := summarizePlacement(reply)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(report)
			}
			fmt.Fprintln(out, report.At.UTC().Format(time.RFC3339), report.Basis)
			fmt.Fprintf(out, "%d volumes. Unknown host evidence: %d attached, %d detached. Other states: %d.\n", report.Volumes, report.AttachedUnknown, report.DetachedUnknown, report.Other)
			table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(table, "STATE\tTARGET\tASSIGNED HOSTS\tRUNNING HOSTS\tUNPLACED REPLICAS\tVOLUMES")
			for _, g := range report.Groups {
				fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\t%d\n", g.State, g.Target, g.Assigned, g.Running, g.Unplaced, g.Volumes)
			}
			fmt.Fprintln(table, "\nLOST HOST\tATTACHED HERE\tDETACHED HERE\tATTACHED ISOLATED\tDETACHED ISOLATED")
			for _, l := range report.Loss {
				fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\n", l.Host, l.AttachedHere, l.DetachedHere, l.Attached, l.Detached)
			}
			fmt.Fprintln(table, "\nLOST HOST\tATTACHED LOGICAL B\tDETACHED LOGICAL B\tUNKNOWN SIZES\tOBSERVED FREE B ELSEWHERE\tLARGEST DISK FREE B ELSEWHERE")
			for _, h := range report.Recovery {
				fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%s\t%s\n", h.Host, h.AttachedBytes, h.DetachedBytes, h.UnknownSizes, displayBytes(h.Free), displayBytes(h.Largest))
			}
			fmt.Fprintln(table, "Disk observations:", report.DiskStatus)
			if report.OldestSample != nil {
				fmt.Fprintln(table, "Oldest sample:", report.OldestSample.UTC().Format(time.RFC3339))
			}
			return table.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit a machine-readable replica placement report")
	return cmd
}

func summarizePlacement(reply placementInput) (placementReport, error) {
	d := reply.Data
	invalid := errors.New("incomplete or invalid volume inventory")
	if reply.Status != "succeeded" || d.At.IsZero() || d.Summary.Total == nil || d.Volumes == nil || *d.Summary.Total != len(d.Volumes) {
		return placementReport{}, invalid
	}
	result := placementReport{At: d.At, Basis: placementBasis, Volumes: len(d.Volumes), Groups: []placementGroup{}, Loss: []placementLoss{}}
	volumes, replicas := map[string]bool{}, map[string]bool{}
	groups := map[placementGroup]int{}
	hosts := map[string]*placementLoss{}
	exposure := map[string]*hostRecovery{}
	for _, v := range d.Volumes {
		if v.Name == "" || volumes[v.Name] || v.State == "" || v.Target == nil || *v.Target < 0 || v.Replicas == nil {
			return placementReport{}, invalid
		}
		volumes[v.Name] = true
		assigned, running := map[string]bool{}, map[string]bool{}
		g := placementGroup{State: v.State, Target: *v.Target}
		runningUnplaced := false
		for _, r := range v.Replicas {
			if r.Name == "" || replicas[r.Name] || r.Node == nil || r.Running == nil {
				return placementReport{}, invalid
			}
			replicas[r.Name] = true
			host := *r.Node
			if host == "" {
				g.Unplaced++
				runningUnplaced = runningUnplaced || *r.Running
				continue
			}
			if strings.IndexFunc(host, unicode.IsControl) >= 0 || strings.TrimSpace(host) != host {
				return placementReport{}, invalid
			}
			if hosts[host] == nil {
				hosts[host] = &placementLoss{Host: host}
				exposure[host] = &hostRecovery{Host: host}
			}
			assigned[host] = true
			if *r.Running {
				running[host] = true
			}
		}
		g.Assigned, g.Running = len(assigned), len(running)
		// Only a unique host can remove the last observed copy. Stopped
		// replicas are expected for detached volumes, so use placement there.
		switch v.State {
		case "attached":
			if runningUnplaced || len(running) == 0 {
				result.AttachedUnknown++
			}
			for h := range running {
				hosts[h].AttachedHere++
				if !exposure[h].addSize(&exposure[h].AttachedBytes, v.Size) {
					return placementReport{}, invalid
				}
				if !runningUnplaced && len(running) == 1 {
					hosts[h].Attached++
				}
			}
		case "detached":
			if g.Unplaced > 0 || len(assigned) == 0 {
				result.DetachedUnknown++
			}
			for h := range assigned {
				hosts[h].DetachedHere++
				if !exposure[h].addSize(&exposure[h].DetachedBytes, v.Size) {
					return placementReport{}, invalid
				}
				if g.Unplaced == 0 && len(assigned) == 1 {
					hosts[h].Detached++
				}
			}
		default:
			g.State = "other"
			result.Other++
		}
		groups[g]++
	}
	for group, count := range groups {
		group.Volumes = count
		result.Groups = append(result.Groups, group)
	}
	slices.SortFunc(result.Groups, func(a, b placementGroup) int {
		return cmp.Or(cmp.Compare(a.State, b.State), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Assigned, b.Assigned), cmp.Compare(a.Running, b.Running), cmp.Compare(a.Unplaced, b.Unplaced))
	})
	result.DiskStatus = "unknown"
	result.Recovery = []hostRecovery{}
	if d.Disk.valid(d.At, hosts) {
		result.DiskStatus = "observed"
		result.OldestSample = &d.Disk.At
	}
	for _, h := range slices.Sorted(maps.Keys(hosts)) {
		if result.DiskStatus == "observed" {
			exposure[h].observe(d.Disk)
		}
		result.Recovery = append(result.Recovery, *exposure[h])
		result.Loss = append(result.Loss, *hosts[h])
	}
	return result, nil
}
