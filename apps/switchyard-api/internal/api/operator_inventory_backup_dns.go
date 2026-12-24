package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type backupDNSInventory struct {
	ObservedAt string          `json:"observed_at"`
	Present    map[string]bool `json:"present"`
	Pods       int             `json:"pods"`
	AllAbsent  bool            `json:"all_absent"`
}

// Use fixed metadata-only lists. A missing API or namespace error must never
// be interpreted as a missing object. Terminating resources still count.
func readBackupDNS(ctx context.Context, client kubernetes.Interface) (backupDNSInventory, error) {
	const rehearsal = "backup-dns-rehearsal"
	const allowed = "backup-dns-allowed"
	const control = "backup-dns-control"
	var empty backupDNSInventory
	seen := backupDNSInventory{Present: make(map[string]bool), AllAbsent: true}
	for _, target := range []struct {
		api                 rest.Interface
		resource, name, key string
	}{
		{client.BatchV1().RESTClient(), "jobs", allowed, "allowed_job"},
		{client.BatchV1().RESTClient(), "jobs", control, "control_job"},
		{client.CoreV1().RESTClient(), "configmaps", rehearsal, "config_map"},
		{client.NetworkingV1().RESTClient(), "networkpolicies", rehearsal, "network_policy"},
		{client.CoreV1().RESTClient(), "pods", "", ""},
	} {
		items, err := fixedBackupMetadata(ctx, target.api, target.resource, target.name)
		if err != nil {
			return empty, err
		}
		for _, item := range items {
			if target.name != "" {
				continue
			}
			_, labelled := item.Labels["enclii.dev/backup-dns-rehearsal"]
			matched := labelled || strings.HasPrefix(item.Name, "backup-dns-")
			for _, owner := range item.OwnerReferences {
				if owner.Kind == "Job" && (owner.Name == allowed || owner.Name == control) {
					matched = true
				}
			}
			if matched {
				seen.Pods++
			}
		}
		if target.key != "" {
			seen.Present[target.key] = len(items) > 0
			seen.AllAbsent = seen.AllAbsent && len(items) == 0
		}
	}
	seen.AllAbsent = seen.AllAbsent && seen.Pods == 0
	seen.ObservedAt = time.Now().UTC().Format(time.RFC3339)
	return seen, nil
}

func fixedBackupMetadata(ctx context.Context, client rest.Interface, resource, name string) ([]metav1.PartialObjectMetadata, error) {
	if client == nil {
		return nil, errors.New("inventory client unavailable")
	}
	req := client.Get().Namespace("data").Resource(resource).
		SetHeader("Accept", "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1")
	if name != "" {
		req.Param("fieldSelector", "metadata.name="+name)
	}
	raw, err := req.DoRaw(ctx)
	if err != nil {
		return nil, err
	}
	// Kubernetes may encode an empty metadata list as explicit null.
	// A missing items field is not an observation.
	var list struct {
		metav1.TypeMeta
		metav1.ListMeta `json:"metadata"`
		Items           json.RawMessage `json:"items"`
	}
	var items []metav1.PartialObjectMetadata
	if err = json.Unmarshal(raw, &list); err != nil || list.Kind != "PartialObjectMetadataList" ||
		list.APIVersion != "meta.k8s.io/v1" || list.ResourceVersion == "" || list.Continue != "" ||
		json.Unmarshal(list.Items, &items) != nil || (list.RemainingItemCount != nil && *list.RemainingItemCount != 0) {
		return nil, errors.New("incomplete metadata inventory")
	}
	for _, item := range items {
		if item.Namespace != "data" || item.Name == "" || item.UID == "" {
			return nil, errors.New("invalid object metadata")
		}

		if name != "" && (item.Name != name || len(items) != 1) {
			return nil, errors.New("unexpected inventory result")
		}
	}
	return items, nil
}
