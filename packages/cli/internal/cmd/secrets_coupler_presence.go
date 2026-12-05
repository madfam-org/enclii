package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/spf13/cobra"
)

func newSecretsCouplerPresenceCommand(cfg *config.Config) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "coupler-key-presence",
		Short: "Check the two fixed Coupler Vault key names without reading values",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			unavailable := errors.New("unable to check Coupler credential key presence")
			endpoint := strings.TrimSuffix(cfg.APIEndpoint, "/") + "/v1/secrets/custody/coupler-key-presence"
			req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, endpoint, nil)
			if err != nil {
				return unavailable
			}
			token := cfg.APIToken
			if token == "" && cfg.Credentials != nil {
				token = cfg.Credentials.AccessToken
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			req.Header.Set("Accept", "application/json")
			client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}
			response, err := client.Do(req)
			if err != nil {
				return unavailable
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusServiceUnavailable {
				return unavailable
			}
			const maxResponse = 4096
			body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
			if err != nil || len(body) > maxResponse {
				return unavailable
			}
			if response.StatusCode == http.StatusServiceUnavailable {
				var failure struct {
					Error  string `json:"error"`
					Reason string `json:"reason"`
				}
				if json.Unmarshal(body, &failure) != nil || failure.Error != "coupler_key_presence_unavailable" {
					return unavailable
				}
				switch failure.Reason {
				case "vault_read_denied":
					return errors.New("the Vault server denied the Coupler key presence read")
				case "vault_record_or_route_missing":
					return errors.New("the Vault server did not find the Coupler key presence record or route")
				case "vault_metadata_unverified":
					return errors.New("the Vault server returned unverified Coupler key presence metadata")
				default:
					return unavailable
				}
			}
			var presence struct {
				VaultVersion int   `json:"vault_version"`
				ZoomPresent  *bool `json:"zoom_webhook_secret_token_present"`
				NautaPresent *bool `json:"nauta_service_token_present"`
			}
			if err := json.Unmarshal(body, &presence); err != nil || presence.VaultVersion <= 0 ||
				presence.ZoomPresent == nil || presence.NautaPresent == nil {
				return fmt.Errorf("invalid Coupler credential key presence response")
			}
			if jsonOut {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(presence)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Vault version: %d\nzoom_webhook_secret_token present: %t\nnauta_service_token present: %t\n",
				presence.VaultVersion, *presence.ZoomPresent, *presence.NautaPresent)
			return err
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "JSON output")
	return cmd
}
