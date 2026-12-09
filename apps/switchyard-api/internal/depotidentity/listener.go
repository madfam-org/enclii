package depotidentity

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Run serves the existing data API listener inside the PostgREST pod. Only
// PostgREST receives machine credentials, and the verifier has no DB credential.
func Run(b Binding, issuer string) error {
	if !b.valid() || !validIssuer(issuer) {
		return errors.New("invalid Depot listener binding or issuer")
	}
	keys := &keySet{
		url: issuer + "/.well-known/jwks.json",
		client: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	upstream := &url.URL{Scheme: "http", Host: "127.0.0.1:3001"}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(upstream)
		r.Out.Host = r.In.Host
	}}
	server := &http.Server{
		Addr: ":3000", ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 1 << 16,
		Handler: handoff(b, issuer, keys, proxy),
	}
	return server.ListenAndServe()
}

func handoff(b Binding, issuer string, keys *keySet, postgrest http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		if len(headers) == 0 {
			postgrest.ServeHTTP(w, r)
			return
		}
		fields := strings.Fields(headers[0])
		if len(headers) != 1 || len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || len(fields[1]) > 32768 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		raw := fields[1]
		// The untrusted algorithm only selects which independent verifier must
		// authenticate the token. PostgREST still verifies the per-addon HMAC.
		header, _, err := new(jwt.Parser).ParseUnverified(raw, jwt.MapClaims{})
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if header.Method.Alg() == "HS256" {
			postgrest.ServeHTTP(w, r)
			return
		}
		if _, err := keys.verify(r.Context(), raw, issuer, b); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// A Janua client's tenant identifies the application; it does not
		// attest this user's membership. No addon authorization has been given.
		w.WriteHeader(http.StatusForbidden)
	})
}
