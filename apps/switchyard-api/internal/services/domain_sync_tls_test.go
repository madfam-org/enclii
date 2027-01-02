package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
)

func TestDomainSyncUsesTheDNSZoneAndPreservesDataOnTLSFailure(t *testing.T) {
	for _, tt := range []struct {
		name    string
		body    string
		wantTLS bool
		viaA    bool
	}{
		{"active", `{"success":true,"result":[{"hosts":["*.example.test"],"status":"active"}]}`, true, false},
		{"proxied A", `{"success":true,"result":[{"hosts":["app.example.test"],"status":"active"}]}`, true, true},
		{"absent", `{"success":true,"result":[]}`, false, false},
		{"provider unavailable", "", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var lookups atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/zones":
					lookups.Add(1)
					_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"site","name":"example.test","status":"active"}]}`))
				case "/zones/site/dns_records":
					if tt.viaA {
						if r.URL.Query().Get("type") == "CNAME" {
							_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
						} else {
							_, _ = w.Write([]byte(`{"success":true,"result":[{"type":"A","proxied":true}]}`))
						}
						return
					}
					_, _ = w.Write([]byte(`{"success":true,"result":[{"type":"CNAME","content":"tunnel.example.test"}]}`))
				case "/zones/site/ssl/certificate_packs":
					if tt.body == "" {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(tt.body))
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			cf, err := cloudflare.NewClient(&cloudflare.Config{
				APIToken: "test", AccountID: "test", ZoneID: "unrelated", BaseURL: server.URL,
			})
			require.NoError(t, err)
			conn, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			id, now := uuid.New(), time.Now()
			mock.ExpectQuery("SELECT .* FROM custom_domains WHERE id").WithArgs(id.String()).
				WillReturnRows(sqlmock.NewRows(make([]string, 23)).AddRow(
					id.String(), uuid.NewString(), uuid.NewString(), "app.example.test", true, true, "",
					now, now, now, nil, false, false, nil, "cert-manager", "verified", nil, nil, nil, nil, nil, nil, nil))
			if tt.body != "" {
				mock.ExpectQuery("UPDATE custom_domains").
					WithArgs(true, tt.wantTLS, "", now, "verified", id.String()).
					WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(now))
			}
			repos := &db.Repositories{CustomDomains: db.NewCustomDomainRepository(conn)}
			s := NewDomainSyncService(cf, repos, logrus.New())
			s.SetTunnelCNAME("tunnel.example.test")
			result, err := s.SyncDomain(context.Background(), id)
			require.Equal(t, int32(1), lookups.Load())
			require.NoError(t, mock.ExpectationsWereMet())
			if tt.body == "" {
				require.ErrorContains(t, err, "failed to read TLS status")
				require.Nil(t, result)
				return
			}
			require.NoError(t, err)
			require.Empty(t, result.Error)
			require.True(t, result.DNSVerified)
			require.Equal(t, tt.wantTLS, result.TLSEnabled)
		})
	}
}
