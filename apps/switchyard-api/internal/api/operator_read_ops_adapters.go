package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

var policyExceptionGVR = schema.GroupVersionResource{Group: "kyverno.io", Version: "v2", Resource: "policyexceptions"}

func (h *Handler) readDynamicOperatorResources(ctx context.Context, operation, domain, action string, req operatorOperationRequest, gvr schema.GroupVersionResource, defaultNamespace string) operatorOperationResponse {
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		return operatorReadUnavailable(operation, domain, action, "kubernetes dynamic client is not configured on switchyard-api")
	}

	namespace := operationNamespace(req, defaultNamespace)
	target := operationTarget(req)
	resources, err := h.readDynamicResources(ctx, namespace, target, gvr)
	// Some Kyverno installations serve only v2beta1. Retry the same scoped
	// read only for a missing API, never for a missing object or a denial.
	if gvr == policyExceptionGVR && missingPolicyExceptionAPI(err) {
		gvr.Version = "v2beta1"
		resources, err = h.readDynamicResources(ctx, namespace, target, gvr)
	}
	if err != nil {
		return operatorReadFailed(operation, domain, action, err)
	}
	return operatorReadSuccess(operation, domain, action, gin.H{
		"namespace": namespace,
		"target":    target,
		"resources": resources,
		"count":     len(resources),
	})
}

func missingPolicyExceptionAPI(err error) bool {
	var status apierrors.APIStatus
	if !apierrors.IsNotFound(err) || !errors.As(err, &status) {
		return false
	}
	details := status.Status().Details
	return details == nil || details.Name == ""
}

func (h *Handler) readDynamicResources(ctx context.Context, namespace, target string, gvr schema.GroupVersionResource) ([]map[string]any, error) {
	namespaceable := h.k8sClient.DynamicClient.Resource(gvr)
	var resource dynamic.ResourceInterface
	if namespace != "" {
		resource = namespaceable.Namespace(namespace)
	} else {
		resource = namespaceable
	}

	var items []unstructured.Unstructured
	if target != "" {
		obj, err := resource.Get(ctx, target, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		items = []unstructured.Unstructured{*obj}
	} else {
		list, err := resource.List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		items = list.Items
	}

	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		entry := map[string]any{
			"name":      item.GetName(),
			"namespace": item.GetNamespace(),
			"labels":    item.GetLabels(),
		}
		if status, ok, _ := unstructured.NestedMap(item.Object, "status"); ok {
			entry["status"] = status
		}
		if gvr == (schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}) {
			addArgoApplicationReleaseReadback(entry, item)
		}
		if target != "" && gvr == (schema.GroupVersionResource{Group: "external-secrets.io", Version: "v1beta1", Resource: "externalsecrets"}) {
			entry["projectionCounts"] = externalSecretProjectionCounts(item.Object)
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(left, right int) bool {
		return fmt.Sprint(out[left]["name"]) < fmt.Sprint(out[right]["name"])
	})
	return out, nil
}

// Count the ExternalSecret's declared entries without returning their keys,
// provider references, or templates, or reading the generated Secret.
func externalSecretProjectionCounts(object map[string]any) map[string]int {
	counts := make(map[string]int, 2)
	for _, field := range []string{"data", "dataFrom"} {
		value, found, err := unstructured.NestedFieldNoCopy(object, "spec", field)
		if err != nil {
			continue
		}
		if !found {
			counts[field] = 0
			continue
		}
		if entries, ok := value.([]any); ok {
			counts[field] = len(entries)
		}
	}
	return counts
}

// Release readback is deliberately a projection, never a copy of Application
// spec/annotations. Other dynamic-resource adapters retain their existing wire shape.
// A sanitized source projection must never imply a single plain Git source
// when Argo actually uses multiple sources or private rendering overrides.
func argoApplicationSourceConfigurationAmbiguousOrUnknown(object map[string]any) bool {
	if _, found, err := unstructured.NestedFieldNoCopy(object, "spec", "sources"); err != nil || found {
		return true
	}
	source, found, err := unstructured.NestedMap(object, "spec", "source")
	if err != nil || !found || len(source) != 3 {
		return true
	}
	for _, key := range []string{"repoURL", "path", "targetRevision"} {
		if value, ok := source[key].(string); !ok || value == "" {
			return true
		}
	}
	destination, found, err := unstructured.NestedMap(object, "spec", "destination")
	if err != nil || !found || len(destination) != 2 {
		return true
	}
	for _, key := range []string{"namespace", "server"} {
		if value, ok := destination[key].(string); !ok || value == "" {
			return true
		}
	}
	if _, found, err := unstructured.NestedFieldNoCopy(object, "status", "sync", "comparedTo", "sources"); err != nil || found {
		return true
	}
	if compared, found, err := unstructured.NestedMap(object, "status", "sync", "comparedTo", "source"); err != nil {
		return true
	} else if found {
		if len(compared) != 3 {
			return true
		}
		for _, key := range []string{"repoURL", "path", "targetRevision"} {
			if value, ok := compared[key].(string); !ok || value == "" {
				return true
			}
		}
	}
	return false
}

func addArgoApplicationReleaseReadback(entry map[string]any, item unstructured.Unstructured) {
	entry["uid"] = string(item.GetUID())
	entry["resourceVersion"] = item.GetResourceVersion()
	entry["ownerReferences"] = item.GetOwnerReferences()
	if tracking := item.GetAnnotations()["argocd.argoproj.io/tracking-id"]; tracking != "" {
		entry["annotations"] = map[string]string{"argocd.argoproj.io/tracking-id": tracking}
	}

	spec := map[string]any{"deploymentReplicasIgnoredOrUnknown": argoApplicationDeploymentReplicasIgnoredOrUnknown(item.Object), "sourceConfigurationAmbiguousOrUnknown": argoApplicationSourceConfigurationAmbiguousOrUnknown(item.Object)}
	if project, found, _ := unstructured.NestedString(item.Object, "spec", "project"); found && len(validation.IsDNS1123Subdomain(project)) == 0 {
		spec["project"] = project
	}
	if source, ok, _ := unstructured.NestedMap(item.Object, "spec", "source"); ok {
		spec["source"] = argoApplicationPublicSource(source)
	}
	if destination, ok, _ := unstructured.NestedMap(item.Object, "spec", "destination"); ok {
		public := map[string]any{}
		if namespace, ok := destination["namespace"].(string); ok {
			public["namespace"] = namespace
		}
		if server, ok := destination["server"].(string); ok && argoApplicationPublicURL(server) {
			public["server"] = server
		}
		spec["destination"] = public
	}
	if policy, ok, _ := unstructured.NestedMap(item.Object, "spec", "syncPolicy"); ok {
		public := map[string]any{}
		if automated, ok := policy["automated"].(map[string]any); ok {
			flags := map[string]any{}
			for _, key := range []string{"enabled", "prune", "selfHeal", "allowEmpty"} {
				if value, ok := automated[key].(bool); ok {
					flags[key] = value
				}
			}
			public["automated"] = flags
		}
		if options, ok := policy["syncOptions"].([]any); ok {
			safe := []string{}
			for _, raw := range options {
				if value, ok := raw.(string); ok && argoApplicationPublicSyncOption(value) {
					safe = append(safe, value)
				}
			}
			public["syncOptions"] = safe
		}
		spec["syncPolicy"] = public
	}
	entry["spec"] = spec

	if status, ok := entry["status"].(map[string]any); ok {
		// Argo snapshots sources in status too. Sanitize only those documented
		// source locations, preserving health, revision, resources and result data.
		for _, path := range [][]string{
			{"sync", "comparedTo"},
			{"operationState", "operation", "sync"},
			{"operationState", "syncResult"},
		} {
			if snapshot, ok, _ := unstructured.NestedMap(status, path...); ok {
				projectArgoApplicationSnapshotSources(snapshot)
				_ = unstructured.SetNestedMap(status, snapshot, path...)
			}
		}
		if history, ok, _ := unstructured.NestedSlice(status, "history"); ok {
			for _, raw := range history {
				if snapshot, ok := raw.(map[string]any); ok {
					projectArgoApplicationSnapshotSources(snapshot)
				}
			}
			_ = unstructured.SetNestedSlice(status, history, "history")
		}
	}
}

// A bounded proof bit, not an export of potentially private jq expressions.
// This covers this Application's policy only; global Argo configuration and
// actual zero-workload convergence still require separate runtime evidence.
func argoApplicationDeploymentReplicasIgnoredOrUnknown(object map[string]any) bool {
	raw, found, err := unstructured.NestedFieldNoCopy(object, "spec", "ignoreDifferences")
	if err != nil {
		return true
	}
	if !found {
		return false
	}
	rules, ok := raw.([]any)
	if !ok {
		return true
	}
	for _, rawRule := range rules {
		rule, ok := rawRule.(map[string]any)
		if !ok || len(rule) == 0 {
			return true
		}
		group, groupOK := rule["group"].(string)
		kind, kindOK := rule["kind"].(string)
		if _, exists := rule["group"]; exists && !groupOK {
			return true
		}
		if _, exists := rule["kind"]; exists && !kindOK {
			return true
		}
		if (group != "" && group != "*" && group != "apps") || (kind != "" && kind != "*" && kind != "Deployment") {
			continue
		}
		for key, value := range rule {
			switch key {
			case "group", "kind", "name", "namespace":
				if _, ok := value.(string); !ok {
					return true
				}
			case "jsonPointers":
				pointers, ok := value.([]any)
				if !ok {
					return true
				}
				for _, rawPointer := range pointers {
					pointer, ok := rawPointer.(string)
					if !ok || argoApplicationPointerMayIgnoreReplicas(pointer) {
						return true
					}
				}
			default:
				// Includes jqPathExpressions, managedFieldsManagers and any
				// future/unknown policy mechanism. Never assume it is harmless.
				return true
			}
		}
	}
	return false
}

func argoApplicationPointerMayIgnoreReplicas(pointer string) bool {
	if pointer == "" || pointer == "/" {
		return true
	}
	if !strings.HasPrefix(pointer, "/") {
		return true
	}
	for index := 0; index < len(pointer); index++ {
		if pointer[index] == '~' {
			if index+1 >= len(pointer) || (pointer[index+1] != '0' && pointer[index+1] != '1') {
				return true
			}
			index++
		}
	}
	return pointer == "/spec" || pointer == "/spec/replicas" || strings.HasPrefix(pointer, "/spec/replicas/")
}

func projectArgoApplicationSnapshotSources(snapshot map[string]any) {
	if raw, exists := snapshot["source"]; exists {
		if source, ok := raw.(map[string]any); ok {
			snapshot["source"] = argoApplicationPublicSource(source)
		} else {
			delete(snapshot, "source")
		}
	}
	if raw, exists := snapshot["sources"]; exists {
		sources := []any{}
		if items, ok := raw.([]any); ok {
			for _, item := range items {
				if source, ok := item.(map[string]any); ok {
					sources = append(sources, argoApplicationPublicSource(source))
				}
			}
		}
		snapshot["sources"] = sources
	}
}

func argoApplicationPublicSource(source map[string]any) map[string]any {
	public := map[string]any{}
	for _, key := range []string{"repoURL", "path", "targetRevision", "chart"} {
		if value, ok := source[key].(string); ok && (key != "repoURL" || argoApplicationPublicURL(value)) {
			public[key] = value
		}
	}
	return public
}

// Repository and cluster identities are public only when they contain no URL
// credentials, query strings or fragments. Omission cannot be mistaken for proof.
func argoApplicationPublicURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && !parsed.ForceQuery &&
		parsed.Fragment == "" && !strings.Contains(value, "#") &&
		(parsed.Scheme == "https" || parsed.Scheme == "http" || parsed.Scheme == "ssh" || parsed.Scheme == "git")
}

func argoApplicationPublicSyncOption(value string) bool {
	key, setting, found := strings.Cut(value, "=")
	if !found {
		return false
	}
	switch key {
	case "CreateNamespace", "PruneLast", "ApplyOutOfSyncOnly", "ServerSideApply", "RespectIgnoreDifferences",
		"FailOnSharedResource", "Validate", "SkipDryRunOnMissingResource", "Replace", "Force", "DisableClientSideApplyMigration":
		return setting == "true" || setting == "false"
	case "PrunePropagationPolicy":
		return setting == "foreground" || setting == "background" || setting == "orphan"
	case "Prune", "Delete":
		return setting == "false" || setting == "confirm"
	default:
		return false
	}
}

func (h *Handler) readArgoApplications(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	var dynamicErr error
	if h.k8sClient.DynamicClient != nil {
		gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
		namespace := operationNamespace(req, "argocd")
		resources, err := h.readDynamicResources(ctx, namespace, operationTarget(req), gvr)
		if err == nil {
			return gin.H{"namespace": namespace, "applications": resources, "count": len(resources)}, nil
		}
		dynamicErr = err
	}
	if h.k8sClient.Clientset == nil {
		if dynamicErr != nil {
			return nil, dynamicErr
		}
		return nil, fmt.Errorf("kubernetes typed client is not configured on switchyard-api")
	}

	namespace := operationNamespace(req, "default")
	deployments, err := h.k8sClient.ListDeployments(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := make([]gin.H, 0, len(deployments))
	target := operationTarget(req)
	for _, deployment := range deployments {
		if target != "" && deployment.Name != target {
			continue
		}
		desired := int32(1)
		if deployment.Spec.Replicas != nil {
			desired = *deployment.Spec.Replicas
		}
		out = append(out, gin.H{
			"name":       deployment.Name,
			"namespace":  deployment.Namespace,
			"desired":    desired,
			"ready":      deployment.Status.ReadyReplicas,
			"available":  deployment.Status.AvailableReplicas,
			"updated":    deployment.Status.UpdatedReplicas,
			"generation": deployment.Generation,
			"observed":   deployment.Status.ObservedGeneration,
			"fallback":   "deployment-status",
		})
	}
	return gin.H{"namespace": namespace, "applications": out, "count": len(out)}, nil
}

func (h *Handler) readArgoApplicationDrift(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	namespace := operationNamespace(req, "argocd")
	target := operationTarget(req)
	namespaceable := h.k8sClient.DynamicClient.Resource(gvr)
	var resource dynamic.ResourceInterface
	if namespace != "" {
		resource = namespaceable.Namespace(namespace)
	} else {
		resource = namespaceable
	}

	var items []unstructured.Unstructured
	if target != "" {
		app, err := resource.Get(ctx, target, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		items = []unstructured.Unstructured{*app}
	} else {
		list, err := resource.List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		items = list.Items
	}

	apps := make([]gin.H, 0, len(items))
	driftedCount := 0
	driftedResources := 0
	for _, item := range items {
		summary, resourceDriftCount := argoApplicationDriftSummary(item)
		driftedResources += resourceDriftCount
		if drifted, _ := summary["drifted"].(bool); drifted {
			driftedCount++
		}
		apps = append(apps, summary)
	}
	sort.Slice(apps, func(left, right int) bool {
		return fmt.Sprint(apps[left]["name"]) < fmt.Sprint(apps[right]["name"])
	})

	return gin.H{
		"namespace":        namespace,
		"target":           target,
		"applications":     apps,
		"count":            len(apps),
		"driftedCount":     driftedCount,
		"driftedResources": driftedResources,
	}, nil
}

func argoApplicationDriftSummary(app unstructured.Unstructured) (gin.H, int) {
	syncStatus, _, _ := unstructured.NestedString(app.Object, "status", "sync", "status")
	if syncStatus == "" {
		syncStatus = "Unknown"
	}
	revision, _, _ := unstructured.NestedString(app.Object, "status", "sync", "revision")
	healthStatus, _, _ := unstructured.NestedString(app.Object, "status", "health", "status")
	comparedTo, _, _ := unstructured.NestedMap(app.Object, "status", "sync", "comparedTo")
	// Drift is another public read surface for the same Argo source snapshot.
	// Retain destination and comparison evidence without private renderer inputs.
	projectArgoApplicationSnapshotSources(comparedTo)
	resources, driftedResources := argoApplicationResourceDrift(app)
	conditions := argoApplicationConditions(app)
	drifted := !strings.EqualFold(syncStatus, "Synced") || driftedResources > 0 || len(conditions) > 0

	summary := gin.H{
		"name":              app.GetName(),
		"namespace":         app.GetNamespace(),
		"syncStatus":        syncStatus,
		"healthStatus":      healthStatus,
		"revision":          revision,
		"comparedTo":        comparedTo,
		"drifted":           drifted,
		"driftedResources":  driftedResources,
		"resources":         resources,
		"conditions":        conditions,
		"conditionCount":    len(conditions),
		"resourceSyncCount": len(resources),
	}
	return summary, driftedResources
}

func argoApplicationResourceDrift(app unstructured.Unstructured) ([]gin.H, int) {
	rawResources, ok, _ := unstructured.NestedSlice(app.Object, "status", "resources")
	if !ok {
		return []gin.H{}, 0
	}
	resources := make([]gin.H, 0, len(rawResources))
	driftedCount := 0
	for _, raw := range rawResources {
		resource, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		syncStatus := mapStringValue(resource, "status")
		requiresPruning := mapBoolValue(resource, "requiresPruning")
		healthStatus := ""
		if health, ok := resource["health"].(map[string]any); ok {
			healthStatus = mapStringValue(health, "status")
		}
		drifted := requiresPruning || (syncStatus != "" && !strings.EqualFold(syncStatus, "Synced"))
		if drifted {
			driftedCount++
		}
		summary := gin.H{
			"group":           mapStringValue(resource, "group"),
			"kind":            mapStringValue(resource, "kind"),
			"namespace":       mapStringValue(resource, "namespace"),
			"name":            mapStringValue(resource, "name"),
			"syncStatus":      syncStatus,
			"healthStatus":    healthStatus,
			"requiresPruning": requiresPruning,
			"drifted":         drifted,
		}
		if hook := mapStringValue(resource, "hook"); hook != "" {
			summary["hook"] = hook
		}
		resources = append(resources, summary)
	}
	sort.Slice(resources, func(left, right int) bool {
		leftKey := fmt.Sprintf("%s/%s/%s", resources[left]["kind"], resources[left]["namespace"], resources[left]["name"])
		rightKey := fmt.Sprintf("%s/%s/%s", resources[right]["kind"], resources[right]["namespace"], resources[right]["name"])
		return leftKey < rightKey
	})
	return resources, driftedCount
}

func argoApplicationConditions(app unstructured.Unstructured) []gin.H {
	rawConditions, ok, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	if !ok {
		return []gin.H{}
	}
	conditions := make([]gin.H, 0, len(rawConditions))
	for _, raw := range rawConditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		conditions = append(conditions, gin.H{
			"type":               mapStringValue(condition, "type"),
			"message":            mapStringValue(condition, "message"),
			"lastTransitionTime": mapStringValue(condition, "lastTransitionTime"),
		})
	}
	sort.Slice(conditions, func(left, right int) bool {
		return fmt.Sprint(conditions[left]["type"]) < fmt.Sprint(conditions[right]["type"])
	})
	return conditions
}

func (h *Handler) readPods(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	return h.readPodsInNamespace(ctx, operationNamespace(req, "default"), req, "", true)
}

func (h *Handler) readPodsInNamespace(ctx context.Context, namespace string, req operatorOperationRequest, labelSelector string, includeInitDiagnostics bool) (gin.H, error) {
	pods, err := h.k8sClient.ListPods(ctx, namespace, labelSelector)
	if err != nil {
		return nil, err
	}
	target := operationTarget(req)
	out := make([]gin.H, 0, len(pods.Items))
	for _, pod := range pods.Items {
		if !podMatchesTarget(pod, target) {
			continue
		}
		restarts := int32(0)
		containers := make([]gin.H, 0, len(pod.Status.ContainerStatuses))
		for _, status := range pod.Status.ContainerStatuses {
			restarts += status.RestartCount
			container := gin.H{
				"name":         status.Name,
				"ready":        status.Ready,
				"restartCount": status.RestartCount,
				"image":        status.Image,
			}
			if status.ImageID != "" {
				container["imageID"] = status.ImageID
			}
			if state := containerStatusState(status.State); len(state) > 0 {
				container["state"] = state
			}
			if previous := containerStatusState(status.LastTerminationState); len(previous) > 0 {
				container["lastTerminationState"] = previous
			}
			containers = append(containers, container)
		}
		summary := gin.H{
			"name":       pod.Name,
			"namespace":  pod.Namespace,
			"phase":      pod.Status.Phase,
			"node":       pod.Spec.NodeName,
			"restarts":   restarts,
			"containers": containers,
			"conditions": pod.Status.Conditions,
		}
		if includeInitDiagnostics {
			if pod.Status.Reason != "" {
				summary["reason"] = pod.Status.Reason
			}
			if len(pod.Status.InitContainerStatuses) > 0 {
				summary["initContainers"] = initContainerDiagnostics(pod.Status.InitContainerStatuses)
			}
		}
		out = append(out, summary)
	}
	sort.Slice(out, func(left, right int) bool {
		return fmt.Sprint(out[left]["name"]) < fmt.Sprint(out[right]["name"])
	})
	return gin.H{"namespace": namespace, "target": target, "pods": out, "count": len(out)}, nil
}

func initContainerDiagnostics(statuses []corev1.ContainerStatus) []gin.H {
	containers := make([]gin.H, 0, len(statuses))
	for _, status := range statuses {
		container := gin.H{
			"name":         status.Name,
			"ready":        status.Ready,
			"restartCount": status.RestartCount,
		}
		// Init containers can write arbitrary output to their termination log.
		// Keep that text behind the existing container-scoped log operation.
		if state := containerStatusState(status.State); len(state) > 0 {
			delete(state, "message")
			container["state"] = state
		}
		if previous := containerStatusState(status.LastTerminationState); len(previous) > 0 {
			delete(previous, "message")
			container["lastTerminationState"] = previous
		}
		containers = append(containers, container)
	}
	return containers
}

func containerStatusState(state corev1.ContainerState) gin.H {
	if state.Waiting != nil {
		return gin.H{
			"state":   "waiting",
			"reason":  state.Waiting.Reason,
			"message": state.Waiting.Message,
		}
	}
	if state.Terminated != nil {
		return gin.H{
			"state":      "terminated",
			"reason":     state.Terminated.Reason,
			"message":    state.Terminated.Message,
			"exitCode":   state.Terminated.ExitCode,
			"finishedAt": state.Terminated.FinishedAt,
		}
	}
	if state.Running != nil {
		return gin.H{
			"state":     "running",
			"startedAt": state.Running.StartedAt,
		}
	}
	return gin.H{}
}

func (h *Handler) readPodLogs(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	namespace := operationNamespace(req, "default")
	target := operationTarget(req)
	if target == "" {
		return nil, fmt.Errorf("target pod name is required for pods.logs")
	}
	tailLines, err := operatorLogInt64Arg(req.Args, "tailLines", 400, 5000)
	if err != nil {
		return nil, err
	}
	limitBytes, err := operatorLogInt64Arg(req.Args, "limitBytes", 262144, 2*1024*1024)
	if err != nil {
		return nil, err
	}
	container := strings.TrimSpace(req.Args["container"])
	logs, err := h.k8sClient.GetPodLogsWithOptions(ctx, target, namespace, container, tailLines, limitBytes)
	if err != nil {
		return nil, err
	}
	return gin.H{"namespace": namespace, "pod": target, "container": container, "tailLines": tailLines, "limitBytes": limitBytes, "logs": logs}, nil
}

func operatorLogInt64Arg(args map[string]string, key string, defaultValue, maxValue int64) (int64, error) {
	raw := strings.TrimSpace(args[key])
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	if maxValue > 0 && value > maxValue {
		return maxValue, nil
	}
	return value, nil
}

func (h *Handler) readCronJobs(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	namespace := operationNamespace(req, "default")
	target := operationTarget(req)

	var items []gin.H
	if target != "" {
		cronJob, err := h.opsKubeClient().BatchV1().CronJobs(namespace).Get(ctx, target, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		items = []gin.H{cronJobSummary(cronJob.Name, cronJob.Namespace, cronJob.Labels, cronJob.Spec.Schedule, cronJob.Spec.Suspend, cronJob.Status.Active, cronJob.Status.LastScheduleTime, cronJob.Status.LastSuccessfulTime)}
	} else {
		list, err := h.opsKubeClient().BatchV1().CronJobs(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		items = make([]gin.H, 0, len(list.Items))
		for _, cronJob := range list.Items {
			items = append(items, cronJobSummary(cronJob.Name, cronJob.Namespace, cronJob.Labels, cronJob.Spec.Schedule, cronJob.Spec.Suspend, cronJob.Status.Active, cronJob.Status.LastScheduleTime, cronJob.Status.LastSuccessfulTime))
		}
	}
	sort.Slice(items, func(left, right int) bool {
		return fmt.Sprint(items[left]["name"]) < fmt.Sprint(items[right]["name"])
	})
	return gin.H{"namespace": namespace, "target": target, "cronJobs": items, "count": len(items)}, nil
}

func cronJobSummary(name, namespace string, labels map[string]string, schedule string, suspend *bool, activeRefs []corev1.ObjectReference, lastScheduleTime, lastSuccessfulTime *metav1.Time) gin.H {
	active := make([]string, 0, len(activeRefs))
	for _, ref := range activeRefs {
		active = append(active, ref.Name)
	}
	suspended := false
	if suspend != nil {
		suspended = *suspend
	}
	out := gin.H{
		"name":        name,
		"namespace":   namespace,
		"labels":      labels,
		"schedule":    schedule,
		"suspended":   suspended,
		"active":      active,
		"activeCount": len(active),
	}
	if lastScheduleTime != nil {
		out["lastScheduleTime"] = lastScheduleTime.Time.Format(time.RFC3339)
	}
	if lastSuccessfulTime != nil {
		out["lastSuccessfulTime"] = lastSuccessfulTime.Time.Format(time.RFC3339)
	}
	return out
}

func (h *Handler) readPVCs(ctx context.Context, req operatorOperationRequest) (gin.H, error) {
	namespace := operationNamespace(req, "default")
	list, err := h.k8sClient.Clientset.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	target := operationTarget(req)
	out := make([]gin.H, 0, len(list.Items))
	for _, pvc := range list.Items {
		if target != "" && pvc.Name != target {
			continue
		}
		storageClass := ""
		if pvc.Spec.StorageClassName != nil {
			storageClass = *pvc.Spec.StorageClassName
		}
		out = append(out, gin.H{
			"name":         pvc.Name,
			"namespace":    pvc.Namespace,
			"phase":        pvc.Status.Phase,
			"volume":       pvc.Spec.VolumeName,
			"storageClass": storageClass,
			"capacity":     pvc.Status.Capacity.Storage().String(),
		})
	}
	return gin.H{"namespace": namespace, "target": target, "pvcs": out, "count": len(out)}, nil
}

func (h *Handler) readPVs(ctx context.Context) (gin.H, error) {
	list, err := h.k8sClient.Clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]gin.H, 0, len(list.Items))
	for _, pv := range list.Items {
		storageClass := pv.Spec.StorageClassName
		claim := ""
		if pv.Spec.ClaimRef != nil {
			claim = fmt.Sprintf("%s/%s", pv.Spec.ClaimRef.Namespace, pv.Spec.ClaimRef.Name)
		}
		out = append(out, gin.H{
			"name":         pv.Name,
			"phase":        pv.Status.Phase,
			"claim":        claim,
			"storageClass": storageClass,
			"capacity":     pv.Spec.Capacity.Storage().String(),
		})
	}
	return gin.H{"volumes": out, "count": len(out)}, nil
}

func podMatchesTarget(pod corev1.Pod, target string) bool {
	if target == "" {
		return true
	}
	if pod.Name == target || strings.Contains(pod.Name, target) {
		return true
	}
	return pod.Labels["app"] == target || pod.Labels["app.kubernetes.io/name"] == target
}
