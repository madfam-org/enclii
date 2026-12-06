package ecosystemoidc

import (
	"os"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Panal publishers (2026-12-06): Karafiel, Avala and Dhanam publish
// per-recipient count snapshots to Nauta's ERP tray. Nauta accepts a producer
// token only with aud `nauta-api`, the reserved scope
// `nauta-plinth-alerts:publish` and an org_id equal to the producer's bound
// organization (madfam-ecosystem for MADFAM's own ERP). Any drift here leaves a
// provisioned client that Nauta refuses, or a pair filed where no consumer
// reads it.
func TestLoadRegistry_nautaPanalPublishers(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)

	raw, err := os.ReadFile("../../../../apps/switchyard-api/internal/secretsintake/registry.yaml")
	require.NoError(t, err)
	var intake struct {
		Targets map[string]struct {
			VaultPath string   `yaml:"vault_path"`
			Keys      []string `yaml:"keys"`
			Generate  *struct {
				Disabled bool `yaml:"disabled"`
			} `yaml:"generate"`
		} `yaml:"targets"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &intake))
	require.NotEmpty(t, intake.Targets)

	cases := []struct {
		id, name, target, vaultPath, clientID string
		keyMap                                map[string]string
	}{
		{
			id: "karafiel-nauta-panal", name: "Karafiel → Nauta Panal (publisher)", clientID: "jnc_v6ThX057I0lFf8YqLQEeC3gqpSf82ixY",
			target: "karafiel/nauta-panal-client", vaultPath: "secret/karafiel",
			keyMap: map[string]string{"nauta_panal_client_id": "client_id", "nauta_panal_client_secret": "client_secret"},
		},
		{
			id: "avala-nauta-panal", name: "Avala → Nauta Panal (publisher)", clientID: "jnc_AX4SQVlWMpy9kpm0PXElBNbIuRHKYgvH",
			target: "avala/nauta-panal-client", vaultPath: "secret/avala",
			keyMap: map[string]string{"nauta_panal_client_id": "client_id", "nauta_panal_client_secret": "client_secret"},
		},
		{
			id: "dhanam-nauta-panal", name: "Dhanam → Nauta Panal (publisher)", clientID: "jnc_JBtRJK26szy29Nrn_Dbp01f4Qk44Mhgl",
			target: "dhanam/nauta-panal-client", vaultPath: "secret/dhanam",
			keyMap: map[string]string{"nauta_payment_alert_client_id": "client_id", "nauta_payment_alert_client_secret": "client_secret"},
		},
	}
	names := map[string]string{}
	keys := map[string]string{}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			p, ok := reg.Platforms[c.id]
			require.True(t, ok, "platform %s missing", c.id)
			assert.Equal(t, c.target, p.IntakeTarget)
			assert.Empty(t, p.SessionIntakeTarget, "a machine edge has no session secret")
			assert.Nil(t, p.LocalDelivery, "the pair is delivered through Vault only")
			require.Equal(t, c.keyMap, p.IntakeKeyMap)

			jc := p.JanuaClient
			assert.Equal(t, c.name, jc.Name)
			assert.Equal(t, c.id, jc.ClientKey)
			assert.Equal(t, "nauta-api", jc.Audience, "Nauta's inbound machine audience")
			assert.Equal(t, "1a6233ef-185f-43ee-9181-e2591fbb2643", jc.OrganizationID,
				"MADFAM's ERP workspace is bound to madfam-ecosystem; Nauta compares the token's org_id")
			assert.Equal(t, []string{"nauta-plinth-alerts:publish"}, jc.AllowedScopes)
			assert.Equal(t, []string{"client_credentials"}, jc.GrantTypes)
			assert.Empty(t, jc.RedirectURIs, "a client_credentials client has no browser leg")
			assert.Empty(t, jc.WebsiteURL)
			require.NotNil(t, jc.IsConfidential)
			assert.True(t, *jc.IsConfidential)
			assert.Equal(t, c.clientID, jc.ClientID, "pinned after the first provision run created it (2026-12-06)")
			assert.Contains(t, jc.Description, "madfam-ecosystem")
			assert.Contains(t, jc.Description, "nauta-plinth-alerts:publish only")
			assert.Contains(t, jc.Description, "Never a browser login")
			require.NoError(t, validatePlatform(p))
			kind, err := jc.kind()
			require.NoError(t, err)
			assert.Equal(t, machineClient, kind)
			assert.False(t, p.publicLogin())

			target, ok := intake.Targets[c.target]
			require.True(t, ok, "intake target %s missing from switchyard", c.target)
			assert.Equal(t, c.vaultPath, target.VaultPath)
			require.NotNil(t, target.Generate)
			assert.True(t, target.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
			declared := append([]string(nil), target.Keys...)
			sort.Strings(declared)
			assert.Equal(t, mapKeys(c.keyMap), declared, "the target accepts exactly the mapped keys")

			want := map[string]string{}
			for k, source := range c.keyMap {
				want[k] = map[string]string{"client_id": "jnc_fixture", "client_secret": "fixture-secret"}[source] // pragma: allowlist secret -- synthetic fixture
			}
			assert.Equal(t, want, buildIntakeValues(reg.Issuer, "jnc_fixture", "fixture-secret", p))

			assert.Empty(t, names[jc.Name], "name %q shared with %s", jc.Name, names[jc.Name])
			assert.Empty(t, keys[jc.ClientKey], "client_key %q shared with %s", jc.ClientKey, keys[jc.ClientKey])
			names[jc.Name], keys[jc.ClientKey] = c.id, c.id
		})
	}

	// Only these three registry clients declare the publish scope: a fourth
	// holder must be reviewed (scope-holders reports it), not added silently.
	var holders []string
	for _, id := range reg.PlatformIDs() {
		for _, scope := range reg.Platforms[id].JanuaClient.AllowedScopes {
			if scope == "nauta-plinth-alerts:publish" {
				holders = append(holders, id)
			}
		}
	}
	assert.Equal(t, []string{"avala-nauta-panal", "dhanam-nauta-panal", "karafiel-nauta-panal"}, holders)
}
