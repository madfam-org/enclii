'use client';

import { useEffect } from 'react';
import { Button } from '@enclii/ui-components/button';
import { AsciiScene } from '@/components/ascii-art/ascii-scene';

interface ErrorProps {
  error: Error & { digest?: string };
  reset: () => void;
}

/**
 * Error Boundary for Dispatch app-level errors
 * Catches and displays errors that occur within the app routes
 */
export default function Error({ error, reset }: ErrorProps) {
  useEffect(() => {
    // Log error for observability
    console.error('Dispatch application error:', {
      message: error.message,
      digest: error.digest,
      stack: error.stack,
    });
  }, [error]);

  return (
    <div className="flex min-h-screen items-center justify-center px-4">
      <div className="w-full max-w-xl">
        <AsciiScene show="red" train className="mb-8" />
        <h1 className="mb-2 text-2xl font-bold">Something went wrong</h1>
        <p className="mb-6 text-muted-foreground">
          {error.message || 'An unexpected error occurred. Please try again.'}
        </p>
        {error.digest && <p className="mb-6 text-xs text-muted-foreground">Error ID: {error.digest}</p>}
        <div className="flex flex-col gap-3 sm:flex-row">
          <Button onClick={reset}>Try again</Button>
          <Button variant="outline" onClick={() => (window.location.href = '/')}>
            Go home
          </Button>
        </div>
      </div>
    </div>
  );
}
