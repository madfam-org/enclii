package secretsintake

import (
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

const (
	ForgeSightBrandPilotTarget     = "forgesight/brand-pilot"
	ForgeSightBrandPilotPath       = "secret/forgesight-brand-pilot"
	ForgeSightBrandPilotProjection = "forgesight-brand-pilot"
	ForgeSightBrandPilotReason     = "ForgeSight brand pilot initialization"
)

// Match the shape accepted for a reviewed Janua pin by the Enclii CLI.
// A valid identifier does not establish that it was approved by the owner.
var pilotClientID = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]{8,56}$`)

var ErrInvalidForgeSightBrandPilot = errors.New("supply exactly one approved organisation pair, machine binding, supplier and staff subject together using the documented pilot reason")

// ForgeSightBrandPilotProperties checks the supplied shape before any case or
// whitespace normalization. Eligibility and identity are owner checks. Never
// reflect input in an error or accept switches, credentials or partial changes.
func ForgeSightBrandPilotProperties(values map[string]string) (map[string]any, error) {
	org := values["FORGESIGHT_BRANDS_ORG_MAP"]
	vendor := values["FORGESIGHT_BRANDS_VENDOR_IDS"]
	staff := values["FORGESIGHT_BRANDS_STAFF_IDS"]
	janua, local, ok := strings.Cut(org, ":")
	binding := values["FORGESIGHT_BRANDS_MACHINE_BINDING"]
	client, clientOrg, bound := strings.Cut(binding, ":")
	canonical := func(s string) bool {
		id, err := uuid.Parse(s)
		return err == nil && id != uuid.Nil && id.String() == s
	}
	if len(values) != 4 || !ok || !canonical(janua) || !canonical(local) ||
		!canonical(vendor) || !canonical(staff) || !bound || clientOrg != janua ||
		!pilotClientID.MatchString(client) {
		return nil, ErrInvalidForgeSightBrandPilot
	}
	return map[string]any{
		"forgesight_brands_org_map":         org,
		"forgesight_brands_vendor_ids":      vendor,
		"forgesight_brands_staff_ids":       staff,
		"forgesight_brands_machine_binding": binding,
	}, nil
}
