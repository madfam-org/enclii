package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/assignedprojects"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cache"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
)

type assignmentCache struct{ cache.CacheService }

func (assignmentCache) ClaimAssignmentNonce(context.Context, string, time.Duration) (bool, error) {
	panic("a console credential reached the assignment store")
}

func TestAssignedProjectRouteRequiresEveryBindingAndRejectsConsoleBearers(t *testing.T) {
	conn, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		AuthMode: "oidc", OIDCIssuer: "https://identity.example.test",
		AssignedProjects: config.AssignedProjectsConfig{
			Enabled: true, PublicKey: base64.RawURLEncoding.EncodeToString(pub),
			Origin: "https://api.example.test", TeamID: uuid.NewString(), ProjectIDs: uuid.NewString(),
		},
	}
	for _, tc := range []struct {
		name   string
		change func(*Handler)
		want   int
	}{
		{"disabled", func(h *Handler) { h.config.AssignedProjects.Enabled = false }, 404},
		{"local", func(h *Handler) { h.config.AuthMode = "local" }, 404},
		{"ambiguous issuer", func(h *Handler) { h.config.ExternalIssuer = "https://other.example.test" }, 404},
		{"no ceiling", func(h *Handler) { h.config.AssignedProjects.ProjectIDs = "" }, 404},
		{"no replay store", func(h *Handler) { h.cache = nil }, 404},
		{"no repositories", func(h *Handler) { h.repos = nil }, 404},
		{"console credential", func(*Handler) {}, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := cfg
			h := &Handler{config: &current, repos: db.NewRepositories(conn), cache: assignmentCache{}}
			tc.change(h)
			router := gin.New()
			registerAssignedProjects(router, h)
			req := httptest.NewRequest(http.MethodGet, cfg.AssignedProjects.Origin+assignedprojects.Path, nil)
			req.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("expected status %d, got %d", tc.want, w.Code)
			}
		})
	}
}
