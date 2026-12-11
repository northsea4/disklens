import { useMemo, useState } from 'react'
import { Copy, EyeOff, TrendingUp } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { ReviewItemCard } from '@/components/ReviewItemCard'
import { copyToClipboard, formatBytes, formatDateTime, formatDelta } from '@/lib/utils'
import type { ActionType, GrowthDir, IgnoreRule, ReviewItem, SnapshotMeta, SnapshotScope } from '@/types/api'

interface GrowthTrendTabProps {
  snapshots: SnapshotMeta[]
  items: ReviewItem[]
  growthDirs: GrowthDir[]
  decisions: Record<string, ActionType>
  currentSnapshotScope?: SnapshotScope
  currentSnapshotTargets?: string[]
  ignoreRuleMap?: Map<string, IgnoreRule>
  busy?: boolean
  onDecisionChange: (id: string, action: ActionType) => void
  onOpenIgnore: (item: { title: string; path: string; ruleId?: string; existingRule?: IgnoreRule }) => void
  onRemoveIgnore?: (rule: string) => void
  onCopied?: (label: string, text?: string) => void
}

export function GrowthTrendTab({
  snapshots,
  items,
  growthDirs,
  decisions,
  currentSnapshotScope = 'full',
  currentSnapshotTargets,
  ignoreRuleMap,
  busy = false,
  onDecisionChange,
  onOpenIgnore,
  onRemoveIgnore,
  onCopied,
}: GrowthTrendTabProps) {
  const [mode, setMode] = useState<'items' | 'dirs'>('items')

  const fullSnapshots = useMemo(
    () => snapshots.filter((s) => (s.scope ?? 'full') === 'full'),
    [snapshots],
  )
  const chronoSnapshots = useMemo(() => [...fullSnapshots].reverse(), [fullSnapshots])
  const isTargetedView = currentSnapshotScope === 'targeted'

  const sortedItemsByGrowth = useMemo(
    () =>
      [...items]
        .filter((it) => !it.handled && it.delta_bytes > 0)
        .sort((a, b) => b.delta_bytes - a.delta_bytes || b.phys_bytes - a.phys_bytes),
    [items],
  )

  return (
    <div className="space-y-4">
      {isTargetedView && (
        <div className="rounded-xl border border-cyan-500/30 bg-cyan-950/20 px-3.5 py-2 text-xs text-cyan-200 flex flex-wrap items-center justify-between gap-2">
          <span>
            历史磁盘趋势仅统计全盘快照；下方待审项与目录增长对比同目标历史定向扫描
            {currentSnapshotTargets && currentSnapshotTargets.length > 0
              ? `（${currentSnapshotTargets.join('、')}）`
              : ''}
            。
          </span>
        </div>
      )}

      {/* Multi-Snapshot Disk History Chart */}
      <Card>
        <CardHeader className="pb-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle className="flex items-center gap-2">
              <TrendingUp className="h-4 w-4 text-sky-400" />
              <span>历史快照磁盘空间变化 ({chronoSnapshots.length} 份全盘快照)</span>
            </CardTitle>
            {chronoSnapshots.length >= 2 && (
              <span className="text-xs text-zinc-400">
                对比区间：{chronoSnapshots[0].id} → {chronoSnapshots[chronoSnapshots.length - 1].id}
              </span>
            )}
          </div>
        </CardHeader>
        <CardContent>
          {chronoSnapshots.length === 0 ? (
            <div className="text-xs text-zinc-500 py-4">暂无全盘快照记录。</div>
          ) : (
            <div className="space-y-2.5">
              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2">
                {chronoSnapshots.slice(-8).map((s, idx, arr) => {
                  const prev = idx > 0 ? arr[idx - 1] : null
                  const freeDiff = prev ? s.root_free_bytes - prev.root_free_bytes : 0
                  return (
                    <div
                      key={s.id}
                      className="rounded-lg border border-zinc-800 bg-zinc-950/80 p-2.5 space-y-1.5"
                    >
                      <div className="flex items-center justify-between text-[11px] text-zinc-400">
                        <span className="font-mono truncate">{formatDateTime(s.created_at)}</span>
                        <span className="tabular-nums">{s.root_used_pct.toFixed(1)}%</span>
                      </div>
                      <div className="h-2 w-full rounded-full bg-zinc-800 overflow-hidden">
                        <div
                          className={`h-full ${
                            s.root_used_pct >= 88
                              ? 'bg-rose-500'
                              : s.root_used_pct >= 75
                                ? 'bg-amber-400'
                                : 'bg-sky-500'
                          }`}
                          style={{ width: `${Math.min(100, s.root_used_pct)}%` }}
                        />
                      </div>
                      <div className="flex items-center justify-between text-xs tabular-nums">
                        <span className="text-zinc-200 font-medium">
                          余 {formatBytes(s.root_free_bytes)}
                        </span>
                        {prev && freeDiff !== 0 && (
                          <span className={freeDiff > 0 ? 'text-emerald-400' : 'text-amber-400'}>
                            {freeDiff > 0 ? `+${formatBytes(freeDiff)}` : `-${formatBytes(Math.abs(freeDiff))}`}
                          </span>
                        )}
                      </div>
                    </div>
                  )
                })}
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Growth Ranking Switch */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="inline-flex rounded-lg border border-zinc-800 bg-zinc-900 p-1 gap-1">
          <button
            type="button"
            onClick={() => setMode('items')}
            className={`px-3 py-1.5 rounded-md text-xs font-medium cursor-pointer transition-colors ${
              mode === 'items' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200'
            }`}
          >
            待审项按增长排行 ({sortedItemsByGrowth.length})
          </button>
          <button
            type="button"
            onClick={() => setMode('dirs')}
            className={`px-3 py-1.5 rounded-md text-xs font-medium cursor-pointer transition-colors ${
              mode === 'dirs' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200'
            }`}
          >
            目录物理增长明细 ({growthDirs.length})
          </button>
        </div>
        <span className="text-xs text-zinc-400">
          {isTargetedView
            ? '基于同目标历史定向扫描的物理占用增量排序'
            : '基于当前快照与前一份全盘快照的物理占用增量排序'}
        </span>
      </div>

      {mode === 'items' ? (
        <div className="space-y-3">
          {sortedItemsByGrowth.length === 0 ? (
            <Card>
              <CardContent className="p-6 text-center text-sm text-zinc-400">
                当前暂无发生体积增长的待审项。执行多次 <code className="font-mono text-zinc-200">disklens scan</code> 后可对比增长差值。
              </CardContent>
            </Card>
          ) : (
            sortedItemsByGrowth.map((item) => (
              <ReviewItemCard
                key={item.id}
                item={item}
                decision={decisions[item.id] ?? 'keep'}
                busy={busy}
                onDecisionChange={onDecisionChange}
                onOpenIgnore={(it) =>
                  onOpenIgnore({
                    title: it.title,
                    path: it.paths?.[0] || it.path,
                    ruleId: it.rule_id,
                    existingRule: it.ignore_rule ? ignoreRuleMap?.get(it.ignore_rule) : undefined,
                  })
                }
                onRemoveIgnore={onRemoveIgnore}
                onCopied={onCopied}
              />
            ))
          )}
        </div>
      ) : (
        <Card>
          <CardContent className="p-0 divide-y divide-zinc-800/80">
            {growthDirs.length === 0 ? (
              <div className="p-6 text-center text-sm text-zinc-400">
                当前仅有一份快照或尚未检测到明显增长目录。至少执行两次 <code className="font-mono">disklens scan</code> 后即可追踪目录增长。
              </div>
            ) : (
              growthDirs.map((d) => (
                <div
                  key={d.path}
                  className="p-3.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2 hover:bg-zinc-900/60"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono text-xs text-[#8ab4f8] break-all">{d.path}</span>
                      <button
                        type="button"
                        onClick={async () => {
                          if (await copyToClipboard(d.path)) onCopied?.('路径', d.path)
                        }}
                        className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] bg-zinc-800/70 text-zinc-400 hover:bg-sky-500/15 hover:text-sky-200 cursor-pointer shrink-0"
                      >
                        <Copy className="h-3 w-3" />
                        <span>复制路径</span>
                      </button>
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-[11px] text-zinc-400">
                      <span>总占用 {formatBytes(d.phys_bytes)}</span>
                      <span>· {d.files.toLocaleString()} 文件</span>
                      <span>· 修改 {d.mtime}</span>
                    </div>
                  </div>
                  <div className="flex items-center justify-between sm:justify-end gap-2 shrink-0">
                    <Badge variant="warning" className="font-mono tabular-nums">
                      {formatDelta(d.delta_bytes)}
                    </Badge>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => onOpenIgnore({ title: d.path, path: d.path })}
                    >
                      <EyeOff className="h-3.5 w-3.5" />
                      <span>忽略</span>
                    </Button>
                  </div>
                </div>
              ))
            )}
          </CardContent>
        </Card>
      )}
    </div>
  )
}
