// Package depotidentity verifies Janua user identities at an opted-in addon's
// data API. Database admission is a separate decision owned by that addon.
package depotidentity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

type Binding struct {
	AddonID  string `json:"addon_id"`
	ClientID string `json:"client_id"`
	TenantID string `json:"tenant_id"`
}

func (b Binding) Audience() string { return "urn:enclii:depot:" + b.AddonID }

var clientID = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]{8,56}$`)
var switchyardImage = regexp.MustCompile(`^ghcr\.io/madfam-org/enclii/switchyard-api@sha256:[a-f0-9]{64}$`)

func canonicalID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func (b Binding) valid() bool {
	return canonicalID(b.AddonID) && canonicalID(b.TenantID) && clientID.MatchString(b.ClientID)
}

func validIssuer(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Path == ""
}

type Config struct {
	Image, Issuer string
	Bindings      map[string]Binding
}

// ParseConfig reads operator-owned settings. A client cannot be reused across
// addons, and the audience is derived from the full immutable addon ID.
func ParseConfig(raw, image, issuer string) (Config, error) {
	if strings.TrimSpace(raw) == "" {
		return Config{}, nil
	}
	if !validIssuer(issuer) || !switchyardImage.MatchString(image) {
		return Config{}, errors.New("Depot bindings require an HTTPS Janua issuer and a digest-pinned Switchyard image")
	}
	var rows []Binding
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rows); err != nil || len(rows) == 0 {
		return Config{}, errors.New("invalid Depot binding list")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Config{}, errors.New("unexpected trailing Depot binding data")
	}
	c := Config{Image: image, Issuer: issuer, Bindings: make(map[string]Binding)}
	clients := map[string]bool{}
	for i, b := range rows {
		if !b.valid() || c.Bindings[b.AddonID].AddonID != "" || clients[b.ClientID] {
			return Config{}, fmt.Errorf("invalid or repeated Depot identity binding at index %d", i)
		}
		c.Bindings[b.AddonID] = b
		clients[b.ClientID] = true
	}
	return c, nil
}
