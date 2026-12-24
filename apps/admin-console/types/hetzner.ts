// Shapes of providers.hetzner.storage as Switchyard returns them
// (apps/switchyard-api/internal/api/operator_provider_hetzner_storage.go).
// Every field comes from the API at runtime; nothing here names a box.

export type StorageBoxUsage = {
  used_bytes: number
  data_bytes: number
  snapshot_bytes: number
  quota_bytes: number
  used_percent?: number
}

export type StorageBoxSummary = {
  id: number
  name: string
  type: string
  location: string
  city?: string
  status: string
  protection: { delete: boolean }
  usage: StorageBoxUsage
  created?: string
}

export type HetznerAccessSettings = {
  reachable_externally: boolean
  samba_enabled: boolean
  ssh_enabled: boolean
  webdav_enabled: boolean
  zfs_enabled?: boolean
  readonly?: boolean
}

export type HetznerSnapshotPlan = {
  max_snapshots: number
  minute: number
  hour: number
  day_of_week: number | null
  day_of_month: number | null
}

export type HetznerStorageBox = {
  id: number
  name: string
  status: string
  storage_box_type: {
    name: string
    description?: string
    size: number
    snapshot_limit: number | null
    automatic_snapshot_limit: number | null
    subaccounts_limit: number
  }
  location: { name: string; city?: string; country?: string }
  access_settings: HetznerAccessSettings
  snapshot_plan: HetznerSnapshotPlan | null
  protection: { delete: boolean }
  server: string | null
  username: string | null
  created?: string
}

export type HetznerSnapshot = {
  id: number
  name: string
  description?: string
  is_automatic: boolean
  created: string
  stats: { size: number; size_filesystem?: number }
}

export type HetznerSubaccount = {
  id: number
  name?: string
  username: string
  home_directory: string
  description?: string
  access_settings: HetznerAccessSettings
}

export type StreamFreshness = 'fresh' | 'stale' | 'no_writer' | 'unmeasured' | 'unknown'

export type StorageBoxStream = {
  name: string
  folder: string
  present_on_box?: boolean
  writer: { kind: string; writes_to_box?: boolean; detail?: string }
  freshness: {
    status: StreamFreshness
    detail: string
    // Measured from the writer's own report of its last successful write.
    last_write_at?: string
    age_hours?: number
    max_age_hours?: number
    wrote?: string
    last_run?: { at: string; succeeded: boolean; skipped?: string }
  }
  // Present for the streams Enclii can enroll a writer for.
  enrollment?: {
    enrollable: boolean
    enrolled: boolean
    state?: string
    detail?: string
    enrolled_at?: string
    subaccount?: { id: number; username: string }
  }
}

export type HetznerCredentialState = {
  read_intake_target: string
  write_intake_target: string
  read_configured: boolean
  write_configured: boolean
}

export type StorageBoxDetail = {
  storage_box: HetznerStorageBox
  usage: StorageBoxUsage
  snapshots: {
    available: boolean
    error?: string
    items?: HetznerSnapshot[]
    manual_count?: number
    automatic_count?: number
    manual_limit: number | null
    automatic_limit: number | null
    plan: HetznerSnapshotPlan | null
    latest_at?: string
  }
  subaccounts: {
    available: boolean
    error?: string
    items?: HetznerSubaccount[]
    count?: number
    limit: number
  }
  folders: { available: boolean; error?: string; root?: string[] }
  streams: StorageBoxStream[]
  ssh_keys: { readable: boolean; detail: string }
  operations: Array<{ action: string; label: string; available: boolean }>
  credential: HetznerCredentialState
}

export type StorageBoxList = {
  storage_boxes: StorageBoxSummary[]
  count: number
  credential: HetznerCredentialState
}
