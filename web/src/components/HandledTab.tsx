import { CheckCircle2, Archive, Terminal, Trash2, AlertCircle } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { formatBytes, formatDateTime } from '@/lib/utils'
import type { HistoryEntry } from '@/types/api'

const actionText: Record<string, string> = {
  backup_then_trash: '冷备归档后移入废纸篓',
  trash: '移入系统废纸篓',
  command: '官方 CLI 直清',
}

export function HandledTab({ history }: { history: HistoryEntry[] }) {
  if (history.length === 0) {
    return (
      <Card>
        <CardContent className="p-8 text-center space-y-2">
          <CheckCircle2 className="h-8 w-8 text-zinc-600 mx-auto" />
          <div className="text-sm font-medium text-zinc-300">暂无已执行记录 (Execution History)</div>
          <div className="text-xs text-zinc-500">
            保存清理计划并在本机终端运行 <code className="font-mono text-zinc-300">disklens apply --apply</code> 后，已处理条目会自动归档到此视图。
          </div>
        </CardContent>
      </Card>
    )
  }

  return (
    <div className="space-y-3">
      {history.map((entry, idx) => (
        <Card key={`${entry.id}-${entry.executed_at}-${idx}`}>
          <CardContent className="p-4 space-y-2">
            <div className="flex flex-col sm:flex-row sm:items-start justify-between gap-2">
              <div className="space-y-1 min-w-0">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-semibold text-sm text-white">{entry.title}</span>
                  <Badge variant={entry.status === 'completed' ? 'safe' : 'danger'}>
                    {entry.status === 'completed' ? '已执行' : '执行失败'}
                  </Badge>
                  <Badge variant="outline">
                    {entry.action === 'backup_then_trash' && <Archive className="h-3 w-3 text-violet-400" />}
                    {entry.action === 'trash' && <Trash2 className="h-3 w-3 text-sky-400" />}
                    {entry.action === 'command' && <Terminal className="h-3 w-3 text-amber-400" />}
                    <span>{actionText[entry.action] || entry.action}</span>
                  </Badge>
                  {entry.status === 'completed' && entry.action !== 'command' && (
                    <Badge variant={entry.exists_on_disk ? 'warning' : 'default'}>
                      {entry.exists_on_disk ? '磁盘上已重新出现' : '已从本机移除'}
                    </Badge>
                  )}
                </div>
                <div className="font-mono text-xs text-zinc-400 break-all">{entry.path}</div>
              </div>
              <div className="flex sm:flex-col items-baseline sm:items-end justify-between shrink-0 gap-1">
                <div className={entry.status === 'completed' ? 'text-base font-bold tabular-nums text-emerald-300' : 'text-base font-bold tabular-nums text-rose-300'}>
                  {formatBytes(entry.phys_bytes)}
                </div>
                <div className="text-[11px] text-zinc-400">{formatDateTime(entry.executed_at)}</div>
              </div>
            </div>

            {entry.archive_path && (
              <div className="rounded-lg border border-violet-500/30 bg-violet-950/25 px-3 py-2 text-xs space-y-1">
                <div className="text-violet-200 font-mono break-all">
                  冷备归档：{entry.archive_path}
                </div>
                {entry.sha256 && (
                  <div className="text-[11px] text-zinc-400 font-mono break-all">
                    SHA-256：{entry.sha256}
                  </div>
                )}
                {entry.restore_path && (
                  <div className="text-[11px] text-zinc-400 font-mono break-all">
                    一键还原：{entry.restore_path}
                  </div>
                )}
              </div>
            )}

            {entry.command && (
              <div className="rounded-lg border border-zinc-800 bg-zinc-950 px-3 py-1.5 text-xs font-mono text-amber-200 break-all">
                $ {entry.command}
              </div>
            )}

            {entry.error && (
              <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-1.5 text-xs text-rose-200 flex items-center gap-1.5">
                <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                <span>{entry.error}</span>
              </div>
            )}
          </CardContent>
        </Card>
      ))}
    </div>
  )
}
