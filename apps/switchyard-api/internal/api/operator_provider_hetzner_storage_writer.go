package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/storagebox"
)

// providers.hetzner.storage-writer-apply: give one backup stream its own
// Storage Box subaccount and an in-cluster writer (internal-devops RFC 0102,
// owner rulings IR-7 and IR-10, 2026-12-16).
//
// One subaccount per writer, home directory = the stream's folder, so a writer
// can touch nothing but its own stream. Enclii generates the subaccount's
// password, the writer's SSH key (and, for pgbackrest, repo2's cipher
// passphrase) and keeps them in Vault; no person sees them, and the password
// is never projected into the cluster. The password is used once, over SSH on
// the box's port 23, to install the key: pgBackRest's SFTP repositories
// authenticate with a key only, Hetzner keeps a subaccount's authorized keys
// inside its own home directory, and the Hetzner API cannot set them.
//
// Order matters for crash safety: the credentials go to Vault (state=pending)
// before the subaccount is created, so a subaccount never exists whose
// password nobody holds. A run cut short is finished by the dry run's
// "resume" plan. Enclii never deletes or resets a subaccount.
//
// The docs: docs/runbooks/STORAGE_BOX_WRITERS.md.

const (
	storageWriterAction = "storage-writer-apply"
	archiveStream       = "labspace-archives"

	// The labels Enclii puts on a writer's subaccount, by which it finds it.
	storageBoxManagedLabel = "managed-by"
	storageBoxStreamLabel  = "enclii.dev/stream"

	// storageBoxWriterVaultPath holds every writer's properties, under a
	// per-stream prefix: the switchyard writer policy already covers it, and
	// the ExternalSecrets that project a writer's key read explicit properties.
	storageBoxWriterVaultPath = "secret/enclii"
	storageBoxWriterNamespace = "data"

	// storageBoxEnrollBudget keeps an apply under the CLI's 30-second timeout.
	storageBoxEnrollBudget = 25 * time.Second
)

// storageBoxActionWait is how long an apply waits for Hetzner to finish
// creating the subaccount before answering in_progress; tests shorten it.
var storageBoxActionWait = 12 * time.Second

// storageBoxWriter is a stream Enclii can enroll a writer for.
type storageBoxWriter struct {
	Stream      string
	VaultPrefix string
	// CipherPass: the writer encrypts what it writes with a passphrase Enclii
	// generates once and keeps across re-enrollment.
	CipherPass bool
	// ExternalSecrets in storageBoxWriterNamespace that project the writer's
	// credential; force-synced after enrollment.
	ExternalSecrets []string
	// Consumer is what uses the credential, in words.
	Consumer string
	// MaxAge is how old the newest reported write may be and still be fresh.
	MaxAge time.Duration
}

func (w storageBoxWriter) prop(name string) string { return w.VaultPrefix + name }

var storageBoxWriters = map[string]storageBoxWriter{
	// No continuously mounted credential or schedule. The operator projects
	// just this key and its host pins for one reviewed archive Job.
	archiveStream: {
		Stream:          archiveStream,
		VaultPrefix:     "storage_box_labspace_archives_",
		ExternalSecrets: []string{},
		Consumer:        "a separately reviewed one-off archive Job with checksum readback",
	},
	"pgbackrest": {
		Stream:          "pgbackrest",
		VaultPrefix:     "storage_box_pgbackrest_",
		CipherPass:      true,
		ExternalSecrets: []string{"pgbackrest-repo2", "pgbackrest-repo2-ssh"},
		Consumer:        "pgBackRest repo2 in the Postgres pod, from the change that activates repo2, and the pgbackrest-backup-repo2 CronJob (03:30 UTC)",
		MaxAge:          26 * time.Hour,
	},
	"cluster-state": {
		Stream:          "cluster-state",
		VaultPrefix:     "storage_box_cluster_state_",
		ExternalSecrets: []string{"storage-box-cluster-state"},
		Consumer:        "the storage-box-cluster-state CronJob (03:15 controller-local time), which copies the newest dated k3s datastore archive",
		MaxAge:          26 * time.Hour,
	},
}

func enrollableStreams() []string {
	out := make([]string, 0, len(storageBoxWriters))
	for name := range storageBoxWriters {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// storageBoxEnroller speaks SSH to the box; tests point its Dial at a fake.
var storageBoxEnroller = &storagebox.Enroller{}

// writerVault is one writer's properties in Vault. Never returned.
type writerVault struct {
	Password, PrivateKey, PublicKey, CipherPass   string
	Username, Host, KnownHosts, State, EnrolledAt string
	SubaccountID, BoxID                           int64
}

func vaultString(data map[string]any, key string) string {
	value, _ := data[key].(string)
	return strings.TrimSpace(value)
}

func vaultInt(data map[string]any, key string) int64 {
	switch v := data[key].(type) {
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	case json.Number:
		n, _ := v.Int64()
		return n
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

func (h *Handler) readWriterVault(ctx context.Context, w storageBoxWriter) (writerVault, error) {
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		return writerVault{}, errors.New("the Vault client is disabled, so writer credentials cannot be read or kept")
	}
	data, err := h.vaultClient.GetSecretData(ctx, storageBoxWriterVaultPath)
	if err != nil {
		return writerVault{}, fmt.Errorf("read writer credentials from Vault: %w", err)
	}
	return writerVaultFrom(data, w), nil
}

func writerVaultFrom(data map[string]any, w storageBoxWriter) writerVault {
	return writerVault{
		Password:     vaultString(data, w.prop("password")),
		PrivateKey:   vaultString(data, w.prop("private_key")),
		PublicKey:    vaultString(data, w.prop("public_key")),
		CipherPass:   vaultString(data, w.prop("cipher_pass")),
		Username:     vaultString(data, w.prop("username")),
		Host:         vaultString(data, w.prop("host")),
		KnownHosts:   vaultString(data, w.prop("known_hosts")),
		State:        vaultString(data, w.prop("state")),
		EnrolledAt:   vaultString(data, w.prop("enrolled_at")),
		SubaccountID: vaultInt(data, w.prop("subaccount_id")),
		BoxID:        vaultInt(data, w.prop("box_id")),
	}
}

func (v writerVault) hasCredential() bool {
	return v.Password != "" && v.PrivateKey != "" && v.PublicKey != ""
}

// writerSubaccounts are the subaccounts Enclii labelled for stream.
func writerSubaccounts(subs []hetzner.Subaccount, stream string) []hetzner.Subaccount {
	var out []hetzner.Subaccount
	for _, sub := range subs {
		if sub.Labels[storageBoxManagedLabel] == "enclii" && sub.Labels[storageBoxStreamLabel] == stream {
			out = append(out, sub)
		}
	}
	return out
}

// An archive must never join another writer's home, even on resume.
// Reject any second account scoped to this directory or a child of it.
func archiveScopeOK(subs []hetzner.Subaccount) bool {
	for _, sub := range subs {
		home := strings.Trim(sub.HomeDirectory, "/")
		if sub.Labels[storageBoxManagedLabel] != "enclii" || sub.Labels[storageBoxStreamLabel] != archiveStream {
			if home == "" || home == archiveStream || strings.HasPrefix(home, archiveStream+"/") {
				return false
			}
			continue
		}
		if !archiveAccountOK(sub) {
			return false
		}
	}
	return true
}

func archiveAccountOK(sub hetzner.Subaccount) bool {
	a := sub.AccessSettings
	return sub.ID > 0 && strings.Trim(sub.HomeDirectory, "/") == archiveStream &&
		sub.Labels[storageBoxManagedLabel] == "enclii" && sub.Labels[storageBoxStreamLabel] == archiveStream &&
		a.SSHEnabled && !a.ReachableExternally && !a.SambaEnabled && !a.WebDAVEnabled && a.ReadOnly != nil && !*a.ReadOnly
}

// An existing enrollment must point at the same account and still have
// everything the one-off projection needs. Never repair it by reenrollment.
func archiveBindingOK(v writerVault, sub hetzner.Subaccount) bool {
	if !v.hasCredential() || v.SubaccountID != sub.ID || v.Username == "" || v.Username != sub.Username ||
		v.Host == "" || v.Host != sub.Server || v.KnownHosts == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339, v.EnrolledAt)
	return err == nil
}

func writerSubaccountAccess() hetzner.SubaccountAccess {
	// SSH (which carries SFTP on port 23) only; the writers and the API run
	// on Hetzner machines, so nothing outside Hetzner's network needs in.
	return hetzner.SubaccountAccess{SSHEnabled: true}
}

func writerSubaccountName(stream string) string { return "enclii-" + stream }

type storageWriterPlan struct {
	id          int64
	box         *hetzner.StorageBox
	writer      storageBoxWriter
	mutation    string // "create", "resume" or "noop"
	subaccount  *hetzner.Subaccount
	vault       writerVault
	data        gin.H
	warnings    []string
	fingerprint string
}

func storageWriterSteps(dryRun bool) []operatorOperationStep {
	steps := hetznerStorageSteps(dryRun)
	steps[1].Detail = "read the box, its subaccounts and the writer's Vault properties"
	steps[3] = operatorOperationStep{Name: "credentials", Status: "planned", Detail: "generate the password and the writer key server-side and keep them in Vault before anything is created"}
	return append(steps,
		operatorOperationStep{Name: "subaccount", Status: "planned", Detail: "create the subaccount with the read-and-write token and wait for Hetzner"},
		operatorOperationStep{Name: "install-key", Status: "planned", Detail: "log in once with the password over SSH (port 23), run install-ssh-key, pin the box's host keys, log in again with the key alone"},
		operatorOperationStep{Name: "record", Status: "planned", Detail: "record the account and host pins in Vault and refresh any standing projections"},
	)
}

// storageWriterLoad reads the box, its subaccounts and Vault and plans. When
// it cannot plan it returns the response to send instead.
func (h *Handler) storageWriterLoad(ctx context.Context, operation string, req operatorOperationRequest, dryRun bool) (*storageWriterPlan, *operatorOperationResponse, int) {
	steps := storageWriterSteps(dryRun)
	data := gin.H{"can_apply": false, "enrollable_streams": enrollableStreams()}
	fail := func(status, summary string, code int, warnings, next []string) (*storageWriterPlan, *operatorOperationResponse, int) {
		return nil, &operatorOperationResponse{
			OperationID: newOperationID(), Operation: operation, Status: status, DryRun: dryRun,
			Summary: summary, Data: data, Steps: steps, Warnings: warnings, Next: next,
		}, code
	}

	id, err := parseStorageBoxID(operationTarget(req))
	if err != nil {
		return fail("invalid_request", "hetzner.storage-writer-apply requires args.target, the Storage Box id", http.StatusBadRequest, []string{err.Error()}, nil)
	}
	data["target"] = id
	stream := strings.ToLower(operationArg(req, "stream"))
	writer, ok := storageBoxWriters[stream]
	if !ok {
		return fail("invalid_request", "hetzner.storage-writer-apply requires args.stream, a stream Enclii can enroll a writer for", http.StatusBadRequest,
			[]string{fmt.Sprintf("args.stream must be one of %s", strings.Join(enrollableStreams(), ", "))}, nil)
	}
	folder := ""
	for _, s := range storageBoxStreams {
		if s.Name == stream {
			folder = s.Folder
		}
	}
	data["stream"] = stream
	data["consumer"] = writer.Consumer

	token, err := h.hetznerToken(ctx, hetznerStorageReadIntakeTarget)
	if err != nil {
		return fail("adapter_unconfigured", "hetzner.storage-writer-apply cannot read the box", http.StatusServiceUnavailable, []string{err.Error()}, nil)
	}
	if token == "" {
		return fail("adapter_unconfigured", "hetzner.storage-writer-apply cannot run until the read-only Hetzner token is entered",
			http.StatusServiceUnavailable, []string{hetznerStorageReadIntakeTarget + " is empty"}, hetznerTokenMissingNext(hetznerStorageReadIntakeTarget, "Read"))
	}
	vault, err := h.readWriterVault(ctx, writer)
	if err != nil {
		return fail("adapter_unconfigured", "hetzner.storage-writer-apply cannot keep credentials without Vault", http.StatusServiceUnavailable, []string{err.Error()}, nil)
	}
	readCtx, cancel := context.WithTimeout(ctx, hetznerStorageReadBudget)
	defer cancel()
	client := h.hetznerClient(token)
	box, err := client.GetStorageBox(readCtx, id)
	if err != nil {
		if hetzner.IsNotFound(err) {
			return fail("target_not_found", fmt.Sprintf("no Storage Box %d in the token's project; nothing was planned", id), http.StatusNotFound, []string{err.Error()}, nil)
		}
		return fail("provider_read_failed", fmt.Sprintf("Storage Box %d could not be read, so nothing was planned", id), http.StatusBadGateway, []string{err.Error()}, nil)
	}
	data["storage_box"] = storageBoxSummary(box)
	if box.Status != "active" {
		data["refusal"] = "box_not_active"
		return fail("box_not_active", fmt.Sprintf("Storage Box %d is %s, not active; nothing was planned", id, box.Status), http.StatusConflict, nil, []string{"rerun once the box is active"})
	}
	subs, err := client.ListSubaccounts(readCtx, id)
	if err != nil {
		return fail("provider_read_failed", fmt.Sprintf("the subaccounts of Storage Box %d could not be read, so nothing was planned", id), http.StatusBadGateway, []string{err.Error()}, nil)
	}
	steps[1].Status = "completed"

	plan := &storageWriterPlan{id: id, box: box, writer: writer, vault: vault, data: data}
	data["subaccount_plan"] = gin.H{
		"name":            writerSubaccountName(stream),
		"home_directory":  folder,
		"access_settings": writerSubaccountAccess(),
		"labels":          gin.H{storageBoxManagedLabel: "enclii", storageBoxStreamLabel: stream},
	}
	data["vault"] = gin.H{"path": storageBoxWriterVaultPath, "property_prefix": writer.VaultPrefix, "state": vault.State}
	data["external_secrets"] = writer.ExternalSecrets // pragma: allowlist secret -- a variable or object name, not a credential

	if stream == archiveStream {
		if folder != archiveStream || !archiveScopeOK(subs) || (vault.BoxID != 0 && vault.BoxID != id) {
			return fail("archive_scope_conflict", "the dedicated archive folder, account access or Vault binding conflicts with the requested scope", http.StatusConflict, nil, nil)
		}
		accounts := writerSubaccounts(subs, stream)
		if vault.State == "ready" && len(accounts) == 1 && !archiveBindingOK(vault, accounts[0]) {
			return fail("archive_scope_conflict", "the existing archive enrollment does not match the provider account or is incomplete", http.StatusConflict, nil, nil)
		}
		if len(accounts) == 0 && (vault.State == "ready" || vault.SubaccountID != 0 || vault.EnrolledAt != "" || vault.KnownHosts != "" || vault.Username != "" || vault.Host != "") {
			return fail("archive_account_missing", "the previous archive account could not be verified; preserve its credential and review custody", http.StatusConflict, nil, nil)
		}
	}
	labelled := writerSubaccounts(subs, stream)
	switch {
	case len(labelled) > 1:
		data["refusal"] = "ambiguous_subaccounts"
		names := []string{}
		for _, sub := range labelled {
			names = append(names, sub.Username)
		}
		return fail("ambiguous_subaccounts", fmt.Sprintf("%d subaccounts are labelled for the %s stream (%s); Enclii cannot tell which one is its writer, so nothing was planned", len(labelled), stream, strings.Join(names, ", ")),
			http.StatusConflict, nil, []string{"remove the extra subaccounts in the Hetzner Console; Enclii never deletes one"})
	case len(labelled) == 1:
		sub := labelled[0]
		plan.subaccount = &sub
		data["subaccount"] = gin.H{"id": sub.ID, "username": sub.Username, "home_directory": sub.HomeDirectory}
		switch {
		case vault.State == "ready" && vault.SubaccountID == sub.ID && vault.BoxID == id:
			plan.mutation = "noop"
		case vault.hasCredential() && vault.BoxID == id && (vault.SubaccountID == 0 || vault.SubaccountID == sub.ID):
			plan.mutation = "resume"
		default:
			data["refusal"] = "subaccount_without_credential"
			return fail("subaccount_without_credential",
				fmt.Sprintf("subaccount %s is labelled as the %s writer, but Vault holds no credential for it; Enclii does not reset a password it did not set, so nothing was planned", sub.Username, stream),
				http.StatusConflict, nil, []string{"remove that subaccount in the Hetzner Console (its folder stays), then rerun the dry run to enroll a new one"})
		}
	default:
		if limit := box.StorageBoxType.SubaccountsLimit; limit > 0 && int64(len(subs)) >= limit {
			data["refusal"] = "subaccount_limit_reached"
			return fail("subaccount_limit_reached", fmt.Sprintf("Storage Box %d already has %d of %d subaccounts; nothing was planned", id, len(subs), limit), http.StatusConflict, nil, nil)
		}
		plan.mutation = "create"
		if vault.State == "ready" {
			plan.warnings = append(plan.warnings, fmt.Sprintf("Vault holds a %s credential for subaccount %d, which no longer exists; it will be replaced", stream, vault.SubaccountID))
		}
		for _, sub := range subs {
			if strings.Trim(sub.HomeDirectory, "/") == folder {
				plan.warnings = append(plan.warnings, fmt.Sprintf("subaccount %s, which Enclii did not create, also has /%s as its home and can write the stream", sub.Username, folder))
			}
		}
		if writer.CipherPass && vault.CipherPass != "" {
			plan.warnings = append(plan.warnings, "the existing repository passphrase in Vault is kept, so a repository already on the box stays readable")
		}
	}
	steps[2].Status = "completed"
	subID := ""
	if plan.subaccount != nil {
		subID = strconv.FormatInt(plan.subaccount.ID, 10)
	}
	plan.fingerprint = hetznerFingerprint(strconv.FormatInt(id, 10), "writer", stream, plan.mutation, subID,
		vault.State, strconv.FormatInt(vault.SubaccountID, 10), strconv.Itoa(len(subs)))
	data["mutation"] = plan.mutation
	data["plan_fingerprint"] = plan.fingerprint
	data["can_apply"] = plan.mutation != "noop"
	if plan.mutation == "noop" {
		if keys, err := storagebox.ParseKnownHosts(vault.KnownHosts); err == nil {
			data["host_key_fingerprints"] = storagebox.Fingerprints(keys)
		}
		data["enrolled_at"] = vault.EnrolledAt
	}
	return plan, nil, http.StatusOK
}

func (h *Handler) handleStorageWriterDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	plan, failed, _ := h.storageWriterLoad(ctx, operation, req, true)
	if failed != nil {
		return *failed
	}
	steps := storageWriterSteps(true)
	steps[1].Status, steps[2].Status = "completed", "completed"
	resp := operatorOperationResponse{
		OperationID: newOperationID(), Operation: operation, Status: "ready_to_apply", DryRun: true,
		Data: plan.data, Steps: steps, Warnings: plan.warnings,
	}
	stream := plan.writer.Stream
	switch plan.mutation {
	case "noop":
		resp.Status = "noop"
		resp.Summary = fmt.Sprintf("the %s writer is already enrolled on %s as %s; nothing to apply", stream, plan.box.Name, plan.subaccount.Username)
		return resp
	case "create":
		resp.Summary = fmt.Sprintf("will create subaccount %s on %s with home /%s and enroll the %s writer", writerSubaccountName(stream), plan.box.Name, plan.data["subaccount_plan"].(gin.H)["home_directory"], stream)
	case "resume":
		resp.Summary = fmt.Sprintf("will finish enrolling the %s writer on %s: subaccount %s exists and Vault holds its credential", stream, plan.box.Name, plan.subaccount.Username)
		steps[3].Status = "skipped"
		steps[4].Status = "skipped"
	}
	write, err := h.hetznerToken(ctx, hetznerStorageWriteIntakeTarget)
	writeConfigured := err == nil && write != ""
	plan.data["write_configured"] = writeConfigured
	if !writeConfigured && plan.mutation == "create" {
		resp.Warnings = append(resp.Warnings, "the read-and-write token ("+hetznerStorageWriteIntakeTarget+") has not been entered, so the apply will be refused")
		resp.Next = hetznerTokenMissingNext(hetznerStorageWriteIntakeTarget, "Read & Write")
		return resp
	}
	resp.Next = []string{fmt.Sprintf("apply with --apply --expect-plan %s --reason \"...\"", plan.fingerprint)}
	return resp
}

func (h *Handler) handleStorageWriterApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	ctx, cancel := context.WithTimeout(ctx, storageBoxEnrollBudget)
	defer cancel()
	expected := operationArg(req, "expect_plan", "expect-plan")
	plan, failed, code := h.storageWriterLoad(ctx, operation, req, false)
	if failed != nil {
		return *failed, code
	}
	steps := storageWriterSteps(false)
	steps[1].Status, steps[2].Status = "completed", "completed"
	resp := operatorOperationResponse{OperationID: newOperationID(), Operation: operation, DryRun: false, Data: plan.data, Steps: steps, Warnings: plan.warnings}
	if expected == "" {
		resp.Status = "plan_required"
		resp.Summary = "REFUSED: run the dry run first and pass its plan_fingerprint as args.expect_plan. Nothing was applied."
		return resp, http.StatusBadRequest
	}
	if expected != plan.fingerprint {
		resp.Status = "plan_changed"
		resp.Summary = fmt.Sprintf("REFUSED: the plan is %q now, not the reviewed %q. Nothing was applied; re-run the dry run.", plan.fingerprint, expected)
		return resp, http.StatusConflict
	}
	stream := plan.writer.Stream
	if plan.mutation == "noop" {
		resp.Status = "noop"
		resp.Summary = fmt.Sprintf("the %s writer is already enrolled as %s; nothing was applied", stream, plan.subaccount.Username)
		for i := 3; i < len(steps); i++ {
			steps[i].Status = "skipped"
		}
		return resp, http.StatusOK
	}

	// secrets are never echoed: a provider or SSH error is scrubbed of them
	// before it reaches a response.
	var secrets []string
	refuse := func(i int, status, summary string, code int, warnings, next []string) (operatorOperationResponse, int) {
		if i >= 0 {
			steps[i].Status = "failed"
		}
		resp.Status, resp.Summary = status, summary
		for _, w := range warnings {
			resp.Warnings = append(resp.Warnings, redactSecrets(w, secrets))
		}
		resp.Next = next
		return resp, code
	}

	token, err := h.hetznerToken(ctx, hetznerStorageWriteIntakeTarget)
	if plan.mutation == "create" && (err != nil || token == "") {
		warnings := []string{}
		if err != nil {
			warnings = append(warnings, err.Error())
		}
		return refuse(-1, "adapter_unconfigured", "REFUSED: the read-and-write Hetzner token has not been entered. Nothing was applied.",
			http.StatusServiceUnavailable, warnings, hetznerTokenMissingNext(hetznerStorageWriteIntakeTarget, "Read & Write"))
	}
	readToken, _ := h.hetznerToken(ctx, hetznerStorageReadIntakeTarget)
	reader := h.hetznerClient(readToken)

	password, publicKey, privateKey := plan.vault.Password, plan.vault.PublicKey, plan.vault.PrivateKey // pragma: allowlist secret -- a variable or object name, not a credential
	secrets = append(secrets, password, privateKey)
	sub := plan.subaccount

	if plan.mutation == "create" {
		creds, err := storagebox.NewCredentials("enclii-" + stream + "-writer")
		if err != nil {
			return refuse(3, "failed", "the writer's credentials could not be generated; nothing was created", http.StatusInternalServerError, []string{err.Error()}, nil)
		}
		pending := map[string]interface{}{
			plan.writer.prop("password"):      creds.Password,
			plan.writer.prop("private_key"):   creds.PrivateKey,
			plan.writer.prop("public_key"):    creds.PublicKey,
			plan.writer.prop("state"):         "pending",
			plan.writer.prop("box_id"):        strconv.FormatInt(plan.id, 10),
			plan.writer.prop("subaccount_id"): "",
		}
		if plan.writer.CipherPass && plan.vault.CipherPass == "" {
			pass, err := storagebox.GenerateCipherPass()
			if err != nil {
				return refuse(3, "failed", "the repository passphrase could not be generated; nothing was created", http.StatusInternalServerError, []string{err.Error()}, nil)
			}
			pending[plan.writer.prop("cipher_pass")] = pass
		}
		if _, err := h.vaultClient.MergeSecretData(ctx, storageBoxWriterVaultPath, pending); err != nil {
			return refuse(3, "failed", "the writer's credentials could not be kept in Vault, so no subaccount was created", http.StatusBadGateway, []string{err.Error()}, nil)
		}
		steps[3].Status = "completed"
		password, publicKey, privateKey = creds.Password, creds.PublicKey, creds.PrivateKey // pragma: allowlist secret -- a variable or object name, not a credential
		secrets = append(secrets, password, privateKey)

		folder, _ := plan.data["subaccount_plan"].(gin.H)["home_directory"].(string)
		writer := h.hetznerClient(token)
		subID, action, err := writer.CreateSubaccount(ctx, plan.id, hetzner.CreateSubaccountRequest{
			HomeDirectory:  folder,
			Password:       password, // pragma: allowlist secret -- a variable name, not a credential
			Name:           writerSubaccountName(stream),
			Description:    fmt.Sprintf("Enclii %s writer (RFC 0102); credentials in Vault, created by storage-writer-apply", stream),
			Labels:         map[string]string{storageBoxManagedLabel: "enclii", storageBoxStreamLabel: stream},
			AccessSettings: writerSubaccountAccess(),
		})
		if err != nil {
			next := []string{"nothing was created; rerun the dry run and apply again (fresh credentials are generated)"}
			if hetzner.IsUnauthorized(err) {
				next = []string{"the stored read-and-write token was refused: create a new Read & Write token in the Hetzner Console and enter it with `enclii secrets intake " + hetznerStorageWriteIntakeTarget + "`"}
			}
			return refuse(4, "provider_apply_failed", fmt.Sprintf("Hetzner refused to create the %s subaccount; nothing is known to have changed", stream), http.StatusBadGateway, []string{err.Error()}, next)
		}
		if _, err := h.vaultClient.MergeSecretData(ctx, storageBoxWriterVaultPath, map[string]interface{}{plan.writer.prop("subaccount_id"): strconv.FormatInt(subID, 10)}); err != nil {
			resp.Warnings = append(resp.Warnings, "the new subaccount's id could not be recorded in Vault: "+err.Error())
		}
		plan.data["subaccount"] = gin.H{"id": subID}
		waitCtx, cancelWait := context.WithTimeout(ctx, storageBoxActionWait)
		done, err := writer.WaitAction(waitCtx, action, time.Second)
		cancelWait()
		if err != nil {
			return refuse(4, "provider_apply_failed", "the subaccount was requested but its action could not be read", http.StatusBadGateway, []string{err.Error()},
				[]string{"rerun the dry run in a minute: the plan will be resume"})
		}
		if done != nil && done.Status == "error" {
			detail := "Hetzner reported an error"
			if done.Error != nil {
				detail = done.Error.Code + ": " + done.Error.Message
			}
			return refuse(4, "provider_apply_failed", "Hetzner could not create the subaccount", http.StatusBadGateway, []string{detail}, nil)
		}
		if done != nil && done.Status == "running" {
			steps[4].Status = "in_progress"
			resp.Status = "in_progress"
			resp.Summary = fmt.Sprintf("Hetzner is still creating the %s subaccount; its credentials are in Vault. Rerun the dry run in a minute and apply its resume plan to finish", stream)
			resp.Next = []string{"enclii providers hetzner storage-writer-apply " + strconv.FormatInt(plan.id, 10) + " --stream " + stream}
			return resp, http.StatusAccepted
		}
		steps[4].Status = "completed"
		created, err := reader.GetSubaccount(ctx, plan.id, subID)
		if err != nil {
			return refuse(5, "provider_apply_failed", "the subaccount exists but could not be read back; rerun the dry run to resume", http.StatusBadGateway, []string{err.Error()}, nil)
		}
		sub = created
	}

	if stream == archiveStream && (sub == nil || !archiveAccountOK(*sub)) {
		return refuse(5, "archive_scope_conflict", "the provider did not confirm the dedicated archive account and its exact access settings", http.StatusConflict, nil, nil)
	}
	signerKey, err := storagebox.ParsePrivateKey(privateKey)
	if err != nil {
		return refuse(5, "failed", "the writer key in Vault could not be read", http.StatusInternalServerError, []string{err.Error()}, nil)
	}
	if sub == nil || sub.Server == "" || sub.Username == "" {
		return refuse(5, "provider_apply_failed", "Hetzner did not report the subaccount's username and server yet; rerun the dry run to resume", http.StatusBadGateway, nil, nil)
	}
	addr := storagebox.Addr(sub.Server)
	hostKey, err := installKeyWithRetry(ctx, addr, sub.Username, password, publicKey)
	if err != nil {
		return refuse(5, "install_key_failed", fmt.Sprintf("the %s writer's key could not be installed on subaccount %s; its credentials stay in Vault", stream, sub.Username), http.StatusBadGateway,
			[]string{err.Error()}, []string{"rerun the dry run and apply its resume plan; if it keeps failing, check that switchyard-api reaches the box on TCP 23 (switchyard-api-storage-box-egress)"})
	}
	keys, err := storageBoxEnroller.HostKeys(ctx, addr, hostKey)
	if err != nil {
		return refuse(5, "install_key_failed", "the box's host keys could not be pinned", http.StatusBadGateway, []string{err.Error()}, nil)
	}
	if err := storageBoxEnroller.VerifyKey(ctx, addr, sub.Username, signerKey, keys); err != nil {
		return refuse(5, "install_key_failed", "the installed key did not log in; the writer is not enrolled", http.StatusBadGateway, []string{err.Error()}, nil)
	}
	steps[5].Status = "completed"

	now := time.Now().UTC().Format(time.RFC3339)
	ready := map[string]interface{}{
		plan.writer.prop("username"):      sub.Username,
		plan.writer.prop("host"):          sub.Server,
		plan.writer.prop("known_hosts"):   storagebox.KnownHosts(sub.Server, keys),
		plan.writer.prop("subaccount_id"): strconv.FormatInt(sub.ID, 10),
		plan.writer.prop("box_id"):        strconv.FormatInt(plan.id, 10),
		plan.writer.prop("state"):         "ready",
		plan.writer.prop("enrolled_at"):   now,
	}
	if _, err := h.vaultClient.MergeSecretData(ctx, storageBoxWriterVaultPath, ready); err != nil {
		return refuse(6, "failed", "the key works but the enrollment could not be recorded in Vault; rerun the dry run to resume", http.StatusBadGateway, []string{err.Error()}, nil)
	}
	for _, name := range plan.writer.ExternalSecrets {
		if err := h.forceSyncExternalSecret(ctx, storageBoxWriterNamespace, name, operation, req.Reason); err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("ExternalSecret %s/%s was not force-synced (%v); it syncs within its 15-minute refresh", storageBoxWriterNamespace, name, err))
		}
	}
	steps[6].Status = "completed"

	plan.data["subaccount"] = gin.H{"id": sub.ID, "username": sub.Username, "home_directory": sub.HomeDirectory}
	plan.data["host_key_fingerprints"] = storagebox.Fingerprints(keys)
	plan.data["enrolled_at"] = now
	resp.Status = "succeeded"
	resp.Summary = fmt.Sprintf("the %s writer is enrolled on %s as %s through Enclii; its key is installed and the box's host keys are pinned", stream, plan.box.Name, sub.Username)
	switch stream {
	case archiveStream:
		resp.Next = []string{"Enrollment only. Review the one-off archive Job and its input checksums separately. No upload was started."}
	case "pgbackrest":
		resp.Next = []string{"repo2 is not active yet: merge the change that activates it (it restarts Postgres once); docs/runbooks/STORAGE_BOX_WRITERS.md"}
	default:
		resp.Next = []string{"the writer runs on its schedule; the Storage Box page shows the stream fresh after its first write"}
	}
	return resp, http.StatusOK
}

// redactSecrets replaces every non-empty secret in text.
func redactSecrets(text string, secrets []string) string {
	for _, secret := range secrets { // pragma: allowlist secret -- a variable or object name, not a credential
		if strings.TrimSpace(secret) != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}

// installKeyWithRetry runs install-ssh-key, retrying while a new subaccount
// may not accept logins yet.
func installKeyWithRetry(ctx context.Context, addr, user, password, publicKey string) (ssh.PublicKey, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, lastErr
			case <-time.After(2 * time.Second):
			}
		}
		key, err := storageBoxEnroller.InstallKey(ctx, addr, user, password, publicKey)
		if err == nil {
			return key, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// forceSyncExternalSecret asks ESO to sync one ExternalSecret now.
func (h *Handler) forceSyncExternalSecret(ctx context.Context, namespace, name, operation, reason string) error {
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		return errors.New("the Kubernetes dynamic client is not configured")
	}
	now := time.Now().UTC()
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{
		"force-sync":                      strconv.FormatInt(now.Unix(), 10),
		"enclii.dev/last-ops-operation":   operation,
		"enclii.dev/last-ops-reason":      reason,
		"enclii.dev/refresh-requested-at": now.Format(time.RFC3339Nano),
	}}})
	if err != nil {
		return err
	}
	_, err = h.k8sClient.DynamicClient.Resource(externalSecretGVR).Namespace(namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}
