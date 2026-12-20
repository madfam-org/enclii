import { AsciiScene } from '@/components/ascii-art/ascii-scene'
import { Button } from '@enclii/ui-components/button'

interface RouteErrorProps {
  error: Error & { digest?: string }
  reset: () => void
}

/** A module that could not load: a train held at a red signal. */
export function RouteError({ error, reset }: RouteErrorProps) {
  return (
    <div role="alert" className="mx-auto max-w-xl py-16">
      <AsciiScene show="red" train className="mb-6" />
      <h2 className="mb-2 text-xl font-bold">This page could not load.</h2>
      <p className="mb-6 text-sm text-muted-foreground">{error.message || 'Failed to load module'}</p>
      <Button onClick={reset}>Retry</Button>
    </div>
  )
}
