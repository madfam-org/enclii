package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

// The service metrics handler sums only pods with matching metrics samples.
// Its memory_usage_mb field is bytes divided by 1024², hence MiB.
type serviceResourceSample struct {
	ServiceID string   `json:"service_id"`
	Status    string   `json:"status"`
	PodCount  *int     `json:"pod_count"`
	CPU       *float64 `json:"cpu_usage_millicores"`
	Memory    *float64 `json:"memory_usage_mb"`
	Measured  bool     `json:"measured"`
}

func fetchServiceResources(ctx context.Context, cfg *config.Config, id uuid.UUID) (*serviceResourceSample, error) {
	// Handle status codes locally so API error bodies never reach the terminal.
	resp, err := apiRequestResponse(ctx, cfg, http.MethodGet, "/v1/services/"+id.String()+"/metrics", nil)
	if err != nil {
		return nil, fmt.Errorf("service metrics request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, &exitcodes.AuthenticationError{Err: fmt.Errorf("unauthorized — run enclii login to refresh credentials")}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("service metrics request failed (HTTP %d)", resp.StatusCode)
	}
	const maxBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	var sample serviceResourceSample
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &sample) != nil || sample.ServiceID != id.String() {
		return nil, fmt.Errorf("invalid service metrics response")
	}

	// A running service can have no matching pod samples. When collection
	// fails, the handler also emits placeholder zeroes for all three numbers.
	sample.Measured = false
	switch sample.Status {
	case "unknown", "metrics_unavailable":
		sample.PodCount = nil
	case "running":
		if sample.PodCount == nil || *sample.PodCount < 0 {
			return nil, fmt.Errorf("invalid or missing service metrics pod count")
		}
		if *sample.PodCount > 0 {
			if sample.CPU == nil || sample.Memory == nil || *sample.CPU < 0 || *sample.Memory < 0 {
				return nil, fmt.Errorf("invalid or missing service resource usage")
			}
			sample.Measured = true
		}
	default:
		return nil, fmt.Errorf("invalid or missing service metrics status")
	}
	if !sample.Measured {
		sample.CPU, sample.Memory = nil, nil
	}
	return &sample, nil
}

func renderServiceResources(w io.Writer, s *serviceResourceSample) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "METRIC\tVALUE")
	fmt.Fprintf(tw, "service\t%s\nstatus\t%s\n", s.ServiceID, s.Status)
	pods := "unknown"
	if s.PodCount != nil {
		pods = strconv.Itoa(*s.PodCount)
	}
	fmt.Fprintf(tw, "sampled pods\t%s\n", pods)
	if s.Measured {
		fmt.Fprintf(tw, "cpu\t%g millicores\nmemory\t%g MiB\n", *s.CPU, *s.Memory)
	} else {
		fmt.Fprintln(tw, "cpu and memory\tunavailable")
	}
	return tw.Flush()
}

func newObserveResourcesCommand(cfg *config.Config) *cobra.Command {
	var serviceID string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "resources",
		Short: "Show current CPU and memory totals for a service's sampled pods",
		Long: `Show aggregate CPU (millicores) and memory (MiB) for pods with matching samples.
Usage is unavailable when no pods have matching samples. JSON preserves the API's
memory_usage_mb key for MiB and reports measured=false with null usage when
no measurement exists.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireServiceFlag(serviceID); err != nil {
				return err
			}
			id, err := uuid.Parse(serviceID)
			if err != nil || id == uuid.Nil || !strings.EqualFold(id.String(), serviceID) {
				return &exitcodes.ValidationError{Err: fmt.Errorf("--service must be a service UUID")}
			}
			sample, err := fetchServiceResources(cmd.Context(), cfg, id)
			if err != nil {
				return err
			}
			if jsonOut {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(sample)
			}
			return renderServiceResources(cmd.OutOrStdout(), sample)
		},
	}
	cmd.Flags().StringVar(&serviceID, "service", "", "Service UUID (required)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit machine-readable JSON")
	return cmd
}
