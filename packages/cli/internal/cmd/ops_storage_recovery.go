package cmd

import (
	"math"
	"strconv"
	"time"
)

type hostRecovery struct {
	Host          string `json:"host"`
	AttachedBytes int64  `json:"attached_logical_bytes"`
	DetachedBytes int64  `json:"detached_logical_bytes"`
	UnknownSizes  int    `json:"unknown_sizes"`
	Free          *int64 `json:"observed_free_bytes_elsewhere"`
	Largest       *int64 `json:"largest_observed_free_bytes_elsewhere"`
}

// A missing size contributes to unknowns, never to evidence of an empty disk.
func (h *hostRecovery) addSize(total *int64, size int64) bool {
	if size < 0 || size > math.MaxInt64-*total {
		return false
	}
	if size == 0 {
		h.UnknownSizes++
	}
	*total += size
	return true
}

type placementDiskInput struct {
	Status string
	At     time.Time `json:"oldest_sample_at"`
	Disks  []struct {
		Node      string
		Capacity  *int64 `json:"capacity_bytes"`
		Used      *int64 `json:"usage_bytes"`
		Reserved  *int64 `json:"reservation_bytes"`
		Available *int64 `json:"available_bytes"`
	}
}

// Only compare host-attributed samples from the same observation window.
// Legacy, partial or contradictory observations must not break placement.
func (d *placementDiskInput) valid(at time.Time, hosts map[string]*placementLoss) bool {
	if d == nil || d.Status != "observed" || len(d.Disks) == 0 || d.At.IsZero() || d.At.Truncate(time.Second).After(at) || at.Sub(d.At) > 2*time.Minute {
		return false
	}
	seen := map[string]bool{}
	var free int64
	for _, disk := range d.Disks {
		if disk.Node == "" {
			continue
		}
		if hosts[disk.Node] == nil || disk.Capacity == nil || disk.Used == nil || disk.Reserved == nil || disk.Available == nil {
			return false
		}
		c, u, r, a := *disk.Capacity, *disk.Used, *disk.Reserved, *disk.Available
		if c <= 0 || u < 0 || u > c || r < 0 || r > c || a != c-u || a > math.MaxInt64-free {
			return false
		}
		free += a
		seen[disk.Node] = true
	}
	return len(seen) == len(hosts)
}

func (h *hostRecovery) observe(d *placementDiskInput) {
	var sum, largest int64
	for _, disk := range d.Disks {
		if disk.Node == "" || disk.Node == h.Host {
			continue
		}
		sum += *disk.Available
		largest = max(largest, *disk.Available)
	}
	h.Free, h.Largest = &sum, &largest
}

func displayBytes(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatInt(*n, 10)
}
