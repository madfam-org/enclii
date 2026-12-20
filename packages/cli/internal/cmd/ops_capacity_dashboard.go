package cmd

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/asciiart"
	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

//go:embed capacity.html
var capacityPage string

func newCapacityDashboardCommand(cfg *config.Config) *cobra.Command {
	var output string
	c := &cobra.Command{
		Use: "dashboard", Args: cobra.NoArgs,
		Short: "Write a private, offline HTML snapshot of pod fit and single-host exposure",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(output) == "" || output == "-" {
				return errors.New("choose a new private file with --output")
			}
			var topology capacityInput
			if err := readCapacityInventory(cmd, cfg, "topology", &topology); err != nil {
				return err
			}
			capacity, err := workerCapacity(topology, capacityScenario{Reserve: 25, CPU: 25, Memory: 64, Surge: 1})
			if err != nil {
				return err
			}
			if !capacity.Effective {
				return errors.New("effective requests unavailable on this server")
			}
			var volumes placementInput
			if err := readCapacityInventory(cmd, cfg, "volumes", &volumes); err != nil {
				return err
			}
			placement, err := summarizePlacement(volumes)
			if err != nil {
				return err
			}
			if err := writeDashboard(output, capacity, placement); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Saved private capacity snapshot. Keep host names and operational data private.")
			return err
		},
	}
	c.Flags().StringVarP(&output, "output", "o", "", "New HTML file, never overwritten")
	return c
}

func writeDashboard(path string, capacity capacityResult, placement placementReport) error {
	// Only the aggregate reports enter the page. Marshal escapes HTML delimiters.
	// The snapshot goes in last and once, so input cannot influence another
	// substitution.
	payload, err := json.Marshal(struct {
		Capacity capacityResult
		Storage  placementReport
	}{capacity, placement})
	if err != nil {
		return err
	}
	wordmark := asciiart.Of(asciiart.MustLoad("wordmark")).HTML()
	page := strings.Replace(capacityPage, "__WORDMARK__", string(wordmark), 1)
	page = strings.Replace(page, "__SNAPSHOT__", string(payload), 1)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(page)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
