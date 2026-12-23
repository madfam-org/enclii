package api

import (
	"net/url"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
)

// statusWithdrawals is the set of rows a regenerate must take off the page
// because the project behind them turned its status off.
//
// Regenerate keeps every existing row that no project declares
// (mergePreserveExistingStatusEntries), since much of the page is history that
// no manifest covers yet. An entry under `enabled: false` is undeclared in
// exactly that sense, so without this set it would be kept as legacy for good.
//
// It only ever removes rows that were already on the page. What a project
// declares today, and the core set, always win over it.
type statusWithdrawals struct {
	identities map[string]struct{}
	urls       map[string]struct{}
	hosts      map[string]struct{}
}

func newStatusWithdrawals() *statusWithdrawals {
	return &statusWithdrawals{
		identities: make(map[string]struct{}),
		urls:       make(map[string]struct{}),
		hosts:      make(map[string]struct{}),
	}
}

// addEntry withdraws the row this entry was published as, found by its
// Name+Group identity or by its exact URL when it was renamed since. The entry's
// hostname is not enough: a check may point at a host that others share.
func (w *statusWithdrawals) addEntry(entry statusServiceEntry) {
	if strings.TrimSpace(entry.Name) != "" {
		w.identities[statusEntryIdentity(entry)] = struct{}{}
	}
	if key := statusURLKey(entry.URL); key != "" {
		w.urls[key] = struct{}{}
	}
}

// addDocument withdraws everything a turned-off document may have published:
// the entries it still writes out, and any row on a hostname it declares. The
// hostname matters once the entries are deleted from the manifest too.
func (w *statusWithdrawals) addDocument(document *manifest.EncliiYAML) {
	if document.Spec.Status != nil {
		for _, entry := range document.Spec.Status.Entries {
			w.addEntry(statusEntryFromManifest(entry))
		}
	}
	for _, domain := range document.Spec.Domains {
		if host := manifest.CanonicalHostname(domain.Name); host != "" {
			w.hosts[host] = struct{}{}
		}
	}
}

// covers reports whether an existing row belongs to something turned off.
func (w *statusWithdrawals) covers(entry statusServiceEntry) bool {
	if w == nil {
		return false
	}
	if _, ok := w.identities[statusEntryIdentity(entry)]; ok {
		return true
	}
	if _, ok := w.urls[statusURLKey(entry.URL)]; ok {
		return true
	}
	for _, raw := range []string{entry.URL, entry.Href} {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		if _, ok := w.hosts[strings.ToLower(parsed.Hostname())]; ok {
			return true
		}
	}
	return false
}

func statusURLKey(raw string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
}
