import { useCallback, useState } from 'react'
import { storage } from '@/lib/utils'
import { clampWidth, storedWidth, type ResizeMetrics } from '@/lib/width'

const STORAGE_KEY = 'agent-web.sidebar-width'
/** The viewport is not consulted here: a width saved on a wide monitor is
 *  capped by CSS on a laptop screen and comes back intact when the window grows. */
export const SIDEBAR_WIDTH: ResizeMetrics = { min: 220, max: 520, default: 280, step: 16 }

/** `setWidth` follows the pointer; `commit` is what survives a reload. */
export function useSidebarWidth() {
  const [width, setState] = useState(() => storedWidth(STORAGE_KEY, SIDEBAR_WIDTH))
  const setWidth = useCallback((next: number) => setState(clampWidth(SIDEBAR_WIDTH, next)), [])
  const commit = useCallback((next: number) => {
    const clamped = clampWidth(SIDEBAR_WIDTH, next)
    setState(clamped)
    storage.set(STORAGE_KEY, String(clamped))
  }, [])
  return { width, setWidth, commit }
}
