import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** A hover/focus readout anchored above the trigger; the trigger's wrapper
 *  owns the `group` class and positioning. */
export function Tooltip({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div
      role="tooltip"
      className={cn(
        'pointer-events-none absolute bottom-full left-0 z-10 mb-1.5 hidden rounded-lg border border-rule bg-surface p-2.5 text-[0.6875rem] leading-relaxed shadow-[0_6px_24px_-8px_#26262433] group-focus-within:block group-hover:block',
        className,
      )}
    >
      {children}
    </div>
  )
}