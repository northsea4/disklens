import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold leading-tight transition-colors',
  {
    variants: {
      variant: {
        default: 'border-zinc-700 bg-zinc-800/90 text-zinc-200',
        safe: 'border-emerald-500/30 bg-emerald-500/15 text-emerald-300',
        info: 'border-sky-500/30 bg-sky-500/15 text-sky-300',
        warning: 'border-amber-500/35 bg-amber-500/15 text-amber-300',
        danger: 'border-rose-500/40 bg-rose-500/15 text-rose-300',
        purple: 'border-violet-500/35 bg-violet-500/15 text-violet-300',
        outline: 'border-zinc-700 bg-transparent text-zinc-300',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
)

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />
}
