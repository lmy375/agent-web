import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent, PointerEvent } from 'react'
import { useI18n } from '@/i18n'
import { SIDEBAR_WIDTH } from '@/lib/sidebarWidth'
import { cn } from '@/lib/utils'

export interface ResizeMetrics {
  min: number
  max: number
  default: number
  step: number
}

/** `edge` names the side the handle sits on. A right sidebar's handle is on its
 *  left edge, where dragging left grows the panel. */
export function SidebarResizer({ width, onResize, onCommit, className, edge = 'right', metrics = SIDEBAR_WIDTH }: {
  width: number
  onResize: (width: number) => void
  onCommit: (width: number) => void
  className?: string
  edge?: 'left' | 'right'
  metrics?: ResizeMetrics
}) {
  const { t } = useI18n()
  const drag = useRef<{ pointerId: number; originX: number; originWidth: number } | null>(null)
  const [dragging, setDragging] = useState(false)
  const left = edge === 'left'

  useEffect(() => {
    if (!dragging) return
    document.body.classList.add('is-resizing')
    return () => document.body.classList.remove('is-resizing')
  }, [dragging])

  function widthAt(e: PointerEvent) {
    const d = drag.current
    if (!d) return width
    const delta = left ? d.originX - e.clientX : e.clientX - d.originX
    return d.originWidth + delta
  }

  function onPointerDown(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    // The drag starts from the rendered width, not the preference: the viewport
    // cap may hold the sidebar narrower than `width`, and a handle that has to
    // travel that gap first would feel stuck.
    const rendered = e.currentTarget.offsetParent?.getBoundingClientRect().width ?? width
    drag.current = { pointerId: e.pointerId, originX: e.clientX, originWidth: rendered }
    setDragging(true)
  }

  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    if (drag.current?.pointerId !== e.pointerId) return
    onResize(widthAt(e))
  }

  function onPointerEnd(e: PointerEvent<HTMLDivElement>) {
    if (drag.current?.pointerId !== e.pointerId) return
    const next = widthAt(e)
    drag.current = null
    setDragging(false)
    onCommit(next)
  }

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const grow = left ? -metrics.step : metrics.step
    const next = {
      ArrowLeft: width - grow,
      ArrowRight: width + grow,
      Home: metrics.min,
      End: metrics.max,
      Enter: metrics.default,
    }[e.key]
    if (next === undefined) return
    e.preventDefault()
    onCommit(next)
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t('resizeSidebar')}
      aria-valuenow={width}
      aria-valuemin={metrics.min}
      aria-valuemax={metrics.max}
      tabIndex={0}
      title={t('resizeSidebar')}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerEnd}
      onPointerCancel={onPointerEnd}
      onDoubleClick={() => onCommit(metrics.default)}
      onKeyDown={onKeyDown}
      className={cn(
        'group/resizer absolute inset-y-0 z-10 w-2 cursor-col-resize touch-none select-none',
        left ? '-left-1' : '-right-1',
        className,
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          'absolute inset-y-0 w-px bg-ink-faint/60 opacity-0 transition-opacity duration-150 group-hover/resizer:opacity-100 group-focus-visible/resizer:opacity-100',
          left ? 'left-[3px]' : 'right-[3px]',
          dragging && 'opacity-100',
        )}
      />
    </div>
  )
}