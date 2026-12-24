package januastageretire

import "github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"

// fingerprint is SHA-256 over canonical JSON: encoding/json sorts map keys,
// rows keep the fixed retirement order and children are sorted by UID. It
// binds every live identity, version, digest and dependency observation, so
// any change, including a status-only resourceVersion bump, changes it. The
// observation time is excluded: identical state yields the same fingerprint.
func fingerprint(in Input, rows []any, guards map[string]any) string {
	plan := in.Operation.Plan
	return januastage.Digest(map[string]any{
		"schema":          Schema,
		"operation_id":    plan.ID.String(),
		"project_id":      plan.ProjectID.String(),
		"environment_id":  plan.EnvironmentID.String(),
		"held_intent_id":  plan.HeldIntentID.String(),
		"source_revision": plan.SourceRevision,
		"plan_sha256":     plan.SHA256,
		"journal_state":   in.Operation.JournalState,
		"rows":            rows,
		"guards":          guards,
	})
}
