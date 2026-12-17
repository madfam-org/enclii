package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The project guard runs on the whole protected group. On a route whose :slug
// is a team or a tenant it must pass through without a project lookup;
// before, every such route answered 404 PROJECT_NOT_FOUND unless a project
// shared the slug. A project route keeps the guard, and so do templates.
func TestProjectSlugGuardSkipsRoutesWhoseSlugIsNotAProject(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	engine := gin.New()
	engine.Use(withUserContext(uuid.New(), "admin"))
	engine.Use(h.RequireProjectAccessBySlug())
	reached := func(c *gin.Context) { c.String(http.StatusTeapot, "handler") }
	for _, route := range []string{
		"/v1/teams/:slug",
		"/v1/teams/:slug/members",
		"/v1/teams/:slug/members/:member_id",
		"/v1/teams/:slug/invitations",
		"/v1/admin/tenants/:slug/enter",
	} {
		engine.GET(route, reached)
	}
	for _, path := range []string{
		"/v1/teams/operating-team",
		"/v1/teams/operating-team/members",
		"/v1/teams/operating-team/members/" + uuid.NewString(),
		"/v1/teams/operating-team/invitations",
		"/v1/admin/tenants/operating-team/enter",
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusTeapot, w.Code, "%s: %s", path, w.Body.String())
	}
	// No project lookup ran for any of them.
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRouteSlugIsNotAProjectKeepsProjectAndTemplateRoutesGuarded(t *testing.T) {
	for path, skip := range map[string]bool{
		"/v1/teams/:slug":                       true,
		"/v1/teams/:slug/invitations/:id":       true,
		"/v1/admin/tenants/:slug/enter":         true,
		"/v1/projects/:slug":                    false,
		"/v1/projects/:slug/services":           false,
		"/v1/admin/projects/:slug/addons/:id/x": false,
		"/v1/templates/:slug":                   false,
		"/v1/templates/:slug/deploy":            false,
		"/v1/teamsx/:slug":                      false,
		"/v1/admin/tenants/active":              false,
		"":                                      false,
	} {
		require.Equal(t, skip, routeSlugIsNotAProject(path), path)
	}
}
