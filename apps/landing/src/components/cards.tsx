import { ExternalLink } from 'lucide-react'

const CTA = 'mt-auto block w-full border px-4 py-3 text-center font-bold transition-colors'
const CTA_PRIMARY = `${CTA} border-primary bg-primary text-ground hover:bg-ground hover:text-primary`
const CTA_PLAIN = `${CTA} border-rule text-ink hover:border-ink`

/** One thing the platform does: a row under a dashed rule, not a card. */
function Entry({
  icon,
  title,
  description,
  badge,
}: {
  icon: React.ReactNode
  title: string
  description: string
  badge?: string
}) {
  return (
    <div className="border-t border-dashed border-rule pt-4">
      <h3 className="mb-2 flex items-center gap-3 font-bold text-ink">
        <span aria-hidden="true" className="shrink-0 text-soft">
          {icon}
        </span>
        {title}
        {badge && <span className="ascii-token text-sm font-normal text-soft">{badge}</span>}
      </h3>
      <p className="text-sm leading-relaxed text-soft">{description}</p>
    </div>
  )
}

export const FeatureCard = Entry
export const CapabilityCard = Entry
export const IncludedCard = Entry
export const EngagementCard = Entry

export interface PricingCardProps {
  icon: React.ReactNode
  name: string
  price: string
  priceNote?: string
  description: string
  features: string[]
  footnote?: string
  cta: { label: string; href: string; external?: boolean; disabled?: boolean }
  highlighted?: boolean
}

export function PricingCard({
  icon,
  name,
  price,
  priceNote,
  description,
  features,
  footnote,
  cta,
  highlighted,
}: PricingCardProps) {
  return (
    <div className={`ascii-frame flex flex-col p-5 ${highlighted ? 'bg-wash' : ''}`}>
      <h3 className="mb-1 flex items-center gap-3 text-xl font-bold text-ink">
        <span aria-hidden="true" className="text-soft">
          {icon}
        </span>
        {name}
      </h3>
      {highlighted && <p className="ascii-token text-sm font-bold text-primary">Most Popular</p>}

      <p className="my-3 text-ink">
        <span className="text-4xl font-bold tracking-tight">{price}</span>
        {priceNote && <span className="text-sm text-soft">{priceNote}</span>}
      </p>

      <p className="mb-6 text-sm text-soft">{description}</p>

      <ul className="mb-8 space-y-2 text-sm text-ink">
        {features.map((feature) => (
          <li key={feature} className="flex gap-[1ch]">
            <span aria-hidden="true" className="text-soft">
              +
            </span>
            {feature}
          </li>
        ))}
      </ul>

      {footnote && <p className="mb-6 text-xs text-soft">{footnote}</p>}

      {cta.disabled ? (
        <button disabled className={`${CTA} cursor-not-allowed border-rule text-soft`}>
          {cta.label}
        </button>
      ) : (
        <a
          href={cta.href}
          target={cta.external ? '_blank' : undefined}
          rel={cta.external ? 'noopener noreferrer' : undefined}
          className={highlighted ? CTA_PRIMARY : CTA_PLAIN}
        >
          {cta.label}
          {cta.external && <ExternalLink className="ml-2 inline size-4" aria-hidden="true" />}
        </a>
      )}
    </div>
  )
}

export interface PlannedTier {
  name: string
  detail: string
  price: string
}

export function PlannedLineCard({
  id,
  icon,
  line,
  name,
  summary,
  tiers,
  caveat,
  cta,
}: {
  /** In-page anchor, so other MADFAM sites can link to one line (enclii.dev/#fragua). */
  id?: string
  icon: React.ReactNode
  line: string
  name: string
  summary: string
  tiers: PlannedTier[]
  caveat: string
  cta: { label: string; href: string }
}) {
  return (
    <div id={id} className="ascii-frame flex scroll-mt-24 flex-col p-5">
      <h3 className="mb-4 flex flex-wrap items-center gap-x-3 text-xl font-bold text-ink">
        <span aria-hidden="true" className="text-soft">
          {icon}
        </span>
        {name}
        <span className="text-sm font-normal text-soft">{line}</span>
      </h3>

      <p className="mb-6 text-sm text-soft">{summary}</p>

      <ul className="mb-6">
        {tiers.map((tier) => (
          <li key={tier.name} className="border-t border-dashed border-rule py-3 text-sm">
            <span className="flex flex-wrap items-baseline justify-between gap-x-4 font-bold text-ink">
              <span>{tier.name}</span>
              <span>{tier.price}</span>
            </span>
            <span className="block text-xs text-soft">{tier.detail}</span>
          </li>
        ))}
      </ul>

      <p className="mb-6 text-xs text-soft">{caveat}</p>

      <a href={cta.href} className={CTA_PLAIN}>
        {cta.label}
      </a>
    </div>
  )
}

export function BenefitRow({ text }: { text: string }) {
  return (
    <li className="flex gap-[1ch] border-t border-dashed border-rule py-4 text-ink">
      <span aria-hidden="true" className="text-soft">
        +
      </span>
      {text}
    </li>
  )
}

export function FooterLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <li>
      <a href={href} className="text-soft underline-offset-4 transition-colors hover:text-ink hover:underline">
        {children}
      </a>
    </li>
  )
}
