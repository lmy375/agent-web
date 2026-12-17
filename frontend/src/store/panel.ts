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
  /** A shell command waiting for the panel terminal to take it, tagged with a
   *  monotonic seq so the same command can be asked for twice. */
  terminalCommand: { command: string; seq: number } | null
  terminalSeq: number
  setOpen: (open: boolean) => void
  toggle: () => void
  setTab: (tab: PanelTab) => void
  setWidth: (width: number) => void
  commitWidth: (width: number) => void
  setBrowserUrl: (value: string) => void
  openBrowser: (value: string) => void
  runInTerminal: (command: string) => void
  consumeTerminalCommand: (seq: number) => void
}

export const usePanel = create<PanelState>((set, get) => ({
  open: storage.get(keys.open) !== 'false',
  tab: storedTab(),
  width: storedWidth(),
  browserUrl: storage.get(keys.browserUrl) ?? '',
  browserSeq: 0,
  terminalCommand: null,
  terminalSeq: 0,

  setOpen(open) {
    storage.set(keys.open, String(open))
    set(open ? { open } : { open, terminalCommand: null })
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
  runInTerminal(command) {
    storage.set(keys.open, 'true')
    storage.set(keys.tab, 'terminal')
    set((state) => {
      const seq = state.terminalSeq + 1
      return { open: true, tab: 'terminal', terminalSeq: seq, terminalCommand: { command, seq } }
    })
  },
  consumeTerminalCommand(seq) {
    set((state) => (state.terminalCommand?.seq === seq ? { terminalCommand: null } : state))
  },
}))