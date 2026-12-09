package addons

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/depotidentity"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

//go:embed depot_member_guard.sql
var depotMemberGuardSQL string

func (p *DataAPIProvisioner) RefreshDepotKeys(ctx context.Context) error {
	if len(p.depotIdentity.Bindings) == 0 {
		p.depotKeys = ""
		return nil
	}
	keys, err := depotidentity.PublicKeys(ctx, p.depotIdentity.Issuer)
	if err != nil {
		p.depotKeys = ""
		return err
	}
	p.depotKeys = keys
	return nil
}

func (p *DataAPIProvisioner) DepotKeyFingerprint() string {
	if p.depotKeys == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(p.depotKeys)))
}

// EnsureDepotMemberGuard installs the same invoker-only hook for a newly
// opted-in ready addon and initial provisioning. Empty bindings grant nothing.
func (p *DataAPIProvisioner) EnsureDepotMemberGuard(ctx context.Context, addon *types.DatabaseAddon, api *types.DataAPI) error {
	if _, ok := p.depotIdentity.Bindings[addon.ID.String()]; !ok {
		return nil
	}
	if api.AddonID != addon.ID || api.ProjectID != addon.ProjectID || p.depotKeys == "" {
		return fmt.Errorf("Depot identity binding or current issuer keys unavailable")
	}
	uri, err := p.ownerConnectionURI(ctx, addon)
	if err != nil {
		return err
	}
	return p.runBootstrap(ctx, uri, depotMemberGuardSQL)
}
