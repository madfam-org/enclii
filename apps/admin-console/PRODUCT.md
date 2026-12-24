# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

The operators of the organization that runs an Enclii deployment, its tenant
zero. For enclii.dev that is MADFAM: the owner and any MADFAM staff who run the
platform. They act on the estate (the servers, storage and network the platform
runs on) and on tenants' infrastructure. No tenant's own staff ever uses
Dispatch.

An operator arrives in the middle of operating: checking that the estate is
healthy, answering an alert, or making a change that used to mean a provider
console, an SSH session or a raw `kubectl` command.

## Product Purpose

Dispatch replaces the consoles. Anything an operator would otherwise do in the
Hetzner, Cloudflare, Porkbun or GitHub consoles, over SSH, or with `kubectl` is
done here instead: live status first, then a dry-run plan, a review, and an
apply that carries a reason and is audited.

Success: an operator never needs a provider login or a shell for routine
operations, and every change to shared infrastructure has a reviewed plan and a
recorded reason.

## Positioning

Dispatch is the operator's view of Enclii's own operation contract: every page
reads and acts through the same Switchyard API operations the `enclii` CLI and
agents use (`/v1/ops/...`, `/v1/providers/...`), so a change made here is the
same audited, plan-guarded operation as one made from the CLI. It holds no
provider credential of its own and calls no provider directly.

## Operating Context

- Served at admin.enclii.dev, behind Janua SSO; `noindex`.
- Every module answers to tenant zero: the caller must hold the platform rank
  and belong to the operating team (`ENCLII_TENANT_ZERO_TEAM`, a team slug;
  `madfam-infra` on enclii.dev). The server is the enforcement point. The
  estate surfaces enforce it always: the Hetzner provider and the Cloudflare
  tunnel, R2 bucket and Access reads. Every other Switchyard surface Dispatch
  uses (`/v1/admin/*`, `/v1/ops/*`, `/v1/providers/*`) and Dispatch's own gate
  enforce it while `ENCLII_TENANT_ZERO_ENFORCE` is on (it is on enclii.dev),
  and with it off only report whom they would refuse. Dispatch asks Switchyard; it never decides tenant
  zero from token claims. A refusal lands on `/access-denied?reason=<code>`,
  which names the missing half and the next step
  ([runbook](../../docs/runbooks/TENANT_ZERO_DISPATCH_ROLLOUT.md)).
- Operators also use the `enclii` CLI for the same operations; documentation
  for each operation lives in `docs/cli/commands/`.
- Mutations follow one shape everywhere: dry run, review the plan, apply with a
  reason (and, where the server asks for it, the plan's fingerprint).

## Capabilities and Constraints

- Modules: providers (Cloudflare, GitHub, Porkbun, Resend, Hetzner, secrets),
  domains, fleet, clusters, infrastructure, propagation, governance, topology,
  Argo CD, storage, network policies, drift, costs.
- One page per estate resource, at a stable link
  (`/providers/<provider>/<kind>/<id>`), showing status, usage and the
  operations it supports.
- Provider credentials live in Vault and are read by Switchyard at request
  time; Dispatch never sees or displays a secret value, only whether one is
  configured and which intake target supplies it.
- This is a public repository: no hostname, address, account id or hardware
  identity of the estate appears in code, copy, fixtures or docs. Real values
  come from the API at runtime.
- Open: whether staff operators beyond the owner get Dispatch accounts, and
  with which subset of modules.

## Brand Commitments

Named "Dispatch" in its own UI; part of Enclii. It wears Enclii's ASCII visual
language, always in the night scheme ([`DESIGN.md`](../../DESIGN.md)). Copy is plain operational
language: an operation's label names its effect, refusals name the reason and
the next step.

## Evidence on Hand

Live data only, from the Switchyard API. No demo data, sample estates or
invented figures; an empty or unconfigured state says what is missing and how
it gets configured.

## Product Principles

1. Read before write: status is visible before any action is offered.
2. Every change is a reviewed plan applied with a reason.
3. Honest state: unknown, unconfigured and stale are shown as such, never
   smoothed over.
4. The server decides who may act; the page explains, it does not enforce.
5. One contract: nothing here that the CLI cannot do the same way.
