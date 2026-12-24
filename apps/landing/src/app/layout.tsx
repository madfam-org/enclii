import type { Metadata, Viewport } from 'next'
import './globals.css'
import './ascii.css'
import { StructuredData } from '@/components/structured-data'

export const viewport: Viewport = {
  width: 'device-width',
  initialScale: 1,
  maximumScale: 5,
}

// The link-preview card: what a chat or a social network draws for an
// enclii.dev link. The page declared `summary_large_image` and no picture, so a
// shared link showed none (found 2026-12-24). One of a family of cards drawn
// from one manifest; the file name carries a version because nginx serves
// images as immutable for a year, so a redrawn card needs a new name.
const PREVIEW_CARD = {
  url: '/og/enclii-card-v1.png',
  width: 1200,
  height: 630,
  type: 'image/png',
  alt: 'Enclii: open source DevOps platform. A railway signal box with its signal clear.',
}

export const metadata: Metadata = {
  // metadataBase lets Next resolve the canonical + OG URLs against the
  // production origin in the static export.
  metadataBase: new URL('https://enclii.dev'),
  title: 'Enclii - Deploy Without the Bill Shock',
  description: 'Open source DevOps platform. Auto-scaling, zero-downtime deployments, and built-in observability on infrastructure you own.',
  keywords: ['PaaS', 'deployment', 'Kubernetes', 'containers', 'DevOps', 'open source', 'GitOps'],
  authors: [{ name: 'MADFAM', url: 'https://madfam.io' }],
  // Canonical URL — one stable, citation-worthy address for the entity.
  alternates: { canonical: '/' },
  openGraph: {
    title: 'Enclii - Deploy Without the Bill Shock',
    description: 'Open source DevOps platform. Auto-scaling, zero-downtime deployments, and built-in observability.',
    url: 'https://enclii.dev',
    siteName: 'Enclii',
    type: 'website',
    images: [PREVIEW_CARD],
  },
  twitter: {
    card: 'summary_large_image',
    title: 'Enclii - Deploy Without the Bill Shock',
    description: 'Open source DevOps platform for containerized services.',
    images: [PREVIEW_CARD],
  },
  icons: { icon: '/favicon.ico' },
}

export default function RootLayout({
  children,
}: {
  children: React.ReactNode
}) {
  return (
    <html lang="en">
      <head>
        <StructuredData />
      </head>
      <body className="antialiased">{children}</body>
    </html>
  )
}
