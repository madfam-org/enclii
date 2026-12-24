package manifest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// A web surface whose items are written three ways, beside an API surface that
// is written correctly.
const mixedDomainKeysManifest = `
apiVersion: enclii.dev/v1
kind: Project
metadata:
  name: acme
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-web
  project: acme
spec:
  domains:
    - domain: Acme.Example.test
      tls: true
    - name: www.acme.example.test
    - host: old.acme.example.test
    - environment: staging
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-api
  project: acme
spec:
  domains:
    - name: api.acme.example.test
`

func parseDocuments(t *testing.T, content string) []*EncliiYAML {
	t.Helper()
	documents, err := ParseEncliiYAMLDocuments([]byte(content))
	if err != nil {
		t.Fatalf("ParseEncliiYAMLDocuments() error = %v", err)
	}
	return documents
}

func TestParseSetsAsideDomainItemsWithoutAHostname(t *testing.T) {
	documents := parseDocuments(t, mixedDomainKeysManifest)
	web, api := documents[1], documents[2]

	if got, want := domainNames(web), []string{"www.acme.example.test"}; !reflect.DeepEqual(got, want) {
		t.Errorf("web domains = %q, want %q", got, want)
	}
	if got, want := domainNames(api), []string{"api.acme.example.test"}; !reflect.DeepEqual(got, want) {
		t.Errorf("api domains = %q, want %q", got, want)
	}
	if len(api.Spec.UnnamedDomains) != 0 {
		t.Errorf("api unnamed domains = %+v, want none", api.Spec.UnnamedDomains)
	}

	want := []string{
		"Service/acme-web: spec.domains[0] has no `name`: it says `domain: acme.example.test`, which Enclii does not read here; write `name: acme.example.test`",
		"Service/acme-web: spec.domains[2] has no `name`: it says `host: old.acme.example.test`, which Enclii does not read here; write `name: old.acme.example.test`",
		"Service/acme-web: spec.domains[3] has no `name`, so it declares no hostname",
	}
	if got := UnnamedDomainProblems(documents); !reflect.DeepEqual(got, want) {
		t.Errorf("problems =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestParseUnnamedDomainShapes(t *testing.T) {
	const service = "apiVersion: enclii.dev/v1\nkind: Service\nmetadata:\n  name: web\nspec:\n"

	for name, tc := range map[string]struct {
		content string
		named   []string
		problem string
	}{
		"a name wins over another key": {
			content: service + "  domains:\n    - name: a.example.test\n      domain: b.example.test\n",
			named:   []string{"a.example.test"},
		},
		"an empty name falls through to the other key": {
			content: service + "  domains:\n    - name: \"\"\n      domain: b.example.test\n",
			problem: "`domain: b.example.test`",
		},
		"a blank name is no name": {
			content: service + "  domains:\n    - name: \"  \"\n",
			problem: "spec.domains[0] has no `name`, so it declares no hostname",
		},
		"a hostname that is not a scalar is not quoted back": {
			content: service + "  domains:\n    - domain: [b.example.test]\n",
			problem: "spec.domains[0] has no `name`, so it declares no hostname",
		},
		"an aliased name is a name": {
			content: service + "  headers:\n    X-Host: &h a.example.test\n  domains:\n    - name: *h\n",
			named:   []string{"a.example.test"},
		},
		"no domains at all": {
			content: service + "  runtime:\n    port: 80\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			documents := parseDocuments(t, tc.content)
			if got := domainNames(documents[0]); strings.Join(got, ",") != strings.Join(tc.named, ",") {
				t.Errorf("domains = %q, want %q", got, tc.named)
			}
			problems := UnnamedDomainProblems(documents)
			if tc.problem == "" {
				if len(problems) != 0 {
					t.Errorf("problems = %q, want none", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.Contains(problems[0], tc.problem) {
				t.Errorf("problems = %q, want one containing %q", problems, tc.problem)
			}
		})
	}
}

// A Project document reads `host:`. An item written with `name:` or `domain:`
// used to be skipped there without a word.
func TestParseReportsAProjectDomainWithoutAHost(t *testing.T) {
	documents := parseDocuments(t, `
apiVersion: enclii.dev/v1
kind: Project
metadata:
  name: acme
spec:
  services:
    - name: worker
    - name: web
      port: 3000
      domains:
        - host: acme.example.test
        - name: www.acme.example.test
`)

	if got, want := domainNames(documents[0]), []string{"acme.example.test"}; !reflect.DeepEqual(got, want) {
		t.Errorf("domains = %q, want %q", got, want)
	}
	want := []string{"Project/acme: spec.services[1].domains[1] has no `host`: it says `name: www.acme.example.test`, which Enclii does not read here; write `host: www.acme.example.test`"}
	if got := UnnamedDomainProblems(documents); !reflect.DeepEqual(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
}

type warningRecorder struct {
	logging.Logger
	warnings []string
}

func (r *warningRecorder) Info(context.Context, string, ...logging.Field) {}

func (r *warningRecorder) Warn(_ context.Context, message string, fields ...logging.Field) {
	for _, field := range fields {
		if value, ok := field.Value.(string); ok {
			message += "\n" + field.Key + "=" + value
		}
	}
	r.warnings = append(r.warnings, message)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// The push reconcile and the status regenerate have no response to put this in,
// so the fetch they share logs it, once per manifest, naming each item.
func TestFetchAndParseDocumentsWarnsAboutDomainItemsWithoutAHostname(t *testing.T) {
	content := mixedDomainKeysManifest
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		_, _ = io.WriteString(recorder, content)
		return recorder.Result(), nil
	})

	logger := &warningRecorder{}
	if got := len(FetchAndParseDocuments(context.Background(), logger, "", "example-org/acme", "HEAD")); got != 3 {
		t.Fatalf("documents = %d, want 3", got)
	}
	if len(logger.warnings) != 1 {
		t.Fatalf("warnings = %q, want one", logger.warnings)
	}
	for _, want := range []string{"repo=example-org/acme", "Service/acme-web: spec.domains[0]", "domain: acme.example.test", "spec.domains[3]"} {
		if !strings.Contains(logger.warnings[0], want) {
			t.Errorf("warning = %q, want it to contain %q", logger.warnings[0], want)
		}
	}

	content = strings.NewReplacer("domain: Acme", "name: Acme", "- host:", "- name:", "- environment: staging", "- name: s.example.test").Replace(content)
	logger.warnings = nil
	FetchAndParseDocuments(context.Background(), logger, "", "example-org/acme", "HEAD")
	if len(logger.warnings) != 0 {
		t.Errorf("warnings for a correct manifest = %q, want none", logger.warnings)
	}
}
