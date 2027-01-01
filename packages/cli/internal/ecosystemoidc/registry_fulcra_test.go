package ecosystemoidc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFulcraReadOnlyLogin(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	require.Equal(t, "https://auth.madfam.io", reg.Issuer)
	p, ok := reg.Platforms["fulcra"]
	require.True(t, ok)
	require.NoError(t, validatePlatform(p))
	confidential := true
	require.Equal(t, JanuaClientSpec{
		Name: "fulcra-web", ClientKey: "fulcra-web", Audience: "fulcra-api", IsConfidential: &confidential,
		Description:   "Fulcra confidential web login for read-only access",
		WebsiteURL:    "https://fulcra.madfam.io",
		RedirectURIs:  []string{"https://fulcra-app.madfam.io/auth/callback"},
		AllowedScopes: []string{"openid", "fulcra:read"}, GrantTypes: []string{"authorization_code"},
	}, p.JanuaClient)
	require.Equal(t, "fulcra/web-oidc", p.IntakeTarget)
	require.Empty(t, p.SessionIntakeTarget, "a sign-in update must not rotate sessions")
	require.Nil(t, p.LocalDelivery)
	require.Equal(t, map[string]string{
		"auth_janua_client_id": "client_id", "auth_janua_client_secret": "client_secret",
	}, p.IntakeKeyMap)
	require.Equal(t, map[string]string{
		"auth_janua_client_id": "fictional-id", "auth_janua_client_secret": "fictional-value",
	}, buildIntakeValues(reg.Issuer, "fictional-id", "fictional-value", p))
	for id, other := range reg.Platforms {
		if id == "fulcra" {
			continue
		}
		require.NotEqual(t, p.JanuaClient.Name, other.JanuaClient.Name)
		require.NotEqual(t, p.JanuaClient.ClientKey, other.JanuaClient.ClientKey)
		require.NotContains(t, other.JanuaClient.AllowedScopes, "fulcra:read")
		for _, target := range []string{other.IntakeTarget, other.SessionIntakeTarget} {
			require.NotContains(t, []string{p.IntakeTarget, "fulcra/web-session"}, target)
		}
	}
}

func TestFulcraBoundPlanHasNoSideEffects(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	const org = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	bound, err := reg.WithOrganization("fulcra", org)
	require.NoError(t, err)
	require.Empty(t, reg.Platforms["fulcra"].JanuaClient.OrganizationID)
	require.Equal(t, org, bound.Platforms["fulcra"].JanuaClient.OrganizationID)
	_, err = bound.WithOrganization("fulcra", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	require.Error(t, err)
	_, err = reg.WithOrganization("fulcra", "")
	require.Error(t, err)
	// Nil transports make any accidental interaction fail the test.
	plan, err := ProvisionPlatform(t.Context(), bound, nil, nil, ProvisionOptions{PlatformID: "fulcra", DryRun: true})
	require.NoError(t, err)
	require.True(t, plan.DryRun)
	require.False(t, plan.Created || plan.RotatedSecret || plan.PublicLogin)
	require.Equal(t, "fulcra/web-oidc", plan.IntakeTarget)
	require.ElementsMatch(t, []string{"auth_janua_client_id", "auth_janua_client_secret"}, plan.KeysWritten)
	require.Empty(t, plan.SessionKeys)
	require.Empty(t, plan.JanuaClientID)
	require.Empty(t, plan.IntakeID)
	require.Empty(t, plan.SessionIntakeID)
}

type fulcraRefusedIntake struct{ checked []string }

var errFulcraUnavailable = errors.New("fictional target unavailable")

func (i *fulcraRefusedIntake) PreflightIntake(_ context.Context, targets []string) error {
	i.checked = append(i.checked, targets...)
	return errFulcraUnavailable
}

func (*fulcraRefusedIntake) SubmitIntake(context.Context, string, string, map[string]string) (string, error) {
	panic("unavailable target must prevent delivery")
}

func TestFulcraMissingTargetStopsBeforeJanua(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	intake := new(fulcraRefusedIntake)
	result, err := ProvisionPlatform(t.Context(), reg, nil, intake, ProvisionOptions{
		PlatformID: "fulcra", Reason: "fictional missing target",
	})
	require.ErrorIs(t, err, errFulcraUnavailable)
	require.Equal(t, []string{"fulcra/web-oidc"}, intake.checked)
	require.Empty(t, result)
}
