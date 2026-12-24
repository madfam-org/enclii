package cmd

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
)

func newOpsStorageLocalDrillCommand() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "local-drill",
		Short: "Rehearse a synthetic file restore offline in temporary storage",
		Long: "Rehearse a synthetic gzip backup and restore in a fresh temporary directory. " +
			"This never tests a live backup, database, or volume. No operator credentials required.",
		Annotations: map[string]string{"offline": "true"},
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			r := runLocalDrill(exerciseLocalRestore)
			out := cmd.OutOrStdout()
			if jsonOut {
				if err := json.NewEncoder(out).Encode(r); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(out, "Local synthetic restore only (no live verification)\n"+
					"Passed: %t  Cleanup verified: %t  Elapsed: %d µs\nBackup SHA-256: %s\n",
					r.Passed, r.CleanupVerified, r.ElapsedUS, r.BackupSHA256); err != nil {
					return err
				}
			}
			if !r.Passed {
				return fmt.Errorf("local recovery drill failed at %s", r.FailedAt)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit a machine-readable local drill receipt")
	return cmd
}

// Keep evidence independent of the temp path and of any original marker bytes.
type localDrillReceipt struct {
	Scope                string    `json:"scope"`
	LiveRestoreVerified  bool      `json:"live_restore_verified"`
	StartedAt            time.Time `json:"started_at"`
	ElapsedUS            int64     `json:"elapsed_us"`
	RestoreUS            int64     `json:"restore_and_verify_us"`
	BackupSHA256         string    `json:"backup_sha256,omitempty"`
	TruncationRejected   bool      `json:"truncation_rejected"`
	SubstitutionRejected bool      `json:"substitution_rejected"`
	IntegrityVerified    bool      `json:"integrity_verified"`
	CleanupVerified      bool      `json:"cleanup_verified"`
	Passed               bool      `json:"passed"`
	FailedAt             string    `json:"failed_at,omitempty"`
}

func runLocalDrill(exercise func(*os.Root, *localDrillReceipt)) (r localDrillReceipt) {
	start := time.Now()
	r.Scope, r.StartedAt, r.FailedAt = "local-synthetic", start.UTC(), "setup"
	defer func() { r.ElapsedUS = time.Since(start).Microseconds() }()
	dir, err := os.MkdirTemp("", "enclii-local-drill-")
	if err != nil {
		return r
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		exercise(root, &r)
	}

	// Remove only our fixed names. Residual or unexpected files fail closed.
	clean := true
	if root != nil {
		for _, name := range []string{"restored/records", "restored", "backup.gz", "source"} {
			if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				clean = false
			}
		}
		if err := root.Close(); err != nil {
			clean = false
		}
	}
	if err := os.Remove(dir); err != nil {
		clean = false
	}
	_, err = os.Lstat(dir)
	r.CleanupVerified = clean && errors.Is(err, os.ErrNotExist)
	if !r.CleanupVerified {
		r.FailedAt = "cleanup"
	}
	r.Passed = r.FailedAt == "" && r.IntegrityVerified && r.TruncationRejected && r.SubstitutionRejected
	return r
}

func exerciseLocalRestore(root *os.Root, r *localDrillReceipt) {
	r.FailedAt = "source"
	records := []byte("marker," + rand.Text() + "\n1,alpha\n2,prueba\n")
	expected := sha256.Sum256(records)
	if writeDrillFile(root, "source", records) != nil {
		return
	}
	r.FailedAt = "backup"
	src, err := root.ReadFile("source")
	if err != nil || sha256.Sum256(src) != expected {
		return
	}
	archive, err := packDrillRecords(src)
	if err != nil || writeDrillFile(root, "backup.gz", archive) != nil {
		return
	}
	pin := sha256.Sum256(archive)
	r.BackupSHA256 = fmt.Sprintf("%x", pin)
	if root.Remove("source") != nil {
		return
	}
	if _, err := root.Lstat("source"); !errors.Is(err, os.ErrNotExist) {
		return
	}

	r.FailedAt = "negative-controls"
	other, err := packDrillRecords([]byte("marker,wrong\n1,alpha\n2,prueba\n"))
	if err != nil {
		return
	}
	_, err = unpackDrillRecords(archive[:len(archive)-1], pin)
	r.TruncationRejected = errors.Is(err, errDrillDigest)
	_, err = unpackDrillRecords(other, pin)
	r.SubstitutionRejected = errors.Is(err, errDrillDigest)
	if !r.TruncationRejected || !r.SubstitutionRejected {
		return
	}

	r.FailedAt = "restore"
	start := time.Now()
	r.IntegrityVerified = restoreDrillRecords(root, pin, expected)
	r.RestoreUS = time.Since(start).Microseconds()
	if r.IntegrityVerified {
		r.FailedAt = ""
	}
}

// The restore has no source bytes. Read back the persisted backup, require a
// new destination and re-open the restored file to check every byte.
func restoreDrillRecords(root *os.Root, pin, expected [sha256.Size]byte) bool {
	if root.Mkdir("restored", 0700) != nil {
		return false
	}
	archive, err := root.ReadFile("backup.gz")
	if err != nil {
		return false
	}
	records, err := unpackDrillRecords(archive, pin)
	if err != nil || writeDrillFile(root, "restored/records", records) != nil {
		return false
	}
	dst, err := root.ReadFile("restored/records")
	return err == nil && sha256.Sum256(dst) == expected
}

func writeDrillFile(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func packDrillRecords(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	err := w.Close()
	return buf.Bytes(), err
}

var errDrillDigest = errors.New("unexpected backup digest")

func unpackDrillRecords(archive []byte, pin [sha256.Size]byte) ([]byte, error) {
	if sha256.Sum256(archive) != pin {
		return nil, errDrillDigest
	}
	z, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	const limit = 1024
	records, err := io.ReadAll(io.LimitReader(z, limit+1))
	if err != nil || len(records) > limit {
		return nil, errors.New("invalid synthetic records")
	}
	return records, nil
}
