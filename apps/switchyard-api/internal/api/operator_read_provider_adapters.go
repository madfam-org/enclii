package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/porkbun"
)

func (h *Handler) handleProviderReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	switch provider {
	case "cloudflare":
		return h.handleCloudflareReadOperation(ctx, provider, action, operation, req)
	case "github":
		return h.handleGitHubReadOperation(ctx, provider, action, operation, req)
	case "porkbun":
		return h.handlePorkbunReadOperation(ctx, provider, action, operation, req)
	case "resend":
		return h.handleResendReadOperation(ctx, provider, action, operation, req)
	case "hetzner":
		return h.handleHetznerReadOperation(ctx, provider, action, operation, req)
	default:
		return operatorReadUnavailable(operation, provider, action, fmt.Sprintf("%s provider adapter is not configured", provider))
	}
}

func (h *Handler) handlePorkbunReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	// Every Porkbun read authenticates against ONE Porkbun account, so a read
	// is only meaningful once the scope has decided which account that is —
	// see porkbun_credential_scope.go. `credentials` answers from the scope
	// alone and therefore runs before any client is required.
	if action == "credentials" {
		return h.handlePorkbunCredentialsReadOperation(ctx, provider, action, operation, req)
	}

	client, scope := h.porkbunClientForRequest(ctx, req)
	if client == nil {
		return operatorReadUnavailable(operation, provider, action, porkbunScopeWarning(scope))
	}
	scopeData := scope.asData()

	target := operationTarget(req)
	switch action {
	case "ping":
		// Cheapest possible proof that a scope's credentials actually work:
		// Porkbun validates the pair and returns the caller IP, nothing else.
		// This is what the operator one-shot verifies with after writing a key
		// pair into Vault.
		ping, err := client.Ping(ctx)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{
			"credentialScope":  scopeData,
			"credentialsValid": ping.CredentialsValid,
			"callerIP":         ping.YourIP.String(),
		})
	case "domains":
		if target != "" {
			domain, err := client.GetDomain(ctx, target)
			if err != nil {
				return operatorReadFailed(operation, provider, action, err)
			}
			return operatorReadSuccess(operation, provider, action, gin.H{"credentialScope": scopeData, "target": target, "domain": domain.Domain})
		}
		domains, err := client.ListDomains(ctx)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{"credentialScope": scopeData, "domains": domains.Domains, "count": len(domains.Domains)})
	case "nameservers":
		domain := porkbunManagedDomainFromRequest(req)
		if domain == "" {
			return operatorReadUnavailable(operation, provider, action, "target domain is required for porkbun nameserver reads")
		}
		nameservers, err := client.GetNameservers(ctx, domain)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{"credentialScope": scopeData, "target": domain, "nameservers": nameservers.Nameservers})
	case "dns":
		domain := porkbunManagedDomainFromRequest(req)
		if domain == "" {
			return operatorReadUnavailable(operation, provider, action, "target domain is required for porkbun DNS reads")
		}
		records, err := client.ListDNSRecords(ctx, domain)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{
			"credentialScope": scopeData,
			"target":          domain,
			"records":         records.Records,
			"count":           len(records.Records),
		})
	case "renewals":
		domains, err := client.ListDomains(ctx)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		renewals := make([]gin.H, 0, len(domains.Domains))
		for _, domain := range domains.Domains {
			renewals = append(renewals, gin.H{
				"domain":     domain.Domain,
				"status":     domain.Status,
				"expireDate": domain.ExpireDate,
				"autoRenew":  domain.AutoRenew,
				// apiAccess is 0 until the per-domain API toggle is enabled in
				// the owning account's dashboard. Surfacing it here is what
				// turns "INVALID_DOMAIN for a domain I can see" into a
				// one-line diagnosis.
				"apiAccess": domain.APIAccess,
			})
		}
		return operatorReadSuccess(operation, provider, action, gin.H{"credentialScope": scopeData, "domains": renewals, "count": len(renewals)})
	default:
		return operatorReadUnavailable(operation, provider, action, "porkbun read adapter is not wired for this operation")
	}
}

// handlePorkbunCredentialsReadOperation reports which Porkbun account a scope
// resolves to and whether its credentials are present — the Porkbun peer of
// providers.cloudflare.credentials. It never returns a credential value; the
// most it says about one is that it exists.
func (h *Handler) handlePorkbunCredentialsReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	client, scope := h.porkbunClientForRequest(ctx, req)
	data := gin.H{
		"credentialScope":     scope.asData(),
		"configured":          client != nil,
		"secretValuesExposed": false,
		"globalConfigured":    h.porkbunConfigured(),
		"vaultClientEnabled":  h != nil && h.vaultClient != nil && h.vaultClient.IsEnabled(),
	}
	if client != nil {
		return operatorReadSuccess(operation, provider, action, data)
	}
	return operatorOperationResponse{
		OperationID: fmt.Sprintf("op_%d", time.Now().UTC().UnixNano()),
		Operation:   operation,
		Status:      "adapter_unconfigured",
		DryRun:      true,
		Summary:     fmt.Sprintf("porkbun.credentials readiness is incomplete for %s account", porkbunScopeLabel(scope)),
		Data:        data,
		Warnings:    []string{porkbunScopeWarning(scope)},
		Next:        porkbunUnconfiguredNext(scope),
	}
}

func (h *Handler) porkbunProviderClient() *porkbun.Client {
	if h == nil || h.config == nil {
		return nil
	}
	client := porkbun.NewClient(porkbun.Config{
		APIKey:       h.config.PorkbunAPIKey,
		SecretAPIKey: h.config.PorkbunSecretAPIKey,
		BaseURL:      h.config.PorkbunAPIBaseURL,
	})
	if !client.Configured() {
		return nil
	}
	return client
}

func (h *Handler) handleCloudflareReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	switch action {
	case "credentials":
		return h.handleCloudflareCredentialsReadOperation(provider, action, operation)
	case "zones":
		cfClient := h.cloudflareDNSApplyClient()
		if cfClient == nil {
			return operatorReadUnavailable(operation, provider, action, "cloudflare API client is not configured")
		}
		zones, err := cfClient.ListAccountZones(ctx)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{"zones": zones, "count": len(zones)})
	case "redirects":
		return h.handleCloudflareRedirectsRead(ctx, provider, action, operation, req)
	case "dns", "hostnames":
		if h.domainSyncService == nil || h.domainSyncService.GetCloudflareClient() == nil {
			return operatorReadUnavailable(operation, provider, action, "cloudflare domain sync service is not configured")
		}
		cfClient := h.domainSyncService.GetCloudflareClient()
		target := operationTarget(req)
		zoneID := strings.TrimSpace(req.Args["zone_id"])
		if zoneID != "" {
			records, err := cfClient.ListDNSRecordsForZone(ctx, zoneID)
			if err != nil {
				return operatorReadFailed(operation, provider, action, err)
			}
			return operatorReadSuccess(operation, provider, action, gin.H{
				"zone_id": zoneID,
				"records": records,
				"count":   len(records),
			})
		}
		if target != "" {
			record, err := cfClient.GetDNSRecord(ctx, target)
			if err != nil {
				return operatorReadFailed(operation, provider, action, err)
			}
			return operatorReadSuccess(operation, provider, action, gin.H{"target": target, "record": record})
		}
		records, err := cfClient.ListDNSRecords(ctx)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, gin.H{"records": records, "count": len(records)})
	case "tunnels":
		data := gin.H{}
		if h.domainSyncService != nil {
			status, err := h.domainSyncService.GetTunnelStatus(ctx)
			if err == nil {
				data["status"] = status
			}
		}
		if h.tunnelRoutesService != nil {
			routes, err := h.tunnelRoutesService.ListRoutes(ctx)
			if err != nil {
				return operatorReadFailed(operation, provider, action, err)
			}
			data["routes"] = routes
			data["routeCount"] = len(routes)
		}
		if len(data) == 0 {
			return operatorReadUnavailable(operation, provider, action, "cloudflare tunnel services are not configured")
		}
		return operatorReadSuccess(operation, provider, action, data)
	case "r2":
		return h.handleCloudflareR2ReadOperation(ctx, provider, action, operation, req)
	case cloudflareTunnelEstateAction, cloudflareR2BucketAction, cloudflareAccessAction:
		return h.handleCloudflareEstateRead(ctx, provider, action, operation, req)
	default:
		return operatorReadUnavailable(operation, provider, action, "cloudflare read adapter is not wired for this operation")
	}
}

func (h *Handler) handleCloudflareCredentialsReadOperation(provider, action, operation string) operatorOperationResponse {
	if h == nil || h.config == nil {
		return operatorReadUnavailable(operation, provider, action, "switchyard-api config is not available")
	}

	required := []struct {
		name    string
		present bool
	}{
		{name: "ENCLII_CLOUDFLARE_API_TOKEN", present: strings.TrimSpace(h.config.CloudflareAPIToken) != ""},
		{name: "ENCLII_CLOUDFLARE_ACCOUNT_ID", present: strings.TrimSpace(h.config.CloudflareAccountID) != ""},
		{name: "ENCLII_CLOUDFLARE_ZONE_ID", present: strings.TrimSpace(h.config.CloudflareZoneID) != ""},
		{name: "ENCLII_CLOUDFLARE_TUNNEL_ID", present: strings.TrimSpace(h.config.CloudflareTunnelID) != ""},
	}
	requiredStatus := gin.H{}
	missing := make([]string, 0)
	for _, item := range required {
		requiredStatus[item.name] = item.present
		if !item.present {
			missing = append(missing, item.name)
		}
	}

	data := gin.H{
		"configured":             len(missing) == 0,
		"required":               requiredStatus,
		"secretValuesExposed":    false,
		"domainSyncConfigured":   h.domainSyncService != nil && h.domainSyncService.GetCloudflareClient() != nil,
		"tunnelRoutesConfigured": h.tunnelRoutesService != nil,
	}
	if len(missing) == 0 {
		return operatorReadSuccess(operation, provider, action, data)
	}

	return operatorOperationResponse{
		OperationID: fmt.Sprintf("op_%d", time.Now().UTC().UnixNano()),
		Operation:   operation,
		Status:      "adapter_unconfigured",
		DryRun:      true,
		Summary:     "cloudflare.credentials readiness is incomplete",
		Data:        data,
		Warnings:    []string{fmt.Sprintf("missing Cloudflare configuration keys: %s", strings.Join(missing, ", "))},
		Next:        []string{"sync Cloudflare credentials through Enclii secrets", "restart or roll switchyard-api after credentials are present", "rerun providers.cloudflare.credentials"},
	}
}

func (h *Handler) handleGitHubReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	if h.config == nil || strings.TrimSpace(h.config.GitHubToken) == "" {
		return operatorReadUnavailable(operation, provider, action, "github token is not configured on switchyard-api")
	}
	target := operationTarget(req)
	if target == "" {
		return operatorReadUnavailable(operation, provider, action, "target owner/repo is required for github read operations")
	}
	owner, repo := parseGitHubRepo(target)
	if owner == "" || repo == "" {
		return operatorReadUnavailable(operation, provider, action, "target must be a GitHub repository in owner/repo or URL form")
	}
	if action == "packages" {
		data, err := h.readGitHubPackages(ctx, owner, repo, req)
		if err != nil {
			return operatorReadFailed(operation, provider, action, err)
		}
		return operatorReadSuccess(operation, provider, action, data)
	}

	path := ""
	switch action {
	case "runs":
		path = fmt.Sprintf("/repos/%s/%s/actions/runs?per_page=20", owner, repo)
	case "secrets":
		path = fmt.Sprintf("/repos/%s/%s/actions/secrets?per_page=100", owner, repo)
	case "protection":
		branch := "main"
		if req.Args != nil && strings.TrimSpace(req.Args["branch"]) != "" {
			branch = strings.TrimSpace(req.Args["branch"])
		}
		path = fmt.Sprintf("/repos/%s/%s/branches/%s/protection", owner, repo, branch)
	default:
		return operatorReadUnavailable(operation, provider, action, "github read adapter is not wired for this operation")
	}

	data, err := h.githubGet(ctx, path)
	if err != nil {
		return operatorReadFailed(operation, provider, action, err)
	}
	return operatorReadSuccess(operation, provider, action, gin.H{
		"repository": fmt.Sprintf("%s/%s", owner, repo),
		"action":     action,
		"result":     data,
	})
}

func (h *Handler) readGitHubPackages(ctx context.Context, owner, repo string, req operatorOperationRequest) (gin.H, error) {
	candidates := githubPackageCandidates(owner, repo, req)
	packages := make([]gin.H, 0, len(candidates))
	missing := make([]gin.H, 0)

	for _, candidate := range candidates {
		metadata, scope, status, err := h.githubGetPackageMetadata(ctx, owner, candidate)
		if err != nil {
			return nil, err
		}
		if status == http.StatusNotFound {
			missing = append(missing, gin.H{
				"candidate": candidate,
				"status":    "not_found_or_not_visible",
				"scopes":    []string{"org", "user"},
			})
			continue
		}

		versionData, _, err := h.githubGetWithStatus(ctx, githubPackagePath(scope, owner, candidate)+"/versions?per_page=20")
		if err != nil {
			return nil, err
		}
		versions := summarizeGitHubPackageVersions(versionData)
		packages = append(packages, gin.H{
			"candidate":    candidate,
			"scope":        scope,
			"metadata":     summarizeGitHubPackageMetadata(metadata),
			"versions":     versions,
			"versionCount": len(versions),
		})
	}

	return gin.H{
		"repository":   fmt.Sprintf("%s/%s", owner, repo),
		"packageType":  "container",
		"registry":     "ghcr.io",
		"candidates":   candidates,
		"packages":     packages,
		"missing":      missing,
		"count":        len(packages),
		"missingCount": len(missing),
	}, nil
}

func (h *Handler) githubGetPackageMetadata(ctx context.Context, owner, packageName string) (any, string, int, error) {
	for _, scope := range []string{"org", "user"} {
		data, status, err := h.githubGetWithStatus(ctx, githubPackagePath(scope, owner, packageName))
		if err == nil {
			return data, scope, status, nil
		}
		if status == http.StatusNotFound {
			continue
		}
		return nil, scope, status, err
	}
	return nil, "", http.StatusNotFound, nil
}

func githubPackageCandidates(owner, repo string, req operatorOperationRequest) []string {
	seen := map[string]bool{}
	candidates := []string{}
	add := func(value string) {
		for _, part := range strings.FieldsFunc(value, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\t' || r == ' '
		}) {
			candidate := normalizeGitHubPackageCandidate(owner, part)
			if candidate == "" || seen[candidate] {
				continue
			}
			seen[candidate] = true
			candidates = append(candidates, candidate)
		}
	}
	if req.Args != nil {
		add(req.Args["package"])
	}
	add(repo)
	return candidates
}

func normalizeGitHubPackageCandidate(owner, candidate string) string {
	candidate = strings.TrimSpace(candidate)
	candidate = strings.TrimPrefix(candidate, "ghcr.io/")
	candidate = strings.TrimPrefix(candidate, "https://ghcr.io/")
	candidate = strings.TrimPrefix(candidate, "http://ghcr.io/")
	candidate = strings.TrimPrefix(candidate, "/")
	if strings.HasPrefix(candidate, owner+"/") {
		candidate = strings.TrimPrefix(candidate, owner+"/")
	}
	if at := strings.Index(candidate, "@"); at >= 0 {
		candidate = candidate[:at]
	}
	if colon := strings.LastIndex(candidate, ":"); colon > strings.LastIndex(candidate, "/") {
		candidate = candidate[:colon]
	}
	return strings.Trim(candidate, "/")
}

func githubPackagePath(scope, owner, packageName string) string {
	escapedOwner := url.PathEscape(owner)
	escapedPackage := url.PathEscape(packageName)
	if scope == "user" {
		return fmt.Sprintf("/users/%s/packages/container/%s", escapedOwner, escapedPackage)
	}
	return fmt.Sprintf("/orgs/%s/packages/container/%s", escapedOwner, escapedPackage)
}

func summarizeGitHubPackageMetadata(data any) gin.H {
	metadata, ok := data.(map[string]any)
	if !ok {
		return gin.H{"raw": data}
	}
	summary := gin.H{
		"id":          metadata["id"],
		"name":        mapStringValue(metadata, "name"),
		"packageType": mapStringValue(metadata, "package_type"),
		"visibility":  mapStringValue(metadata, "visibility"),
		"url":         mapStringValue(metadata, "url"),
		"htmlURL":     mapStringValue(metadata, "html_url"),
		"createdAt":   mapStringValue(metadata, "created_at"),
		"updatedAt":   mapStringValue(metadata, "updated_at"),
	}
	if owner, ok := metadata["owner"].(map[string]any); ok {
		summary["owner"] = gin.H{
			"login": mapStringValue(owner, "login"),
			"type":  mapStringValue(owner, "type"),
		}
	}
	if repo, ok := metadata["repository"].(map[string]any); ok {
		summary["repository"] = gin.H{
			"fullName":   mapStringValue(repo, "full_name"),
			"visibility": mapStringValue(repo, "visibility"),
			"private":    repo["private"],
			"htmlURL":    mapStringValue(repo, "html_url"),
		}
	}
	return summary
}

func summarizeGitHubPackageVersions(data any) []gin.H {
	rawVersions, ok := data.([]any)
	if !ok {
		return []gin.H{}
	}
	versions := make([]gin.H, 0, len(rawVersions))
	for _, raw := range rawVersions {
		version, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tags := []string{}
		if metadata, ok := version["metadata"].(map[string]any); ok {
			if container, ok := metadata["container"].(map[string]any); ok {
				tags = stringSliceFromAny(container["tags"])
			}
		}
		versions = append(versions, gin.H{
			"id":        version["id"],
			"name":      mapStringValue(version, "name"),
			"url":       mapStringValue(version, "url"),
			"createdAt": mapStringValue(version, "created_at"),
			"updatedAt": mapStringValue(version, "updated_at"),
			"tags":      tags,
		})
	}
	return versions
}

var githubReadAPIBaseURL = githubAPIBaseURL

func (h *Handler) githubGet(ctx context.Context, path string) (any, error) {
	data, _, err := h.githubGetWithStatus(ctx, path)
	return data, err
}

func (h *Handler) githubGetWithStatus(ctx context.Context, path string) (any, int, error) {
	baseURL := strings.TrimRight(githubReadAPIBaseURL, "/")
	requestURL := baseURL + path
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		requestURL = path
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+h.config.GitHubToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, resp.StatusCode, fmt.Errorf("github API error %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var data any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, resp.StatusCode, err
	}
	return data, resp.StatusCode, nil
}
