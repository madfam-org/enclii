package api

// Whether GitHub delivers a repository's pushes to Enclii.
//
// Everything Enclii does on a push (recording the hostnames a manifest
// declares, building when push builds are on) starts from a webhook GitHub has
// to be told to send. Nothing checked that it was. Onboarding printed "ensure
// the webhook is configured" as a next step whatever the state, and a
// repository without one looked the same as a repository nobody was changing.
//
// The evidence is a receipt per repository, written for every push whose
// signature verified. GitHub's API is not asked: an organisation webhook does
// not appear in a repository's own hook list, and a listed webhook may still
// carry the wrong signing key, in which case Enclii refuses every delivery.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

const (
	githubPushDeliveryStep = "github_push_delivery"
	githubWebhookURL       = "https://api.enclii.dev/v1/webhooks/github"
	githubWebhookGuide     = "docs/guides/WEBHOOK_SETUP_GUIDE.md"
)

// recordGitHubPush notes that a verified push arrived. A failure is logged and
// otherwise ignored: the receipt is a diagnostic, and the push still has to be
// handled.
func (h *Handler) recordGitHubPush(ctx context.Context, event *GitHubPushEvent) {
	repo := strings.TrimSpace(event.Repository.FullName)
	if repo == "" || h.repos == nil || h.repos.GitHubPushes == nil {
		return
	}
	if err := h.repos.GitHubPushes.Record(ctx, repo, event.Ref); err != nil {
		h.logger.Warn(ctx, "Could not record that a GitHub push arrived; onboarding may report this repository's pushes as missing",
			logging.String("repo", repo),
			logging.Error("error", err))
	}
}

// checkGitHubPushDelivery adds the push-delivery step to an onboarding run and
// returns the same answer as a next step.
//
// No push on record is a warning, not a failure. Onboarding did everything it
// was asked to, and a repository whose webhook works has no receipt either
// until its next push.
func (h *Handler) checkGitHubPushDelivery(ctx context.Context, steps *[]stepResult, repoFullName string) string {
	if h.repos == nil || h.repos.GitHubPushes == nil {
		return h.recordStepWarning(ctx, steps, githubPushDeliveryStep,
			"could not check whether GitHub delivers this repository's pushes: the receipt store is unavailable")
	}

	receipt, err := h.repos.GitHubPushes.Get(ctx, repoFullName)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return h.recordStepWarning(ctx, steps, githubPushDeliveryStep, fmt.Sprintf(
			"no push from %s has reached Enclii. Until one does, hostnames added to its enclii.yaml are not recorded when main changes. "+
				"Check that a GitHub webhook, on the organisation or on the repository, sends push events to %s and signs them with Enclii's shared secret (see %s). "+
				"If one does, the next push to any branch clears this",
			repoFullName, githubWebhookURL, githubWebhookGuide))
	case err != nil:
		return h.recordStepWarning(ctx, steps, githubPushDeliveryStep, fmt.Sprintf(
			"could not check whether GitHub delivers this repository's pushes: %v", err))
	}

	detail := fmt.Sprintf("GitHub pushes reach Enclii: the last one arrived %s (%s)",
		receipt.LastPushAt.UTC().Format(time.RFC3339), receipt.LastRef)
	*steps = append(*steps, stepResult{Name: githubPushDeliveryStep, Status: "ok", Detail: detail})
	return detail
}

// recordStepWarning appends a step that needs attention but did not fail, so it
// leaves the overall onboarding status alone. It returns the detail.
func (h *Handler) recordStepWarning(ctx context.Context, steps *[]stepResult, name, detail string) string {
	h.logger.Warn(ctx, "Onboarding step needs attention",
		logging.String("step", name), logging.String("detail", detail))
	*steps = append(*steps, stepResult{Name: name, Status: "warning", Detail: detail})
	return detail
}
