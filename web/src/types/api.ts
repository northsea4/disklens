export type ActionType = 'keep' | 'backup_then_trash' | 'trash' | 'command'

export type SnapshotScope = 'full' | 'targeted'

export interface DiskUsage {
  path: string
  fs_type: string
  total_bytes: number
  used_bytes: number
  free_bytes: number
  used_pct: number
}

export interface SnapshotMeta {
  id: string
  file_path: string
  created_at: string
  root_used_bytes: number
  root_free_bytes: number
  root_used_pct: number
  scanned_phys: number
  total_files: number
  scope?: SnapshotScope
  targets?: string[]
}

export interface OverviewResponse {
  hostname: string
  home_dir: string
  app_version?: string
  app_commit?: string
  root_disk: DiskUsage
  external_volumes: DiskUsage[]
  fda: {
    granted: boolean
    checked: string[]
    denied: string[]
  }
  apfs_snapshots: string[]
  running_apps: string[]
  latest_snapshot: SnapshotMeta | null
  default_snapshot_id?: string
  latest_full_snapshot?: SnapshotMeta | null
  snapshots: SnapshotMeta[]
  config: {
    backup_root?: string
    project_roots?: string[]
    max_snapshots: number
  }
  lan_mode: boolean
}

export interface ReviewItem {
  id: string
  rule_id?: string
  source: 'builtin' | 'artifact' | 'orphan' | 'agent' | 'targeted'
  title: string
  category: string
  risk: 'safe' | 'review' | 'backup' | 'redline'
  re_download_cost: 'zero' | 'low' | 'high' | 'irreplaceable'
  action_mode: 'trash' | 'cli_direct' | 'backup_recommended' | 'redline'
  default_action: ActionType
  path: string
  paths?: string[]
  command?: string
  explain: string
  localized_name?: string
  running_warnings?: string[]
  phys_bytes: number
  delta_bytes: number
  files: number
  mtime: string
  ignored: boolean
  ignore_rule?: string
  ignore_reason?: string
  wake_reason?: string
  exists_on_disk: boolean
  handled: boolean
  handled_at?: string
  handled_action?: string
  archive_path?: string
}

export interface GrowthDir {
  path: string
  phys_bytes: number
  delta_bytes: number
  files: number
  mtime: string
  depth: number
}

export interface HistoryEntry {
  id: string
  rule_id?: string
  title: string
  action: ActionType
  path: string
  paths?: string[]
  phys_bytes: number
  executed_at: string
  archive_path?: string
  sha256?: string
  restore_path?: string
  command?: string
  status: 'completed' | 'failed'
  error?: string
  exists_on_disk: boolean
}

export interface ItemsResponse {
  needs_scan: boolean
  snapshot_id?: string
  previous_snapshot_id?: string
  snapshot_created_at?: string
  snapshot_scope?: SnapshotScope
  snapshot_targets?: string[]
  items: ReviewItem[]
  growth_dirs: GrowthDir[]
  history: HistoryEntry[]
  stats: {
    pending_count: number
    ignored_count: number
    watchdog_count: number
    handled_count: number
    safe_bytes: number
    review_bytes: number
    ignored_bytes: number
  }
}

export interface PlanEntry {
  id: string
  rule_id?: string
  source?: string
  title: string
  category?: string
  action: ActionType
  action_mode?: string
  risk?: string
  re_download_cost?: string
  path: string
  paths?: string[]
  command?: string
  phys_bytes: number
  delta_bytes?: number
}

export interface CleanupPlan {
  version: number
  updated_at: string
  snapshot_id?: string
  backup_root?: string
  items: PlanEntry[]
}

export interface IgnoreRule {
  match: string
  type: 'exact' | 'glob' | 'rule_id'
  reason?: string
  warn_above_gb?: number
  warn_growth_gb?: number
  created_at?: string
}

export interface IgnoreResponse {
  ignore: IgnoreRule[]
  scan_exclude: string[]
  scan_include: string[]
}
