import { useEffect, useRef, useState } from 'react'
import { ArrowUp, ChevronUp, Download, HardDrive, Save } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  cn,
  findMatchingVolume,
  formatBytes,
  formatFsType,
  isExfatLike,
  volumeDisplayName,
} from '@/lib/utils'
import type { DiskUsage } from '@/types/api'

const TWO_GIB = 2 * 1024 ** 3

interface FloatingDockProps {
  selectedCount: number
  trashCount: number
  backupCount: number
  commandCount: number
  trashBytes: number
  backupBytes: number
  commandBytes: number
  projectedFree: number
  isDirty: boolean
  saving: boolean
  loading: boolean
  volumes: DiskUsage[]
  backupRoot: string
  onBackupRootChange: (val: string) => void
  onOpenExport: () => void
  onSavePlan: () => void
}

export function FloatingDock({
  selectedCount,
  trashCount,
  backupCount,
  commandCount,
  trashBytes,
  backupBytes,
  commandBytes,
  projectedFree,
  isDirty,
  saving,
  loading,
  volumes,
  backupRoot,
  onBackupRootChange,
  onOpenExport,
  onSavePlan,
}: FloatingDockProps) {
  const [popoverOpen, setPopoverOpen] = useState(false)
  const [showBackTop, setShowBackTop] = useState(false)
  const popoverRef = useRef<HTMLDivElement | null>(null)

  const plannedTotal = trashBytes + backupBytes + commandBytes
  const selectedVol = findMatchingVolume(volumes, backupRoot)
  const normalizedBackupRoot = backupRoot.trim().replace(/\/+$/, '')
  const normalizedVolPath = selectedVol ? selectedVol.path.replace(/\/+$/, '') : ''
  const hasCustomSubdir = Boolean(
    selectedVol && normalizedBackupRoot && normalizedBackupRoot !== normalizedVolPath,
  )
  const backupInsufficient =
    backupBytes > 0 && selectedVol != null && backupBytes + TWO_GIB > selectedVol.free_bytes
  const backupMissingVol = backupBytes > 0 && !selectedVol
  const backupPct =
    selectedVol && selectedVol.free_bytes > 0
      ? Math.min(100, (backupBytes / selectedVol.free_bytes) * 100)
      : 0

  useEffect(() => {
    const onScroll = () => setShowBackTop(window.scrollY > 280)
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  useEffect(() => {
    if (!popoverOpen) return
    const onPointerDown = (e: PointerEvent) => {
      if (popoverRef.current && !popoverRef.current.contains(e.target as Node)) {
        setPopoverOpen(false)
      }
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPopoverOpen(false)
    }
    document.addEventListener('pointerdown', onPointerDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [popoverOpen])

  const handlePickVolume = (volPath: string) => {
    if (!volPath) {
      onBackupRootChange('')
      return
    }
    onBackupRootChange(volPath.replace(/\/+$/, ''))
  }

  const volShortName = selectedVol
    ? volumeDisplayName(selectedVol.path)
    : backupRoot
      ? `${volumeDisplayName(backupRoot)} (未挂载)`
      : ''

  return (
    <>
      {/* Detached Circular Back-to-Top FAB */}
      <button
        type="button"
        onClick={() => window.scrollTo({ top: 0, behavior: 'smooth' })}
        title="回到顶部"
        aria-label="回到顶部"
        className={cn(
          'hidden md:flex fixed right-5 bottom-24 z-30 h-9 w-9 items-center justify-center rounded-full border border-zinc-700 bg-zinc-900/90 text-zinc-200 backdrop-blur-md shadow-lg transition-all cursor-pointer hover:border-sky-500 hover:text-white hover:bg-zinc-800',
          showBackTop ? 'opacity-100 translate-y-0 pointer-events-auto' : 'opacity-0 translate-y-2 pointer-events-none',
        )}
      >
        <ArrowUp className="h-4 w-4" />
      </button>

      {/* Floating Dock Sticky Bar */}
      <footer className="fixed bottom-0 md:bottom-3.5 inset-x-0 md:inset-x-auto md:left-1/2 md:-translate-x-1/2 z-40 md:w-[min(1240px,calc(100vw-2rem))] border-t md:border border-zinc-700/80 md:rounded-2xl bg-zinc-950/94 backdrop-blur-xl shadow-[0_14px_40px_rgba(0,0,0,0.62)] px-3.5 py-2 md:px-4">
        <div className="flex flex-col md:flex-row md:items-center justify-between gap-2.5 md:gap-3">
          {/* Left: Real-time Summary with Bold Numbers */}
          <div className="min-w-0 space-y-0.5">
            <div className="flex flex-wrap items-center gap-2 text-xs md:text-[13.5px] text-zinc-200">
              <span>
                已选 <strong className="font-bold tabular-nums text-white">{selectedCount}</strong> 项，预计释放
              </span>
              <strong className="text-sm md:text-base font-bold tabular-nums text-emerald-400">
                {formatBytes(plannedTotal)}
              </strong>
              {isDirty && <Badge variant="warning">有未保存修改</Badge>}
            </div>

            <div className="hidden sm:flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11.5px] text-zinc-400 tabular-nums">
              <span>
                废纸篓{' '}
                <strong className={cn('font-semibold', trashBytes > 0 ? 'text-sky-300' : 'text-zinc-200')}>
                  {formatBytes(trashBytes)}
                </strong>{' '}
                (<strong className="font-semibold text-zinc-200">{trashCount}</strong>)
              </span>
              <span className="text-zinc-600">·</span>
              <span>
                冷备{' '}
                <strong className={cn('font-semibold', backupBytes > 0 ? 'text-violet-300' : 'text-zinc-200')}>
                  {formatBytes(backupBytes)}
                </strong>{' '}
                (<strong className="font-semibold text-zinc-200">{backupCount}</strong>)
              </span>
              <span className="text-zinc-600">·</span>
              <span>
                CLI{' '}
                <strong className={cn('font-semibold', commandBytes > 0 ? 'text-amber-300' : 'text-zinc-200')}>
                  {formatBytes(commandBytes)}
                </strong>{' '}
                (<strong className="font-semibold text-zinc-200">{commandCount}</strong>)
              </span>
              <span className="text-zinc-600">·</span>
              <span>
                预计剩余{' '}
                <strong className="font-semibold text-emerald-300">{formatBytes(projectedFree)}</strong>
              </span>
            </div>
          </div>

          {/* Right: Cold Backup Pill Popover + Export + Save */}
          <div className="flex items-center justify-between md:justify-end gap-2 shrink-0">
            {/* Cold Backup Status Pill + Upward Popover */}
            <div ref={popoverRef} className="relative hidden lg:block">
              <button
                type="button"
                onClick={() => setPopoverOpen((prev) => !prev)}
                className={cn(
                  'h-8 px-2.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1.5 transition-colors cursor-pointer',
                  backupInsufficient || backupMissingVol
                    ? 'border-rose-500/50 bg-rose-950/40 text-rose-200 hover:bg-rose-950/60'
                    : backupBytes > 0
                      ? 'border-violet-500/45 bg-violet-500/15 text-violet-100 hover:bg-violet-500/22'
                      : 'border-zinc-700/80 bg-zinc-900/90 text-zinc-300 hover:bg-zinc-800 hover:text-white',
                )}
                title="点击选择外置冷备目标卷"
              >
                <HardDrive className="h-3.5 w-3.5 shrink-0 opacity-85" />
                <span className="max-w-[120px] truncate">
                  {volShortName ? `冷备盘: ${volShortName}` : '未选冷备盘'}
                </span>
                <span className="text-[11px] opacity-80 tabular-nums">
                  ·{' '}
                  {selectedVol
                    ? backupBytes > 0
                      ? `${formatBytes(backupBytes)} / 余 ${formatBytes(selectedVol.free_bytes)}`
                      : `余 ${formatBytes(selectedVol.free_bytes)}`
                    : backupBytes > 0
                      ? `需 ${formatBytes(backupBytes)}`
                      : '点击选择'}
                </span>
                <ChevronUp
                  className={cn(
                    'h-3.5 w-3.5 opacity-75 transition-transform',
                    popoverOpen && 'rotate-180',
                  )}
                />
              </button>

              {popoverOpen && (
                <div className="absolute bottom-[calc(100%+10px)] right-0 w-80 rounded-xl border border-zinc-700 bg-zinc-900 p-3.5 shadow-2xl space-y-3 z-50">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-white">外置冷备目标卷</span>
                    <Badge variant={backupInsufficient ? 'danger' : 'purple'} className="tabular-nums">
                      需备 {formatBytes(backupBytes)}
                    </Badge>
                  </div>

                  {backupRoot && !selectedVol && (
                    <div className="rounded-lg border border-amber-500/40 bg-amber-950/30 px-2.5 py-1.5 text-[11px] text-amber-200 break-all">
                      当前配置路径未挂载：<code className="font-mono">{backupRoot}</code>
                    </div>
                  )}

                  <div className="space-y-1.5 max-h-44 overflow-y-auto">
                    {volumes.length === 0 ? (
                      <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 px-3 py-2 text-xs text-zinc-400">
                        当前未检测到已挂载外置盘，请插入目标盘后刷新。
                      </div>
                    ) : (
                      volumes.map((v) => {
                        const active = selectedVol?.path === v.path
                        return (
                          <button
                            key={v.path}
                            type="button"
                            onClick={() => handlePickVolume(v.path)}
                            className={cn(
                              'w-full text-left rounded-lg border px-2.5 py-2 flex items-center justify-between gap-2 transition-colors cursor-pointer',
                              active
                                ? 'border-violet-500 bg-violet-500/15'
                                : 'border-zinc-800 bg-zinc-950/80 hover:border-zinc-700 hover:bg-zinc-800/70',
                            )}
                          >
                            <div className="min-w-0">
                              <div className="text-xs font-semibold text-zinc-100 truncate">{v.path}</div>
                              <div className="text-[11px] text-zinc-400">
                                {formatFsType(v.fs_type)} ·{' '}
                                {isExfatLike(v.fs_type) ? '自动 BSD .tar 无损归档' : '原生无损归档'}
                              </div>
                            </div>
                            <Badge variant="outline" className="shrink-0 tabular-nums">
                              余 {formatBytes(v.free_bytes)}
                            </Badge>
                          </button>
                        )
                      })
                    )}
                    <button
                      type="button"
                      onClick={() => handlePickVolume('')}
                      className={cn(
                        'w-full text-left rounded-lg border px-2.5 py-1.5 text-xs transition-colors cursor-pointer',
                        !backupRoot
                          ? 'border-sky-500/60 bg-sky-500/10 text-sky-200'
                          : 'border-zinc-800 bg-zinc-950/60 text-zinc-400 hover:text-zinc-200',
                      )}
                    >
                      暂不选择外置卷
                    </button>
                  </div>

                  {selectedVol && (
                    <div className="space-y-2 pt-1 border-t border-zinc-800">
                      {hasCustomSubdir && (
                        <div className="text-[11px] text-zinc-400 truncate" title={backupRoot}>
                          自定义归档路径：<code className="font-mono text-zinc-200">{backupRoot}</code>
                        </div>
                      )}
                      <div className="h-2 w-full rounded-full bg-zinc-800 overflow-hidden">
                        <div
                          className={cn(
                            'h-full transition-all duration-200',
                            backupInsufficient ? 'bg-rose-500' : 'bg-sky-500',
                          )}
                          style={{ width: `${backupPct}%` }}
                        />
                      </div>
                      <div className="flex items-center justify-between text-[11px] tabular-nums text-zinc-400">
                        <span>已分配冷备 {formatBytes(backupBytes)}</span>
                        <span className={backupInsufficient ? 'text-rose-300 font-medium' : 'text-emerald-300'}>
                          {backupInsufficient ? '余量不足（需 +2 GiB 余量）' : '安全余量充足'}
                        </span>
                      </div>
                    </div>
                  )}

                  <div className="pt-2 border-t border-zinc-800/80 text-[11px] text-zinc-400">
                    执行冷备时将在所选卷下自动创建带时间戳的归档目录
                  </div>
                </div>
              )}
            </div>

            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={onOpenExport}
              title="导出或预览清理计划 JSON"
              aria-label="导出 JSON"
              className="inline-flex"
            >
              <Download className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">导出 JSON</span>
            </Button>

            <Button
              type="button"
              size="sm"
              onClick={onSavePlan}
              disabled={saving || loading}
              title="将当前决策写入本机 plan.json，不会执行删除"
              className={cn(
                'relative shrink-0 px-3.5 border transition-all duration-200',
                isDirty && !saving
                  ? 'save-plan-btn-dirty font-semibold'
                  : 'border-sky-400/35 bg-sky-500/12 text-sky-300 font-semibold shadow-none hover:bg-sky-500/22 hover:border-sky-400/55 hover:text-sky-100',
              )}
            >
              {isDirty && !saving && <span className="save-dirty-dot" aria-hidden="true" />}
              <Save className="h-3.5 w-3.5" />
              <span>{saving ? '保存中...' : '保存清理计划'}</span>
            </Button>
          </div>
        </div>
      </footer>
    </>
  )
}
