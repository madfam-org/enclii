package api

import (
	"testing"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastageretire"
)

type januaRetireRBACRead struct {
	group, resource, verb, namespace, name string
}

// The retirement preflight added no RBAC: every read it issues must already be
// granted to the switchyard-api service account by a reviewed manifest. A new
// read without a matching get/list rule fails here, not in the cluster.
func TestJanuaRetirementPreflightReadsAreGrantedByExistingRBAC(t *testing.T) {
	type grant struct {
		namespace string // "" for a ClusterRole
		rule      map[string]any
	}
	var grants []grant
	for _, path := range []string{
		"infra/k8s/base/rbac.yaml", "infra/k8s/base/switchyard-rbac.yaml",
		"infra/k8s/cross-namespace-rbac/rbac.yaml", "infra/k8s/cross-namespace-rbac/janua-staging.yaml",
		"infra/k8s/cross-namespace-rbac/janua-appproject-admission.yaml",
	} {
		docs := namedArgoReadDocs(t, path)
		bound := map[string]bool{}
		for _, doc := range docs {
			if doc["kind"] != "RoleBinding" && doc["kind"] != "ClusterRoleBinding" {
				continue
			}
			meta, ref := namedArgoReadMap(doc["metadata"]), namedArgoReadMap(doc["roleRef"])
			subjects, _ := doc["subjects"].([]any)
			for _, raw := range subjects {
				subject := namedArgoReadMap(raw)
				if subject["kind"] == "ServiceAccount" && subject["name"] == "switchyard-api" && subject["namespace"] == "enclii" {
					namespace, _ := meta["namespace"].(string)
					if doc["kind"] == "ClusterRoleBinding" {
						namespace = ""
					}
					bound[ref["kind"].(string)+"/"+namespace+"/"+ref["name"].(string)] = true
				}
			}
		}
		for _, doc := range docs {
			meta := namedArgoReadMap(doc["metadata"])
			name, _ := meta["name"].(string)
			namespace, _ := meta["namespace"].(string)
			kind, _ := doc["kind"].(string)
			// A Role counts in its namespace; a ClusterRole only through a
			// ClusterRoleBinding, which grants it in every namespace.
			if !(kind == "Role" && bound["Role/"+namespace+"/"+name]) && !(kind == "ClusterRole" && bound["ClusterRole//"+name]) {
				continue
			}
			rules, _ := doc["rules"].([]any)
			for _, raw := range rules {
				grants = append(grants, grant{namespace: namespace, rule: namedArgoReadMap(raw)})
			}
		}
	}
	allowed := func(read januaRetireRBACRead) bool {
		for _, g := range grants {
			if g.namespace != "" && g.namespace != read.namespace {
				continue
			}
			names := namedArgoReadStrings(g.rule["resourceNames"])
			if namedArgoReadHas(namedArgoReadStrings(g.rule["apiGroups"]), read.group) &&
				namedArgoReadHas(namedArgoReadStrings(g.rule["resources"]), read.resource) &&
				namedArgoReadHas(namedArgoReadStrings(g.rule["verbs"]), read.verb) &&
				(len(names) == 0 || (read.name != "" && namedArgoReadHas(names, read.name))) {
				return true
			}
		}
		return false
	}
	reads := []januaRetireRBACRead{
		{"", "namespaces", "get", "", januastage.Namespace},
		{"networking.k8s.io", "networkpolicies", "list", januastage.Namespace, ""},
		{"admissionregistration.k8s.io", "validatingadmissionpolicies", "get", "", januastage.HeldAppProjectAdmissionName},
		{"admissionregistration.k8s.io", "validatingadmissionpolicybindings", "get", "", januastage.HeldAppProjectAdmissionName},
	}
	for _, coordinate := range januastageretire.Order() {
		reads = append(reads, januaRetireRBACRead{coordinate.Resource.Group, coordinate.Resource.Resource, "get", coordinate.Namespace, coordinate.Name})
	}
	for resource, namespace := range januastageretire.Lists() {
		reads = append(reads, januaRetireRBACRead{resource.Group, resource.Resource, "list", namespace, ""})
	}
	// Negative controls keep the matcher honest: no AppProject list and no
	// AppProject delete are granted.
	for _, read := range []januaRetireRBACRead{
		{"argoproj.io", "appprojects", "list", "argocd", ""},
		{"argoproj.io", "appprojects", "delete", "argocd", januastage.Application},
		{"", "pods/exec", "create", januastage.Namespace, ""},
	} {
		if allowed(read) {
			t.Errorf("matcher unexpectedly grants %s %s in %q", read.verb, read.resource, read.namespace)
		}
	}
	for _, read := range reads {
		if !allowed(read) {
			t.Errorf("switchyard-api lacks %s %s/%s in %q (name %q)", read.verb, read.group, read.resource, read.namespace, read.name)
		}
	}
}
