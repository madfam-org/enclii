package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

type adminDriftEvent struct {
	ID         string `json:"id"`
	Resource   string `json:"resource"`
	Severity   string `json:"severity"`
	DetectedAt string `json:"detected_at"`
	Status     string `json:"status"`
}

type adminDriftListResponse struct {
	Events json.RawMessage `json:"events"`
}

// listEvents keeps the five original CLI fields. The API also returns raw
// drift_details, which must never become part of the list projection.
func (resp adminDriftListResponse) listEvents(status string) ([]adminDriftEvent, error) {
	if len(resp.Events) == 0 {
		return nil, fmt.Errorf("drift response is missing events")
	}
	var rows []struct {
		adminDriftEvent
		ResourceType string `json:"resource_type"`
		ResourceName string `json:"resource_name"`
		Resolved     *bool  `json:"resolved"`
	}
	if err := json.Unmarshal(resp.Events, &rows); err != nil {
		return nil, fmt.Errorf("decode drift events: %w", err)
	}
	// A successful query with no rows returns {"events": null}.
	events := make([]adminDriftEvent, 0, len(rows))
	for _, row := range rows {
		e := row.adminDriftEvent
		switch {
		case row.ResourceType != "" && row.ResourceName != "":
			e.Resource = row.ResourceType + "/" + row.ResourceName
		case row.ResourceName != "":
			e.Resource = row.ResourceName
		case e.Resource == "":
			e.Resource = "unknown"
		}
		// A missing boolean is not evidence of an unresolved event. Older
		// responses may supply the status string instead.
		if row.Resolved != nil {
			e.Status = "open"
			if *row.Resolved {
				e.Status = "resolved"
			}
		} else if e.Status == "" {
			e.Status = "unknown"
		}
		if status != "" {
			if e.Status != "open" && e.Status != "resolved" {
				return nil, fmt.Errorf("cannot filter drift events without resolution status")
			}
			if e.Status != status {
				continue
			}
		}
		events = append(events, e)
	}
	return events, nil
}

func newAdminDriftCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "drift",
		Short: "Inspect and resolve cluster drift events",
	}
	cmd.AddCommand(newAdminDriftListCommand(cfg))
	cmd.AddCommand(newAdminDriftGetCommand(cfg))
	cmd.AddCommand(newAdminDriftResolveCommand(cfg))
	return cmd
}

func newAdminDriftListCommand(cfg *config.Config) *cobra.Command {
	var status string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List drift events",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var resolved string
			if cmd.Flags().Changed("status") {
				switch status {
				case "open":
					resolved = "false"
				case "resolved":
					resolved = "true"
				default:
					return &exitcodes.ValidationError{Err: fmt.Errorf("--status must be open or resolved")}
				}
			}
			path := "/v1/admin/drift" + queryString(map[string]string{"resolved": resolved})
			var resp adminDriftListResponse
			if err := apiRequest(cmd.Context(), cfg, "GET", path, nil, &resp); err != nil {
				return fmt.Errorf("list drift events: %w", err)
			}
			events, err := resp.listEvents(status)
			if err != nil {
				return err
			}
			if jsonOut {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(events)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tRESOURCE\tSEVERITY\tDETECTED\tSTATUS")
			for _, e := range events {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.ID, e.Resource, e.Severity, e.DetectedAt, e.Status)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "Filter by status (open or resolved)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit machine-readable JSON")
	return cmd
}

func newAdminDriftGetCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show drift event detail",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var resp map[string]interface{}
			path := fmt.Sprintf("/v1/admin/drift/%s", args[0])
			if err := apiRequest(context.Background(), cfg, "GET", path, nil, &resp); err != nil {
				return fmt.Errorf("get drift event: %w", err)
			}
			return emitJSON(resp)
		},
	}
	return cmd
}

func newAdminDriftResolveCommand(cfg *config.Config) *cobra.Command {
	var reason string
	var force bool
	cmd := &cobra.Command{
		Use:   "resolve <id>",
		Short: "Mark a drift event as resolved",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if reason == "" {
				return &exitcodes.ValidationError{Err: fmt.Errorf("--reason is required")}
			}
			if !force {
				return &exitcodes.ValidationError{Err: fmt.Errorf("re-run with --force to resolve drift event")}
			}
			path := fmt.Sprintf("/v1/admin/drift/%s/resolve", args[0])
			if err := apiRequest(context.Background(), cfg, "POST", path, map[string]string{"reason": reason}, nil); err != nil {
				return fmt.Errorf("resolve drift: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Drift event resolved.")
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "Resolution reason (required)")
	cmd.Flags().BoolVar(&force, "force", false, "Confirm resolution")
	return cmd
}
