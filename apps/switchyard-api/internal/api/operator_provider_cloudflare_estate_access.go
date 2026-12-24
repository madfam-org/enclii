package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

// providers.cloudflare.access: the account's Access applications, or one of
// them by id. See operator_provider_cloudflare_estate.go.

const cloudflareAccessPermission = "Account > Access: Apps and Policies > Read"

// accessAppDomains returns the public hostnames (with any path) an
// application secures: its destinations, else its deprecated
// self_hosted_domains, else its domain.
func accessAppDomains(app cloudflare.AccessApp) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d != "" && !seen[strings.ToLower(d)] {
			seen[strings.ToLower(d)] = true
			out = append(out, d)
		}
	}
	for _, dest := range app.Destinations {
		if dest.Type == "" || dest.Type == "public" {
			add(dest.URI)
		}
	}
	if len(out) == 0 {
		for _, d := range app.SelfHostedDomains {
			add(d)
		}
	}
	if len(out) == 0 {
		add(app.Domain)
	}
	return out
}

// accessDomainHost is the hostname of an Access domain ("host/path" or
// "*.host").
func accessDomainHost(domain string) string {
	host, _, _ := strings.Cut(strings.TrimSpace(domain), "/")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func accessRuleCount(app cloudflare.AccessApp) int {
	n := 0
	for _, p := range app.Policies {
		n += len(p.Include) + len(p.Exclude) + len(p.Require)
	}
	return n
}

func accessAppSummary(app cloudflare.AccessApp) gin.H {
	row := gin.H{
		"id":               app.ID,
		"name":             app.Name,
		"type":             app.Type,
		"domains":          accessAppDomains(app),
		"policies":         len(app.Policies),
		"session_duration": app.SessionDuration,
	}
	if app.UpdatedAt != nil {
		row["updated_at"] = app.UpdatedAt
	}
	return row
}

func (h *Handler) cloudflareListAccessApps(ctx context.Context, client *cloudflare.Client, provider, action, operation string) operatorOperationResponse {
	apps, err := client.ListAccessApps(ctx)
	if err != nil {
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareAccessPermission, err)
	}
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	rows := make([]gin.H, 0, len(apps))
	for _, app := range apps {
		rows = append(rows, accessAppSummary(app))
	}
	resp := operatorReadSuccess(operation, provider, action, gin.H{
		"applications": rows,
		"count":        len(rows),
		"limits": gin.H{
			"applications_per_account": limitUse(int64(len(rows)), cloudflareAccessAppsPerAccount, "applications"),
			"source":                   cloudflareLimitsSource,
		},
	})
	resp.Summary = fmt.Sprintf("cloudflare.access read completed through Enclii: %d Access application(s) in the account", len(rows))
	return resp
}

// accessRuleKinds names the selectors of a policy's rules ("email_domain",
// "everyone", "group", ...), sorted and deduplicated.
func accessRuleKinds(rules []json.RawMessage) []string {
	kinds := map[string]bool{}
	for _, raw := range rules {
		var rule map[string]json.RawMessage
		if json.Unmarshal(raw, &rule) != nil {
			continue
		}
		for kind := range rule {
			kinds[kind] = true
		}
	}
	return estateSortedKeys(kinds)
}

// accessPolicyRows describes each policy and returns the warnings an
// operator must see: a bypass or allow for everyone makes the application
// public (openToAll), and an application with no allow policy lets nobody in.
func accessPolicyRows(app cloudflare.AccessApp) (rows []gin.H, warnings []string, openToAll bool) {
	policies := append([]cloudflare.AccessAppPolicy(nil), app.Policies...)
	sort.SliceStable(policies, func(i, j int) bool { return policies[i].Precedence < policies[j].Precedence })
	rows = make([]gin.H, 0, len(policies))
	allows := 0
	for _, p := range policies {
		include := accessRuleKinds(p.Include)
		rows = append(rows, gin.H{
			"id":            p.ID,
			"name":          p.Name,
			"decision":      p.Decision,
			"precedence":    p.Precedence,
			"reusable":      p.Reusable,
			"include":       len(p.Include),
			"exclude":       len(p.Exclude),
			"require":       len(p.Require),
			"include_kinds": include,
			"exclude_kinds": accessRuleKinds(p.Exclude),
			"require_kinds": accessRuleKinds(p.Require),
		})
		if p.Decision == "allow" {
			allows++
		}
		if (p.Decision == "bypass" || p.Decision == "allow") && containsString(include, "everyone") && len(p.Require) == 0 {
			warnings = append(warnings, fmt.Sprintf("policy %q has decision %s for everyone, with no requirement: the application is open to the internet", p.Name, p.Decision))
			openToAll = true
		}
	}
	if allows == 0 && len(policies) > 0 {
		warnings = append(warnings, "no policy allows anyone in: only bypass and deny policies apply")
	}
	if len(policies) == 0 {
		warnings = append(warnings, "the application has no policy: Access denies every request to it")
	}
	return rows, warnings, openToAll
}

func (h *Handler) cloudflareReadAccessApp(ctx context.Context, client *cloudflare.Client, id, provider, action, operation string) operatorOperationResponse {
	app, err := client.GetAccessApp(ctx, id)
	if err != nil {
		if cloudflare.IsNotFound(err) {
			return operatorReadInvalid(operation, provider, action, fmt.Sprintf("no Access application %s in the account", id))
		}
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareAccessPermission, err)
	}
	policies, warnings, openToAll := accessPolicyRows(*app)
	domains := accessAppDomains(*app)

	application := accessAppSummary(*app)
	application["allowed_idps"] = len(app.AllowedIdPs)
	application["auto_redirect_to_identity"] = app.AutoRedirectToIdentity
	application["app_launcher_visible"] = app.AppLauncherVisible
	if app.CreatedAt != nil {
		application["created_at"] = app.CreatedAt
	}

	protects := h.accessProtectedHostnames(ctx, domains)
	enclii := h.accessEncliiDomains(ctx, app.ID)

	data := gin.H{
		"application": application,
		"health": gin.H{
			"policies":       len(policies),
			"allow_policies": countDecision(app.Policies, "allow"),
			"open_to_all":    openToAll,
		},
		"policies": policies,
		"limits": gin.H{
			"domains": limitUse(int64(len(domains)), cloudflareAccessDomainsPerApp, "domains"),
			"rules":   limitUse(int64(accessRuleCount(*app)), cloudflareAccessRulesPerApp, "rules"),
			"source":  cloudflareLimitsSource,
		},
		"protects":       protects,
		"enclii_domains": enclii,
		"operations":     accessOperations(enclii),
	}
	resp := operatorReadSuccess(operation, provider, action, data)
	resp.Warnings = warnings
	resp.Summary = fmt.Sprintf("cloudflare.access read completed through Enclii: %s secures %d domain(s) with %d polic(ies)", app.Name, len(domains), len(policies))
	return resp
}

func countDecision(policies []cloudflare.AccessAppPolicy, decision string) int {
	n := 0
	for _, p := range policies {
		if p.Decision == decision {
			n++
		}
	}
	return n
}

// accessProtectedHostnames lists, for each domain the application secures,
// the platform tunnel's route that serves it (and so the in-cluster backend
// behind Access) and what in Enclii declares the hostname.
func (h *Handler) accessProtectedHostnames(ctx context.Context, domains []string) gin.H {
	section := gin.H{"items": []gin.H{}}
	items := make([]gin.H, 0, len(domains))
	hosts := make([]string, 0, len(domains))
	for _, d := range domains {
		host := accessDomainHost(d)
		row := gin.H{"domain": d, "hostname": host}
		if strings.HasPrefix(host, "*.") {
			row["wildcard"] = true
		}
		items = append(items, row)
		hosts = append(hosts, host)
	}
	routes, routesErr := h.platformTunnelRoutes(ctx)
	section["routes_available"] = routesErr == nil
	if routesErr != nil {
		section["routes_error"] = routesErr.Error()
	} else {
		for _, row := range items {
			host := row["hostname"].(string)
			for _, route := range routes {
				if strings.EqualFold(strings.TrimSpace(route.Hostname), host) {
					served := gin.H{"service": route.Service}
					if route.Path != "" {
						served["path"] = route.Path
					}
					if backend, ok := clusterBackendRow(route.Service); ok {
						served["backend"] = backend
					}
					row["tunnel_route"] = served
					break
				}
			}
		}
	}

	declared, declaredErr := h.estateDeclaredHostnames(ctx, hosts)
	section["declared_available"] = declaredErr == nil
	if declaredErr != nil {
		section["declared_error"] = declaredErr.Error()
	}
	for _, row := range items {
		declaredRow(row, row["hostname"].(string), declared, declaredErr == nil)
	}
	section["items"] = items
	section["count"] = len(items)
	return section
}

// platformTunnelRoutes reads the routes of the tunnel Enclii routes through.
func (h *Handler) platformTunnelRoutes(ctx context.Context) ([]services.IngressRule, error) {
	if h.tunnelRoutesService == nil {
		return nil, errors.New("the tunnel routes service is not configured, so which route serves each hostname is unknown")
	}
	return h.tunnelRoutesService.ListRoutes(ctx)
}

// accessEncliiDomains lists the custom domains whose Zero Trust setting
// created this application.
func (h *Handler) accessEncliiDomains(ctx context.Context, appID string) gin.H {
	var (
		names []string
		err   error
	)
	switch {
	case estateAccessDomainsRead != nil:
		names, err = estateAccessDomainsRead(ctx, appID)
	case h.repos == nil || h.repos.CustomDomains == nil:
		err = errors.New("the custom domain repository is unavailable")
	default:
		names, err = h.repos.CustomDomains.DomainsWithAccessApplication(ctx, appID)
	}
	if err != nil {
		return gin.H{"available": false, "error": err.Error()}
	}
	if names == nil {
		names = []string{}
	}
	return gin.H{"available": true, "items": names, "count": len(names)}
}

func accessOperations(enclii gin.H) []gin.H {
	managed, _ := enclii["count"].(int)
	zeroTrust := estateOperation("zero-trust", "Turn Zero Trust off for a custom domain", "none", false,
		"The only Access change Enclii makes is a custom domain's Zero Trust setting, which creates or deletes that domain's application. It is not plan-guarded yet, so it is not offered here.", "")
	if managed == 0 {
		zeroTrust["detail"] = "No Enclii custom domain created this application, so Enclii changes nothing about it."
	}
	return []gin.H{
		zeroTrust,
		estateOperation("access-policy-change", "Change the application or its policies", "none", false,
			"Not an Enclii operation yet: no plan-guarded Access write exists, so policies change outside Enclii.", ""),
	}
}
