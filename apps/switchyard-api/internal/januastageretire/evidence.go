package januastageretire

import (
	"context"
	"errors"
	"sort"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var errUnreadable = errors.New("native read unavailable")

type objectRead struct {
	object *unstructured.Unstructured
	err    error
}

// listRead is complete or unknown. A continued, forbidden, timed-out or
// failed list is unknown and never counted as empty.
type listRead struct {
	items []unstructured.Unstructured
	known bool
}

type nativeReads struct {
	objects      []objectRead
	lists        map[schema.GroupVersionResource]listRead
	applications listRead
}

// readAll issues the six named GETs in retirement order, then one LIST per
// dependent collection, always in the same order.
func readAll(ctx context.Context, reader Reader) nativeReads {
	reads := nativeReads{lists: map[schema.GroupVersionResource]listRead{}}
	for _, coordinate := range Order() {
		read := objectRead{err: errUnreadable}
		if reader != nil {
			read.object, read.err = reader.Get(ctx, coordinate.Resource, coordinate.Namespace, coordinate.Name)
			if read.err == nil && (read.object == nil || read.object.GetKind() != coordinate.Kind ||
				read.object.GetNamespace() != coordinate.Namespace || read.object.GetName() != coordinate.Name) {
				read = objectRead{err: errUnreadable}
			}
		}
		reads.objects = append(reads.objects, read)
	}
	for _, resource := range namespaceListsResources {
		reads.lists[resource] = completeList(ctx, reader, resource, januastage.Namespace)
	}
	reads.applications = completeList(ctx, reader, ApplicationsResource, "argocd")
	return reads
}

func completeList(ctx context.Context, reader Reader, resource schema.GroupVersionResource, namespace string) listRead {
	if reader == nil {
		return listRead{}
	}
	list, err := reader.List(ctx, resource, namespace)
	if err != nil || list == nil || list.GetContinue() != "" ||
		(list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() > 0) {
		return listRead{}
	}
	for _, item := range list.Items {
		if item.GetNamespace() != namespace || item.GetUID() == "" {
			return listRead{}
		}
	}
	return listRead{items: list.Items, known: true}
}

type blockers []string

func (b *blockers) add(code string, when bool) {
	if !when {
		return
	}
	for _, existing := range *b {
		if existing == code {
			return
		}
	}
	*b = append(*b, code)
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

// known encodes an observation so that unknown differs from every value.
func known(ok bool, value any) map[string]any {
	if !ok {
		return map[string]any{"known": false}
	}
	return map[string]any{"known": true, "value": value}
}

func childBinding(item metav1.Object, extra map[string]any) map[string]any {
	binding := map[string]any{"uid": string(item.GetUID()), "resource_version": item.GetResourceVersion(), "name": item.GetName()}
	for k, v := range extra {
		binding[k] = v
	}
	return binding
}

func sortedChildren(children []map[string]any) []map[string]any {
	sort.Slice(children, func(i, j int) bool { return children[i]["uid"].(string) < children[j]["uid"].(string) })
	return children
}

func convert(item *unstructured.Unstructured, into any) bool {
	return item != nil && runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, into) == nil
}

func plannedObject(plan januastage.Plan, coordinate Coordinate) januastage.Object {
	for _, object := range plan.Objects {
		if object.Kind == coordinate.Kind && object.Namespace == coordinate.Namespace && object.Name == coordinate.Name {
			return object
		}
	}
	return januastage.Object{Kind: coordinate.Kind, Namespace: coordinate.Namespace, Name: coordinate.Name}
}

func ownerBinding(live *unstructured.Unstructured) []map[string]any {
	owners := []map[string]any{}
	for _, ref := range live.GetOwnerReferences() {
		owners = append(owners, map[string]any{"api_version": ref.APIVersion, "kind": ref.Kind, "name": ref.Name, "uid": string(ref.UID),
			"controller": ref.Controller != nil && *ref.Controller})
	}
	return owners
}

func evaluateRow(index int, coordinate Coordinate, operation januastage.InertOperation, reads nativeReads, heldApplicationUID string) (Row, map[string]any) {
	read := reads.objects[index]
	row := Row{Ordinal: index + 1, Kind: coordinate.Kind, Namespace: coordinate.Namespace, Name: coordinate.Name}
	planned := plannedObject(operation.Plan, coordinate)
	row.Observation = operation.Observe(planned, read.object, read.err)
	binding := map[string]any{"kind": coordinate.Kind, "namespace": coordinate.Namespace, "name": coordinate.Name, "observation": row.Observation}
	var codes blockers
	switch row.Observation {
	case "absent":
		codes.add(BlockerObjectAbsent, true)
		binding["object"] = map[string]any{"read": "absent"}
	case "unreadable":
		codes.add(BlockerObjectUnreadable, true)
		binding["object"] = map[string]any{"read": "unknown"}
	default:
		live := read.object
		deleting := live.GetDeletionTimestamp() != nil
		finalizers := append([]string{}, live.GetFinalizers()...)
		owners := len(live.GetOwnerReferences())
		row.Deleting, row.Finalizers, row.OwnerReferences = boolPtr(deleting), intPtr(len(finalizers)), intPtr(owners)
		codes.add(BlockerObjectMismatch, row.Observation == "unretained_mismatch" || row.Observation == "retained_mismatch")
		codes.add(BlockerObjectDeleting, deleting)
		codes.add(BlockerFinalizerPresent, len(finalizers) != 0)
		codes.add(BlockerOwnerReferencePresent, owners != 0)
		binding["object"] = map[string]any{"read": "present", "uid": string(live.GetUID()), "resource_version": live.GetResourceVersion(),
			"digest": januastage.ObjectDigest(live), "deleting": deleting, "finalizers": finalizers, "owner_references": ownerBinding(live)}
		var dependencies map[string]any
		switch coordinate.Kind {
		case "Application":
			row.Application, dependencies = applicationEvidence(live, &codes)
		case "Service":
			row.Service, dependencies = serviceEvidence(live, reads, &codes)
		case "Deployment":
			row.Deployment, dependencies = deploymentEvidence(live, reads, &codes)
		case "AppProject":
			row.AppProject, dependencies = appProjectEvidence(live, planned, reads, heldApplicationUID, &codes)
		}
		binding["dependencies"] = dependencies
	}
	if codes == nil {
		codes = blockers{}
	}
	row.Blockers = codes
	row.Ready = (row.Observation == "unretained_match" || row.Observation == "retained_match") && len(codes) == 0
	return row, binding
}

const (
	argoTrackingAnnotation = "argocd.argoproj.io/tracking-id"
	argoInstanceLabel      = "argocd.argoproj.io/instance"
	instanceLabel          = "app.kubernetes.io/instance"
)

// applicationEvidence never infers liveness from an Unknown sync entry without
// health: Argo reports the held objects that way whether or not they exist.
// The cascade safeguard is the finalizer check on the row.
func applicationEvidence(live *unstructured.Unstructured, codes *blockers) (*ApplicationEvidence, map[string]any) {
	evidence := &ApplicationEvidence{}
	phase, _, _ := unstructured.NestedString(live.Object, "status", "operationState", "phase")
	_, operation := live.Object["operation"]
	evidence.OperationInFlight = operation || phase == "Running" || phase == "Terminating"
	automated, found, _ := unstructured.NestedFieldNoCopy(live.Object, "spec", "syncPolicy", "automated")
	evidence.AutomatedSync = found && automated != nil
	evidence.GitOpsParentPresent = len(live.GetOwnerReferences()) != 0 || live.GetAnnotations()[argoTrackingAnnotation] != "" ||
		live.GetLabels()[argoInstanceLabel] != "" || live.GetLabels()[instanceLabel] != ""

	historyKnown := true
	history, found, _ := unstructured.NestedFieldNoCopy(live.Object, "status", "history")
	if entries, ok := history.([]any); ok {
		evidence.HistoryEntries = intPtr(len(entries))
	} else if !found || history == nil {
		evidence.HistoryEntries = intPtr(0)
	} else {
		historyKnown = false
	}

	resourcesKnown := true
	declared, synced, healthy, syncUnknown := 0, 0, 0, 0
	resources, found, _ := unstructured.NestedFieldNoCopy(live.Object, "status", "resources")
	if entries, ok := resources.([]any); ok {
		for _, raw := range entries {
			entry, ok := raw.(map[string]any)
			if !ok {
				resourcesKnown = false
				break
			}
			declared++
			status, _ := entry["status"].(string)
			health := ""
			if h, ok := entry["health"].(map[string]any); ok {
				health, _ = h["status"].(string)
			}
			switch {
			case status == "Synced":
				synced++
			case status == "Unknown" && health == "":
				syncUnknown++
			}
			if health != "" && health != "Missing" {
				healthy++
			}
		}
	} else if found && resources != nil {
		resourcesKnown = false
	}
	if resourcesKnown {
		evidence.DeclaredResources, evidence.ResourcesSynced = intPtr(declared), intPtr(synced)
		evidence.ResourcesWithHealth, evidence.ResourcesSyncUnknown = intPtr(healthy), intPtr(syncUnknown)
	}

	codes.add(BlockerOperationInFlight, evidence.OperationInFlight)
	codes.add(BlockerAutomatedSync, evidence.AutomatedSync)
	codes.add(BlockerSyncHistoryPresent, historyKnown && *evidence.HistoryEntries != 0)
	codes.add(BlockerLiveResourcesPresent, resourcesKnown && (synced != 0 || healthy != 0))
	codes.add(BlockerGitOpsParentPresent, evidence.GitOpsParentPresent)
	codes.add(BlockerEvidenceUnknown, !historyKnown || !resourcesKnown)
	return evidence, map[string]any{
		"operation_present": operation, "operation_phase": phase, "operation_in_flight": evidence.OperationInFlight,
		"automated_sync": evidence.AutomatedSync, "gitops_parent_present": evidence.GitOpsParentPresent,
		"history_entries":   known(historyKnown, evidence.HistoryEntries),
		"resources":         known(resourcesKnown, map[string]any{"declared": declared, "synced": synced, "with_health": healthy, "sync_unknown": syncUnknown}),
		"tracking_present":  live.GetAnnotations()[argoTrackingAnnotation] != "",
		"instance_label":    live.GetLabels()[argoInstanceLabel],
		"app_instance_name": live.GetLabels()[instanceLabel],
	}
}

func serviceEvidence(live *unstructured.Unstructured, reads nativeReads, codes *blockers) (*ServiceEvidence, map[string]any) {
	evidence := &ServiceEvidence{}
	slices := reads.lists[EndpointSlicesResource]
	if !slices.known {
		codes.add(BlockerEvidenceUnknown, true)
		return evidence, map[string]any{"endpoint_slices": known(false, nil)}
	}
	count, owned, addresses, unverified := 0, 0, 0, false
	children := []map[string]any{}
	for i := range slices.items {
		var slice discoveryv1.EndpointSlice
		if !convert(&slices.items[i], &slice) {
			codes.add(BlockerEvidenceUnknown, true)
			return evidence, map[string]any{"endpoint_slices": known(false, nil)}
		}
		if slice.Labels[discoveryv1.LabelServiceName] != live.GetName() {
			continue
		}
		count++
		exact := false
		for _, ref := range slice.OwnerReferences {
			if ref.APIVersion == "v1" && ref.Kind == "Service" && ref.Name == live.GetName() && ref.UID != "" &&
				ref.UID == live.GetUID() && ref.Controller != nil && *ref.Controller {
				exact = true
			}
		}
		if exact {
			owned++
		} else {
			unverified = true
		}
		sliceAddresses := 0
		for _, endpoint := range slice.Endpoints {
			sliceAddresses += len(endpoint.Addresses)
		}
		addresses += sliceAddresses
		children = append(children, childBinding(&slice, map[string]any{"owned": exact, "addresses": sliceAddresses}))
	}
	evidence.Slices, evidence.SlicesOwned, evidence.SliceAddresses, evidence.UnverifiedOwner = intPtr(count), intPtr(owned), intPtr(addresses), boolPtr(unverified)
	codes.add(BlockerEndpointAddresses, addresses != 0)
	codes.add(BlockerSliceOwnerUnverified, unverified)
	codes.add(BlockerSliceCountUnexpected, owned > 1)
	return evidence, map[string]any{"endpoint_slices": known(true, sortedChildren(children))}
}

func deploymentEvidence(live *unstructured.Unstructured, reads nativeReads, codes *blockers) (*DeploymentEvidence, map[string]any) {
	evidence := &DeploymentEvidence{}
	binding := map[string]any{}
	var deployment appsv1.Deployment
	if !convert(live, &deployment) {
		codes.add(BlockerEvidenceUnknown, true)
		return evidence, map[string]any{"deployment": known(false, nil)}
	}
	status := StatusReplicas{Replicas: int(deployment.Status.Replicas), Ready: int(deployment.Status.ReadyReplicas),
		Available: int(deployment.Status.AvailableReplicas), Updated: int(deployment.Status.UpdatedReplicas)}
	evidence.StatusReplicas = &status
	statusIdle := status == StatusReplicas{}
	if deployment.Spec.Replicas != nil {
		evidence.SpecReplicas = intPtr(int(*deployment.Spec.Replicas))
	}
	codes.add(BlockerEvidenceUnknown, evidence.SpecReplicas == nil)
	codes.add(BlockerReplicasNonzero, (evidence.SpecReplicas != nil && *evidence.SpecReplicas != 0) || !statusIdle)
	binding["spec_replicas"] = known(evidence.SpecReplicas != nil, evidence.SpecReplicas)
	binding["status_replicas"] = status

	// ReplicaSets controller-owned by this exact Deployment UID.
	if sets := reads.lists[ReplicaSetsResource]; sets.known {
		owned, idle, children, ok := 0, true, []map[string]any{}, true
		for i := range sets.items {
			var set appsv1.ReplicaSet
			if !convert(&sets.items[i], &set) {
				ok = false
				break
			}
			controller := metav1.GetControllerOf(&set)
			if controller == nil || controller.APIVersion != "apps/v1" || controller.Kind != "Deployment" || controller.UID != deployment.UID || controller.UID == "" {
				continue
			}
			owned++
			setIdle := set.Spec.Replicas != nil && *set.Spec.Replicas == 0 && set.Status.Replicas == 0 &&
				set.Status.ReadyReplicas == 0 && set.Status.AvailableReplicas == 0 && set.Status.FullyLabeledReplicas == 0
			idle = idle && setIdle
			children = append(children, childBinding(&set, map[string]any{"idle": setIdle}))
		}
		if ok {
			evidence.ReplicaSetsOwned, evidence.ReplicaSetsIdle = intPtr(owned), boolPtr(idle)
			codes.add(BlockerReplicaSetActive, !idle)
			binding["replicasets"] = known(true, sortedChildren(children))
		}
	}
	if evidence.ReplicaSetsOwned == nil {
		codes.add(BlockerEvidenceUnknown, true)
		binding["replicasets"] = known(false, nil)
	}

	// Pods matching the Deployment's selector.
	selector, selectorErr := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if pods := reads.lists[PodsResource]; pods.known && selectorErr == nil && deployment.Spec.Selector != nil && !selector.Empty() {
		children := []map[string]any{}
		for i := range pods.items {
			if selector.Matches(labels.Set(pods.items[i].GetLabels())) {
				children = append(children, childBinding(&pods.items[i], nil))
			}
		}
		evidence.PodsSelected = intPtr(len(children))
		codes.add(BlockerPodsPresent, len(children) != 0)
		binding["pods"] = known(true, sortedChildren(children))
	} else {
		codes.add(BlockerEvidenceUnknown, true)
		binding["pods"] = known(false, nil)
	}

	// Autoscalers whose scale target names this Deployment.
	if hpas := reads.lists[AutoscalersResource]; hpas.known {
		children, ok := []map[string]any{}, true
		for i := range hpas.items {
			var hpa autoscalingv2.HorizontalPodAutoscaler
			if !convert(&hpas.items[i], &hpa) {
				ok = false
				break
			}
			if hpa.Spec.ScaleTargetRef.Kind == "Deployment" && hpa.Spec.ScaleTargetRef.Name == deployment.Name {
				children = append(children, childBinding(&hpa, nil))
			}
		}
		if ok {
			evidence.HPAsTargeting = intPtr(len(children))
			codes.add(BlockerHPAPresent, len(children) != 0)
			binding["hpas"] = known(true, sortedChildren(children))
		}
	}
	if evidence.HPAsTargeting == nil {
		codes.add(BlockerEvidenceUnknown, true)
		binding["hpas"] = known(false, nil)
	}

	// Claims named by the pod template that exist in the namespace.
	claims := map[string]bool{}
	for _, volume := range deployment.Spec.Template.Spec.Volumes {
		if volume.PersistentVolumeClaim != nil {
			claims[volume.PersistentVolumeClaim.ClaimName] = true
		}
	}
	if pvcs := reads.lists[ClaimsResource]; pvcs.known {
		children := []map[string]any{}
		for i := range pvcs.items {
			if claims[pvcs.items[i].GetName()] {
				children = append(children, childBinding(&pvcs.items[i], nil))
			}
		}
		evidence.PVCsReferenced = intPtr(len(children))
		codes.add(BlockerPVCBound, len(children) != 0)
		binding["pvcs"] = known(true, sortedChildren(children))
	} else {
		codes.add(BlockerEvidenceUnknown, true)
		binding["pvcs"] = known(false, nil)
	}
	return evidence, binding
}

func appProjectEvidence(live *unstructured.Unstructured, planned januastage.Object, reads nativeReads, heldApplicationUID string, codes *blockers) (*AppProjectEvidence, map[string]any) {
	evidence := &AppProjectEvidence{ProjectionMatches: planned.Body != nil && januastage.ProjectionMatches(planned, live)}
	codes.add(BlockerProjectionMismatch, !evidence.ProjectionMatches)
	binding := map[string]any{"projection_matches": evidence.ProjectionMatches}
	if !reads.applications.known {
		codes.add(BlockerEvidenceUnknown, true)
		binding["applications"] = known(false, nil)
		return evidence, binding
	}
	children, onlyHeld := []map[string]any{}, true
	for i := range reads.applications.items {
		application := &reads.applications.items[i]
		project, found, err := unstructured.NestedString(application.Object, "spec", "project")
		if err != nil {
			codes.add(BlockerEvidenceUnknown, true)
			binding["applications"] = known(false, nil)
			return evidence, binding
		}
		if !found || project != live.GetName() {
			continue
		}
		held := heldApplicationUID != "" && string(application.GetUID()) == heldApplicationUID
		onlyHeld = onlyHeld && held
		children = append(children, childBinding(application, map[string]any{"held": held}))
	}
	evidence.ApplicationsReferencing, evidence.OnlyHeldApplication = intPtr(len(children)), boolPtr(onlyHeld)
	codes.add(BlockerForeignApplication, !onlyHeld)
	binding["applications"] = known(true, sortedChildren(children))
	return evidence, binding
}

func evaluateGuards(in Input, reads nativeReads) (Guards, map[string]any) {
	plan := in.Operation.Plan
	ns, admission := in.Namespace, in.Admission
	guards := Guards{
		NamespaceOwned:           ns.Read && ns.Owned,
		NamespaceUIDBound:        ns.Read && ns.Owned && ns.UID != "" && ns.UID == plan.NamespaceUID,
		BaselineExactOwned:       ns.Read && ns.Owned && ns.BaselineExact,
		BaselineUIDBound:         ns.Read && ns.Owned && ns.BaselineUID != "" && ns.BaselineUID == plan.BaselineUID,
		SignatureAdmissionLabel:  ns.Read && ns.Owned && ns.SignatureAdmissionLabel,
		AdmissionPolicyReadable:  admission.PolicyRead && admission.PolicyUID != "",
		AdmissionBindingReadable: admission.BindingRead && admission.BindingUID != "",
	}
	var codes blockers
	codes.add(BlockerNamespaceUnreadable, !ns.Read)
	codes.add(BlockerNamespaceNotOwned, ns.Read && !ns.Owned)
	codes.add(BlockerNamespaceUIDMismatch, !guards.NamespaceUIDBound)
	codes.add(BlockerBaselineNotExact, !guards.BaselineExactOwned)
	codes.add(BlockerBaselineUIDMismatch, !guards.BaselineUIDBound)
	codes.add(BlockerSignatureLabelMissing, !guards.SignatureAdmissionLabel)
	counts := map[string]any{}
	for _, item := range []struct {
		resource schema.GroupVersionResource
		target   **int
		code     string
	}{
		{PodsResource, &guards.Pods, BlockerPodsPresent},
		{JobsResource, &guards.Jobs, BlockerJobsPresent},
		{CronJobsResource, &guards.CronJobs, BlockerCronJobsPresent},
		{StatefulSetsResource, &guards.StatefulSets, BlockerStatefulSetsPresent},
		{DaemonSetsResource, &guards.DaemonSets, BlockerDaemonSetsPresent},
	} {
		list := reads.lists[item.resource]
		if !list.known {
			codes.add(BlockerEvidenceUnknown, true)
			counts[item.resource.Resource] = known(false, nil)
			continue
		}
		*item.target = intPtr(len(list.items))
		codes.add(item.code, len(list.items) != 0)
		counts[item.resource.Resource] = known(true, len(list.items))
	}
	codes.add(BlockerAdmissionPolicyMissing, !guards.AdmissionPolicyReadable)
	codes.add(BlockerAdmissionBindingAbsent, !guards.AdmissionBindingReadable)
	if codes == nil {
		codes = blockers{}
	}
	guards.Blockers = codes
	guards.Ready = len(codes) == 0
	binding := map[string]any{
		"namespace": known(ns.Read, map[string]any{"owned": ns.Owned, "uid": ns.UID, "baseline_exact": ns.BaselineExact,
			"baseline_uid": ns.BaselineUID, "signature_admission_label": ns.SignatureAdmissionLabel}),
		"admission_policy":  known(admission.PolicyRead, map[string]any{"uid": admission.PolicyUID, "generation": admission.PolicyGeneration}),
		"admission_binding": known(admission.BindingRead, map[string]any{"uid": admission.BindingUID, "generation": admission.BindingGeneration}),
		"collections":       counts,
	}
	return guards, binding
}
