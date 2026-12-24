import { RefreshCw } from 'lucide-react'
import { Spinner } from '@/components/ascii-art/spinner'
import { cn } from '@/lib/utils'

/** The icon of a refresh control: an arrow at rest, the character spinner while it runs. */
export function RefreshIcon({ spinning, className }: { spinning: boolean; className?: string }) {
  return (
    <span aria-hidden="true" className={cn('inline-flex size-4 shrink-0 items-center justify-center', className)}>
      {spinning ? <Spinner size="sm" className="text-current" /> : <RefreshCw className="size-4" />}
    </span>
  )
}
