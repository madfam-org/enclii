'use client'

import { cn } from '@/lib/utils'
import { Menu, X, Rss } from 'lucide-react'
import Link from 'next/link'
import { usePathname } from 'next/navigation'
import { useState } from 'react'
import { Brand } from './ascii-art/brand'
import { ThemeToggle } from './ThemeToggle'

interface HeaderProps {
  siteName: string
  siteUrl?: string
}

/**
 * The site's name. This app also serves status pages for other brands, so
 * only a name that starts with Enclii is drawn as the Enclii wordmark.
 */
function SiteName({ siteName }: { siteName: string }) {
  const rest = /^Enclii\b\s*(.*)$/.exec(siteName)?.[1]
  if (rest === undefined) return <span className="text-lg font-bold">{siteName}</span>
  return (
    <span className="flex items-center gap-[1ch] text-lg font-bold">
      <Brand as="span" size="sm" />
      {rest && <span>{rest}</span>}
    </span>
  )
}

export function Header({ siteName, siteUrl }: HeaderProps) {
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)
  const pathname = usePathname()

  const navItems = [
    { href: '/', label: 'Status' },
    { href: '/incidents', label: 'Incident History' },
    { href: '/trust', label: 'Trust' },
  ]

  return (
    <header className="border-b border-border bg-background sticky top-0 z-50">
      <div className="max-w-7xl mx-auto px-4 sm:px-6">
        <div className="flex items-center justify-between h-16">
          {/* Logo */}
          <Link href="/" className="flex items-center">
            <SiteName siteName={siteName} />
          </Link>

          {/* Desktop Navigation */}
          <nav className="hidden md:flex items-center gap-1">
            {navItems.map(({ href, label }) => (
              <Link
                key={href}
                href={href}
                aria-current={pathname === href ? 'page' : undefined}
                className={cn(
                  'ascii-nav-item flex items-center gap-[1ch] px-1 py-2 text-sm font-medium',
                  'transition-colors hover:bg-muted',
                  pathname === href ? 'text-primary' : 'text-muted-foreground hover:text-foreground'
                )}
              >
                <span>{label}</span>
              </Link>
            ))}
            <Link
              href="/feed.xml"
              className="flex items-center gap-2 px-3 py-2 rounded-md text-sm font-medium transition-colors hover:bg-muted text-muted-foreground hover:text-foreground"
              aria-label="RSS Feed"
            >
              <Rss className="size-4" />
            </Link>
            <ThemeToggle />
          </nav>

          {/* Mobile Menu Button */}
          <button
            onClick={() => setMobileMenuOpen(!mobileMenuOpen)}
            className="md:hidden p-2 -mr-2 rounded-md hover:bg-muted transition-colors"
            aria-label="Toggle menu"
            aria-expanded={mobileMenuOpen}
            aria-controls="mobile-nav"
          >
            {mobileMenuOpen ? (
              <X className="size-5" />
            ) : (
              <Menu className="size-5" />
            )}
          </button>
        </div>

        {/* Mobile Navigation */}
        {mobileMenuOpen && (
          <nav id="mobile-nav" className="md:hidden py-4 border-t border-border">
            {navItems.map(({ href, label }) => (
              <Link
                key={href}
                href={href}
                onClick={() => setMobileMenuOpen(false)}
                aria-current={pathname === href ? 'page' : undefined}
                className={cn(
                  'ascii-nav-item flex items-center gap-[1ch] px-1 py-3 text-sm font-medium',
                  'transition-colors',
                  pathname === href
                    ? 'text-primary'
                    : 'text-muted-foreground hover:text-foreground hover:bg-muted'
                )}
              >
                <span>{label}</span>
              </Link>
            ))}
            <div className="px-3 py-2">
              <ThemeToggle />
            </div>
          </nav>
        )}
      </div>
    </header>
  )
}

export function Footer({ siteName }: { siteName: string }) {
  const currentYear = new Date().getFullYear()

  // Build identity (audit ST-2): surfaced so operators triaging an incident
  // can verify which version of the page they're looking at. Both values
  // are baked at Docker build time (apps/status/Dockerfile + next.config.ts).
  // - `local` / `unknown` indicate a dev build, never a deployed image.
  // - SHA is rendered as a 7-char short ref to keep the footer tidy.
  const rawSha = process.env.NEXT_PUBLIC_COMMIT_SHA || 'local'
  const shortSha = rawSha === 'local' ? 'local' : rawSha.slice(0, 7)
  const buildDate = process.env.NEXT_PUBLIC_BUILD_DATE || 'unknown'

  return (
    <footer className="border-t border-border py-8 mt-12">
      <div className="max-w-7xl mx-auto px-4 sm:px-6">
        <div className="flex flex-col sm:flex-row items-center justify-between gap-4 text-sm text-muted-foreground">
          <div className="flex items-center gap-2">
            <span>{siteName}</span>
          </div>
          <div className="flex flex-col sm:flex-row items-center gap-2 sm:gap-4">
            <Link
              href="/feed.xml"
              className="flex items-center gap-1.5 hover:text-foreground transition-colors"
              aria-label="RSS Feed"
            >
              <Rss className="size-3.5" />
              <span>RSS</span>
            </Link>
            <span
              className="font-mono text-xs"
              data-testid="build-info"
              title={`commit ${rawSha} · built ${buildDate}`}
            >
              v{shortSha} · built {buildDate}
            </span>
            <span>&copy; {currentYear} {siteName.replace(/ (System )?Status$/, '')}. All rights reserved.</span>
          </div>
        </div>
      </div>
    </footer>
  )
}
