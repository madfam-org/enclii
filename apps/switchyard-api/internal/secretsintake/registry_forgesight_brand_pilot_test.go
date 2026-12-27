package secretsintake

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForgeSightBrandPilotTarget(t *testing.T) {
	const id = "forgesight/brand-pilot"
	target, err := GetTarget(id)
	require.NoError(t, err)
	require.Equal(t, "secret/forgesight-brand-pilot", target.VaultPath)
	require.Equal(t, "forgesight", target.Namespace)
	require.Equal(t, "forgesight-brand-pilot", target.ExternalSecret)
	require.Equal(t, []string{"FORGESIGHT_BRANDS_ORG_MAP", "FORGESIGHT_BRANDS_VENDOR_IDS", "FORGESIGHT_BRANDS_STAFF_IDS"}, target.Keys)
	require.Equal(t, &GeneratePolicy{Disabled: true}, target.Generate)
	for _, alter := range []func(*Target){
		func(other *Target) { other.VaultPath = "secret/unrelated" },
		func(other *Target) { other.Namespace = "other" },
		func(other *Target) { other.ExternalSecret = "" },
		func(other *Target) { other.Keys = other.Keys[:2] },
		func(other *Target) { other.Generate = nil },
		func(other *Target) { other.Generate = &GeneratePolicy{Bytes: 32} },
		func(other *Target) { other.Generate = &GeneratePolicy{Disabled: true, Group: "other"} },
	} {
		changed := target
		alter(&changed)
		require.Error(t, validateGenerationPolicy(changed))
	}
	reg, err := LoadRegistry()
	require.NoError(t, err)
	for name, other := range reg {
		if name == id {
			continue
		}
		require.NotEqual(t, target.VaultPath, other.VaultPath, name)
		if other.Namespace == target.Namespace {
			require.NotEqual(t, target.ExternalSecret, other.ExternalSecret, name)
		}
	}
}

func TestForgeSightBrandPilotProperties(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n) }
	const org, vendor, staff = "FORGESIGHT_BRANDS_ORG_MAP", "FORGESIGHT_BRANDS_VENDOR_IDS", "FORGESIGHT_BRANDS_STAFF_IDS"
	values := map[string]string{org: id(10) + ":" + id(11), vendor: id(12), staff: id(13)}
	properties, err := ForgeSightBrandPilotProperties(values)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"forgesight_brands_org_map":    values[org],
		"forgesight_brands_vendor_ids": values[vendor],
		"forgesight_brands_staff_ids":  values[staff],
	}, properties)

	reject := func(input map[string]string) {
		t.Helper()
		got, err := ForgeSightBrandPilotProperties(input)
		require.Nil(t, got)
		require.ErrorIs(t, err, ErrInvalidForgeSightBrandPilot)
		for key, value := range input {
			require.NotContains(t, err.Error(), key)
			if len(value) >= 10 {
				require.NotContains(t, err.Error(), value)
			}
		}
	}
	reject(nil)
	for key, value := range values {
		missing := maps.Clone(values)
		delete(missing, key)
		reject(missing)
		missing[strings.ToLower(key)] = value
		reject(missing)
		for _, bad := range []string{"", " " + value, value + "\n", strings.ToUpper(value), value + "," + id(14), "00000000-0000-0000-0000-000000000000"} {
			changed := maps.Clone(values)
			changed[key] = bad
			reject(changed)
		}
	}
	for _, bad := range []string{id(10), id(10) + ":", ":" + id(11), values[org] + ":" + id(11), "00000000-0000-0000-0000-000000000000:" + id(11), id(10) + ":00000000-0000-0000-0000-000000000000"} {
		mixed := maps.Clone(values)
		mixed[org] = bad
		reject(mixed)
	}
	for _, key := range []string{"FORGESIGHT_BRANDS_ENABLED", "FORGESIGHT_BRANDS_MODE", "unrelated-fixture", strings.ToLower(staff)} {
		extra := maps.Clone(values)
		extra[key] = id(15)
		reject(extra)
	}
}
