package januastage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var ErrUnknown = errors.New("inert materialization outcome unconfirmed; inspect the same operation UUID")

type Store struct{ DB *sql.DB }

func DecodePlan(raw []byte) (Plan, error) {
	var plan Plan
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 262144 || decoder.Decode(&plan) != nil || decoder.Decode(new(any)) != io.EOF || ValidatePlan(plan) != nil {
		return Plan{}, ErrRefused
	}
	return plan, nil
}

func ValidatePlan(p Plan) error {
	copy := p
	copy.SHA256 = ""
	if p.ID == uuid.Nil || p.ProjectID == uuid.Nil || p.EnvironmentID == uuid.Nil ||
		p.RepositoryRegistrationID == uuid.Nil || p.HeldIntentID == uuid.Nil ||
		p.HeldServiceID != HeldServiceID(p.ProjectID, p.HeldIntentID) || p.Profile != Profile ||
		!p.ActivationHeld || p.ActiveServiceRegistered || p.Native043BindingProven ||
		!validRevision(p.SourceRevision) || !hash.MatchString(p.SourceSHA256) ||
		p.NamespaceUID == "" || p.BaselineUID == "" || len(p.Objects) != 6 || p.Objects[0].Kind != "AppProject" ||
		Digest(copy) != p.SHA256 {
		return ErrRefused
	}
	for _, object := range p.Objects {
		if object.Body == nil || object.SHA256 != ObjectDigest(object.Body) ||
			object.Name != object.Body.GetName() || object.Kind != object.Body.GetKind() ||
			object.Namespace != object.Body.GetNamespace() || object.APIVersion != object.Body.GetAPIVersion() {
			return ErrRefused
		}
	}
	expected := map[string]string{
		"AppProject/" + Application: "argocd", "Application/" + Application: "argocd",
		"Deployment/" + Deployment: Namespace, "Deployment/janua-staging-redis": Namespace,
		"Service/" + Deployment: Namespace, "Service/janua-staging-redis": Namespace,
	}
	for _, object := range p.Objects {
		key := object.Kind + "/" + object.Name
		if expected[key] != object.Namespace || object.Body.GetLabels()["enclii.dev/managed-by"] != Manager ||
			object.Body.GetLabels()["enclii.dev/inert-operation"] != p.ID.String() ||
			object.Body.GetLabels()["enclii.dev/project"] != p.ProjectID.String() {
			return ErrRefused
		}
		delete(expected, key)
		if object.Kind == "AppProject" && !reflect.DeepEqual(object.Body.Object["spec"], nativeArgoProject().Object["spec"]) {
			return ErrRefused
		}
		if object.Kind == "Deployment" {
			n, found, err := unstructured.NestedInt64(object.Body.Object, "spec", "replicas")
			if err != nil || !found || n != 0 {
				return ErrRefused
			}
		}
	}
	if len(expected) != 0 {
		return ErrRefused
	}
	return nil
}

func requestHash(actor uuid.UUID, reason string, p Plan) string {
	// An older API replica must not open a durable operation with the legacy writer.
	return Digest([]string{"inert-create-history-v2", actor.String(), reason, p.SHA256})
}

// Prepare retains exact review intent before any native create. It does not
// insert services, source registration aliases, deployment targets or grants.
func (s Store) Prepare(ctx context.Context, actor uuid.UUID, reason, expected string, p Plan) error {
	if s.DB == nil || actor == uuid.Nil || strings.TrimSpace(reason) != reason || reason == "" ||
		len(reason) > 512 || strings.IndexFunc(reason, unicode.IsControl) >= 0 || expected != p.SHA256 || ValidatePlan(p) != nil {
		return ErrRefused
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ErrRefused
	}
	defer tx.Rollback() //nolint:errcheck
	if err = currentAuthority(ctx, tx, actor, p); err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return ErrRefused
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO janua_staging_inert_operations(id,held_intent_id,project_id,environment_id,repository_registration_id,actor_id,held_service_id,profile,plan_sha256,request_sha256,reason,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		p.ID, p.HeldIntentID, p.ProjectID, p.EnvironmentID, p.RepositoryRegistrationID, actor, p.HeldServiceID, Profile, p.SHA256, requestHash(actor, reason, p), reason, raw)
	if err != nil {
		return ErrRefused
	}
	if tx.Commit() != nil {
		return ErrUnknown
	}
	return nil
}

func currentAuthority(ctx context.Context, tx *sql.Tx, actor uuid.UUID, p Plan) error {
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout='3s'`); err != nil {
		return ErrRefused
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
		return ErrRefused
	}
	var project uuid.UUID
	if tx.QueryRowContext(ctx, `SELECT id FROM projects WHERE id=$1 AND slug='janua' FOR UPDATE`, p.ProjectID).Scan(&project) != nil || project != p.ProjectID {
		return ErrRefused
	}
	var operator bool
	if tx.QueryRowContext(ctx, `SELECT is_platform_admin AND active FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&operator) != nil || !operator {
		return ErrRefused
	}
	var intent, environment, registration uuid.UUID
	if tx.QueryRowContext(ctx, `SELECT i.id,e.id,r.id FROM janua_staging_preregistration_intents i JOIN environments e ON e.id=i.environment_id JOIN onboarding_registrations r ON r.id=i.repository_registration_id WHERE i.id=$1 AND i.project_id=$2 AND e.project_id=i.project_id AND r.project_id=i.project_id AND e.id=$3 AND e.name='staging' AND e.kube_namespace='janua-staging' AND r.id=$4 AND r.repo_full_name='madfam-org/janua' AND r.onboard_status='completed' FOR SHARE OF i,e,r`, p.HeldIntentID, p.ProjectID, p.EnvironmentID, p.RepositoryRegistrationID).Scan(&intent, &environment, &registration) != nil || intent != p.HeldIntentID || environment != p.EnvironmentID || registration != p.RepositoryRegistrationID {
		return ErrRefused
	}
	var collision bool
	if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM services WHERE id=$1 OR name IN ('janua-api-staging','janua-staging-redis') OR k8s_namespace='janua-staging')`, p.HeldServiceID).Scan(&collision) != nil || collision {
		return ErrRefused
	}
	return nil
}

// Session holds the existing authority locks on the parent transaction. The
// immutable operation row remains unlocked, so separate writes can take FK
// locks and commit evidence before the next native call.
type Session struct {
	tx   *sql.Tx
	db   *sql.DB
	Plan Plan
}

func (s Store) Begin(ctx context.Context, actor uuid.UUID, reason string, id uuid.UUID) (*Session, error) {
	if s.DB == nil || actor == uuid.Nil || id == uuid.Nil {
		return nil, ErrRefused
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, ErrRefused
	}
	bad := func() (*Session, error) { _ = tx.Rollback(); return nil, ErrRefused }
	var raw []byte
	var request string
	if tx.QueryRowContext(ctx, `SELECT payload,request_sha256 FROM janua_staging_inert_operations WHERE id=$1`, id).Scan(&raw, &request) != nil {
		return bad()
	}
	plan, err := DecodePlan(raw)
	if err != nil || request != requestHash(actor, reason, plan) || currentAuthority(ctx, tx, actor, plan) != nil {
		return bad()
	}
	session := &Session{tx: tx, db: s.DB, Plan: plan}
	if session.appendEvidence(ctx, `INSERT INTO janua_staging_inert_starts(operation_id) VALUES($1)`, id) != nil {
		return bad()
	}
	return session, nil
}

func (s *Session) Close() { _ = s.tx.Rollback() }

func objectKey(object Object) string {
	return object.Kind + ":" + object.Namespace + "/" + object.Name
}

func (s *Session) appendEvidence(ctx context.Context, query string, args ...any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var locked int
	if err := s.tx.QueryRowContext(ctx, `SELECT 1`).Scan(&locked); err != nil {
		return ErrUnknown
	}
	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return ErrUnknown
	}
	return nil
}

func (s *Session) RecordIntent(ctx context.Context, ordinal int, object Object) error {
	if ordinal < 0 || ordinal >= len(s.Plan.Objects) ||
		objectKey(s.Plan.Objects[ordinal]) != objectKey(object) || s.Plan.Objects[ordinal].SHA256 != object.SHA256 {
		return ErrRefused
	}
	return s.appendEvidence(ctx, `INSERT INTO janua_staging_inert_attempts(operation_id,ordinal,object_key,desired_sha256) VALUES($1,$2,$3,$4)`,
		s.Plan.ID, ordinal, objectKey(object), object.SHA256)
}

func (s *Session) RecordCreate(ctx context.Context, object Object, live *unstructured.Unstructured) error {
	if live == nil || live.GetUID() == "" || live.GetResourceVersion() == "" ||
		live.GetAPIVersion() != object.APIVersion || live.GetKind() != object.Kind ||
		live.GetNamespace() != object.Namespace || live.GetName() != object.Name {
		return ErrRefused
	}
	// Preserve an already returned native response on caller disconnect.
	// This write can only append to a retained intent. The request's canceled
	// transaction still prevents any more effects or a completion.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	result, err := s.db.ExecContext(ctx, `INSERT INTO janua_staging_inert_creates(operation_id,object_key,uid,resource_version,observed_sha256)
		SELECT operation_id,object_key,$3,$4,$5 FROM janua_staging_inert_attempts
		WHERE operation_id=$1 AND object_key=$2 AND desired_sha256=$6`,
		s.Plan.ID, objectKey(object), string(live.GetUID()), live.GetResourceVersion(), ObjectDigest(live), object.SHA256)
	if err != nil {
		return ErrUnknown
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return ErrUnknown
	}
	return nil
}

func (s *Session) RecordObject(ctx context.Context, object Object, live *unstructured.Unstructured) error {
	if !ProjectionMatches(object, live) {
		return ErrRefused
	}
	raw, err := json.Marshal(live.Object)
	if err != nil {
		return ErrRefused
	}
	result, err := s.tx.ExecContext(ctx, `INSERT INTO janua_staging_inert_objects(operation_id,object_key,uid,object_sha256,payload)
		SELECT c.operation_id,c.object_key,c.uid,c.observed_sha256,$5::jsonb
		FROM janua_staging_inert_creates c JOIN janua_staging_inert_attempts a USING (operation_id,object_key)
		WHERE c.operation_id=$1 AND c.object_key=$2 AND c.uid=$3 AND c.observed_sha256=$4 AND a.desired_sha256=$6`,
		s.Plan.ID, objectKey(object), string(live.GetUID()), ObjectDigest(live), raw, object.SHA256)
	if err != nil {
		return ErrUnknown
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return ErrRefused
	}
	return nil
}

func (s *Session) Complete(ctx context.Context, a Authority) error {
	if ValidateAuthorityShape(a) != nil || a.ID != s.Plan.ID || a.PlanSHA256 != s.Plan.SHA256 ||
		a.ProjectID != s.Plan.ProjectID || a.EnvironmentID != s.Plan.EnvironmentID ||
		a.RepositoryRegistrationID != s.Plan.RepositoryRegistrationID || a.HeldIntentID != s.Plan.HeldIntentID ||
		a.HeldServiceID != s.Plan.HeldServiceID || a.NamespaceUID != s.Plan.NamespaceUID ||
		a.SourceRevision != s.Plan.SourceRevision || a.SourceSHA256 != s.Plan.SourceSHA256 {
		return ErrRefused
	}
	expected := AuthorityObjectUIDs(a)
	rows, err := s.tx.QueryContext(ctx, `SELECT object_key,uid FROM janua_staging_inert_objects WHERE operation_id=$1`, s.Plan.ID)
	if err != nil {
		return ErrRefused
	}
	for rows.Next() {
		var key, uid string
		if rows.Scan(&key, &uid) != nil || expected[key] != uid {
			_ = rows.Close()
			return ErrRefused
		}
		delete(expected, key)
	}
	failed := rows.Err() != nil || len(expected) != 0
	_ = rows.Close()
	if failed {
		return ErrRefused
	}
	raw, _ := json.Marshal(a)
	_, err = s.tx.ExecContext(ctx, `INSERT INTO janua_staging_inert_authorities(id,held_service_id,project_id,environment_id,repository_registration_id,payload) VALUES($1,$2,$3,$4,$5,$6)`, a.ID, a.HeldServiceID, a.ProjectID, a.EnvironmentID, a.RepositoryRegistrationID, raw)
	if err != nil {
		return ErrRefused
	}
	if s.tx.Commit() != nil {
		return ErrUnknown
	}
	return nil
}

func AuthorityObjectUIDs(a Authority) map[string]string {
	return map[string]string{
		"AppProject:argocd/" + Application:                 a.AppProjectUID,
		"Application:argocd/" + Application:                a.ApplicationUID,
		"Deployment:" + Namespace + "/" + Deployment:       a.DeploymentUID,
		"Service:" + Namespace + "/" + Deployment:          a.APIServiceUID,
		"Deployment:" + Namespace + "/janua-staging-redis": a.RedisDeploymentUID,
		"Service:" + Namespace + "/janua-staging-redis":    a.RedisServiceUID,
	}
}

func (s Store) Read(ctx context.Context, id uuid.UUID) (Plan, Authority, error) {
	var p, a []byte
	if s.DB.QueryRowContext(ctx, `SELECT o.payload,a.payload FROM janua_staging_inert_operations o JOIN janua_staging_inert_authorities a ON a.id=o.id WHERE o.id=$1`, id).Scan(&p, &a) != nil {
		return Plan{}, Authority{}, ErrRefused
	}
	plan, err := DecodePlan(p)
	var authority Authority
	decoder := json.NewDecoder(bytes.NewReader(a))
	decoder.DisallowUnknownFields()
	if err != nil || len(a) > 8192 || decoder.Decode(&authority) != nil || decoder.Decode(new(any)) != io.EOF || ValidateAuthorityShape(authority) != nil || authority.PlanSHA256 != plan.SHA256 || authority.ID != id ||
		authority.ProjectID != plan.ProjectID || authority.EnvironmentID != plan.EnvironmentID ||
		authority.RepositoryRegistrationID != plan.RepositoryRegistrationID || authority.HeldIntentID != plan.HeldIntentID ||
		authority.HeldServiceID != plan.HeldServiceID || authority.NamespaceUID != plan.NamespaceUID ||
		authority.SourceRevision != plan.SourceRevision || authority.SourceSHA256 != plan.SourceSHA256 {
		return Plan{}, Authority{}, ErrRefused
	}
	return plan, authority, nil
}
