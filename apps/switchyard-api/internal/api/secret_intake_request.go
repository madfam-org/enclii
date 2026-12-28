package api

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

type secretIntakeSubmitRequest struct {
	WaybillInitialize bool              `json:"waybill_initialize,omitempty"`
	Target            string            `json:"target"`
	Values            map[string]string `json:"values"`
	// Generate names keys Switchyard should mint itself with crypto/rand. The
	// value is written to Vault and never returned, logged, or echoed — the
	// point is that a strong shared key can exist without any human, agent or
	// terminal scrollback ever holding a copy of it.
	Generate []string `json:"generate,omitempty"`
	Reason   string   `json:"reason"`
}

func (r *secretIntakeSubmitRequest) UnmarshalJSON(raw []byte) error {
	type ordinary secretIntakeSubmitRequest
	err := json.Unmarshal(raw, (*ordinary)(r))
	if strings.TrimSpace(r.Target) != secretsintake.ForgeSightBrandPilotTarget {
		return err
	}
	// A receipt retains the reason. Never accept free text for this target.
	// Inspect the original object before duplicate properties disappear into
	// a map, including two partial "values" objects that would otherwise merge.
	if err != nil || r.Target != secretsintake.ForgeSightBrandPilotTarget ||
		r.Reason != secretsintake.ForgeSightBrandPilotReason ||
		!pilotRequestObject(json.NewDecoder(bytes.NewReader(raw)), false) {
		return secretsintake.ErrInvalidForgeSightBrandPilot
	}
	return nil
}

// Require three unique envelope fields and four unique selection fields.
// ForgeSightBrandPilotProperties checks the exact inner names and contents.
func pilotRequestObject(d *json.Decoder, values bool) bool {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	fields := 3
	if values {
		fields = 4
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] || len(seen) == fields {
			return false
		}
		seen[key] = true
		if !values {
			switch key {
			case "values":
				if !pilotRequestObject(d, true) {
					return false
				}
				continue
			case "target", "reason":
			default:
				return false
			}
		}
		value, err := d.Token()
		if _, ok := value.(string); err != nil || !ok {
			return false
		}
	}
	end, err := d.Token()
	return err == nil && end == json.Delim('}') && len(seen) == fields
}
