package januastage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// InertOperationDiagnostic describes retained history and current named reads.
// Its projection carries no authority to adopt, retry, clean up or activate.
type InertOperationDiagnostic struct {
	JournalState string                  `json:"journal_state"`
	Objects      []InertObjectDiagnostic `json:"objects"`
}

type InertObjectDiagnostic struct {
	Kind            string `json:"kind"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	ReceiptRecorded bool   `json:"receipt_recorded"`
	Observation     string `json:"observation"`
	CreateHistory   string `json:"create_history,omitempty"`
}

type inertRecordedObject struct {
	UID    string `json:"uid"`
	Digest string `json:"digest"`
}

// InertOperation is the retained prepare/completion snapshot of one original
// operation. It carries no authority to adopt, retry, clean up or activate.
type InertOperation struct {
	Plan         Plan
	JournalState string
	retained     map[string]inertRecordedObject
	history      map[string]string
}

// ReceiptRecorded reports whether a confirmed operation retained this object.
func (o InertOperation) ReceiptRecorded(object Object) bool {
	_, recorded := o.retained[objectKey(object)]
	return recorded
}

// Observe classifies one named read against the planned projection and any
// retained receipt, in the closed diagnostic vocabulary.
func (o InertOperation) Observe(object Object, actual *unstructured.Unstructured, err error) string {
	return inertObjectObservation(object, o.retained[objectKey(object)], actual, err)
}

// LoadOperation requires the exact original operation, actor and Janua
// project. The one SQL statement sees a consistent prepare/completion snapshot
// without taking write locks or creating an effect session.
func (s Store) LoadOperation(ctx context.Context, id, actor, project uuid.UUID) (InertOperation, error) {
	if s.DB == nil || id == uuid.Nil || actor == uuid.Nil || project == uuid.Nil {
		return InertOperation{}, ErrRefused
	}
	var rawPlan, rawObjects, rawHistory []byte
	var completion bool
	err := s.DB.QueryRowContext(ctx, `SELECT o.payload,
		EXISTS(SELECT 1 FROM janua_staging_inert_authorities a WHERE a.id=o.id),
		COALESCE((SELECT jsonb_object_agg(x.object_key,jsonb_build_object('uid',x.uid,'digest',x.object_sha256))
			FROM janua_staging_inert_objects x WHERE x.operation_id=o.id),'{}'::jsonb),
		COALESCE((SELECT jsonb_object_agg(a.object_key,
			CASE WHEN c.operation_id IS NULL THEN 'intent_recorded' ELSE 'acknowledged' END)
			FROM janua_staging_inert_attempts a LEFT JOIN janua_staging_inert_creates c USING (operation_id, object_key)
			WHERE a.operation_id=o.id),'{}'::jsonb)
		FROM janua_staging_inert_operations o WHERE o.id=$1 AND o.actor_id=$2 AND o.project_id=$3`, id, actor, project).Scan(&rawPlan, &completion, &rawObjects, &rawHistory)
	if errors.Is(err, sql.ErrNoRows) {
		return InertOperation{}, sql.ErrNoRows
	}
	if err != nil {
		return InertOperation{}, ErrRefused
	}
	plan, err := DecodePlan(rawPlan)
	var objects map[string]inertRecordedObject
	var history map[string]string
	if err != nil || plan.ID != id || plan.ProjectID != project || len(rawObjects) > 8192 || json.Unmarshal(rawObjects, &objects) != nil || objects == nil ||
		(completion && len(objects) != len(plan.Objects)) || (!completion && len(objects) != 0) ||
		len(rawHistory) > 1024 || json.Unmarshal(rawHistory, &history) != nil || history == nil {
		return InertOperation{}, ErrRefused
	}
	for _, object := range plan.Objects {
		if completion {
			retained := objects[object.Kind+":"+object.Namespace+"/"+object.Name]
			if retained.UID == "" || !hash.MatchString(retained.Digest) {
				return InertOperation{}, ErrRefused
			}
		}
	}
	operation := InertOperation{Plan: plan, JournalState: "prepared", retained: objects, history: history}
	if completion {
		operation.JournalState = "confirmed"
	}
	return operation, nil
}

// InspectOperation loads the operation through LoadOperation. Native GETs are
// restricted to the validated six retained coordinates.
func (s Store) InspectOperation(ctx context.Context, id, actor, project uuid.UUID, get func(context.Context, Object) (*unstructured.Unstructured, error)) (InertOperationDiagnostic, error) {
	operation, err := s.LoadOperation(ctx, id, actor, project)
	if err != nil {
		return InertOperationDiagnostic{}, err
	}
	diagnostic := InertOperationDiagnostic{JournalState: operation.JournalState, Objects: make([]InertObjectDiagnostic, 0, len(operation.Plan.Objects))}
	for _, object := range operation.Plan.Objects {
		key := objectKey(object)
		row := InertObjectDiagnostic{Kind: object.Kind, Namespace: object.Namespace, Name: object.Name, ReceiptRecorded: operation.ReceiptRecorded(object), Observation: "unreadable", CreateHistory: operation.history[key]}
		if get != nil {
			actual, err := get(ctx, object)
			row.Observation = operation.Observe(object, actual, err)
		}
		diagnostic.Objects = append(diagnostic.Objects, row)
	}
	return diagnostic, nil
}

func inertObjectObservation(want Object, retained inertRecordedObject, actual *unstructured.Unstructured, err error) string {
	if apierrors.IsNotFound(err) {
		return "absent"
	}
	if err != nil || actual == nil || actual.GetUID() == "" {
		return "unreadable"
	}
	matches := ProjectionMatches(want, actual)
	if retained.UID == "" {
		if matches {
			return "unretained_match"
		}
		return "unretained_mismatch"
	}
	if matches && string(actual.GetUID()) == retained.UID && ObjectDigest(actual) == retained.Digest {
		return "retained_match"
	}
	return "retained_mismatch"
}
