package depotidentity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMembershipRequiresFreshProofForThisSubjectAndBinding(t *testing.T) {
	const sub = "613a50e7-c96b-4062-85b9-98177804b562"
	proof := membership{Active: true, Subject: sub, Client: fixture.ClientID, Tenant: fixture.TenantID, Audience: fixture.Audience()}
	cases := map[string]func(*membership){
		"inactive":         func(p *membership) { p.Active = false },
		"foreign subject":  func(p *membership) { p.Subject = fixture.AddonID },
		"foreign client":   func(p *membership) { p.Client = "another" },
		"foreign tenant":   func(p *membership) { p.Tenant = fixture.AddonID },
		"foreign audience": func(p *membership) { p.Audience = "shared" },
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			other := proof
			alter(&other)
			authority := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/api/v1/oauth/data-api/membership", r.URL.Path)
				require.Equal(t, "", r.URL.RawQuery)
				require.Equal(t, "", r.Header.Get("Cookie"))
				require.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
				_ = json.NewEncoder(w).Encode(other)
			}))
			defer authority.Close()
			m := memberReader{issuer: authority.URL, client: authority.Client()}
			r := httptest.NewRequest("GET", "/table", nil)
			claims := userClaims{}
			claims.Subject = sub
			require.False(t, m.active(r, "fixture", fixture, &claims))
		})
	}
}
