import { useState } from 'react'
import { Check, Copy, Download, Terminal } from 'lucide-react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { copyToClipboard } from '@/lib/utils'
import type { CleanupPlan } from '@/types/api'

interface ExportPlanModalProps {
  open: boolean
  plan: CleanupPlan | null
  onClose: () => void
  onDownload: () => void
  onCopied?: (label: string) => void
}

export function ExportPlanModal({
  open,
  plan,
  onClose,
  onDownload,
  onCopied,
}: ExportPlanModalProps) {
  const [copiedKey, setCopiedKey] = useState<'preview' | 'apply' | 'json' | null>(null)
  const jsonText = plan ? JSON.stringify(plan, null, 2) : '{}'

  const handleCopy = async (key: 'preview' | 'apply' | 'json', label: string, text: string) => {
    const ok = await copyToClipboard(text)
    if (ok) {
      setCopiedKey(key)
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1600)
      onCopied?.(label)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>清理计划 JSON 预览与终端执行命令</DialogTitle>
          <DialogDescription>
            共 {plan?.items.length ?? 0} 项待执行决策。保存计划后，可直接在终端运行以下命令预览或执行。
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2 rounded-lg border border-zinc-800 bg-zinc-950 px-3 py-2 text-xs font-mono">
            <div className="flex items-center gap-2 min-w-0 text-sky-300 truncate">
              <Terminal className="h-3.5 w-3.5 shrink-0 text-zinc-400" />
              <span>disklens apply</span>
              <span className="text-zinc-500 font-sans">（仅预览，不删文件）</span>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => void handleCopy('preview', '预览命令', 'disklens apply')}
            >
              {copiedKey === 'preview' ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
              <span>{copiedKey === 'preview' ? '已复制' : '复制'}</span>
            </Button>
          </div>

          <div className="flex items-center justify-between gap-2 rounded-lg border border-zinc-800 bg-zinc-950 px-3 py-2 text-xs font-mono">
            <div className="flex items-center gap-2 min-w-0 text-emerald-300 truncate">
              <Terminal className="h-3.5 w-3.5 shrink-0 text-zinc-400" />
              <span>disklens apply --apply</span>
              <span className="text-zinc-500 font-sans">（执行清理计划）</span>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => void handleCopy('apply', '执行命令', 'disklens apply --apply')}
            >
              {copiedKey === 'apply' ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
              <span>{copiedKey === 'apply' ? '已复制' : '复制'}</span>
            </Button>
          </div>
        </div>

        <pre className="max-h-72 overflow-auto rounded-lg border border-zinc-800 bg-zinc-950 p-3 font-mono text-xs text-sky-100/90 whitespace-pre-wrap break-all">
          {jsonText}
        </pre>

        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            关闭
          </Button>
          <Button
            type="button"
            variant="secondary"
            onClick={() => void handleCopy('json', 'JSON 内容', jsonText)}
          >
            {copiedKey === 'json' ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
            <span>{copiedKey === 'json' ? '已复制 JSON' : '复制 JSON'}</span>
          </Button>
          <Button type="button" onClick={onDownload}>
            <Download className="h-4 w-4" />
            <span>下载 plan.json</span>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
