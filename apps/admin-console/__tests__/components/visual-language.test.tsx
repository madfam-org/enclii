/**
 * Dispatch's own pieces of the ASCII language (DESIGN.md): its states are
 * scenes, and text beside them always says the outcome.
 */

import { fireEvent, render, screen } from '@testing-library/react'

import { EmptyState } from '@/components/empty-state'
import { UsageMeter } from '@/components/providers/hetzner/parts'
import { RefreshIcon } from '@/components/refresh-icon'
import { RouteError } from '@/components/route-error'

const lamps = (container: HTMLElement) => container.querySelectorAll('.ascii-lit')

describe('EmptyState', () => {
  it('lights nothing where there is nothing', () => {
    const { container } = render(<EmptyState title="No volumes" description="None yet." />)
    expect(screen.getByText('No volumes')).toBeInTheDocument()
    expect(lamps(container)).toHaveLength(0)
  })

  it('shows a red signal where the read failed', () => {
    const { container } = render(<EmptyState kind="failed" title="Longhorn unavailable" description="HTTP 502" />)
    expect(screen.getByText('HTTP 502')).toBeInTheDocument()
    expect(lamps(container)).toHaveLength(1)
    expect(lamps(container)[0]).toHaveClass('ascii-lamp-red')
  })
})

describe('RouteError', () => {
  it('names the problem and retries', () => {
    const reset = jest.fn()
    render(<RouteError error={new Error('Switchyard answered HTTP 502')} reset={reset} />)
    expect(screen.getByRole('alert')).toHaveTextContent('Switchyard answered HTTP 502')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(reset).toHaveBeenCalledTimes(1)
  })
})

describe('RefreshIcon', () => {
  it('is the character spinner only while it runs', () => {
    const { container, rerender } = render(<RefreshIcon spinning />)
    expect(container.querySelector('.ascii-spinner')).not.toBeNull()
    rerender(<RefreshIcon spinning={false} />)
    expect(container.querySelector('.ascii-spinner')).toBeNull()
  })
})

describe('UsageMeter', () => {
  it('draws data and snapshots with a glyph each, in one bar of fixed width', () => {
    render(
      <UsageMeter
        usage={{ used_bytes: 750, data_bytes: 500, snapshot_bytes: 250, quota_bytes: 1000, used_percent: 75 }}
      />
    )
    const meter = screen.getByRole('meter', { name: 'Share of the quota in use' })
    expect(meter).toHaveAttribute('aria-valuenow', '75')
    expect(meter.textContent).toBe(`[${'#'.repeat(16)}${'+'.repeat(8)}${'.'.repeat(8)}]`)
  })
})
