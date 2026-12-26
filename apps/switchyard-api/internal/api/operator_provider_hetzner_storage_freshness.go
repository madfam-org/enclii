package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
)

// How the Storage Box page knows a writer's state and the age of its stream.
//
// Enrollment: Enclii's labelled subaccount for the stream exists and Vault
// holds its credential in state "ready" (storage-writer-apply).
//
// Activity: the writer actually uses that credential. cluster-state: the
// projected Secret exists, so the next CronJob run writes. pgbackrest: the
// running Postgres pod loads the repo2 Secret and started after it existed.
//
// Freshness: each writer's pod carries storageBoxPodStreamLabel, and the
// writer container ends by writing a JSON report to its termination message:
// {"stream":"...","wrote":"...","at":"RFC3339"} after a write, or
// {"stream":"...","skipped":"not-enrolled"} when it wrote nothing. The newest
// report with "wrote" is the stream's last write. The CronJobs keep three
// successful and three failed Jobs, so the page sees about three days back.

const (
	storageBoxPodStreamLabel  = "enclii.dev/storage-box-stream"
	storageBoxWriterContainer = "writer"
	// #nosec G101 -- this is the NAME of a Kubernetes Secret, not a credential value.
	pgbackrestRepo2SecretName = "pgbackrest-repo2" // pragma: allowlist secret -- a variable or object name, not a credential
)

func storageWriterEnrollment(spec storageBoxWriter, boxID int64, subs []hetzner.Subaccount, subsKnown bool, vaultData map[string]any, vaultErr error) gin.H {
	out := gin.H{"enrollable": true, "enrolled": false, "operation": storageWriterAction}
	if vaultErr != nil {
		out["detail"] = "whether a writer is enrolled could not be read from Vault: " + vaultErr.Error()
		return out
	}
	vault := writerVaultFrom(vaultData, spec)
	out["state"] = vault.State
	if vault.State != "ready" || vault.BoxID != boxID {
		if vault.State == "pending" {
			out["detail"] = "enrollment started but did not finish; the dry run of " + storageWriterAction + " plans its resume"
		} else {
			out["detail"] = "no writer is enrolled for this stream on this box"
		}
		return out
	}
	if !subsKnown {
		out["detail"] = "Vault holds a ready credential, but the subaccounts could not be read to confirm it"
		return out
	}
	if spec.Stream == archiveStream && (!archiveScopeOK(subs) || len(writerSubaccounts(subs, spec.Stream)) != 1) {
		out["detail"] = "archive account isolation could not be confirmed"
		return out
	}
	for _, sub := range writerSubaccounts(subs, spec.Stream) {
		if sub.ID == vault.SubaccountID {
			if spec.Stream == archiveStream && !archiveBindingOK(vault, sub) {
				out["detail"] = "the archive enrollment is incomplete or no longer matches its account"
				return out
			}
			out["enrolled"] = true
			out["subaccount"] = gin.H{"id": sub.ID, "username": sub.Username}
			out["enrolled_at"] = vault.EnrolledAt
			out["detail"] = fmt.Sprintf("enrolled as subaccount %s", sub.Username)
			return out
		}
	}
	out["detail"] = fmt.Sprintf("Vault holds a credential for subaccount %d, which no longer exists; re-enroll with %s", vault.SubaccountID, storageWriterAction)
	return out
}

// storageWriterActive says whether the enrolled writer uses its credential.
func (h *Handler) storageWriterActive(ctx context.Context, spec storageBoxWriter, enrollment gin.H) (bool, string) {
	username := ""
	if sub, ok := enrollment["subaccount"].(gin.H); ok {
		username, _ = sub["username"].(string)
	}
	if h.k8sClient == nil || h.k8sClient.Kube() == nil {
		return false, "enrolled as " + username + ", but the Kubernetes client is not configured, so whether the writer uses it is unknown"
	}
	secrets := h.k8sClient.Kube().CoreV1().Secrets(storageBoxWriterNamespace)
	switch spec.Stream {
	case "pgbackrest":
		secret, err := secrets.Get(ctx, pgbackrestRepo2SecretName, metav1.GetOptions{})
		if err != nil {
			return false, fmt.Sprintf("enrolled as %s; the %s Secret has not synced yet (%v)", username, pgbackrestRepo2SecretName, err)
		}
		pods, err := h.k8sClient.Kube().CoreV1().Pods(pgbackrestConfigNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=postgres", FieldSelector: "status.phase=Running"})
		if err != nil || len(pods.Items) == 0 {
			return false, fmt.Sprintf("enrolled as %s; no running Postgres pod could be read", username)
		}
		pod := pods.Items[0]
		if !podLoadsSecretEnv(pod, "postgres", pgbackrestRepo2SecretName) {
			return false, fmt.Sprintf("enrolled as %s; repo2 is not active: the Postgres pod does not load the %s Secret until the change that activates repo2 is merged", username, pgbackrestRepo2SecretName)
		}
		if pod.Status.StartTime == nil || pod.Status.StartTime.Before(&secret.CreationTimestamp) {
			return false, fmt.Sprintf("enrolled as %s; Postgres started before the %s Secret existed, so repo2 takes effect at its next restart", username, pgbackrestRepo2SecretName)
		}
		return true, fmt.Sprintf("pgBackRest repo2 writes to subaccount %s (Postgres archive-push and the pgbackrest-backup-repo2 CronJob)", username)
	default:
		if len(spec.ExternalSecrets) == 0 {
			return false, "no standing projection"
		}
		name := spec.ExternalSecrets[0]
		if _, err := secrets.Get(ctx, name, metav1.GetOptions{}); err != nil {
			return false, fmt.Sprintf("enrolled as %s; the %s Secret has not synced yet (%v)", username, name, err)
		}
		return true, fmt.Sprintf("%s writes to subaccount %s", spec.Consumer, username)
	}
}

func podLoadsSecretEnv(pod corev1.Pod, container, secret string) bool {
	for _, c := range pod.Spec.Containers {
		if c.Name != container {
			continue
		}
		for _, from := range c.EnvFrom {
			if from.SecretRef != nil && from.SecretRef.Name == secret { // pragma: allowlist secret -- a variable or object name, not a credential
				return true
			}
		}
	}
	return false
}

// storageBoxWriteReport is a writer's termination-message report.
type storageBoxWriteReport struct {
	Verified bool   `json:"verified,omitempty"`
	Stream   string `json:"stream"`
	Wrote    string `json:"wrote"`
	At       string `json:"at"`
	Skipped  string `json:"skipped"`
}

type storageBoxRun struct {
	report   storageBoxWriteReport
	at       time.Time
	exitCode int32
}

// storageBoxRuns reads every finished writer run the cluster still keeps for
// stream, newest first.
func (h *Handler) storageBoxRuns(ctx context.Context, stream string) ([]storageBoxRun, error) {
	if h.k8sClient == nil || h.k8sClient.Kube() == nil {
		return nil, fmt.Errorf("the Kubernetes client is not configured")
	}
	pods, err := h.k8sClient.Kube().CoreV1().Pods(storageBoxWriterNamespace).List(ctx, metav1.ListOptions{LabelSelector: storageBoxPodStreamLabel + "=" + stream})
	if err != nil {
		return nil, err
	}
	var runs []storageBoxRun
	for _, pod := range pods.Items {
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != storageBoxWriterContainer {
				continue
			}
			for _, terminated := range []*corev1.ContainerStateTerminated{status.State.Terminated, status.LastTerminationState.Terminated} {
				if terminated == nil {
					continue
				}
				run := storageBoxRun{exitCode: terminated.ExitCode, at: terminated.FinishedAt.Time}
				if json.Unmarshal([]byte(strings.TrimSpace(terminated.Message)), &run.report) == nil && run.report.Stream == stream {
					if at, err := time.Parse(time.RFC3339, run.report.At); err == nil {
						run.at = at
					}
				} else {
					run.report = storageBoxWriteReport{}
				}
				runs = append(runs, run)
			}
		}
	}
	// Newest first.
	for i := 1; i < len(runs); i++ {
		for j := i; j > 0 && runs[j].at.After(runs[j-1].at); j-- {
			runs[j], runs[j-1] = runs[j-1], runs[j]
		}
	}
	return runs, nil
}

// Only count a completed, verified upload from the current enrollment.
// Job receipts can expire. A missing receipt is never positive evidence.
func (h *Handler) archiveWriterStatus(ctx context.Context, enrollment gin.H) (gin.H, gin.H) {
	writer := gin.H{"kind": "one-off-job", "writes_to_box": false, "detail": "enrolled for a one-off archive Job"}
	unknown := gin.H{"status": "unmeasured", "detail": "no verified upload from the current archive enrollment is visible"}
	start, _ := enrollment["enrolled_at"].(string)
	enrolledAt, err := time.Parse(time.RFC3339, start)
	if err != nil {
		return writer, unknown
	}
	freshness := h.storageBoxFreshness(ctx, archiveStream)
	at, _ := freshness["last_write_at"].(string)
	writtenAt, err := time.Parse(time.RFC3339, at)
	if err != nil || writtenAt.Before(enrolledAt) || writtenAt.After(time.Now()) {
		return writer, unknown
	}
	writer["writes_to_box"] = true
	writer["detail"] = "one-off archive Job reported a verified upload"
	return writer, freshness
}

// storageBoxFreshness measures a stream from its writer's reports.
func (h *Handler) storageBoxFreshness(ctx context.Context, stream string) gin.H {
	spec := storageBoxWriters[stream]
	out := gin.H{"status": "unmeasured", "detail": "the writer writes to this box but has reported no successful write in the runs the cluster keeps"}
	if spec.MaxAge > 0 {
		out["max_age_hours"] = spec.MaxAge.Hours()
	}
	runs, err := h.storageBoxRuns(ctx, stream)
	if err != nil {
		out["detail"] = "the writer's runs could not be read: " + err.Error()
		return out
	}
	if len(runs) > 0 {
		last := gin.H{"at": runs[0].at.UTC().Format(time.RFC3339), "succeeded": runs[0].exitCode == 0}
		if runs[0].report.Skipped != "" {
			last["skipped"] = runs[0].report.Skipped
		}
		out["last_run"] = last
	}
	for _, run := range runs {
		if stream == archiveStream && !run.report.Verified {
			continue
		}
		if run.exitCode != 0 || run.report.Wrote == "" {
			continue
		}
		age := time.Since(run.at)
		out["last_write_at"] = run.at.UTC().Format(time.RFC3339)
		out["age_hours"] = age.Hours()
		out["wrote"] = run.report.Wrote
		if spec.MaxAge > 0 && age > spec.MaxAge {
			out["status"] = "stale"
			out["detail"] = fmt.Sprintf("the newest write the writer reported is %s old, past the %s its schedule allows", roundDuration(age), roundDuration(spec.MaxAge))
		} else {
			out["status"] = "fresh"
			out["detail"] = fmt.Sprintf("the writer reported a successful write %s ago", roundDuration(age))
		}
		if succeeded, _ := out["last_run"].(gin.H)["succeeded"].(bool); !succeeded {
			out["detail"] = out["detail"].(string) + "; its newest run failed"
		}
		return out
	}
	return out
}

func roundDuration(d time.Duration) string {
	if d >= time.Hour {
		return fmt.Sprintf("%dh", int(d.Round(time.Hour).Hours()))
	}
	return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes()))
}
