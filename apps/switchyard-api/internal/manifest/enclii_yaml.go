package manifest

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// EncliiYAML represents the parsed enclii.yaml configuration from a project repo
type EncliiYAML struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   EncliiYAMLMeta `yaml:"metadata"`
	Spec       EncliiYAMLSpec `yaml:"spec"`
}

// EncliiYAMLMeta contains service identification
type EncliiYAMLMeta struct {
	Name    string `yaml:"name"`
	Project string `yaml:"project"`
}

// EncliiYAMLSpec contains the service configuration
type EncliiYAMLSpec struct {
	Domains []EncliiYAMLDomain `yaml:"domains,omitempty"`

	// UnnamedDomains are the `domains` items that declare no hostname. The
	// parser sets them aside so nothing reading Domains meets an empty name.
	UnnamedDomains []UnnamedDomain `yaml:"-" json:"-"`

	Runtime EncliiYAMLRuntime  `yaml:"runtime,omitempty"`
	Headers map[string]string  `yaml:"headers,omitempty"`
	Network *EncliiYAMLNetwork `yaml:"network,omitempty"`
	Status  *EncliiYAMLStatus  `yaml:"status,omitempty"`
}

// EncliiYAMLNetwork declares the network policy requirements for a project's services.
// During onboarding, this is used to auto-generate Kubernetes NetworkPolicy resources.
type EncliiYAMLNetwork struct {
	Services  []EncliiYAMLNetworkService  `yaml:"services,omitempty"`
	Custom    []EncliiYAMLCustomRule      `yaml:"custom,omitempty"`
	Databases []EncliiYAMLNetworkDatabase `yaml:"databases,omitempty"`
}

// EncliiYAMLNetworkService declares network requirements for a single pod/service.
type EncliiYAMLNetworkService struct {
	Name    string   `yaml:"name"`              // pod app label value
	Label   string   `yaml:"label,omitempty"`   // label key, default "app"
	Port    int      `yaml:"port"`              // container port for ingress
	Ingress []string `yaml:"ingress,omitempty"` // ["cloudflare-tunnel"]
	Egress  []string `yaml:"egress,omitempty"`  // ["dns","https","postgres","redis","http","janua","selva","pgbouncer","telemetry"]
}

// EncliiYAMLNetworkDatabase declares a CloudNativePG cluster that the project
// runs in its own namespace. The access every such cluster needs (its operator,
// monitoring, the Kubernetes API) follows from the name.
type EncliiYAMLNetworkDatabase struct {
	Name    string   `yaml:"name"`              // name of the Cluster
	Clients []string `yaml:"clients"`           // names in network.services that connect to it
	Backups bool     `yaml:"backups,omitempty"` // it archives to an object store over HTTPS
}

// EncliiYAMLCustomRule declares a custom network policy rule (e.g., intra-namespace proxy).
type EncliiYAMLCustomRule struct {
	Name      string            `yaml:"name"`
	From      map[string]string `yaml:"from,omitempty"` // pod label selector
	To        map[string]string `yaml:"to,omitempty"`   // pod label selector
	Port      int               `yaml:"port"`
	Direction string            `yaml:"direction,omitempty"` // "ingress","egress","both"
}

// EncliiYAMLStatus declares status page registration entries for a project.
type EncliiYAMLStatus struct {
	// Enabled is a pointer because the two ways of not saying `true` mean
	// different things. An explicit `false` is final: nothing is published. An
	// omitted key keeps publishing the entries that are written out. A plain
	// bool read both as false, so the readers could not honour either one
	// without breaking the other, and an explicit `false` was ignored.
	Enabled *bool                   `yaml:"enabled,omitempty"`
	Entries []EncliiYAMLStatusEntry `yaml:"entries,omitempty"`
}

// IsDisabled reports an explicit `enabled: false`. An omitted key and a missing
// `status:` block are not disabled.
func (s *EncliiYAMLStatus) IsDisabled() bool {
	return s != nil && s.Enabled != nil && !*s.Enabled
}

// IsExplicitlyEnabled reports a written `enabled: true`, which is what asks for
// entries to be derived from the domains when none are written out.
func (s *EncliiYAMLStatus) IsExplicitlyEnabled() bool {
	return s != nil && s.Enabled != nil && *s.Enabled
}

// EncliiYAMLStatusEntry represents a single service entry on the status page.
//
// Schema mirrors the deployed `services-config` JSON so the regenerate
// pipeline is a pure projection. Optional fields (href, family, description)
// are preserved when set and omitted otherwise — an unset family lets the UI
// fall back to the "Other" bucket per RFC 0002 S1.
type EncliiYAMLStatusEntry struct {
	Name        string `yaml:"name"`
	URL         string `yaml:"url"`
	Href        string `yaml:"href,omitempty"`
	Group       string `yaml:"group"`
	Family      string `yaml:"family,omitempty"`
	Description string `yaml:"description,omitempty"`
}

// EncliiYAMLDomain represents a custom domain declared in enclii.yaml
type EncliiYAMLDomain struct {
	Name        string `yaml:"name"`           // e.g., "api.qubic.quest"
	Environment string `yaml:"environment"`    // e.g., "production" (defaults to "production")
	TLSEnabled  *bool  `yaml:"tlsEnabled"`     // defaults to true
	Port        int    `yaml:"port,omitempty"` // per-domain port override (defaults to runtime port or 80)

	// External opts the domain into the Cloudflare for SaaS custom-hostname
	// path: the domain owner keeps their registrar and nameservers and only
	// adds a CNAME plus a verification TXT record.
	//
	//   external: true   → always custom hostname (client-owned domain)
	//   external: false  → always zone + CNAME (we control the nameservers)
	//   absent           → auto-detect: zone+CNAME when the apex already has a
	//                      zone in our Cloudflare account, custom hostname
	//                      otherwise (and zone+CNAME as before when the
	//                      fallback origin is not configured)
	External *ExternalFlag `yaml:"external,omitempty"`

	// Service is the service a `kind: Project` manifest declared this hostname
	// under (spec.services[].domains[]). It is set by the parser, never read
	// from a `kind: Service` document, and empty when the manifest carries no
	// per-hostname attribution. Flattening a Project's per-service domains
	// into one list used to throw this away, which left the push reconcile
	// guessing an owner for hostnames the manifest had already attributed.
	Service string `yaml:"-" json:"-"`
}

// ExternalFlag is the parsed `external:` field of a domain.
//
// It exists so a bad value costs one domain instead of the whole file. A plain
// `*bool` makes `external: "true"` a decode error, and a decode error on any
// field aborts ParseEncliiYAML — which drops every domain AND every header in
// the manifest on a log line. The quoted form is accepted (it is what a human
// meant), and anything genuinely unreadable is carried as Invalid so the
// caller can reject that one domain by name.
type ExternalFlag struct {
	// Value is the parsed boolean, or nil when the declared scalar could not
	// be read as one.
	Value *bool
	// Invalid is the literal we could not read. Empty when Value is set.
	Invalid string
}

// UnmarshalYAML accepts a YAML boolean or any scalar strconv.ParseBool
// understands ("true", "True", "TRUE", "1", "t", and their false
// counterparts), plus the YAML 1.1 spellings yes/no/on/off. Never returns an
// error: an unreadable value is recorded, not raised, so the rest of the
// document still parses.
func (f *ExternalFlag) UnmarshalYAML(node *yaml.Node) error {
	if node == nil || node.Kind != yaml.ScalarNode {
		if node != nil {
			f.Invalid = node.Value
		}
		if f.Invalid == "" {
			f.Invalid = "<non-scalar value>"
		}
		return nil
	}

	if node.Tag == "!!null" {
		return nil
	}

	switch strings.ToLower(strings.TrimSpace(node.Value)) {
	case "yes", "on":
		value := true
		f.Value = &value
		return nil
	case "no", "off":
		value := false
		f.Value = &value
		return nil
	}

	parsed, err := strconv.ParseBool(strings.TrimSpace(node.Value))
	if err != nil {
		f.Invalid = node.Value
		return nil
	}
	f.Value = &parsed
	return nil
}

// MarshalYAML renders the flag back as a plain boolean so a round-trip does
// not leak the wrapper struct into a rendered manifest.
func (f ExternalFlag) MarshalYAML() (interface{}, error) {
	if f.Value == nil {
		return nil, nil
	}
	return *f.Value, nil
}

// GetPort returns the effective service port for this domain.
// Priority: domain-level port > runtime port > 80.
func (d *EncliiYAMLDomain) GetPort(runtimePort int) int {
	if d.Port > 0 {
		return d.Port
	}
	if runtimePort > 0 {
		return runtimePort
	}
	return 80
}

// EncliiYAMLRuntime contains runtime configuration
type EncliiYAMLRuntime struct {
	Port int `yaml:"port,omitempty"`
}

// IsTLSEnabled returns whether TLS is enabled, defaulting to true
func (d *EncliiYAMLDomain) IsTLSEnabled() bool {
	if d.TLSEnabled == nil {
		return true
	}
	return *d.TLSEnabled
}

// ExternalOverride returns the explicit `external` setting and whether the
// field was declared at all. Absent (nil) means "auto-detect", which is the
// pre-existing behaviour for every manifest written before this field existed.
//
// A declared-but-unreadable value reports declared=false; callers that care
// must consult ExternalParseFailure first, because guessing a mechanism from a
// value we could not read is exactly the failure this field must not have.
func (d *EncliiYAMLDomain) ExternalOverride() (value bool, declared bool) {
	if d == nil || d.External == nil || d.External.Value == nil {
		return false, false
	}
	return *d.External.Value, true
}

// ExternalParseFailure reports a declared `external:` value that could not be
// read as a boolean, along with the offending literal.
func (d *EncliiYAMLDomain) ExternalParseFailure() (raw string, malformed bool) {
	if d == nil || d.External == nil || d.External.Invalid == "" {
		return "", false
	}
	return d.External.Invalid, true
}

var supportedEncliiAPIVersions = map[string]struct{}{
	"enclii.dev/v1":       {},
	"enclii.madfam.io/v1": {},
}

type encliiYAMLProjectSpec struct {
	Network  *EncliiYAMLNetwork         `yaml:"network,omitempty"`
	Status   *EncliiYAMLStatus          `yaml:"status,omitempty"`
	Services []encliiYAMLProjectService `yaml:"services,omitempty"`
}

type encliiYAMLProjectService struct {
	Name    string                    `yaml:"name"`
	Port    int                       `yaml:"port,omitempty"`
	Domains []encliiYAMLProjectDomain `yaml:"domains,omitempty"`
}

type encliiYAMLProjectDomain struct {
	Host    string `yaml:"host"`
	Primary bool   `yaml:"primary,omitempty"`
}

func validateEncliiYAMLHeader(config *EncliiYAML) error {
	if _, ok := supportedEncliiAPIVersions[config.APIVersion]; !ok {
		return fmt.Errorf("unsupported apiVersion: %s (expected enclii.dev/v1 or enclii.madfam.io/v1)", config.APIVersion)
	}
	switch config.Kind {
	case KindService, KindProject:
	default:
		return fmt.Errorf("unsupported kind: %s (expected Service or Project)", config.Kind)
	}
	return nil
}

// CanonicalHostname renders a declared hostname in the single form the rest of
// the platform stores and compares.
//
// DNS is case-insensitive; Enclii's storage and lookups are not. A manifest
// that spells a host `api.Madfam.io` used to produce a second row, a second
// `WHERE domain = $1` identity and — because Cloudflare returns zone names
// lowercased — a case-exact zone match that missed, reclassifying a MADFAM
// domain as client-owned. Canonicalising at the parse boundary means every
// consumer of Spec.Domains sees one spelling.
//
// The counterpart for HTTP request bodies is canonicalDomain in
// internal/api/domain_validation.go; both are deliberately the same rule.
func CanonicalHostname(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

func applyEncliiYAMLDefaults(config *EncliiYAML) {
	if config.Kind == "Project" && config.Metadata.Project == "" {
		config.Metadata.Project = config.Metadata.Name
	}
	for i := range config.Spec.Domains {
		config.Spec.Domains[i].Name = CanonicalHostname(config.Spec.Domains[i].Name)
		if config.Spec.Domains[i].Environment == "" {
			config.Spec.Domains[i].Environment = "production"
		}
	}
}

func normalizeProjectSpec(config *EncliiYAML, projectSpec encliiYAMLProjectSpec) {
	if projectSpec.Network != nil {
		config.Spec.Network = projectSpec.Network
	}
	if projectSpec.Status != nil {
		config.Spec.Status = projectSpec.Status
	}
	if len(projectSpec.Services) == 0 {
		return
	}
	runtimePort := 0
	for _, svc := range projectSpec.Services {
		for _, d := range svc.Domains {
			if d.Host == "" {
				continue
			}
			domain := EncliiYAMLDomain{
				Name:        d.Host,
				Environment: "production",
				Port:        svc.Port,
				Service:     strings.TrimSpace(svc.Name),
			}
			tls := true
			domain.TLSEnabled = &tls
			config.Spec.Domains = append(config.Spec.Domains, domain)
		}
		if runtimePort == 0 && svc.Port > 0 {
			runtimePort = svc.Port
		}
	}
	if runtimePort > 0 {
		config.Spec.Runtime.Port = runtimePort
	}
}

// ParseEncliiYAML parses an enclii.yaml file and returns the single document a
// whole-manifest caller should read.
//
// For a single-document file that is the document, unchanged. For a
// multi-document file it is the first `kind: Service` document, falling back to
// the first document when the file declares none: a Service document is where
// domains, the network block and status entries live, and returning the Project
// document (which is what a single yaml.Unmarshal used to return for the house
// manifest shape) meant every one of those was invisible.
//
// Callers that need per-service truth must use ParseEncliiYAMLDocuments or
// DocumentForService instead — this function cannot express a manifest that
// declares two surfaces.
func ParseEncliiYAML(content []byte) (*EncliiYAML, error) {
	documents, err := ParseEncliiYAMLDocuments(content)
	if err != nil {
		return nil, err
	}
	if len(documents) == 0 {
		// An empty file used to reach validateEncliiYAMLHeader with a
		// zero-valued config and fail on its apiVersion. Keep that answer.
		return nil, validateEncliiYAMLHeader(&EncliiYAML{})
	}
	return FirstServiceDocument(documents), nil
}

// parseEncliiYAMLDocument parses one decoded YAML document into an EncliiYAML.
func parseEncliiYAMLDocument(node *yaml.Node) (*EncliiYAML, error) {
	var header struct {
		APIVersion string         `yaml:"apiVersion"`
		Kind       string         `yaml:"kind"`
		Metadata   EncliiYAMLMeta `yaml:"metadata"`
		Spec       yaml.Node      `yaml:"spec"`
	}
	if err := node.Decode(&header); err != nil {
		return nil, err
	}

	config := EncliiYAML{
		APIVersion: header.APIVersion,
		Kind:       header.Kind,
		Metadata:   header.Metadata,
	}
	if err := validateEncliiYAMLHeader(&config); err != nil {
		return nil, err
	}

	if header.Kind == KindProject {
		var projectSpec encliiYAMLProjectSpec
		if err := header.Spec.Decode(&projectSpec); err != nil {
			return nil, fmt.Errorf("failed to parse Project spec: %w", err)
		}
		normalizeProjectSpec(&config, projectSpec)
		applyEncliiYAMLDefaults(&config)
		setAsideUnnamedDomains(&config, &header.Spec)
		return &config, nil
	}

	if err := header.Spec.Decode(&config.Spec); err != nil {
		return nil, fmt.Errorf("failed to parse Service spec: %w", err)
	}
	applyEncliiYAMLDefaults(&config)
	setAsideUnnamedDomains(&config, &header.Spec)
	return &config, nil
}

// FetchAndParse fetches enclii.yaml from a GitHub repo and returns the single
// document ParseEncliiYAML would pick. Returns nil (not error) if the file
// doesn't exist — it's optional.
//
// Prefer FetchAndParseDocuments (every document) or FetchAndParseForService
// (the document that declares one named service) for anything that acts per
// service; this function can only ever describe one surface.
func FetchAndParse(ctx context.Context, logger logging.Logger, githubToken, repoFullName, gitSHA string) *EncliiYAML {
	documents := FetchAndParseDocuments(ctx, logger, githubToken, repoFullName, gitSHA)
	config := FirstServiceDocument(documents)
	if config == nil {
		return nil
	}

	if len(config.Spec.Domains) > 0 {
		logger.Info(ctx, "Parsed domains from enclii.yaml",
			logging.String("repo", repoFullName),
			logging.Int("domain_count", len(config.Spec.Domains)))
	}

	if len(config.Spec.Headers) > 0 {
		logger.Info(ctx, "Parsed custom headers from enclii.yaml",
			logging.String("repo", repoFullName),
			logging.Int("header_count", len(config.Spec.Headers)))
	}

	return config
}

// fetchGitHubRawFile fetches raw file content from the GitHub Contents API.
// Returns nil content (not error) if the file doesn't exist (404).
func fetchGitHubRawFile(ctx context.Context, token, owner, repo, path, ref string) ([]byte, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s", owner, repo, path)
	if ref != "" {
		apiURL += "?ref=" + ref
	}

	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, err
	}

	// Request raw content to avoid base64 decoding
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub API request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil // File doesn't exist
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API error: %d", resp.StatusCode)
	}

	// Read up to 64KB (enclii.yaml should be tiny)
	content, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, fmt.Errorf("failed to read file content: %w", err)
	}

	logrus.WithFields(logrus.Fields{
		"repo": owner + "/" + repo,
		"path": path,
		"size": len(content),
	}).Debug("Fetched file content from GitHub")

	return content, nil
}
