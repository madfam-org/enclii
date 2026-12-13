package januastage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktypes "k8s.io/apimachinery/pkg/types"
)

func TestInspectInertOperationShowsPartialEffectsWithoutReceipts(t *testing.T) {
	plan, actor, store, mock := inertDiagnosticFixture(t)
	payload, err := json.Marshal(plan)
	require.NoError(t, err)
	mock.ExpectQuery(`SELECT o.payload, .*WHERE o.id=\$1 AND o.actor_id=\$2 AND o.project_id=\$3`).WithArgs(plan.ID, actor, plan.ProjectID).
		WillReturnRows(sqlmock.NewRows([]string{"payload", "completion", "objects", "history"}).AddRow(payload, false, []byte(`{}`), []byte(`{"AppProject:argocd/janua-staging":"acknowledged","Application:argocd/janua-staging":"intent_recorded"}`)))
	var seen []string
	diagnostic, err := store.InspectOperation(t.Context(), plan.ID, actor, plan.ProjectID, func(_ context.Context, object Object) (*unstructured.Unstructured, error) {
		seen = append(seen, object.Kind)
		u := object.Body.DeepCopy()
		u.SetUID("unretained-fixture-uid")
		switch len(seen) {
		case 1:
			return u, nil
		case 2:
			u.SetLabels(map[string]string{"enclii.dev/managed-by": "unrelated-fixture"})
			return u, nil
		case 3:
			return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "deployments"}, object.Name, errors.New("private-diagnostic-fixture"))
		default:
			return nil, apierrors.NewNotFound(schema.GroupResource{Resource: object.Kind}, object.Name)
		}
	})
	require.NoError(t, err)
	require.Equal(t, []string{"AppProject", "Application", "Deployment", "Deployment", "Service", "Service"}, seen)
	require.Equal(t, "prepared", diagnostic.JournalState)
	require.Equal(t, []InertObjectDiagnostic{
		{Kind: "AppProject", Namespace: "argocd", Name: Application, Observation: "unretained_match", CreateHistory: "acknowledged"},
		{Kind: "Application", Namespace: "argocd", Name: Application, Observation: "unretained_mismatch", CreateHistory: "intent_recorded"},
		{Kind: "Deployment", Namespace: Namespace, Name: Deployment, Observation: "unreadable"},
		{Kind: "Deployment", Namespace: Namespace, Name: "janua-staging-redis", Observation: "absent"},
		{Kind: "Service", Namespace: Namespace, Name: Deployment, Observation: "absent"},
		{Kind: "Service", Namespace: Namespace, Name: "janua-staging-redis", Observation: "absent"},
	}, diagnostic.Objects)
	encoded, err := json.Marshal(diagnostic)
	require.NoError(t, err)
	for _, forbidden := range []string{"unretained-fixture-uid", "private-diagnostic-fixture", plan.SourceRevision, plan.SHA256, `"spec"`, `"authority"`} {
		require.NotContains(t, string(encoded), forbidden)
	}
}

func TestInspectInertOperationDistinguishesHistoryFromPresentNativeObjects(t *testing.T) {
	plan, actor, store, mock := inertDiagnosticFixture(t)
	payload, err := json.Marshal(plan)
	require.NoError(t, err)
	live := map[string]*unstructured.Unstructured{}
	records := map[string]inertRecordedObject{}
	for _, object := range plan.Objects {
		key := object.Kind + ":" + object.Namespace + "/" + object.Name
		u := object.Body.DeepCopy()
		u.SetUID(ktypes.UID(uuid.NewString()))
		live[key] = u
		records[key] = inertRecordedObject{UID: string(u.GetUID()), Digest: ObjectDigest(u)}
	}
	nativeChanged := live["Application:argocd/"+Application]
	nativeChanged.SetUID("substituted-fixture-uid")
	delete(live, "Service:"+Namespace+"/"+Deployment)
	recordPayload, err := json.Marshal(records)
	require.NoError(t, err)
	for _, readNative := range []bool{true, false} {
		mock.ExpectQuery(`SELECT o.payload`).WithArgs(plan.ID, actor, plan.ProjectID).
			WillReturnRows(sqlmock.NewRows([]string{"payload", "completion", "objects", "history"}).AddRow(payload, true, recordPayload, []byte(`{}`)))
		var get func(context.Context, Object) (*unstructured.Unstructured, error)
		if readNative {
			get = func(_ context.Context, object Object) (*unstructured.Unstructured, error) {
				key := object.Kind + ":" + object.Namespace + "/" + object.Name
				if u := live[key]; u != nil {
					return u, nil
				}
				return nil, apierrors.NewNotFound(schema.GroupResource{Resource: object.Kind}, object.Name)
			}
		}
		diagnostic, err := store.InspectOperation(t.Context(), plan.ID, actor, plan.ProjectID, get)
		require.NoError(t, err)
		require.Equal(t, "confirmed", diagnostic.JournalState)
		for i, row := range diagnostic.Objects {
			require.True(t, row.ReceiptRecorded)
			if readNative {
				require.Equal(t, []string{"retained_match", "retained_mismatch", "retained_match", "retained_match", "absent", "retained_match"}[i], row.Observation)
			} else {
				require.Equal(t, "unreadable", row.Observation)
			}
		}
	}
}

func TestInspectInertOperationRefusesMissingOrInconsistentJournal(t *testing.T) {
	plan, actor, store, mock := inertDiagnosticFixture(t)
	payload, err := json.Marshal(plan)
	require.NoError(t, err)
	for _, scenario := range []struct {
		name     string
		found    bool
		complete bool
		payload  []byte
		records  []byte
		wantErr  error
	}{
		{"missing or another actor's operation", false, false, nil, nil, sql.ErrNoRows},
		{"invalid plan", true, false, []byte(`{"profile":"unknown"}`), []byte(`{}`), ErrRefused},
		{"completion missing object rows", true, true, payload, []byte(`{}`), ErrRefused},
		{"inconsistent partial rows", true, false, payload, []byte(`{"AppProject:argocd/janua-staging":{"uid":"fixture"}}`), ErrRefused},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			rows := sqlmock.NewRows([]string{"payload", "completion", "objects", "history"})
			if scenario.found {
				rows.AddRow(scenario.payload, scenario.complete, scenario.records, []byte(`{}`))
			}
			mock.ExpectQuery(`SELECT o.payload`).WithArgs(plan.ID, actor, plan.ProjectID).WillReturnRows(rows)
			diagnostic, err := store.InspectOperation(t.Context(), plan.ID, actor, plan.ProjectID, func(context.Context, Object) (*unstructured.Unstructured, error) {
				t.Fatal("invalid history reached a native read")
				return nil, nil
			})
			require.Equal(t, InertOperationDiagnostic{}, diagnostic)
			require.ErrorIs(t, err, scenario.wantErr)
		})
	}
}

func inertDiagnosticFixture(t *testing.T) (Plan, uuid.UUID, Store, sqlmock.Sqlmock) {
	t.Helper()
	connection, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = connection.Close()
	})
	plan, err := BuildPlan(uuid.New(), intentFixture(), strings.Repeat("b", 40), "namespace-fixture", "baseline-fixture", sourceFixture(t))
	require.NoError(t, err)
	return plan, uuid.New(), Store{DB: connection}, mock
}
