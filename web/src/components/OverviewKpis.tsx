import { AlertTriangle, HardDrive, PackageCheck, ShieldAlert, Trash2, Terminal } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  findMatchingVolume,
  formatBytes,
  formatFsType,
  isExfatLike,
} from '@/lib/utils'
import type { OverviewResponse } from '@/types/api'

const TWO_GIB = 2 * 1024 ** 3

interface OverviewKpisProps {
  overview: OverviewResponse | null
  backupRoot: string
  onBackupRootChange: (val: string) => void
  trashBytes: number
  backupBytes: number
  commandBytes: number
}

export function OverviewKpis({
  overview,
  backupRoot,
  onBackupRootChange,
  trashBytes,
  backupBytes,
  commandBytes,
}: OverviewKpisProps) {
  const root = overview?.root_disk
  const totalBytes = root?.total_bytes ?? 0
  const usedBytes = root?.used_bytes ?? 0
  const freeBytes = root?.free_bytes ?? 0
  const usedPct = root?.used_pct ?? 0

  const plannedTotal = trashBytes + backupBytes + commandBytes
  const projectedFree = freeBytes + plannedTotal
  const projectedPct = totalBytes > 0 ? Math.max(0, ((usedBytes - plannedTotal) / totalBytes) * 100) : usedPct

  const volumes = overview?.external_volumes ?? []
  const selectedVol = findMatchingVolume(volumes, backupRoot)
  const normalizedBackupRoot = backupRoot.trim().replace(/\/+$/, '')
  const normalizedVolPath = selectedVol ? selectedVol.path.replace(/\/+$/, '') : ''
  const hasCustomSubdir = Boolean(
    selectedVol && normalizedBackupRoot && normalizedBackupRoot !== normalizedVolPath,
  )
  const isExfat = isExfatLike(selectedVol?.fs_type)
  const backupInsufficient =
    backupBytes > 0 && selectedVol != null && backupBytes + TWO_GIB > selectedVol.free_bytes
  const backupMissingVol = backupBytes > 0 && !selectedVol

  const selectValue = selectedVol ? selectedVol.path : backupRoot || '__none__'

  const handleVolumeSelect = (val: string) => {
    if (val === '__none__') {
      onBackupRootChange('')
      return
    }
    onBackupRootChange(val.replace(/\/+$/, ''))
  }

  return (
    <div className="grid grid-cols-1 lg:grid-cols-3 gap-2.5">
      {/* SSD Capacity */}
      <Card className="bg-zinc-900/80">
        <CardContent className="px-3.5 py-3 space-y-2">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs font-medium text-zinc-400">
              <HardDrive className="h-4 w-4 text-sky-400" />
              <span>内置 SSD 空间 ({formatFsType(root?.fs_type)})</span>
            </div>
            <Badge variant={usedPct >= 88 ? 'danger' : usedPct >= 75 ? 'warning' : 'safe'}>
              已用 {usedPct.toFixed(1)}%
            </Badge>
          </div>
          <div className="flex items-baseline justify-between">
            <div className="text-xl font-bold tabular-nums text-white">
              可用 {formatBytes(freeBytes)}
            </div>
            <div className="text-xs text-zinc-400 tabular-nums">
              总计 {formatBytes(totalBytes)}
            </div>
          </div>
          <div className="h-2.5 w-full overflow-hidden rounded-full bg-zinc-800 flex">
            <div
              className="h-full bg-sky-500 transition-all duration-300"
              style={{ width: `${Math.min(100, projectedPct)}%` }}
            />
            {plannedTotal > 0 && totalBytes > 0 && (
              <div
                className="h-full bg-emerald-400/80 transition-all duration-300"
                style={{ width: `${Math.min(100 - projectedPct, (plannedTotal / totalBytes) * 100)}%` }}
              />
            )}
          </div>
          <div className="flex items-center justify-between text-xs text-zinc-400">
            <span>审核后预计剩余</span>
            <span className="font-semibold text-emerald-300 tabular-nums">
              {formatBytes(projectedFree)}
              {plannedTotal > 0 && ` (+${formatBytes(plannedTotal)})`}
            </span>
          </div>
        </CardContent>
      </Card>

      {/* Planned Release Breakdown */}
      <Card className="bg-zinc-900/80">
        <CardContent className="px-3.5 py-3 space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-zinc-400">本轮计划预计释放</span>
            <span className="text-lg font-bold text-emerald-400 tabular-nums">
              {formatBytes(plannedTotal)}
            </span>
          </div>
          <div className="grid grid-cols-3 gap-2 pt-1">
            <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 p-2">
              <div className="flex items-center gap-1 text-[11px] text-zinc-400">
                <Trash2 className="h-3 w-3 text-sky-400" />
                <span>废纸篓</span>
              </div>
              <div className="mt-1 text-sm font-semibold tabular-nums text-zinc-100">
                {formatBytes(trashBytes)}
              </div>
            </div>
            <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 p-2">
              <div className="flex items-center gap-1 text-[11px] text-zinc-400">
                <PackageCheck className="h-3 w-3 text-violet-400" />
                <span>冷备归档</span>
              </div>
              <div className="mt-1 text-sm font-semibold tabular-nums text-zinc-100">
                {formatBytes(backupBytes)}
              </div>
            </div>
            <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 p-2">
              <div className="flex items-center gap-1 text-[11px] text-amber-300">
                <Terminal className="h-3 w-3 text-amber-400" />
                <span>CLI 直清</span>
              </div>
              <div className="mt-1 text-sm font-semibold tabular-nums text-amber-200">
                {formatBytes(commandBytes)}
              </div>
            </div>
          </div>
          {commandBytes > 0 && (
            <div className="text-[11px] text-amber-300/90 flex items-center gap-1">
              <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
              <span>CLI 直清项将绕过废纸篓直接释放，终端确认后生效</span>
            </div>
          )}
        </CardContent>
      </Card>

      {/* External Cold Backup Target */}
      <Card id="kpi-backup-card" className="bg-zinc-900/80">
        <CardContent className="px-3.5 py-3 space-y-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-zinc-400">外置冷备目标卷</span>
            {selectedVol && (
              <Badge variant={isExfat ? 'info' : 'outline'}>
                {formatFsType(selectedVol.fs_type)} · 余 {formatBytes(selectedVol.free_bytes)}
              </Badge>
            )}
          </div>
          <Select value={selectValue} onValueChange={handleVolumeSelect}>
            <SelectTrigger>
              <SelectValue placeholder="选择外置磁盘 (/Volumes/*)..." />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__none__">暂不选择外置卷</SelectItem>
              {backupRoot && !selectedVol && (
                <SelectItem value={backupRoot}>
                  {backupRoot} (当前未挂载)
                </SelectItem>
              )}
              {volumes.map((v) => (
                <SelectItem key={v.path} value={v.path}>
                  {v.path} ({formatFsType(v.fs_type)} · 可用 {formatBytes(v.free_bytes)})
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {hasCustomSubdir && (
            <div className="text-[11px] text-zinc-400 truncate" title={backupRoot}>
              自定义归档路径：<code className="font-mono text-zinc-200">{backupRoot}</code>
            </div>
          )}
          {backupMissingVol && (
            <div className="rounded-lg border border-rose-500/40 bg-rose-950/50 px-2.5 py-1.5 text-[11px] text-rose-200 flex items-start gap-1.5">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-rose-400 mt-0.5" />
              <span>已勾选 {formatBytes(backupBytes)} 冷备项，请先挂载并选择一个外置盘。</span>
            </div>
          )}
          {backupInsufficient && selectedVol && (
            <div className="rounded-lg border border-rose-500/50 bg-rose-950/60 px-2.5 py-1.5 text-[11px] text-rose-200 flex items-start gap-1.5">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-rose-400 mt-0.5" />
              <span>
                外置盘空间不足！冷备需 {formatBytes(backupBytes)} + 2 GiB 安全余量，当前仅剩{' '}
                {formatBytes(selectedVol.free_bytes)}。
              </span>
            </div>
          )}
          {isExfat && !backupInsufficient && (
            <div className="rounded-lg border border-sky-500/35 bg-sky-950/40 px-2.5 py-1.5 text-[11px] text-sky-200">
              exFAT 卷将自动采用 BSD <code className="font-mono">.tar</code> 无损归档（保留权限/软链/xattrs）+{' '}
              <code className="font-mono">tar -tf</code> 校验 + SHA-256 + <code className="font-mono">restore.sh</code>。
            </div>
          )}
          {!backupMissingVol && !backupInsufficient && !isExfat && (
            <div className="text-[11px] text-zinc-500">
              {volumes.length === 0
                ? '当前未检测到外置磁盘；冷备前请插入目标盘。'
                : '冷备校验通过后才会将原目录移入系统废纸篓。'}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
