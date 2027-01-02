package audit

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// The administrator view covers every team, so no role string may open it. The
// end-to-end version, behind the real auth middleware, is
// internal/api/audit_admin_scope_test.go.
func TestGinAuthz_IsAdmin_FollowsThePlatformRankAlone(t *testing.T) {
	rank := func(answer bool) func(*gin.Context) bool {
		return func(*gin.Context) bool { return answer }
	}
	for _, tc := range []struct {
		name     string
		resolver func(*gin.Context) bool
		want     bool
	}{
		{"platform rank", rank(true), true},
		{"admin role without the platform rank", rank(false), false},
		{"no resolver", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newGinContext(http.MethodGet, "/v1/audit")
			c.Set("role", "admin")
			c.Set("user_role", "admin")
			c.Set("user_roles", []string{"admin"})

			if got := NewGinAuthz(tc.resolver).IsAdmin(c); got != tc.want {
				t.Errorf("IsAdmin = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGinAuthz_ActorSub_ReadsUserID(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"string, as the auth middleware sets it", id.String(), id.String()},
		{"uuid", id, id.String()},
		{"absent", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newGinContext(http.MethodGet, "/v1/audit")
			if tc.value != nil {
				c.Set("user_id", tc.value)
			}
			if got := NewGinAuthz(nil).ActorSub(c); got != tc.want {
				t.Errorf("ActorSub = %q, want %q", got, tc.want)
			}
		})
	}
}
