package secretsintake

import (
	"errors"
	"strings"

	"github.com/google/uuid"
)

const (
	ForgeSightBrandPilotTarget     = "forgesight/brand-pilot"
	ForgeSightBrandPilotPath       = "secret/forgesight-brand-pilot"
	ForgeSightBrandPilotProjection = "forgesight-brand-pilot"
	ForgeSightBrandPilotReason     = "ForgeSight brand pilot initialization"
)

var ErrInvalidForgeSightBrandPilot = errors.New("supply exactly one approved organisation pair, supplier and staff subject together using the documented pilot reason")

// ForgeSightBrandPilotProperties checks the supplied shape before any case or
// whitespace normalization. Eligibility and identity are owner checks. Never
// reflect input in an error or accept switches, credentials or partial changes.
func ForgeSightBrandPilotProperties(values map[string]string) (map[string]any, error) {
	org := values["FORGESIGHT_BRANDS_ORG_MAP"]
	vendor := values["FORGESIGHT_BRANDS_VENDOR_IDS"]
	staff := values["FORGESIGHT_BRANDS_STAFF_IDS"]
	janua, local, ok := strings.Cut(org, ":")
	canonical := func(s string) bool {
		id, err := uuid.Parse(s)
		return err == nil && id != uuid.Nil && id.String() == s
	}
	if len(values) != 3 || !ok || !canonical(janua) || !canonical(local) || !canonical(vendor) || !canonical(staff) {
		return nil, ErrInvalidForgeSightBrandPilot
	}
	return map[string]any{
		"forgesight_brands_org_map":    org,
		"forgesight_brands_vendor_ids": vendor,
		"forgesight_brands_staff_ids":  staff,
	}, nil
}
