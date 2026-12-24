//go:build workload_target_postgres

package workloadtargets

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/checks"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/stagingintents"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Real SQL, synthetic source/native objects only. No Kubernetes API is called.
// This is included by the required native PG18/TLS proof's TestNativeTarget filter.
func nativeJanuaInertPlanFixture(t *testing.T, legacy bool) (*sql.DB, januastage.Plan, uuid.UUID) {
	t.Helper()
	owner := nativeConnection(t, "ENCLII_TARGET_OWNER_PROOF_URL", "binding_owner")
	ctx := context.Background()
	schemaName := "inert_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err := owner.ExecContext(ctx, "CREATE SCHEMA "+schemaName)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = owner.ExecContext(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE") })
	u, err := url.Parse(os.Getenv("ENCLII_TARGET_OWNER_PROOF_URL"))
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	database, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.ExecContext(ctx, `CREATE TABLE projects(id uuid PRIMARY KEY,slug text);
CREATE TABLE environments(id uuid PRIMARY KEY,project_id uuid,name text,kube_namespace text);
CREATE TABLE onboarding_registrations(id uuid PRIMARY KEY,project_id uuid,repo_full_name text,onboard_status text);
CREATE TABLE users(id uuid PRIMARY KEY,is_platform_admin boolean,active boolean);
CREATE TABLE services(id uuid PRIMARY KEY,name text,k8s_namespace text);`)
	require.NoError(t, err)
	for _, file := range []string{"045_janua_staging_preregistration.up.sql", "049_janua_staging_inert_materialization.up.sql", "053_janua_inert_create_history.up.sql"} {
		body, err := os.ReadFile("../db/migrations/" + file)
		require.NoError(t, err)
		_, err = database.ExecContext(ctx, string(body))
		require.NoError(t, err)
	}
	project, environment, registration, actor, intentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, row := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO projects VALUES($1,'janua')`, []any{project}},
		{`INSERT INTO environments VALUES($1,$2,'staging','janua-staging')`, []any{environment, project}},
		{`INSERT INTO onboarding_registrations VALUES($1,$2,'madfam-org/janua','completed')`, []any{registration, project}},
		{`INSERT INTO users VALUES($1,true,true)`, []any{actor}},
	} {
		_, err = database.ExecContext(ctx, row.sql, row.args...)
		require.NoError(t, err)
	}
	intentStore := stagingintents.Store{DB: database, ProjectID: project}
	intent, err := intentStore.Plan(ctx, actor, intentID)
	require.NoError(t, err)
	intent, err = intentStore.Record(ctx, actor, intentID, intent.PlanSHA256, "synthetic held intent")
	require.NoError(t, err)
	var files []checks.ManifestFile
	for _, name := range []string{"api.yaml", "service.yaml", "secrets.yaml", "redis.yaml", "kustomization.yaml"} {
		body, err := os.ReadFile("../januastage/testdata/v1/" + name)
		require.NoError(t, err)
		files = append(files, checks.ManifestFile{Path: name, Content: string(body)})
	}
	plan, err := januastage.BuildPlan(uuid.New(), intent, strings.Repeat("a", 40), "namespace-fixture", "baseline-fixture", files)
	require.NoError(t, err)
	const reason = "synthetic inert objects"
	if legacy {
		raw, err := json.Marshal(plan)
		require.NoError(t, err)
		_, err = database.ExecContext(ctx, `INSERT INTO janua_staging_inert_operations(id,held_intent_id,project_id,environment_id,repository_registration_id,actor_id,held_service_id,profile,plan_sha256,request_sha256,reason,payload)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, plan.ID, plan.HeldIntentID, plan.ProjectID, plan.EnvironmentID, plan.RepositoryRegistrationID, actor, plan.HeldServiceID, plan.Profile, plan.SHA256,
			januastage.Digest([]string{actor.String(), reason, plan.SHA256}), reason, raw)
		require.NoError(t, err)
	} else {
		store := januastage.Store{DB: database}
		require.NoError(t, store.Prepare(ctx, actor, reason, plan.SHA256, plan))
		require.ErrorIs(t, store.Prepare(ctx, actor, reason, plan.SHA256, plan), januastage.ErrRefused)
	}
	return database, plan, actor
}

func TestNativeTargetJanuaInertFirstReceiptSurvivesRollback(t *testing.T) {
	database, plan, actor := nativeJanuaInertPlanFixture(t, false)
	ctx := t.Context()
	store := januastage.Store{DB: database}
	first := plan.Objects[0]
	session, err := store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
	require.NoError(t, err)
	defer session.Close()
	contender, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = store.Begin(contender, actor, "synthetic inert objects", plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	prior := first.Body.DeepCopy()
	prior.SetUID("original-synthetic-native-uid")
	prior.SetResourceVersion("101")
	require.ErrorIs(t, session.RecordObject(ctx, first, prior), januastage.ErrRefused)
	require.NoError(t, session.RecordIntent(ctx, 0, first))
	require.NoError(t, session.RecordCreate(ctx, first, prior))
	require.NoError(t, session.RecordObject(ctx, first, prior))
	require.NoError(t, session.RecordIntent(ctx, 1, plan.Objects[1]))
	session.Close()

	_, err = store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	_, _, err = store.Read(ctx, plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	var uid, resourceVersion, digest string
	require.NoError(t, database.QueryRowContext(ctx, `SELECT uid,resource_version,observed_sha256 FROM janua_staging_inert_creates WHERE operation_id=$1`, plan.ID).Scan(&uid, &resourceVersion, &digest))
	require.Equal(t, string(prior.GetUID()), uid)
	require.Equal(t, prior.GetResourceVersion(), resourceVersion)
	require.Equal(t, januastage.ObjectDigest(prior), digest)

	replacement := prior.DeepCopy()
	replacement.SetUID("replacement-synthetic-native-uid")
	diagnostic, err := store.InspectOperation(ctx, plan.ID, actor, plan.ProjectID, func(_ context.Context, object januastage.Object) (*unstructured.Unstructured, error) {
		if object.Kind == first.Kind {
			return replacement, nil
		}
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, "prepared", diagnostic.JournalState)
	require.Equal(t, "acknowledged", diagnostic.Objects[0].CreateHistory)
	require.Equal(t, "unretained_match", diagnostic.Objects[0].Observation)
	require.Equal(t, "intent_recorded", diagnostic.Objects[1].CreateHistory)
	require.False(t, diagnostic.Objects[0].ReceiptRecorded)
	_, err = database.ExecContext(ctx, `DELETE FROM janua_staging_inert_creates WHERE operation_id=$1`, plan.ID)
	nativeState(t, err, "P0001")
}

func TestNativeTargetJanuaInertAcknowledgementSurvivesDisconnect(t *testing.T) {
	database, plan, actor := nativeJanuaInertPlanFixture(t, false)
	store := januastage.Store{DB: database}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session, err := store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
	require.NoError(t, err)
	defer session.Close()

	first := plan.Objects[0]
	live := first.Body.DeepCopy()
	live.SetUID("acknowledged-before-disconnect")
	live.SetResourceVersion("101")
	require.NoError(t, session.RecordIntent(ctx, 0, first))
	cancel()

	wrong := first
	wrong.SHA256 = strings.Repeat("f", 64)
	require.ErrorIs(t, session.RecordCreate(ctx, wrong, live), januastage.ErrUnknown)
	require.NoError(t, session.RecordCreate(ctx, first, live))
	require.Error(t, session.RecordObject(ctx, first, live))
	_, _, err = store.Read(t.Context(), plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	_, err = store.Begin(t.Context(), actor, "synthetic inert objects", plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	var uid string
	require.NoError(t, database.QueryRowContext(t.Context(), `SELECT uid FROM janua_staging_inert_creates WHERE operation_id=$1`, plan.ID).Scan(&uid))
	require.Equal(t, string(live.GetUID()), uid)
}

func TestNativeTargetJanuaInertLegacyClaimIsInspectOnly(t *testing.T) {
	database, plan, actor := nativeJanuaInertPlanFixture(t, true)
	ctx := t.Context()
	store := januastage.Store{DB: database}
	require.ErrorIs(t, store.Prepare(ctx, actor, "synthetic inert objects", plan.SHA256, plan), januastage.ErrRefused)
	_, err := store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
	require.ErrorIs(t, err, januastage.ErrRefused)
	diagnostic, err := store.InspectOperation(ctx, plan.ID, actor, plan.ProjectID, nil)
	require.NoError(t, err)
	require.Equal(t, "prepared", diagnostic.JournalState)
	for _, object := range diagnostic.Objects {
		require.Empty(t, object.CreateHistory)
		require.False(t, object.ReceiptRecorded)
	}
	var starts int
	require.NoError(t, database.QueryRowContext(ctx, `SELECT count(*) FROM janua_staging_inert_starts`).Scan(&starts))
	require.Zero(t, starts)
}

func TestNativeTargetJanuaInertRefusesOwnershipReassignment(t *testing.T) {
	for _, table := range []string{"environments", "onboarding_registrations"} {
		t.Run(table, func(t *testing.T) {
			database, plan, actor := nativeJanuaInertPlanFixture(t, false)
			ctx := context.Background()
			_, err := database.ExecContext(ctx, "UPDATE "+table+" SET project_id=$1", uuid.New())
			require.NoError(t, err)
			store := januastage.Store{DB: database}
			require.ErrorIs(t, store.Prepare(ctx, actor, "synthetic inert objects", plan.SHA256, plan), januastage.ErrRefused)
			_, err = store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
			require.ErrorIs(t, err, januastage.ErrRefused)
		})
	}
}

func nativeJanuaInertAuthorityFixture(t *testing.T) (*sql.DB, januastage.Authority, uuid.UUID) {
	t.Helper()
	database, plan, actor := nativeJanuaInertPlanFixture(t, false)
	ctx := context.Background()
	store := januastage.Store{DB: database}
	session, err := store.Begin(ctx, actor, "synthetic inert objects", plan.ID)
	require.NoError(t, err)
	defer session.Close()
	uids := map[string]string{}
	for ordinal, object := range plan.Objects {
		live := object.Body.DeepCopy()
		uid := uuid.NewString()
		live.SetUID(types.UID(uid))
		live.SetResourceVersion("100")
		require.NoError(t, session.RecordIntent(ctx, ordinal, object))
		require.NoError(t, session.RecordCreate(ctx, object, live))
		uids[object.Kind+"/"+object.Name] = uid
		require.NoError(t, session.RecordObject(ctx, object, live))
	}
	authority := januastage.Authority{ID: plan.ID, ProjectID: plan.ProjectID, EnvironmentID: plan.EnvironmentID,
		RepositoryRegistrationID: plan.RepositoryRegistrationID, HeldIntentID: plan.HeldIntentID, HeldServiceID: plan.HeldServiceID,
		Profile: januastage.Profile, NamespaceUID: plan.NamespaceUID,
		DeploymentUID: uids["Deployment/janua-api-staging"], APIServiceUID: uids["Service/janua-api-staging"],
		RedisDeploymentUID: uids["Deployment/janua-staging-redis"], RedisServiceUID: uids["Service/janua-staging-redis"],
		ApplicationUID: uids["Application/janua-staging"], AppProjectUID: uids["AppProject/janua-staging"],
		SourceRevision: plan.SourceRevision, SourceSHA256: plan.SourceSHA256, PlanSHA256: plan.SHA256,
		ActivationHeld: true, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	require.NoError(t, session.Complete(ctx, authority))
	_, retained, err := store.Read(ctx, plan.ID)
	require.NoError(t, err)
	require.Equal(t, authority, retained)
	return database, authority, actor
}

func TestNativeTargetJanuaInertJournalRetainsHistoryOutsideServices(t *testing.T) {
	database, authority, _ := nativeJanuaInertAuthorityFixture(t)
	ctx := context.Background()
	var active int
	require.NoError(t, database.QueryRowContext(ctx, `SELECT count(*) FROM services`).Scan(&active))
	require.Zero(t, active)
	_, err := database.ExecContext(ctx, `UPDATE janua_staging_inert_operations SET reason='rewrite' WHERE id=$1`, authority.ID)
	nativeState(t, err, "P0001")
	_, err = database.ExecContext(ctx, `TRUNCATE janua_staging_inert_operations CASCADE`)
	nativeState(t, err, "P0001")
	down, err := os.ReadFile("../db/migrations/049_janua_staging_inert_materialization.down.sql")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, string(down))
	nativeState(t, err, "P0001")
	require.NoError(t, database.QueryRowContext(ctx, `SELECT count(*) FROM janua_staging_inert_operations`).Scan(&active))
	require.Equal(t, 1, active)
}
