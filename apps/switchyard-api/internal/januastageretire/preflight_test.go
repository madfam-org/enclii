package januastageretire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/checks"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktypes "k8s.io/apimachinery/pkg/types"
)

// fakeReader serves fixed objects and lists, records every call and can fail
// any one read.
type fakeReader struct {
	objects   map[string]*unstructured.Unstructured
	lists     map[schema.GroupVersionResource][]*unstructured.Unstructured
	getErr    map[string]error
	listErr   map[schema.GroupVersionResource]error
	continued map[schema.GroupVersionResource]bool
	calls     []string
}

func objectKey(resource schema.GroupVersionResource, namespace, name string) string {
	return resource.Resource + "/" + namespace + "/" + name
}

func (f *fakeReader) Get(_ context.Context, resource schema.GroupVersionResource, namespace, name string) (*unstructured.Unstructured, error) {
	key := objectKey(resource, namespace, name)
	f.calls = append(f.calls, "get "+key)
	if err := f.getErr[key]; err != nil {
		return nil, err
	}
	if object := f.objects[key]; object != nil {
		return object.DeepCopy(), nil
	}
	return nil, apierrors.NewNotFound(resource.GroupResource(), name)
}

func (f *fakeReader) List(_ context.Context, resource schema.GroupVersionResource, namespace string) (*unstructured.UnstructuredList, error) {
	f.calls = append(f.calls, "list "+resource.Resource+"/"+namespace)
	if err := f.listErr[resource]; err != nil {
		return nil, err
	}
	list := &unstructured.UnstructuredList{}
	for _, item := range f.lists[resource] {
		list.Items = append(list.Items, *item.DeepCopy())
	}
	if f.continued[resource] {
		list.SetContinue("fixture-continue")
	}
	return list, nil
}

type fixture struct {
	plan      januastage.Plan
	actor     uuid.UUID
	reader    *fakeReader
	namespace NamespaceEvidence
	admission AdmissionEvidence
	confirmed bool
}

var uidCounter int

func fixtureUID(prefix string) ktypes.UID {
	uidCounter++
	return ktypes.UID(fmt.Sprintf("fixture-uid-%s-%04d", prefix, uidCounter))
}

func (f *fixture) object(kind, name string) *unstructured.Unstructured {
	for _, coordinate := range Order() {
		if coordinate.Kind == kind && coordinate.Name == name {
			return f.reader.objects[objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)]
		}
	}
	panic("unknown coordinate")
}

func controller(apiVersion, kind, name string, uid ktypes.UID) []metav1.OwnerReference {
	yes := true
	return []metav1.OwnerReference{{APIVersion: apiVersion, Kind: kind, Name: name, UID: uid, Controller: &yes}}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	var files []checks.ManifestFile
	for _, name := range []string{"api.yaml", "service.yaml", "secrets.yaml", "redis.yaml", "kustomization.yaml"} {
		body, err := os.ReadFile("../januastage/testdata/v1/" + name)
		require.NoError(t, err)
		files = append(files, checks.ManifestFile{Path: name, Content: string(body)})
	}
	intent := types.NewJanuaStagingIntent()
	intent.ID, intent.ProjectID, intent.EnvironmentID, intent.RepositoryRegistrationID = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	intent.PlanSHA256, intent.Recorded, intent.RecordedAt = strings.Repeat("a", 64), new(bool), "2026-11-03T02:00:00Z"
	*intent.Recorded = true
	plan, err := januastage.BuildPlan(uuid.New(), intent, strings.Repeat("b", 40), "fixture-namespace-uid", "fixture-baseline-uid", files)
	require.NoError(t, err)
	f := &fixture{plan: plan, actor: uuid.New(), reader: &fakeReader{
		objects: map[string]*unstructured.Unstructured{}, lists: map[schema.GroupVersionResource][]*unstructured.Unstructured{},
		getErr: map[string]error{}, listErr: map[schema.GroupVersionResource]error{}, continued: map[schema.GroupVersionResource]bool{},
	}}
	for _, coordinate := range Order() {
		planned := plannedObject(plan, coordinate)
		live := planned.Body.DeepCopy()
		live.SetUID(fixtureUID(strings.ToLower(coordinate.Kind)))
		live.SetResourceVersion(fmt.Sprintf("rv-%d", uidCounter))
		f.reader.objects[objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)] = live
		switch coordinate.Kind {
		case "Application":
			// Shaped like the real held Application: eight declared resources
			// with sync Unknown and no health, no history, operation or policy.
			resources := []any{}
			for i := 0; i < 8; i++ {
				resources = append(resources, map[string]any{"kind": "Deployment", "name": fmt.Sprintf("declared-%d", i), "status": "Unknown"})
			}
			require.NoError(t, unstructured.SetNestedSlice(live.Object, resources, "status", "resources"))
			f.reader.lists[ApplicationsResource] = append(f.reader.lists[ApplicationsResource], live)
		case "Service":
			slice := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice", "addressType": "IPv4", "endpoints": []any{}}}
			slice.SetNamespace(januastage.Namespace)
			slice.SetName(coordinate.Name + "-slice")
			slice.SetUID(fixtureUID("slice"))
			slice.SetResourceVersion("rv-slice")
			slice.SetLabels(map[string]string{"kubernetes.io/service-name": coordinate.Name})
			slice.SetOwnerReferences(controller("v1", "Service", coordinate.Name, live.GetUID()))
			f.reader.lists[EndpointSlicesResource] = append(f.reader.lists[EndpointSlicesResource], slice)
		case "Deployment":
			require.NoError(t, unstructured.SetNestedMap(live.Object, map[string]any{"replicas": int64(0)}, "status"))
			set := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet",
				"spec": map[string]any{"replicas": int64(0), "selector": map[string]any{}}, "status": map[string]any{"replicas": int64(0)}}}
			set.SetNamespace(januastage.Namespace)
			set.SetName(coordinate.Name + "-rs")
			set.SetUID(fixtureUID("replicaset"))
			set.SetResourceVersion("rv-rs")
			set.SetOwnerReferences(controller("apps/v1", "Deployment", coordinate.Name, live.GetUID()))
			f.reader.lists[ReplicaSetsResource] = append(f.reader.lists[ReplicaSetsResource], set)
		}
	}
	f.namespace = NamespaceEvidence{Read: true, Owned: true, UID: plan.NamespaceUID, BaselineExact: true, BaselineUID: plan.BaselineUID, SignatureAdmissionLabel: true}
	f.admission = AdmissionEvidence{PolicyRead: true, PolicyUID: "fixture-uid-policy", PolicyGeneration: 1, BindingRead: true, BindingUID: "fixture-uid-binding", BindingGeneration: 1}
	return f
}

// load runs the real journal read against a fixture row.
func (f *fixture) load(t *testing.T) januastage.InertOperation {
	t.Helper()
	connection, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = connection.Close() }()
	payload, err := json.Marshal(f.plan)
	require.NoError(t, err)
	records := map[string]map[string]string{}
	if f.confirmed {
		for _, coordinate := range Order() {
			live := f.reader.objects[objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)]
			records[coordinate.Kind+":"+coordinate.Namespace+"/"+coordinate.Name] = map[string]string{"uid": string(live.GetUID()), "digest": januastage.ObjectDigest(live)}
		}
	}
	rawRecords, err := json.Marshal(records)
	require.NoError(t, err)
	mock.ExpectQuery(`SELECT o.payload, .*WHERE o.id=\$1 AND o.actor_id=\$2 AND o.project_id=\$3`).WithArgs(f.plan.ID, f.actor, f.plan.ProjectID).
		WillReturnRows(sqlmock.NewRows([]string{"payload", "completion", "objects", "history"}).AddRow(payload, f.confirmed, rawRecords, []byte(`{}`)))
	operation, err := januastage.Store{DB: connection}.LoadOperation(t.Context(), f.plan.ID, f.actor, f.plan.ProjectID)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	return operation
}

func (f *fixture) run(t *testing.T) Result {
	t.Helper()
	f.reader.calls = nil
	return Preflight(t.Context(), Input{Operation: f.load(t), Namespace: f.namespace, Admission: f.admission, Now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}, f.reader)
}

func TestPreflightAllReadyInFixedOrder(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		t.Run(fmt.Sprint("confirmed=", confirmed), func(t *testing.T) {
			f := newFixture(t)
			f.confirmed = confirmed
			result := f.run(t)
			for _, row := range result.Rows {
				require.Empty(t, row.Blockers, row.Kind+"/"+row.Name)
			}
			require.Empty(t, result.Guards.Blockers)
			require.True(t, result.Ready)
			require.False(t, result.RetirementAuthorized)
			require.False(t, result.DeleteCapability)
			require.Equal(t, Schema, result.Schema)
			require.Equal(t, f.plan.ID, result.OperationID)
			require.Equal(t, "2026-12-06T12:00:00Z", result.ObservedAt)
			require.Equal(t, "2026-12-06T12:10:00Z", result.ExpiresAt)
			require.Regexp(t, `^[a-f0-9]{64}$`, result.Fingerprint)
			want := []string{"Application/janua-staging", "Service/janua-api-staging", "Deployment/janua-api-staging", "Service/janua-staging-redis", "Deployment/janua-staging-redis", "AppProject/janua-staging"}
			observation := "unretained_match"
			if confirmed {
				observation = "retained_match"
				require.Equal(t, "confirmed", result.JournalState)
			} else {
				require.Equal(t, "prepared", result.JournalState)
			}
			for i, row := range result.Rows {
				require.Equal(t, i+1, row.Ordinal)
				require.Equal(t, want[i], row.Kind+"/"+row.Name)
				require.Equal(t, observation, row.Observation)
				require.True(t, row.Ready)
				require.False(t, *row.Deleting)
				require.Zero(t, *row.Finalizers)
			}
			require.Equal(t, 1, *result.Rows[1].Service.SlicesOwned)
			require.Equal(t, 1, *result.Rows[2].Deployment.ReplicaSetsOwned)
			require.Equal(t, 1, *result.Rows[5].AppProject.ApplicationsReferencing)
			require.True(t, *result.Rows[5].AppProject.OnlyHeldApplication)
			require.Equal(t, 0, *result.Guards.Pods)
			// Six named GETs in retirement order, then the fixed lists.
			require.Equal(t, []string{
				"get applications/argocd/janua-staging", "get services/janua-staging/janua-api-staging",
				"get deployments/janua-staging/janua-api-staging", "get services/janua-staging/janua-staging-redis",
				"get deployments/janua-staging/janua-staging-redis", "get appprojects/argocd/janua-staging",
				"list endpointslices/janua-staging", "list replicasets/janua-staging", "list pods/janua-staging",
				"list horizontalpodautoscalers/janua-staging", "list persistentvolumeclaims/janua-staging",
				"list jobs/janua-staging", "list cronjobs/janua-staging", "list statefulsets/janua-staging",
				"list daemonsets/janua-staging", "list applications/argocd",
			}, f.reader.calls)
		})
	}
}

func TestPreflightRealShapedHeldApplicationIsReady(t *testing.T) {
	f := newFixture(t)
	application := f.object("Application", januastage.Application)
	require.Len(t, application.GetLabels(), 3)
	for key := range application.GetLabels() {
		require.True(t, strings.HasPrefix(key, "enclii.dev/"))
	}
	result := f.run(t)
	row := result.Rows[0]
	require.True(t, row.Ready, row.Blockers)
	require.Equal(t, 8, *row.Application.DeclaredResources)
	require.Equal(t, 8, *row.Application.ResourcesSyncUnknown)
	require.Zero(t, *row.Application.ResourcesSynced)
	require.Zero(t, *row.Application.ResourcesWithHealth)
	require.Zero(t, *row.Application.HistoryEntries)
	require.False(t, row.Application.GitOpsParentPresent)

	unstructured.RemoveNestedField(application.Object, "status")
	result = f.run(t)
	require.True(t, result.Rows[0].Ready)
	require.Zero(t, *result.Rows[0].Application.DeclaredResources)
}

func newObject(apiVersion, kind, namespace, name, prefix string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind}}
	u.SetNamespace(namespace)
	u.SetName(name)
	u.SetUID(fixtureUID(prefix))
	u.SetResourceVersion("rv-" + prefix)
	return u
}

func TestPreflightEachBlocker(t *testing.T) {
	api, redis := januastage.Deployment, "janua-staging-redis"
	for _, tc := range []struct {
		name   string
		row    int // 0 = guards
		code   string
		mutate func(t *testing.T, f *fixture)
	}{
		{"operation running", 1, BlockerOperationInFlight, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedField(f.object("Application", januastage.Application).Object, "Running", "status", "operationState", "phase"))
		}},
		{"operation requested", 1, BlockerOperationInFlight, func(t *testing.T, f *fixture) {
			f.object("Application", januastage.Application).Object["operation"] = map[string]any{"sync": map[string]any{}}
		}},
		{"automated sync", 1, BlockerAutomatedSync, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedMap(f.object("Application", januastage.Application).Object, map[string]any{}, "spec", "syncPolicy", "automated"))
		}},
		{"sync history", 1, BlockerSyncHistoryPresent, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedSlice(f.object("Application", januastage.Application).Object, []any{map[string]any{"id": int64(0)}}, "status", "history"))
		}},
		{"synced resource", 1, BlockerLiveResourcesPresent, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedSlice(f.object("Application", januastage.Application).Object, []any{map[string]any{"status": "Synced"}}, "status", "resources"))
		}},
		{"healthy resource", 1, BlockerLiveResourcesPresent, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedSlice(f.object("Application", januastage.Application).Object, []any{map[string]any{"status": "Unknown", "health": map[string]any{"status": "Healthy"}}}, "status", "resources"))
		}},
		{"tracking parent", 1, BlockerGitOpsParentPresent, func(t *testing.T, f *fixture) {
			app := f.object("Application", januastage.Application)
			annotations := app.GetAnnotations()
			annotations["argocd.argoproj.io/tracking-id"] = "parent:argoproj.io/Application:argocd/janua-staging"
			app.SetAnnotations(annotations)
		}},
		{"instance label parent", 1, BlockerGitOpsParentPresent, func(t *testing.T, f *fixture) {
			app := f.object("Application", januastage.Application)
			labels := app.GetLabels()
			labels["app.kubernetes.io/instance"] = "parent"
			app.SetLabels(labels)
		}},
		{"application finalizer", 1, BlockerFinalizerPresent, func(t *testing.T, f *fixture) {
			f.object("Application", januastage.Application).SetFinalizers([]string{"resources-finalizer.argocd.argoproj.io/background"})
		}},
		{"owner reference", 3, BlockerOwnerReferencePresent, func(t *testing.T, f *fixture) {
			f.object("Deployment", api).SetOwnerReferences(controller("v1", "ConfigMap", "owner", "fixture-uid-owner"))
		}},
		{"deleting service", 2, BlockerObjectDeleting, func(t *testing.T, f *fixture) {
			now := metav1.Now()
			f.object("Service", api).SetDeletionTimestamp(&now)
		}},
		{"service finalizer", 4, BlockerFinalizerPresent, func(t *testing.T, f *fixture) {
			f.object("Service", redis).SetFinalizers([]string{"example.invalid/hold"})
		}},
		{"slice address", 2, BlockerEndpointAddresses, func(t *testing.T, f *fixture) {
			f.reader.lists[EndpointSlicesResource][0].Object["endpoints"] = []any{map[string]any{"addresses": []any{"192.0.2.10"}}}
		}},
		{"slice owned by another uid", 2, BlockerSliceOwnerUnverified, func(t *testing.T, f *fixture) {
			f.reader.lists[EndpointSlicesResource][0].SetOwnerReferences(controller("v1", "Service", api, "fixture-uid-other-service"))
		}},
		{"two owned slices", 2, BlockerSliceCountUnexpected, func(t *testing.T, f *fixture) {
			second := f.reader.lists[EndpointSlicesResource][0].DeepCopy()
			second.SetName(api + "-second")
			second.SetUID(fixtureUID("slice"))
			f.reader.lists[EndpointSlicesResource] = append(f.reader.lists[EndpointSlicesResource], second)
		}},
		{"deployment status replicas", 3, BlockerReplicasNonzero, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedField(f.object("Deployment", api).Object, int64(1), "status", "readyReplicas"))
		}},
		{"active replicaset", 5, BlockerReplicaSetActive, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedField(f.reader.lists[ReplicaSetsResource][1].Object, int64(1), "spec", "replicas"))
		}},
		{"selected pod", 3, BlockerPodsPresent, func(t *testing.T, f *fixture) {
			selector, _, _ := unstructured.NestedStringMap(f.object("Deployment", api).Object, "spec", "selector", "matchLabels")
			pod := newObject("v1", "Pod", januastage.Namespace, "pod", "pod")
			pod.SetLabels(selector)
			f.reader.lists[PodsResource] = []*unstructured.Unstructured{pod}
		}},
		{"hpa targets deployment", 5, BlockerHPAPresent, func(t *testing.T, f *fixture) {
			hpa := newObject("autoscaling/v2", "HorizontalPodAutoscaler", januastage.Namespace, "hpa", "hpa")
			hpa.Object["spec"] = map[string]any{"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": redis}, "maxReplicas": int64(1)}
			f.reader.lists[AutoscalersResource] = []*unstructured.Unstructured{hpa}
		}},
		{"claim referenced", 3, BlockerPVCBound, func(t *testing.T, f *fixture) {
			deployment := f.object("Deployment", api)
			volumes, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "volumes")
			volumes = append(volumes, map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "data"}})
			require.NoError(t, unstructured.SetNestedSlice(deployment.Object, volumes, "spec", "template", "spec", "volumes"))
			f.reader.lists[ClaimsResource] = []*unstructured.Unstructured{newObject("v1", "PersistentVolumeClaim", januastage.Namespace, "data", "pvc")}
		}},
		{"second application references project", 6, BlockerForeignApplication, func(t *testing.T, f *fixture) {
			other := newObject("argoproj.io/v1alpha1", "Application", "argocd", "other", "other-app")
			other.Object["spec"] = map[string]any{"project": januastage.Application}
			f.reader.lists[ApplicationsResource] = append(f.reader.lists[ApplicationsResource], other)
		}},
		{"project spec drift", 6, BlockerProjectionMismatch, func(t *testing.T, f *fixture) {
			require.NoError(t, unstructured.SetNestedField(f.object("AppProject", januastage.Application).Object, "drifted", "spec", "description"))
		}},
		{"absent coordinate", 4, BlockerObjectAbsent, func(t *testing.T, f *fixture) {
			delete(f.reader.objects, objectKey(ServicesResource, januastage.Namespace, redis))
		}},
		{"unreadable coordinate", 5, BlockerObjectUnreadable, func(t *testing.T, f *fixture) {
			f.reader.getErr[objectKey(DeploymentsResource, januastage.Namespace, redis)] = apierrors.NewForbidden(DeploymentsResource.GroupResource(), redis, errors.New("fixture"))
		}},
		{"namespace unreadable", 0, BlockerNamespaceUnreadable, func(_ *testing.T, f *fixture) { f.namespace.Read = false }},
		{"namespace not owned", 0, BlockerNamespaceNotOwned, func(_ *testing.T, f *fixture) { f.namespace.Owned = false }},
		{"namespace replaced", 0, BlockerNamespaceUIDMismatch, func(_ *testing.T, f *fixture) { f.namespace.UID = "fixture-uid-replacement" }},
		{"baseline drifted", 0, BlockerBaselineNotExact, func(_ *testing.T, f *fixture) { f.namespace.BaselineExact = false }},
		{"baseline replaced", 0, BlockerBaselineUIDMismatch, func(_ *testing.T, f *fixture) { f.namespace.BaselineUID = "fixture-uid-other-baseline" }},
		{"signature label", 0, BlockerSignatureLabelMissing, func(_ *testing.T, f *fixture) { f.namespace.SignatureAdmissionLabel = false }},
		{"pod in namespace", 0, BlockerPodsPresent, func(_ *testing.T, f *fixture) {
			f.reader.lists[PodsResource] = []*unstructured.Unstructured{newObject("v1", "Pod", januastage.Namespace, "stray", "pod")}
		}},
		{"job", 0, BlockerJobsPresent, func(_ *testing.T, f *fixture) {
			f.reader.lists[JobsResource] = []*unstructured.Unstructured{newObject("batch/v1", "Job", januastage.Namespace, "job", "job")}
		}},
		{"cronjob", 0, BlockerCronJobsPresent, func(_ *testing.T, f *fixture) {
			f.reader.lists[CronJobsResource] = []*unstructured.Unstructured{newObject("batch/v1", "CronJob", januastage.Namespace, "cron", "cron")}
		}},
		{"statefulset", 0, BlockerStatefulSetsPresent, func(_ *testing.T, f *fixture) {
			f.reader.lists[StatefulSetsResource] = []*unstructured.Unstructured{newObject("apps/v1", "StatefulSet", januastage.Namespace, "sts", "sts")}
		}},
		{"daemonset", 0, BlockerDaemonSetsPresent, func(_ *testing.T, f *fixture) {
			f.reader.lists[DaemonSetsResource] = []*unstructured.Unstructured{newObject("apps/v1", "DaemonSet", januastage.Namespace, "ds", "ds")}
		}},
		{"admission policy", 0, BlockerAdmissionPolicyMissing, func(_ *testing.T, f *fixture) { f.admission.PolicyRead = false }},
		{"admission binding", 0, BlockerAdmissionBindingAbsent, func(_ *testing.T, f *fixture) { f.admission.BindingRead = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.mutate(t, f)
			result := f.run(t)
			require.False(t, result.Ready)
			require.Len(t, result.Rows, 6)
			if tc.row == 0 {
				require.Contains(t, result.Guards.Blockers, tc.code)
				require.False(t, result.Guards.Ready)
				return
			}
			row := result.Rows[tc.row-1]
			require.Contains(t, row.Blockers, tc.code)
			require.False(t, row.Ready)
			// Other rows are still reported.
			for i, other := range result.Rows {
				require.NotEmpty(t, other.Observation)
				require.Equal(t, i+1, other.Ordinal)
			}
		})
	}
}

func TestPreflightIncompleteReadsAreUnknownNeverZero(t *testing.T) {
	for _, failure := range []struct {
		name  string
		apply func(f *fixture, resource schema.GroupVersionResource)
	}{
		{"continued", func(f *fixture, r schema.GroupVersionResource) { f.reader.continued[r] = true }},
		{"forbidden", func(f *fixture, r schema.GroupVersionResource) {
			f.reader.listErr[r] = apierrors.NewForbidden(r.GroupResource(), "", errors.New("fixture"))
		}},
		{"timeout", func(f *fixture, r schema.GroupVersionResource) { f.reader.listErr[r] = context.DeadlineExceeded }},
		{"server timeout", func(f *fixture, r schema.GroupVersionResource) {
			f.reader.listErr[r] = apierrors.NewTimeoutError("fixture", 1)
		}},
	} {
		t.Run(failure.name, func(t *testing.T) {
			f := newFixture(t)
			for _, r := range []schema.GroupVersionResource{EndpointSlicesResource, PodsResource, ApplicationsResource, ReplicaSetsResource, JobsResource} {
				failure.apply(f, r)
			}
			result := f.run(t)
			require.False(t, result.Ready)
			for _, i := range []int{1, 3} {
				require.Nil(t, result.Rows[i].Service.Slices)
				require.Nil(t, result.Rows[i].Service.SliceAddresses)
				require.Contains(t, result.Rows[i].Blockers, BlockerEvidenceUnknown)
			}
			for _, i := range []int{2, 4} {
				require.Nil(t, result.Rows[i].Deployment.PodsSelected)
				require.Nil(t, result.Rows[i].Deployment.ReplicaSetsOwned)
				require.Contains(t, result.Rows[i].Blockers, BlockerEvidenceUnknown)
			}
			require.Nil(t, result.Rows[5].AppProject.ApplicationsReferencing)
			require.Contains(t, result.Rows[5].Blockers, BlockerEvidenceUnknown)
			require.Nil(t, result.Guards.Pods)
			require.Nil(t, result.Guards.Jobs)
			require.Contains(t, result.Guards.Blockers, BlockerEvidenceUnknown)
			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			require.Contains(t, string(encoded), `"pods":null`)
		})
	}
}

func TestPreflightFingerprintBindsEveryValue(t *testing.T) {
	base := newFixture(t)
	first, second := base.run(t), base.run(t)
	require.Equal(t, first.Fingerprint, second.Fingerprint, "identical state must give the same fingerprint")
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, f *fixture)
	}{
		{"object uid", func(_ *testing.T, f *fixture) {
			f.object("Service", januastage.Deployment).SetUID("fixture-uid-replaced")
		}},
		{"object resourceVersion", func(_ *testing.T, f *fixture) {
			f.object("Deployment", januastage.Deployment).SetResourceVersion("rv-next")
		}},
		{"status-only resourceVersion bump", func(t *testing.T, f *fixture) {
			app := f.object("Application", januastage.Application)
			require.NoError(t, unstructured.SetNestedField(app.Object, "2026-12-06T12:00:00Z", "status", "reconciledAt"))
			app.SetResourceVersion("rv-status")
		}},
		{"object digest", func(_ *testing.T, f *fixture) {
			project := f.object("AppProject", januastage.Application)
			annotations := project.GetAnnotations()
			annotations["example.invalid/note"] = "changed"
			project.SetAnnotations(annotations)
		}},
		{"finalizers", func(_ *testing.T, f *fixture) {
			f.object("Deployment", "janua-staging-redis").SetFinalizers([]string{"example.invalid/hold"})
		}},
		{"child resourceVersion", func(_ *testing.T, f *fixture) {
			f.reader.lists[ReplicaSetsResource][0].SetResourceVersion("rv-rs-next")
		}},
		{"slice resourceVersion", func(_ *testing.T, f *fixture) {
			f.reader.lists[EndpointSlicesResource][1].SetResourceVersion("rv-slice-next")
		}},
		{"admission policy generation", func(_ *testing.T, f *fixture) { f.admission.PolicyGeneration = 2 }},
		{"admission binding generation", func(_ *testing.T, f *fixture) { f.admission.BindingGeneration = 2 }},
		{"namespace uid", func(_ *testing.T, f *fixture) { f.namespace.UID = "fixture-uid-namespace-next" }},
		{"absent versus unknown", func(_ *testing.T, f *fixture) {
			f.reader.getErr[objectKey(ServicesResource, januastage.Namespace, januastage.Deployment)] = context.DeadlineExceeded
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			before := f.run(t)
			require.Equal(t, before.Fingerprint, f.run(t).Fingerprint)
			tc.mutate(t, f)
			after := f.run(t)
			require.NotEqual(t, before.Fingerprint, after.Fingerprint)
		})
	}
	t.Run("absent and unknown differ", func(t *testing.T) {
		absent, unknown := newFixture(t), newFixture(t)
		absent.reader.objects, unknown.reader.objects = map[string]*unstructured.Unstructured{}, map[string]*unstructured.Unstructured{}
		absent.reader.lists, unknown.reader.lists = map[schema.GroupVersionResource][]*unstructured.Unstructured{}, map[schema.GroupVersionResource][]*unstructured.Unstructured{}
		unknown.plan, unknown.actor = absent.plan, absent.actor
		for _, coordinate := range Order() {
			unknown.reader.getErr[objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)] = context.DeadlineExceeded
		}
		a, u := absent.run(t), unknown.run(t)
		require.Equal(t, "absent", a.Rows[0].Observation)
		require.Equal(t, "unreadable", u.Rows[0].Observation)
		require.NotEqual(t, a.Fingerprint, u.Fingerprint)
	})
}

func TestPreflightResponseIsRedacted(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, unstructured.SetNestedSlice(f.object("Application", januastage.Application).Object, []any{map[string]any{"id": int64(0)}}, "status", "history"))
	f.reader.lists[EndpointSlicesResource][0].Object["endpoints"] = []any{map[string]any{"addresses": []any{"192.0.2.10"}, "nodeName": "node-a"}}
	result := f.run(t)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	body := string(encoded)
	require.NotContains(t, body, "fixture-uid")
	require.NotContains(t, body, "rv-")
	require.NotContains(t, body, "192.0.2.10")
	require.NotContains(t, body, "node-a")
	require.NotContains(t, body, f.plan.SHA256)
	require.NotContains(t, body, f.plan.NamespaceUID)
	require.NotContains(t, body, f.plan.BaselineUID)
	require.NotContains(t, body, f.plan.SourceRevision)
	require.NotContains(t, body, `"spec"`)
	for _, coordinate := range Order() {
		require.NotContains(t, body, januastage.ObjectDigest(f.reader.objects[objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)]))
	}
	require.Contains(t, body, `"retirement_authorized":false`)
	require.Contains(t, body, `"delete_capability":false`)
}

func TestPreflightWithoutReaderIsNeverReady(t *testing.T) {
	f := newFixture(t)
	result := Preflight(t.Context(), Input{Operation: f.load(t), Namespace: f.namespace, Admission: f.admission, Now: time.Now()}, nil)
	require.False(t, result.Ready)
	for _, row := range result.Rows {
		require.Equal(t, "unreadable", row.Observation)
		require.Equal(t, []string{BlockerObjectUnreadable}, row.Blockers)
	}
}
