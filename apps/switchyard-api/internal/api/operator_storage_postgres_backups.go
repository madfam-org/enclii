package api

import (
	"context"
	"errors"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const postgresBackupOperation = "ops.storage.postgres-backups"

// The Cluster's observations concern backups of the database. A Longhorn
// backup or a synced ScheduledBackup manifest cannot answer this question.
// Keep absence, failure and a positive timestamp distinct. This read has no
// notion of a successful restore, an RPO, or permission to change retention.
type postgresBackupEvidence struct {
	Status              string               `json:"status"`
	ObservedAt          time.Time            `json:"observed_at"`
	LastSuccess         *time.Time           `json:"last_successful_backup,omitempty"`
	LastFailure         *time.Time           `json:"last_failed_backup,omitempty"`
	FirstRecoverability *time.Time           `json:"first_recoverability_point,omitempty"`
	SuccessByMethod     map[string]time.Time `json:"last_successful_backup_by_method,omitempty"`
	ContinuousArchiving string               `json:"continuous_archiving,omitempty"`
}

func (h *Handler) readPostgresBackups(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	const domain, action = "storage", "postgres-backups"
	namespace, name := req.Scope["namespace"], req.Args["target"]
	if operation != postgresBackupOperation || !req.DryRun || len(req.Scope) != 1 || len(req.Args) != 1 ||
		len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(name)) != 0 {
		return operatorReadFailed(postgresBackupOperation, domain, action, errors.New("requires a read-only request with one namespace and one cluster name"))
	}
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		return operatorReadUnavailable(operation, domain, action, "database controller client unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cluster, err := h.k8sClient.DynamicClient.Resource(januaStageClusterGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	now := time.Now().UTC()
	data := postgresBackupEvidence{Status: "unknown", ObservedAt: now}
	if err == nil && cluster != nil && cluster.GetName() == name && cluster.GetNamespace() == namespace &&
		cluster.GetAPIVersion() == "postgresql.cnpg.io/v1" && cluster.GetKind() == "Cluster" &&
		cluster.GetUID() != "" && cluster.GetResourceVersion() != "" && cluster.GetDeletionTimestamp() == nil {
		if result, ok := parsePostgresBackups(cluster, now); ok {
			data = result
		}
	}
	return operatorReadSuccess(operation, domain, action, data)
}

func backupTimestamp(raw any, now time.Time) (time.Time, bool) {
	text, ok := raw.(string)
	if !ok || len(text) > 40 {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, text)
	return ts.UTC(), err == nil && !ts.IsZero() && !ts.After(now)
}

// Do not copy labels, condition messages, provider data or arbitrary method
// names. A malformed field must never leave a plausible partial success.
func parsePostgresBackups(cluster *unstructured.Unstructured, now time.Time) (postgresBackupEvidence, bool) {
	out := postgresBackupEvidence{Status: "observed", ObservedAt: now, ContinuousArchiving: "Unknown"}
	var bad postgresBackupEvidence
	status, found, err := unstructured.NestedFieldNoCopy(cluster.Object, "status")
	fields, ok := status.(map[string]any)
	if !found || err != nil || !ok {
		return bad, false
	}
	for key, dst := range map[string]**time.Time{
		"lastSuccessfulBackup":     &out.LastSuccess,
		"lastFailedBackup":         &out.LastFailure,
		"firstRecoverabilityPoint": &out.FirstRecoverability,
	} {
		raw, found := fields[key]
		if !found || raw == nil {
			continue
		}
		stamp, valid := backupTimestamp(raw, now)
		if !valid {
			return bad, false
		}
		*dst = &stamp
	}
	if raw := fields["lastSuccessfulBackupByMethod"]; raw != nil {
		methods, ok := raw.(map[string]any)
		if !ok {
			return bad, false
		}
		out.SuccessByMethod = make(map[string]time.Time)
		for method, stamp := range methods {
			switch method {
			case "barmanObjectStore", "volumeSnapshot", "plugin":
			default:
				return bad, false
			}
			parsed, valid := backupTimestamp(stamp, now)
			if !valid {
				return bad, false
			}
			out.SuccessByMethod[method] = parsed
		}
	}
	if raw := fields["conditions"]; raw != nil {
		conditions, ok := raw.([]any)
		if !ok {
			return bad, false
		}
		seen := false
		for _, item := range conditions {
			cond, ok := item.(map[string]any)
			if !ok {
				return bad, false
			}
			if cond["type"] != "ContinuousArchiving" {
				continue
			}
			state, ok := cond["status"].(string)
			if seen || !ok || (state != "True" && state != "False" && state != "Unknown") {
				return bad, false
			}
			out.ContinuousArchiving = state
			seen = true
		}
	}
	// No backup timestamp means no evidence. The controller might not have
	// reconciled yet. A healthy WAL stream alone is insufficient.
	return out, out.LastSuccess != nil || out.LastFailure != nil || len(out.SuccessByMethod) > 0
}
