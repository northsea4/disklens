import { CheckCircle2, AlertTriangle, X } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface ToastMessage {
  id: number
  title: string
  detail?: string
  tone?: 'success' | 'error' | 'warning' | 'info'
}

export function ToastViewport({
  toasts,
  onDismiss,
}: {
  toasts: ToastMessage[]
  onDismiss: (id: number) => void
}) {
  if (toasts.length === 0) return null
  return (
    <div className="fixed top-16 left-1/2 -translate-x-1/2 z-50 flex flex-col items-center gap-2 max-w-md w-[calc(100vw-2rem)] pointer-events-none">
      {toasts.map((t) => (
        <div
          key={t.id}
          className={cn(
            'pointer-events-auto w-full flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 shadow-xl backdrop-blur-md text-xs',
            t.tone === 'error'
              ? 'border-rose-500/40 bg-rose-950/90 text-rose-100'
              : t.tone === 'warning'
                ? 'border-amber-500/40 bg-amber-950/90 text-amber-100'
                : t.tone === 'info'
                  ? 'border-sky-500/40 bg-zinc-900/95 text-zinc-100'
                  : 'border-emerald-500/40 bg-emerald-950/90 text-emerald-100',
          )}
        >
          {t.tone === 'error' ? (
            <AlertTriangle className="h-4 w-4 shrink-0 text-rose-400 mt-0.5" />
          ) : t.tone === 'warning' ? (
            <AlertTriangle className="h-4 w-4 shrink-0 text-amber-400 mt-0.5" />
          ) : (
            <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-400 mt-0.5" />
          )}
          <div className="flex-1 min-w-0">
            <div className="font-semibold">{t.title}</div>
            {t.detail && <div className="mt-0.5 text-[11px] opacity-85 break-words">{t.detail}</div>}
          </div>
          <button
            type="button"
            onClick={() => onDismiss(t.id)}
            className="text-zinc-400 hover:text-white cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}
    </div>
  )
}
