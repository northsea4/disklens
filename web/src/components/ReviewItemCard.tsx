import { useState } from 'react'
import {
  AlertTriangle,
  BellRing,
  Check,
  Copy,
  EyeOff,
  Lock,
  PackageCheck,
  ShieldCheck,
  Terminal,
  Trash2,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { cn, copyToClipboard, formatBytes, formatDelta } from '@/lib/utils'
import type { ActionType, ReviewItem } from '@/types/api'

interface ReviewItemCardProps {
  item: ReviewItem
  decision: ActionType
  busy?: boolean
  onDecisionChange: (id: string, action: ActionType) => void
  onOpenIgnore: (item: ReviewItem) => void
  onRemoveIgnore?: (rule: string) => void
  onCopied?: (label: string, text: string) => void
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

const sourceBadge: Record<
  ReviewItem['source'],
  { label: string; variant: 'default' | 'info' | 'warning' | 'purple' | 'outline'; className?: string }
> = {
  builtin: { label: '内置规则', variant: 'outline' },
  artifact: { label: '构建产物', variant: 'info' },
  orphan: { label: '卸载残留', variant: 'warning' },
  agent: { label: 'AI 取证', variant: 'purple' },
  targeted: {
    label: '定向发现',
    variant: 'info',
    className: 'border-cyan-500/35 bg-cyan-500/15 text-cyan-300',
  },
}

export function ReviewItemCard({
  item,
  decision,
  busy = false,
  onDecisionChange,
  onOpenIgnore,
  onRemoveIgnore,
  onCopied,
}: ReviewItemCardProps) {
  const [copiedKey, setCopiedKey] = useState<'path' | 'cmd' | null>(null)
  const isRedline = item.risk === 'redline' || item.action_mode === 'redline'
  const isCLIDirect = item.action_mode === 'cli_direct'
  const cost = costBadge[item.re_download_cost] ?? { label: item.re_download_cost, variant: 'info' as const }
  const risk = riskBadge[item.risk] ?? { label: item.risk, variant: 'warning' as const }
  const source = sourceBadge[item.source]
  const hasWake = Boolean(item.wake_reason)

  const handleCopy = async (key: 'path' | 'cmd', label: string, text: string) => {
    const ok = await copyToClipboard(text)
    if (ok) {
      setCopiedKey(key)
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1600)
      onCopied?.(label, text)
    }
  }

  const edgeBarClass = hasWake
    ? 'before:bg-amber-400 border-amber-500/45'
    : isRedline
      ? 'before:bg-rose-500/65'
      : decision === 'backup_then_trash'
        ? 'before:bg-violet-500 border-violet-500/45'
        : decision === 'command'
          ? 'before:bg-orange-500 border-orange-500/45'
          : decision === 'trash'
            ? 'before:bg-sky-500 border-sky-500/40'
            : 'before:bg-transparent'

  return (
    <Card
      className={cn(
        'relative overflow-hidden transition-colors hover:border-zinc-700/90',
        'before:absolute before:inset-y-0 before:left-0 before:w-[3px] before:transition-colors',
        edgeBarClass,
      )}
    >
      <CardContent className="px-3.5 py-2.5 space-y-2">
        {/* Bloat Watchdog Alert Banner (fit-content width) */}
        {hasWake && (
          <div className="inline-flex w-fit max-w-full items-start gap-2 rounded-lg border border-amber-500/45 bg-amber-500/12 px-2.5 py-1 text-xs text-amber-200">
            <BellRing className="h-3.5 w-3.5 shrink-0 text-amber-400 mt-0.5" />
            <div>
              <span className="font-semibold">膨胀唤醒：</span>
              <span>{item.wake_reason}</span>
              {item.ignore_reason && <span className="text-amber-300/80"> · 原忽略备注：{item.ignore_reason}</span>}
            </div>
          </div>
        )}

        {/* Top Row: Title + Path + Explain + Warnings | Right Size */}
        <div className="flex flex-col md:flex-row md:items-start justify-between gap-2.5">
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-semibold text-sm md:text-[14.5px] leading-snug text-white break-words">
                {item.title}
              </span>
              {item.localized_name && (
                <Badge variant="info">Finder: {item.localized_name}</Badge>
              )}
              <Badge variant={risk.variant}>{risk.label}</Badge>
              <Badge variant={cost.variant}>{cost.label}</Badge>
              {source && (
                <Badge variant={source.variant} className={source.className}>
                  {source.label}
                </Badge>
              )}
              {item.category && (
                <span className="rounded-md bg-zinc-800/80 px-1.5 py-0.5 text-[11px] leading-tight text-zinc-400">
                  {item.category}
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-mono text-[11.5px] leading-snug text-[#8ab4f8] break-all">{item.path}</span>
              <button
                type="button"
                onClick={() => void handleCopy('path', '路径', item.path)}
                className="inline-flex items-center gap-1 rounded px-1.5 py-0 text-[11px] leading-5 bg-zinc-800/70 text-zinc-400 hover:bg-sky-500/15 hover:text-sky-200 transition-colors cursor-pointer shrink-0"
                title="复制路径"
              >
                {copiedKey === 'path' ? (
                  <>
                    <Check className="h-3 w-3 text-emerald-400" />
                    <span className="text-emerald-300">已复制</span>
                  </>
                ) : (
                  <>
                    <Copy className="h-3 w-3" />
                    <span>复制路径</span>
                  </>
                )}
              </button>
            </div>

            <p className="text-xs text-zinc-300/90 leading-snug">{item.explain}</p>

            {/* Running Process Warning (auto-width) */}
            {item.running_warnings && item.running_warnings.length > 0 && (
              <div className="pt-1">
                <div className="inline-flex w-fit max-w-full items-center gap-1.5 rounded-lg border border-amber-500/40 bg-amber-950/35 px-2.5 py-1.5 text-xs text-amber-200">
                  <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-amber-400" />
                  <span>运行中进程警告：{item.running_warnings.join('、')} 正在运行，清理前建议退出相关应用。</span>
                </div>
              </div>
            )}

            {/* Direct CLI Purge Explicit Warning (auto-width) */}
            {isCLIDirect && (
              <div className="pt-1">
                <div className="inline-flex flex-col w-fit max-w-full rounded-lg border border-orange-500/45 bg-orange-950/35 px-3 py-2 text-xs text-orange-100 gap-1.5">
                  <div className="flex items-center gap-1.5 font-semibold text-orange-300">
                    <Terminal className="h-3.5 w-3.5 shrink-0" />
                    <span>官方 CLI 直清：不经过系统废纸篓，无法从废纸篓放回原处</span>
                  </div>
                  {item.command && (
                    <div className="flex items-center justify-between gap-3 rounded-md border border-orange-500/20 bg-black/40 px-2.5 py-1 font-mono text-[11px] text-orange-200/95">
                      <span className="break-all">$ {item.command}</span>
                      <button
                        type="button"
                        onClick={() => void handleCopy('cmd', '命令', item.command!)}
                        className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-sans bg-zinc-800/80 text-zinc-300 hover:bg-orange-500/20 hover:text-orange-100 transition-colors cursor-pointer shrink-0"
                      >
                        {copiedKey === 'cmd' ? (
                          <>
                            <Check className="h-3 w-3 text-emerald-400" />
                            <span className="text-emerald-300">已复制</span>
                          </>
                        ) : (
                          <>
                            <Copy className="h-3 w-3" />
                            <span>复制命令</span>
                          </>
                        )}
                      </button>
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Right Column: Size & Meta */}
          <div className="flex md:flex-col items-baseline md:items-end justify-between shrink-0 gap-1 border-t md:border-t-0 border-zinc-800/70 pt-2 md:pt-0">
            <div className="text-lg md:text-[19px] font-bold tabular-nums text-white tracking-tight">
              {formatBytes(item.phys_bytes)}
            </div>
            <div className="flex items-center gap-2 text-[11px] tabular-nums text-zinc-400">
              {item.delta_bytes !== 0 && (
                <span
                  className={cn(
                    'font-semibold',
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

        {/* Bottom Controls: Right-aligned Action Buttons + Ignore on their right */}
        <div className="flex flex-col sm:flex-row sm:items-center justify-end gap-1.5 pt-1.5 border-t border-zinc-800/60">
          {isRedline ? (
            <div className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/40 bg-rose-950/35 px-2.5 py-1 text-xs font-medium text-rose-200 self-end sm:self-auto">
              <Lock className="h-3.5 w-3.5 text-rose-400" />
              <span>红线目录已锁定保留，严禁删除</span>
            </div>
          ) : isCLIDirect ? (
            <div className="grid grid-cols-2 sm:inline-flex rounded-lg border border-zinc-800 bg-zinc-950 p-0.5 gap-0.5 w-full sm:w-auto">
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'keep')}
                className={cn(
                  'h-8 sm:h-7 px-2.5 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1.5',
                  decision === 'keep'
                    ? 'bg-zinc-800 text-white shadow-sm font-semibold'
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
                  'h-8 sm:h-7 px-2.5 rounded-md text-xs font-semibold transition-colors cursor-pointer flex items-center justify-center gap-1.5',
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
            <div className="grid grid-cols-3 sm:inline-flex rounded-lg border border-zinc-800 bg-zinc-950 p-0.5 gap-0.5 w-full sm:w-auto">
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'keep')}
                className={cn(
                  'h-8 sm:h-7 px-2.5 rounded-md text-xs font-medium transition-colors cursor-pointer',
                  decision === 'keep'
                    ? 'bg-zinc-800 text-white shadow-sm font-semibold'
                    : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                保留
              </button>
              <button
                type="button"
                onClick={() => onDecisionChange(item.id, 'backup_then_trash')}
                className={cn(
                  'h-8 sm:h-7 px-2.5 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1',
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
                  'h-8 sm:h-7 px-2.5 rounded-md text-xs font-medium transition-colors cursor-pointer flex items-center justify-center gap-1',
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

          {item.ignored && item.ignore_rule && onRemoveIgnore ? (
            <div className="flex items-center justify-end gap-1.5">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={busy}
                onClick={() => onOpenIgnore(item)}
                className="h-7 px-2"
              >
                调整阈值
              </Button>
              <Button
                type="button"
                size="sm"
                variant="warning"
                disabled={busy}
                onClick={() => onRemoveIgnore(item.ignore_rule!)}
                className="h-7 px-2"
              >
                取消忽略
              </Button>
            </div>
          ) : (
            !isRedline && (
              <div className="flex items-center justify-end">
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  onClick={() => onOpenIgnore(item)}
                  className="h-7 px-2 text-zinc-400 hover:text-zinc-100"
                >
                  <EyeOff className="h-3.5 w-3.5" />
                  <span>忽略</span>
                </Button>
              </div>
            )
          )}
        </div>
      </CardContent>
    </Card>
  )
}
