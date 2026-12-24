import React from 'react';
import Link from '@docusaurus/Link';
import { AsciiScene } from '@site/src/components/ascii-art/ascii-scene';

/** The 404 page: the end of the line. */
export default function NotFoundContent({ className }: { className?: string }): React.ReactElement {
  return (
    <main className={`container margin-vert--xl ${className ?? ''}`}>
      <AsciiScene show="end" className="margin-bottom--lg" />
      <h1>There is nothing at this address.</h1>
      <p>The page may have moved, or the link may be wrong.</p>
      <Link to="/">Go to the documentation</Link>
    </main>
  );
}
