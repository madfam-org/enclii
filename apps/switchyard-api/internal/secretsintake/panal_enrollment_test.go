package secretsintake

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	fixturePanalOrg = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	fixturePanalID  = "jnc_fixture_panal"
)

func TestPanalEnrollmentTargetsAreFixedAndSuppliedOnly(t *testing.T) {
	registry, err := LoadRegistry()
	require.NoError(t, err)
	for id, fixed := range panalEnrollmentTargets {
		t.Run(id, func(t *testing.T) {
			target := registry[id]
			require.Equal(t, fixed.VaultPath, target.VaultPath)
			require.Equal(t, fixed.Namespace, target.Namespace)
			require.Equal(t, fixed.ExternalSecret, target.ExternalSecret)
			require.Equal(t, fixed.Keys, target.Keys)
			require.Equal(t, &GeneratePolicy{Disabled: true}, target.Generate)
			for otherID, candidate := range registry {
				if otherID != id && candidate.VaultPath == fixed.VaultPath {
					for _, key := range fixed.Keys {
						require.NotContains(t, candidate.Keys, key)
					}
				}
			}
			for _, mutate := range []func(*Target){
				func(v *Target) { v.Generate = &GeneratePolicy{Bytes: 32} },
				func(v *Target) { v.VaultPath = "secret/other-application" },
				func(v *Target) { v.Namespace = "different-tenant" },
				func(v *Target) { v.ExternalSecret = "shared-runtime-secret" },
				func(v *Target) { v.Keys = []string{"other_key"} },
			} {
				changed := target
				mutate(&changed)
				require.Error(t, validateGenerationPolicy(changed))
			}
		})
	}
}

func TestPanalProducerEnrollment(t *testing.T) {
	producer := fmt.Sprintf(`{"clientId":%q,"moduleSlug":"karafiel","januaOrganizationId":%q}`, fixturePanalID, fixturePanalOrg)
	dhanam := strings.NewReplacer("karafiel", "dhanam", fixturePanalID, "jnc_dhanam_fixture").Replace(producer)
	avala := strings.NewReplacer("karafiel", "avala", fixturePanalID, "jnc_avala_fixture").Replace(producer)
	for _, raw := range []string{"[]", "[" + producer + "]", "[" + strings.Join([]string{producer, dhanam, avala}, ",") + "]"} {
		require.NoError(t, ValidatePanalEnrollment(nautaPanalProducers, map[string]interface{}{"published_plinth_producers": raw}))
	}
	for label, raw := range map[string]string{
		"null":                  "null",
		"duplicate client":      "[" + producer + "," + strings.Replace(producer, fixturePanalOrg, "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", 1) + "]",
		"duplicate destination": "[" + producer + "," + strings.Replace(producer, fixturePanalID, "jnc_other_fixture", 1) + "]",
		"unreviewed module":     "[" + strings.Replace(producer, "karafiel", "another-module", 1) + "]",
		"invalid tenant":        "[" + strings.Replace(producer, fixturePanalOrg, "00000000-0000-0000-0000-000000000000", 1) + "]",
		"unexpected authority":  "[" + strings.Replace(producer, "{", `{"allowAnySubject":true,`, 1) + "]",
		"duplicate field":       "[" + strings.Replace(producer, "{", `{"clientId":"jnc_other_fixture",`, 1) + "]",
		"too large":             "[" + strings.Repeat(" ", maxPanalConfigBytes) + producer + "]",
	} {
		t.Run(label, func(t *testing.T) {
			err := ValidatePanalEnrollment(nautaPanalProducers, map[string]interface{}{"published_plinth_producers": raw})
			require.EqualError(t, err, "invalid Panal producer bindings")
		})
	}
}

const fixturePanalSecret = "jns_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" // pragma: allowlist secret -- synthetic shape-only fixture

func TestDhanamPanalPilotEnrollmentRequiresScopedDistinctRecipients(t *testing.T) {
	const subject = `{"userId":"local-user","januaSubject":"janua-subject"}`
	const space = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	pilot := fmt.Sprintf(`{"spaceId":%q,"januaOrganizationId":%q,"recipients":[%s]}`, space, fixturePanalOrg, subject)
	require.NoError(t, ValidatePanalEnrollment(dhanamPanalPilot, map[string]interface{}{"nauta_payment_alert_pilot": pilot}))
	for _, raw := range []string{
		strings.Replace(pilot, space, "bad-space", 1),
		strings.Replace(pilot, subject, subject+`,{"userId":"local-user","januaSubject":"another-subject"}`, 1),
		strings.Replace(pilot, subject, subject+`,{"userId":"another-user","januaSubject":"janua-subject"}`, 1),
		strings.Replace(pilot, subject, `{"userId":"local-user","januaSubject":"janua-subject","email":"placeholder"}`, 1),
		strings.Replace(pilot, subject, `{"userId":"local-user","userId":"another-user","januaSubject":"janua-subject"}`, 1),
		pilot + `{}`,
	} {
		require.EqualError(t, ValidatePanalEnrollment(dhanamPanalPilot, map[string]interface{}{"nauta_payment_alert_pilot": raw}), "invalid Dhanam Panal pilot binding")
	}
	errorText := "invalid Dhanam Panal pilot binding"
	// The pair belongs to dhanam/nauta-panal-client: a pilot write carrying it,
	// or carrying only the pair, or an extra key, is refused.
	require.EqualError(t, ValidatePanalEnrollment(dhanamPanalPilot, map[string]interface{}{
		"nauta_payment_alert_pilot":         pilot,
		"nauta_payment_alert_client_id":     fixturePanalID,
		"nauta_payment_alert_client_secret": fixturePanalSecret,
	}), errorText)
	require.EqualError(t, ValidatePanalEnrollment(dhanamPanalPilot, map[string]interface{}{
		"nauta_payment_alert_client_id":     fixturePanalID,
		"nauta_payment_alert_client_secret": fixturePanalSecret,
	}), errorText)
	require.EqualError(t, ValidatePanalEnrollment(dhanamPanalPilot, map[string]interface{}{
		"nauta_payment_alert_pilot": pilot,
		"unexpected_key":            "x",
	}), errorText)
}

func TestDhanamPanalClientIntakeRequiresTheCompletePair(t *testing.T) {
	pilot := fmt.Sprintf(`{"spaceId":"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb","januaOrganizationId":%q,"recipients":[{"userId":"u","januaSubject":"s"}]}`, fixturePanalOrg)
	assertPanalClientTarget(t, dhanamPanalClient, "nauta_payment_alert_client_id", "nauta_payment_alert_client_secret",
		"nauta_payment_alert_pilot", pilot, "Dhanam Panal credentials require one complete Janua client pair")
}

func TestAvalaPanalPilotEnrollment(t *testing.T) {
	pilot := fmt.Sprintf(`{"janua_organization_id":%q,"client_id":%q,"recipients":["janua-subject"]}`, fixturePanalOrg, fixturePanalID)
	require.NoError(t, ValidatePanalEnrollment(avalaPanalPilot, map[string]interface{}{"nauta_panal_pilot": pilot}))
	errorText := "invalid Avala Panal pilot binding"
	for _, raw := range []string{
		strings.Replace(pilot, `"janua-subject"`, `"janua-subject","janua-subject"`, 1),
		strings.Replace(pilot, `"janua-subject"`, `"*"`, 1),
		strings.Replace(pilot, `"janua-subject"`, "", 1),
		strings.Replace(pilot, fixturePanalID, "arbitrary-client", 1),
		strings.Replace(pilot, fixturePanalOrg, "00000000-0000-0000-0000-000000000000", 1),
		strings.Replace(pilot, "{", `{"rfc":"ZZZ010101AA0",`, 1),
		pilot + `{}`,
	} {
		require.EqualError(t, ValidatePanalEnrollment(avalaPanalPilot, map[string]interface{}{"nauta_panal_pilot": raw}), errorText)
	}
	// The pair belongs to avala/nauta-panal-client. The pilot/pair client_id
	// equality is enforced by Avala's publisher at run time, not here.
	require.EqualError(t, ValidatePanalEnrollment(avalaPanalPilot, map[string]interface{}{
		"nauta_panal_pilot":         pilot,
		"nauta_panal_client_id":     fixturePanalID,
		"nauta_panal_client_secret": fixturePanalSecret,
	}), errorText)
	require.EqualError(t, ValidatePanalEnrollment(avalaPanalPilot, map[string]interface{}{
		"nauta_panal_client_id":     fixturePanalID,
		"nauta_panal_client_secret": fixturePanalSecret,
	}), errorText)
	require.EqualError(t, ValidatePanalEnrollment(avalaPanalPilot, map[string]interface{}{
		"nauta_panal_pilot": pilot,
		"unexpected_key":    "x",
	}), errorText)
}

func TestAvalaPanalClientIntakeRequiresTheCompletePair(t *testing.T) {
	pilot := fmt.Sprintf(`{"janua_organization_id":%q,"client_id":%q,"recipients":["janua-subject"]}`, fixturePanalOrg, fixturePanalID)
	assertPanalClientTarget(t, avalaPanalClient, "nauta_panal_client_id", "nauta_panal_client_secret",
		"nauta_panal_pilot", pilot, "Avala Panal credentials require one complete Janua client pair")
}

// assertPanalClientTarget pins a client-pair target: one complete pair is
// accepted; a half pair, a malformed id or secret, a pilot (alone or with the
// pair) and an extra key are refused with the target's error.
func assertPanalClientTarget(t *testing.T, target, idKey, secretKey, pilotKey, pilot, errorText string) {
	t.Helper()
	pair := func() map[string]interface{} {
		return map[string]interface{}{idKey: fixturePanalID, secretKey: fixturePanalSecret}
	}
	require.NoError(t, ValidatePanalEnrollment(target, pair()))
	for label, mutate := range map[string]func(map[string]interface{}){
		"missing id":        func(v map[string]interface{}) { delete(v, idKey) },
		"missing secret":    func(v map[string]interface{}) { delete(v, secretKey) },
		"malformed id":      func(v map[string]interface{}) { v[idKey] = "arbitrary-client" },
		"malformed secret":  func(v map[string]interface{}) { v[secretKey] = "different-issuer" },
		"short secret":      func(v map[string]interface{}) { v[secretKey] = "jns_" + strings.Repeat("x", 63) },
		"non-string secret": func(v map[string]interface{}) { v[secretKey] = 42 },
		"pilot with pair":   func(v map[string]interface{}) { v[pilotKey] = pilot },
		"pilot instead":     func(v map[string]interface{}) { delete(v, secretKey); v[pilotKey] = pilot },
		"pilot only":        func(v map[string]interface{}) { delete(v, idKey); delete(v, secretKey); v[pilotKey] = pilot },
		"extra key":         func(v map[string]interface{}) { v["unexpected_key"] = "x" },
		"empty submission":  func(v map[string]interface{}) { delete(v, idKey); delete(v, secretKey) },
	} {
		t.Run(label, func(t *testing.T) {
			values := pair()
			mutate(values)
			require.EqualError(t, ValidatePanalEnrollment(target, values), errorText)
		})
	}
}

func TestPanalCombinedTargetsAreRetired(t *testing.T) {
	registry, err := LoadRegistry()
	require.NoError(t, err)
	for _, retired := range []string{"avala/nauta-panal", "dhanam/nauta-panal"} {
		require.NotContains(t, registry, retired)
		require.NotContains(t, panalEnrollmentTargets, retired)
		_, err := GetTarget(retired)
		require.Error(t, err)
	}
	// Both halves of each split write the same Vault path through the same
	// ExternalSecret, with disjoint keys, so the consumers see no change.
	for _, split := range [][2]string{{avalaPanalPilot, avalaPanalClient}, {dhanamPanalPilot, dhanamPanalClient}} {
		pilot, client := registry[split[0]], registry[split[1]]
		require.Equal(t, pilot.VaultPath, client.VaultPath)
		require.Equal(t, pilot.Namespace, client.Namespace)
		require.Equal(t, pilot.ExternalSecret, client.ExternalSecret)
		require.Len(t, pilot.Keys, 1)
		require.Len(t, client.Keys, 2)
		require.NotContains(t, client.Keys, pilot.Keys[0])
	}
}

func TestKarafielPanalPilotEnrollment(t *testing.T) {
	pilot := fmt.Sprintf(`{"rfc":"ZZZ010101AA0","janua_organization_id":%q,"client_id":%q,"recipients":["example-subject"]}`, fixturePanalOrg, fixturePanalID)
	require.NoError(t, ValidatePanalEnrollment(karafielPanalPilot, map[string]interface{}{"nauta_panal_pilot": pilot}))
	for _, raw := range []string{
		strings.Replace(pilot, "ZZZ010101AA0", "XAXX010101000", 1),
		strings.Replace(pilot, fixturePanalOrg, strings.ToUpper(fixturePanalOrg), 1),
		strings.Replace(pilot, fixturePanalID, "arbitrary-client", 1),
		strings.Replace(pilot, `"example-subject"`, `"example-subject","example-subject"`, 1),
		strings.Replace(pilot, `"example-subject"`, `"*"`, 1),
		strings.Replace(pilot, `"example-subject"`, "", 1),
		strings.Replace(pilot, "{", `{"publishUrl":"https://outside.example.test/",`, 1),
		pilot + `{}`,
	} {
		require.EqualError(t, ValidatePanalEnrollment(karafielPanalPilot, map[string]interface{}{"nauta_panal_pilot": raw}), "invalid Karafiel Panal pilot binding")
	}
}

func TestKarafielPanalClientIntakeRequiresTheCompletePair(t *testing.T) {
	values := map[string]interface{}{
		"nauta_panal_client_id":     fixturePanalID,
		"nauta_panal_client_secret": fixturePanalSecret,
	}
	require.NoError(t, ValidatePanalEnrollment(karafielPanalClient, values))
	delete(values, "nauta_panal_client_id")
	errorText := "Karafiel Panal credentials require one complete Janua client pair"
	require.EqualError(t, ValidatePanalEnrollment(karafielPanalClient, values), errorText)
	values["nauta_panal_client_id"] = fixturePanalID
	values["nauta_panal_client_secret"] = "different-issuer"
	require.EqualError(t, ValidatePanalEnrollment(karafielPanalClient, values), errorText)
}
