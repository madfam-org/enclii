// Package januastageretire derives read-only retirement evidence for the held
// inert Janua staging operation. It cannot delete, patch or authorize anything:
// its only native surface is Reader, which offers a named GET and a namespaced
// LIST. Preconditioned deletes, the retirement journal and the terminal
// disposition are separately reviewed later changes.
package januastageretire

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Schema tags both the response and the canonical fingerprint document.
const Schema = "enclii-janua-inert-retirement-preflight-v1"

// Validity bounds how long a preflight may be presented. A later apply must
// re-read every coordinate; an expired or different fingerprint refuses.
const Validity = 10 * time.Minute

// Reader is the complete native surface the preflight receives. Adding any
// other method fails TestReaderExposesOnlyGetAndList.
type Reader interface {
	Get(ctx context.Context, resource schema.GroupVersionResource, namespace, name string) (*unstructured.Unstructured, error)
	List(ctx context.Context, resource schema.GroupVersionResource, namespace string) (*unstructured.UnstructuredList, error)
}

var (
	ApplicationsResource    = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	AppProjectsResource     = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "appprojects"}
	ServicesResource        = schema.GroupVersionResource{Version: "v1", Resource: "services"}
	DeploymentsResource     = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	EndpointSlicesResource  = schema.GroupVersionResource{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"}
	ReplicaSetsResource     = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "replicasets"}
	PodsResource            = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	AutoscalersResource     = schema.GroupVersionResource{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"}
	ClaimsResource          = schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}
	JobsResource            = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	CronJobsResource        = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}
	StatefulSetsResource    = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}
	DaemonSetsResource      = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "daemonsets"}
	namespaceListsResources = []schema.GroupVersionResource{EndpointSlicesResource, ReplicaSetsResource, PodsResource, AutoscalersResource, ClaimsResource, JobsResource, CronJobsResource, StatefulSetsResource, DaemonSetsResource}
)

// Coordinate names one held object in the fixed retirement order.
type Coordinate struct {
	Kind      string
	Namespace string
	Name      string
	Resource  schema.GroupVersionResource
}

// Order is the fixed retirement order: the reconciler first, each Service
// before the Deployment it selects, and the deny-only AppProject last.
func Order() []Coordinate {
	return []Coordinate{
		{"Application", "argocd", januastage.Application, ApplicationsResource},
		{"Service", januastage.Namespace, januastage.Deployment, ServicesResource},
		{"Deployment", januastage.Namespace, januastage.Deployment, DeploymentsResource},
		{"Service", januastage.Namespace, "janua-staging-redis", ServicesResource},
		{"Deployment", januastage.Namespace, "janua-staging-redis", DeploymentsResource},
		{"AppProject", "argocd", januastage.Application, AppProjectsResource},
	}
}

// Lists names every namespaced collection the preflight lists, with its only
// namespace. Named GETs are limited to Order(). The API adapter refuses any
// other read.
func Lists() map[schema.GroupVersionResource]string {
	lists := map[schema.GroupVersionResource]string{ApplicationsResource: "argocd"}
	for _, resource := range namespaceListsResources {
		lists[resource] = januastage.Namespace
	}
	return lists
}

// NamespaceEvidence is produced by the existing namespace/baseline reader.
type NamespaceEvidence struct {
	Read                    bool
	Owned                   bool
	UID                     string
	BaselineExact           bool
	BaselineUID             string
	SignatureAdmissionLabel bool
}

// AdmissionEvidence is produced by the existing held AppProject admission
// reader. Read means present, not deleting and equal to the reviewed spec.
type AdmissionEvidence struct {
	PolicyRead        bool
	PolicyUID         string
	PolicyGeneration  int64
	BindingRead       bool
	BindingUID        string
	BindingGeneration int64
}

// Input is everything the preflight is handed. It performs no SQL.
type Input struct {
	Operation januastage.InertOperation
	Namespace NamespaceEvidence
	Admission AdmissionEvidence
	Now       time.Time
}

// Result is the closed, redacted response. It never carries a UID,
// resourceVersion, digest, address, node name, spec body or error text.
type Result struct {
	Schema               string    `json:"schema"`
	OperationID          uuid.UUID `json:"operation_id"`
	JournalState         string    `json:"journal_state"`
	Fingerprint          string    `json:"fingerprint_sha256"`
	ObservedAt           string    `json:"observed_at"`
	ExpiresAt            string    `json:"expires_at"`
	Ready                bool      `json:"ready"`
	RetirementAuthorized bool      `json:"retirement_authorized"`
	DeleteCapability     bool      `json:"delete_capability"`
	Rows                 []Row     `json:"rows"`
	Guards               Guards    `json:"guards"`
}

// Row is one coordinate. Counts are null when their read was incomplete,
// forbidden, timed out or failed; null is never reported as zero.
type Row struct {
	Ordinal         int                  `json:"ordinal"`
	Kind            string               `json:"kind"`
	Namespace       string               `json:"namespace"`
	Name            string               `json:"name"`
	Observation     string               `json:"observation"`
	Deleting        *bool                `json:"deleting"`
	Finalizers      *int                 `json:"finalizers"`
	OwnerReferences *int                 `json:"owner_references"`
	Ready           bool                 `json:"ready"`
	Blockers        []string             `json:"blockers"`
	Application     *ApplicationEvidence `json:"application,omitempty"`
	Service         *ServiceEvidence     `json:"service,omitempty"`
	Deployment      *DeploymentEvidence  `json:"deployment,omitempty"`
	AppProject      *AppProjectEvidence  `json:"app_project,omitempty"`
}

type ApplicationEvidence struct {
	OperationInFlight    bool `json:"operation_in_flight"`
	AutomatedSync        bool `json:"automated_sync"`
	HistoryEntries       *int `json:"history_entries"`
	DeclaredResources    *int `json:"declared_resources"`
	ResourcesSynced      *int `json:"resources_synced"`
	ResourcesWithHealth  *int `json:"resources_with_health"`
	ResourcesSyncUnknown *int `json:"resources_sync_unknown"`
	GitOpsParentPresent  bool `json:"gitops_parent_present"`
}

type ServiceEvidence struct {
	Slices          *int  `json:"slices"`
	SlicesOwned     *int  `json:"slices_owned"`
	SliceAddresses  *int  `json:"slice_addresses"`
	UnverifiedOwner *bool `json:"unverified_owner"`
}

type StatusReplicas struct {
	Replicas  int `json:"replicas"`
	Ready     int `json:"ready"`
	Available int `json:"available"`
	Updated   int `json:"updated"`
}

type DeploymentEvidence struct {
	SpecReplicas     *int            `json:"spec_replicas"`
	StatusReplicas   *StatusReplicas `json:"status_replicas"`
	ReplicaSetsOwned *int            `json:"replicasets_owned"`
	ReplicaSetsIdle  *bool           `json:"replicasets_idle"`
	PodsSelected     *int            `json:"pods_selected"`
	HPAsTargeting    *int            `json:"hpas_targeting"`
	PVCsReferenced   *int            `json:"pvcs_referenced"`
}

type AppProjectEvidence struct {
	ApplicationsReferencing *int  `json:"applications_referencing"`
	OnlyHeldApplication     *bool `json:"only_held_application"`
	ProjectionMatches       bool  `json:"projection_matches"`
}

type Guards struct {
	NamespaceOwned           bool     `json:"namespace_owned"`
	NamespaceUIDBound        bool     `json:"namespace_uid_bound"`
	BaselineExactOwned       bool     `json:"baseline_exact_owned"`
	BaselineUIDBound         bool     `json:"baseline_uid_bound"`
	SignatureAdmissionLabel  bool     `json:"signature_admission_label"`
	Pods                     *int     `json:"pods"`
	Jobs                     *int     `json:"jobs"`
	CronJobs                 *int     `json:"cronjobs"`
	StatefulSets             *int     `json:"statefulsets"`
	DaemonSets               *int     `json:"daemonsets"`
	AdmissionPolicyReadable  bool     `json:"admission_policy_readable"`
	AdmissionBindingReadable bool     `json:"admission_binding_readable"`
	Ready                    bool     `json:"ready"`
	Blockers                 []string `json:"blockers"`
}

// Closed reason codes.
const (
	BlockerObjectAbsent           = "object_absent"
	BlockerObjectUnreadable       = "object_unreadable"
	BlockerObjectMismatch         = "object_mismatch"
	BlockerObjectDeleting         = "object_deleting"
	BlockerFinalizerPresent       = "finalizer_present"
	BlockerOwnerReferencePresent  = "owner_reference_present"
	BlockerEvidenceUnknown        = "evidence_unknown"
	BlockerOperationInFlight      = "operation_in_flight"
	BlockerAutomatedSync          = "automated_sync"
	BlockerSyncHistoryPresent     = "sync_history_present"
	BlockerLiveResourcesPresent   = "live_resources_present"
	BlockerGitOpsParentPresent    = "gitops_parent_present"
	BlockerEndpointAddresses      = "endpoint_addresses_present"
	BlockerSliceOwnerUnverified   = "slice_owner_unverified"
	BlockerSliceCountUnexpected   = "slice_count_unexpected"
	BlockerReplicasNonzero        = "replicas_nonzero"
	BlockerReplicaSetActive       = "replicaset_active"
	BlockerPodsPresent            = "pods_present"
	BlockerHPAPresent             = "hpa_present"
	BlockerPVCBound               = "pvc_bound"
	BlockerForeignApplication     = "foreign_application_reference"
	BlockerProjectionMismatch     = "projection_mismatch"
	BlockerNamespaceUnreadable    = "namespace_unreadable"
	BlockerNamespaceNotOwned      = "namespace_not_owned"
	BlockerNamespaceUIDMismatch   = "namespace_uid_mismatch"
	BlockerBaselineNotExact       = "baseline_not_exact"
	BlockerBaselineUIDMismatch    = "baseline_uid_mismatch"
	BlockerSignatureLabelMissing  = "signature_admission_label_missing"
	BlockerJobsPresent            = "jobs_present"
	BlockerCronJobsPresent        = "cronjobs_present"
	BlockerStatefulSetsPresent    = "statefulsets_present"
	BlockerDaemonSetsPresent      = "daemonsets_present"
	BlockerAdmissionPolicyMissing = "admission_policy_unreadable"
	BlockerAdmissionBindingAbsent = "admission_binding_unreadable"
)

// Preflight reads the six coordinates and their dependents and returns the
// redacted result. A nil reader makes every native read unknown.
func Preflight(ctx context.Context, in Input, reader Reader) Result {
	plan := in.Operation.Plan
	now := in.Now.UTC().Truncate(time.Second)
	reads := readAll(ctx, reader)
	result := Result{
		Schema: Schema, OperationID: plan.ID, JournalState: in.Operation.JournalState,
		ObservedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(Validity).Format(time.RFC3339),
		RetirementAuthorized: false, DeleteCapability: false, Rows: make([]Row, 0, 6),
	}
	bindings := make([]any, 0, 6)
	heldApplicationUID := ""
	if live := reads.objects[0]; live.err == nil && live.object != nil {
		heldApplicationUID = string(live.object.GetUID())
	}
	ready := true
	for i, coordinate := range Order() {
		row, binding := evaluateRow(i, coordinate, in.Operation, reads, heldApplicationUID)
		ready = ready && row.Ready
		result.Rows = append(result.Rows, row)
		bindings = append(bindings, binding)
	}
	guards, guardBinding := evaluateGuards(in, reads)
	result.Guards = guards
	result.Ready = ready && guards.Ready
	result.Fingerprint = fingerprint(in, bindings, guardBinding)
	return result
}
