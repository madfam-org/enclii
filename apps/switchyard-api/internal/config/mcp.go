package config

import (
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/viper"
)

// MCPConfig configures the native read-only Waybill endpoint (RFC 0051).
type MCPConfig struct {
	Enabled       bool   // ENCLII_MCP_ENABLED, default false
	ReadClients   string // ENCLII_MCP_READ_CLIENTS, comma-separated client_id@organization_id
	RatePerMinute int    // ENCLII_MCP_RATE_PER_MINUTE, default 60
	Burst         int    // ENCLII_MCP_BURST, default 10
}

var januaClientID = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]{8,56}$`)

// ClientBindings validates the complete operator-declared allowlist. A bad
// entry leaves MCP unmounted without affecting the rest of the API.
func (c MCPConfig) ClientBindings() (map[string]string, error) {
	if strings.TrimSpace(c.ReadClients) == "" {
		return nil, errors.New("ENCLII_MCP_READ_CLIENTS is empty")
	}
	bindings := make(map[string]string)
	for _, entry := range strings.Split(c.ReadClients, ",") {
		client, org, ok := strings.Cut(strings.TrimSpace(entry), "@")
		id, err := uuid.Parse(org)
		if !ok || !januaClientID.MatchString(client) || err != nil || id == uuid.Nil || id.String() != org {
			return nil, errors.New("ENCLII_MCP_READ_CLIENTS requires client_id@organization_id entries with canonical Janua IDs")
		}
		if _, duplicate := bindings[client]; duplicate {
			return nil, errors.New("ENCLII_MCP_READ_CLIENTS repeats a client ID")
		}
		bindings[client] = org
	}
	return bindings, nil
}

func loadMCPConfig() MCPConfig {
	viper.SetDefault("mcp-enabled", false)
	viper.SetDefault("mcp-read-clients", "")
	viper.SetDefault("mcp-rate-per-minute", 60)
	viper.SetDefault("mcp-burst", 10)
	return MCPConfig{
		Enabled:       viper.GetBool("mcp-enabled"),
		ReadClients:   viper.GetString("mcp-read-clients"),
		RatePerMinute: viper.GetInt("mcp-rate-per-minute"),
		Burst:         viper.GetInt("mcp-burst"),
	}
}
