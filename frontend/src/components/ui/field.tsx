import * as React from 'react'
import { Check, ChevronDown } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { cn } from '@/lib/utils'

const shell =
  'w-full rounded-xl border border-rule bg-surface px-3 text-[13px] text-ink ' +
  'placeholder:text-ink-faint transition-[border-color,box-shadow] ' +
  'focus-visible:border-running/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-running/15'

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => <input ref={ref} className={cn(shell, 'h-9', className)} {...props} />,
)
Input.displayName = 'Input'

export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(
  ({ className, ...props }, ref) => <textarea ref={ref} className={cn(shell, 'py-2.5 resize-none', className)} {...props} />,
)
Textarea.displayName = 'Textarea'

interface Choice {
  value: string
  label: string
  description?: string | null
  disabled?: boolean
  icon?: React.ReactNode
}

/** A control that reads as text until you reach for it: the composer's row of
 *  knobs should not look like three form fields. Where a knob does belong in a
 *  form — the new-thread dialog — `field` gives it the same frame as `Input`.
 *
 *  It is a listbox rather than a `<select>` because the native menu is the
 *  operating system's, not this page's: it cannot show a choice's description,
 *  cannot mark the current one, and looks like nothing else here. Focus stays
 *  on the trigger and the active option is named by `aria-activedescendant`,
 *  which is the ARIA combobox pattern and needs no focus trap. */
export function Picker({
  value, onChange, options, title, variant = 'text', placeholder, className,
}: {
  value: string
  onChange: (value: string) => void
  options: Choice[]
  title?: string
  variant?: 'text' | 'field' | 'chip'
  placeholder?: string
  className?: string
}) {
  const field = variant === 'field'
  const chip = variant === 'chip'
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  /** Where the menu goes, decided once per opening from where the trigger sits. */
  const [place, setPlace] = useState({ above: false, right: false })
  const root = useRef<HTMLDivElement>(null)
  const listID = useId()
  const current = options.findIndex((option) => option.value === value)
  const selected = current >= 0 ? options[current] : undefined

  useEffect(() => {
    if (!open) return
    const away = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [open])

  // Keyboard moves the highlight without scrolling the page, so the menu has to
  // follow it itself.
  useEffect(() => {
    if (open) root.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [active, open])

  function toggle() {
    if (open) return setOpen(false)
    const rect = root.current?.getBoundingClientRect()
    // The composer sits at the bottom of the window and its menus have to open
    // upwards; a dialog's have room below. Same for a trigger near the right
    // edge, whose menu is wider than it is.
    const height = Math.min(options.length * (options.some((o) => o.description) ? 48 : 32) + 8, 264)
    setPlace({
      above: !!rect && rect.bottom + height + 8 > window.innerHeight && rect.top > height,
      right: !!rect && rect.left > window.innerWidth / 2,
    })
    setActive(current >= 0 && !options[current]?.disabled ? current : firstEnabled())
    setOpen(true)
  }

  function firstEnabled(): number {
    const index = options.findIndex((option) => !option.disabled)
    return index >= 0 ? index : 0
  }

  function nextEnabled(from: number, direction: 1 | -1): number {
    for (let step = 1; step <= options.length; step++) {
      const index = (from + direction * step + options.length * 2) % options.length
      if (!options[index]?.disabled) return index
    }
    return from
  }

  function pick(next: string) {
    setOpen(false)
    if (next !== value) onChange(next)
  }

  function onKeyDown(event: React.KeyboardEvent) {
    if (!open) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Enter' || event.key === ' ') {
        event.preventDefault()
        toggle()
      }
      return
    }
    if (event.key === 'Tab') return setOpen(false)
    if (event.key === 'Escape') return setOpen(false)
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      const option = options[active]
      return option && !option.disabled && pick(option.value)
    }
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      return setActive((index) => nextEnabled(index, 1))
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault()
      return setActive((index) => nextEnabled(index, -1))
    }
    if (event.key === 'Home') {
      event.preventDefault()
      return setActive(firstEnabled())
    }
    if (event.key === 'End') {
      event.preventDefault()
      const last = options.findLastIndex((option) => !option.disabled)
      return setActive(last >= 0 ? last : 0)
    }
  }

  return (
    <div ref={root} className={cn('relative inline-flex min-w-0 max-w-full items-center', field && 'w-full', className)}>
      <button
        type="button"
        role="combobox"
        title={title}
        aria-label={title}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listID : undefined}
        aria-activedescendant={open ? `${listID}-${active}` : undefined}
        onClick={toggle}
        onKeyDown={onKeyDown}
        className={cn(
          'flex min-w-0 max-w-full items-center gap-1 transition-colors',
          field
            ? 'h-9 w-full justify-between rounded-xl border border-rule bg-surface px-3 text-[13px] text-ink transition-[border-color,box-shadow] focus-visible:border-running/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-running/15'
            : chip
              ? 'rounded-full bg-paper px-2.5 py-1.5 text-xs text-ink-soft hover:bg-sunken hover:text-ink'
              : 'rounded-full bg-transparent py-1.5 pl-2.5 pr-2 text-[13px] text-ink-soft hover:bg-sunken hover:text-ink',
          open && !field && 'bg-sunken text-ink',
        )}
      >
        <span className="flex min-w-0 items-center gap-1.5">
          {selected?.icon && <span className="flex shrink-0 items-center">{selected.icon}</span>}
          <span className="min-w-0 truncate">{selected?.label ?? (value || placeholder)}</span>
        </span>
        <ChevronDown size={13} strokeWidth={1.6} className={cn('shrink-0 text-ink-faint transition-transform', open && 'rotate-180')} aria-hidden="true" />
      </button>

      {open && (
        <ul
          id={listID}
          role="listbox"
          aria-label={title}
          className={cn(
            'absolute z-30 max-h-64 min-w-full max-w-[min(22rem,80vw)] overflow-y-auto rounded-2xl border border-rule bg-surface p-1.5',
            'shadow-[0_14px_44px_-14px_rgba(0,0,0,0.24)]',
            place.above ? 'bottom-full mb-1.5' : 'top-full mt-1.5',
            place.right ? 'right-0' : 'left-0',
          )}
        >
          {options.map((option, index) => (
            <li
              key={option.value}
              id={`${listID}-${index}`}
              role="option"
              aria-selected={option.value === value}
              data-active={index === active}
              onPointerEnter={() => { if (!option.disabled) setActive(index) }}
              onClick={() => { if (!option.disabled) pick(option.value) }}
              className={cn(
                'flex cursor-pointer items-start gap-2 rounded-xl px-2.5 py-1.5 text-[13px] text-ink',
                index === active && !option.disabled && 'bg-sunken',
                option.disabled && 'cursor-not-allowed opacity-45',
              )}
            >
              <Check size={13} strokeWidth={2.2} className={cn('mt-1 shrink-0 text-running', option.value === value ? 'opacity-100' : 'opacity-0')} aria-hidden="true" />
              {option.icon && <span className="mt-0.5 flex shrink-0 items-center">{option.icon}</span>}
              <span className="min-w-0">
                <span className="block truncate">{option.label}</span>
                {option.description && <span className="mt-0.5 block text-xs leading-snug text-ink-soft">{option.description}</span>}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}