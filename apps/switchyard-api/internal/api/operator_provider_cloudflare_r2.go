package api

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/provisioning"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/r2analytics"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

// providers.cloudflare.r2 reads R2 usage for a bucket (args.target) or for the
// whole account: operations by call type and billing class, the hourly shape,
// response status codes and the latest storage reading. Read-only.
//
// It authenticates with the read-only analytics token that
// ops.secrets.provision-cloudflare-analytics mints into Vault, read at request
// time (never the switchyard-api provisioning token, which can mutate the
// account). Until that token exists the read answers adapter_unconfigured and
// names the operation that provisions it.
//
// Args: target (bucket, optional), days (default 7, at most 31), or since and
// until as RFC 3339 instants, and prefixes (comma-separated literal key
// prefixes for the optional by_prefix section).
const (
	cloudflareR2DefaultDays = 7
	cloudflareR2MaxDays     = 31

	// cloudflareR2ReadBudget bounds the whole read below the CLI's 30-second
	// client timeout, so a slow section is reported in its own detail instead
	// of the caller losing every section to a timeout.
	cloudflareR2ReadBudget = 24 * time.Second
)

// cloudflareAnalyticsToken returns the stored token id and value, or empty
// strings when the credential has not been provisioned.
func (h *Handler) cloudflareAnalyticsToken(ctx context.Context) (string, string, error) {
	target, err := secretsintake.GetTarget(cloudflareAnalyticsIntakeTarget)
	if err != nil {
		return "", "", fmt.Errorf("intake target %s: %w", cloudflareAnalyticsIntakeTarget, err)
	}
	if len(target.Keys) != 2 {
		return "", "", fmt.Errorf("intake target %s must declare exactly the token id and token keys", cloudflareAnalyticsIntakeTarget)
	}
	data, err := h.vaultClient.GetSecretData(ctx, target.VaultPath)
	if err != nil {
		return "", "", fmt.Errorf("read the analytics credential from Vault: %w", err)
	}
	id, _ := data[target.Keys[0]].(string)
	value, _ := data[target.Keys[1]].(string)
	return strings.TrimSpace(id), strings.TrimSpace(value), nil
}

// cloudflareR2Period resolves the period from args. The default ends at the
// last whole UTC hour, so the hourly shape holds only complete hours.
func cloudflareR2Period(req operatorOperationRequest, now time.Time) (time.Time, time.Time, error) {
	sinceArg, untilArg, daysArg := operationArg(req, "since"), operationArg(req, "until"), operationArg(req, "days")
	until := now.UTC().Truncate(time.Hour)
	if untilArg != "" {
		parsed, err := time.Parse(time.RFC3339, untilArg)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("args.until must be an RFC 3339 instant such as 2026-12-05T00:00:00Z")
		}
		until = parsed.UTC()
	}
	if sinceArg != "" {
		if daysArg != "" {
			return time.Time{}, time.Time{}, errors.New("pass args.since or args.days, not both")
		}
		since, err := time.Parse(time.RFC3339, sinceArg)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("args.since must be an RFC 3339 instant such as 2026-11-28T00:00:00Z")
		}
		return since.UTC(), until, nil
	}
	days := cloudflareR2DefaultDays
	if daysArg != "" {
		parsed, err := strconv.Atoi(daysArg)
		if err != nil || parsed < 1 || parsed > cloudflareR2MaxDays {
			return time.Time{}, time.Time{}, fmt.Errorf("args.days must be a whole number from 1 to %d", cloudflareR2MaxDays)
		}
		days = parsed
	}
	return until.Add(-time.Duration(days) * 24 * time.Hour), until, nil
}

func operatorReadInvalid(operation, domain, action, detail string) operatorOperationResponse {
	return operatorOperationResponse{
		OperationID: fmt.Sprintf("op_%d", time.Now().UTC().UnixNano()),
		Operation:   operation,
		Status:      "invalid_request",
		DryRun:      true,
		Summary:     fmt.Sprintf("%s.%s could not be read as requested", domain, action),
		Warnings:    []string{detail},
	}
}

func (h *Handler) handleCloudflareR2ReadOperation(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	if h.r2Provisioner == nil {
		return operatorReadUnavailable(operation, provider, action, "Cloudflare is not configured on switchyard-api (CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID)")
	}
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		return operatorReadUnavailable(operation, provider, action, "the Vault client is disabled, so the read-only analytics credential cannot be read")
	}
	bucket := operationTarget(req)
	if bucket != "" {
		if err := provisioning.ValidateR2BucketName(bucket); err != nil {
			return operatorReadInvalid(operation, provider, action, err.Error())
		}
	}
	since, until, err := cloudflareR2Period(req, time.Now())
	if err != nil {
		return operatorReadInvalid(operation, provider, action, err.Error())
	}
	params := r2analytics.Params{Bucket: bucket, Since: since, Until: until}
	if raw := operationArg(req, "prefixes"); raw != "" {
		for _, prefix := range strings.Split(raw, ",") {
			if prefix = strings.TrimSpace(prefix); prefix != "" {
				params.Prefixes = append(params.Prefixes, prefix)
			}
		}
	}
	if err := params.Validate(); err != nil {
		return operatorReadInvalid(operation, provider, action, err.Error())
	}

	tokenID, token, err := h.cloudflareAnalyticsToken(ctx)
	if err != nil {
		return operatorReadFailed(operation, provider, action, err)
	}
	if token == "" {
		resp := operatorReadUnavailable(operation, provider, action,
			"the read-only Cloudflare analytics credential ("+cloudflareAnalyticsIntakeTarget+") has not been provisioned")
		resp.Next = []string{
			"run `enclii ops secrets provision-cloudflare-analytics` and review the plan",
			"apply it with --apply --expect-plan <plan_hash> --idempotency-key <key> --reason \"...\"",
			"rerun providers.cloudflare.r2",
		}
		return resp
	}

	client := r2analytics.NewClient(token, h.r2Provisioner.AccountID(), h.r2Provisioner.APIBaseURL())
	ctx, cancel := context.WithTimeout(ctx, cloudflareR2ReadBudget)
	defer cancel()
	report, err := r2analytics.BuildReport(ctx, client, params)
	if err != nil {
		var qe *r2analytics.QueryError
		if errors.As(err, &qe) && qe.Unauthorized() {
			resp := operatorReadFailed(operation, provider, action, err)
			resp.Next = []string{
				"the stored token was refused: mint a new one with `enclii ops secrets provision-cloudflare-analytics --rotate`",
			}
			return resp
		}
		return operatorReadFailed(operation, provider, action, err)
	}
	resp := operatorReadSuccess(operation, provider, action, gin.H{
		"usage": report,
		"credential": gin.H{
			"intake_target":       cloudflareAnalyticsIntakeTarget,
			"token_id":            tokenID,
			"secretValuesExposed": false, // pragma: allowlist secret -- a boolean saying no value is returned; not a credential
		},
	})
	resp.Summary = fmt.Sprintf("cloudflare.r2 read completed through Enclii: %d Class A operations (%d listings, %d writes) in %.0f hours",
		report.Totals.ClassA, report.Totals.ClassAList, report.Totals.ClassAWrite, report.Hours)
	return resp
}
