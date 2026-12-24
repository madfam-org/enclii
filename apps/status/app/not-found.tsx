import Link from 'next/link'

import { AsciiScene } from '@/components/ascii-art/ascii-scene'

export const metadata = { title: 'Not found' }

/** The 404 page: the end of the line. */
export default function NotFound() {
  return (
    <div className="mx-auto max-w-xl px-4 py-16 sm:px-6">
      <AsciiScene show="end" className="mb-8" />
      <h1 className="mb-2 text-2xl font-bold">There is nothing at this address.</h1>
      <p className="mb-6 text-sm text-muted-foreground">The page may have moved, or the link may be wrong.</p>
      <Link href="/" className="inline-flex min-h-[44px] items-center border border-input px-4 py-2 text-sm font-medium hover:bg-muted">
        See the current status
      </Link>
    </div>
  )
}
