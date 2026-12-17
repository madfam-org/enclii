/**
 * Tests for components/providers/hetzner/*: the Storage Box list and page.
 *
 * Fixture data only (no real box): names, ids and hosts are placeholders.
 */

import React from 'react'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'

jest.mock('@/lib/provider-api', () => ({
  providerApi: {
    hetznerStorage: jest.fn(),
    operation: jest.fn(),
  },
  opsApi: { operation: jest.fn() },
}))

jest.mock('lucide-react', () => {
  const icon = (name: string) => {
    const Component = (props: Record<string, unknown>) => <span data-testid={`icon-${name}`} {...props} />
    Component.displayName = name
    return Component
  }
  const names = ['Archive', 'ArrowLeft', 'CalendarClock', 'Camera', 'KeyRound', 'RefreshCw', 'ShieldCheck', 'ShieldOff', 'UserPlus',
    'Loader2', 'CheckCircle2', 'AlertTriangle', 'X']
  return Object.fromEntries(names.map((name) => [name, icon(name)]))
})

import { providerApi } from '@/lib/provider-api'
import { StorageBoxListView } from '@/components/providers/hetzner/storage-box-list'
import { StorageBoxDetailView } from '@/components/providers/hetzner/storage-box-detail'

const mocked = providerApi as jest.Mocked<typeof providerApi>

const credential = {
  read_intake_target: 'enclii/hetzner-storage-read',
  write_intake_target: 'enclii/hetzner-storage-write',
  read_configured: true,
  write_configured: true,
}

const box = {
  id: 42,
  name: 'backups',
  status: 'active',
  storage_box_type: { name: 'bx11', size: 1000, snapshot_limit: 10, automatic_snapshot_limit: 10, subaccounts_limit: 100 },
  location: { name: 'loc-a', city: 'City A' },
  access_settings: { reachable_externally: true, samba_enabled: false, ssh_enabled: false, webdav_enabled: false },
  snapshot_plan: { max_snapshots: 10, minute: 0, hour: 3, day_of_week: null, day_of_month: null },
  protection: { delete: false },
  server: 'box-a.example.test',
  username: 'u000',
}

const usage = { used_bytes: 250, data_bytes: 200, snapshot_bytes: 50, quota_bytes: 1000, used_percent: 25 }

function detailResponse(overrides: Record<string, unknown> = {}) {
  return {
    operation: 'providers.hetzner.storage',
    status: 'succeeded',
    dry_run: true,
    warnings: ['/pgbackrest is on the box but nothing Enclii runs writes it, so whatever it holds is not being refreshed'],
    data: {
      storage_box: box,
      usage,
      snapshots: {
        available: true,
        items: [{ id: 900, name: 'auto-1', is_automatic: true, created: '2026-12-16T03:00:00Z', stats: { size: 10 } }],
        manual_count: 0,
        automatic_count: 1,
        manual_limit: 10,
        automatic_limit: 10,
        plan: box.snapshot_plan,
        latest_at: '2026-12-16T03:00:00Z',
      },
      subaccounts: { available: true, items: [], count: 0, limit: 100 },
      folders: { available: true, root: ['pgbackrest'] },
      streams: [
        {
          name: 'pgbackrest',
          folder: '/pgbackrest',
          present_on_box: true,
          writer: { kind: 'pgbackrest-repository', writes_to_box: false, detail: 'no pgBackRest repository is an sftp repository on this box' },
          freshness: { status: 'no_writer', detail: 'nothing Enclii runs writes this stream to this box' },
        },
      ],
      ssh_keys: { readable: false, detail: 'The Hetzner API cannot list or change a Storage Box’s authorized keys.' },
      operations: [],
      credential,
      ...overrides,
    },
  }
}

beforeEach(() => {
  jest.clearAllMocks()
})

describe('StorageBoxListView', () => {
  it('links each box to its own page', async () => {
    mocked.hetznerStorage.mockResolvedValue({
      operation: 'providers.hetzner.storage',
      status: 'succeeded',
      dry_run: true,
      data: {
        count: 1,
        credential,
        storage_boxes: [
          { id: 42, name: 'backups', type: 'bx11', location: 'loc-a', city: 'City A', status: 'active', protection: { delete: true }, usage },
        ],
      },
    })
    render(<StorageBoxListView />)
    const link = await screen.findByRole('link', { name: 'backups' })
    expect(link).toHaveAttribute('href', '/providers/hetzner/storage-boxes/42')
    expect(screen.getByText('On')).toBeInTheDocument()
    expect(screen.getByRole('meter')).toHaveAttribute('aria-valuenow', '25')
  })

  it('says what is missing when the read token has not been entered', async () => {
    mocked.hetznerStorage.mockResolvedValue({
      operation: 'providers.hetzner.storage',
      status: 'adapter_unconfigured',
      dry_run: true,
      warnings: ['the read-only Hetzner token (enclii/hetzner-storage-read) has not been entered'],
      next: ['enter it with `enclii secrets intake enclii/hetzner-storage-read`'],
    })
    render(<StorageBoxListView />)
    expect(await screen.findByText('Enclii cannot read the Storage Box yet')).toBeInTheDocument()
    expect(screen.getByText(/enclii secrets intake enclii\/hetzner-storage-read/)).toBeInTheDocument()
  })

  it('shows the server refusal for a caller outside tenant zero', async () => {
    mocked.hetznerStorage.mockRejectedValue(new Error('the estate surfaces answer to tenant zero only'))
    render(<StorageBoxListView />)
    expect(await screen.findByText('the estate surfaces answer to tenant zero only')).toBeInTheDocument()
  })
})

describe('StorageBoxDetailView', () => {
  it('leads with health and names the stream nobody writes', async () => {
    mocked.hetznerStorage.mockResolvedValue(detailResponse())
    render(<StorageBoxDetailView boxId="42" />)
    expect(await screen.findByText('Delete protection off')).toBeInTheDocument()
    expect(mocked.hetznerStorage).toHaveBeenCalledWith('42')
    expect(screen.getByText('Daily at 03:00 UTC, keeps 10')).toBeInTheDocument()
    expect(screen.getByText('No writer')).toBeInTheDocument()
    expect(screen.getByText(/\/pgbackrest is on the box but nothing Enclii runs writes it/)).toBeInTheDocument()
    expect(screen.getByText("No subaccounts: every writer uses the box's main account.")).toBeInTheDocument()
    expect(screen.getByText('Manual 0 of 10 · automatic 1 of 10')).toBeInTheDocument()
  })

  it('disables operations until the read-and-write token exists', async () => {
    mocked.hetznerStorage.mockResolvedValue(
      detailResponse({ credential: { ...credential, write_configured: false } })
    )
    render(<StorageBoxDetailView boxId="42" />)
    expect(await screen.findByRole('button', { name: /Take a manual snapshot/ })).toBeDisabled()
    expect(screen.getByText('enclii secrets intake enclii/hetzner-storage-write')).toBeInTheDocument()
  })

  it('applies the snapshot with the reviewed plan fingerprint', async () => {
    mocked.hetznerStorage.mockResolvedValue(detailResponse())
    mocked.operation
      .mockResolvedValueOnce({
        operation: 'providers.hetzner.storage-snapshot-apply',
        status: 'ready_to_apply',
        dry_run: true,
        summary: 'will create a manual snapshot of backups',
        data: { plan_fingerprint: 'plan-fixture-1' },
      })
      .mockResolvedValueOnce({
        operation: 'providers.hetzner.storage-snapshot-apply',
        status: 'succeeded',
        dry_run: false,
        summary: 'snapshot of backups requested through Enclii',
      })
    render(<StorageBoxDetailView boxId="42" />)
    fireEvent.click(await screen.findByRole('button', { name: /Take a manual snapshot/ }))
    fireEvent.click(await screen.findByRole('button', { name: 'Dry-run plan' }))
    expect(await screen.findByText('will create a manual snapshot of backups')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Audit reason'), { target: { value: 'before the drill' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(mocked.operation).toHaveBeenCalledTimes(2))
    expect(mocked.operation.mock.calls[0]).toEqual([
      'hetzner',
      'storage-snapshot-apply',
      { dry_run: true, args: { target: '42' } },
    ])
    expect(mocked.operation.mock.calls[1]).toEqual([
      'hetzner',
      'storage-snapshot-apply',
      { dry_run: false, reason: 'before the drill', args: { target: '42', expect_plan: 'plan-fixture-1' } },
    ])
  })

  it('plans and applies a snapshot plan from the form, sending what was reviewed', async () => {
    mocked.hetznerStorage.mockResolvedValue(detailResponse())
    mocked.operation
      .mockResolvedValueOnce({
        operation: 'providers.hetzner.storage-snapshot-plan-apply',
        status: 'ready_to_apply',
        dry_run: true,
        summary: 'will change the snapshot plan of backups',
        data: { plan_fingerprint: 'plan-fixture-3' },
      })
      .mockResolvedValueOnce({
        operation: 'providers.hetzner.storage-snapshot-plan-apply',
        status: 'succeeded',
        dry_run: false,
        summary: 'snapshot plan of backups set through Enclii',
      })
    render(<StorageBoxDetailView boxId="42" />)
    fireEvent.click(await screen.findByRole('button', { name: /Change the snapshot plan/ }))

    // Prefilled from the current plan: daily at 03:00, keeping 10.
    expect(screen.getByLabelText('Automatic snapshots to keep')).toHaveValue('10')
    expect(screen.getByRole('radio', { name: 'Daily' })).toBeChecked()

    fireEvent.click(screen.getByRole('radio', { name: 'Weekly' }))
    fireEvent.change(screen.getByLabelText('Day'), { target: { value: '7' } })
    fireEvent.change(screen.getByLabelText('Hour (UTC)'), { target: { value: '2' } })
    fireEvent.change(screen.getByLabelText('Minute'), { target: { value: '30' } })
    fireEvent.change(screen.getByLabelText('Automatic snapshots to keep'), { target: { value: '4' } })
    expect(screen.getByText('Weekly on Sunday at 02:30 UTC, keeps 4')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Dry-run plan' }))
    expect(await screen.findByText('will change the snapshot plan of backups')).toBeInTheDocument()
    expect(screen.getByLabelText('Automatic snapshots to keep')).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Audit reason'), { target: { value: 'weekly is enough' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(mocked.operation).toHaveBeenCalledTimes(2))
    const args = { target: '42', max_snapshots: '4', hour: '2', minute: '30', day_of_week: '7' }
    expect(mocked.operation.mock.calls[0]).toEqual(['hetzner', 'storage-snapshot-plan-apply', { dry_run: true, args }])
    expect(mocked.operation.mock.calls[1]).toEqual([
      'hetzner',
      'storage-snapshot-plan-apply',
      { dry_run: false, reason: 'weekly is enough', args: { ...args, expect_plan: 'plan-fixture-3' } },
    ])
  })

  it('will not plan an incomplete snapshot plan', async () => {
    mocked.hetznerStorage.mockResolvedValue(detailResponse({ storage_box: { ...box, snapshot_plan: null } }))
    render(<StorageBoxDetailView boxId="42" />)
    fireEvent.click(await screen.findByRole('button', { name: /Enable automatic snapshots/ }))
    fireEvent.change(screen.getByLabelText('Automatic snapshots to keep'), { target: { value: '11' } })
    expect(screen.getByText('Keep between 1 and 10 snapshots.')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Automatic snapshots to keep'), { target: { value: '7' } })
    fireEvent.change(screen.getByLabelText('Hour (UTC)'), { target: { value: '24' } })
    expect(screen.getByText('The time is hours 0 to 23 and minutes 0 to 59, in UTC.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Dry-run plan' })).toBeDisabled()
    expect(mocked.operation).not.toHaveBeenCalled()
  })

  it('shows a measured write and enrolls a writer for a stream nobody writes', async () => {
    const writtenAt = new Date(Date.now() - 2 * 3600_000).toISOString()
    mocked.hetznerStorage.mockResolvedValue(
      detailResponse({
        streams: [
          {
            name: 'pgbackrest',
            folder: '/pgbackrest',
            present_on_box: true,
            writer: { kind: 'storage-box-subaccount', writes_to_box: false, detail: 'no writer is enrolled for this stream on this box' },
            freshness: { status: 'no_writer', detail: 'nothing Enclii runs writes this stream to this box' },
            enrollment: { enrollable: true, enrolled: false },
          },
          {
            name: 'cluster-state',
            folder: '/cluster-state',
            present_on_box: true,
            writer: { kind: 'storage-box-subaccount', writes_to_box: true, detail: 'the CronJob writes to subaccount u000-sub2' },
            freshness: { status: 'fresh', detail: 'the writer reported a successful write 2h ago', last_write_at: writtenAt, wrote: 'k3s-20261216.tar.gz' },
            enrollment: { enrollable: true, enrolled: true, subaccount: { id: 2, username: 'u000-sub2' } },
          },
        ],
      })
    )
    mocked.operation.mockResolvedValueOnce({
      operation: 'providers.hetzner.storage-writer-apply',
      status: 'ready_to_apply',
      dry_run: true,
      summary: 'will create subaccount enclii-pgbackrest on backups with home /pgbackrest and enroll the pgbackrest writer',
      data: { plan_fingerprint: 'plan-fixture-5' },
    })
    render(<StorageBoxDetailView boxId="42" />)
    expect(await screen.findByText('Fresh')).toBeInTheDocument()
    expect(screen.getByText('Last write 2 h ago')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Enroll the cluster-state writer' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Enroll the pgbackrest writer' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Dry-run plan' }))
    expect(await screen.findByText(/will create subaccount enclii-pgbackrest/)).toBeInTheDocument()
    expect(mocked.operation.mock.calls[0]).toEqual([
      'hetzner',
      'storage-writer-apply',
      { dry_run: true, args: { target: '42', stream: 'pgbackrest' } },
    ])
  })

  it('offers no apply when the plan is a refusal', async () => {
    mocked.hetznerStorage.mockResolvedValue(detailResponse())
    mocked.operation.mockResolvedValueOnce({
      operation: 'providers.hetzner.storage-snapshot-apply',
      status: 'snapshot_limit_reached',
      dry_run: true,
      summary: 'Storage Box 42 already holds 10 of 10 manual snapshots; nothing was planned',
    })
    render(<StorageBoxDetailView boxId="42" />)
    fireEvent.click(await screen.findByRole('button', { name: /Take a manual snapshot/ }))
    fireEvent.click(await screen.findByRole('button', { name: 'Dry-run plan' }))
    expect(await screen.findByText(/already holds 10 of 10 manual snapshots/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Audit reason')).not.toBeInTheDocument()
  })
})
