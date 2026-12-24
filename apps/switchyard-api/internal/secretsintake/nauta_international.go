package secretsintake

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	nautaInternationalTarget = "nauta/international-bank-details"
	nautaInternationalKey    = "international_bank_details"
	maxNautaDetailsBytes     = 32 * 1024
)

var (
	nautaAccount    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 -]{3,40}[a-zA-Z0-9]$`)
	nautaBIC        = regexp.MustCompile(`^[A-Za-z]{6}[A-Za-z0-9]{2}([A-Za-z0-9]{3})?$`)
	nautaCurrency   = regexp.MustCompile(`^[A-Za-z]{3}$`)
	errNautaDetails = errors.New("expected one valid international_bank_details JSON object matching Nauta's international receiving schema")
)

// ValidateNautaInternationalDetails validates before normalization or persistence.
// Errors never include supplied keys, values or decoder diagnostics.
func ValidateNautaInternationalDetails(targetID string, values map[string]string) error {
	if targetID != nautaInternationalTarget {
		return nil
	}
	if len(values) != 1 {
		return errNautaDetails
	}
	for key, raw := range values {
		if strings.ToUpper(strings.TrimSpace(key)) != strings.ToUpper(nautaInternationalKey) ||
			len(raw) > maxNautaDetailsBytes || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\r\n") {
			return errNautaDetails
		}
		d := json.NewDecoder(strings.NewReader(strings.TrimSpace(raw)))
		if !nautaDetailsObject(d, false) {
			return errNautaDetails
		}
		if _, err := d.Token(); err != io.EOF {
			return errNautaDetails
		}
	}
	return nil
}

// Match JavaScript trim and whitespace removal in Nauta's bank-details.ts.
func nautaSpace(r rune) bool {
	return r == '\ufeff' || (r != '\u0085' && unicode.IsSpace(r))
}

// Token decoding keeps field names case-sensitive and rejects duplicates at
// both levels. The only nested object allowed is the optional intermediary.
func nautaDetailsObject(d *json.Decoder, intermediary bool) bool {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		if key == "intermediario" {
			if intermediary || !nautaDetailsObject(d, true) {
				return false
			}
			continue
		}
		tok, err = d.Token()
		value, ok := tok.(string)
		value = strings.TrimFunc(value, nautaSpace)
		if err != nil || !ok || value == "" {
			return false
		}
		switch key {
		case "banco":
		case "cuenta":
			if !nautaAccount.MatchString(value) {
				return false
			}
		case "swiftBic":
			if !nautaBIC.MatchString(strings.Join(strings.FieldsFunc(value, nautaSpace), "")) {
				return false
			}
		case "monedaCuenta":
			if intermediary || !nautaCurrency.MatchString(value) {
				return false
			}
		case "beneficiario", "direccionBeneficiario", "direccionBanco", "referencia":
			if intermediary {
				return false
			}
		default:
			return false
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || !seen["banco"] || !seen["swiftBic"] {
		return false
	}
	return intermediary || (seen["beneficiario"] && seen["direccionBanco"] && seen["cuenta"] && seen["monedaCuenta"] && seen["referencia"])
}
