package cloudflare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMatchesDomain(t *testing.T) {
	tests := []struct {
		name     string
		certHost string
		domain   string
		want     bool
	}{
		{
			name:     "exact match",
			certHost: "madfam.io",
			domain:   "madfam.io",
			want:     true,
		},
		{
			name:     "exact match is case insensitive",
			certHost: "MadFam.io",
			domain:   "madfam.io",
			want:     true,
		},
		{
			name:     "wildcard covers one label",
			certHost: "*.madfam.io",
			domain:   "app.madfam.io",
			want:     true,
		},
		{
			name:     "wildcard covers one label case insensitively",
			certHost: "*.MADFAM.io",
			domain:   "App.madfam.IO",
			want:     true,
		},
		{
			// Universal SSL covers a single level. Reporting a match here
			// would claim a certificate for a name whose TLS handshake fails
			// at the Cloudflare edge.
			name:     "wildcard does NOT cover a nested subdomain",
			certHost: "*.madfam.io",
			domain:   "a.b.madfam.io",
			want:     false,
		},
		{
			name:     "wildcard does not cover three levels",
			certHost: "*.madfam.io",
			domain:   "a.b.c.madfam.io",
			want:     false,
		},
		{
			name:     "wildcard does not cover the apex itself",
			certHost: "*.madfam.io",
			domain:   "madfam.io",
			want:     false,
		},
		{
			name:     "wildcard does not match a suffix collision",
			certHost: "*.madfam.io",
			domain:   "app.notmadfam.io",
			want:     false,
		},
		{
			name:     "wildcard does not match an unrelated domain",
			certHost: "*.madfam.io",
			domain:   "app.example.com",
			want:     false,
		},
		{
			name:     "nested wildcard covers its own one level",
			certHost: "*.staging.madfam.io",
			domain:   "app.staging.madfam.io",
			want:     true,
		},
		{
			name:     "nested wildcard does not cover two levels",
			certHost: "*.staging.madfam.io",
			domain:   "a.b.staging.madfam.io",
			want:     false,
		},
		{
			name:     "empty wildcard base never matches",
			certHost: "*.",
			domain:   "madfam.io",
			want:     false,
		},
		{
			name:     "empty label before the base does not match",
			certHost: "*.madfam.io",
			domain:   ".madfam.io",
			want:     false,
		},
		{
			name:     "non-wildcard cert does not match a subdomain",
			certHost: "madfam.io",
			domain:   "app.madfam.io",
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchesDomain(tt.certHost, tt.domain); got != tt.want {
				t.Errorf("matchesDomain(%q, %q) = %v, want %v", tt.certHost, tt.domain, got, tt.want)
			}
		})
	}
}

func sslPackServer(t *testing.T, packs []SSLCertificatePack) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zones":
			writeJSON(t, w, http.StatusOK, APIResponse[[]Zone]{
				Success: true, Result: []Zone{{ID: "site", Name: "example.test", Status: "active"}},
			})
		case "/zones/site/ssl/certificate_packs":
			writeJSON(t, w, http.StatusOK, APIResponse[[]SSLCertificatePack]{Success: true, Result: packs})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestGetSSLStatus(t *testing.T) {
	tests := []struct {
		name           string
		domain         string
		packs          []SSLCertificatePack
		wantCert       bool
		wantCertStatus string
	}{
		{
			name:           "wildcard pack covers a single-level subdomain",
			domain:         "app.example.test",
			packs:          []SSLCertificatePack{{Hosts: []string{"example.test", "*.example.test"}, Status: "active", CertificateAuthority: "digicert"}},
			wantCert:       true,
			wantCertStatus: "active",
		},
		{
			// Regression: the old matcher reported HasCertificate=true here,
			// which is a certificate Cloudflare does not actually serve.
			name:           "wildcard pack does not cover a nested subdomain",
			domain:         "a.b.example.test",
			packs:          []SSLCertificatePack{{Hosts: []string{"example.test", "*.example.test"}, Status: "active"}},
			wantCert:       false,
			wantCertStatus: "none",
		},
		{
			name:   "pending renewal does not mask an active pack",
			domain: "app.example.test",
			packs: []SSLCertificatePack{
				{Hosts: []string{"app.example.test"}, Status: "pending_validation"},
				{Hosts: []string{"*.example.test"}, Status: "active"},
			},
			wantCert:       true,
			wantCertStatus: "active",
		},
		{
			name:           "no packs",
			domain:         "app.example.test",
			packs:          []SSLCertificatePack{},
			wantCert:       false,
			wantCertStatus: "none",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := sslPackServer(t, tt.packs)
			defer server.Close()

			client := newTestClient(t, server)
			status, err := client.GetSSLStatus(context.Background(), tt.domain)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if status.HasCertificate != tt.wantCert {
				t.Errorf("HasCertificate = %v, want %v", status.HasCertificate, tt.wantCert)
			}
			if status.CertificateStatus != tt.wantCertStatus {
				t.Errorf("CertificateStatus = %q, want %q", status.CertificateStatus, tt.wantCertStatus)
			}
		})
	}
}

func TestVerifyTLS(t *testing.T) {
	tests := []struct {
		name   string
		domain string
		packs  []SSLCertificatePack
		want   bool
	}{
		{
			name:   "active wildcard cert on a single-level host",
			domain: "app.example.test",
			packs:  []SSLCertificatePack{{Hosts: []string{"*.example.test"}, Status: "active"}},
			want:   true,
		},
		{
			name:   "nested host is not covered",
			domain: "a.b.example.test",
			packs:  []SSLCertificatePack{{Hosts: []string{"*.example.test"}, Status: "active"}},
			want:   false,
		},
		{
			name:   "pending cert is not verified",
			domain: "app.example.test",
			packs:  []SSLCertificatePack{{Hosts: []string{"*.example.test"}, Status: "pending_validation"}},
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := sslPackServer(t, tt.packs)
			defer server.Close()

			client := newTestClient(t, server)
			ok, err := client.VerifyTLS(context.Background(), tt.domain)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ok != tt.want {
				t.Errorf("VerifyTLS(%q) = %v, want %v", tt.domain, ok, tt.want)
			}
		})
	}
}

func TestTLSInventoryUnknownIsNotAnEmptyList(t *testing.T) {
	for _, body := range []string{
		`{"success":false}`,
		`{"success":true}`,
		`{"success":true,"result":[],"result_info":{"total_pages":2}}`,
		`{"success":true,"result":[],"result_info":{"total_count":1}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		status, err := newTestClient(t, server).GetSSLStatusInZone(context.Background(), "site", "app.example.test")
		server.Close()
		if err == nil || status != nil {
			t.Fatalf("expected unknown TLS status for %s", body)
		}
	}
}
