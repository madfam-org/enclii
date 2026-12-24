package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNautaInternationalTarget(t *testing.T) {
	target, err := GetTarget(nautaInternationalTarget)
	require.NoError(t, err)
	require.Equal(t, "secret/nauta", target.VaultPath)
	require.Equal(t, "nauta", target.Namespace)
	require.Empty(t, target.ExternalSecret)
	require.Equal(t, []string{"international_bank_details"}, target.Keys)
	require.Equal(t, &GeneratePolicy{Disabled: true}, target.Generate)
	all, err := ListTargets()
	require.NoError(t, err)
	for _, other := range all {
		if other.ID != target.ID && other.VaultPath == target.VaultPath {
			for _, key := range other.Keys {
				require.NotEqual(t, nautaInternationalKey, strings.ToLower(key))
			}
		}
	}
	for _, change := range []func(*Target){
		func(v *Target) { v.VaultPath = "secret/other" },
		func(v *Target) { v.Namespace = "other" },
		func(v *Target) { v.ExternalSecret = "unexpected" },
		func(v *Target) { v.Keys = []string{"extra"} },
		func(v *Target) { v.Generate = nil },
		func(v *Target) { v.Generate = &GeneratePolicy{Bytes: 32} },
	} {
		copy := target
		change(&copy)
		require.Error(t, validateGenerationPolicy(copy))
	}
}

func TestNautaInternationalDetails(t *testing.T) {
	// Deliberately synthetic placeholders only.
	const fixture = `{"beneficiario":"x","banco":"x","direccionBanco":"x","swiftBic":"zzzz zz00","cuenta":"XXXXX","monedaCuenta":"xxx","referencia":"x"}`
	with := func(extra string) string { return fixture[:len(fixture)-1] + "," + extra + "}" }
	validate := func(s string) error {
		return ValidateNautaInternationalDetails(nautaInternationalTarget, map[string]string{nautaInternationalKey: s})
	}
	for _, good := range []string{
		fixture, with(`"direccionBeneficiario":"x"`),
		with(`"intermediario":{"banco":"x","swiftBic":"zzzzzz00"}`),
		with(`"intermediario":{"banco":"x","swiftBic":"zzzzzz00xxx","cuenta":"X - X"}`),
		strings.Replace(fixture, "XXXXX", strings.Repeat("X", 42), 1),
	} {
		require.NoError(t, validate(good))
	}
	for _, bad := range []string{
		"", "[]", "null", "{}", fixture + fixture, fixture + "\n", fixture + "x", fixture + string([]byte{0xff}),
		with(`"direccionBeneficiario":null`), with(`"unexpected-input":"x"`), with(`"banco":"duplicate"`),
		with(`"intermediario":null`), with(`"intermediario":{"banco":"x"}`),
		with(`"intermediario":{"banco":"x","swiftBic":"zzzzzz00","banco":"x"}`),
		with(`"intermediario":{"banco":"x","swiftBic":"zzzzzz00","monedaCuenta":"xxx"}`),
		with(`"intermediario":{"banco":"x","swiftBic":"zzzzzz00","cuenta":""}`),
		strings.Replace(fixture, "zzzz zz00", "zzzz zz0", 1),
		strings.Replace(fixture, "xxx", "xx", 1),
		strings.Replace(fixture, "XXXXX", "-XXXX", 1),
		strings.Replace(fixture, "XXXXX", "XXXX", 1),
		strings.Replace(fixture, "XXXXX", strings.Repeat("X", 43), 1),
		strings.Replace(fixture, "beneficiario", "Beneficiario", 1),
		strings.Replace(fixture, `"referencia":"x"`, `"referencia":"\ufeff"`, 1),
		strings.Replace(fixture, `"banco":"x"`, `"banco":1`, 1),
		strings.Replace(fixture, `"banco":"x",`, "", 1),
		strings.Repeat(" ", maxNautaDetailsBytes) + fixture,
	} {
		require.ErrorIs(t, validate(bad), errNautaDetails)
	}
	require.ErrorIs(t, ValidateNautaInternationalDetails(nautaInternationalTarget, nil), errNautaDetails)
	require.ErrorIs(t, ValidateNautaInternationalDetails(nautaInternationalTarget, map[string]string{"unexpected-input": fixture}), errNautaDetails)
	require.NoError(t, ValidateNautaInternationalDetails("other", nil))
}
