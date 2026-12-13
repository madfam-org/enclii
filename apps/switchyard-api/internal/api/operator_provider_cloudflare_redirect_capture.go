package api

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// What a redirect would capture, and where it may send traffic.
//
// A Redirect Rule answers every request whose host it matches, before any
// origin is contacted. So a rule written for the wrong host, or with
// include_subdomains on a zone that serves real names, takes those names off
// the air for every visitor at once. The plan therefore names what the rule
// would capture and refuses live hosts:
//
//   - a hostname an Enclii service declares (a custom domain or a junction)
//     is refused outright; no flag overrides it, because a service host is
//     moved by changing the service, not by redirecting it at the edge;
//   - a DNS record the match would capture that is not a placeholder is
//     refused unless the caller passes allow_live_records;
//   - the destination must be an https URL with a hostname (no port, no IP
//     literal) in a zone the provider credential can see.
//
// Every input here is read, never assumed: an unreadable DNS list, zone list
// or service registry stops the plan (unknown is not empty).

// Reason codes for the refusals in this file.
const (
	cloudflareRedirectRefusalDeclaredHostname = "declared_service_hostname"
	cloudflareRedirectRefusalLiveRecords      = "live_records_captured"
	cloudflareRedirectRefusalDestination      = "destination_not_allowed"
)

// cloudflareRedirectCapturedRecord is one DNS record that brings requests the
// rule would match to the edge.
type cloudflareRedirectCapturedRecord struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	// Placeholder is true for an A or AAAA record whose address is in a
	// documentation range or the discard prefix: a record that exists only so
	// the name resolves to the edge, and serves nothing of its own.
	Placeholder bool `json:"placeholder"`
}

// cloudflareRedirectCapture is what the rule's match would take over, as read
// from the service registry and the zone.
type cloudflareRedirectCapture struct {
	// DeclaredHostnames are the names Enclii services declare that the match
	// covers.
	DeclaredHostnames []string
	// Records are the zone's address records the match covers.
	Records []cloudflareRedirectCapturedRecord
}

// LiveRecords returns the captured records that are not placeholders.
func (c cloudflareRedirectCapture) LiveRecords() []cloudflareRedirectCapturedRecord {
	live := []cloudflareRedirectCapturedRecord{}
	for _, record := range c.Records {
		if !record.Placeholder {
			live = append(live, record)
		}
	}
	return live
}

// cloudflareRedirectPlaceholderNets are the ranges an address record may point
// at without serving anything: the three IPv4 documentation ranges (RFC 5737),
// the IPv6 documentation prefix (RFC 3849) and the IPv6 discard prefix
// (RFC 6666).
var cloudflareRedirectPlaceholderNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "100::/64"} {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		nets = append(nets, network)
	}
	return nets
}()

// cloudflareRedirectRecordIsPlaceholder reports whether a record serves
// nothing of its own. Only A and AAAA records can be placeholders; a CNAME
// always points at something.
func cloudflareRedirectRecordIsPlaceholder(recordType, content string) bool {
	recordType = strings.ToUpper(recordType)
	if recordType != "A" && recordType != "AAAA" {
		return false
	}
	ip := net.ParseIP(strings.TrimSpace(content))
	if ip == nil {
		return false
	}
	if (recordType == "A") != (ip.To4() != nil) {
		return false
	}
	for _, network := range cloudflareRedirectPlaceholderNets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// cloudflareRedirectCapturedRecordTypes are the record types that bring an
// HTTP request to the edge. Other types (MX, TXT, NS, CAA, ...) are not
// requests a Redirect Rule answers, so they are not captured.
var cloudflareRedirectCapturedRecordTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true}

// cloudflareRedirectRecordNameCaptured reports whether a request for a record
// name would be matched by the intent's rule. A wildcard record "*.parent"
// stands for names the rule may match: it is captured when it covers host
// itself, or with include_subdomains when it sits under host.
func cloudflareRedirectRecordNameCaptured(intent cloudflareRedirectIntent, name string) bool {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if name == intent.Host {
		return true
	}
	if intent.IncludeSubdomains && strings.HasSuffix(name, "."+intent.Host) {
		return true
	}
	if strings.HasPrefix(name, "*.") && strings.HasSuffix(intent.Host, name[1:]) {
		return true
	}
	return false
}

// cloudflareRedirectCapturedRecords selects, from a whole-zone DNS listing,
// the address records whose names the rule would match, in name order.
func cloudflareRedirectCapturedRecords(intent cloudflareRedirectIntent, records []cloudflare.DNSRecord) []cloudflareRedirectCapturedRecord {
	captured := []cloudflareRedirectCapturedRecord{}
	for _, record := range records {
		recordType := strings.ToUpper(record.Type)
		if !cloudflareRedirectCapturedRecordTypes[recordType] || !cloudflareRedirectRecordNameCaptured(intent, record.Name) {
			continue
		}
		captured = append(captured, cloudflareRedirectCapturedRecord{
			Name:        strings.ToLower(record.Name),
			Type:        recordType,
			Content:     record.Content,
			Proxied:     record.Proxied,
			Placeholder: cloudflareRedirectRecordIsPlaceholder(recordType, record.Content),
		})
	}
	sort.SliceStable(captured, func(i, j int) bool {
		if captured[i].Name != captured[j].Name {
			return captured[i].Name < captured[j].Name
		}
		return captured[i].Type < captured[j].Type
	})
	return captured
}

// cloudflareRedirectDestinationProblem returns why a normalized destination
// may not be redirected to, or "" when it may: it must be https, name a host
// rather than an IP address, and carry no port.
func cloudflareRedirectDestinationProblem(to string) string {
	parsed, err := url.Parse(to)
	if err != nil {
		return fmt.Sprintf("to %q is not a URL: %v", to, err)
	}
	if parsed.Scheme != "https" {
		return fmt.Sprintf("to %q must be an https URL", to)
	}
	if parsed.Port() != "" {
		return fmt.Sprintf("to %q must not name a port", to)
	}
	host := parsed.Hostname()
	if net.ParseIP(host) != nil {
		return fmt.Sprintf("to %q must name a hostname, not an IP address", to)
	}
	if !cloudflareRedirectHostPattern.MatchString(host) {
		return fmt.Sprintf("to %q must name a fully qualified hostname", to)
	}
	return ""
}

// cloudflareRedirectDeclaredHostnames lists the hostnames Enclii services
// declare that the intent's rule would match: custom domains and junction
// domains equal to the host, a declared wildcard covering it, and with
// include_subdomains every declared name under it.
//
// Unavailable repositories are an error, never an empty answer.
func (h *Handler) cloudflareRedirectDeclaredHostnames(ctx context.Context, host string, includeSubdomains bool) ([]string, error) {
	if h != nil && h.redirectDeclaredHostnamesRead != nil {
		return h.redirectDeclaredHostnamesRead(ctx, host, includeSubdomains)
	}
	if h == nil || h.repos == nil || h.repos.CustomDomains == nil || h.repos.Junctions == nil {
		return nil, fmt.Errorf("cannot establish which hostnames Enclii services declare: the domain repositories are unavailable")
	}
	customDomains, err := h.repos.CustomDomains.HostnamesAtOrUnder(ctx, host, includeSubdomains)
	if err != nil {
		return nil, err
	}
	junctionDomains, err := h.repos.Junctions.DomainsAtOrUnder(ctx, host, includeSubdomains)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	names := []string{}
	for _, name := range append(customDomains, junctionDomains...) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}
