package ecosystemoidc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Dhanam's brand directory is global. Only a dedicated org-bound machine
// identity may ask for both lookup and proposal on behalf of ForgeSight.
func TestLoadRegistry_ForgeSightDhanamBrands(t *testing.T) {
	const id = "forgesight-dhanam-brands"
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	p, err := ValidateProvision(reg, ProvisionOptions{PlatformID: id, DryRun: true})
	require.NoError(t, err)
	c := p.JanuaClient
	assert.Equal(t, id, c.Name)
	assert.Equal(t, id, c.ClientKey)
	assert.Empty(t, c.ClientID, "review any pin after the first provision")
	assert.Equal(t, "dhanam-api", c.Audience)
	assert.Equal(t, opsAgentsCompanyOrg, c.OrganizationID)
	assert.Equal(t, []string{"dhanam-brands:read", "dhanam-brands:propose"}, c.AllowedScopes)
	assert.Equal(t, []string{"client_credentials"}, c.GrantTypes)
	require.NotNil(t, c.IsConfidential)
	assert.True(t, *c.IsConfidential)
	assert.Empty(t, c.RedirectURIs)
	assert.Empty(t, c.WebsiteURL)
	assert.Nil(t, p.LocalDelivery)
	assert.Empty(t, p.SessionIntakeTarget)
	assert.Equal(t, "forgesight/dhanam-brands-client", p.IntakeTarget)
	assert.Equal(t, map[string]string{
		"dhanam_brands_client_id":     "client_id",
		"dhanam_brands_client_secret": "client_secret",
	}, p.IntakeKeyMap)
	assert.Equal(t, map[string]string{
		"dhanam_brands_client_id":     "fixture-id",
		"dhanam_brands_client_secret": "fixture-value",
	}, buildIntakeValues(reg.Issuer, "fixture-id", "fixture-value", p))

	for name, other := range reg.Platforms {
		if name == id {
			continue
		}
		assert.NotEqual(t, id, other.JanuaClient.ClientKey, name)
		assert.NotEqual(t, p.IntakeTarget, other.IntakeTarget, name)
		assert.NotEqual(t, p.IntakeTarget, other.SessionIntakeTarget, name)
	}
	_, err = ValidateProvision(reg, ProvisionOptions{PlatformID: id, Reason: "test", Keychain: &fakeKeychain{}})
	require.ErrorContains(t, err, "declares no local_delivery")
}
