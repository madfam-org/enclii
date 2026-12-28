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
	require.Equal(t, []string{"FORGESIGHT_BRANDS_ORG_MAP", "FORGESIGHT_BRANDS_VENDOR_IDS", "FORGESIGHT_BRANDS_STAFF_IDS", "FORGESIGHT_BRANDS_MACHINE_BINDING"}, target.Keys)
	require.Equal(t, &GeneratePolicy{Disabled: true}, target.Generate)
	for _, alter := range []func(*Target){
		func(other *Target) { other.VaultPath = "secret/unrelated" },
		func(other *Target) { other.Namespace = "other" },
		func(other *Target) { other.ExternalSecret = "" },
		func(other *Target) { other.Keys = other.Keys[:3] },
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
	const binding = "FORGESIGHT_BRANDS_MACHINE_BINDING"
	values := map[string]string{org: id(10) + ":" + id(11), vendor: id(12), staff: id(13), binding: "jnc_" + "Pilot-0_" + ":" + id(10)}
	properties, err := ForgeSightBrandPilotProperties(values)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"forgesight_brands_org_map":         values[org],
		"forgesight_brands_vendor_ids":      values[vendor],
		"forgesight_brands_staff_ids":       values[staff],
		"forgesight_brands_machine_binding": values[binding],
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
	// An owner reviews the exact client in the management plane. The intake
	// enforces the pinned client shape and Janua half of the organization pair.
	for _, length := range []int{8, 32, 56} {
		good := maps.Clone(values)
		good[binding] = "jnc_" + strings.Repeat("X", length) + ":" + id(10)
		mapped, err := ForgeSightBrandPilotProperties(good)
		require.NoError(t, err)
		require.Equal(t, good[binding], mapped["forgesight_brands_machine_binding"])
	}
	for _, invalid := range []string{
		id(10), ":" + id(10), "jnc_" + strings.Repeat("a", 7) + ":" + id(10),
		"jnc_" + strings.Repeat("a", 57) + ":" + id(10),
		strings.Replace(values[binding], "jnc_", "other_", 1),
		strings.Replace(values[binding], "Pilot", "Pílot", 1),
		strings.Replace(values[binding], "Pilot", "P.lot", 1),
		strings.Replace(values[binding], "Pilot", "P lot", 1),
		strings.Replace(values[binding], id(10), id(11), 1),
		strings.Replace(values[binding], id(10), id(14), 1),
		strings.Replace(values[binding], id(10), strings.ToUpper(id(10)), 1),
		values[binding] + ":" + id(10), values[binding] + "," + values[binding],
	} {
		mixed := maps.Clone(values)
		mixed[binding] = invalid
		reject(mixed)
	}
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
