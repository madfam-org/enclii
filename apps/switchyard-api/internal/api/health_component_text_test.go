package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cache"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
)

type failingCache struct {
	cache.CacheService
	err error
}

func (c failingCache) Ping(context.Context) error { return c.err }

type panickingCache struct{ cache.CacheService }

func (panickingCache) Ping(context.Context) error { panic("marker-cause in a panic") }

const unusedAddress = "127.0.0.1:1"

func unreachableK8sClient(t *testing.T) *k8s.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	body := "apiVersion: v1\nkind: Config\ncurrent-context: t\n" +
		"clusters:\n- name: t\n  cluster:\n    server: http://" + unusedAddress + "\n" +
		"contexts:\n- name: t\n  context:\n    cluster: t\n    user: t\n" +
		"users:\n- name: t\n  user: {}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := k8s.NewClient(path, "t")
	if err != nil {
		t.Fatalf("k8s.NewClient() error = %v", err)
	}
	return client
}

// The response names the component that failed in fixed words. What the driver
// said about it is for the log.
func TestHealthNamesAFailedComponentInFixedWords(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cause := errors.New("marker-cause from a driver")

	database, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()

	for name, broken := range map[string]cache.CacheService{
		"error": failingCache{err: cause},
		"panic": panickingCache{},
	} {
		t.Run(name, func(t *testing.T) {
			mock.ExpectPing().WillReturnError(cause)
			h := &Handler{
				logger:    newNopLogger(),
				repos:     db.NewRepositories(database),
				cache:     broken,
				k8sClient: unreachableK8sClient(t),
			}
			router := gin.New()
			router.GET("/health", h.Health)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

			body := w.Body.String()
			for _, leaked := range []string{"marker-cause", unusedAddress} {
				if strings.Contains(body, leaked) {
					t.Errorf("body carries the cause (%q): %s", leaked, body)
				}
			}
			for _, want := range []string{"database unreachable", "kubernetes API unreachable"} {
				if !strings.Contains(body, want) {
					t.Errorf("body = %s, want it to say %q", body, want)
				}
			}
		})
	}
}
