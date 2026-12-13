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
