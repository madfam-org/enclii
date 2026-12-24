package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

// Never expose raw operator inventories or error bodies on the console.
func readCapacityInventory(cmd *cobra.Command, cfg *config.Config, action string, dst any) error {
	req := operationRequest{Operation: "ops.inventory." + action, DryRun: true}
	resp, err := apiRequestResponse(cmd.Context(), cfg, http.MethodPost, opsPath("inventory", action), req)
	if err != nil {
		return errors.New("inventory request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return &exitcodes.AuthenticationError{Err: errors.New("unauthorized — run enclii login to refresh credentials")}
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New("inventory unavailable, check platform operator access")
	}
	const maximum = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maximum+1))
	if err != nil || len(raw) > maximum || json.Unmarshal(raw, dst) != nil {
		return errors.New("oversized or invalid inventory response")
	}
	return nil
}
