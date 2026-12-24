package secretsintake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	nautaPanalProducers = "nauta/erp-notification-producers"
	karafielPanalPilot  = "karafiel/nauta-panal-pilot"
	karafielPanalClient = "karafiel/nauta-panal-client"
	dhanamPanalPilot    = "dhanam/nauta-panal-pilot"
	dhanamPanalClient   = "dhanam/nauta-panal-client"
	avalaPanalPilot     = "avala/nauta-panal-pilot"
	avalaPanalClient    = "avala/nauta-panal-client"
	maxPanalConfigBytes = 32 * 1024
	maxPanalProducers   = 64
	maxPanalRecipients  = 10
)

var panalEnrollmentTargets = map[string]Target{
	nautaPanalProducers: {
		VaultPath: "secret/nauta", Namespace: "nauta",
		ExternalSecret: "nauta-erp-notification-producers", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"published_plinth_producers"},
	},
	karafielPanalPilot: {
		VaultPath: "secret/karafiel", Namespace: "karafiel",
		ExternalSecret: "karafiel-nauta-panal-pilot", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_panal_pilot"},
	},
	karafielPanalClient: {
		VaultPath: "secret/karafiel", Namespace: "karafiel",
		ExternalSecret: "karafiel-nauta-panal-client", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_panal_client_id", "nauta_panal_client_secret"},
	},
	// Avala and Dhanam keep one ExternalSecret per app for both halves: the
	// pilot and the pair are separate writes into the same Vault path (intake
	// merges properties), and the consumer reads all three properties at once.
	dhanamPanalPilot: {
		VaultPath: "secret/dhanam", Namespace: "dhanam",
		ExternalSecret: "dhanam-nauta-panal", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_payment_alert_pilot"},
	},
	dhanamPanalClient: {
		VaultPath: "secret/dhanam", Namespace: "dhanam",
		ExternalSecret: "dhanam-nauta-panal", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_payment_alert_client_id", "nauta_payment_alert_client_secret"},
	},
	avalaPanalPilot: {
		VaultPath: "secret/avala", Namespace: "avala",
		ExternalSecret: "avala-nauta-panal", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_panal_pilot"},
	},
	avalaPanalClient: {
		VaultPath: "secret/avala", Namespace: "avala",
		ExternalSecret: "avala-nauta-panal", // pragma: allowlist secret -- Kubernetes object name
		Keys:           []string{"nauta_panal_client_id", "nauta_panal_client_secret"},
	},
}

var (
	panalClientIDShape     = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]{8,56}$`)
	panalClientSecretShape = regexp.MustCompile(`^jns_[A-Za-z0-9_-]{64}$`)
	panalSubjectShape      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
	dhanamPanalIDShape     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)
	panalTaxpayerShape     = regexp.MustCompile(`^[A-ZÑ&]{3,4}[0-9]{6}[A-Z0-9]{3}$`)
)

// ValidatePanalEnrollment rejects invalid supplied configuration before Vault is
// called. It validates the shape; the app owners attest tenant and member access.
func ValidatePanalEnrollment(targetID string, values map[string]interface{}) error {
	switch targetID {
	case nautaPanalProducers:
		raw, _ := values["published_plinth_producers"].(string)
		if len(values) != 1 || !validPanalProducers(raw) {
			return fmt.Errorf("invalid Panal producer bindings")
		}
	case karafielPanalPilot:
		raw, _ := values["nauta_panal_pilot"].(string)
		if len(values) != 1 || !validKarafielPanalPilot(raw) {
			return fmt.Errorf("invalid Karafiel Panal pilot binding")
		}
	case karafielPanalClient:
		if len(values) != 2 || !validPanalClientPair(values, "nauta_panal_client_id", "nauta_panal_client_secret") {
			return fmt.Errorf("Karafiel Panal credentials require one complete Janua client pair")
		}
	case dhanamPanalPilot:
		raw, _ := values["nauta_payment_alert_pilot"].(string)
		if len(values) != 1 || !validDhanamPanalPilot(raw) {
			return fmt.Errorf("invalid Dhanam Panal pilot binding")
		}
	case dhanamPanalClient:
		if len(values) != 2 || !validPanalClientPair(values, "nauta_payment_alert_client_id", "nauta_payment_alert_client_secret") {
			return fmt.Errorf("Dhanam Panal credentials require one complete Janua client pair")
		}
	case avalaPanalPilot:
		// The pilot and the pair are separate writes, so the pilot's client_id
		// cannot be compared with the filed pair here, and this validator never
		// reads Vault. Avala's publisher refuses to run when they differ
		// (apps/api/src/modules/notification/panal-notification-publisher.ts,
		// the pilot.client_id !== clientId check).
		raw, _ := values["nauta_panal_pilot"].(string)
		var pilot panalSubjectBinding
		if len(values) != 1 || !validPanalConfig(raw) ||
			!decodePanalObject([]byte(raw), &pilot, "janua_organization_id", "client_id", "recipients") ||
			!pilot.valid() {
			return fmt.Errorf("invalid Avala Panal pilot binding")
		}
	case avalaPanalClient:
		if len(values) != 2 || !validPanalClientPair(values, "nauta_panal_client_id", "nauta_panal_client_secret") {
			return fmt.Errorf("Avala Panal credentials require one complete Janua client pair")
		}
	}
	return nil
}

func validPanalClientPair(values map[string]interface{}, idKey, secretKey string) bool {
	id, _ := values[idKey].(string)
	credential, _ := values[secretKey].(string)
	return panalClientIDShape.MatchString(id) && panalClientSecretShape.MatchString(credential)
}

func validPanalProducers(raw string) bool {
	var rows []json.RawMessage
	if !validPanalConfig(raw) || json.Unmarshal([]byte(raw), &rows) != nil || rows == nil || len(rows) > maxPanalProducers {
		return false
	}
	clients := make(map[string]bool, len(rows))
	destinations := make(map[[2]string]bool, len(rows))
	for _, row := range rows {
		var producer struct {
			ClientID       string `json:"clientId"`
			ModuleSlug     string `json:"moduleSlug"`
			OrganizationID string `json:"januaOrganizationId"`
		}
		if !decodePanalObject(row, &producer, "clientId", "moduleSlug", "januaOrganizationId") {
			return false
		}
		// Only modules with source-reviewed enrollment projections are admitted.
		if !slices.Contains([]string{"karafiel", "dhanam", "avala"}, producer.ModuleSlug) || !panalClientIDShape.MatchString(producer.ClientID) || !validPanalUUID(producer.OrganizationID) {
			return false
		}
		destination := [2]string{producer.OrganizationID, producer.ModuleSlug}
		if clients[producer.ClientID] || destinations[destination] {
			return false
		}
		clients[producer.ClientID], destinations[destination] = true, true
	}
	return true
}

type panalSubjectBinding struct {
	OrganizationID string   `json:"janua_organization_id"`
	ClientID       string   `json:"client_id"`
	Recipients     []string `json:"recipients"`
}

func (p panalSubjectBinding) valid() bool {
	if !validPanalUUID(p.OrganizationID) || !panalClientIDShape.MatchString(p.ClientID) || len(p.Recipients) == 0 || len(p.Recipients) > maxPanalRecipients {
		return false
	}
	recipients := make(map[string]bool, len(p.Recipients))
	for _, subject := range p.Recipients {
		if !panalSubjectShape.MatchString(subject) || recipients[subject] {
			return false
		}
		recipients[subject] = true
	}
	return true
}

func validKarafielPanalPilot(raw string) bool {
	var pilot struct {
		RFC string `json:"rfc"`
		panalSubjectBinding
	}
	data := []byte(raw)
	if !validPanalConfig(raw) || !decodePanalObject(data, &pilot, "rfc", "janua_organization_id", "client_id", "recipients") {
		return false
	}
	return panalTaxpayerShape.MatchString(pilot.RFC) && pilot.RFC != "XAXX010101000" && pilot.RFC != "XEXX010101000" && pilot.valid()
}

func validDhanamPanalPilot(raw string) bool {
	var pilot struct {
		SpaceID        string            `json:"spaceId"`
		OrganizationID string            `json:"januaOrganizationId"`
		Recipients     []json.RawMessage `json:"recipients"`
	}
	data := []byte(raw)
	if !validPanalConfig(raw) || !decodePanalObject(data, &pilot, "spaceId", "januaOrganizationId", "recipients") {
		return false
	}
	if !validPanalUUID(pilot.SpaceID) || !validPanalUUID(pilot.OrganizationID) || len(pilot.Recipients) == 0 || len(pilot.Recipients) > maxPanalRecipients {
		return false
	}
	users := make(map[string]bool, len(pilot.Recipients))
	subjects := make(map[string]bool, len(pilot.Recipients))
	for _, rawRecipient := range pilot.Recipients {
		var recipient struct {
			UserID       string `json:"userId"`
			JanuaSubject string `json:"januaSubject"`
		}
		if !decodePanalObject(rawRecipient, &recipient, "userId", "januaSubject") {
			return false
		}
		if !dhanamPanalIDShape.MatchString(recipient.UserID) || !dhanamPanalIDShape.MatchString(recipient.JanuaSubject) || users[recipient.UserID] || subjects[recipient.JanuaSubject] {
			return false
		}
		users[recipient.UserID], subjects[recipient.JanuaSubject] = true, true
	}
	return true
}

func validPanalConfig(raw string) bool {
	return len(raw) <= maxPanalConfigBytes && utf8.ValidString(raw)
}

func validPanalUUID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}

// encoding/json struct decoding allows repeated keys and case-insensitive field
// names. Enrollment records require the source contracts' exact names once each.
func decodePanalObject(data []byte, target interface{}, fields ...string) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool, len(fields))
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || !slices.Contains(fields, key) || seen[key] {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
		seen[key] = true
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || len(seen) != len(fields) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF && json.Unmarshal(data, target) == nil
}
