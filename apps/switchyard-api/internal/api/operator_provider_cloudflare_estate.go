package api

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// providers.cloudflare.tunnel, providers.cloudflare.r2-bucket and
// providers.cloudflare.access: the Cloudflare estate pages.
//
// WHY THESE READS EXIST
// ---------------------
// Owner ruling IR-8 of internal-devops RFC 0102 (2026-12-16): every piece of
// hosted infrastructure the operating organization runs gets its own page in
// Enclii, Cloudflare first. Each read lists the account's resources of one
// kind, or reads one of them by its Cloudflare id (args.target: a tunnel's
// UUID, a bucket's name, an Access application's id), section by section:
// health, usage against the limits Cloudflare publishes, what depends on it,
// and the operations Enclii offers on it.
//
// Nothing here names a resource. Every id comes from the provider API at
// request time; this repository is public.
//
// Every one of the three answers to tenant zero only (tenant_zero.go,
// operator_routes.go). They read with switchyard-api's own Cloudflare token
// (the one domain sync and tunnel routes use); the bucket page's usage reads
// with the read-only analytics token, as providers.cloudflare.r2 does. No
// value of either token is ever returned.

const (
	cloudflareTunnelEstateAction = "tunnel"
	cloudflareR2BucketAction     = "r2-bucket"
	cloudflareAccessAction       = "access"

	// cloudflareEstateReadBudget keeps a whole read under the CLI's 30-second
	// client timeout.
	cloudflareEstateReadBudget = 24 * time.Second
)

// Limits as Cloudflare publishes them, read on 2026-12-16:
// https://developers.cloudflare.com/cloudflare-one/account-limits/ and
// https://developers.cloudflare.com/tunnel/configuration/. They are account
// defaults; Cloudflare can raise them for an account, which the API does not
// report, so the pages call them "published", never "this account's".
const (
	cloudflareTunnelsPerAccount    = 1000
	cloudflareReplicasPerTunnel    = 25
	cloudflareTunnelConfigMaxBytes = 1_000_000 // "up to 1 MB"
	cloudflareAccessAppsPerAccount = 500
	cloudflareAccessDomainsPerApp  = 50
	cloudflareAccessRulesPerApp    = 1000

	cloudflareLimitsSource = "Cloudflare's published account limits (developers.cloudflare.com/cloudflare-one/account-limits/, read 2026-12-16); Cloudflare can raise them for an account, which its API does not report"
)

// cloudflareEstateActions are the estate reads, which answer to tenant zero.
var cloudflareEstateActions = map[string]bool{
	cloudflareTunnelEstateAction: true,
	cloudflareR2BucketAction:     true,
	cloudflareAccessAction:       true,
}

func isCloudflareEstateAction(action string) bool { return cloudflareEstateActions[action] }

// estateDeclaredHostnamesRead and estateAccessDomainsRead replace the
// repository reads of the estate pages in tests; nil (production) uses the
// repositories. Package variables rather than Handler fields, like
// hetznerAPIBaseURL.
var (
	estateDeclaredHostnamesRead func(ctx context.Context, hosts []string) (map[string][]string, error)
	estateAccessDomainsRead     func(ctx context.Context, appID string) ([]string, error)
)

func (h *Handler) handleCloudflareEstateRead(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	client := h.cloudflareDNSApplyClient()
	if client == nil {
		resp := operatorReadUnavailable(operation, provider, action,
			"switchyard-api has no Cloudflare client (ENCLII_CLOUDFLARE_API_TOKEN, ENCLII_CLOUDFLARE_ACCOUNT_ID and ENCLII_CLOUDFLARE_ZONE_ID)")
		resp.Next = []string{"run `enclii providers cloudflare credentials` to see which value is missing", "sync it through Enclii secrets and roll switchyard-api"}
		return resp
	}
	ctx, cancel := context.WithTimeout(ctx, cloudflareEstateReadBudget)
	defer cancel()
	target := strings.TrimSpace(operationTarget(req))
	switch action {
	case cloudflareTunnelEstateAction:
		if target == "" {
			return h.cloudflareListTunnels(ctx, client, provider, action, operation)
		}
		if !isCloudflareUUID(target) {
			return operatorReadInvalid(operation, provider, action, "args.target must be a tunnel's UUID, such as 00000000-0000-4000-8000-000000000000")
		}
		return h.cloudflareReadTunnel(ctx, client, strings.ToLower(target), provider, action, operation)
	case cloudflareR2BucketAction:
		if target == "" {
			return h.cloudflareListR2Buckets(ctx, client, provider, action, operation)
		}
		return h.cloudflareReadR2Bucket(ctx, client, target, provider, action, operation)
	case cloudflareAccessAction:
		if target == "" {
			return h.cloudflareListAccessApps(ctx, client, provider, action, operation)
		}
		if !isCloudflareUUID(target) {
			return operatorReadInvalid(operation, provider, action, "args.target must be an Access application's id, a UUID")
		}
		return h.cloudflareReadAccessApp(ctx, client, strings.ToLower(target), provider, action, operation)
	}
	return operatorReadUnavailable(operation, provider, action, "cloudflare estate read is not wired for this operation")
}

// isCloudflareUUID accepts the 8-4-4-4-12 hexadecimal form Cloudflare uses
// for tunnel and Access application ids.
func isCloudflareUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}

// cloudflareEstateReadFailed reports a failed Cloudflare read. A refusal of
// the token names the permission the read needs: Enclii cannot add one to
// switchyard-api's token, the account holder does.
func cloudflareEstateReadFailed(operation, provider, action, permission string, err error) operatorOperationResponse {
	resp := operatorReadFailed(operation, provider, action, err)
	if cloudflareRefusedToken(err) {
		resp.Next = []string{
			fmt.Sprintf("switchyard-api's Cloudflare token was refused this read: the account holder adds %q to that token in the Cloudflare dashboard (My Profile, API Tokens)", permission),
			"rerun the read; nothing else changes",
		}
	}
	return resp
}

func cloudflareRefusedToken(err error) bool {
	var apiErr *cloudflare.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.HTTPStatus == 401 || apiErr.HTTPStatus == 403 || apiErr.Code == 10000 || apiErr.Code == 9109
}

// cloudflareSectionError renders one section's failure in place, so a page
// keeps every other section.
func cloudflareSectionError(err error) string {
	if cloudflareRefusedToken(err) {
		return "the Cloudflare token was refused this read: " + err.Error()
	}
	return err.Error()
}

// limitUse is one usage-against-limit row.
func limitUse(used, limit int64, unit string) gin.H {
	row := gin.H{"used": used, "limit": limit, "unit": unit}
	if limit > 0 {
		row["used_percent"] = float64(used) * 100 / float64(limit)
	}
	return row
}

// estateOperation is one row of a page's operations section. Mode "cli"
// means the operation exists but is run from the CLI, "none" that Enclii has
// no operation for it yet.
func estateOperation(action, label, mode string, available bool, detail, command string) gin.H {
	row := gin.H{"action": action, "label": label, "mode": mode, "available": available, "detail": detail}
	if command != "" {
		row["command"] = command
	}
	return row
}

// clusterBackendRow is parseClusterBackend (tunnel_route_guard.go) as a
// response row; ok is false for any origin that is not an in-cluster Service.
func clusterBackendRow(service string) (gin.H, bool) {
	backend, ok := parseClusterBackend(service)
	if !ok {
		return nil, false
	}
	return gin.H{"service": backend.Service, "namespace": backend.Namespace, "port": backend.Port}, true
}

// estateDeclaredHostnames returns, for each host Enclii declares (a junction
// or a custom domain, exactly or through a wildcard), which of the two do.
// An error means unknown; callers report it and never read it as "none".
func (h *Handler) estateDeclaredHostnames(ctx context.Context, hosts []string) (map[string][]string, error) {
	if estateDeclaredHostnamesRead != nil {
		return estateDeclaredHostnamesRead(ctx, hosts)
	}
	if h == nil || h.repos == nil || h.repos.CustomDomains == nil || h.repos.Junctions == nil {
		return nil, errors.New("the domain repositories are unavailable, so which hostnames Enclii declares is unknown")
	}
	junctions, err := h.repos.Junctions.DomainsDeclaringAmong(ctx, hosts)
	if err != nil {
		return nil, err
	}
	customDomains, err := h.repos.CustomDomains.HostnamesDeclaringAmong(ctx, hosts)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for host := range junctions {
		out[host] = append(out[host], "junction")
	}
	for host := range customDomains {
		out[host] = append(out[host], "custom_domain")
	}
	for host := range out {
		sort.Strings(out[host])
	}
	return out, nil
}

// declaredRow attaches what declares a hostname to a row: the kinds, or
// "none", or nothing when the answer is unknown.
func declaredRow(row gin.H, host string, declared map[string][]string, known bool) {
	if !known {
		return
	}
	kinds := declared[strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))]
	if len(kinds) == 0 {
		row["declared_by"] = []string{}
		return
	}
	row["declared_by"] = kinds
}
