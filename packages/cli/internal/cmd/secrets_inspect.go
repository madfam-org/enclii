package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/ecosystemoidc"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
	"github.com/spf13/cobra"
)

func newOIDCInspectCommand(cfg *config.Config) *cobra.Command {
	var platform string
	var jsonOut bool
	command := &cobra.Command{
		Use: "inspect", Short: "Read public Janua client metadata without reconciliation or credential access",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(platform) == "" {
				return fmt.Errorf("--platform is required")
			}
			token := cfg.APIToken
			if cfg.Credentials != nil && cfg.Credentials.AccessToken != "" {
				token = cfg.Credentials.AccessToken
			}
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("not authenticated — use an existing managed Enclii admin session")
			}
			registry, err := ecosystemoidc.LoadRegistry("")
			if err != nil {
				return fmt.Errorf("embedded OIDC registry unavailable")
			}
			profile, found := registry.Platforms[platform]
			if !found {
				return fmt.Errorf("unknown embedded OIDC platform")
			}
			metadata, err := ecosystemoidc.NewJanuaClient(token, "").InspectClient(cmd.Context(), profile.JanuaClient)
			if err != nil {
				return err
			}
			if jsonOut {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(metadata)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "client_id=%s name=%s active=%t confidential=%t\n", metadata.ClientID, metadata.Name, metadata.IsActive, metadata.IsConfidential)
			return err
		},
	}
	command.Flags().StringVar(&platform, "platform", "", "One platform from the embedded OIDC registry")
	command.Flags().BoolVar(&jsonOut, "json", false, "Allowlisted public metadata as JSON")
	return command
}

// newOIDCScopeHoldersCommand answers, read-only, which Janua clients already
// carry one scope and whether the embedded registry declares each of them. It
// uses the managed admin session exactly like inspect: admin GETs only, never
// the internal API key, no registration, reconcile, rotation or intake, and no
// registry override. Exit 0: every holder is declared. Exit 2: at least one
// holder is undeclared and must be reviewed before anything is registered.
// Exit 1: any error, with no partial output.
func newOIDCScopeHoldersCommand(cfg *config.Config) *cobra.Command {
	var scope string
	var jsonOut bool
	command := &cobra.Command{
		Use:   "scope-holders",
		Short: "List the Janua clients holding one scope and whether the registry declares them (read-only)",
		Long: `List every Janua client whose allowed_scopes contains --scope exactly.

Pages Janua's full admin inventory with the managed admin session, detail-reads
each holder for its organization, and marks it declared only when an embedded
registry platform declares the scope and matches the client: by its pinned
client_id, or (unpinned) by exact name, with the same audience, organization,
confidentiality and grant types.

Prints listed=<N> as proof the inventory was read; listed=0 is an error.
Exit 0 when no holder is undeclared, 2 when any holder is undeclared (review
it before registering anything), 1 on any error. Never prints a secret.

Example:
  enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			scope = strings.TrimSpace(scope)
			if scope == "" {
				return fmt.Errorf("--scope is required")
			}
			if err := ecosystemoidc.ValidateAuditScope(scope); err != nil {
				return err
			}
			token := cfg.APIToken
			if cfg.Credentials != nil && cfg.Credentials.AccessToken != "" {
				token = cfg.Credentials.AccessToken
			}
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("not authenticated — use an existing managed Enclii admin session")
			}
			registry, err := ecosystemoidc.LoadRegistry("")
			if err != nil {
				return fmt.Errorf("embedded OIDC registry unavailable")
			}
			report, err := ecosystemoidc.NewJanuaClient(token, "").ScopeHolders(cmd.Context(), registry, scope)
			if err != nil {
				return err
			}
			if jsonOut {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
					return err
				}
			} else if _, err := fmt.Fprint(cmd.OutOrStdout(), ecosystemoidc.FormatScopeHoldersHuman(report)); err != nil {
				return err
			}
			if report.Undeclared > 0 {
				return &exitcodes.ReviewRequiredError{Err: fmt.Errorf("%d undeclared holder(s) of scope %s; review them before registering anything", report.Undeclared, scope)}
			}
			return nil
		},
	}
	command.Flags().StringVar(&scope, "scope", "", "One OAuth scope token to audit (e.g. nauta-plinth-alerts:publish)")
	command.Flags().BoolVar(&jsonOut, "json", false, "Allowlisted public metadata and the summary as JSON")
	return command
}
