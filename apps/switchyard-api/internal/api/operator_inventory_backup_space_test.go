package api

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"

	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/stretchr/testify/require"
)

func backupFixture(now time.Time) string {
	rows := []any{}
	for _, p := range []string{"postgres-pvc", "pgbackrest-spool-pvc"} {
		for _, m := range []string{"capacity", "used", "available"} {
			vals := [][]any{}
			for i := 14; i >= 0; i-- {
				v := map[string]int{"capacity": 1000, "used": 800 - i, "available": 150 + i}[m]
				vals = append(vals, []any{now.Unix() - int64(i*60+10), strconv.Itoa(v)})
			}
			rows = append(rows, map[string]any{"metric": map[string]string{"job": "kubernetes-nodes", "instance": "private-node", "namespace": "data", "persistentvolumeclaim": p, "__name__": "kubelet_volume_stats_" + m + "_bytes"}, "values": vals})
		}
	}
	b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": rows}})
	return string(b)
}

func TestBackupSpaceEvidence(t *testing.T) {
	now := time.Now()
	body := backupFixture(now)
	got := parseBackupSpace([]byte(body), now)
	require.Equal(t, "observed", got.Status)
	require.Len(t, got.Filesystems, 2)
	for _, v := range got.Filesystems {
		require.EqualValues(t, 150, v.Available)
		require.EqualValues(t, -14, v.Change)
		require.EqualValues(t, 840, v.Elapsed)
	}
	b, _ := json.Marshal(got)
	require.NotContains(t, string(b), "private-node")
	for _, bad := range []string{"{}", backupFixture(now.Add(-2 * time.Minute)), backupFixture(now.Add(time.Minute)),
		strings.Replace(body, "private-node", "other", 1), strings.Replace(body, "postgres-pvc", "other", 1),
		strings.Replace(body, "postgres-pvc", "pgbackrest-spool-pvc", 1),
		strings.Replace(body, "available_bytes", "used_bytes", 1),
		strings.Replace(body, "1000\"", "NaN\"", 1), strings.Replace(body, "\"150\"", "\"999\"", 1),
		strings.Replace(body, "\"1000\"", "\"1100\"", 1), strings.Replace(body, "\"status\"", "\"warnings\":[\"partial\"],\"status\"", 1),
		strings.Replace(body, strconv.FormatInt(now.Unix()-70, 10), "0", 1)} {
		r := parseBackupSpace([]byte(bad), now)
		require.Equal(t, "unknown", r.Status)
		require.Nil(t, r.Filesystems)
	}
}

func TestBackupSpaceFixedRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" || r.Method != "GET" || r.URL.Query().Get("query") != backupSpaceQuery {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(backupFixture(time.Now())))
	}))
	defer srv.Close()
	h := &Handler{config: &config.Config{LoggingDeliveryPrometheusURL: srv.URL}}
	require.Equal(t, "observed", h.backupSpace(t.Context()).Status)
	h.config.LoggingDeliveryPrometheusURL += "/unexpected"
	require.Equal(t, "unknown", h.backupSpace(t.Context()).Status)
}

func TestInventoryBackupSpacePlatformRoute(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	h.config = &config.Config{}
	id := uuid.New()
	engine := gin.New()
	engine.Use(withUserContext(id, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	for _, body := range []string{`{"dry_run":true}`, `{"dry_run":true,"scope":{"namespace":"other"}}`, `{"dry_run":true,"args":{"target":"other"}}`} {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(true))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/backup-space", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)
		var got operatorOperationResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		if body == `{"dry_run":true}` {
			require.Equal(t, "succeeded", got.Status)
			require.True(t, got.DryRun)
		} else {
			require.Equal(t, "failed", got.Status)
			require.Nil(t, got.Data)
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
