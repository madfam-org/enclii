import { AsciiScene } from '@/components/ascii-art/ascii-scene'

interface EmptyStateProps {
  title: string
  description: string
  /** Nothing here (a buffer stop), or the read failed (a signal at red). */
  kind?: 'empty' | 'failed'
}

export function EmptyState({ title, description, kind = 'empty' }: EmptyStateProps) {
  return (
    <div className="ascii-frame bg-card/50 p-6 sm:p-8">
      <AsciiScene show={kind === 'failed' ? 'red' : 'end'} className="mb-6" />
      <h3 className="mb-2 text-lg font-semibold">{title}</h3>
      <p className="text-muted-foreground">{description}</p>
    </div>
  )
}
