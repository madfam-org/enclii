package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/ecosystemoidc"
	"github.com/spf13/cobra"
)

func newOIDCJWTBearerCommand(cfg *config.Config) *cobra.Command {
	var platform, organizationID, expected, reason string
	var publicJWKs []string
	var apply bool
	command := &cobra.Command{
		Use:   "jwt-bearer",
		Short: "Plan the registration of one reviewed jwt-bearer client and its public key; writes need --apply and the reviewed plan fingerprint",
		Long: `Register a jwt-bearer (RFC 7523) client: a client with NO secret.

One machine holds a P-256 private key. This command sends Janua only the PUBLIC
key, registers the reviewed client for the given organization, and has Janua
create the client's one technical account (a member of that organization and of
no other). The machine then exchanges signed assertions for short-lived tokens
of that account.

Without --apply it only reads Janua and prints a plan with plan_sha256. With
--apply it needs --expect-plan-sha256 from a fresh plan and a --reason; if
anything in Janua, the declaration, the organization or the keys changed since
the plan, nothing is written.

The keys given are the client's COMPLETE key set: a registered key that is not
given again is revoked by the run. To rotate, apply with both keys, switch the
machine to the new key, then apply with the new key alone.

Output is JSON with client_id and principal_sub. There is no secret in it, in
Vault or anywhere else: nothing is intaken. The organization id is never stored
in the registry; it is given here, each time.

Requires a Janua platform-admin session (` + "`enclii login`" + `); the internal API key
is never used.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token := cfg.APIToken
			if cfg.Credentials != nil && cfg.Credentials.AccessToken != "" {
				token = cfg.Credentials.AccessToken
			}
			if token == "" {
				return fmt.Errorf("not authenticated: use a managed Enclii admin session")
			}
			platform = strings.TrimSpace(platform)
			if platform == "" {
				return fmt.Errorf("--platform is required")
			}
			registry, err := ecosystemoidc.LoadRegistry("")
			if err != nil {
				return fmt.Errorf("embedded OIDC registry unavailable")
			}
			if !registry.IsJWTBearer(platform) {
				return fmt.Errorf("platform %q is not a reviewed jwt-bearer client", platform)
			}
			scoped, err := registry.WithOrganization(platform, strings.TrimSpace(organizationID))
			if err != nil {
				return err
			}
			// Read and checked before any network call: a file that carries a
			// private key is refused here and never leaves this machine.
			keys, err := ecosystemoidc.ReadPublicJWKFiles(publicJWKs)
			if err != nil {
				return err
			}
			plan, err := ecosystemoidc.NewJanuaClient(token, "").ProvisionJWTBearer(cmd.Context(), scoped, platform, keys, expected, apply, reason)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(plan); err != nil {
				return err
			}
			switch {
			case plan.Applied:
				fmt.Fprintln(cmd.ErrOrStderr(), "applied: the client, its technical account and its public key set are in Janua")
			case !plan.Changed:
				fmt.Fprintln(cmd.ErrOrStderr(), "nothing to change: Janua already matches the declaration and these keys")
			default:
				fmt.Fprintln(cmd.ErrOrStderr(), "plan only: nothing was written. Apply with --apply --expect-plan-sha256 <plan_sha256> --reason <why>")
			}
			return nil
		},
	}
	command.Flags().StringVar(&platform, "platform", "", "Registry id of the reviewed jwt-bearer client")
	command.Flags().StringVar(&organizationID, "organization-id", "", "Organization UUID the client and its technical account belong to; never stored in the registry")
	command.Flags().StringArrayVar(&publicJWKs, "public-jwk", nil, "File holding ONE public EC P-256 JWK; repeat once more only while rotating. A file with private key material is refused")
	command.Flags().StringVar(&expected, "expect-plan-sha256", "", "plan_sha256 of the reviewed fresh plan; required for apply")
	command.Flags().BoolVar(&apply, "apply", false, "Create the client if absent and set its public key set, then read both back")
	command.Flags().StringVar(&reason, "reason", "", "Bounded single-line audit reason; required for apply")
	return command
}
