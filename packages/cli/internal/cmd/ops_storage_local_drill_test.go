package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

func TestLocalDrillOffline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	var calls atomic.Int32
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer issuer.Close()

	// A stored, expired credential normally triggers refresh during CLI startup.
	creds := config.Credentials{
		AccessToken: "expired", RefreshToken: "fixture", Issuer: issuer.URL,
		ExpiresAt: time.Now().Add(-time.Hour),
	}
	data, err := json.Marshal(creds)
	require.NoError(t, err)
	path := config.GetCredentialsPath()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, data, 0600))

	var previous string
	for range 2 {
		cfg := &config.Config{APIEndpoint: issuer.URL}
		root := NewRootForArgs(cfg, []string{"ops", "storage", "local-drill", "--json"})
		var out bytes.Buffer
		root.SetOut(&out)
		require.NoError(t, root.Execute())
		require.Nil(t, cfg.Credentials)
		require.Nil(t, cfg.RefreshError)
		var got localDrillReceipt
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		require.Contains(t, out.String(), `"live_restore_verified":false`)
		require.Equal(t, "local-synthetic", got.Scope)
		require.True(t, got.Passed && got.CleanupVerified && got.IntegrityVerified)
		require.True(t, got.TruncationRejected && got.SubstitutionRejected)
		require.Empty(t, got.FailedAt)
		require.False(t, got.StartedAt.IsZero())
		require.GreaterOrEqual(t, got.ElapsedUS, got.RestoreUS)
		require.Len(t, got.BackupSHA256, 64)
		require.NotEqual(t, previous, got.BackupSHA256)
		previous = got.BackupSHA256
		for _, sensitive := range []string{"marker,", "fixture", tmp, issuer.URL} {
			require.NotContains(t, out.String(), sensitive)
		}
	}
	for _, extra := range [][]string{{"a-volume"}, {"--apply"}, {"--path", tmp}, {"--profile", "default"}, {"--api-endpoint", issuer.URL}, {"--api-token", "fixture"}} {
		args := append([]string{"ops", "storage", "local-drill"}, extra...)
		root := NewRootForArgs(&config.Config{}, args)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		require.Error(t, root.Execute())
	}
	require.Zero(t, calls.Load())
	files, err := os.ReadDir(tmp)
	require.NoError(t, err)
	require.Empty(t, files)

	// Ordinary commands still load the selected profile. A flag value that
	// happens to equal the command name must never disable credential loading.
	creds.ExpiresAt = time.Now().Add(time.Hour)
	data, err = json.Marshal(creds)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0600))
	cfg := &config.Config{}
	NewRootForArgs(cfg, []string{"version", "--api-token", "local-drill"})
	require.NotNil(t, cfg.Credentials)
}

func TestLocalDrillFailClosed(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(tmp, "missing"))
	var out bytes.Buffer
	cmd := newOpsStorageLocalDrillCommand()
	cmd.SetArgs([]string{"--json"})
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	require.Error(t, cmd.Execute())
	var got localDrillReceipt
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, "setup", got.FailedAt)
	require.False(t, got.Passed)
	require.NotContains(t, out.String(), tmp)

	t.Setenv("TMPDIR", tmp)
	got = runLocalDrill(func(root *os.Root, r *localDrillReceipt) {
		r.FailedAt = "backup"
		require.NoError(t, writeDrillFile(root, "source", []byte("incomplete")))
	})
	require.Equal(t, "backup", got.FailedAt)
	require.False(t, got.Passed)
	require.True(t, got.CleanupVerified)

	got = runLocalDrill(func(root *os.Root, r *localDrillReceipt) {
		exerciseLocalRestore(root, r)
		require.NoError(t, writeDrillFile(root, "unexpected", []byte("residue")))
	})
	require.True(t, got.IntegrityVerified)
	require.False(t, got.Passed)
	require.False(t, got.CleanupVerified)
	require.Equal(t, "cleanup", got.FailedAt)
}

func TestLocalDrillRestoreRefusals(t *testing.T) {
	records := []byte("marker,fixture\n1,alpha\n2,prueba\n")
	archive, err := packDrillRecords(records)
	require.NoError(t, err)
	pin := sha256.Sum256(archive)
	for _, test := range []struct {
		name     string
		backup   []byte
		expected []byte
		existing bool
	}{
		{"missing backup", nil, records, false},
		{"truncated backup", archive[:len(archive)-1], records, false},
		{"wrong marker", archive, []byte("marker,wrong\n1,alpha\n2,prueba\n"), false},
		{"missing record", archive, []byte("marker,fixture\n1,alpha\n"), false},
		{"destination exists", archive, records, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			require.NoError(t, err)
			defer root.Close()
			if test.backup != nil {
				require.NoError(t, writeDrillFile(root, "backup.gz", test.backup))
			}
			if test.existing {
				require.NoError(t, root.Mkdir("restored", 0700))
				require.NoError(t, writeDrillFile(root, "restored/records", []byte("keep")))
			}
			require.False(t, restoreDrillRecords(root, pin, sha256.Sum256(test.expected)))
			if test.existing {
				data, err := root.ReadFile("restored/records")
				require.NoError(t, err)
				require.Equal(t, "keep", string(data))
			}
		})
	}
	large, err := packDrillRecords(make([]byte, 1025))
	require.NoError(t, err)
	for _, bad := range [][]byte{large, archive[:len(archive)-1], []byte("invalid")} {
		_, err := unpackDrillRecords(bad, sha256.Sum256(bad))
		require.Error(t, err)
	}
}
