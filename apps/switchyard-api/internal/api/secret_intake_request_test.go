package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

func pilotIntakeFixture() secretIntakeSubmitRequest {
	id := func(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n) }
	return secretIntakeSubmitRequest{
		Target: "forgesight/brand-pilot",
		Reason: "ForgeSight brand pilot initialization",
		Values: map[string]string{
			"FORGESIGHT_BRANDS_ORG_MAP":         id(1) + ":" + id(2),
			"FORGESIGHT_BRANDS_VENDOR_IDS":      id(3),
			"FORGESIGHT_BRANDS_STAFF_IDS":       id(4),
			"FORGESIGHT_BRANDS_MACHINE_BINDING": "jnc_" + "Fixture1" + ":" + id(1),
		},
	}
}

func TestForgeSightPilotWireContract(t *testing.T) {
	want := pilotIntakeFixture()
	data, err := json.Marshal(want)
	require.NoError(t, err)
	var got secretIntakeSubmitRequest
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, want, got)
	body := string(data)
	add := func(field string) string { return "{" + field + "," + body[1:] }
	for _, invalid := range []string{
		add(`"target":"unrelated"`),
		add(`"reason":"private-fixture"`),
		add(`"generate":[]`),
		strings.Replace(body, `"FORGESIGHT_BRANDS_MACHINE_BINDING":`, `"FORGESIGHT_BRANDS_MACHINE_BINDING":"private-fixture","FORGESIGHT_BRANDS_MACHINE_BINDING":`, 1),
		strings.Replace(body, `"FORGESIGHT_BRANDS_MACHINE_BINDING":`, `"other":"private-fixture","FORGESIGHT_BRANDS_MACHINE_BINDING":`, 1),
		add(`"waybill_initialize":false`),
		add(`"extra":"private-fixture"`),
		add(`"values":{"FORGESIGHT_BRANDS_STAFF_IDS":"private-fixture"}`),
		strings.Replace(body, `"FORGESIGHT_BRANDS_STAFF_IDS":`, `"FORGESIGHT_BRANDS_STAFF_IDS":"private-fixture","FORGESIGHT_BRANDS_STAFF_IDS":`, 1),
		strings.Replace(body, `,"FORGESIGHT_BRANDS_STAFF_IDS":`, `},"values":{"FORGESIGHT_BRANDS_STAFF_IDS":`, 1),
		strings.Replace(body, `"target"`, `"Target"`, 1),
		strings.Replace(body, want.Reason, "private-fixture", 1),
		strings.Replace(body, want.Target, " "+want.Target, 1),
		strings.Replace(body, `"`+want.Values["FORGESIGHT_BRANDS_STAFF_IDS"]+`"`, `null`, 1),
	} {
		var req secretIntakeSubmitRequest
		require.ErrorIs(t, json.Unmarshal([]byte(invalid), &req), secretsintake.ErrInvalidForgeSightBrandPilot)
	}
}

func TestOtherIntakeRequestsKeepExistingWireContract(t *testing.T) {
	for _, body := range []string{
		`{"target":"forgesight/dhanam-brands-client","values":{"dhanam_brands_client_id":"fixture"},"reason":"ordinary"}`,
		`{"target":"enclii/waybill-internal-api-key","waybill_initialize":true,"reason":"ordinary"}`,
		`{"Target":"other","generate":["test"],"extra":{},"reason":"ordinary"}`,
	} {
		type previous secretIntakeSubmitRequest
		var old previous
		var got secretIntakeSubmitRequest
		require.NoError(t, json.Unmarshal([]byte(body), &old))
		require.NoError(t, json.Unmarshal([]byte(body), &got))
		require.Equal(t, secretIntakeSubmitRequest(old), got)
	}
}
