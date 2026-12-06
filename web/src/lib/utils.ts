import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

const GiB = 1024 ** 3
const MiB = 1024 ** 2
const KiB = 1024

export function formatBytes(bytes: number | undefined): string {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes >= GiB) return `${(bytes / GiB).toFixed(2)} GiB`
  if (bytes >= MiB) return `${(bytes / MiB).toFixed(1)} MiB`
  if (bytes >= KiB) return `${(bytes / KiB).toFixed(0)} KiB`
  return `${bytes} B`
}

export function formatDelta(delta: number | undefined): string {
  if (!delta) return '0'
  const sign = delta > 0 ? '+' : '-'
  const abs = Math.abs(delta)
  if (abs >= GiB) return `${sign}${(abs / GiB).toFixed(2)} GiB`
  if (abs >= MiB) return `${sign}${(abs / MiB).toFixed(0)} MiB`
  return `${sign}${formatBytes(abs)}`
}

export function formatDateTime(iso: string | undefined): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}
