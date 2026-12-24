import { ArrowRight } from 'lucide-react'

import { Brand } from './ascii-art/brand'
import { FooterLink } from './cards'

export function SiteNav() {
  return (
    <nav className="fixed top-0 left-0 right-0 z-50 border-b border-dashed border-rule bg-ground">
      <div className="px-5 sm:px-6 lg:px-8">
        <div className="mx-auto flex h-16 max-w-6xl items-center justify-between">
          <Brand as="span" size="sm" />
          <div className="flex items-center gap-2 sm:gap-4">
            <a
              href="#buy-today"
              className="hidden sm:inline text-sm text-soft transition-colors hover:text-ink"
            >
              Pricing
            </a>
            <a
              href="#faq"
              className="hidden sm:inline text-sm text-soft transition-colors hover:text-ink"
            >
              FAQ
            </a>
            <a
              href="https://docs.enclii.dev"
              className="hidden sm:inline text-sm text-soft transition-colors hover:text-ink"
            >
              Docs
            </a>
            <a
              href="https://github.com/madfam-org/enclii"
              className="hidden sm:inline text-sm text-soft transition-colors hover:text-ink"
            >
              GitHub
            </a>
            <a
              href="https://app.enclii.dev/signup"
              className="inline-flex items-center gap-2 border border-primary bg-primary px-3 py-2 text-sm font-bold text-ground transition-colors hover:bg-ground hover:text-primary sm:px-4"
            >
              Sign up
              <ArrowRight className="w-4 h-4" />
            </a>
          </div>
        </div>
      </div>
    </nav>
  )
}

export function SiteFooter() {
  return (
    <footer className="border-t border-dashed border-rule px-5 py-12 sm:px-6 lg:px-8">
      <div className="mx-auto max-w-6xl">
        <div className="grid md:grid-cols-4 gap-8">
          <div>
            <div className="mb-4">
              <Brand as="div" size="sm" className="justify-start" />
            </div>
            <p className="text-soft text-sm">Deploy without the bill shock.</p>
          </div>
          <div>
            <h3 className="font-bold text-ink mb-4">Product</h3>
            <ul className="space-y-2 text-sm">
              <FooterLink href="https://app.enclii.dev">Dashboard</FooterLink>
              <FooterLink href="https://docs.enclii.dev">Documentation</FooterLink>
              <FooterLink href="https://docs.enclii.dev/changelog">Changelog</FooterLink>
            </ul>
          </div>
          <div>
            <h3 className="font-bold text-ink mb-4">Resources</h3>
            <ul className="space-y-2 text-sm">
              <FooterLink href="https://github.com/madfam-org/enclii">GitHub</FooterLink>
              <FooterLink href="https://docs.enclii.dev/guides">Guides</FooterLink>
              <FooterLink href="https://docs.enclii.dev/api">API Reference</FooterLink>
            </ul>
          </div>
          <div>
            <h3 className="font-bold text-ink mb-4">Company</h3>
            <ul className="space-y-2 text-sm">
              <FooterLink href="https://madfam.io">About</FooterLink>
              <FooterLink href="https://status.enclii.dev">Status</FooterLink>
            </ul>
          </div>
        </div>
        <div className="mt-12 border-t border-dashed border-rule pt-8 text-sm text-soft">
          <p>&copy; {new Date().getFullYear()} Madfam. All rights reserved.</p>
        </div>
      </div>
    </footer>
  )
}
