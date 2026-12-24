# GitHub Webhook Setup Guide

> [!IMPORTANT]
> MADFAM-ENCLII-FIRST-LEGACY-RAW v1: This document contains legacy raw infrastructure command examples.
> Routine production operations must use Enclii web, API, or CLI. Treat raw
> `kubectl`, `helm`, SSH, provider CLI/API, `docker exec`, and direct container
> access as platform bootstrap or documented break-glass only, and record any
> missing Enclii adapter gap.


**Last Updated:** Dec 23, 2026
**Purpose:** Have GitHub tell Enclii about pushes

---

## What the webhook is for

On a push to `main`, Enclii reads the repository's `enclii.yaml` and records and
routes the hostnames it declares. It also builds the push when Roundhouse push
builds are on (`ENCLII_GITHUB_WEBHOOK_BUILDS_ENABLED`, off by default; images
are normally built by the repository's own CI).

None of that starts until GitHub calls Enclii, and GitHub calls only when a
webhook tells it to. **Enclii does not create the webhook.** Without one, pushes
change nothing here: a hostname added to `enclii.yaml` stays unrecorded until
someone runs [`enclii ops domains reconcile`](../cli/commands/ops.md#ops-domains-reconcile).
Rollouts through ArgoCD do not depend on it.

---

## Is a repository covered?

Enclii remembers the last push it received for each repository, and `enclii
onboard` and `enclii onboard ensure` report it as the `github_push_delivery`
step:

| Status | Meaning |
|--------|---------|
| `ok` | Pushes arrive. The detail gives the time and branch of the last one |
| `warning` | No push from this repository has reached Enclii, or the record could not be read. The detail says which |

A `warning` does not make onboarding `partial`. A repository whose webhook works
also shows it until its next push, to any branch.

Both commands change the project as well as report on it. To check delivery and
change nothing, read the webhook's **Recent Deliveries** in GitHub (see
[Check it](#check-it)).

Do not judge by a repository's **Settings → Webhooks** page alone. An
organisation webhook is not listed there, and a webhook that is listed may be
signing with another key, in which case Enclii refuses every delivery.

---

## Setup

Every delivery is checked against one secret, shared by all webhooks: the
`secret` key of the Kubernetes Secret `enclii-github-webhook` in the `enclii`
namespace. A webhook created with any other value gets `401` on every delivery.

| Setting | Value |
|---------|-------|
| **Payload URL** | `https://api.enclii.dev/v1/webhooks/github` |
| **Content type** | `application/json` |
| **Secret** | the shared secret above |
| **SSL verification** | Enable |
| **Events** | `push` only |

Choose `push` only. `pull_request` deliveries make Enclii create preview
environments, so add that event only on repositories that want them.

### One webhook for the organisation (preferred)

It covers every repository, including ones created later. An organisation owner
adds it under the organisation's **Settings → Webhooks**, or with the command
below, which passes the secret straight from the cluster to GitHub without
showing it. It needs cluster access and a `gh` login with the `admin:org_hook`
scope.

```bash
set -o pipefail
kubectl get secret enclii-github-webhook -n enclii -o jsonpath='{.data.secret}' | base64 -d \
  | jq -Rse 'if length == 0 then error("the webhook secret is empty") else
      {name: "web", active: true, events: ["push"],
       config: {url: "https://api.enclii.dev/v1/webhooks/github",
                content_type: "json", insecure_ssl: "0", secret: .}} end' \
  | gh api orgs/madfam-org/hooks --method POST --input - --silent
```

Repositories that already have a working webhook of their own are then delivered
twice. That is harmless for hostnames, because recording one again changes
nothing. Remove `push` from the older webhook to stop it.

### A webhook for one repository

Use the same settings under the repository's **Settings → Webhooks**. This is
the option for a repository outside the organisation.

### Check it

1. The new webhook's **Recent Deliveries** shows a `ping` answered `200`.
2. After a push to any branch of a covered repository, **Recent Deliveries**
   shows a `push` with one of the answers below. The next onboarding run for that
   repository reports `github_push_delivery` as `ok`.

| Answer to a `push` delivery | Meaning |
|-----------------------------|---------|
| `200` | Received. Pushes to branches other than `main` and `master` are acknowledged and ignored |
| `401` | The webhook signs with a different secret |
| `404` | Received, but no Enclii service is registered for the repository |

---

## Troubleshooting

### Webhook Not Triggering

1. **Check GitHub delivery status** under **Recent Deliveries** of the webhook,
   on the organisation or the repository, against the table above.

2. **Verify Enclii API health:**
   ```bash
   curl -s https://api.enclii.dev/health | jq
   ```

3. **On `401`**, set the webhook's secret again from the Kubernetes Secret. GitHub
   never shows a stored secret, so the two cannot be compared by eye.

### Build Not Starting

Roundhouse builds a push only when `ENCLII_GITHUB_WEBHOOK_BUILDS_ENABLED` is
`true`. Otherwise the delivery is answered `200` with "Roundhouse auto-builds are
disabled", which is the normal state for a repository that builds in its own CI.

1. **Check Roundhouse worker:**
   ```bash
   kubectl get pods -n enclii -l app=roundhouse
   kubectl logs -n enclii -l app=roundhouse --tail=50
   ```

2. **Verify project exists:**
   ```bash
   curl -s -H "Authorization: Bearer $ENCLII_API_TOKEN" \
     https://api.enclii.dev/v1/projects/<project-slug>
   ```

3. **Check build queue:**
   ```bash
   curl -s -H "Authorization: Bearer $ENCLII_API_TOKEN" \
     https://api.enclii.dev/v1/builds?status=pending
   ```

### Deployment Not Proceeding

1. **Check ArgoCD sync:**
   ```bash
   kubectl get applications -n argocd | grep <service>
   ```

2. **Verify image pushed:**
   ```bash
   # Check GHCR for latest image
   curl -s -H "Authorization: Bearer $(echo $GITHUB_TOKEN)" \
     https://ghcr.io/v2/madfam-org/<image>/tags/list
   ```

3. **Check Kyverno policy compliance:**
   ```bash
   kubectl get policyreport -n <namespace>
   ```

---

## Webhook Security

### HMAC Verification

All webhooks are verified using HMAC-SHA256:
1. GitHub signs the payload with the shared secret
2. Enclii verifies the signature before processing
3. Mismatched signatures are rejected with HTTP 401

### Secret Rotation

All webhooks share one secret, so a rotation has to reach every one of them.
From the moment Switchyard restarts with the new value until a webhook is
updated, that webhook's deliveries are refused with `401`.

1. List the webhooks to update before changing anything: the organisation's
   webhook, and each repository webhook whose URL is the one above.
2. Write a new random value (`openssl rand -hex 32`) to the `secret` key of
   `enclii-github-webhook`, without printing it.
3. Restart `switchyard-api`, which reads the secret at start-up.
4. Set the new value on every webhook from step 1.
5. Redeliver what was refused in between from each webhook's **Recent
   Deliveries**.

There is no script for this. The one that existed updated a single webhook and
would have broken all the others.

---

## Related Documentation

- [Onboarding Guide](./ONBOARDING_GUIDE.md)
- [Build Pipeline](../production/BUILD_PIPELINE.md)
- [Janua Deployment Hardening](../cross-repo/JANUA_DEPLOYMENT_PROMPT.md)
- [Dhanam Deployment Hardening](../cross-repo/DHANAM_DEPLOYMENT_PROMPT.md)
