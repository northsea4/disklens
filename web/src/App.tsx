import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  CheckSquare,
  Download,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldCheck,
  Sparkles,
  Terminal,
  Wifi,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToastViewport, type ToastMessage } from '@/components/ui/toast'
import { OverviewKpis } from '@/components/OverviewKpis'
import { ReviewItemCard } from '@/components/ReviewItemCard'
import { IgnoreDialog, type IgnoreTarget } from '@/components/IgnoreDialog'
import { GrowthTrendTab } from '@/components/GrowthTrendTab'
import { IgnoredTab } from '@/components/IgnoredTab'
import { HandledTab } from '@/components/HandledTab'
import { formatBytes, formatDateTime } from '@/lib/utils'
import type {
  ActionType,
  CleanupPlan,
  IgnoreRule,
  ItemsResponse,
  OverviewResponse,
  PlanEntry,
} from '@/types/api'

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
  const [ignoreRules, setIgnoreRules] = useState<IgnoreRule[]>([])
  const [scanExcludes, setScanExcludes] = useState<string[]>([])
  const [decisions, setDecisions] = useState<Record<string, ActionType>>({})
  const [savedDecisions, setSavedDecisions] = useState<Record<string, ActionType>>({})
  const [backupRoot, setBackupRoot] = useState('')
  const [savedBackupRoot, setSavedBackupRoot] = useState('')
  const [search, setSearch] = useState('')
  const [riskFilter, setRiskFilter] = useState<'all' | 'safe' | 'review' | 'backup' | 'redline'>('all')
  const [activeTab, setActiveTab] = useState('pending')
  const [ignoreTarget, setIgnoreTarget] = useState<IgnoreTarget | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [configMutating, setConfigMutating] = useState(false)
  const [lastSavedAt, setLastSavedAt] = useState('')
  const [toasts, setToasts] = useState<ToastMessage[]>([])

  const pushToast = useCallback((title: string, detail?: string, tone: ToastMessage['tone'] = 'success') => {
    const id = Date.now() + Math.floor(Math.random() * 1000)
    setToasts((prev) => [...prev, { id, title, detail, tone }])
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id))
    }, 5000)
  }, [])

  const loadAll = useCallback(async () => {
    setLoading(true)
    try {
      const [ov, itResp, planResp, ignResp] = await Promise.all([
        apiFetch<OverviewResponse>('/api/overview'),
        apiFetch<ItemsResponse>('/api/items'),
        apiFetch<CleanupPlan>('/api/plan'),
        apiFetch<{ ignore: IgnoreRule[]; scan_exclude: string[] }>('/api/ignore'),
      ])
      setOverview(ov)
      setItemsData(itResp)
      setIgnoreRules(ignResp.ignore ?? [])
      setScanExcludes(ignResp.scan_exclude ?? [])
      setLastSavedAt(planResp.updated_at ?? '')

      const savedMap: Record<string, ActionType> = {}
      for (const entry of planResp.items ?? []) {
        savedMap[entry.id] = entry.action
      }
      const nextDecisions: Record<string, ActionType> = {}
      for (const item of itResp.items ?? []) {
        if (item.risk === 'redline' || item.action_mode === 'redline') {
          nextDecisions[item.id] = 'keep'
        } else {
          nextDecisions[item.id] = savedMap[item.id] ?? 'keep'
        }
      }
      setDecisions(nextDecisions)
      setSavedDecisions(nextDecisions)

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
    } catch (err) {
      pushToast('加载失败', err instanceof Error ? err.message : String(err), 'error')
    } finally {
      setLoading(false)
    }
  }, [pushToast])

  const refreshMetaPreservingDraft = useCallback(async () => {
    try {
      const [ov, itResp, ignResp] = await Promise.all([
        apiFetch<OverviewResponse>('/api/overview'),
        apiFetch<ItemsResponse>('/api/items'),
        apiFetch<{ ignore: IgnoreRule[]; scan_exclude: string[] }>('/api/ignore'),
      ])
      setOverview(ov)
      setItemsData(itResp)
      setIgnoreRules(ignResp.ignore ?? [])
      setScanExcludes(ignResp.scan_exclude ?? [])
      setDecisions((prev) => {
        const next: Record<string, ActionType> = {}
        for (const item of itResp.items ?? []) {
          if (item.risk === 'redline' || item.action_mode === 'redline') {
            next[item.id] = 'keep'
          } else {
            next[item.id] = prev[item.id] ?? 'keep'
          }
        }
        return next
      })
    } catch (err) {
      pushToast('刷新状态失败', err instanceof Error ? err.message : String(err), 'error')
    }
  }, [pushToast])

  useEffect(() => {
    // Strip ?token=... from address bar once cookie has been set by the server
    if (window.location.search.includes('token=')) {
      const url = new URL(window.location.href)
      url.searchParams.delete('token')
      window.history.replaceState({}, '', url.pathname + url.search + url.hash)
    }
    void loadAll()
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
    if (!isDirty) return
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [isDirty])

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

  const filteredPending = useMemo(() => {
    const q = search.trim().toLowerCase()
    return pendingItems.filter((it) => {
      if (riskFilter !== 'all' && it.risk !== riskFilter) return false
      if (!q) return true
      return (
        it.title.toLowerCase().includes(q) ||
        it.path.toLowerCase().includes(q) ||
        it.category.toLowerCase().includes(q) ||
        (it.localized_name ?? '').toLowerCase().includes(q) ||
        it.explain.toLowerCase().includes(q)
      )
    })
  }, [pendingItems, riskFilter, search])

  const { trashBytes, backupBytes, commandBytes, selectedCount } = useMemo(() => {
    let tb = 0
    let bb = 0
    let cb = 0
    let cnt = 0
    for (const it of allItems) {
      if (it.handled) continue
      const act = decisions[it.id] ?? 'keep'
      if (act === 'trash') {
        tb += it.phys_bytes
        cnt++
      } else if (act === 'backup_then_trash') {
        bb += it.phys_bytes
        cnt++
      } else if (act === 'command') {
        cb += it.phys_bytes
        cnt++
      }
    }
    return { trashBytes: tb, backupBytes: bb, commandBytes: cb, selectedCount: cnt }
  }, [allItems, decisions])

  const buildPlanPayload = useCallback((): CleanupPlan => {
    const entries: PlanEntry[] = []
    for (const it of allItems) {
      if (it.handled) continue
      const act = decisions[it.id] ?? 'keep'
      if (act === 'keep') continue
      entries.push({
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
      items: entries,
    }
  }, [allItems, backupRoot, decisions, itemsData?.snapshot_id])

  const handleDecisionChange = (id: string, action: ActionType) => {
    setDecisions((prev) => ({ ...prev, [id]: action }))
  }

  const handleSelectSafeLowCost = () => {
    const targetIds: string[] = []
    for (const it of pendingItems) {
      if (
        !it.ignored &&
        it.risk === 'safe' &&
        (it.re_download_cost === 'zero' || it.re_download_cost === 'low') &&
        it.action_mode === 'trash'
      ) {
        targetIds.push(it.id)
      }
    }
    if (targetIds.length > 0) {
      setDecisions((prev) => {
        const next = { ...prev }
        for (const id of targetIds) {
          next[id] = 'trash'
        }
        return next
      })
    }
    pushToast('已选中安全可重建项', `共勾选 ${targetIds.length} 项零/低重下成本安全清理项`, 'info')
  }

  const handleResetAll = () => {
    const next: Record<string, ActionType> = {}
    for (const it of allItems) {
      next[it.id] = 'keep'
    }
    setDecisions(next)
    pushToast('已重置全部决策为「保留」', undefined, 'info')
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
      const nextSavedMap: Record<string, ActionType> = {}
      for (const it of allItems) {
        nextSavedMap[it.id] = decisions[it.id] ?? 'keep'
      }
      setSavedDecisions(nextSavedMap)
      setSavedBackupRoot(backupRoot)

      const selectedVol = (overview?.external_volumes ?? []).find((v) => v.path === backupRoot)
      const twoGiB = 2 * 1024 ** 3
      if (backupBytes > 0 && (!selectedVol || backupBytes + twoGiB > selectedVol.free_bytes)) {
        pushToast(
          '清理计划已保存（外置盘需注意）',
          `共 ${saved.items.length} 项待执行，但冷备外置盘未就绪或余量不足 +2 GiB，执行时请挂载目标盘或使用 --backup-root。`,
          'warning',
        )
      } else {
        pushToast(
          '清理计划已保存至电脑',
          `共 ${saved.items.length} 项待执行。请在本机终端运行 disklens apply 预览或 --apply 执行。`,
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
    try {
      await apiFetch('/api/ignore', {
        method: 'POST',
        body: JSON.stringify(rule),
      })
      pushToast('已保存 Review Ignore 规则', rule.match)
      await refreshMetaPreservingDraft()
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

  return (
    <div className="min-h-screen bg-zinc-950 text-zinc-100 pb-24 md:pb-10">
      {/* Top Bar */}
      <header className="sticky top-0 z-30 border-b border-zinc-800/80 bg-zinc-950/90 backdrop-blur-md">
        <div className="mx-auto max-w-7xl px-3 sm:px-6 py-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="h-8 w-8 rounded-lg bg-sky-500/15 border border-sky-500/30 flex items-center justify-center text-sky-400 font-bold text-sm">
              DL
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h1 className="text-base font-bold tracking-tight text-white">disklens</h1>
                <Badge variant="safe" className="hidden sm:inline-flex">
                  <ShieldCheck className="h-3 w-3" />
                  <span>仅审核保存计划 · 无删权</span>
                </Badge>
                {overview?.lan_mode && (
                  <Badge variant="info">
                    <Wifi className="h-3 w-3" />
                    <span>LAN 令牌鉴权</span>
                  </Badge>
                )}
              </div>
              <div className="text-[11px] text-zinc-400 truncate">
                {overview?.hostname || 'macOS'} · 快照 {itemsData?.snapshot_id || '未采集'}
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
                void loadAll()
              }}
              disabled={loading || saving}
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span>刷新状态</span>
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-3 sm:px-6 py-4 space-y-4">
        <OverviewKpis
          overview={overview}
          backupRoot={backupRoot}
          onBackupRootChange={setBackupRoot}
          trashBytes={trashBytes}
          backupBytes={backupBytes}
          commandBytes={commandBytes}
        />

        {itemsData?.needs_scan && (
          <Card className="border-amber-500/40 bg-amber-950/20">
            <CardContent className="p-4 text-sm text-amber-200 flex items-center gap-2">
              <Terminal className="h-4 w-4 shrink-0 text-amber-400" />
              <span>
                尚未检测到本地磁盘快照。请先在 Mac 终端运行 <code className="font-mono bg-black/40 px-1.5 py-0.5 rounded">disklens scan</code>，再点击右上角「刷新状态」。
              </span>
            </CardContent>
          </Card>
        )}

        {/* Action Toolbar */}
        <div className="flex flex-col md:flex-row md:items-center justify-between gap-2.5 rounded-xl border border-zinc-800/80 bg-zinc-900/50 p-3">
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" size="sm" variant="secondary" onClick={handleSelectSafeLowCost}>
              <CheckSquare className="h-3.5 w-3.5 text-emerald-400" />
              <span>选中零/低重下成本安全项</span>
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={handleResetAll}>
              <RotateCcw className="h-3.5 w-3.5" />
              <span>全部重置</span>
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={handleExportJSON}>
              <Download className="h-3.5 w-3.5" />
              <span>导出 JSON</span>
            </Button>
          </div>

          <div className="hidden md:flex items-center gap-2">
            {isDirty && <Badge variant="warning">有未保存修改</Badge>}
            <span className="text-xs text-zinc-400 tabular-nums">
              已选 {selectedCount} 项 ({formatBytes(trashBytes + backupBytes + commandBytes)})
            </span>
            <Button type="button" onClick={() => void handleSavePlan()} disabled={saving || loading}>
              <Save className="h-4 w-4" />
              <span>{saving ? '保存中...' : '直接保存到电脑'}</span>
            </Button>
          </div>
        </div>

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

          <TabsContent value="pending" className="space-y-3">
            {/* Search & Risk Filter */}
            <div className="flex flex-col sm:flex-row gap-2">
              <div className="relative flex-1">
                <Search className="h-4 w-4 text-zinc-500 absolute left-3 top-2.5" />
                <Input
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="搜索路径、标题、Finder 中文名或解释..."
                  className="pl-9"
                />
              </div>
              <div className="flex flex-wrap gap-1">
                {(
                  [
                    { id: 'all', label: '全部' },
                    { id: 'safe', label: '安全' },
                    { id: 'review', label: '需审核' },
                    { id: 'backup', label: '建议冷备' },
                    { id: 'redline', label: '红线' },
                  ] as const
                ).map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    onClick={() => setRiskFilter(f.id)}
                    className={`px-2.5 py-1.5 rounded-lg text-xs font-medium border cursor-pointer transition-colors ${
                      riskFilter === f.id
                        ? 'border-sky-500 bg-sky-500/20 text-sky-200'
                        : 'border-zinc-800 bg-zinc-900 text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {f.label}
                  </button>
                ))}
              </div>
            </div>

            {filteredPending.length === 0 ? (
              <Card>
                <CardContent className="p-8 text-center text-sm text-zinc-400 space-y-1">
                  <Sparkles className="h-7 w-7 text-zinc-600 mx-auto" />
                  <div>没有符合条件的待审项目。</div>
                </CardContent>
              </Card>
            ) : (
              <div className="space-y-3">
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
              ignoreRuleMap={ignoreRuleMap}
              busy={configMutating}
              onDecisionChange={handleDecisionChange}
              onOpenIgnore={(t) => setIgnoreTarget(t)}
              onRemoveIgnore={handleRemoveIgnore}
            />
          </TabsContent>

          <TabsContent value="ignored">
            <IgnoredTab
              ignoredItems={ignoredItems}
              ignoreRules={ignoreRules}
              scanExcludes={scanExcludes}
              decisions={decisions}
              busy={configMutating}
              onDecisionChange={handleDecisionChange}
              onOpenIgnore={(t) => setIgnoreTarget(t)}
              onRemoveIgnore={handleRemoveIgnore}
              onAddScanExclude={handleAddScanExclude}
              onRemoveScanExclude={handleRemoveScanExclude}
            />
          </TabsContent>

          <TabsContent value="handled">
            <HandledTab history={itemsData?.history ?? []} />
          </TabsContent>
        </Tabs>

        {/* Terminal Apply Reminder */}
        <div className="rounded-xl border border-zinc-800 bg-zinc-900/40 px-4 py-3 text-xs text-zinc-400 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          <div>
            安全边界：Web 看板与局域网模式仅支持保存草稿计划（<code className="font-mono text-zinc-200">plan.json</code>），不会删除任何本机文件。
          </div>
          <div className="font-mono text-zinc-200 shrink-0">
            终端执行：<span className="text-sky-300">disklens apply</span>（预览） /{' '}
            <span className="text-emerald-300">disklens apply --apply</span>
          </div>
        </div>
      </main>

      {/* Mobile Sticky Bottom Save Bar (<768px) */}
      <div className="fixed bottom-0 inset-x-0 z-30 md:hidden border-t border-zinc-800 bg-zinc-950/95 backdrop-blur-md px-3 py-2.5 flex items-center justify-between gap-3">
        <div className="min-w-0">
          <div className="text-[11px] text-zinc-400 flex items-center gap-1.5">
            <span>已选 {selectedCount} 项预计释放</span>
            {isDirty && <Badge variant="warning" className="px-1.5 py-0 text-[10px]">未保存</Badge>}
          </div>
          <div className="text-sm font-bold text-emerald-400 tabular-nums">
            {formatBytes(trashBytes + backupBytes + commandBytes)}
          </div>
        </div>
        <Button type="button" size="lg" onClick={() => void handleSavePlan()} disabled={saving || loading} className="shrink-0">
          <Save className="h-4 w-4" />
          <span>{saving ? '保存中...' : '保存计划到电脑'}</span>
        </Button>
      </div>

      <IgnoreDialog
        target={ignoreTarget}
        onClose={() => setIgnoreTarget(null)}
        onSave={handleSaveIgnore}
      />
      <ToastViewport toasts={toasts} onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))} />
    </div>
  )
}
