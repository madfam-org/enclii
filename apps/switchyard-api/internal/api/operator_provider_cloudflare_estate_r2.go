package api

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/provisioning"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/r2analytics"
)

// providers.cloudflare.r2-bucket: the account's R2 buckets, or one of them by
// name. See operator_provider_cloudflare_estate.go.

const cloudflareR2Permission = "Account > Workers R2 Storage > Read"

// r2ReadNow is the clock of the bucket page's month-to-date usage.
var r2ReadNow = time.Now

func (h *Handler) cloudflareListR2Buckets(ctx context.Context, client *cloudflare.Client, provider, action, operation string) operatorOperationResponse {
	buckets, err := client.ListR2Buckets(ctx)
	if err != nil {
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareR2Permission, err)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Name < buckets[j].Name })
	resp := operatorReadSuccess(operation, provider, action, gin.H{
		"buckets": buckets,
		"count":   len(buckets),
	})
	resp.Summary = fmt.Sprintf("cloudflare.r2-bucket read completed through Enclii: %d bucket(s) in the account", len(buckets))
	return resp
}

func (h *Handler) cloudflareReadR2Bucket(ctx context.Context, client *cloudflare.Client, name, provider, action, operation string) operatorOperationResponse {
	if err := provisioning.ValidateR2BucketName(name); err != nil {
		return operatorReadInvalid(operation, provider, action, err.Error())
	}
	bucket, err := client.GetR2Bucket(ctx, name)
	if err != nil {
		if cloudflare.IsNotFound(err) {
			return operatorReadInvalid(operation, provider, action, fmt.Sprintf("no R2 bucket %s in the account", name))
		}
		return cloudflareEstateReadFailed(operation, provider, action, cloudflareR2Permission, err)
	}
	var warnings []string

	public := gin.H{}
	managed, managedErr := client.GetR2ManagedDomain(ctx, name)
	if managedErr != nil {
		public["managed"] = gin.H{"available": false, "error": cloudflareSectionError(managedErr)}
	} else {
		public["managed"] = gin.H{"available": true, "enabled": managed.Enabled, "domain": managed.Domain}
		if managed.Enabled {
			warnings = append(warnings, "the bucket's r2.dev URL is on: anyone can read any object whose key they know")
		}
	}
	custom, customErr := client.ListR2CustomDomains(ctx, name)
	if customErr != nil {
		public["custom_domains"] = gin.H{"available": false, "error": cloudflareSectionError(customErr)}
	} else {
		sort.Slice(custom, func(i, j int) bool { return custom[i].Domain < custom[j].Domain })
		public["custom_domains"] = gin.H{"available": true, "items": custom, "count": len(custom)}
	}
	public["exposed"] = (managedErr == nil && managed.Enabled) || (customErr == nil && enabledDomains(custom) > 0)

	usage := h.r2BucketUsage(ctx, name)
	if note, _ := usage["detail"].(string); note != "" && usage["available"] == false {
		warnings = append(warnings, "usage could not be read: "+note)
	}

	dependents := h.r2BucketDependents(ctx, name)
	if count, _ := dependents["count"].(int); count == 0 && dependents["complete"] == true {
		warnings = append(warnings, "nothing Enclii can see uses this bucket: no Secret binds it, and no pgBackRest repository or Longhorn backup target writes to it")
	}

	data := gin.H{
		"bucket":        bucket,
		"public_access": public,
		"usage":         usage,
		"dependents":    dependents,
		"operations":    r2BucketOperations(name, usage["configured"] == true),
	}
	resp := operatorReadSuccess(operation, provider, action, data)
	resp.Warnings = warnings
	resp.Summary = fmt.Sprintf("cloudflare.r2-bucket read completed through Enclii: %s (%s, %s)", bucket.Name, orDash(bucket.Location), orDash(bucket.StorageClass))
	if !(usage["configured"] == true) {
		resp.Next = []string{
			"usage stays unread until the read-only analytics token exists: run `enclii ops secrets provision-cloudflare-analytics`, review the plan and apply it",
		}
	}
	return resp
}

func enabledDomains(domains []cloudflare.R2CustomDomain) int {
	n := 0
	for _, d := range domains {
		if d.Enabled {
			n++
		}
	}
	return n
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// r2BucketUsage reads the month to date with the analytics token, the same
// credential providers.cloudflare.r2 uses.
func (h *Handler) r2BucketUsage(ctx context.Context, bucket string) gin.H {
	if h.r2Provisioner == nil {
		return gin.H{"available": false, "configured": false, "detail": "R2 is not configured on switchyard-api (CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID)"}
	}
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		return gin.H{"available": false, "configured": false, "detail": "the Vault client is disabled, so the read-only analytics credential cannot be read"}
	}
	_, token, err := h.cloudflareAnalyticsToken(ctx)
	if err != nil {
		return gin.H{"available": false, "configured": false, "detail": err.Error()}
	}
	if token == "" {
		return gin.H{
			"available":     false,
			"configured":    false,
			"intake_target": cloudflareAnalyticsIntakeTarget,
			"detail":        "the read-only Cloudflare analytics credential (" + cloudflareAnalyticsIntakeTarget + ") has not been provisioned",
		}
	}
	client := r2analytics.NewClient(token, h.r2Provisioner.AccountID(), h.r2Provisioner.APIBaseURL())
	month, err := r2analytics.ReadMonthUsage(ctx, client, bucket, r2ReadNow())
	if err != nil {
		return gin.H{"available": false, "configured": true, "detail": err.Error()}
	}
	out := gin.H{"available": true, "configured": true, "intake_target": cloudflareAnalyticsIntakeTarget, "month": month}
	allowance := month.FreeAllowance
	limits := gin.H{}
	if month.AccountOps.Available {
		limits["class_a"] = limitUse(month.AccountOps.ClassA, allowance.ClassA, "operations")
		limits["class_b"] = limitUse(month.AccountOps.ClassB, allowance.ClassB, "operations")
	}
	if month.AccountStorage.Available {
		limits["storage"] = limitUse(month.AccountStorage.PayloadBytes, allowance.StorageBytes, "bytes")
	}
	out["account_against_free_allowance"] = limits
	if month.BucketOps.Available && month.AccountOps.Available && month.AccountOps.ClassA > 0 {
		out["bucket_share_of_class_a"] = float64(month.BucketOps.ClassA) / float64(month.AccountOps.ClassA)
	}
	return out
}

// r2BucketDependents lists what Enclii can see that uses the bucket: the
// Secrets that bind it, the pgBackRest repositories that write to it, and the
// Longhorn backup targets that point at it. Each source is read on its own;
// "complete" is true only when all three answered.
func (h *Handler) r2BucketDependents(ctx context.Context, bucket string) gin.H {
	secrets := gin.H{"available": false} // pragma: allowlist secret -- Secrets that bind the bucket, by name; no credential
	count := 0
	if kube := h.opsKubeClient(); kube == nil {
		secrets["error"] = "the Kubernetes client is not configured on switchyard-api"
	} else if bindings, err := provisioning.NewR2Auditor(kube).Scan(ctx, nil); err != nil {
		secrets["error"] = "the Secrets could not be scanned: " + err.Error()
	} else {
		items := []gin.H{}
		for _, b := range bindings {
			if b.Bucket != bucket && b.ProvisionedBucket != bucket {
				continue
			}
			// The binding's own summary, minus the access key fingerprint:
			// the page needs who holds the bucket, not which key.
			items = append(items, gin.H{
				"namespace":           b.Namespace,
				"secret_name":         b.SecretName, // pragma: allowlist secret -- a Secret's name, not a credential
				"managed":             b.Managed,
				"complete":            b.Complete(),
				"provisioned_project": b.ProvisionedProject,
			})
		}
		secrets = gin.H{"available": true, "items": items, "count": len(items)}
		count += len(items)
	}

	pgbackrest := h.pgbackrestS3Repositories(ctx, bucket)
	if n, ok := pgbackrest["count"].(int); ok {
		count += n
	}
	longhorn := h.longhornTargetsForBucket(ctx, bucket)
	if n, ok := longhorn["count"].(int); ok {
		count += n
	}
	return gin.H{
		"secrets":    secrets, // pragma: allowlist secret -- Secrets that bind the bucket, by name; no credential
		"pgbackrest": pgbackrest,
		"longhorn":   longhorn,
		"count":      count,
		"complete":   secrets["available"] == true && pgbackrest["available"] == true && longhorn["available"] == true,
	}
}

// pgbackrestS3Buckets returns the bucket of every s3 repository in a
// pgbackrest.conf, keyed by repository number, with its path.
func pgbackrestS3Buckets(conf string) map[string][2]string {
	types := map[string]string{}
	buckets := map[string]string{}
	paths := map[string]string{}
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
		repo, option, ok := strings.Cut(strings.TrimPrefix(key, "repo"), "-")
		if !strings.HasPrefix(key, "repo") || !ok || repo == "" || strings.IndexFunc(repo, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
			continue
		}
		switch option {
		case "type":
			types[repo] = value
		case "s3-bucket":
			buckets[repo] = value
		case "path":
			paths[repo] = value
		}
	}
	out := map[string][2]string{}
	for repo, kind := range types {
		if kind == "s3" && buckets[repo] != "" {
			out[repo] = [2]string{buckets[repo], paths[repo]}
		}
	}
	return out
}

func (h *Handler) pgbackrestS3Repositories(ctx context.Context, bucket string) gin.H {
	section := gin.H{"available": false, "source": pgbackrestConfigNamespace + "/" + pgbackrestConfigMapName}
	if h.k8sClient == nil || h.k8sClient.Kube() == nil {
		section["error"] = "the Kubernetes client is not configured on switchyard-api"
		return section
	}
	cm, err := h.k8sClient.Kube().CoreV1().ConfigMaps(pgbackrestConfigNamespace).Get(ctx, pgbackrestConfigMapName, metav1.GetOptions{})
	if err != nil {
		section["error"] = "the pgBackRest configuration could not be read: " + err.Error()
		return section
	}
	items := []gin.H{}
	for repo, bp := range pgbackrestS3Buckets(cm.Data[pgbackrestConfigKey]) {
		if bp[0] == bucket {
			items = append(items, gin.H{"repository": "repo" + repo, "path": bp[1]})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i]["repository"].(string) < items[j]["repository"].(string) })
	section["available"] = true
	section["items"] = items
	section["count"] = len(items)
	return section
}

// longhornTargetsForBucket lists the Longhorn backup targets whose URL is
// s3://<bucket>@<region>/<path>.
func (h *Handler) longhornTargetsForBucket(ctx context.Context, bucket string) gin.H {
	section := gin.H{"available": false}
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		section["error"] = "the Kubernetes dynamic client is not configured on switchyard-api"
		return section
	}
	targets, err := h.listLonghorn(ctx, longhornBackupTargetGVR)
	if err != nil {
		section["error"] = "the Longhorn backup targets could not be read: " + err.Error()
		return section
	}
	items := []gin.H{}
	for _, item := range targets {
		raw := nestedStringOr(item.Object, "", "spec", "backupTargetURL")
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "s3" || parsed.User == nil {
			continue
		}
		if parsed.User.Username() == bucket {
			items = append(items, gin.H{"name": item.GetName(), "path": strings.Trim(parsed.Path, "/")})
		}
	}
	section["available"] = true
	section["items"] = items
	section["count"] = len(items)
	return section
}

func r2BucketOperations(bucket string, analyticsConfigured bool) []gin.H {
	usage := estateOperation("r2", "Read usage by call type and hour", "cli", analyticsConfigured,
		"Read-only: operations by call type, status code and hour for up to 31 days.",
		"enclii providers cloudflare r2 "+bucket+" --days 30")
	if !analyticsConfigured {
		usage["detail"] = "Needs the read-only analytics token: `enclii ops secrets provision-cloudflare-analytics`."
	}
	return []gin.H{
		usage,
		estateOperation("r2-bucket-change", "Change the bucket (public access, lifecycle, CORS)", "none", false,
			"Not an Enclii operation yet: no plan-guarded R2 write exists, so these settings change outside Enclii.", ""),
	}
}
