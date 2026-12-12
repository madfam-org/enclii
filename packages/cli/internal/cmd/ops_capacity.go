package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

const capacityBasis = "Running regular-container requests only. Excludes init containers, overhead and pending demand. Fit is an upper bound, not utilization, admission or failover proof."

// Decode only the fields needed for the report. Missing counters must never
// silently become spare capacity.
type capacityInput struct {
	Status string
	Data   struct {
		At     time.Time `json:"synced_at"`
		Totals struct{ Nodes, Pods int }
		Nodes  []struct {
			Name, Role, Status string
			Conditions         []struct{ Type, Status string }
			Taints             []struct{ Effect string }
			Allocatable, Used  map[string]*int64
		}
		Pods []struct{ Phase string }
	}
}
type capacityScenario struct {
	Reserve int64 `json:"reserve_percent"`
	CPU     int64 `json:"cpu_millicores"`
	Memory  int64 `json:"memory_mib"`
	Surge   int64 `json:"surge_pods"`
}
type capacityVector struct {
	CPU    int64 `json:"cpu_millicores"`
	Memory int64 `json:"memory_bytes"`
	Pods   int64 `json:"pods"`
}
type capacityNode struct {
	Name        string         `json:"name"`
	Role        string         `json:"role"`
	Exclusion   string         `json:"excluded_reason,omitempty"`
	Allocatable capacityVector `json:"allocatable"`
	Requests    capacityVector `json:"requests"`
	Balance     capacityVector `json:"after_reserve"`
	Fit         int64          `json:"fit_before_surge"`
}
type capacityResult struct {
	At       time.Time        `json:"synced_at"`
	Basis    string           `json:"basis"`
	Scenario capacityScenario `json:"scenario"`
	Pending  int              `json:"pending_pods"`
	Eligible int              `json:"eligible_workers"`
	Fit      int64            `json:"steady_pod_ceiling"`
	Nodes    []capacityNode   `json:"nodes"`
}

func newOpsCapacityCommand(cfg *config.Config) *cobra.Command {
	var scenario capacityScenario
	var asJSON bool
	c := &cobra.Command{Use: "capacity", Short: "Estimate incremental pod fit on ready workers from topology requests", Args: cobra.NoArgs,
		Long: "Read the operator topology once and model one identical workload per run. " + capacityBasis,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if scenario.Reserve < 0 || scenario.Reserve > 100 || scenario.CPU <= 0 || scenario.Memory <= 0 || scenario.Memory > 1<<40 || scenario.Surge < 0 {
				return &exitcodes.ValidationError{Err: errors.New("use 0–100 percent reserve, positive CPU and memory, and nonnegative surge")}
			}
			var reply capacityInput
			req := operationRequest{Operation: "ops.inventory.topology", DryRun: true}
			resp, err := apiRequestResponse(cmd.Context(), cfg, http.MethodPost, opsPath("inventory", "topology"), req)
			if err != nil {
				return errors.New("capacity inventory request failed")
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode == http.StatusUnauthorized {
				return &exitcodes.AuthenticationError{Err: errors.New("unauthorized — run enclii login to refresh credentials")}
			}
			if resp.StatusCode != http.StatusOK {
				return errors.New("capacity inventory unavailable; check operator access and topology support")
			}
			const maximum = 32 << 20
			raw, err := io.ReadAll(io.LimitReader(resp.Body, maximum+1))
			if err != nil || len(raw) > maximum || json.Unmarshal(raw, &reply) != nil {
				return errors.New("oversized or invalid capacity response")
			}
			report, err := workerCapacity(reply, scenario)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(w).Encode(report)
			}
			fmt.Fprintln(w, report.At.UTC().Format(time.RFC3339), report.Basis)
			fmt.Fprintf(w, "Reserve %d%% per node. One pod requests %dm CPU and %d MiB.\n", scenario.Reserve, scenario.CPU, scenario.Memory)
			table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(table, "NODE\tROLE\tREMAINING mCPU\tREMAINING MiB\tPOD SLOTS\tFIT BEFORE SURGE\tEXCLUDED")
			for _, n := range report.Nodes {
				fmt.Fprintf(table, "%s\t%s\t%d\t%.1f\t%d\t%d\t%s\n", n.Name, n.Role, n.Balance.CPU, float64(n.Balance.Memory)/(1<<20), n.Balance.Pods, n.Fit, n.Exclusion)
			}
			if err := table.Flush(); err != nil {
				return err
			}
			_, err = fmt.Fprintf(w, "%d eligible workers, %d pending pods across all roles. Steady pod ceiling after %d surge slots: %d\n", report.Eligible, report.Pending, scenario.Surge, report.Fit)
			return err
		}}
	f := c.Flags()
	f.Int64Var(&scenario.Reserve, "reserve-percent", 25, "Keep this percent of each worker's allocatable CPU, memory and pod slots in reserve")
	f.Int64Var(&scenario.CPU, "cpu-m", 100, "CPU request per pod in millicores")
	f.Int64Var(&scenario.Memory, "memory-mib", 256, "Memory request per pod in MiB")
	f.Int64Var(&scenario.Surge, "surge", 1, "Additional identical pods to allow for one rollout across the pool")
	f.BoolVar(&asJSON, "json", false, "Emit a machine-readable capacity report")
	return c
}

func capacityValues(raw map[string]*int64, pods string) (capacityVector, bool) {
	c, m, p := raw["cpu_millicores"], raw["memory_bytes"], raw[pods]
	if c == nil || m == nil || p == nil || *c < 0 || *m < 0 || *p < 0 || *p > 1<<31 {
		return capacityVector{}, false
	}
	return capacityVector{*c, *m, *p}, true
}

func workerCapacity(reply capacityInput, s capacityScenario) (capacityResult, error) {
	data := reply.Data
	invalid := errors.New("incomplete or invalid topology inventory")
	if reply.Status != "succeeded" || data.At.IsZero() || len(data.Nodes) == 0 || data.Totals.Nodes != len(data.Nodes) || data.Pods == nil || data.Totals.Pods != len(data.Pods) {
		return capacityResult{}, invalid
	}
	result := capacityResult{At: data.At, Basis: capacityBasis, Scenario: s}
	var running int64
	for _, p := range data.Pods {
		switch p.Phase {
		case "Pending":
			result.Pending++
		case "Running":
			running++
		case "Succeeded", "Failed", "Unknown":
		default:
			return capacityResult{}, invalid
		}
	}
	// Floor each budget before subtracting requests. Retain negative balances
	// in the report, but never let a deficit cancel fit on a different worker.
	remaining := func(value, requests int64) int64 {
		pct := 100 - s.Reserve
		return value/100*pct + value%100*pct/100 - requests
	}
	seen := map[string]bool{}
	for _, node := range data.Nodes {
		a, ok := capacityValues(node.Allocatable, "pods")
		u, valid := capacityValues(node.Used, "pod_count")
		if !ok || !valid || a.CPU == 0 || a.Memory == 0 || a.Pods == 0 || node.Name == "" || seen[node.Name] || node.Status == "" || node.Role == "" || strings.IndexFunc(node.Name+node.Role, unicode.IsControl) >= 0 || node.Conditions == nil || node.Taints == nil {
			return capacityResult{}, invalid
		}
		seen[node.Name] = true
		running -= u.Pods
		n := capacityNode{Name: node.Name, Role: node.Role, Allocatable: a, Requests: u, Balance: capacityVector{remaining(a.CPU, u.CPU), remaining(a.Memory, u.Memory), remaining(a.Pods, u.Pods)}}
		switch {
		case node.Role != "worker":
			n.Exclusion = "non-worker"
		case node.Status != "Ready":
			n.Exclusion = "not ready"
		case len(node.Taints) > 0:
			n.Exclusion = "tainted"
		default:
			ready := false
			for _, c := range node.Conditions {
				if c.Type == "Ready" {
					ready = c.Status == "True"
				}
				if (strings.HasSuffix(c.Type, "Pressure") || c.Type == "NetworkUnavailable") && c.Status != "False" {
					n.Exclusion = "pressure or impaired network"
				}
			}
			if !ready {
				n.Exclusion = "readiness unconfirmed"
			}
		}
		if n.Exclusion == "" {
			result.Eligible++
			n.Fit = max(0, min(n.Balance.CPU/s.CPU, n.Balance.Memory/(s.Memory<<20), n.Balance.Pods))
			result.Fit += n.Fit
		}
		result.Nodes = append(result.Nodes, n)
	}
	if running != 0 {
		return capacityResult{}, invalid
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].Name < result.Nodes[j].Name })
	result.Fit = max(0, result.Fit-s.Surge)
	return result, nil
}
