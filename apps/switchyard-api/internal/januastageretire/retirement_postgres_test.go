//go:build janua_retirement_lab

package januastageretire

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/stagingintents"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The lab never takes a connection string. A fresh child process listens
// ONLY on a socket inside the temporary, user-private directory. Refuse a
// different data directory before creating even the fixture tables.
func labPostgres(t *testing.T) *sql.DB {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "enclii-lab-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	dir, err = filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	data := filepath.Join(dir, "data")
	env := []string{"LANG=C", "HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	initdb := exec.CommandContext(t.Context(), "initdb", "-D", data, "--encoding=UTF8", "--locale=C", "--no-sync", "-U", "fixture", "--auth-local=trust", "--auth-host=reject")
	initdb.Env = env
	output, err := initdb.CombinedOutput()
	require.NoError(t, err, "%s", output)
	server := exec.Command("postgres", "-D", data, "-h", "", "-k", dir, "-p", "5432", "-c", "unix_socket_permissions=0700")
	server.Env = env
	require.NoError(t, server.Start())
	stopped := make(chan error, 1)
	go func() { stopped <- server.Wait() }()
	t.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt)
		select {
		case err := <-stopped:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			_ = server.Process.Kill()
			<-stopped
			t.Error("disposable server did not exit cleanly")
		}
	})
	db, err := sql.Open("postgres", "host="+dir+" port=5432 user=fixture dbname=postgres sslmode=disable connect_timeout=2")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.Eventually(t, func() bool { return db.PingContext(t.Context()) == nil }, 15*time.Second, 100*time.Millisecond)
	var local bool
	require.NoError(t, db.QueryRow("SELECT inet_server_addr() IS NULL AND current_setting('data_directory')=$1 AND current_setting('listen_addresses')=''", data).Scan(&local))
	require.True(t, local)
	_, err = db.Exec(`CREATE TABLE projects(id uuid PRIMARY KEY,slug text);
 CREATE TABLE environments(id uuid PRIMARY KEY,project_id uuid,name text,kube_namespace text);
 CREATE TABLE onboarding_registrations(id uuid PRIMARY KEY,project_id uuid,repo_full_name text,onboard_status text);
 CREATE TABLE users(id uuid PRIMARY KEY,is_platform_admin boolean,active boolean);
 CREATE TABLE services(id uuid PRIMARY KEY,name text,k8s_namespace text);`)
	require.NoError(t, err)
	for _, file := range []string{"../db/migrations/045_janua_staging_preregistration.up.sql", "../db/migrations/049_janua_staging_inert_materialization.up.sql", "../db/migrations/053_janua_inert_create_history.up.sql", "testdata/retirement_journal.sql"} {
		body, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), string(body))
		require.NoError(t, err)
	}
	return db
}

const labReason = "synthetic held operation"

// Start with the real preregistration and immutable operation, without a
// materialization start, first-response history or completion receipt.
func labSeed(t *testing.T, db *sql.DB, d *drillFixture) *labJournal {
	t.Helper()
	ctx := t.Context()
	p := d.plan
	for _, row := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO projects VALUES($1,'janua')`, []any{p.ProjectID}},
		{`INSERT INTO environments VALUES($1,$2,'staging','janua-staging')`, []any{p.EnvironmentID, p.ProjectID}},
		{`INSERT INTO onboarding_registrations VALUES($1,$2,'madfam-org/janua','completed')`, []any{p.RepositoryRegistrationID, p.ProjectID}},
		{`INSERT INTO users VALUES($1,true,true)`, []any{d.actor}},
	} {
		_, err := db.ExecContext(ctx, row.query, row.args...)
		require.NoError(t, err)
	}
	intents := stagingintents.Store{DB: db, ProjectID: p.ProjectID}
	intent, err := intents.Plan(ctx, d.actor, p.HeldIntentID)
	require.NoError(t, err)
	_, err = intents.Record(ctx, d.actor, p.HeldIntentID, intent.PlanSHA256, "synthetic held intent")
	require.NoError(t, err)
	store := januastage.Store{DB: db}
	require.NoError(t, store.Prepare(ctx, d.actor, labReason, p.SHA256, p))
	load := func() Input {
		in := d.in
		in.Now = time.Now().UTC()
		in.Operation, err = store.LoadOperation(ctx, p.ID, d.actor, p.ProjectID)
		require.NoError(t, err)
		return in
	}
	d.flow.evidence = load
	d.in = load()
	d.approval.Preview = Preflight(ctx, d.in, d.flow.reader)
	require.True(t, d.approval.Preview.Ready)
	j := &labJournal{db: db, plan: p, mirror: d.journal}
	d.flow.record = j
	return j
}

type labJournal struct {
	db     *sql.DB
	plan   januastage.Plan
	locked *sql.Tx
	mirror *fixtureJournal
	seq    int
}

// Lock the same project as the materializer. Lock the operator, environment,
// intent and registration FOR SHARE. The separate receipt connection needs
// FK key-share locks on the original operation, which is already immutable.
func (j *labJournal) begin(ctx context.Context, r drillReview) (func(), error) {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	closeSession := func() { _ = tx.Rollback() }
	refuse := func() (func(), error) { closeSession(); return nil, errDrillHold }
	var ok bool
	if j.plan.ID != r.Preview.OperationID || j.plan.ProjectID != r.Project ||
		tx.QueryRowContext(ctx, `SELECT true FROM projects WHERE id=$1 AND slug='janua' FOR UPDATE NOWAIT`, r.Project).Scan(&ok) != nil || !ok {
		return refuse()
	}
	if tx.QueryRowContext(ctx, `SELECT true FROM janua_staging_inert_operations o
      JOIN users u ON u.id=o.actor_id AND u.active AND u.is_platform_admin
      JOIN janua_staging_preregistration_intents i ON i.id=o.held_intent_id AND i.project_id=o.project_id
      JOIN environments e ON e.id=i.environment_id AND e.id=o.environment_id AND e.project_id=o.project_id
      JOIN onboarding_registrations r ON r.id=i.repository_registration_id AND r.id=o.repository_registration_id AND r.project_id=o.project_id
      WHERE o.id=$1 AND o.project_id=$2 AND o.actor_id=$3 AND o.plan_sha256=$4
        AND e.name='staging' AND e.kube_namespace='janua-staging'
        AND r.repo_full_name='madfam-org/janua' AND r.onboard_status='completed'
        AND NOT EXISTS(SELECT 1 FROM services WHERE id=o.held_service_id OR name IN ('janua-api-staging','janua-staging-redis') OR k8s_namespace='janua-staging')
        AND NOT EXISTS(SELECT 1 FROM janua_staging_inert_starts WHERE operation_id=o.id)
        AND NOT EXISTS(SELECT 1 FROM janua_staging_inert_authorities WHERE id=o.id)
      FOR SHARE OF u,i,e,r NOWAIT`, j.plan.ID, r.Project, r.Actor, j.plan.SHA256).Scan(&ok) != nil || !ok {
		return refuse()
	}
	if _, err := j.db.ExecContext(ctx, `INSERT INTO drill_reviews VALUES($1,$2,$3,$4,$5,$6,$7)`,
		j.plan.ID, r.Actor, r.Preview.Fingerprint, r.Reason, r.Preview.ObservedAt, r.Preview.ExpiresAt, r.OrphanEffects); err != nil {
		return refuse()
	}
	j.locked = tx
	return closeSession, nil
}

func (j *labJournal) append(ctx context.Context, e drillEntry) error {
	var ok bool
	if j.locked == nil || j.locked.QueryRowContext(ctx, "SELECT true").Scan(&ok) != nil || !ok {
		return errDrillHold
	}
	key := ""
	if e.Event != "retired_held" {
		key = objectKey(e.Target.Resource, e.Target.Namespace, e.Target.Name)
	}
	_, err := j.db.ExecContext(ctx, `INSERT INTO drill_receipts(operation_id,seq,event,object_key,uid,resource_version)
     VALUES($1,$2,$3,$4,$5,$6)`, j.plan.ID, j.seq+1, e.Event, key, e.Target.UID, e.Target.Version)
	if err != nil {
		return err
	}
	j.seq++
	return j.mirror.append(ctx, e)
}

// Check the persisted log from an independent connection after releasing
// the lock. No old claim can become a fresh start, even on partial failure.
func (j *labJournal) verify(t *testing.T, d *drillFixture, terminal bool) {
	t.Helper()
	rows, err := j.db.Query("SELECT event,uid,resource_version FROM drill_receipts WHERE operation_id=$1 ORDER BY seq", j.plan.ID)
	require.NoError(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var event, uid, version string
		require.NoError(t, rows.Scan(&event, &uid, &version))
		require.Less(t, n, len(j.mirror.events))
		e := j.mirror.events[n]
		require.Equal(t, []string{e.Event, string(e.Target.UID), e.Target.Version}, []string{event, uid, version})
		n++
	}
	require.NoError(t, rows.Err())
	require.Equal(t, len(j.mirror.events), n)
	require.Positive(t, n)
	require.Equal(t, terminal, j.mirror.events[n-1].Event == "retired_held")
	store := januastage.Store{DB: j.db}
	_, err = store.Begin(t.Context(), d.actor, labReason, j.plan.ID)
	require.Error(t, err)
	op, err := store.LoadOperation(t.Context(), j.plan.ID, d.actor, j.plan.ProjectID)
	require.NoError(t, err)
	require.Equal(t, "prepared", op.JournalState)
	for _, target := range j.plan.Objects {
		require.False(t, op.ReceiptRecorded(target))
	}
	require.Error(t, d.flow.run(t.Context(), d.approval))
}

func TestRetirementPostgres(t *testing.T) {
	db := labPostgres(t)
	ctx := t.Context()
	d := newDrill(t)
	j := labSeed(t, db, d)
	d.flow.remove = func(ctx context.Context, target drillTarget, opts metav1.DeleteOptions) error {
		if len(d.requests) == 0 {
			other := &labJournal{db: db, plan: d.plan}
			_, err := other.begin(ctx, d.approval)
			require.Error(t, err)
			_, err = db.Exec(`INSERT INTO drill_receipts(operation_id,seq,event,object_key,uid,resource_version) VALUES($1,2,'retired_held','','','')`, d.plan.ID)
			require.Error(t, err)
			contender, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			_, err = (januastage.Store{DB: db}).Begin(contender, d.actor, labReason, d.plan.ID)
			require.Error(t, err)
			require.ErrorIs(t, contender.Err(), context.DeadlineExceeded)
		}
		return d.remove(ctx, target, opts)
	}
	require.NoError(t, d.flow.run(ctx, d.approval))
	j.verify(t, d, true)
	require.Equal(t, 39, j.seq)
	for _, statement := range []string{"UPDATE drill_receipts SET uid='replacement'", "DELETE FROM drill_receipts", "TRUNCATE drill_receipts", "UPDATE drill_reviews SET reason='edited'", "DELETE FROM drill_reviews", "TRUNCATE drill_reviews CASCADE"} {
		_, err := db.Exec(statement)
		require.ErrorContains(t, err, "immutable")
	}
}

func TestRetirementPostgresInterrupted(t *testing.T) {
	db := labPostgres(t)
	ctx := t.Context()
	d := newDrill(t)
	j := labSeed(t, db, d)
	wrong := d.approval
	wrong.Actor = uuid.New()
	require.Error(t, d.flow.run(ctx, wrong))
	_, err := db.Exec("UPDATE users SET active=false")
	require.NoError(t, err)
	require.Error(t, d.flow.run(ctx, d.approval))
	_, err = db.Exec("UPDATE users SET active=true")
	require.NoError(t, err)
	require.Empty(t, d.requests)
	d.flow.remove = func(ctx context.Context, target drillTarget, opts metav1.DeleteOptions) error {
		if err := d.remove(ctx, target, opts); err != nil {
			return err
		}
		if len(d.requests) == 3 {
			// Lose the outer transaction after the server accepted the child
			// request. Its durable intent must survive. No ack may be invented.
			return j.locked.Rollback()
		}
		return nil
	}
	require.Error(t, d.flow.run(ctx, d.approval))
	require.Len(t, d.requests, 3)
	j.verify(t, d, false)
	require.Equal(t, "intent", j.mirror.events[j.seq-1].Event)
}
