package api

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// providers.cloudflare.tunnel: the account's cloudflared tunnels, or one of
// them by UUID. See operator_provider_cloudflare_estate.go.

const cloudflareTunnelPermission = "Account > Cloudflare Tunnel > Read"

// platformTunnelID is the tunnel switchyard-api routes junctions through
// (ENCLII_CLOUDFLARE_TUNNEL_ID), empty when none is configured.
func (h *Handler) platformTunnelID() string {
	if h == nil || h.config == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(h.config.CloudflareTunnelID))
}

func tunnelSummary(t cloudflare.Tunnel, platformID string) gin.H {
	clients := map[string]bool{}
	colos := map[string]bool{}
	for _, conn := range t.Connections {
		if conn.ClientID != "" {
			clients[conn.ClientID] = true
		}
		if conn.ColoName != "" {
			colos[conn.ColoName] = true
		}
	}
	row := gin.H{
		"id":            t.ID,
		"name":          t.Name,
		"status":        t.Status,
		"created_at":    t.CreatedAt,
		"remote_config": t.RemoteConfig,
		"type":          t.TunnelType,
		"connectors":    len(clients),
		"colos":         estateSortedKeys(colos),
		"platform":      platformID != "" && strings.EqualFold(t.ID, platformID),
	}
	if t.ConnsActiveAt != nil {
		row["conns_active_at"] = t.ConnsActiveAt
	}
	return row
}

func estateSortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (h *Handler) cloudflareListTunnels(ctx context.Context, client *cloudflare.Client, provider, action, operation string) operatorOperationResponse {
	tunnels, err := client.ListAccountTunnels(ctx)
	if err != nil {
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareTunnelPermission, err)
	}
	platformID := h.platformTunnelID()
	rows := make([]gin.H, 0, len(tunnels))
	healthy := 0
	for _, t := range tunnels {
		rows = append(rows, tunnelSummary(t, platformID))
		if t.Status == "healthy" {
			healthy++
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		pi, _ := rows[i]["platform"].(bool)
		pj, _ := rows[j]["platform"].(bool)
		if pi != pj {
			return pi
		}
		return fmt.Sprint(rows[i]["name"]) < fmt.Sprint(rows[j]["name"])
	})
	resp := operatorReadSuccess(operation, provider, action, gin.H{
		"tunnels": rows,
		"count":   len(rows),
		"limits": gin.H{
			"tunnels_per_account": limitUse(int64(len(rows)), cloudflareTunnelsPerAccount, "tunnels"),
			"source":              cloudflareLimitsSource,
		},
		"platform_tunnel_configured": platformID != "",
	})
	resp.Summary = fmt.Sprintf("cloudflare.tunnel read completed through Enclii: %d tunnel(s) in the account, %d healthy", len(rows), healthy)
	return resp
}

// tunnelConnectorRows summarises each connector and the tunnel's connections
// as a whole. A connector whose config_version is behind the configuration's
// version has not picked up the latest routes.
func tunnelConnectorRows(connectors []cloudflare.TunnelConnector, configVersion int, configKnown bool) ([]gin.H, gin.H) {
	rows := make([]gin.H, 0, len(connectors))
	colos := map[string]bool{}
	versions := map[string]bool{}
	active, pending, stale := 0, 0, 0
	for _, c := range connectors {
		connColos := map[string]bool{}
		connActive, connPending := 0, 0
		for _, conn := range c.Conns {
			if conn.IsPendingReconnect {
				connPending++
				continue
			}
			connActive++
			if conn.ColoName != "" {
				connColos[conn.ColoName] = true
				colos[conn.ColoName] = true
			}
		}
		active += connActive
		pending += connPending
		if c.Version != "" {
			versions[c.Version] = true
		}
		row := gin.H{
			"id":                  c.ID,
			"arch":                c.Arch,
			"version":             c.Version,
			"config_version":      c.ConfigVersion,
			"connections":         connActive,
			"pending_reconnect":   connPending,
			"colos":               estateSortedKeys(connColos),
			"features":            c.Features,
			"behind_config":       configKnown && c.ConfigVersion < configVersion,
			"edge_connections_ok": connActive > 0,
		}
		if c.RunAt != nil {
			row["run_at"] = c.RunAt
		}
		if configKnown && c.ConfigVersion < configVersion {
			stale++
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return fmt.Sprint(rows[i]["id"]) < fmt.Sprint(rows[j]["id"]) })
	return rows, gin.H{
		"connectors":               len(connectors),
		"connections":              active,
		"pending_reconnect":        pending,
		"colos":                    estateSortedKeys(colos),
		"cloudflared_versions":     estateSortedKeys(versions),
		"connectors_behind_config": stale,
	}
}

func (h *Handler) cloudflareReadTunnel(ctx context.Context, client *cloudflare.Client, id, provider, action, operation string) operatorOperationResponse {
	tunnel, err := client.GetTunnelByID(ctx, id)
	if err != nil {
		if cloudflare.IsNotFound(err) {
			return operatorReadInvalid(operation, provider, action, fmt.Sprintf("no tunnel %s in the account", id))
		}
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareTunnelPermission, err)
	}
	if tunnel.DeletedAt != nil {
		return operatorReadInvalid(operation, provider, action, fmt.Sprintf("tunnel %s was deleted", id))
	}
	platform := h.platformTunnelID() != "" && strings.EqualFold(tunnel.ID, h.platformTunnelID())
	var warnings []string

	// Each section is read on its own; one that fails is reported in place.
	configSection := gin.H{"available": false, "remote_config": tunnel.RemoteConfig}
	var config *cloudflare.TunnelConfigurationVersion
	if tunnel.RemoteConfig {
		cfg, cfgErr := client.GetTunnelConfigurationVersion(ctx, id)
		if cfgErr != nil {
			configSection["error"] = cloudflareSectionError(cfgErr)
			warnings = append(warnings, "the tunnel configuration could not be read: "+cfgErr.Error())
		} else {
			config = cfg
			configSection["available"] = true
			configSection["version"] = cfg.Version
			configSection["bytes"] = cfg.Bytes
			configSection["source"] = cfg.Source
			if cfg.CreatedAt != nil {
				configSection["updated_at"] = cfg.CreatedAt
			}
		}
	} else {
		configSection["detail"] = "the tunnel is locally managed: its routes live in a config file on the hosts that run it, which the Cloudflare API cannot read"
	}

	connectors, connErr := client.ListTunnelConnectors(ctx, id)
	connectorSection := gin.H{"available": connErr == nil}
	health := gin.H{"status": tunnel.Status}
	if tunnel.ConnsActiveAt != nil {
		health["conns_active_at"] = tunnel.ConnsActiveAt
	}
	var connectorCount int
	if connErr != nil {
		connectorSection["error"] = cloudflareSectionError(connErr)
		warnings = append(warnings, "the tunnel's connectors could not be read: "+connErr.Error())
	} else {
		rows, summary := tunnelConnectorRows(connectors, configVersionOf(config), config != nil)
		connectorSection["items"] = rows
		for k, v := range summary {
			health[k] = v
		}
		connectorCount = len(connectors)
		if stale, _ := summary["connectors_behind_config"].(int); stale > 0 {
			warnings = append(warnings, fmt.Sprintf("%d connector(s) run an older configuration than version %d: their routes are not current", stale, configVersionOf(config)))
		}
		if connectorCount == 1 {
			warnings = append(warnings, "one connector runs this tunnel: losing it takes every route off the air")
		}
	}
	if tunnel.Status != "healthy" {
		warnings = append(warnings, fmt.Sprintf("Cloudflare reports the tunnel %s", tunnel.Status))
	}

	limits := gin.H{"source": cloudflareLimitsSource}
	if connErr == nil {
		limits["replicas"] = limitUse(int64(connectorCount), cloudflareReplicasPerTunnel, "connectors")
	}
	if config != nil {
		limits["configuration_bytes"] = limitUse(int64(config.Bytes), cloudflareTunnelConfigMaxBytes, "bytes")
	}

	routes := tunnelRouteSection(config)
	if config != nil {
		h.annotateTunnelRoutes(ctx, routes)
		if note, _ := routes["declared_error"].(string); note != "" {
			warnings = append(warnings, "which route hostnames Enclii declares is unknown: "+note)
		}
		if undeclared, _ := routes["undeclared_count"].(int); undeclared > 0 && platform {
			warnings = append(warnings, fmt.Sprintf("%d route(s) on the platform tunnel serve a hostname no junction or custom domain declares: nothing in Enclii keeps them", undeclared))
		}
	}

	data := gin.H{
		"tunnel":        tunnelSummary(*tunnel, h.platformTunnelID()),
		"platform":      platform,
		"health":        health,
		"connectors":    connectorSection,
		"configuration": configSection,
		"limits":        limits,
		"routes":        routes,
		"operations":    h.tunnelOperations(platform),
	}
	resp := operatorReadSuccess(operation, provider, action, data)
	resp.Warnings = warnings
	resp.Summary = fmt.Sprintf("cloudflare.tunnel read completed through Enclii: %s is %s with %d connector(s)", tunnel.Name, tunnel.Status, connectorCount)
	return resp
}

func configVersionOf(cfg *cloudflare.TunnelConfigurationVersion) int {
	if cfg == nil {
		return 0
	}
	return cfg.Version
}

// tunnelRouteSection lists a remotely-managed tunnel's ingress rules: each
// hostname route with its origin, and the catch-all rule apart.
func tunnelRouteSection(cfg *cloudflare.TunnelConfigurationVersion) gin.H {
	section := gin.H{"available": cfg != nil}
	if cfg == nil {
		return section
	}
	items := []gin.H{}
	namespaces := map[string]int{}
	for _, rule := range cfg.Config.Ingress {
		if strings.TrimSpace(rule.Hostname) == "" {
			section["catch_all"] = rule.Service
			continue
		}
		row := gin.H{"hostname": strings.ToLower(rule.Hostname), "service": rule.Service}
		if rule.Path != "" {
			row["path"] = rule.Path
		}
		if backend, ok := clusterBackendRow(rule.Service); ok {
			row["backend"] = backend
			namespaces[backend["namespace"].(string)]++
		}
		items = append(items, row)
	}
	byNamespace := make([]gin.H, 0, len(namespaces))
	for ns, n := range namespaces {
		byNamespace = append(byNamespace, gin.H{"namespace": ns, "routes": n})
	}
	sort.Slice(byNamespace, func(i, j int) bool {
		ni, nj := byNamespace[i]["routes"].(int), byNamespace[j]["routes"].(int)
		if ni != nj {
			return ni > nj
		}
		return byNamespace[i]["namespace"].(string) < byNamespace[j]["namespace"].(string)
	})
	section["items"] = items
	section["count"] = len(items)
	section["by_namespace"] = byNamespace
	return section
}

// annotateTunnelRoutes marks each route with what in Enclii declares its
// hostname.
func (h *Handler) annotateTunnelRoutes(ctx context.Context, routes gin.H) {
	items, _ := routes["items"].([]gin.H)
	if len(items) == 0 {
		return
	}
	hosts := make([]string, 0, len(items))
	for _, row := range items {
		hosts = append(hosts, row["hostname"].(string))
	}
	declared, err := h.estateDeclaredHostnames(ctx, hosts)
	if err != nil {
		routes["declared_error"] = err.Error()
		return
	}
	undeclared := 0
	for _, row := range items {
		declaredRow(row, row["hostname"].(string), declared, true)
		if kinds, _ := row["declared_by"].([]string); len(kinds) == 0 {
			undeclared++
		}
	}
	routes["declared_count"] = len(items) - undeclared
	routes["undeclared_count"] = undeclared
}

func (h *Handler) tunnelOperations(platform bool) []gin.H {
	reconcile := estateOperation("tunnels-apply", "Reconcile a project's junction routes", "cli",
		platform && h.tunnelRoutesService != nil,
		"Dry run, review every row, then apply with --expect-plan set to the reviewed plan's fingerprint and a reason.",
		"enclii providers cloudflare tunnels-apply --project <slug>")
	if !platform {
		reconcile["available"] = false
		reconcile["detail"] = "Enclii reconciles routes on the platform tunnel only; this tunnel's routes are changed outside Enclii."
	}
	return []gin.H{
		reconcile,
		cloudflaredRestartOperation(platform),
	}
}

// The platform tunnel's connectors are the cloudflared Deployment in the
// cloudflare-tunnel namespace (infra/k8s/production/cloudflared-unified.yaml),
// so restarting them is the audited ops.pods.restart.
func cloudflaredRestartOperation(platform bool) gin.H {
	if !platform {
		return estateOperation("pods-restart", "Restart the connectors", "none", false,
			"Enclii runs the platform tunnel's connectors only; this tunnel's connectors run outside the cluster.", "")
	}
	op := estateOperation("pods-restart", "Restart the connectors", "cli", true,
		"An audited rollout restart of the cloudflared Deployment: a dry run first, then --apply with a reason.",
		"enclii ops pods restart deployment/"+cloudflaredDeployment+" -n "+cloudflaredNamespace)
	if refusal := restartNamespaceRefusal(cloudflaredNamespace, opsRestartAllowlist()); refusal != "" {
		op["available"] = false
		op["detail"] = "Refused on this API instance: " + refusal + "."
	}
	return op
}

const (
	cloudflaredNamespace  = "cloudflare-tunnel"
	cloudflaredDeployment = "cloudflared"
)
