import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertTriangle,
  CheckSquare,
  Crosshair,
  History,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldCheck,
  Sparkles,
  Terminal,
  Wifi,
  X,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToastViewport, type ToastMessage } from '@/components/ui/toast'
import { OverviewKpis } from '@/components/OverviewKpis'
import { ReviewItemCard } from '@/components/ReviewItemCard'
import { FloatingDock } from '@/components/FloatingDock'
import { ExportPlanModal } from '@/components/ExportPlanModal'
import { IgnoreDialog, type IgnoreTarget } from '@/components/IgnoreDialog'
import { GrowthTrendTab } from '@/components/GrowthTrendTab'
import { IgnoredTab } from '@/components/IgnoredTab'
import { HandledTab } from '@/components/HandledTab'
import { cn, findMatchingVolume, formatBytes, formatDateTime } from '@/lib/utils'
import type {
  ActionType,
  CleanupPlan,
  IgnoreRule,
  ItemsResponse,
  OverviewResponse,
  PlanEntry,
  SnapshotMeta,
  SnapshotScope,
} from '@/types/api'

const DRAFT_STORAGE_KEY = 'disklens.review.draft.v1'

interface LocalDraft {
  snapshotId: string
  savedAt: string
  decisions: Record<string, ActionType>
  backupRoot: string
}

function readLocalDraft(): LocalDraft | null {
  try {
    const raw = window.localStorage.getItem(DRAFT_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<LocalDraft>
    if (typeof parsed.snapshotId !== 'string' || !parsed.decisions || typeof parsed.decisions !== 'object') {
      return null
    }
    return {
      snapshotId: parsed.snapshotId,
      savedAt: typeof parsed.savedAt === 'string' ? parsed.savedAt : '',
      decisions: parsed.decisions as Record<string, ActionType>,
      backupRoot: typeof parsed.backupRoot === 'string' ? parsed.backupRoot : '',
    }
  } catch {
    return null
  }
}

function clearLocalDraft() {
  try {
    window.localStorage.removeItem(DRAFT_STORAGE_KEY)
  } catch {
    // Ignore storage quota/privacy mode errors
  }
}

function getSnapshotScope(s?: SnapshotMeta | null): SnapshotScope {
  return s?.scope === 'targeted' ? 'targeted' : 'full'
}

function formatSnapshotTargets(targets?: string[]): string {
  if (!targets || targets.length === 0) return ''
  if (targets.length === 1) return targets[0]
  return `${targets[0]} 等 ${targets.length} 项`
}

function formatSnapshotOptionLabel(s: SnapshotMeta): string {
  const timeStr = formatDateTime(s.created_at)
  const sizeStr = formatBytes(s.scanned_phys)
  if (getSnapshotScope(s) === 'targeted') {
    const targetSummary = formatSnapshotTargets(s.targets)
    return targetSummary
      ? `定向扫描 · ${targetSummary} · ${timeStr} (${sizeStr})`
      : `定向扫描 · ${timeStr} (${sizeStr})`
  }
  return `全盘扫描 · ${timeStr} (${sizeStr})`
}

function readSnapshotFromURL(): string {
  try {
    return new URLSearchParams(window.location.search).get('snapshot')?.trim() ?? ''
  } catch {
    return ''
  }
}

function syncSnapshotToURL(snapshotId: string | null) {
  try {
    const url = new URL(window.location.href)
    if (snapshotId) {
      url.searchParams.set('snapshot', snapshotId)
    } else {
      url.searchParams.delete('snapshot')
    }
    window.history.replaceState({}, '', url.pathname + url.search + url.hash)
  } catch {
    // Ignore history API restrictions
  }
}

function buildItemsUrl(snapshotId?: string): string {
  return snapshotId ? `/api/items?snapshot=${encodeURIComponent(snapshotId)}` : '/api/items'
}

async function apiFetch<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
  })
  const text = await res.text()
  let parsed: Record<string, unknown> | null = null
  if (text) {
    try {
      parsed = JSON.parse(text) as Record<string, unknown>
    } catch {
      parsed = null
    }
  }
  if (!res.ok) {
    const errMsg = typeof parsed?.error === 'string' && parsed.error ? parsed.error : text.trim()
    throw new Error(errMsg || `请求失败 (${res.status})`)
  }
  return (parsed ?? {}) as T
}

export default function App() {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [itemsData, setItemsData] = useState<ItemsResponse | null>(null)
  const [selectedSnapshotId, setSelectedSnapshotId] = useState('')
  const [missingSnapshotId, setMissingSnapshotId] = useState<string | null>(null)
  const [serverPlanItems, setServerPlanItems] = useState<PlanEntry[]>([])
  const [ignoreRules, setIgnoreRules] = useState<IgnoreRule[]>([])
  const [scanExcludes, setScanExcludes] = useState<string[]>([])
  const [scanInclude, setScanInclude] = useState<string[]>([])
  const [decisions, setDecisions] = useState<Record<string, ActionType>>({})
  const [savedDecisions, setSavedDecisions] = useState<Record<string, ActionType>>({})
  const [backupRoot, setBackupRoot] = useState('')
  const [savedBackupRoot, setSavedBackupRoot] = useState('')
  const [search, setSearch] = useState('')
  const [riskFilter, setRiskFilter] = useState<'all' | 'safe' | 'review' | 'backup' | 'redline'>('all')
  const [categoryFilter, setCategoryFilter] = useState('all')
  const [decisionFilter, setDecisionFilter] = useState<
    'all' | 'selected' | 'trash' | 'backup_then_trash' | 'command' | 'keep'
  >('all')
  const [sortBy, setSortBy] = useState<'size_desc' | 'delta_desc' | 'mtime_asc' | 'risk_group'>('size_desc')
  const [activeTab, setActiveTab] = useState('pending')
  const [ignoreTarget, setIgnoreTarget] = useState<IgnoreTarget | null>(null)
  const [exportOpen, setExportOpen] = useState(false)
  const [clearConfirmOpen, setClearConfirmOpen] = useState(false)
  const [isFilterStuck, setIsFilterStuck] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [configMutating, setConfigMutating] = useState(false)
  const [lastSavedAt, setLastSavedAt] = useState('')
  const [toasts, setToasts] = useState<ToastMessage[]>([])
  const filterSentinelRef = useRef<HTMLDivElement | null>(null)
  const selectedSnapshotIdRef = useRef('')

  const pushToast = useCallback((title: string, detail?: string, tone: ToastMessage['tone'] = 'success') => {
    const id = Date.now() + Math.floor(Math.random() * 1000)
    setToasts((prev) => [...prev, { id, title, detail, tone }])
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id))
    }, 5000)
  }, [])

  const loadAll = useCallback(
    async (opts?: { requestedSnapshotId?: string; fromUrl?: boolean }) => {
      setLoading(true)
      try {
        const [ov, planResp, ignResp] = await Promise.all([
          apiFetch<OverviewResponse>('/api/overview'),
          apiFetch<CleanupPlan>('/api/plan'),
          apiFetch<{ ignore: IgnoreRule[]; scan_exclude: string[]; scan_include?: string[] }>('/api/ignore'),
        ])
        setOverview(ov)
        setIgnoreRules(ignResp.ignore ?? [])
        setScanExcludes(ignResp.scan_exclude ?? [])
        setScanInclude(ignResp.scan_include ?? [])
        setLastSavedAt(planResp.updated_at ?? '')
        setServerPlanItems(planResp.items ?? [])

        let nextBackupRoot = ''
        if (planResp.backup_root) {
          nextBackupRoot = planResp.backup_root
        } else if (ov.config.backup_root) {
          nextBackupRoot = ov.config.backup_root
        } else if (!planResp.updated_at && (ov.external_volumes ?? []).length > 0) {
          nextBackupRoot = ov.external_volumes[0].path
        }
        setBackupRoot(nextBackupRoot)
        setSavedBackupRoot(nextBackupRoot)

        const snapshots = ov.snapshots ?? []
        const defaultSnapId = ov.default_snapshot_id || ov.latest_snapshot?.id || snapshots[0]?.id || ''
        const requested = (opts?.requestedSnapshotId ?? '').trim()

        let resolvedId = defaultSnapId
        if (requested) {
          const exists = snapshots.some((s) => s.id === requested)
          if (exists) {
            resolvedId = requested
            setMissingSnapshotId(null)
          } else if (opts?.fromUrl) {
            setMissingSnapshotId(requested)
            setSelectedSnapshotId('')
            selectedSnapshotIdRef.current = ''
            setItemsData(null)
            setDecisions({})
            setSavedDecisions({})
            return
          } else {
            resolvedId = defaultSnapId
            setMissingSnapshotId(null)
            syncSnapshotToURL(resolvedId || null)
            pushToast(
              '原快照已不在历史记录中',
              resolvedId ? '已自动切换至最新快照' : '当前暂无可用快照',
              'info',
            )
          }
        } else {
          setMissingSnapshotId(null)
        }

        const itResp = await apiFetch<ItemsResponse>(buildItemsUrl(resolvedId || undefined))
        const finalSnapId = itResp.snapshot_id || resolvedId
        setSelectedSnapshotId(finalSnapId)
        selectedSnapshotIdRef.current = finalSnapId
        setItemsData(itResp)
        if (finalSnapId) {
          syncSnapshotToURL(finalSnapId)
        }

        const savedMapById: Record<string, ActionType> = {}
        const savedMapByPath: Record<string, ActionType> = {}
        for (const entry of planResp.items ?? []) {
          savedMapById[entry.id] = entry.action
          if (entry.path) {
            savedMapByPath[entry.path] = entry.action
          }
        }
        const nextDecisions: Record<string, ActionType> = {}
        for (const item of itResp.items ?? []) {
          if (item.risk === 'redline' || item.action_mode === 'redline') {
            nextDecisions[item.id] = 'keep'
          } else {
            nextDecisions[item.id] =
              savedMapById[item.id] ?? (item.path ? savedMapByPath[item.path] : undefined) ?? 'keep'
          }
        }
        setDecisions(nextDecisions)
        setSavedDecisions(nextDecisions)

        // Restore unsaved local draft only if it matches the exact snapshot and server plan timestamp
        const draft = readLocalDraft()
        const snapId = itResp.snapshot_id ?? ''
        const serverSavedAt = planResp.updated_at ?? ''
        if (draft && snapId && draft.snapshotId === snapId && draft.savedAt === serverSavedAt) {
          const merged: Record<string, ActionType> = { ...nextDecisions }
          let restoredChanges = 0
          for (const item of itResp.items ?? []) {
            if (item.risk === 'redline' || item.action_mode === 'redline') continue
            const draftAct = draft.decisions[item.id]
            if (draftAct && draftAct !== merged[item.id]) {
              merged[item.id] = draftAct
              restoredChanges++
            }
          }
          const backupChanged = draft.backupRoot !== nextBackupRoot
          const restoredBackup = backupChanged ? draft.backupRoot : nextBackupRoot
          if (restoredChanges > 0 || backupChanged) {
            setDecisions(merged)
            setBackupRoot(restoredBackup)
            const detail =
              restoredChanges > 0
                ? `保留了 ${restoredChanges} 项本地勾选记录`
                : '保留了上次选择的冷备目标卷'
            pushToast('已恢复上次未保存草稿', detail, 'info')
          }
        }
      } catch (err) {
        pushToast('加载失败', err instanceof Error ? err.message : String(err), 'error')
      } finally {
        setLoading(false)
      }
    },
    [pushToast],
  )

  const refreshMetaPreservingDraft = useCallback(
    async (options?: {
      prevHiddenIgnoredIds?: Set<string>
      prevDecisions?: Record<string, ActionType>
    }): Promise<{ resetCount: number }> => {
      try {
        const activeSnapId = selectedSnapshotIdRef.current || undefined
        const [ov, ignResp] = await Promise.all([
          apiFetch<OverviewResponse>('/api/overview'),
          apiFetch<{ ignore: IgnoreRule[]; scan_exclude: string[]; scan_include?: string[] }>('/api/ignore'),
        ])
        const snapshots = ov.snapshots ?? []
        const stillExists = Boolean(activeSnapId && snapshots.some((s) => s.id === activeSnapId))
        const targetSnapId = stillExists
          ? activeSnapId
          : ov.default_snapshot_id || ov.latest_snapshot?.id || snapshots[0]?.id || undefined

        const itResp = await apiFetch<ItemsResponse>(buildItemsUrl(targetSnapId))
        const finalSnapId = itResp.snapshot_id || targetSnapId || ''
        setOverview(ov)
        setItemsData(itResp)
        setSelectedSnapshotId(finalSnapId)
        selectedSnapshotIdRef.current = finalSnapId
        if (finalSnapId && !stillExists) {
          syncSnapshotToURL(finalSnapId)
        }
        setIgnoreRules(ignResp.ignore ?? [])
        setScanExcludes(ignResp.scan_exclude ?? [])
        setScanInclude(ignResp.scan_include ?? [])

        const newlyHiddenIgnoredIds = new Set<string>()
        let resetCount = 0
        if (options?.prevHiddenIgnoredIds) {
          for (const item of itResp.items ?? []) {
            if (item.ignored && !item.wake_reason && !options.prevHiddenIgnoredIds.has(item.id)) {
              newlyHiddenIgnoredIds.add(item.id)
              if (!item.handled && (options.prevDecisions?.[item.id] ?? 'keep') !== 'keep') {
                resetCount++
              }
            }
          }
        }

        setDecisions((prev) => {
          const next: Record<string, ActionType> = {}
          for (const item of itResp.items ?? []) {
            if (
              item.risk === 'redline' ||
              item.action_mode === 'redline' ||
              newlyHiddenIgnoredIds.has(item.id)
            ) {
              next[item.id] = 'keep'
            } else {
              next[item.id] = prev[item.id] ?? 'keep'
            }
          }
          return next
        })
        return { resetCount }
      } catch (err) {
        pushToast('刷新状态失败', err instanceof Error ? err.message : String(err), 'error')
        return { resetCount: 0 }
      }
    },
    [pushToast],
  )

  useEffect(() => {
    // Strip ?token=... from address bar once cookie has been set by the server (preserving ?snapshot= and other params)
    if (window.location.search.includes('token=')) {
      const url = new URL(window.location.href)
      url.searchParams.delete('token')
      window.history.replaceState({}, '', url.pathname + url.search + url.hash)
    }
    const urlSnapshot = readSnapshotFromURL()
    void loadAll({
      requestedSnapshotId: urlSnapshot || undefined,
      fromUrl: Boolean(urlSnapshot),
    })
  }, [loadAll])

  const allItems = itemsData?.items ?? []

  const ignoreRuleMap = useMemo(() => {
    const m = new Map<string, IgnoreRule>()
    for (const r of ignoreRules) {
      m.set(r.match, r)
    }
    return m
  }, [ignoreRules])

  const isDirty = useMemo(() => {
    if (backupRoot !== savedBackupRoot) return true
    for (const it of allItems) {
      if (it.handled) continue
      const cur = decisions[it.id] ?? 'keep'
      const saved = savedDecisions[it.id] ?? 'keep'
      if (cur !== saved) return true
    }
    return false
  }, [allItems, backupRoot, decisions, savedBackupRoot, savedDecisions])

  useEffect(() => {
    if (loading || !itemsData?.snapshot_id) return
    if (!isDirty) {
      clearLocalDraft()
      return
    }
    const snapId = itemsData.snapshot_id
    try {
      const payload: LocalDraft = {
        snapshotId: snapId,
        savedAt: lastSavedAt,
        decisions,
        backupRoot,
      }
      window.localStorage.setItem(DRAFT_STORAGE_KEY, JSON.stringify(payload))
    } catch {
      // Ignore storage errors
    }
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [backupRoot, decisions, isDirty, itemsData?.snapshot_id, lastSavedAt, loading])

  useEffect(() => {
    const mq = window.matchMedia('(min-width: 768px)')
    const updateStuck = () => {
      const el = filterSentinelRef.current
      if (!el || activeTab !== 'pending' || !mq.matches) {
        setIsFilterStuck(false)
        return
      }
      setIsFilterStuck(el.getBoundingClientRect().top < 56)
    }
    updateStuck()
    window.addEventListener('scroll', updateStuck, { passive: true })
    window.addEventListener('resize', updateStuck, { passive: true })
    return () => {
      window.removeEventListener('scroll', updateStuck)
      window.removeEventListener('resize', updateStuck)
    }
  }, [activeTab])

  // Partition into Pending (including woken-up ignored items sorted to top) and Ignored (all ignored items, sorted by phys_bytes)
  const { pendingItems, ignoredItems } = useMemo(() => {
    const pending: typeof allItems = []
    const ignored: typeof allItems = []
    for (const it of allItems) {
      if (it.handled) continue
      if (it.ignored) {
        ignored.push(it)
      }
      if (!it.ignored || it.wake_reason) {
        pending.push(it)
      }
    }
    // Float Bloat Watchdog alerts to top of pending
    pending.sort((a, b) => {
      const aw = a.wake_reason ? 1 : 0
      const bw = b.wake_reason ? 1 : 0
      if (aw !== bw) return bw - aw
      return b.phys_bytes - a.phys_bytes
    })
    return { pendingItems: pending, ignoredItems: ignored }
  }, [allItems])

  const riskCounts = useMemo(() => {
    const counts = { all: pendingItems.length, safe: 0, review: 0, backup: 0, redline: 0 }
    for (const it of pendingItems) {
      if (it.risk === 'safe') counts.safe++
      else if (it.risk === 'review') counts.review++
      else if (it.risk === 'backup') counts.backup++
      else if (it.risk === 'redline') counts.redline++
    }
    return counts
  }, [pendingItems])

  const categoryEntries = useMemo(() => {
    const map = new Map<string, number>()
    for (const it of pendingItems) {
      const cat = it.category?.trim()
      if (!cat) continue
      map.set(cat, (map.get(cat) ?? 0) + 1)
    }
    return [...map.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0], 'zh-CN'))
  }, [pendingItems])

  useEffect(() => {
    if (categoryFilter === 'all') return
    if (!categoryEntries.some(([cat]) => cat === categoryFilter)) {
      setCategoryFilter('all')
    }
  }, [categoryEntries, categoryFilter])

  const filteredPending = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = pendingItems.filter((it) => {
      if (riskFilter !== 'all' && it.risk !== riskFilter) return false
      if (categoryFilter !== 'all' && it.category !== categoryFilter) return false
      const dec = decisions[it.id] ?? 'keep'
      if (decisionFilter === 'selected' && dec === 'keep') return false
      if (decisionFilter !== 'all' && decisionFilter !== 'selected' && dec !== decisionFilter) {
        return false
      }
      if (!q) return true
      return (
        it.title.toLowerCase().includes(q) ||
        it.path.toLowerCase().includes(q) ||
        it.category.toLowerCase().includes(q) ||
        (it.localized_name ?? '').toLowerCase().includes(q) ||
        it.explain.toLowerCase().includes(q)
      )
    })

    const riskOrder: Record<string, number> = { safe: 0, review: 1, backup: 2, redline: 3 }
    return [...list].sort((a, b) => {
      if (sortBy === 'size_desc') {
        const aw = a.wake_reason ? 1 : 0
        const bw = b.wake_reason ? 1 : 0
        if (aw !== bw) return bw - aw
        return b.phys_bytes - a.phys_bytes
      }
      if (sortBy === 'delta_desc') {
        return b.delta_bytes - a.delta_bytes || b.phys_bytes - a.phys_bytes
      }
      if (sortBy === 'mtime_asc') {
        const am = a.mtime || '9999-99-99'
        const bm = b.mtime || '9999-99-99'
        return am.localeCompare(bm) || b.phys_bytes - a.phys_bytes
      }
      return (riskOrder[a.risk] ?? 9) - (riskOrder[b.risk] ?? 9) || b.phys_bytes - a.phys_bytes
    })
  }, [categoryFilter, decisionFilter, decisions, pendingItems, riskFilter, search, sortBy])

  const { trashBytes, backupBytes, commandBytes, trashCount, backupCount, commandCount, selectedCount } = useMemo(() => {
    let tb = 0
    let bb = 0
    let cb = 0
    let tc = 0
    let bc = 0
    let cc = 0
    for (const it of allItems) {
      if (it.handled) continue
      const act = decisions[it.id] ?? 'keep'
      if (act === 'trash') {
        tb += it.phys_bytes
        tc++
      } else if (act === 'backup_then_trash') {
        bb += it.phys_bytes
        bc++
      } else if (act === 'command') {
        cb += it.phys_bytes
        cc++
      }
    }
    return {
      trashBytes: tb,
      backupBytes: bb,
      commandBytes: cb,
      trashCount: tc,
      backupCount: bc,
      commandCount: cc,
      selectedCount: tc + bc + cc,
    }
  }, [allItems, decisions])

  const preservedPlanEntries = useMemo(() => {
    const currentItemIds = new Set<string>()
    const currentItemPaths = new Set<string>()
    for (const it of allItems) {
      currentItemIds.add(it.id)
      if (it.path) currentItemPaths.add(it.path)
    }
    return serverPlanItems.filter((entry) => {
      if (currentItemIds.has(entry.id)) return false
      if (entry.path && currentItemPaths.has(entry.path)) return false
      return true
    })
  }, [allItems, serverPlanItems])

  const buildPlanPayload = useCallback((): CleanupPlan => {
    const currentEntries: PlanEntry[] = []
    for (const it of allItems) {
      if (it.handled) continue
      const act = decisions[it.id] ?? 'keep'
      if (act === 'keep') continue
      currentEntries.push({
        id: it.id,
        rule_id: it.rule_id,
        source: it.source,
        title: it.title,
        category: it.category,
        action: act,
        action_mode: it.action_mode,
        risk: it.risk,
        re_download_cost: it.re_download_cost,
        path: it.path,
        paths: it.paths,
        command: it.command,
        phys_bytes: it.phys_bytes,
        delta_bytes: it.delta_bytes,
      })
    }
    return {
      version: 1,
      updated_at: new Date().toISOString(),
      snapshot_id: itemsData?.snapshot_id,
      backup_root: backupRoot || undefined,
      items: [...preservedPlanEntries, ...currentEntries],
    }
  }, [allItems, backupRoot, decisions, itemsData?.snapshot_id, preservedPlanEntries])

  const handleDecisionChange = (id: string, action: ActionType) => {
    setDecisions((prev) => ({ ...prev, [id]: action }))
  }

  const handleSelectSafeLowCost = () => {
    const updates: Array<[string, ActionType]> = []
    for (const it of pendingItems) {
      if (
        !it.ignored &&
        it.risk === 'safe' &&
        (it.re_download_cost === 'zero' || it.re_download_cost === 'low')
      ) {
        if (it.action_mode === 'trash') {
          updates.push([it.id, 'trash'])
        } else if (it.action_mode === 'cli_direct') {
          updates.push([it.id, 'command'])
        }
      }
    }
    if (updates.length > 0) {
      setDecisions((prev) => {
        const next = { ...prev }
        for (const [id, act] of updates) {
          next[id] = act
        }
        return next
      })
    }
    pushToast('已选中安全可重建项', `共勾选 ${updates.length} 项零/低重下成本安全清理项`, 'info')
  }

  const handleConfirmClearSelected = () => {
    const next: Record<string, ActionType> = {}
    for (const it of allItems) {
      next[it.id] = 'keep'
    }
    setDecisions(next)
    setClearConfirmOpen(false)
    pushToast('已清空全部已选项', '所有待审清理项均已改回「保留」', 'info')
  }

  const handleSavePlan = async () => {
    setSaving(true)
    try {
      const payload = buildPlanPayload()
      const saved = await apiFetch<CleanupPlan>('/api/plan', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
      setLastSavedAt(saved.updated_at)
      setServerPlanItems(saved.items ?? [])
      const nextSavedMap: Record<string, ActionType> = {}
      for (const it of allItems) {
        nextSavedMap[it.id] = decisions[it.id] ?? 'keep'
      }
      setSavedDecisions(nextSavedMap)
      setSavedBackupRoot(backupRoot)
      clearLocalDraft()

      const preservedNote =
        preservedPlanEntries.length > 0
          ? `（含其他快照保留的 ${preservedPlanEntries.length} 项）`
          : ''

      const selectedVol = findMatchingVolume(overview?.external_volumes ?? [], backupRoot)
      const twoGiB = 2 * 1024 ** 3
      if (backupBytes > 0 && (!selectedVol || backupBytes + twoGiB > selectedVol.free_bytes)) {
        pushToast(
          '清理计划已保存（外置盘需注意）',
          `共 ${saved.items.length} 项待执行${preservedNote}，但冷备外置盘未就绪或余量不足 +2 GiB，执行时请挂载目标盘或使用 --backup-root。`,
          'warning',
        )
      } else {
        pushToast(
          '清理计划已保存至电脑',
          `共 ${saved.items.length} 项待执行${preservedNote}。请在本机终端运行 disklens apply 预览或 --apply 执行。`,
        )
      }
    } catch (err) {
      pushToast('保存计划失败', err instanceof Error ? err.message : String(err), 'error')
    } finally {
      setSaving(false)
    }
  }

  const handleExportJSON = () => {
    const payload = buildPlanPayload()
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `disklens-plan-${itemsData?.snapshot_id || 'draft'}.json`
    a.click()
    URL.revokeObjectURL(url)
  }

  const handleSaveIgnore = async (rule: {
    match: string
    type: 'exact' | 'glob' | 'rule_id'
    reason: string
    warn_above_gb: number
    warn_growth_gb: number
  }) => {
    setConfigMutating(true)
    const prevHiddenIgnoredIds = new Set(
      allItems.filter((it) => it.ignored && !it.wake_reason).map((it) => it.id),
    )
    try {
      await apiFetch('/api/ignore', {
        method: 'POST',
        body: JSON.stringify(rule),
      })
      const { resetCount } = await refreshMetaPreservingDraft({
        prevHiddenIgnoredIds,
        prevDecisions: decisions,
      })
      const detail =
        resetCount > 0
          ? `${rule.match}（已将 ${resetCount} 项待清理决策自动重置为保留）`
          : rule.match
      pushToast('已保存审核忽略规则', detail)
    } catch (err) {
      pushToast('保存忽略规则失败', err instanceof Error ? err.message : String(err), 'error')
      throw err
    } finally {
      setConfigMutating(false)
    }
  }

  const handleRemoveIgnore = async (match: string) => {
    if (configMutating) return
    setConfigMutating(true)
    try {
      await apiFetch(`/api/ignore?match=${encodeURIComponent(match)}`, { method: 'DELETE' })
      pushToast('已取消忽略', match)
      await refreshMetaPreservingDraft()
    } catch (err) {
      pushToast('取消忽略失败', err instanceof Error ? err.message : String(err), 'error')
    } finally {
      setConfigMutating(false)
    }
  }

  const handleAddScanExclude = async (path: string) => {
    if (configMutating) return
    setConfigMutating(true)
    try {
      await apiFetch('/api/scan-exclude', {
        method: 'POST',
        body: JSON.stringify({ path }),
      })
      pushToast('已添加扫描跳过路径', path)
      await refreshMetaPreservingDraft()
    } catch (err) {
      pushToast('添加失败', err instanceof Error ? err.message : String(err), 'error')
      throw err
    } finally {
      setConfigMutating(false)
    }
  }

  const handleRemoveScanExclude = async (path: string) => {
    if (configMutating) return
    setConfigMutating(true)
    try {
      await apiFetch(`/api/scan-exclude?path=${encodeURIComponent(path)}`, { method: 'DELETE' })
      pushToast('已移除扫描跳过路径', path)
      await refreshMetaPreservingDraft()
    } catch (err) {
      pushToast('移除失败', err instanceof Error ? err.message : String(err), 'error')
    } finally {
      setConfigMutating(false)
    }
  }

  const handleAddScanInclude = async (path: string) => {
    if (configMutating) return
    setConfigMutating(true)
    try {
      await apiFetch('/api/scan-include', {
        method: 'POST',
        body: JSON.stringify({ path }),
      })
      pushToast('已添加额外扫描路径', path)
      await refreshMetaPreservingDraft()
    } catch (err) {
      pushToast('添加失败', err instanceof Error ? err.message : String(err), 'error')
      throw err
    } finally {
      setConfigMutating(false)
    }
  }

  const handleRemoveScanInclude = async (path: string) => {
    if (configMutating) return
    setConfigMutating(true)
    try {
      await apiFetch(`/api/scan-include?path=${encodeURIComponent(path)}`, { method: 'DELETE' })
      pushToast('已移除额外扫描路径', path)
      await refreshMetaPreservingDraft()
    } catch (err) {
      pushToast('移除失败', err instanceof Error ? err.message : String(err), 'error')
    } finally {
      setConfigMutating(false)
    }
  }

  const handleCopied = useCallback(
    (label: string, text?: string) => {
      pushToast(`已复制${label}`, text, 'info')
    },
    [pushToast],
  )

  const handleSelectSnapshot = useCallback(
    (nextSnapshotId: string) => {
      const targetId = nextSnapshotId.trim()
      if (!targetId) return
      if (targetId === selectedSnapshotId && !missingSnapshotId) return
      if (
        isDirty &&
        !window.confirm('当前快照有未保存的清理决策，切换快照将丢弃未保存修改，确定切换吗？')
      ) {
        return
      }
      clearLocalDraft()
      syncSnapshotToURL(targetId)
      void loadAll({ requestedSnapshotId: targetId, fromUrl: false })
    },
    [isDirty, loadAll, missingSnapshotId, selectedSnapshotId],
  )

  const snapshotsList = overview?.snapshots ?? []
  const defaultSnapshotId =
    overview?.default_snapshot_id || overview?.latest_snapshot?.id || snapshotsList[0]?.id || ''
  const latestFullSnapshot = useMemo(
    () =>
      overview?.latest_full_snapshot ??
      snapshotsList.find((s) => getSnapshotScope(s) === 'full') ??
      null,
    [overview?.latest_full_snapshot, snapshotsList],
  )
  const currentSnapshotMeta = useMemo(() => {
    const activeId = itemsData?.snapshot_id || selectedSnapshotId
    if (!activeId) return null
    return snapshotsList.find((s) => s.id === activeId) ?? null
  }, [itemsData?.snapshot_id, selectedSnapshotId, snapshotsList])
  const currentSnapshotScope: SnapshotScope =
    itemsData?.snapshot_scope ?? getSnapshotScope(currentSnapshotMeta)
  const currentSnapshotTargets =
    itemsData?.snapshot_targets ?? currentSnapshotMeta?.targets ?? []
  const isTargetedView = Boolean(
    itemsData && !itemsData.needs_scan && currentSnapshotScope === 'targeted',
  )
  const allPendingAreTargeted =
    isTargetedView && pendingItems.length > 0 && pendingItems.every((it) => it.source === 'targeted')

  const projectedFree = (overview?.root_disk.free_bytes ?? 0) + trashBytes + backupBytes + commandBytes
  const exportPlanSnapshot = useMemo(
    () => (exportOpen ? buildPlanPayload() : null),
    [buildPlanPayload, exportOpen],
  )

  return (
    <div className="min-h-screen bg-zinc-950 text-zinc-100 pb-24">
      {/* Top Bar */}
      <header className="sticky top-0 z-30 min-h-14 py-1.5 border-b border-zinc-800/80 bg-zinc-950/90 backdrop-blur-md flex items-center">
        <div className="mx-auto w-full max-w-7xl px-3 sm:px-6 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="h-8 w-8 rounded-lg bg-sky-500/15 border border-sky-500/30 flex items-center justify-center text-sky-400 font-bold text-sm">
              DL
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h1 className="text-base font-bold tracking-tight text-white">disklens</h1>
                {overview?.app_version && (
                  <Badge
                    variant="outline"
                    className="font-mono font-normal text-[10px] px-1.5 py-0 text-zinc-400 border-zinc-700/80"
                    title={
                      overview.app_commit && overview.app_commit !== 'none'
                        ? `commit: ${overview.app_commit}`
                        : undefined
                    }
                  >
                    {overview.app_version}
                  </Badge>
                )}
                <Badge variant="safe" className="hidden sm:inline-flex">
                  <ShieldCheck className="h-3 w-3" />
                  <span>仅审核保存计划 · 无删除权限</span>
                </Badge>
                {overview?.lan_mode && (
                  <Badge variant="info">
                    <Wifi className="h-3 w-3" />
                    <span>LAN 令牌鉴权</span>
                  </Badge>
                )}
              </div>
              <div className="text-[11px] text-zinc-400 truncate">
                {overview?.hostname || 'macOS'} ·{' '}
                {itemsData?.snapshot_id
                  ? `${isTargetedView ? '定向快照' : '全盘快照'} ${itemsData.snapshot_id}`
                  : missingSnapshotId
                    ? `快照 ${missingSnapshotId} 不存在`
                    : '快照未采集'}
                {lastSavedAt ? ` · 计划已存 ${formatDateTime(lastSavedAt)}` : ''}
              </div>
            </div>
          </div>

          <div className="flex items-center gap-2">
            {overview && !overview.fda.granted && (
              <Badge variant="warning">
                FDA 未完整授予
              </Badge>
            )}
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                if (isDirty && !window.confirm('当前有未保存的清理决策，刷新将重新读取电脑上已保存的计划并丢弃未保存修改，确定刷新吗？')) {
                  return
                }
                clearLocalDraft()
                void loadAll({
                  requestedSnapshotId: selectedSnapshotId || undefined,
                  fromUrl: false,
                })
              }}
              disabled={loading || saving}
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span>刷新状态</span>
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-3 sm:px-6 py-3 space-y-3">
        <OverviewKpis
          overview={overview}
          backupRoot={backupRoot}
          onBackupRootChange={setBackupRoot}
          trashBytes={trashBytes}
          backupBytes={backupBytes}
          commandBytes={commandBytes}
        />

        {/* Snapshot History Switcher */}
        {snapshotsList.length > 0 && (
          <div className="rounded-xl border border-zinc-800/90 bg-zinc-900/50 px-3 py-2 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
            <div className="flex flex-col sm:flex-row sm:items-center gap-2 min-w-0 flex-1">
              <div className="inline-flex items-center gap-1.5 text-xs font-medium text-zinc-300 shrink-0">
                <History className="h-3.5 w-3.5 text-sky-400" />
                <span>扫描历史</span>
              </div>
              <div className="w-full sm:max-w-md min-w-0">
                <Select
                  value={selectedSnapshotId}
                  onValueChange={handleSelectSnapshot}
                >
                  <SelectTrigger
                    disabled={loading || saving}
                    className={cn(
                      'h-8 text-xs w-full',
                      isTargetedView && 'border-cyan-500/50 bg-cyan-950/30 text-cyan-100',
                    )}
                    aria-label="切换扫描历史快照"
                  >
                    <SelectValue placeholder="选择扫描快照..." />
                  </SelectTrigger>
                  <SelectContent>
                    {snapshotsList.map((s) => (
                      <SelectItem key={s.id} value={s.id} title={`${formatSnapshotOptionLabel(s)} · ${s.id}`}>
                        {formatSnapshotOptionLabel(s)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            <div className="flex flex-wrap items-center justify-between sm:justify-end gap-2 shrink-0">
              <span className="text-[11px] text-zinc-400 tabular-nums">
                共 {snapshotsList.length} 份记录
                {preservedPlanEntries.length > 0 && (
                  <span className="text-sky-300/90"> · 其他快照已存 {preservedPlanEntries.length} 项计划</span>
                )}
              </span>
              {isTargetedView && latestFullSnapshot && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={loading || saving}
                  onClick={() => handleSelectSnapshot(latestFullSnapshot.id)}
                  className="h-7 px-2.5 text-xs border-sky-500/40 bg-sky-500/10 text-sky-200 hover:bg-sky-500/20 hover:text-white"
                >
                  切回最新全盘
                </Button>
              )}
            </div>
          </div>
        )}

        {/* Invalid URL Snapshot Alert */}
        {missingSnapshotId && (
          <Card className="border-rose-500/45 bg-rose-950/25">
            <CardContent className="p-3.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 text-xs text-rose-100">
              <div className="flex items-start sm:items-center gap-2 min-w-0">
                <AlertTriangle className="h-4 w-4 shrink-0 text-rose-400 mt-0.5 sm:mt-0" />
                <div className="min-w-0">
                  <span className="font-semibold">未找到指定的快照：</span>
                  <code className="font-mono bg-black/40 px-1.5 py-0.5 rounded text-rose-200 break-all">
                    {missingSnapshotId}
                  </code>
                  <span className="text-rose-200/85">（该快照可能已被滚动淘汰，或链接参数有误）。</span>
                </div>
              </div>
              {defaultSnapshotId && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={loading}
                  onClick={() => handleSelectSnapshot(defaultSnapshotId)}
                  className="h-7 px-3 shrink-0 border-rose-400/50 bg-rose-500/15 text-rose-100 hover:bg-rose-500/25"
                >
                  切回最新快照
                </Button>
              )}
            </CardContent>
          </Card>
        )}

        {/* Targeted Snapshot Context Banner */}
        {isTargetedView && (
          <div className="rounded-xl border border-cyan-500/35 bg-cyan-950/20 px-3.5 py-2.5 text-xs text-cyan-100 space-y-1.5">
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                <span className="inline-flex items-center gap-1.5 font-semibold text-cyan-300 shrink-0">
                  <Crosshair className="h-3.5 w-3.5" />
                  <span>当前为定向扫描视图</span>
                </span>
                {currentSnapshotTargets.map((t) => (
                  <code
                    key={t}
                    className="font-mono text-[11px] bg-black/35 border border-cyan-500/25 px-1.5 py-0.5 rounded text-cyan-200 break-all"
                  >
                    {t}
                  </code>
                ))}
                {itemsData?.snapshot_id && (
                  <span className="text-[11px] font-mono text-cyan-300/75">
                    ({itemsData.snapshot_id})
                  </span>
                )}
              </div>
              {latestFullSnapshot && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={loading || saving}
                  onClick={() => handleSelectSnapshot(latestFullSnapshot.id)}
                  className="h-7 px-2 text-xs text-cyan-200 hover:bg-cyan-500/15 hover:text-white self-start sm:self-auto shrink-0"
                >
                  切回最新全盘 ({formatDateTime(latestFullSnapshot.created_at)})
                </Button>
              )}
            </div>
            {allPendingAreTargeted && (
              <div className="text-[11.5px] text-cyan-200/80">
                提示：当前列表均为定向扫描直接发现的目录项，可直接勾选清理，也可让 AI 运行{' '}
                <code className="font-mono bg-black/35 px-1 py-0.5 rounded text-cyan-100">
                  disklens dossier
                </code>{' '}
                补充语义分析。
              </div>
            )}
          </div>
        )}

        {itemsData?.needs_scan && (
          <Card className="border-amber-500/40 bg-amber-950/20">
            <CardContent className="p-3 text-xs text-amber-200 flex items-center gap-2">
              <Terminal className="h-4 w-4 shrink-0 text-amber-400" />
              <span>
                尚未检测到本地磁盘快照。请先在 Mac 终端运行 <code className="font-mono bg-black/40 px-1.5 py-0.5 rounded">disklens scan</code>，再点击右上角「刷新状态」。
              </span>
            </CardContent>
          </Card>
        )}

        {/* Multi-Round Review Tabs */}
        <Tabs value={activeTab} onValueChange={setActiveTab}>
          <TabsList>
            <TabsTrigger value="pending">
              <span>全部待审</span>
              <Badge variant="default" className="ml-0.5">{pendingItems.length}</Badge>
              {(itemsData?.stats.watchdog_count ?? 0) > 0 && (
                <Badge variant="warning" className="ml-0.5">
                  唤醒 {itemsData?.stats.watchdog_count}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value="growth">
              <span>📈 增长排行</span>
            </TabsTrigger>
            <TabsTrigger value="ignored">
              <span>🙈 已忽略</span>
              <Badge variant="default" className="ml-0.5">{ignoredItems.length}</Badge>
            </TabsTrigger>
            <TabsTrigger value="handled">
              <span>✅ 已处理</span>
              <Badge variant="safe" className="ml-0.5">{itemsData?.history.length ?? 0}</Badge>
            </TabsTrigger>
          </TabsList>

          <TabsContent value="pending" className="mt-2">
            {/* Sticky Filter & Sort Bar */}
            <div ref={filterSentinelRef} className="h-0" aria-hidden="true" />
            <div
              className={cn(
                'md:sticky md:top-14 z-20 -mx-2.5 px-2.5 space-y-1.5 mb-2 transition-all',
                isFilterStuck
                  ? 'py-2 rounded-b-xl border border-t-0 border-zinc-800/90 bg-zinc-950/92 backdrop-blur-md shadow-[0_10px_26px_rgba(0,0,0,0.48)]'
                  : 'py-1 border border-transparent bg-transparent',
              )}
            >
              {/* Risk Pills with Live Counts + Sticky Batch Actions */}
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  {(
                    [
                      { id: 'all', label: '全部待审', dot: '', count: riskCounts.all },
                      { id: 'safe', label: '安全可重建', dot: 'bg-emerald-400', count: riskCounts.safe },
                      { id: 'review', label: '需审核', dot: 'bg-amber-400', count: riskCounts.review },
                      { id: 'backup', label: '建议冷备', dot: 'bg-violet-400', count: riskCounts.backup },
                      { id: 'redline', label: '红线保护', dot: 'bg-rose-400', count: riskCounts.redline },
                    ] as const
                  ).map((f) => (
                    <button
                      key={f.id}
                      type="button"
                      onClick={() => setRiskFilter(f.id)}
                      className={cn(
                        'inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium border cursor-pointer transition-colors',
                        riskFilter === f.id
                          ? 'border-sky-500 bg-sky-500/20 text-sky-200 font-semibold'
                          : 'border-zinc-800 bg-zinc-900/90 text-zinc-400 hover:border-zinc-700 hover:text-zinc-200',
                      )}
                    >
                      {f.dot && <span className={cn('h-1.5 w-1.5 rounded-full', f.dot)} />}
                      <span>{f.label}</span>
                      <span className="rounded-full bg-white/10 px-1.5 py-0 text-[10.5px] tabular-nums">
                        {f.count}
                      </span>
                    </button>
                  ))}
                </div>

                <div className="flex flex-wrap items-center gap-1.5 ml-auto">
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={handleSelectSafeLowCost}
                    className="h-7 px-2.5 border-emerald-500/35 bg-emerald-500/15 text-emerald-300 hover:bg-emerald-500/25 hover:text-emerald-200"
                  >
                    <CheckSquare className="h-3.5 w-3.5 text-emerald-400" />
                    <span>一键选中安全可重建项</span>
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={selectedCount === 0}
                    onClick={() => setClearConfirmOpen(true)}
                    title="将当前所有已选清理项改回「保留」"
                    className="h-7 px-2.5 border-zinc-700/90 bg-zinc-900/80 text-zinc-300 hover:border-rose-500/45 hover:bg-rose-500/12 hover:text-rose-200 disabled:hover:border-zinc-700/90 disabled:hover:bg-zinc-900/80 disabled:hover:text-zinc-300"
                  >
                    <RotateCcw className="h-3 w-3" />
                    <span className="tabular-nums">
                      {selectedCount > 0 ? `清空已选 (${selectedCount})` : '清空已选'}
                    </span>
                  </Button>
                </div>
              </div>

              {/* Search + Custom Radix Dropdowns */}
              <div className="flex flex-col lg:flex-row gap-2">
                <div className="relative flex-1 min-w-0">
                  <Search className="h-3.5 w-3.5 text-zinc-500 absolute left-2.5 top-[9px] pointer-events-none" />
                  <Input
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="搜索路径、标题、分类、Finder 中文名或解释..."
                    className="pl-8 pr-7 h-8 text-xs"
                  />
                  {search && (
                    <button
                      type="button"
                      onClick={() => setSearch('')}
                      aria-label="清空搜索"
                      className="absolute right-1.5 top-1 h-6 w-6 rounded-md flex items-center justify-center text-zinc-400 hover:bg-zinc-800 hover:text-white cursor-pointer"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-3 lg:flex lg:items-center gap-2 shrink-0">
                  <Select value={categoryFilter} onValueChange={setCategoryFilter}>
                    <SelectTrigger
                      className={cn(
                        'h-8 text-xs lg:w-40',
                        categoryFilter !== 'all' && 'border-sky-500/60 bg-sky-500/10 text-sky-100',
                      )}
                    >
                      <SelectValue placeholder="全部分类" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="all">全部分类 ({categoryEntries.length})</SelectItem>
                      {categoryEntries.map(([cat, cnt]) => (
                        <SelectItem key={cat} value={cat}>
                          {cat} ({cnt})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>

                  <Select
                    value={decisionFilter}
                    onValueChange={(v) =>
                      setDecisionFilter(
                        v as 'all' | 'selected' | 'trash' | 'backup_then_trash' | 'command' | 'keep',
                      )
                    }
                  >
                    <SelectTrigger
                      className={cn(
                        'h-8 text-xs lg:w-32',
                        decisionFilter !== 'all' && 'border-sky-500/60 bg-sky-500/10 text-sky-100',
                      )}
                    >
                      <SelectValue placeholder="全部决策状态" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="all">全部决策状态</SelectItem>
                      <SelectItem value="selected">仅看已选中清理</SelectItem>
                      <SelectItem value="trash">仅看进废纸篓</SelectItem>
                      <SelectItem value="backup_then_trash">仅看冷备后清</SelectItem>
                      <SelectItem value="command">仅看 CLI 直清</SelectItem>
                      <SelectItem value="keep">仅看保留</SelectItem>
                    </SelectContent>
                  </Select>

                  <Select
                    value={sortBy}
                    onValueChange={(v) =>
                      setSortBy(v as 'size_desc' | 'delta_desc' | 'mtime_asc' | 'risk_group')
                    }
                  >
                    <SelectTrigger
                      className={cn(
                        'h-8 text-xs lg:w-40',
                        sortBy !== 'size_desc' && 'border-sky-500/60 bg-sky-500/10 text-sky-100',
                      )}
                    >
                      <SelectValue placeholder="排序方式" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="size_desc">排序：体积从大到小</SelectItem>
                      <SelectItem value="delta_desc">排序：近期增长优先</SelectItem>
                      <SelectItem value="mtime_asc">排序：最久未改优先</SelectItem>
                      <SelectItem value="risk_group">排序：按风险分组</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
            </div>

            {filteredPending.length === 0 ? (
              <Card>
                <CardContent className="p-8 text-center text-sm text-zinc-400 space-y-2">
                  <Sparkles className="h-7 w-7 text-zinc-600 mx-auto" />
                  <div>没有符合当前筛选条件的待审项目。</div>
                  {(search || riskFilter !== 'all' || categoryFilter !== 'all' || decisionFilter !== 'all') && (
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        setSearch('')
                        setRiskFilter('all')
                        setCategoryFilter('all')
                        setDecisionFilter('all')
                      }}
                    >
                      清空筛选条件
                    </Button>
                  )}
                </CardContent>
              </Card>
            ) : (
              <div className="space-y-2">
                {filteredPending.map((item) => (
                  <ReviewItemCard
                    key={item.id}
                    item={item}
                    decision={decisions[item.id] ?? 'keep'}
                    busy={configMutating}
                    onDecisionChange={handleDecisionChange}
                    onOpenIgnore={(it) =>
                      setIgnoreTarget({
                        title: it.title,
                        path: it.paths?.[0] || it.path,
                        ruleId: it.rule_id,
                        existingRule: it.ignore_rule ? ignoreRuleMap.get(it.ignore_rule) : undefined,
                      })
                    }
                    onRemoveIgnore={handleRemoveIgnore}
                    onCopied={handleCopied}
                  />
                ))}
              </div>
            )}
          </TabsContent>

          <TabsContent value="growth">
            <GrowthTrendTab
              snapshots={overview?.snapshots ?? []}
              items={allItems}
              growthDirs={itemsData?.growth_dirs ?? []}
              decisions={decisions}
              currentSnapshotScope={currentSnapshotScope}
              currentSnapshotTargets={currentSnapshotTargets}
              ignoreRuleMap={ignoreRuleMap}
              busy={configMutating}
              onDecisionChange={handleDecisionChange}
              onOpenIgnore={(t) => setIgnoreTarget(t)}
              onRemoveIgnore={handleRemoveIgnore}
              onCopied={handleCopied}
            />
          </TabsContent>

          <TabsContent value="ignored">
            <IgnoredTab
              ignoredItems={ignoredItems}
              ignoreRules={ignoreRules}
              scanExcludes={scanExcludes}
              scanInclude={scanInclude}
              decisions={decisions}
              busy={configMutating}
              onDecisionChange={handleDecisionChange}
              onOpenIgnore={(t) => setIgnoreTarget(t)}
              onRemoveIgnore={handleRemoveIgnore}
              onAddScanExclude={handleAddScanExclude}
              onRemoveScanExclude={handleRemoveScanExclude}
              onAddScanInclude={handleAddScanInclude}
              onRemoveScanInclude={handleRemoveScanInclude}
              onCopied={handleCopied}
            />
          </TabsContent>

          <TabsContent value="handled">
            <HandledTab history={itemsData?.history ?? []} onCopied={handleCopied} />
          </TabsContent>
        </Tabs>

        {/* Terminal Apply Reminder */}
        <div className="rounded-xl border border-zinc-800 bg-zinc-900/40 px-4 py-3 text-xs text-zinc-400 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          <div>
            安全边界：Web 看板与局域网模式仅支持保存草稿计划（<code className="font-mono text-zinc-200">plan.json</code>），无删除权限，不会修改本机文件。
          </div>
          <div className="font-mono text-zinc-200 shrink-0">
            终端执行：<span className="text-sky-300">disklens apply</span>（预览） /{' '}
            <span className="text-emerald-300">disklens apply --apply</span>
          </div>
        </div>
      </main>

      {/* Floating Dock Sticky Footer (All Viewports) */}
      <FloatingDock
        selectedCount={selectedCount}
        trashCount={trashCount}
        backupCount={backupCount}
        commandCount={commandCount}
        trashBytes={trashBytes}
        backupBytes={backupBytes}
        commandBytes={commandBytes}
        projectedFree={projectedFree}
        isDirty={isDirty}
        saving={saving}
        loading={loading}
        volumes={overview?.external_volumes ?? []}
        backupRoot={backupRoot}
        onBackupRootChange={setBackupRoot}
        onOpenExport={() => setExportOpen(true)}
        onSavePlan={() => void handleSavePlan()}
      />

      <ExportPlanModal
        open={exportOpen}
        plan={exportPlanSnapshot}
        onClose={() => setExportOpen(false)}
        onDownload={handleExportJSON}
        onCopied={(label) => pushToast(`已复制${label}`, undefined, 'info')}
      />

      <Dialog open={clearConfirmOpen} onOpenChange={setClearConfirmOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>确认清空已选清理项？</DialogTitle>
            <DialogDescription>
              将把当前已选中的{' '}
              <strong className="text-zinc-100 tabular-nums">{selectedCount} 项</strong>
              （预计释放{' '}
              <strong className="text-emerald-400 tabular-nums">
                {formatBytes(trashBytes + backupBytes + commandBytes)}
              </strong>
              ）全部改回「保留」。
            </DialogDescription>
          </DialogHeader>
          <div className="rounded-lg border border-zinc-800 bg-zinc-950/80 px-3 py-2 text-xs text-zinc-400">
            仅重置当前快照视图的清理勾选，不影响已忽略规则及其他快照中已保存的计划项；点击「保存清理计划」前不会覆写电脑上的{' '}
            <code className="font-mono text-zinc-200">plan.json</code>。
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setClearConfirmOpen(false)}>
              取消
            </Button>
            <Button type="button" variant="destructive" onClick={handleConfirmClearSelected}>
              确认清空已选
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <IgnoreDialog
        target={ignoreTarget}
        onClose={() => setIgnoreTarget(null)}
        onSave={handleSaveIgnore}
      />
      <ToastViewport toasts={toasts} onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))} />
    </div>
  )
}
