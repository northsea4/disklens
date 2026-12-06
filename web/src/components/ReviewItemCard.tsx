import { AlertTriangle, BellRing, EyeOff, Lock, Terminal, PackageCheck, Trash2, ShieldCheck } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { cn, formatBytes, formatDelta } from '@/lib/utils'
import type { ActionType, ReviewItem } from '@/types/api'

interface ReviewItemCardProps {
  item: ReviewItem
  decision: ActionType
  busy?: boolean
  onDecisionChange: (id: string, action: ActionType) => void
  onOpenIgnore: (item: ReviewItem) => void
  onRemoveIgnore?: (rule: string) => void
}

const sourceLabel: Record<ReviewItem['source'], string> = {
  builtin: '内置规则',
  artifact: '构建产物',
  orphan: '卸载残留',
  agent: 'Agent 取证',
}

const costBadge: Record<ReviewItem['re_download_cost'], { label: string; variant: 'safe' | 'info' | 'warning' | 'danger' }> = {
  zero: { label: '零重下成本', variant: 'safe' },
  low: { label: '低重下成本', variant: 'info' },
  high: { label: '高重下成本', variant: 'warning' },
  irreplaceable: { label: '不可重建', variant: 'danger' },
}

const riskBadge: Record<ReviewItem['risk'], { label: string; variant: 'safe' | 'warning' | 'purple' | 'danger' }> = {
  safe: { label: '安全', variant: 'safe' },
  review: { label: '需审核', variant: 'warning' },
  backup: { label: '建议冷备', variant: 'purple' },
  redline: { label: '红线保护', variant: 'danger' },
}

export function ReviewItemCard({
  item,
  decision,
  busy = false,
  onDecisionChange,
  onOpenIgnore,
  onRemoveIgnore,
}: ReviewItemCardProps) {
  const isRedline = item.risk === 'redline' || item.action_mode === 'redline'
  const isCLIDirect = item.action_mode === 'cli_direct'
  const cost = costBadge[item.re_download_cost] ?? { label: item.re_download_cost, variant: 'info' as const }
  const risk = riskBadge[item.risk] ?? { label: item.risk, variant: 'warning' as const }
  const hasWake = Boolean(item.wake_reason)

  return (
    <Card
      className={cn(
        'transition-colors',
        hasWake && 'border-amber-500/60 bg-amber-950/15',
        isRedline && 'border-rose-500/35 bg-rose-950/10',
        decision !== 'keep' && !isRedline && 'border-sky-500/50 bg-sky-950/10',
      )}
    >
      <CardContent className="p-3.5 md:p-4 space-y-3">
        {/* Bloat Watchdog Alert Banner */}
        {hasWake && (
          <div className="rounded-lg border border-amber-500/50 bg-amber-500/15 px-3 py-2 text-xs text-amber-200 flex items-start gap-2">
            <BellRing className="h-4 w-4 shrink-0 text-amber-400 mt-0.5" />
            <div>
              <span className="font-semibold">膨胀唤醒 (Bloat Watchdog)：</span>
              <span>{item.wake_reason}</span>
              {item.ignore_reason && <span className="text-amber-300/80"> · 原忽略备注：{item.ignore_reason}</span>}
            </div>
          </div>
        )}

        {/* Top Row: Title + Footprint */}
        <div className="flex flex-col md:flex-row md:items-start justify-between gap-2.5">
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-semibold text-sm md:text-base text-white break-words">
                {item.title}
              </span>
              {item.localized_name && (
                <Badge variant="outline" className="text-sky-300 border-sky-500/30">
                  Finder: {item.localized_name}
                </Badge>
              )}
              <Badge variant={risk.variant}>{risk.label}</Badge>
              <Badge variant={cost.variant}>{cost.label}</Badge>
              <Badge variant="default">{sourceLabel[item.source] || item.source}</Badge>
            </div>

            <div className="font-mono text-xs text-zinc-400 break-all">{item.path}</div>
            <p className="text-xs text-zinc-300/90 leading-relaxed">{item.explain}</p>
          </div>

          <div className="flex md:flex-col items-baseline md:items-end justify-between shrink-0 gap-1 border-t md:border-t-0 border-zinc-800/70 pt-2 md:pt-0">
            <div className="text-lg md:text-xl font-bold tabular-nums text-white">
              {formatBytes(item.phys_bytes)}
            </div>
            <div className="flex items-center gap-2 text-[11px] tabular-nums text-zinc-400">
              {item.delta_bytes !== 0 && (
                <span
                  className={cn(
                    'font-medium',
                    item.delta_bytes > 0 ? 'text-amber-400' : 'text-emerald-400',
                  )}
                >
                  {formatDelta(item.delta_bytes)}
                </span>
              )}
              <span>{item.files.toLocaleString()} 文件</span>
              <span>· {item.mtime || '—'}</span>
            </div>
          </div>
        </div>

        {/* Running Process Warning */}
        {item.running_warnings && item.running_warnings.length > 0 && (
          <div className="rounded-lg border border-amber-500/40 bg-amber-950/40 px-3 py-1.5 text-xs text-amber-200 flex items-center gap-2">
            <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-amber-400" />
            <span>运行中进程警告：{item.running_warnings.join('、')} 正在运行，清理前建议退出相关应用。</span>
          </div>
        )}

        {/* Direct CLI Purge Explicit Warning */}
        {isCLIDirect && (
          <div className="rounded-lg border border-orange-500/50 bg-orange-950/45 px-3 py-2 text-xs text-orange-100 space-y-1">
            <div className="flex items-center gap-1.5 font-semibold text-orange-300">
              <Terminal className="h-3.5 w-3.5 shrink-0" />
              <span>⚠️ 官方 CLI 直清：不经过系统废纸篓，无法从废纸篓放回原处</span>
            </div>
            {item.command && (
              <div className="font-mono text-[11px] text-orange-200/95 bg-black/35 rounded px-2 py-1 break-all">
                $ {item.command}
              </div>
            )}
          </div>
        )}

        {/* Bottom Controls: Segmented Actions + Ignore */}
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2 pt-1">
          {isRedline ? (
            <div className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-xs font-medium text-rose-200">
              <Lock className="h-3.5 w-3.5 text-rose-400" />
              <span>红线目录已锁定保留，严禁删除</span>
            </div>
          ) : isCLIDirect ? (
            <div className="grid grid-cols-2 sm:inline-flex rounded-lg border border-zinc-800 bg-zinc-950 p-1 gap-1 w-full sm:w-auto">
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'keep')}
                className={cn(
                  'min-h-10 sm:min-h-8 px-3 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1.5',
                  decision === 'keep'
                    ? 'bg-zinc-800 text-white shadow-sm'
                    : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                <ShieldCheck className="h-3.5 w-3.5" />
                <span>保留</span>
              </button>
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'command')}
                className={cn(
                  'min-h-10 sm:min-h-8 px-3 rounded-md text-xs font-semibold transition-colors cursor-pointer flex items-center justify-center gap-1.5',
                  decision === 'command'
                    ? 'bg-orange-500 text-zinc-950 shadow-sm'
                    : 'text-orange-300/90 hover:bg-orange-500/15',
                )}
              >
                <Terminal className="h-3.5 w-3.5" />
                <span>纳入直清命令</span>
              </button>
            </div>
          ) : (
            <div className="grid grid-cols-3 sm:inline-flex rounded-lg border border-zinc-800 bg-zinc-950 p-1 gap-1 w-full sm:w-auto">
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'keep')}
                className={cn(
                  'min-h-10 sm:min-h-8 px-2.5 sm:px-3 rounded-md text-xs font-medium transition-colors cursor-pointer',
                  decision === 'keep'
                    ? 'bg-zinc-800 text-white shadow-sm'
                    : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                保留
              </button>
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'backup_then_trash')}
                className={cn(
                  'min-h-10 sm:min-h-8 px-2.5 sm:px-3 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1',
                  decision === 'backup_then_trash'
                    ? 'bg-violet-500 text-white shadow-sm font-semibold'
                    : 'text-violet-300/90 hover:bg-violet-500/15',
                )}
              >
                <PackageCheck className="h-3.5 w-3.5 hidden sm:inline" />
                <span>冷备后清</span>
              </button>
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'trash')}
                className={cn(
                  'min-h-10 sm:min-h-8 px-2.5 sm:px-3 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1',
                  decision === 'trash'
                    ? 'bg-sky-500 text-zinc-950 shadow-sm font-semibold'
                    : 'text-sky-300/90 hover:bg-sky-500/15',
                )}
              >
                <Trash2 className="h-3.5 w-3.5 hidden sm:inline" />
                <span>进废纸篓</span>
              </button>
            </div>
          )}

          <div className="flex items-center justify-end gap-2">
            {item.ignored && item.ignore_rule && onRemoveIgnore ? (
              <>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={busy}
                  onClick={() => onOpenIgnore(item)}
                >
                  调整阈值
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="warning"
                  disabled={busy}
                  onClick={() => onRemoveIgnore(item.ignore_rule!)}
                >
                  取消忽略
                </Button>
              </>
            ) : (
              !isRedline && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  onClick={() => onOpenIgnore(item)}
                  className="text-zinc-400 hover:text-zinc-100"
                >
                  <EyeOff className="h-3.5 w-3.5" />
                  <span>忽略</span>
                </Button>
              )
            )}
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
