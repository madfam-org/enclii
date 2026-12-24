'use client';

import { useEffect } from 'react';
import { GeistMono } from 'geist/font/mono';
import './globals.css';
import './ascii.css';
import { AsciiScene } from '@/components/ascii-art/ascii-scene';

interface GlobalErrorProps {
  error: Error & { digest?: string };
  reset: () => void;
}

/**
 * Global Error Boundary - catches errors in root layout
 * This is the last line of defense for uncaught errors.
 * It replaces the root layout, so it brings its own html and body tags, font
 * and stylesheets. The theme provider is gone too, so it is always the night
 * scheme.
 */
export default function GlobalError({ error, reset }: GlobalErrorProps) {
  useEffect(() => {
    // Log critical error for observability
    console.error('Critical application error:', {
      message: error.message,
      digest: error.digest,
      stack: error.stack,
    });
  }, [error]);

  return (
    <html lang="en" className={`${GeistMono.variable} dark`}>
      <body className="bg-background font-mono text-foreground antialiased">
        <div className="flex min-h-screen items-center justify-center px-4">
          <div className="w-full max-w-xl">
            <AsciiScene show="red" train className="mb-8" />
            <h1 className="mb-2 text-2xl font-bold">Application Error</h1>
            <p className="mb-6 text-muted-foreground">
              A critical error occurred. Please refresh the page or try again later.
            </p>
            {error.digest && <p className="mb-6 text-xs text-muted-foreground">Error ID: {error.digest}</p>}
            <div className="flex flex-col gap-3 sm:flex-row">
              <button
                onClick={reset}
                className="min-h-[44px] bg-primary px-4 py-2 text-sm font-medium text-primary-foreground hover:bg-primary/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
              >
                Try again
              </button>
              <button
                onClick={() => (window.location.href = '/')}
                className="min-h-[44px] border border-input px-4 py-2 text-sm font-medium hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
              >
                Go home
              </button>
            </div>
          </div>
        </div>
      </body>
    </html>
  );
}
