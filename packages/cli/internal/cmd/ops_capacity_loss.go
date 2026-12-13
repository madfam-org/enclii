package cmd

import (
	"errors"
	"fmt"
	"io"
	"math"
	"text/tabwriter"
)

// A stress case retains all worker demand, even node-local pods and requests
// on cordoned workers. Only eligible surviving workers supply capacity.
type workerLoss struct {
	Lost      string         `json:"lost_worker"`
	Survivors int            `json:"eligible_survivors"`
	Raw       capacityVector `json:"balance_before_reserve"`
	Reserved  capacityVector `json:"balance_after_reserve"`
}

var errCapacityEvidence = errors.New("incomplete or inconsistent effective capacity evidence")

// Inputs are nonnegative counters. Guard aggregates as well as individual rows.
func (v *capacityVector) add(r capacityVector) error {
	if r.CPU < 0 || r.Memory < 0 || r.Pods < 0 || v.CPU > math.MaxInt64-r.CPU ||
		v.Memory > math.MaxInt64-r.Memory || v.Pods > math.MaxInt64-r.Pods {
		return errCapacityEvidence
	}
	v.CPU += r.CPU
	v.Memory += r.Memory
	v.Pods += r.Pods
	return nil
}

func (v capacityVector) minus(r capacityVector) capacityVector {
	return capacityVector{v.CPU - r.CPU, v.Memory - r.Memory, v.Pods - r.Pods}
}

// Use the complete new contract or the legacy contract, never a mixture.
func effectiveReservations(reply capacityInput, result *capacityResult) (map[string]capacityVector, error) {
	nodes := reply.Data.Nodes
	effective := nodes[0].Unschedulable != nil
	bound := make(map[string]capacityVector, len(nodes))
	running := make(map[string]int64, len(nodes))
	var unassigned capacityVector
	for _, n := range nodes {
		if (n.Unschedulable != nil) != effective {
			return nil, errCapacityEvidence
		}
		bound[n.Name] = capacityVector{}
	}
	for _, p := range reply.Data.Pods {
		if !effective {
			if p.Effective != nil {
				return nil, errCapacityEvidence
			}
			continue
		}
		if p.Phase == "Succeeded" || p.Phase == "Failed" {
			continue
		}
		cpu, memory := p.Effective["cpu_millicores"], p.Effective["memory_bytes"]
		if cpu == nil || memory == nil {
			return nil, errCapacityEvidence
		}
		demand := capacityVector{*cpu, *memory, 1}
		if p.Node == "" {
			if p.Phase != "Pending" || unassigned.add(demand) != nil {
				return nil, errCapacityEvidence
			}
			continue
		}
		current, ok := bound[p.Node]
		if !ok || current.add(demand) != nil {
			return nil, errCapacityEvidence
		}
		bound[p.Node] = current
		if p.Phase == "Running" {
			running[p.Node]++
		}
	}
	if effective {
		for _, n := range nodes {
			count := n.Used["pod_count"]
			if count == nil || running[n.Name] != *count {
				return nil, errCapacityEvidence
			}
		}
		result.Effective = true
		result.Unassigned = &unassigned
		result.Basis = effectiveBasis + " " + capacityLimits
	}
	return bound, nil
}

func workerLossScenarios(nodes []capacityNode) ([]workerLoss, error) {
	var raw, reserved, demand capacityVector
	losses := []workerLoss{}
	for _, n := range nodes {
		if n.Role == "worker" {
			if err := demand.add(n.Requests); err != nil {
				return nil, err
			}
		}
		if n.Exclusion != "" {
			continue
		}
		budget := n.Balance
		// Undo the subtraction of this worker's requests to recover its
		// rounded budget. Each component is bounded by allocatable.
		if raw.add(n.Allocatable) != nil || budget.add(n.Requests) != nil || reserved.add(budget) != nil {
			return nil, errCapacityEvidence
		}
		losses = append(losses, workerLoss{Lost: n.Name, Raw: n.Allocatable, Reserved: budget})
	}
	for i := range losses {
		loss := &losses[i]
		loss.Survivors = len(losses) - 1
		loss.Raw = raw.minus(loss.Raw).minus(demand)
		loss.Reserved = reserved.minus(loss.Reserved).minus(demand)
	}
	return losses, nil
}

func printWorkerLoss(w io.Writer, report capacityResult) error {
	fmt.Fprintf(w, "%d eligible workers, %d pending pods across all roles. Steady pod ceiling after %d surge slots: %d\n", report.Eligible, report.Pending, report.Scenario.Surge, report.Fit)
	if u := report.Unassigned; u != nil {
		fmt.Fprintf(w, "Unassigned across all roles (excluded): %d pods, %dm CPU, %.1f MiB\n", u.Pods, u.CPU, float64(u.Memory)/(1<<20))
	}
	if len(report.Loss) == 0 {
		_, err := fmt.Fprintln(w, "No eligible worker to model.")
		return err
	}
	fmt.Fprintln(w, "Retain all current worker requests. Negative balances indicate a shortfall.")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "LOST WORKER\tSURVIVORS\tRAW mCPU\tRAW MiB\tRAW SLOTS\tRESERVED mCPU LEFT\tRESERVED MiB LEFT\tRESERVED SLOTS LEFT")
	for _, l := range report.Loss {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f\t%d\t%d\t%.1f\t%d\n", l.Lost, l.Survivors, l.Raw.CPU, float64(l.Raw.Memory)/(1<<20), l.Raw.Pods, l.Reserved.CPU, float64(l.Reserved.Memory)/(1<<20), l.Reserved.Pods)
	}
	return tw.Flush()
}
