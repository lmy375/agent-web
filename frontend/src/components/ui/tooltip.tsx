import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** A hover/focus readout anchored to the trigger; the trigger's wrapper owns
 *  the `group` class and positioning. */
export function Tooltip({
  children,
  className,
  placement = 'top',
}: {
  children: ReactNode
  className?: string
  placement?: 'top' | 'bottom'
}) {
  return (
    <div
      role="tooltip"
      className={cn(
        'pointer-events-none absolute left-0 z-10 hidden rounded-xl border border-rule bg-surface p-3 text-[11px] leading-relaxed shadow-[0_12px_36px_-12px_rgba(0,0,0,0.22)] group-focus-within:block group-hover:block',
        placement === 'top' ? 'bottom-full mb-1.5' : 'top-full mt-1.5',
        className,
      )}
    >
      {children}
    </div>
  )
}