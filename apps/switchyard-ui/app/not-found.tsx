import Link from 'next/link';

import { AsciiScene } from '@/components/ascii-art/ascii-scene';

export const metadata = { title: 'Not found · Enclii Switchyard' };

/** The 404 page: the end of the line. */
export default function NotFound() {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-background px-4">
      <div className="w-full max-w-xl">
        <AsciiScene show="end" className="mb-8" />
        <h1 className="mb-2 text-2xl font-bold text-foreground">There is nothing at this address.</h1>
        <p className="mb-6 text-sm text-muted-foreground">
          The page may have moved, or the link may be wrong. Nothing was changed.
        </p>
        <Link
          href="/"
          className="inline-flex items-center border border-border px-4 py-2 text-sm font-medium text-foreground hover:bg-accent focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
        >
          Go to the dashboard
        </Link>
      </div>
    </div>
  );
}
