package depotidentity

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var sqlName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

type memberReader struct {
	client     *http.Client
	dataClient *http.Client
	issuer     string
	upstream   string
	schemas    []string
}

type membership struct {
	Active   bool   `json:"active"`
	Subject  string `json:"sub"`
	Tenant   string `json:"tenant_id"`
	Client   string `json:"client_id"`
	Audience string `json:"aud"`
}

// Janua resolves this caller's current membership from its own database on
// every read. A stale token or a successful prior request cannot substitute.
func (m *memberReader) active(r *http.Request, raw string, b Binding, claims *userClaims) bool {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, m.issuer+"/api/v1/oauth/data-api/membership", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := m.client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 4 << 10
	if resp.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var proof membership
	return err == nil && len(body) <= limit && json.Unmarshal(body, &proof) == nil && proof.Active && proof.Subject == claims.Subject && proof.Tenant == b.TenantID && proof.Client == b.ClientID && proof.Audience == b.Audience()
}

// Only ordinary table reads are forwarded. Build the URL and headers afresh
// so filters, embeds, RPC, alternate media types and client-controlled headers
// cannot add a second data source to the table checked in the SQL transaction.
func (m *memberReader) read(w http.ResponseWriter, r *http.Request, raw string, b Binding, claims *userClaims) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	table := strings.TrimPrefix(r.URL.Path, "/")
	if !sqlName.MatchString(table) || r.URL.RawPath != "" || len(m.schemas) == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	profile := m.schemas[0]
	if headers := r.Header.Values("Accept-Profile"); len(headers) > 0 {
		if len(headers) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		profile = headers[0]
	}
	if !slices.Contains(m.schemas, profile) || !sqlName.MatchString(profile) || strings.HasPrefix(profile, "pg_") || profile == "information_schema" || profile == "enclii_depot_guard" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 4096 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	for field, values := range q {
		if len(values) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch field {
		case "limit", "offset":
			n, err := strconv.ParseUint(values[0], 10, 31)
			if err != nil || field == "limit" && n > 100 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			q.Set(field, strconv.FormatUint(n, 10))
		case "select":
			cols := strings.Split(values[0], ",")
			if len(cols) > 64 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, col := range cols {
				if !sqlName.MatchString(col) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if !q.Has("limit") {
		q.Set("limit", "100")
	}
	if !m.active(r, raw, b, claims) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, m.upstream+"/"+table+"?"+q.Encode(), nil)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Accept-Profile", profile)
	req.Header.Set("X-Depot-Columns", q.Get("select"))
	resp, err := m.dataClient.Do(req)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	for _, header := range []string{"Content-Type", "Content-Range", "Range-Unit"} {
		if value := resp.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
