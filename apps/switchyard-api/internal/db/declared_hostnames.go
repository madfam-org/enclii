package db

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/lib/pq"
)

// Hostnames an edge rule would capture.
//
// An edge redirect for a host answers every request for that host before any
// origin sees it. Before one is written, the platform has to know whether an
// Enclii service declares the host, or with a subdomain match any name under
// it: a redirect there would take a live service off the air. These queries
// answer that from both places a service declares a hostname: custom_domains
// and junctions (a junction serves a hostname without a custom_domains row).

// declaredHostnameCandidates returns the exact names that declare host: host
// itself and the wildcard form of every parent domain of host ("*.parent"),
// since a declared wildcard covers host too. A bare top-level label is not a
// parent anyone declares a wildcard for, so it is left out.
func declaredHostnameCandidates(host string) []string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	candidates := []string{host}
	for parent := host; ; {
		dot := strings.Index(parent, ".")
		if dot < 0 {
			break
		}
		parent = parent[dot+1:]
		if !strings.Contains(parent, ".") {
			break
		}
		candidates = append(candidates, "*."+parent)
	}
	return candidates
}

// declaredHostnamesQuery selects every declared name equal to one of the
// candidates ($1), and when $2 is true every name that ends with ".host" ($3).
// right() is used instead of LIKE so no character of the host can act as a
// pattern.
const declaredHostnamesQuery = `SELECT DISTINCT lower(domain) FROM %s
	WHERE lower(domain) = ANY($1)
	   OR ($2 AND right(lower(domain), char_length($3::text)) = $3)
	ORDER BY 1`

func queryDeclaredHostnames(ctx context.Context, conn DBTX, table, host string, includeSubdomains bool) ([]string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return nil, fmt.Errorf("a hostname is required")
	}
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(declaredHostnamesQuery, table),
		pq.Array(declaredHostnameCandidates(host)), includeSubdomains, "."+host)
	if err != nil {
		return nil, fmt.Errorf("failed to list %s at or under %s: %w", table, host, err)
	}
	defer func() { _ = rows.Close() }()

	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("failed to read %s at or under %s: %w", table, host, err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read %s at or under %s: %w", table, host, err)
	}
	// Byte order, whatever the database's collation.
	sort.Strings(names)
	return names, nil
}

// HostnamesAtOrUnder returns the custom domains, lowercased, that are host
// itself or a declared wildcard covering it, and with includeSubdomains every
// custom domain under host. An empty slice means none; an error means the
// answer is unknown, and callers must not read it as none.
func (r *CustomDomainRepository) HostnamesAtOrUnder(ctx context.Context, host string, includeSubdomains bool) ([]string, error) {
	return queryDeclaredHostnames(ctx, r.db, "custom_domains", host, includeSubdomains)
}

// DomainsAtOrUnder is HostnamesAtOrUnder for the hostnames junctions serve.
func (r *JunctionRepository) DomainsAtOrUnder(ctx context.Context, host string, includeSubdomains bool) ([]string, error) {
	return queryDeclaredHostnames(ctx, r.db, "junctions", host, includeSubdomains)
}

// Hostnames the estate pages check in bulk.
//
// A tunnel can carry hundreds of routes, and the page asks of each whether an
// Enclii service declares its hostname. One query per table answers all of
// them: every candidate name (the host and the wildcard of each parent) is
// sent at once, and the answer is mapped back to the hosts it covers.

const declaredAmongQuery = `SELECT DISTINCT lower(domain) FROM %s WHERE lower(domain) = ANY($1) ORDER BY 1`

// declaredAmong returns, for each host in hosts that a row of table declares
// (exactly or through a declared wildcard), the declared names covering it.
// Hosts nothing declares are absent from the map. An error means the answer
// is unknown, and callers must not read it as none.
func declaredAmong(ctx context.Context, conn DBTX, table string, hosts []string) (map[string][]string, error) {
	candidatesOf := map[string][]string{}
	all := []string{}
	seen := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host == "" || candidatesOf[host] != nil {
			continue
		}
		candidatesOf[host] = declaredHostnameCandidates(host)
		for _, candidate := range candidatesOf[host] {
			if !seen[candidate] {
				seen[candidate] = true
				all = append(all, candidate)
			}
		}
	}
	out := map[string][]string{}
	if len(all) == 0 {
		return out, nil
	}
	sort.Strings(all)
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(declaredAmongQuery, table), pq.Array(all))
	if err != nil {
		return nil, fmt.Errorf("failed to check %d hostnames against %s: %w", len(candidatesOf), table, err)
	}
	defer func() { _ = rows.Close() }()
	declared := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", table, err)
		}
		declared[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", table, err)
	}
	for host, candidates := range candidatesOf {
		for _, candidate := range candidates {
			if declared[candidate] {
				out[host] = append(out[host], candidate)
			}
		}
	}
	return out, nil
}

// HostnamesDeclaringAmong is declaredAmong over custom_domains.
func (r *CustomDomainRepository) HostnamesDeclaringAmong(ctx context.Context, hosts []string) (map[string][]string, error) {
	return declaredAmong(ctx, r.db, "custom_domains", hosts)
}

// DomainsDeclaringAmong is declaredAmong over junctions.
func (r *JunctionRepository) DomainsDeclaringAmong(ctx context.Context, hosts []string) (map[string][]string, error) {
	return declaredAmong(ctx, r.db, "junctions", hosts)
}

// DomainsWithAccessApplication returns the custom domains, lowercased, whose
// Zero Trust setting created the Access application appID (the domain's
// access_policy_id column holds the application's id).
func (r *CustomDomainRepository) DomainsWithAccessApplication(ctx context.Context, appID string) ([]string, error) {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return nil, fmt.Errorf("an Access application id is required")
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT lower(domain) FROM custom_domains WHERE access_policy_id = $1 ORDER BY 1`, appID)
	if err != nil {
		return nil, fmt.Errorf("failed to list custom domains using Access application %s: %w", appID, err)
	}
	defer func() { _ = rows.Close() }()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("failed to read custom domains using an Access application: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read custom domains using an Access application: %w", err)
	}
	return names, nil
}
