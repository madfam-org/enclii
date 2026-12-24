package hetzner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClientSendsTheBearerTokenAndDecodesABox(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
		require.Equal(t, "/storage_boxes/42", r.URL.Path)
		_, _ = io.WriteString(w, `{"storage_box":{"id":42,"name":"box-a","status":"active",
			"storage_box_type":{"name":"bx11","size":1099511627776,"snapshot_limit":10,"automatic_snapshot_limit":10,"subaccounts_limit":100},
			"location":{"name":"loc-a","city":"City A"},"protection":{"delete":false},
			"server":"box-a.example.test","stats":{"size":2048,"size_data":1024,"size_snapshots":1024},
			"snapshot_plan":null,"created":"2026-05-04T00:00:00+00:00"}}`)
	}))
	defer srv.Close()

	box, err := NewClient(" fixture-token ", srv.URL).GetStorageBox(context.Background(), 42)
	require.NoError(t, err)
	require.Equal(t, "box-a", box.Name)
	require.Equal(t, int64(1099511627776), box.StorageBoxType.Size)
	require.Equal(t, int64(10), *box.StorageBoxType.SnapshotLimit)
	require.Equal(t, "box-a.example.test", *box.Server)
	require.Nil(t, box.SnapshotPlan)
	require.Equal(t, int64(2048), box.Stats.Size)
}

func TestClientFollowsPaginationWhenListingBoxes(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "50", r.URL.Query().Get("per_page"))
		if r.URL.Query().Get("page") == "1" {
			_, _ = io.WriteString(w, `{"storage_boxes":[{"id":1}],"meta":{"pagination":{"next_page":2}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"storage_boxes":[{"id":2}],"meta":{"pagination":{"next_page":null}}}`)
	}))
	defer srv.Close()

	boxes, err := NewClient("t", srv.URL).ListStorageBoxes(context.Background())
	require.NoError(t, err)
	require.Len(t, boxes, 2)
	require.Equal(t, 2, calls)
}

func TestClientReportsHetznerErrorsWithTheirCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"unable to authenticate"}}`)
	}))
	defer srv.Close()

	_, err := NewClient("t", srv.URL).ListSnapshots(context.Background(), 7)
	require.Error(t, err)
	require.True(t, IsUnauthorized(err))
	require.False(t, IsNotFound(err))
	require.Contains(t, err.Error(), "unauthorized")
}

func TestClientRefusesToCallWithoutAToken(t *testing.T) {
	_, err := NewClient("  ", "http://127.0.0.1:1").GetStorageBox(context.Background(), 1)
	require.ErrorContains(t, err, "token is not configured")
}

func TestClientPostsSnapshotsAndProtection(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusCreated)
		switch r.URL.Path {
		case "/storage_boxes/9/snapshots":
			_, _ = io.WriteString(w, `{"snapshot":{"id":5},"action":{"id":77,"command":"create_snapshot","status":"running"}}`)
		case "/storage_boxes/9/actions/change_protection":
			_, _ = io.WriteString(w, `{"action":{"id":78,"command":"change_protection","status":"success"}}`)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	client := NewClient("t", srv.URL)

	snap, action, err := client.CreateSnapshot(context.Background(), 9, "nightly check", map[string]string{"managed-by": "enclii"})
	require.NoError(t, err)
	require.Equal(t, int64(5), snap.ID)
	require.Equal(t, "running", action.Status)

	action, err = client.ChangeProtection(context.Background(), 9, true)
	require.NoError(t, err)
	require.Equal(t, int64(78), action.ID)

	require.Equal(t, "nightly check", bodies[0]["description"])
	require.Equal(t, map[string]any{"managed-by": "enclii"}, bodies[0]["labels"])
	require.Equal(t, map[string]any{"delete": true}, bodies[1])
}

func TestClientListsFoldersWithAPathOnlyWhenGiven(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("path") {
			require.Equal(t, "pgbackrest", r.URL.Query().Get("path"))
			_, _ = io.WriteString(w, `{"folders":["archive","backup"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"folders":["longhorn","pgbackrest"]}`)
	}))
	defer srv.Close()
	client := NewClient("t", srv.URL)

	root, err := client.ListFolders(context.Background(), 3, "")
	require.NoError(t, err)
	require.Equal(t, []string{"longhorn", "pgbackrest"}, root)
	sub, err := client.ListFolders(context.Background(), 3, "pgbackrest")
	require.NoError(t, err)
	require.Equal(t, []string{"archive", "backup"}, sub)
}
