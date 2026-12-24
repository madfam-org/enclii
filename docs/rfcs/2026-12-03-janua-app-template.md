# RFC: JANUA-APP TEMPLATE — a signed-in web app, live from one click

> **Status**: Draft (plan + surfaces; nothing built yet)
> **Date**: 2026-12-03
> **Authors**: Platform / control-plane, at the owner's request
> **Scope**: an official template for a web app with Janua sign-in, usable two ways: internally as a
> generator (`create`), and by Enclii users as a one-click «Deploy to live» from the template catalog
> **Related**: `docs/rfcs/2026-09-01-client-in-a-day.md` (whole-client manifest),
> `madfam-org/client-site-starter` (marketing-site generator, no sign-in),
> `apps/switchyard-api/internal/api/template_handlers.go` and `apps/switchyard-ui/app/(protected)/templates/`
> (the existing catalog), `docs/templates/ecosystem/` (ecosystem doc generator)
> **Reference implementation**: a client staff portal with Janua sign-in, in build 2026-12-03 (private;
> pointer in `internal-devops`, `docs/rfcs/janua-app-template-reference.md`)

## 1. Why

Every service that needs a signed-in staff or customer surface re-solves the same two problems by hand:
Janua sign-in (OIDC client, callback, session, roles) and Enclii onboarding (namespace, NetworkPolicy,
secrets from Vault, route, DNS, first build). The cost is recorded, not guessed:

- `client-site-starter` exists because standing up one client marketing site took hours of onboarding
  gotchas; it solved that for sites **without** sign-in only.
- A dashboard's `/login` stayed blocked waiting on its Janua client registration.
- `enclii onboard ensure` once rewrote NetworkPolicies in a shared namespace and took another app down.

Enclii already has the machinery to deliver a template: a catalog API (list, featured, filters, search,
deploy, deployment status, import from GitHub) and a catalog page with deploy and import modals. What is
missing is an **official template that includes sign-in** and a deploy path that provisions the Janua side.

## 2. Inventory (checked 2026-12-03)

| Asset | What it does | Sign-in | Gap |
|---|---|---|---|
| Catalog API (`template_handlers.go`) | list / featured / filters / search / deploy / status / import | none | no Janua client provisioning in `processTemplateDeployment` |
| Catalog UI (`switchyard-ui/.../templates`) | cards, deploy modal, import modal | n/a | no sign-in template to show; surfaces not reviewed with impeccable |
| `client-site-starter` | generator for marketing sites, correct-by-construction onboarding | none | static sites only |
| `docs/templates/ecosystem/` | generates ecosystem docs metadata | n/a | not an app template |
| RFC client-in-a-day | tenant manifest, plan + validator, no execution | n/a | whole-client scope, blocked on sibling seams |

Nothing in the org is an official Enclii + Janua app template, internally or for Enclii users.

## 3. Goals and non-goals

Goals:

1. **Internal generator**: one command produces a private repo for a web app with Janua sign-in that onboards
   correctly the first time (same promise as `client-site-starter`, extended to signed-in apps).
2. **One click to live** for Enclii users: pick «Web app with Janua sign-in» in the catalog, fill a short
   form, and reach a live URL where sign-in works, with no manual step and no secret ever shown to a person.
3. **Impeccable surfaces** for every screen the flow touches (catalog, deploy, receipt, the generated app's
   own shells, the Janua console view, the docs page).

Non-goals (v1): multi-runtime flavours (one flavour first), billing for templates, a proxy/gateway in front
of apps, migrating existing services onto the template.

## 4. The template (extracted from the reference, not invented)

Extract by verification, like `client-site-starter` from its reference site: once the reference portal is
live and signed-in end to end, lift its working parts into `madfam-org/janua-app-starter` (GitHub `is_template: true`).

Contents:

- Runtime: Node 24, TypeScript, minimal dependencies; `/health` with version.
- Sign-in: OIDC authorization code + PKCE against Janua; server-side session cookie (HttpOnly, Secure,
  SameSite=Lax); sign-out; an access hook (`quienEntra`) that decides who gets the home page (tenant
  membership and/or roles claim) and a calm no-access page for everyone else.
- Shells: sign-in redirect, no-access, home, error, not-found; design tokens in one CSS file so a client
  brand is a token swap, not a rewrite; fonts and logo served locally; no third-party requests.
- Security headers and a strict CSP by default.
- `enclii.yaml` for its **own** namespace; secrets only as Vault-backed ExternalSecrets; never a shared namespace.
- Tests for the sign-in flow (Janua mocked), the access hook, the shells and `/health`.
- `AGENTS.md` with the onboard recipe and the impeccable rule for UI work.

## 5. One click to live (deploy path)

`DeployTemplate` → `processTemplateDeployment` gains a «Janua» step set for templates that declare
`auth: janua` in their catalog metadata:

1. Create the repo from the template (GitHub template generation) in the chosen org.
2. Create the app's own project and namespace; apply its NetworkPolicy to **that namespace only**.
3. Register the Janua OIDC client for the chosen tenant with the callback for the chosen hostname; store
   client id and secret in Vault; wire the ExternalSecret. No person sees or types the secret.
4. Route + DNS on a zone the org already owns in Enclii; TLS.
5. First build and deploy; wait for `/health` and for the sign-in redirect to answer.
6. Write a deployment receipt (what was created, where, by whom) and show it.

Guardrails: every step is idempotent and resumable; any failure stops with the exact step and leaves
created resources listed in the receipt; deletions are not part of this flow and stay behind the
owner-approved change request (ERP guard A1). The flow never touches another app's namespace.

## 6. Surfaces (each goes through `impeccable shape` before it is built)

| Id | Surface | Mode | The user succeeds when… | States to design |
|---|---|---|---|---|
| S1 | Catalog card + template detail | Persuade (inside Operate) | they understand what they get (sign-in included) and press Deploy | featured, search hit, detail, unavailable for this plan |
| S2 | Deploy form (modal or page) | Operate | they fill name, hostname, tenant, who may sign in, in under a screen | validation, hostname taken, zone not owned, no Janua tenant |
| S3 | Deploy progress + receipt | Operate | they watch each step and land on a live, signed-in URL | per-step running/done/failed, resumable failure, success with links |
| S4 | Generated app shells | Operate | their users sign in and see home; outsiders see a calm no-access page | signed out, no access, home, error, not found, session expired |
| S5 | Janua console: apps created by Enclii | Operate | they see which clients a template created and for which hostname | list, client detail, rotate (via change request), orphaned client |
| S6 | Docs page «Web app with Janua sign-in» | Read | they can do it by hand or by click and know what is created | quick start, what gets created, troubleshooting |

## 7. Milestones

- **M0 — reference**: the reference portal live with sign-in (in build, 2026-12-03).
- **M1 — internal generator**: `janua-app-starter` template repo + `create` command; regenerate
  the reference portal from it as the proof (diff must be config only).
- **M2 — catalog entry + deploy path**: catalog metadata `auth: janua`; §5 steps in
  `processTemplateDeployment` with tests; end-to-end run on a test tenant and a test hostname.
- **M3 — surfaces**: S1–S3 and S5 shaped and built through impeccable; S4 ships inside the template; S6 docs.
- **M4 — open to Enclii users**: availability decision (§8), then featured in the catalog.

Done for the whole RFC: from a click in the catalog to a signed-in home page on a new hostname, with no
manual step, no secret shown, and a receipt listing every resource created.

## 8. Gaps found by the reference build (2026-12-03)

Taking the reference portal live by hand hit four gaps the deploy path in §5 must close; each cost a manual step:

1. `enclii onboard` refuses the domain step when no workload is live yet (expected on a first deploy), and in that
   case it also skipped creating the project's `production` environment. `ops domains reconcile --apply` then logged
   «Environment not found … will provision on next deploy» and registered nothing; `onboard ensure` created the
   environment. §5 must create the environment before any domain step and order domains after the first rollout.
   The environment half is closed in the platform since 2026-12-22: registering a declared hostname creates the
   project's `production` environment when it is missing, and a hostname left without a record is reported with its
   reason by `ops domains reconcile --apply` and by the onboarding step. The ordering half still stands: the domain
   step refuses until a workload serves the declared name.
2. Argo exhausted its five sync retries while the ExternalSecret was still empty (secrets were filed minutes later).
   §5 must file secrets before registering the Argo app, or re-trigger a sync once the ExternalSecret is ready.
3. A service registered under one name while its `enclii.yaml` Service document carries another (`<app>` vs
   `<app>-web`) makes `ops domains reconcile` fail. The template must emit one name everywhere; the catalog deploy
   should refuse a mismatch up front.
4. A CLI built before a registry entry merges cannot provision that platform (the registry is embedded). §5 runs
   server-side, so it avoids this; the internal generator's docs must say to use a CLI built from `main`.

## 9. Open questions for the owner

1. Name of the template and of its repo (`janua-app-starter` proposed).
2. Is one-click open to all Enclii users at M4, or to MADFAM and its clients first?
3. Which zones may the deploy form offer for hostnames (only zones the org owns in Enclii is proposed)?
4. Second runtime flavour after v1 (e.g. Next.js), or keep one.
