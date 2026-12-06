package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	yamlv3 "gopkg.in/yaml.v3"
)

// Guard: Longhorn's backup-store poll interval is declared, with one value, in
// the two files that carry Longhorn's Helm values, and switchyard-api can read
// the backup store but never write to it.
//
// Until 2026-12-05 no file set backupstorePollInterval, so Longhorn polled the
// off-site backup store every 300 seconds (its default). Every poll lists
// every backup volume in the store, attached or not, and an object store bills
// each listing. The interval is now explicit.
//
//   - infra/argocd/apps/storage.yaml holds the Argo Application's INLINE Helm
//     values. This is the copy that is deployed (valueFiles is empty).
//   - infra/helm/longhorn/values.yaml is the documented copy for a manual
//     install.
//
// A value changed in only one of them is a silent no-op or a wrong document.
const longhornPollIntervalHelmKey = "backupstorePollInterval"

func longhornDeployedDefaultSettings(t *testing.T) map[string]any {
	t.Helper()
	for _, doc := range namedArgoReadDocs(t, "infra/argocd/apps/storage.yaml") {
		if doc["kind"] != "Application" || namedArgoReadMap(doc["metadata"])["name"] != "longhorn" {
			continue
		}
		helm := namedArgoReadMap(namedArgoReadMap(namedArgoReadMap(doc["spec"])["source"])["helm"])
		files, _ := helm["valueFiles"].([]any)
		require.Empty(t, files, "the Application deploys its inline values only")
		var values map[string]any
		require.NoError(t, yamlv3.Unmarshal([]byte(helm["values"].(string)), &values))
		return namedArgoReadMap(values["defaultSettings"])
	}
	t.Fatal("no longhorn Application in infra/argocd/apps/storage.yaml")
	return nil
}

func TestLonghornBackupPollIntervalIsExplicitWhereItIsDeployed(t *testing.T) {
	settings := longhornDeployedDefaultSettings(t)
	value, ok := settings[longhornPollIntervalHelmKey].(int)
	require.True(t, ok, "without this key, as whole seconds, Longhorn polls the backup store every %d seconds", longhornPollIntervalDefaultSeconds)
	assert.GreaterOrEqual(t, value, 0, "0 disables polling; Longhorn refuses a negative interval")
}

func TestBothCopiesOfTheLonghornBackupValuesAgree(t *testing.T) {
	deployed := longhornDeployedDefaultSettings(t)
	docs := namedArgoReadDocs(t, "infra/helm/longhorn/values.yaml")
	require.Len(t, docs, 1)
	documented := namedArgoReadMap(docs[0]["defaultSettings"])
	// The keys that decide how Longhorn talks to the backup store travel together.
	for _, key := range []string{longhornPollIntervalHelmKey, "backupTarget", "backupTargetCredentialSecret", "backupConcurrentLimit"} {
		assert.Equal(t, deployed[key], documented[key], key)
	}
}

func TestSwitchyardReadsTheLonghornBackupStoreAndCannotWriteToIt(t *testing.T) {
	want := map[string]bool{"backuptargets": true, "backupvolumes": true, "backups": true, "recurringjobs": true}
	read := map[string]bool{"get": true, "list": true, "watch": true}
	seen := map[string]bool{}
	for _, doc := range namedArgoReadDocs(t, "infra/k8s/base/rbac.yaml") {
		if doc["kind"] != "ClusterRole" || namedArgoReadMap(doc["metadata"])["name"] != "switchyard-api" {
			continue
		}
		rules, _ := doc["rules"].([]any)
		for _, raw := range rules {
			rule := namedArgoReadMap(raw)
			groups, _ := rule["apiGroups"].([]any)
			longhorn := false
			for _, group := range groups {
				longhorn = longhorn || group == "longhorn.io" || group == "*"
			}
			if !longhorn {
				continue
			}
			resources, _ := rule["resources"].([]any)
			verbs, _ := rule["verbs"].([]any)
			for _, resource := range resources {
				name, _ := resource.(string)
				// A wildcard rule reaches the backup resources too.
				covered := []string{name}
				if name == "*" {
					covered = []string{"backuptargets", "backupvolumes", "backups", "recurringjobs"}
				}
				for _, target := range covered {
					if !want[target] {
						continue
					}
					if name != "*" {
						seen[target] = true
					}
					for _, verb := range verbs {
						assert.True(t, read[verb.(string)], "%s: verb %q; deleting a backup volume or a backup deletes off-site data", target, verb)
					}
				}
			}
		}
	}
	assert.Equal(t, want, seen, "the backup-target read needs all four resources")
}
