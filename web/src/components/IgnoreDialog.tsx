import { useEffect, useRef, useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import type { IgnoreRule } from '@/types/api'

export interface IgnoreTarget {
  title: string
  path: string
  ruleId?: string
  existingRule?: IgnoreRule
}

interface IgnoreDialogProps {
  target: IgnoreTarget | null
  onClose: () => void
  onSave: (rule: {
    match: string
    type: 'exact' | 'glob' | 'rule_id'
    reason: string
    warn_above_gb: number
    warn_growth_gb: number
  }) => Promise<void>
}

export function IgnoreDialog({ target, onClose, onSave }: IgnoreDialogProps) {
  const [type, setType] = useState<'exact' | 'glob' | 'rule_id'>('exact')
  const [match, setMatch] = useState('')
  const [reason, setReason] = useState('')
  const [warnAbove, setWarnAbove] = useState('')
  const [warnGrowth, setWarnGrowth] = useState('')
  const [saving, setSaving] = useState(false)
  const targetRef = useRef<IgnoreTarget | null>(target)
  targetRef.current = target

  useEffect(() => {
    if (!target) return
    if (target.existingRule) {
      setType(target.existingRule.type)
      setMatch(target.existingRule.match)
      setReason(target.existingRule.reason ?? '')
      setWarnAbove(target.existingRule.warn_above_gb ? String(target.existingRule.warn_above_gb) : '')
      setWarnGrowth(target.existingRule.warn_growth_gb ? String(target.existingRule.warn_growth_gb) : '')
      return
    }
    setType('exact')
    setMatch(target.path)
    setReason('')
    setWarnAbove('')
    setWarnGrowth('')
  }, [target])

  const handleTypeSelect = (nextType: 'exact' | 'glob' | 'rule_id') => {
    setType(nextType)
    if (target?.existingRule && target.existingRule.type === nextType) {
      setMatch(target.existingRule.match)
      return
    }
    if (nextType === 'rule_id' && target?.ruleId) {
      setMatch(target.ruleId)
    } else if (nextType === 'glob' && target?.path) {
      setMatch(target.path)
    } else if (target?.path) {
      setMatch(target.path)
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!match.trim() || saving) return
    const submittedTarget = target
    setSaving(true)
    try {
      await onSave({
        match: match.trim(),
        type,
        reason: reason.trim(),
        warn_above_gb: Number(warnAbove) || 0,
        warn_growth_gb: Number(warnGrowth) || 0,
      })
      if (targetRef.current === submittedTarget) {
        onClose()
      }
    } catch {
      // Error toast is already surfaced by App.tsx; keep dialog open for user correction
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={target != null} onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent>
        <form onSubmit={handleSubmit} className="space-y-3">
          <DialogHeader>
            <DialogTitle>审核忽略与膨胀唤醒 (Review Ignore)</DialogTitle>
            <DialogDescription>
              被忽略的条目仍会参与扫描并统计真实物理占用，收归「🙈 已忽略」视图随时可查。
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-zinc-300">目标：{target?.title}</div>
            <div className="grid grid-cols-3 gap-1.5">
              {(
                [
                  { id: 'exact', label: '精确路径' },
                  { id: 'glob', label: '通配 Glob' },
                  { id: 'rule_id', label: '按规则 ID', disabled: !target?.ruleId },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  disabled={'disabled' in opt ? opt.disabled : false}
                  onClick={() => handleTypeSelect(opt.id)}
                  className={`h-8 rounded-lg border text-xs font-medium transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed ${
                    type === opt.id
                      ? 'border-sky-500 bg-sky-500/20 text-sky-200'
                      : 'border-zinc-700 bg-zinc-950 text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          <div className="space-y-1">
            <label className="text-xs text-zinc-400">匹配规则 ({type})</label>
            <Input
              value={match}
              onChange={(e) => setMatch(e.target.value)}
              placeholder="~/dev/example-db/data 或 ~/dev/**/node_modules"
              className="font-mono text-xs"
            />
          </div>

          <div className="space-y-1">
            <label className="text-xs text-zinc-400">忽略原因备注</label>
            <Input
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="例如：本地开发数据库，暂不清理"
            />
          </div>

          <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 p-3 space-y-2">
            <div className="text-xs font-medium text-amber-300">
              膨胀唤醒警戒线 (Bloat Watchdog，可选)
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div className="space-y-1">
                <label className="text-[11px] text-zinc-400">总大小超过 (GiB)</label>
                <Input
                  type="number"
                  step="0.1"
                  min="0"
                  value={warnAbove}
                  onChange={(e) => setWarnAbove(e.target.value)}
                  placeholder="如 25"
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] text-zinc-400">较上次暴涨超过 (GiB)</label>
                <Input
                  type="number"
                  step="0.1"
                  min="0"
                  value={warnGrowth}
                  onChange={(e) => setWarnGrowth(e.target.value)}
                  placeholder="如 3"
                />
              </div>
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={saving}>
              取消
            </Button>
            <Button type="submit" disabled={saving || !match.trim()}>
              {saving ? '保存中...' : '保存忽略规则'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
