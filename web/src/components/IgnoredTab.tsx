import { useMemo, useState } from 'react'
import { BellRing, EyeOff, FolderPlus, Plus, ShieldOff, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { ReviewItemCard } from '@/components/ReviewItemCard'
import { formatBytes } from '@/lib/utils'
import type { ActionType, IgnoreRule, ReviewItem } from '@/types/api'

interface IgnoredTabProps {
  ignoredItems: ReviewItem[]
  ignoreRules: IgnoreRule[]
  scanExcludes: string[]
  scanInclude: string[]
  decisions: Record<string, ActionType>
  busy?: boolean
  onDecisionChange: (id: string, action: ActionType) => void
  onOpenIgnore: (item: {
    title: string
    path: string
    ruleId?: string
    existingRule?: IgnoreRule
  }) => void
  onRemoveIgnore: (match: string) => Promise<void>
  onAddScanExclude: (path: string) => Promise<void>
  onRemoveScanExclude: (path: string) => Promise<void>
  onAddScanInclude: (path: string) => Promise<void>
  onRemoveScanInclude: (path: string) => Promise<void>
  onCopied?: (label: string, text?: string) => void
}

export function IgnoredTab({
  ignoredItems,
  ignoreRules,
  scanExcludes,
  scanInclude,
  decisions,
  busy = false,
  onDecisionChange,
  onOpenIgnore,
  onRemoveIgnore,
  onAddScanExclude,
  onRemoveScanExclude,
  onAddScanInclude,
  onRemoveScanInclude,
  onCopied,
}: IgnoredTabProps) {
  const [onlyWake, setOnlyWake] = useState(false)
  const [newExclude, setNewExclude] = useState('')
  const [newInclude, setNewInclude] = useState('')

  const sortedItems = useMemo(() => {
    const base = onlyWake ? ignoredItems.filter((it) => Boolean(it.wake_reason)) : ignoredItems
    return [...base].sort((a, b) => b.phys_bytes - a.phys_bytes)
  }, [ignoredItems, onlyWake])

  const ruleMap = useMemo(() => {
    const m = new Map<string, IgnoreRule>()
    for (const r of ignoreRules) {
      m.set(r.match, r)
    }
    return m
  }, [ignoreRules])

  const handleAddExclude = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!newExclude.trim() || busy) return
    try {
      await onAddScanExclude(newExclude.trim())
      setNewExclude('')
    } catch {
      // Preserve input when request fails
    }
  }

  const handleAddInclude = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!newInclude.trim() || busy) return
    try {
      await onAddScanInclude(newInclude.trim())
      setNewInclude('')
    } catch {
      // Preserve input when request fails
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-800 bg-zinc-900/60 px-4 py-3">
        <div className="space-y-0.5">
          <div className="text-sm font-medium text-zinc-100 flex items-center gap-2">
            <EyeOff className="h-4 w-4 text-zinc-400" />
            <span>审核忽略视图 — 仍统计真实物理占用</span>
          </div>
          <div className="text-xs text-zinc-400">
            总计 {ignoredItems.length} 项被忽略，实际占用{' '}
            <span className="text-zinc-200 font-semibold tabular-nums">
              {formatBytes(ignoredItems.reduce((acc, it) => acc + it.phys_bytes, 0))}
            </span>
          </div>
        </div>
        <label className="flex items-center gap-2 text-xs text-zinc-300 cursor-pointer">
          <Switch checked={onlyWake} onCheckedChange={setOnlyWake} />
          <span>仅看触发膨胀唤醒</span>
        </label>
      </div>

      {sortedItems.length === 0 ? (
        <Card>
          <CardContent className="p-6 text-center text-sm text-zinc-400">
            {onlyWake ? '当前没有触发膨胀唤醒的被忽略项目。' : '暂无被审核忽略的大体积目录。'}
          </CardContent>
        </Card>
      ) : (
        <div className="space-y-3">
          {sortedItems.map((item) => (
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
                  existingRule: it.ignore_rule ? ruleMap.get(it.ignore_rule) : undefined,
                })
              }
              onRemoveIgnore={onRemoveIgnore}
              onCopied={onCopied}
            />
          ))}
        </div>
      )}

      {/* Configured Ignore Rules */}
      <Card>
        <CardHeader>
          <CardTitle>已配置的审核忽略规则 ({ignoreRules.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {ignoreRules.length === 0 ? (
            <div className="text-xs text-zinc-500">尚未配置任何忽略规则。</div>
          ) : (
            <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-zinc-950/60">
              {ignoreRules.map((r) => (
                <div
                  key={`${r.type}:${r.match}`}
                  className="p-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2"
                >
                  <div className="space-y-1 min-w-0">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant="outline">{r.type}</Badge>
                      <code className="font-mono text-xs text-zinc-100 break-all">{r.match}</code>
                      {(r.warn_above_gb || r.warn_growth_gb) ? (
                        <Badge variant="warning">
                          <BellRing className="h-3 w-3" />
                          <span>
                            {r.warn_above_gb ? `>${r.warn_above_gb}G ` : ''}
                            {r.warn_growth_gb ? `+${r.warn_growth_gb}G` : ''}
                          </span>
                        </Badge>
                      ) : null}
                    </div>
                    {r.reason && <div className="text-xs text-zinc-400">备注：{r.reason}</div>}
                  </div>
                  <div className="flex items-center gap-2 shrink-0">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() =>
                        onOpenIgnore({
                          title: r.match,
                          path: r.match,
                          ruleId: r.type === 'rule_id' ? r.match : undefined,
                          existingRule: r,
                        })
                      }
                    >
                      调整阈值
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => onRemoveIgnore(r.match)}
                      className="text-rose-300 hover:text-rose-200"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      <span>删除</span>
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Scan Exclude (Traversal Skip) */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ShieldOff className="h-4 w-4 text-zinc-400" />
            <span>扫描跳过路径（不参与遍历统计）</span>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <p className="text-xs text-zinc-400">
            仅用于防止虚拟磁盘、云盘占位符触发下载或隐私隔离；日常不想清理但希望继续监控体积请使用上方的审核忽略。
          </p>
          <form onSubmit={handleAddExclude} className="flex gap-2">
            <Input
              value={newExclude}
              onChange={(e) => setNewExclude(e.target.value)}
              placeholder="输入跳过路径，例如 ~/Library/CloudStorage"
              className="font-mono text-xs"
            />
            <Button type="submit" size="sm" variant="secondary" disabled={busy || !newExclude.trim()}>
              <Plus className="h-3.5 w-3.5" />
              <span>添加</span>
            </Button>
          </form>
          {scanExcludes.length === 0 ? (
            <div className="text-xs text-zinc-500">尚未配置任何扫描跳过路径。</div>
          ) : (
            <div className="flex flex-wrap gap-2">
              {scanExcludes.map((p) => (
                <div
                  key={p}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-zinc-800 bg-zinc-950 px-2.5 py-1 text-xs font-mono text-zinc-300"
                >
                  <span>{p}</span>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => onRemoveScanExclude(p)}
                    className="text-zinc-500 hover:text-rose-300 cursor-pointer disabled:opacity-40"
                    title="移除扫描跳过"
                  >
                    ×
                  </button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Scan Include (Extra Scan Roots) */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <FolderPlus className="h-4 w-4 text-zinc-400" />
            <span>额外扫描路径（全盘扫描额外并入）</span>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <p className="text-xs text-zinc-400">
            默认扫描 8 个标准根目录，此处配置的路径会在全盘{' '}
            <code className="font-mono text-zinc-200">disklens scan</code> 时额外并入扫描并自动去重裁剪。
          </p>
          <form onSubmit={handleAddInclude} className="flex gap-2">
            <Input
              value={newInclude}
              onChange={(e) => setNewInclude(e.target.value)}
              placeholder="输入额外扫描路径，例如 /opt/data 或 ~/CustomData"
              className="font-mono text-xs"
            />
            <Button type="submit" size="sm" variant="secondary" disabled={busy || !newInclude.trim()}>
              <Plus className="h-3.5 w-3.5" />
              <span>添加</span>
            </Button>
          </form>
          {scanInclude.length === 0 ? (
            <div className="text-xs text-zinc-500">尚未配置任何额外扫描路径。</div>
          ) : (
            <div className="flex flex-wrap gap-2">
              {scanInclude.map((p) => (
                <div
                  key={p}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-zinc-800 bg-zinc-950 px-2.5 py-1 text-xs font-mono text-zinc-300"
                >
                  <span>{p}</span>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => onRemoveScanInclude(p)}
                    className="text-zinc-500 hover:text-rose-300 cursor-pointer disabled:opacity-40"
                    title="移除额外扫描路径"
                  >
                    ×
                  </button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
