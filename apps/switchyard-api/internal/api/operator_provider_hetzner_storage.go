package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

// providers.hetzner.storage, providers.hetzner.storage-snapshot-apply,
// providers.hetzner.storage-protection-apply and
// providers.hetzner.storage-snapshot-plan-apply
//
// WHY THESE OPERATIONS EXIST
// --------------------------
// The operating organization keeps its off-site backups on a Hetzner Storage
// Box. Until now nothing in Enclii could say how full it was, whether it held
// snapshots, which subaccounts could reach it, or whether anything still wrote
// to it: every look was a console visit or an SFTP session from a node. These
// operations are the Storage Box page in Dispatch and `enclii providers
// hetzner storage` on the CLI.
//
// Every hetzner action answers to tenant zero only (tenant_zero.go). Reads use
// a read-only Hetzner Console token and applies a separate read-and-write
// token, both read from Vault at request time and never returned. Hetzner
// offers no API that mints such a token, so neither is generated here: each is
// an intake target (registry.yaml) that stays empty, and the operation
// answers adapter_unconfigured, until the token is entered through
// `enclii secrets intake`.
//
// Nothing here names a box. The read lists the boxes the token's project
// holds, and every other call takes the box's numeric id as args.target.

const (
	hetznerStorageReadIntakeTarget  = "enclii/hetzner-storage-read"
	hetznerStorageWriteIntakeTarget = "enclii/hetzner-storage-write"

	// hetznerStorageReadBudget keeps the whole read under the CLI's 30-second
	// client timeout.
	hetznerStorageReadBudget = 24 * time.Second

	hetznerSnapshotDefaultDescription = "Enclii manual snapshot"
	hetznerSnapshotDescriptionMax     = 200

	// The pgBackRest repository configuration the platform deploys
	// (infra/k8s/platform-infra/pgbackrest-config.yaml).
	pgbackrestConfigNamespace = "data"
	pgbackrestConfigMapName   = "pgbackrest-config"
	pgbackrestConfigKey       = "pgbackrest.conf"
)

// storageBoxStream is one backup stream the platform's design places on the
// Storage Box, under its own top-level folder.
type storageBoxStream struct {
	Name   string
	Folder string
	// Writer names the component Enclii can check for a configuration that
	// points the stream at the box; empty when no writer is modelled.
	Writer string
}

var storageBoxStreams = []storageBoxStream{
	{Name: "pgbackrest", Folder: "pgbackrest", Writer: "pgbackrest"},
	{Name: "longhorn", Folder: "longhorn", Writer: "longhorn"},
	{Name: "cluster-state", Folder: "cluster-state"},
	{Name: "secrets-backup", Folder: "secrets-backup"},
	{Name: archiveStream, Folder: archiveStream},
}

// hetznerToken reads one single-key intake target from Vault. Empty means
// the token has not been entered.
func (h *Handler) hetznerToken(ctx context.Context, intakeTarget string) (string, error) {
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		return "", errors.New("the Vault client is disabled, so the Hetzner token cannot be read")
	}
	target, err := secretsintake.GetTarget(intakeTarget)
	if err != nil {
		return "", fmt.Errorf("intake target %s: %w", intakeTarget, err)
	}
	if len(target.Keys) != 1 {
		return "", fmt.Errorf("intake target %s must declare exactly one key", intakeTarget)
	}
	data, err := h.vaultClient.GetSecretData(ctx, target.VaultPath)
	if err != nil {
		return "", fmt.Errorf("read the Hetzner token from Vault: %w", err)
	}
	value, _ := data[target.Keys[0]].(string)
	return strings.TrimSpace(value), nil
}

// hetznerAPIBaseURL is the Hetzner API base; tests point it at a fake.
var hetznerAPIBaseURL = hetzner.DefaultBaseURL

func (h *Handler) hetznerClient(token string) *hetzner.Client {
	return hetzner.NewClient(token, hetznerAPIBaseURL)
}

// hetznerCredentialState reports whether each token is present, never a value.
func (h *Handler) hetznerCredentialState(ctx context.Context) gin.H {
	state := gin.H{
		"read_intake_target":  hetznerStorageReadIntakeTarget,
		"write_intake_target": hetznerStorageWriteIntakeTarget,
		"read_configured":     false,
		"write_configured":    false,
		"vaultClientEnabled":  h.vaultClient != nil && h.vaultClient.IsEnabled(),
		"secretValuesExposed": false, // pragma: allowlist secret -- a boolean saying no value is returned; not a credential
	}
	if token, err := h.hetznerToken(ctx, hetznerStorageReadIntakeTarget); err == nil && token != "" {
		state["read_configured"] = true
	}
	if token, err := h.hetznerToken(ctx, hetznerStorageWriteIntakeTarget); err == nil && token != "" {
		state["write_configured"] = true
	}
	state["configured"] = state["read_configured"]
	return state
}

func hetznerTokenMissingNext(intakeTarget, permission string) []string {
	return []string{
		fmt.Sprintf("the account holder creates a %s API token in the Hetzner Console project that holds the Storage Box (Security, API tokens); Hetzner has no API that mints one", permission),
		fmt.Sprintf("enter it with `enclii secrets intake %s` so it goes straight to Vault and nobody pastes it anywhere else", intakeTarget),
		"rerun the operation",
	}
}

func (h *Handler) handleHetznerReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	if action != "storage" {
		return operatorReadUnavailable(operation, provider, action, fmt.Sprintf("the hetzner %s adapter is not wired yet; only storage is", action))
	}
	token, err := h.hetznerToken(ctx, hetznerStorageReadIntakeTarget)
	if err != nil {
		return operatorReadUnavailable(operation, provider, action, err.Error())
	}
	if token == "" {
		resp := operatorReadUnavailable(operation, provider, action,
			"the read-only Hetzner token ("+hetznerStorageReadIntakeTarget+") has not been entered")
		resp.Next = hetznerTokenMissingNext(hetznerStorageReadIntakeTarget, "Read")
		resp.Data = gin.H{"credential": h.hetznerCredentialState(ctx)}
		return resp
	}
	ctx, cancel := context.WithTimeout(ctx, hetznerStorageReadBudget)
	defer cancel()
	client := h.hetznerClient(token)

	target := operationTarget(req)
	if target == "" {
		return h.hetznerListStorageBoxes(ctx, client, provider, action, operation)
	}
	id, err := parseStorageBoxID(target)
	if err != nil {
		return operatorReadInvalid(operation, provider, action, err.Error())
	}
	return h.hetznerReadStorageBox(ctx, client, id, provider, action, operation)
}

func parseStorageBoxID(target string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(target), "#"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("args.target must be a Storage Box id, a positive whole number such as 123456")
	}
	return id, nil
}

func hetznerReadFailed(operation, provider, action string, err error) operatorOperationResponse {
	resp := operatorReadFailed(operation, provider, action, err)
	if hetzner.IsUnauthorized(err) {
		resp.Next = []string{"the stored read token was refused: create a new Read token in the Hetzner Console and enter it with `enclii secrets intake " + hetznerStorageReadIntakeTarget + "`"}
	}
	return resp
}

func storageBoxUsage(box *hetzner.StorageBox) gin.H {
	usage := gin.H{
		"used_bytes":     box.Stats.Size,
		"data_bytes":     box.Stats.SizeData,
		"snapshot_bytes": box.Stats.SizeSnapshots,
		"quota_bytes":    box.StorageBoxType.Size,
	}
	if box.StorageBoxType.Size > 0 {
		usage["used_percent"] = float64(box.Stats.Size) * 100 / float64(box.StorageBoxType.Size)
	}
	return usage
}

func storageBoxSummary(box *hetzner.StorageBox) gin.H {
	return gin.H{
		"id":         box.ID,
		"name":       box.Name,
		"type":       box.StorageBoxType.Name,
		"location":   box.Location.Name,
		"city":       box.Location.City,
		"status":     box.Status,
		"protection": box.Protection,
		"usage":      storageBoxUsage(box),
		"created":    box.Created,
	}
}

func (h *Handler) hetznerListStorageBoxes(ctx context.Context, client *hetzner.Client, provider, action, operation string) operatorOperationResponse {
	boxes, err := client.ListStorageBoxes(ctx)
	if err != nil {
		return hetznerReadFailed(operation, provider, action, err)
	}
	rows := make([]gin.H, 0, len(boxes))
	for i := range boxes {
		rows = append(rows, storageBoxSummary(&boxes[i]))
	}
	resp := operatorReadSuccess(operation, provider, action, gin.H{
		"storage_boxes": rows,
		"count":         len(rows),
		"credential":    h.hetznerCredentialState(ctx),
	})
	resp.Summary = fmt.Sprintf("hetzner.storage read completed through Enclii: %d Storage Box(es) in the token's project", len(rows))
	return resp
}

func (h *Handler) hetznerReadStorageBox(ctx context.Context, client *hetzner.Client, id int64, provider, action, operation string) operatorOperationResponse {
	box, err := client.GetStorageBox(ctx, id)
	if err != nil {
		if hetzner.IsNotFound(err) {
			return operatorReadInvalid(operation, provider, action, fmt.Sprintf("no Storage Box %d in the token's project", id))
		}
		return hetznerReadFailed(operation, provider, action, err)
	}
	var warnings []string

	// Each section is read on its own; one that fails is reported in place
	// instead of failing the page.
	snapshots, snapErr := client.ListSnapshots(ctx, id)
	snapshotSection := storageBoxSnapshotSection(box, snapshots, snapErr, time.Now())
	if snapErr != nil {
		warnings = append(warnings, "snapshots could not be read: "+snapErr.Error())
	}

	subaccounts, subErr := client.ListSubaccounts(ctx, id)
	subSection := gin.H{"available": subErr == nil, "limit": box.StorageBoxType.SubaccountsLimit}
	if subErr != nil {
		subSection["error"] = subErr.Error()
		warnings = append(warnings, "subaccounts could not be read: "+subErr.Error())
	} else {
		subSection["items"] = subaccounts
		subSection["count"] = len(subaccounts)
	}

	var root []string
	folders, folderErr := client.ListFolders(ctx, id, "")
	folderSection := gin.H{"available": folderErr == nil}
	if folderErr != nil {
		folderSection["error"] = folderErr.Error()
		warnings = append(warnings, "the folder listing could not be read: "+folderErr.Error())
	} else {
		root = folders
		sort.Strings(root)
		folderSection["root"] = root
	}

	streams, streamWarnings := h.storageBoxStreamRows(ctx, box, root, folderErr == nil, subaccounts, subErr == nil)
	warnings = append(warnings, streamWarnings...)

	credential := h.hetznerCredentialState(ctx)
	writeConfigured, _ := credential["write_configured"].(bool)

	data := gin.H{
		"storage_box": box,
		"usage":       storageBoxUsage(box),
		"snapshots":   snapshotSection,
		"subaccounts": subSection,
		"folders":     folderSection,
		"streams":     streams,
		"ssh_keys": gin.H{
			"readable": false,
			"detail":   "The Hetzner API cannot list or change a Storage Box's authorized keys once the box exists: they live in .ssh/authorized_keys on the box, reachable only over SFTP. Each writer Enclii enrolls gets its own subaccount and key, installed in that subaccount's home. The main account's keys are not managed by Enclii; retiring the two node-era keys there is IR-6 (docs/runbooks/STORAGE_BOX_WRITERS.md).",
		},
		"operations": []gin.H{
			{"action": "storage-snapshot-apply", "label": "Take a manual snapshot", "available": writeConfigured},
			{"action": "storage-protection-apply", "label": "Change delete protection", "available": writeConfigured},
			{"action": "storage-snapshot-plan-apply", "label": "Set the snapshot plan", "available": writeConfigured},
			{"action": storageWriterAction, "label": "Enroll a stream's writer", "available": writeConfigured, "streams": enrollableStreams()},
		},
		"credential": credential,
	}
	resp := operatorReadSuccess(operation, provider, action, data)
	resp.Warnings = warnings
	usage := storageBoxUsage(box)
	if pct, ok := usage["used_percent"].(float64); ok {
		resp.Summary = fmt.Sprintf("hetzner.storage read completed through Enclii: %s is %s and %.1f%% full", box.Name, box.Status, pct)
	} else {
		resp.Summary = fmt.Sprintf("hetzner.storage read completed through Enclii: %s is %s", box.Name, box.Status)
	}
	if !writeConfigured {
		resp.Next = []string{"operations stay unavailable until a Read & Write token is entered with `enclii secrets intake " + hetznerStorageWriteIntakeTarget + "`"}
	}
	return resp
}

func storageBoxSnapshotSection(box *hetzner.StorageBox, snapshots []hetzner.Snapshot, err error, now time.Time) gin.H {
	section := gin.H{
		"available":       err == nil,
		"manual_limit":    box.StorageBoxType.SnapshotLimit,
		"automatic_limit": box.StorageBoxType.AutomaticSnapshotLimit,
		"plan":            box.SnapshotPlan,
	}
	if err != nil {
		section["error"] = err.Error()
		return section
	}
	sorted := append([]hetzner.Snapshot(nil), snapshots...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Created > sorted[j].Created })
	manual, automatic := 0, 0
	var latest time.Time
	for _, snap := range sorted {
		if snap.IsAutomatic {
			automatic++
		} else {
			manual++
		}
		if at, err := time.Parse(time.RFC3339, snap.Created); err == nil && at.After(latest) {
			latest = at
		}
	}
	section["items"] = sorted
	section["manual_count"] = manual
	section["automatic_count"] = automatic
	if !latest.IsZero() {
		section["latest_at"] = latest.UTC().Format(time.RFC3339)
		section["latest_age_hours"] = now.Sub(latest).Hours()
	}
	return section
}

// storageBoxStreamRows answers, per backup stream: is its folder on the box,
// does anything Enclii runs write the stream to the box, and how fresh is it.
//
// Freshness is measured, never inferred. The folder listing carries names
// only, with no modification times, so a stream's age comes from its writer:
// each writer reports its last successful write in its pod's termination
// message (storageBoxLatestWrite). A stream whose writer writes to the box but
// has reported no write yet is "unmeasured"; one with no writer is
// "no_writer".
func (h *Handler) storageBoxStreamRows(ctx context.Context, box *hetzner.StorageBox, root []string, rootKnown bool, subs []hetzner.Subaccount, subsKnown bool) ([]gin.H, []string) {
	server := ""
	if box.Server != nil {
		server = *box.Server
	}
	present := map[string]bool{}
	for _, name := range root {
		present[strings.Trim(name, "/")] = true
	}
	var vaultData map[string]any
	var vaultErr error
	if h.vaultClient != nil && h.vaultClient.IsEnabled() {
		vaultData, vaultErr = h.vaultClient.GetSecretData(ctx, storageBoxWriterVaultPath)
	} else {
		vaultErr = errors.New("the Vault client is disabled")
	}
	var warnings []string
	rows := make([]gin.H, 0, len(storageBoxStreams))
	for _, stream := range storageBoxStreams {
		row := gin.H{"name": stream.Name, "folder": "/" + stream.Folder}
		if rootKnown {
			row["present_on_box"] = present[stream.Folder]
		}
		writer := h.storageBoxStreamWriter(ctx, stream, server)
		if spec, ok := storageBoxWriters[stream.Name]; ok {
			enrollment := storageWriterEnrollment(spec, box.ID, subs, subsKnown, vaultData, vaultErr)
			row["enrollment"] = enrollment
			if enrolled, _ := enrollment["enrolled"].(bool); enrolled {
				if spec.Stream == archiveStream {
					// Enrollment grants no schedule and proves no upload. An
					// ephemeral projection can be gone by the time we read this.
					row["writer"], row["freshness"] = h.archiveWriterStatus(ctx, enrollment)
					rows = append(rows, row)
					continue
				}
				active, detail := h.storageWriterActive(ctx, spec, enrollment)
				if prior, _ := writer["writes_to_box"].(bool); !prior {
					writer = gin.H{"kind": "storage-box-subaccount", "writes_to_box": active, "detail": detail}
				}
			}
		}
		row["writer"] = writer
		writes, known := writer["writes_to_box"].(bool)
		switch {
		case known && writes:
			row["freshness"] = h.storageBoxFreshness(ctx, stream.Name)
		case known && !writes:
			row["freshness"] = gin.H{"status": "no_writer", "detail": "nothing Enclii runs writes this stream to this box"}
			if rootKnown && present[stream.Folder] {
				warnings = append(warnings, fmt.Sprintf("/%s is on the box but nothing Enclii runs writes it, so whatever it holds is not being refreshed", stream.Folder))
			}
		default:
			row["freshness"] = gin.H{"status": "unknown", "detail": "whether a writer points at this box could not be established"}
		}
		if status, _ := row["freshness"].(gin.H)["status"].(string); status == "stale" {
			warnings = append(warnings, fmt.Sprintf("the %s stream's newest write to the box is older than its schedule allows", stream.Name))
		}
		rows = append(rows, row)
	}
	return rows, warnings
}

func (h *Handler) storageBoxStreamWriter(ctx context.Context, stream storageBoxStream, server string) gin.H {
	switch stream.Writer {
	case "pgbackrest":
		return h.pgbackrestWriterState(ctx, server)
	case "longhorn":
		return h.longhornWriterState(ctx, server)
	default:
		return gin.H{"kind": "none", "writes_to_box": false, "detail": "Enclii models no writer for this stream"}
	}
}

func sameHost(a, b string) bool {
	a = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(a)), ".")
	b = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(b)), ".")
	return a != "" && a == b
}

// pgbackrestSFTPHosts returns the hosts of the sftp repositories in a
// pgbackrest.conf, keyed by repository number.
func pgbackrestSFTPHosts(conf string) map[string]string {
	types := map[string]string{}
	hosts := map[string]string{}
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !strings.HasPrefix(key, "repo") {
			continue
		}
		repo, option, ok := strings.Cut(strings.TrimPrefix(key, "repo"), "-")
		if !ok || repo == "" || strings.IndexFunc(repo, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
			continue
		}
		switch option {
		case "type":
			types[repo] = value
		case "sftp-host":
			hosts[repo] = value
		}
	}
	out := map[string]string{}
	for repo, kind := range types {
		if kind == "sftp" {
			out[repo] = hosts[repo]
		}
	}
	return out
}

func (h *Handler) pgbackrestWriterState(ctx context.Context, server string) gin.H {
	state := gin.H{"kind": "pgbackrest-repository", "source": pgbackrestConfigNamespace + "/" + pgbackrestConfigMapName}
	if h.k8sClient == nil || h.k8sClient.Kube() == nil {
		state["detail"] = "the Kubernetes client is not configured on switchyard-api"
		return state
	}
	cm, err := h.k8sClient.Kube().CoreV1().ConfigMaps(pgbackrestConfigNamespace).Get(ctx, pgbackrestConfigMapName, metav1.GetOptions{})
	if err != nil {
		state["detail"] = "the pgBackRest configuration could not be read: " + err.Error()
		return state
	}
	repos := pgbackrestSFTPHosts(cm.Data[pgbackrestConfigKey])
	if server == "" {
		state["detail"] = "the box reports no server name, so its repositories cannot be matched"
		state["sftp_repositories"] = len(repos)
		return state
	}
	for repo, host := range repos {
		if sameHost(host, server) {
			state["writes_to_box"] = true
			state["detail"] = fmt.Sprintf("pgBackRest repository %s is an sftp repository on this box", repo)
			return state
		}
	}
	state["writes_to_box"] = false
	state["detail"] = "no pgBackRest repository is an sftp repository on this box"
	return state
}

func (h *Handler) longhornWriterState(ctx context.Context, server string) gin.H {
	state := gin.H{"kind": "longhorn-backup-target"}
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		state["detail"] = "the Kubernetes dynamic client is not configured on switchyard-api"
		return state
	}
	targets, err := h.listLonghorn(ctx, longhornBackupTargetGVR)
	if err != nil {
		state["detail"] = "the Longhorn backup targets could not be read: " + err.Error()
		return state
	}
	if server == "" {
		state["detail"] = "the box reports no server name, so the backup targets cannot be matched"
		return state
	}
	schemes := []string{}
	for _, item := range targets {
		raw := nestedStringOr(item.Object, "", "spec", "backupTargetURL")
		parsed, err := url.Parse(raw)
		if err != nil || raw == "" {
			continue
		}
		schemes = append(schemes, parsed.Scheme)
		if sameHost(parsed.Hostname(), server) {
			state["writes_to_box"] = true
			state["detail"] = fmt.Sprintf("Longhorn backup target %s points at this box", item.GetName())
			return state
		}
	}
	sort.Strings(schemes)
	state["writes_to_box"] = false
	state["target_schemes"] = schemes
	state["detail"] = "no Longhorn backup target points at this box"
	return state
}
