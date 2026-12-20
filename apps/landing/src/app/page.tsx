import {
  ArrowRight,
  BarChart3,
  Boxes,
  Container,
  Cpu,
  Crown,
  Database,
  ExternalLink,
  FileText,
  GitBranch,
  Globe,
  HardDrive,
  Network,
  RefreshCw,
  ServerCog,
  Sparkles,
  Wallet,
  Wrench,
  Zap,
} from 'lucide-react'

import {
  BenefitRow,
  CapabilityCard,
  EngagementCard,
  FeatureCard,
  IncludedCard,
  PlannedLineCard,
  PricingCard,
} from '@/components/cards'
import { HeroScene } from '@/components/hero-scene'
import { SiteFooter, SiteNav } from '@/components/site-chrome'

// Product line names, ruled by the owner on 2026-09-05 (R16): Fragua for the
// runners line, Enclii Depot for the data line, Publica for the content line.
// Nothing below hard-codes a product name: change it here once and the whole
// page follows.
const NAMES = {
  runners: 'Fragua',
  data: 'Enclii Depot',
  content: 'Publica',
} as const

const PRIMARY =
  'inline-flex min-h-[48px] items-center justify-center gap-2 border border-primary bg-primary px-6 py-3 font-bold text-ground transition-colors hover:bg-ground hover:text-primary'
const SECONDARY =
  'inline-flex min-h-[48px] items-center justify-center gap-2 border border-rule px-6 py-3 font-bold text-ink transition-colors hover:border-ink'

const CONTACT = 'hello@enclii.dev'

function waitlistHref(subject: string) {
  return `mailto:${CONTACT}?subject=${encodeURIComponent(subject)}`
}

export default function Home() {
  return (
    <main className="min-h-screen">
      <SiteNav />

      {/* Hero Section */}
      <section className="pt-20">
        <HeroScene />
        <div className="px-5 pb-20 pt-8 sm:px-6 lg:px-8">
          <div className="mx-auto max-w-6xl">
            <h1 className="mb-6 text-4xl font-bold leading-[1.1] tracking-tight text-ink sm:text-5xl lg:text-6xl">
              Deploy Without<br />the Bill Shock
            </h1>
            <p className="mb-8 max-w-2xl text-lg text-soft">
              An open source container platform you can run yourself, or let us run for you at a flat
              monthly price. Deploy from Git onto infrastructure you own — no per-request meter, no
              surprise invoice.
            </p>
            <div className="flex flex-col gap-4 sm:flex-row">
              <a href="https://app.enclii.dev/signup" className={PRIMARY}>
                Create your account
                <ArrowRight className="size-5" aria-hidden="true" />
              </a>
              <a href="https://docs.enclii.dev" className={SECONDARY}>
                View Documentation
                <ExternalLink className="size-5" aria-hidden="true" />
              </a>
            </div>
            <p className="mt-6 max-w-2xl text-sm text-soft">
              Open source, AGPL-3.0. Sign-up is open, and new tenants are provisioned with an operator
              in the loop. Paid self-serve checkout is in progress — the{' '}
              <a href="https://docs.enclii.dev/quickstart" className="underline underline-offset-4 hover:text-ink">
                quickstart
              </a>{' '}
              describes what happens after you sign up.
            </p>
          </div>
        </div>
      </section>

      {/* Features Section */}
      <section className="border-t border-dashed border-rule bg-wash px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Everything You Need to Ship Fast
            </h2>
            <p className="text-lg text-soft max-w-2xl">
              Deployment infrastructure at a price you can predict a year ahead.
            </p>
          </div>
          <div className="grid gap-x-10 gap-y-8 md:grid-cols-2">
            <FeatureCard
              icon={<Wallet className="size-5" />}
              title="Flat Monthly Price"
              description="One subscription per month, not a usage meter. Usage tracking and budget alerts are built in so you can see where resources go."
            />
            <FeatureCard
              icon={<RefreshCw className="size-5" />}
              title="Zero-Downtime Deploys"
              description="Canary and blue-green deployment strategies with automatic rollback on failure, and one-command rollback afterwards."
            />
            <FeatureCard
              icon={<BarChart3 className="size-5" />}
              title="Metrics and Traces"
              description="Metrics, dashboards, tracing, and status pages included. Log streaming is in beta."
            />
            <FeatureCard
              icon={<GitBranch className="size-5" />}
              title="Git-Connected CI/CD"
              description="Push to deploy, on a self-hosted runner pool rather than a rented one. Production from main."
            />
          </div>
        </div>
      </section>

      {/* What you can buy today */}
      <section id="buy-today" className="border-t border-dashed border-rule px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              What you can buy today
            </h2>
            <p className="text-lg text-soft">
              One deploy platform, three ways to run it. Everything on this page is either sold
              today or marked as planned.
            </p>
          </div>

          <div className="grid gap-6 lg:grid-cols-3">
            <PricingCard
              icon={<Sparkles className="size-5" />}
              name="Community"
              price="Free"
              description="Self-host the AGPL-3.0 source on your own infrastructure"
              features={[
                '1 project',
                '3 services per project',
                'Full source code access',
                'Community support',
                'Self-hosted infrastructure',
              ]}
              footnote="You run it, you own it. A commercial licence is available separately for embedding."
              cta={{ label: 'View on GitHub', href: 'https://github.com/madfam-org/enclii', external: true }}
            />

            <PricingCard
              icon={<Zap className="size-5" />}
              name="Sovereign"
              price="$20"
              priceNote="/month"
              description="Managed hosting with auto SSL"
              features={[
                '10 projects',
                'Unlimited services',
                'Custom domains included',
                'Auto SSL certificates',
                'Priority support',
                'Zero-downtime deploys',
              ]}
              cta={{ label: 'Start Building', href: 'https://app.enclii.dev/signup' }}
              highlighted
            />

            <PricingCard
              icon={<Crown className="size-5" />}
              name="Ecosystem"
              price="Waitlist"
              description="Full bundle with team management. Pricing to be announced."
              features={[
                'Unlimited projects',
                'Unlimited services',
                'Team management',
                'SSO integration (Janua)',
                'Billing integration (Dhanam)',
                'Support and availability terms published with the tier',
              ]}
              cta={{ label: 'Join the waitlist', href: waitlistHref('Enclii Ecosystem waitlist') }}
            />
          </div>

          <p className="mt-10 text-sm text-soft">
            All prices on this page are shown in USD; MXN pricing plus IVA at checkout.
          </p>

          {/* Included with Sovereign */}
          <div className="mt-16">
            <h3 className="text-xl font-bold text-ink mb-2">
              Included with Sovereign
            </h3>
            <p className="text-sm text-soft mb-8">
              The entry rungs of the other product lines come with the subscription — no separate
              purchase.
            </p>
            <div className="grid gap-x-10 gap-y-8 sm:grid-cols-2">
              <IncludedCard
                icon={<Database className="size-5" />}
                title="Managed Postgres"
                description={`A small managed Postgres database with daily backups — the free rung of the ${NAMES.data} line. Redis and MySQL add-ons run on the same platform.`}
              />
              <IncludedCard
                icon={<Cpu className="size-5" />}
                title="1 CI slot, 500 min"
                description={`One concurrent build slot and 500 build minutes a month on the shared runner pool — the entry rung of the ${NAMES.runners} line.`}
              />
              <IncludedCard
                icon={<Globe className="size-5" />}
                title="Custom domains"
                description="Bring your own domains, with automatic certificates and zero-trust ingress routing, at no extra cost."
              />
              <IncludedCard
                icon={<GitBranch className="size-5" />}
                title="Preview environments"
                description="A disposable environment per pull request. In beta and not yet generally available — ask us to turn it on."
                badge="Beta"
              />
            </div>
          </div>
        </div>
      </section>

      {/* Inside engagements today */}
      <section className="border-t border-dashed border-rule bg-wash px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Inside engagements today
            </h2>
            <p className="text-lg text-soft max-w-3xl">
              MADFAM already runs client platforms on Enclii as part of a retainer. Hosting is not
              billed as a separate SKU there — it is carried by the engagement, together with the
              people who operate it.
            </p>
          </div>
          <div className="grid gap-x-10 gap-y-8 sm:grid-cols-2">
            <EngagementCard
              icon={<ServerCog className="size-5" />}
              title="vCTO retainer with hosting"
              description="A fractional CTO engagement where the client's services run on Enclii and MADFAM operates the platform for them."
            />
            <EngagementCard
              icon={<Boxes className="size-5" />}
              title="ERP rungs, per seat"
              description="Business systems delivered per seat, hosted on the same platform, with the operations included rather than resold."
            />
            <EngagementCard
              icon={<Cpu className="size-5" />}
              title="Dedicated CI runner"
              description="Build capacity reserved for one client instead of the shared pool, provisioned inside the retainer."
            />
            <EngagementCard
              icon={<Wrench className="size-5" />}
              title="Migration and onboarding"
              description="Wix to Enclii site migration, and an operator-run onboarding kit that takes a repository from zero to deploying."
            />
          </div>
          <div className="mt-12">
            <a
              href="https://madfam.io"
              className={SECONDARY}
            >
              Talk to us
              <ArrowRight className="size-5" />
            </a>
            <p className="mt-4 text-sm text-soft">
              Engagements are scoped and priced case by case — no list price on this page.
            </p>
          </div>
        </div>
      </section>

      {/* Coming soon: the other product lines */}
      <section className="border-t border-dashed border-rule px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Coming soon
            </h2>
            <p className="text-lg text-soft max-w-3xl">
              Three product lines are being built out of what already runs the platform. The
              ladders and prices below are planned, not on sale: there is no checkout for them
              yet, and the names are still provisional.
            </p>
          </div>

          <div className="grid gap-6 lg:grid-cols-3">
            <PlannedLineCard
              id="fragua"
              icon={<Cpu className="size-5" />}
              line="Runners"
              name={NAMES.runners}
              summary="Managed CI runners on infrastructure you can leave. Planned tiers:"
              tiers={[
                { name: 'Arranque', detail: '2 concurrent / 10,000 min', price: '$49/mo (planned)' },
                { name: 'Equipo', detail: '5 concurrent / 40,000 min', price: '$149/mo (planned)' },
                { name: 'Escala', detail: '12 concurrent / 120,000 min', price: '$399/mo (planned)' },
                { name: 'Dedicada', detail: 'Your own scale set and machine', price: '$449/mo (planned)' },
                {
                  name: `${NAMES.runners} Builds`,
                  detail: 'Remote build cache, multi-arch, SBOM',
                  price: '+$99/mo (planned)',
                },
              ]}
              caveat="Pooled tiers are isolated by namespace, quota, rootless execution, and an egress allowlist; the kernel is shared, and we say so. Only the dedicated tier is a machine of its own."
              cta={{ label: 'Join the waitlist', href: waitlistHref(`${NAMES.runners} runners waitlist`) }}
            />

            <PlannedLineCard
              id="depot"
              icon={<Database className="size-5" />}
              line="Data"
              name={NAMES.data}
              summary="Managed Postgres with backups, connection pooling, and a data API. Planned tiers:"
              tiers={[
                {
                  name: 'Community',
                  detail: '1 GB / 10 connections, daily backups',
                  price: '$0, included with Sovereign',
                },
                { name: 'Standard', detail: 'Own cluster, 10 GB / 40 connections', price: '$29/mo (planned)' },
                { name: 'HA', detail: 'Three instances, 50 GB / 100 connections', price: '$99/mo (planned)' },
                { name: 'Dedicated', detail: '500 GB and up, by contract', price: 'from $349/mo (planned)' },
              ]}
              caveat="Backup, retention, and recovery terms are published with each tier when it ships. Redis and MySQL add-ons run on the same platform today."
              cta={{ label: 'Join the waitlist', href: waitlistHref(`${NAMES.data} waitlist`) }}
            />

            <PlannedLineCard
              id="publica"
              icon={<FileText className="size-5" />}
              line="Content"
              name={NAMES.content}
              summary="A multi-tenant CMS for the sites Enclii already hosts. Planned tiers:"
              tiers={[
                {
                  name: 'Sitio',
                  detail: 'One site, own domains, es/en/pt, drafts, media, export',
                  price: 'Price to be announced',
                },
                { name: 'Multisitio', detail: 'Several sites under one organisation', price: 'Price to be announced' },
                { name: 'Dedicado', detail: 'Your own instance, database, and bucket', price: 'Priced with the engagement' },
              ]}
              caveat="Priced per site with seats included. No number is published yet — the price is set before the tier opens."
              cta={{ label: 'Join the waitlist', href: waitlistHref(`${NAMES.content} CMS waitlist`) }}
            />
          </div>

          <p className="mt-10 text-sm text-soft">
            Product names are provisional and may change before launch.
          </p>
        </div>
      </section>

      {/* Capabilities Section */}
      <section className="border-t border-dashed border-rule bg-wash px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Built on Real Infrastructure
            </h2>
            <p className="text-lg text-soft">
              Truth-based capabilities. No marketing fluff.
            </p>
          </div>
          <div className="grid gap-x-10 gap-y-8 md:grid-cols-2">
            <CapabilityCard
              icon={<Container className="size-5" />}
              title="Docker Containers"
              description="Deploy any Dockerfile or use Buildpacks for auto-detection. Full control over your runtime."
            />
            <CapabilityCard
              icon={<Network className="size-5" />}
              title="Port Mapping"
              description="Expose any port (4200-8080) for your services. Internal and external routing supported."
            />
            <CapabilityCard
              icon={<HardDrive className="size-5" />}
              title="Persistent Volumes"
              description="Longhorn CSI block storage for databases. Data persists across deployments."
            />
            <CapabilityCard
              icon={<Globe className="size-5" />}
              title="Custom Domains"
              description="Zero-trust ingress via Cloudflare Tunnel. Auto SSL certificates included."
            />
            <CapabilityCard
              icon={<Database className="size-5" />}
              title="Managed Databases"
              description="Postgres, Redis, and MySQL add-ons with scheduled backups, retention, and per-tenant network policy. Running in production today."
            />
            <CapabilityCard
              icon={<Cpu className="size-5" />}
              title="Self-Hosted CI Runners"
              description="Enclii's own builds run on a self-hosted GitHub Actions runner pool on this platform, from a signed runner image."
            />
          </div>
        </div>
      </section>

      {/* Why Enclii Section */}
      <section className="border-t border-dashed border-rule px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Built for Teams Who Ship
            </h2>
          </div>
          <ul className="max-w-3xl">
            <BenefitRow text="Deploy any Dockerfile or use auto-detection with Nixpacks/Buildpacks" />
            <BenefitRow text="Automatic SSL certificates and custom domain routing" />
            <BenefitRow text="Managed Postgres, Redis, and MySQL add-ons with scheduled backups" />
            <BenefitRow text="Built-in secrets management backed by Vault" />
            <BenefitRow text="Usage tracking with budget alerts before you overspend" />
            <BenefitRow text="AGPL-3.0 open source, with a commercial licence for embedding — no vendor lock-in" />
          </ul>
        </div>
      </section>

      {/* FAQ Section — answer-shaped, extractable prose. Each Q&A here matches
          the FAQPage JSON-LD in components/structured-data.tsx one-to-one, so an
          answer engine reads the same claims from the markup and the schema. */}
      <section id="faq" className="border-t border-dashed border-rule bg-wash px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <div className="mb-10">
            <h2 className="text-3xl sm:text-4xl font-bold tracking-tight text-ink mb-4">
              Frequently asked questions
            </h2>
          </div>
          <dl className="max-w-3xl space-y-8">
            <div>
              <dt className="text-lg font-semibold text-ink mb-2">
                What is Enclii?
              </dt>
              <dd className="text-soft">
                Enclii is an open source (AGPL-3.0) DevOps / container platform for deploying,
                scaling, and operating containerized services on infrastructure you own. You can
                self-host the source, or have MADFAM run it for you at a flat monthly price — deploy
                from Git with no per-request meter and no surprise invoice.
              </dd>
            </div>
            <div>
              <dt className="text-lg font-semibold text-ink mb-2">
                How much does Enclii cost?
              </dt>
              <dd className="text-soft">
                Two tiers are on sale today: <strong>Community is free</strong> — you self-host the
                AGPL-3.0 source on your own infrastructure. <strong>Sovereign is $20/month</strong>{' '}
                for managed hosting with 10 projects, unlimited services, custom domains, auto SSL,
                and zero-downtime deploys. A third tier, Ecosystem, is on a waitlist and its price is
                not yet announced. Prices are shown in USD; MXN plus IVA applies at checkout.
              </dd>
            </div>
            <div>
              <dt className="text-lg font-semibold text-ink mb-2">
                Who is Enclii for?
              </dt>
              <dd className="text-soft">
                Teams who ship containerized services and want predictable, flat monthly pricing on
                infrastructure they own, instead of usage-metered clouds. It suits developers who
                want push-to-deploy CI/CD, managed databases, and observability without vendor
                lock-in, because the platform is open source and can be self-hosted.
              </dd>
            </div>
            <div>
              <dt className="text-lg font-semibold text-ink mb-2">
                How do I get started with Enclii?
              </dt>
              <dd className="text-soft">
                Start free by self-hosting the AGPL-3.0 source from{' '}
                <a
                  href="https://github.com/madfam-org/enclii"
                  className="underline hover:text-ink"
                >
                  GitHub
                </a>
                , or create an account at{' '}
                <a
                  href="https://app.enclii.dev/signup"
                  className="underline hover:text-ink"
                >
                  app.enclii.dev/signup
                </a>
                . Sign-up is open and new tenants are provisioned with an operator in the loop; paid
                self-serve checkout is in progress. The{' '}
                <a
                  href="https://docs.enclii.dev/quickstart"
                  className="underline hover:text-ink"
                >
                  quickstart
                </a>{' '}
                describes what happens after you sign up.
              </dd>
            </div>
            <div>
              <dt className="text-lg font-semibold text-ink mb-2">
                Is Enclii open source?
              </dt>
              <dd className="text-soft">
                Yes. Enclii is licensed under AGPL-3.0 and the full source is on GitHub. A separate
                commercial licence is available for embedding. Because it is open source you can run
                it entirely yourself with no vendor lock-in.
              </dd>
            </div>
          </dl>
        </div>
      </section>

      {/* CTA Section */}
      <section className="border-t border-dashed border-rule px-5 py-20 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl">
          <h2 className="mb-4 text-3xl font-bold tracking-tight text-ink sm:text-4xl">Ready to Deploy Smarter?</h2>
          <p className="mb-8 max-w-2xl text-lg text-soft">
            Start free on the self-hosted tier, or sign up and we will help you onboard.
          </p>
          <div className="flex flex-col gap-4 sm:flex-row">
            <a href="https://app.enclii.dev/signup" className={PRIMARY}>
              Create your account
              <ArrowRight className="size-5" aria-hidden="true" />
            </a>
            <a href="https://github.com/madfam-org/enclii" className={SECONDARY}>
              Star on GitHub
              <ExternalLink className="size-5" aria-hidden="true" />
            </a>
          </div>
        </div>
      </section>

      <SiteFooter />
    </main>
  )
}
