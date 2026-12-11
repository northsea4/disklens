import * as React from 'react'
import { createPortal } from 'react-dom'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'

interface SelectContextValue {
  value: string
  open: boolean
  setOpen: React.Dispatch<React.SetStateAction<boolean>>
  onSelect: (val: string) => void
  triggerRef: React.RefObject<HTMLButtonElement | null>
  contentRef: React.RefObject<HTMLDivElement | null>
  labelMap: Map<string, React.ReactNode>
}

const SelectContext = React.createContext<SelectContextValue | null>(null)

function useSelectContext() {
  const ctx = React.useContext(SelectContext)
  if (!ctx) throw new Error('Select subcomponents must be used within <Select>')
  return ctx
}

function collectItemLabels(nodes: React.ReactNode, map: Map<string, React.ReactNode>) {
  React.Children.forEach(nodes, (child) => {
    if (!React.isValidElement(child)) return
    const props = child.props as { value?: unknown; children?: React.ReactNode }
    if (child.type === SelectItem && typeof props.value === 'string') {
      map.set(props.value, props.children)
      return
    }
    if (props.children) {
      collectItemLabels(props.children, map)
    }
  })
}

export interface SelectProps {
  value?: string
  defaultValue?: string
  onValueChange?: (value: string) => void
  children: React.ReactNode
}

export function Select({ value, defaultValue = '', onValueChange, children }: SelectProps) {
  const [internalValue, setInternalValue] = React.useState(defaultValue)
  const [open, setOpen] = React.useState(false)
  const triggerRef = React.useRef<HTMLButtonElement | null>(null)
  const contentRef = React.useRef<HTMLDivElement | null>(null)

  const currentValue = value !== undefined ? value : internalValue

  const labelMap = React.useMemo(() => {
    const map = new Map<string, React.ReactNode>()
    collectItemLabels(children, map)
    return map
  }, [children])

  const onSelect = React.useCallback(
    (next: string) => {
      if (value === undefined) setInternalValue(next)
      onValueChange?.(next)
      setOpen(false)
      triggerRef.current?.focus()
    },
    [onValueChange, value],
  )

  React.useEffect(() => {
    if (!open) return
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node
      if (triggerRef.current?.contains(target)) return
      if (contentRef.current?.contains(target)) return
      setOpen(false)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        triggerRef.current?.focus()
      }
    }
    document.addEventListener('pointerdown', onPointerDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])

  return (
    <SelectContext.Provider
      value={{ value: currentValue, open, setOpen, onSelect, triggerRef, contentRef, labelMap }}
    >
      {children}
    </SelectContext.Provider>
  )
}

export interface SelectValueProps {
  placeholder?: string
}

export function SelectValue({ placeholder }: SelectValueProps) {
  const { value, labelMap } = useSelectContext()
  const label = labelMap.get(value)
  if (label !== undefined) return <>{label}</>
  return <span className="text-zinc-500">{placeholder}</span>
}

export const SelectTrigger = React.forwardRef<
  HTMLButtonElement,
  React.ButtonHTMLAttributes<HTMLButtonElement>
>(({ className, children, onClick, ...props }, ref) => {
  const { open, setOpen, triggerRef } = useSelectContext()

  const mergedRef = React.useCallback(
    (node: HTMLButtonElement | null) => {
      triggerRef.current = node
      if (typeof ref === 'function') ref(node)
      else if (ref) ref.current = node
    },
    [ref, triggerRef],
  )

  return (
    <button
      ref={mergedRef}
      type="button"
      role="combobox"
      aria-expanded={open}
      aria-haspopup="listbox"
      onClick={(e) => {
        onClick?.(e)
        if (!e.defaultPrevented) setOpen((prev) => !prev)
      }}
      className={cn(
        'flex h-8 w-full items-center justify-between gap-1.5 rounded-lg border border-zinc-800 bg-zinc-950/90 px-2.5 py-1 text-xs text-zinc-100 transition-colors hover:border-zinc-700 hover:bg-zinc-900/80 focus:outline-none focus:border-sky-500 focus:ring-1 focus:ring-sky-500/60 disabled:cursor-not-allowed disabled:opacity-50 cursor-pointer',
        open && 'border-sky-500 ring-1 ring-sky-500/50',
        className,
      )}
      {...props}
    >
      <span className="truncate">{children}</span>
      <ChevronDown
        className={cn(
          'h-3.5 w-3.5 shrink-0 text-zinc-400 transition-transform duration-150',
          open && 'rotate-180 text-sky-400',
        )}
      />
    </button>
  )
})
SelectTrigger.displayName = 'SelectTrigger'

export interface SelectContentProps extends React.HTMLAttributes<HTMLDivElement> {
  position?: 'popper' | 'item-aligned'
}

export const SelectContent = React.forwardRef<HTMLDivElement, SelectContentProps>(
  ({ className, children, ...props }, ref) => {
    const { open, setOpen, triggerRef, contentRef } = useSelectContext()
    const [coords, setCoords] = React.useState<{
      top?: number
      bottom?: number
      left: number
      minWidth: number
      maxHeight: number
    } | null>(null)

    const updatePosition = React.useCallback(() => {
      const trigger = triggerRef.current
      if (!trigger) return
      const rect = trigger.getBoundingClientRect()
      const vw = window.innerWidth
      const vh = window.innerHeight
      if (rect.bottom < 0 || rect.top > vh) {
        setOpen(false)
        return
      }
      const spaceBelow = vh - rect.bottom - 12
      const spaceAbove = rect.top - 12
      const flipUp = spaceBelow < 180 && spaceAbove > spaceBelow
      const minWidth = Math.max(rect.width, 144)
      const measuredWidth = Math.max(minWidth, contentRef.current?.offsetWidth ?? 0)
      const left = Math.max(8, Math.min(rect.left, vw - measuredWidth - 8))
      const maxHeight = Math.min(288, Math.max(120, flipUp ? spaceAbove : spaceBelow))

      setCoords((prev) => {
        const next = {
          top: flipUp ? undefined : rect.bottom + 4,
          bottom: flipUp ? vh - rect.top + 4 : undefined,
          left,
          minWidth,
          maxHeight,
        }
        if (
          prev &&
          prev.top === next.top &&
          prev.bottom === next.bottom &&
          prev.left === next.left &&
          prev.minWidth === next.minWidth &&
          prev.maxHeight === next.maxHeight
        ) {
          return prev
        }
        return next
      })
    }, [contentRef, setOpen, triggerRef])

    React.useLayoutEffect(() => {
      if (!open) {
        setCoords(null)
        return
      }
      updatePosition()
      window.addEventListener('scroll', updatePosition, true)
      window.addEventListener('resize', updatePosition)
      return () => {
        window.removeEventListener('scroll', updatePosition, true)
        window.removeEventListener('resize', updatePosition)
      }
    }, [open, updatePosition])

    const hasCoords = coords !== null
    React.useLayoutEffect(() => {
      if (!open || !hasCoords) return
      const content = contentRef.current
      const trigger = triggerRef.current
      if (!content || !trigger) return
      const rect = trigger.getBoundingClientRect()
      const vw = window.innerWidth
      const minWidth = Math.max(rect.width, 144)
      const measuredWidth = Math.max(minWidth, content.offsetWidth)
      const clampedLeft = Math.max(8, Math.min(rect.left, vw - measuredWidth - 8))
      setCoords((prev) => {
        if (!prev || prev.left === clampedLeft) return prev
        return { ...prev, left: clampedLeft }
      })
    }, [open, hasCoords, children, contentRef, triggerRef])

    const mergedRef = React.useCallback(
      (node: HTMLDivElement | null) => {
        contentRef.current = node
        if (typeof ref === 'function') ref(node)
        else if (ref) ref.current = node
      },
      [contentRef, ref],
    )

    if (!open || !coords) return null

    return createPortal(
      <div
        ref={mergedRef}
        role="listbox"
        style={{
          position: 'fixed',
          top: coords.top,
          bottom: coords.bottom,
          left: coords.left,
          minWidth: coords.minWidth,
          maxWidth: 'min(460px, calc(100vw - 16px))',
          maxHeight: coords.maxHeight,
        }}
        className={cn(
          'z-50 overflow-y-auto rounded-xl border border-zinc-700/90 bg-zinc-900 p-1 text-zinc-100 shadow-2xl',
          className,
        )}
        {...props}
      >
        {children}
      </div>,
      document.body,
    )
  },
)
SelectContent.displayName = 'SelectContent'

export interface SelectItemProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  value: string
}

export const SelectItem = React.forwardRef<HTMLButtonElement, SelectItemProps>(
  ({ className, value, children, disabled, onClick, ...props }, ref) => {
    const { value: selectedValue, onSelect } = useSelectContext()
    const checked = selectedValue === value

    return (
      <button
        ref={ref}
        type="button"
        role="option"
        aria-selected={checked}
        disabled={disabled}
        onClick={(e) => {
          onClick?.(e)
          if (!e.defaultPrevented && !disabled) onSelect(value)
        }}
        className={cn(
          'relative flex w-full cursor-pointer select-none items-center rounded-md py-1.5 pl-7 pr-2.5 text-left text-xs transition-colors outline-none hover:bg-zinc-800 hover:text-white focus:bg-zinc-800 focus:text-white disabled:pointer-events-none disabled:opacity-50',
          checked ? 'bg-sky-500/12 font-semibold text-white' : 'text-zinc-300',
          className,
        )}
        {...props}
      >
        <span className="absolute left-2 flex h-3.5 w-3.5 items-center justify-center">
          {checked && <Check className="h-3.5 w-3.5 text-sky-400" />}
        </span>
        <span className="truncate">{children}</span>
      </button>
    )
  },
)
SelectItem.displayName = 'SelectItem'
