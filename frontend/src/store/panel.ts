import { create } from 'zustand'
import { storage } from '@/lib/utils'

export type PanelTab = 'files' | 'terminal' | 'browser'

export const PANEL_WIDTH = { min: 300, max: 760, default: 400, step: 16 } as const

const keys = {
  open: 'agent-web.panel-open',
  tab: 'agent-web.panel-tab',
  width: 'agent-web.panel-width',
  browserUrl: 'agent-web.browser-url',
}

function clamp(width: number): number {
  return Math.round(Math.min(Math.max(width, PANEL_WIDTH.min), PANEL_WIDTH.max))
}

function storedWidth(): number {
  const saved = Number(storage.get(keys.width))
  return clamp(saved > 0 ? saved : PANEL_WIDTH.default)
}

function storedTab(): PanelTab {
  const saved = storage.get(keys.tab)
  return saved === 'terminal' || saved === 'browser' ? saved : 'files'
}

interface PanelState {
  open: boolean
  tab: PanelTab
  width: number
  browserUrl: string
  browserSeq: number
  setOpen: (open: boolean) => void
  toggle: () => void
  setTab: (tab: PanelTab) => void
  setWidth: (width: number) => void
  commitWidth: (width: number) => void
  setBrowserUrl: (value: string) => void
  openBrowser: (value: string) => void
}

export const usePanel = create<PanelState>((set, get) => ({
  open: storage.get(keys.open) !== 'false',
  tab: storedTab(),
  width: storedWidth(),
  browserUrl: storage.get(keys.browserUrl) ?? '',
  browserSeq: 0,

  setOpen(open) {
    storage.set(keys.open, String(open))
    set({ open })
  },
  toggle() {
    get().setOpen(!get().open)
  },
  setTab(tab) {
    storage.set(keys.tab, tab)
    set({ tab })
  },
  setWidth(width) {
    set({ width: clamp(width) })
  },
  commitWidth(width) {
    const next = clamp(width)
    storage.set(keys.width, String(next))
    set({ width: next })
  },
  setBrowserUrl(value) {
    storage.set(keys.browserUrl, value)
    set({ browserUrl: value })
  },
  openBrowser(value) {
    storage.set(keys.browserUrl, value)
    set((state) => ({ browserUrl: value, browserSeq: state.browserSeq + 1, tab: 'browser' }))
  },
}))