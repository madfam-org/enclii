package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/stretchr/testify/require"
)

func queueFixture(now time.Time, n int) []byte {
	rows := []any{}
	for _, m := range []string{"ready_files", "ready_bytes", "oldest_seconds", "unmatched_files", "observed_seconds", "position_bytes"} {
		vals := [][]any{}
		for i := n - 1; i >= 0; i-- {
			ts := now.Unix() - int64(i*30+5)
			v := map[string]int64{"ready_files": 1, "ready_bytes": 16777216, "oldest_seconds": 8, "unmatched_files": 0, "observed_seconds": ts, "position_bytes": 900000 - int64(i*3000)}[m]
			vals = append(vals, []any{ts, strconv.FormatInt(v, 10)})
		}
		rows = append(rows, map[string]any{"metric": map[string]string{"job": "postgres", "instance": "internal-host", "__name__": "pg_archive_queue_" + m}, "values": vals})
	}
	b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": rows}})
	return b
}

func TestWALQueueSamples(t *testing.T) {
	now := time.Now()
	b := queueFixture(now, 30)
	got := parseWALQueue(b, now)
	require.Equal(t, "observed", got.Status)
	require.EqualValues(t, 16777216, got.Current.Bytes)
	require.EqualValues(t, 100, *got.Peak)
	out, _ := json.Marshal(got)
	require.NotContains(t, string(out), "internal-host")
	require.NotContains(t, string(out), "position_bytes")
	warm := parseWALQueue(queueFixture(now, 2), now)
	require.Equal(t, "warming", warm.Status)
	require.Nil(t, warm.Peak)
	require.NotNil(t, warm.Current)
	for _, pair := range [][2]string{{"internal-host", "different"}, {"ready_bytes", "wrong"}, {`"0"`, `"1"`}, {`"900000"`, `"12"`}, {`"16777216"`, `"0"`}, {`"8"`, `"NaN"`}, {`"status"`, `"warnings":["partial"],"status"`}} {
		bad := parseWALQueue([]byte(strings.Replace(string(b), pair[0], pair[1], 1)), now)
		require.Equal(t, "unknown", bad.Status, pair)
		require.Nil(t, bad.Current)
	}
	require.Equal(t, "unknown", parseWALQueue(queueFixture(now.Add(-2*time.Minute), 2), now).Status)
	require.Equal(t, "unknown", parseWALQueue(nil, now).Status)
}

func TestWALQueueFixedQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != walQueueQuery || r.Method != "GET" || r.URL.Path != "/api/v1/query" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, string(queueFixture(time.Now(), 30)))
	}))
	defer srv.Close()
	h := &Handler{config: &config.Config{LoggingDeliveryPrometheusURL: srv.URL}}
	require.Equal(t, "observed", h.walQueue(t.Context()).Status)
}
func TestInventoryWALQueuePlatformRoute(t *testing.T) {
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
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/wal-queue", strings.NewReader(body))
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
