import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'
import type { DiskUsage } from '@/types/api'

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

export function formatFsType(fs: string | undefined): string {
  const lower = (fs || 'apfs').trim().toLowerCase()
  if (lower === 'apfs') return 'APFS'
  if (lower === 'exfat') return 'exFAT'
  if (lower === 'hfs' || lower === 'hfs+' || lower === 'hfsplus') return 'HFS+'
  if (lower === 'msdos' || lower === 'fat32' || lower === 'vfat') return 'FAT32'
  if (lower === 'ntfs') return 'NTFS'
  return lower.toUpperCase()
}

export function isExfatLike(fs: string | undefined): boolean {
  if (!fs) return false
  return ['exfat', 'msdos', 'fat32', 'vfat'].includes(fs.toLowerCase())
}

export function findMatchingVolume(volumes: DiskUsage[], backupRoot: string): DiskUsage | undefined {
  const trimmed = backupRoot.trim().replace(/\/+$/, '')
  if (!trimmed) return undefined
  let best: DiskUsage | undefined
  for (const v of volumes) {
    const vp = v.path.replace(/\/+$/, '')
    if (trimmed === vp || trimmed.startsWith(`${vp}/`)) {
      if (!best || vp.length > best.path.length) {
        best = v
      }
    }
  }
  return best
}

export function extractBackupSubdir(volPath: string, backupRoot: string): string {
  const vp = volPath.replace(/\/+$/, '')
  const trimmed = backupRoot.trim().replace(/\/+$/, '')
  if (trimmed === vp) return ''
  if (trimmed.startsWith(`${vp}/`)) {
    return trimmed.slice(vp.length + 1)
  }
  return ''
}

export function volumeDisplayName(path: string): string {
  const trimmed = path.trim().replace(/\/+$/, '')
  if (!trimmed) return ''
  const parts = trimmed.split('/')
  return parts[parts.length - 1] || trimmed
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Fallback below for HTTP LAN sessions
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    ta.style.pointerEvents = 'none'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  } catch {
    return false
  }
}
