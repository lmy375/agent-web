import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { RotateCw } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useI18n } from '@/i18n'
import { cn, homeRelative } from '@/lib/utils'
import { useWorkspace } from '@/store/workspace'
import { usePanel } from '@/store/panel'
import { Button } from './ui/button'

type Status = 'connecting' | 'running' | 'exited' | 'disconnected'

interface ServerFrame {
  type: string
  code?: number
  message?: string
}

/** Control frames arrive as JSON text; PTY output arrives as binary frames. */
function parseFrame(raw: string): ServerFrame | null {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null || !('type' in value) || typeof value.type !== 'string') return null
  const frame: ServerFrame = { type: value.type }
  if ('code' in value && typeof value.code === 'number') frame.code = value.code
  if ('message' in value && typeof value.message === 'string') frame.message = value.message
  return frame
}

/** A real PTY shell over WebSocket, rendered with xterm.js. Each connection is
 *  one shell: closing the panel or restarting ends its process group. */
export function TerminalView({ root, active }: { root: string; active: boolean }) {
  const { t } = useI18n()
  const home = useWorkspace((s) => s.config?.home_dir ?? null)
  const pendingCommand = usePanel((s) => s.terminalCommand)
  const consumeTerminalCommand = usePanel((s) => s.consumeTerminalCommand)
  const host = useRef<HTMLDivElement>(null)
  const sentCommandSeq = useRef(0)
  const restartedCommandSeq = useRef(0)
  const terminalRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const socketRef = useRef<WebSocket | null>(null)
  const activeRef = useRef(active)
  const [status, setStatus] = useState<Status>('connecting')
  const [exitCode, setExitCode] = useState<number | null>(null)
  const [generation, setGeneration] = useState(0)

  useEffect(() => {
    const element = host.current
    if (!element) return
    const term = new Terminal({
      fontFamily: '"IBM Plex Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      fontSize: 12,
      // Half-block QR glyphs need each cell to be about twice as tall as wide;
      // a larger line height stretches the code vertically.
      lineHeight: 1,
      cursorBlink: true,
      scrollback: 5000,
      theme: {
        background: '#faf9f7',
        foreground: '#262624',
        cursor: '#262624',
        cursorAccent: '#faf9f7',
        selectionBackground: '#26262426',
        black: '#262624',
        red: '#bd433b',
        green: '#2f7d4f',
        yellow: '#a66b12',
        blue: '#287ac0',
        magenta: '#8e5aa8',
        cyan: '#0e8f7e',
        white: '#6b6a66',
        brightBlack: '#96948e',
        brightRed: '#d05a52',
        brightGreen: '#3f9a66',
        brightYellow: '#c7882a',
        brightBlue: '#4b97d4',
        brightMagenta: '#a678bf',
        brightCyan: '#2aa898',
        brightWhite: '#262624',
      },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(element)
    terminalRef.current = term
    fitRef.current = fit
    if (element.clientWidth > 0 && element.clientHeight > 0) fit.fit()

    const dataSubscription = term.onData((chunk) => {
      const ws = socketRef.current
      if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'input', data: chunk }))
    })
    const resizeSubscription = term.onResize(({ cols, rows }) => {
      const ws = socketRef.current
      if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    const observer = new ResizeObserver(() => {
      if (element.clientWidth === 0 || element.clientHeight === 0) return
      fit.fit()
    })
    observer.observe(element)

    return () => {
      observer.disconnect()
      dataSubscription.dispose()
      resizeSubscription.dispose()
      term.dispose()
      terminalRef.current = null
      fitRef.current = null
    }
  }, [])

  useEffect(() => {
    const term = terminalRef.current
    if (!term) return
    setStatus('connecting')
    setExitCode(null)
    const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const url = `${scheme}://${window.location.host}/ws/terminal?cwd=${encodeURIComponent(root)}&cols=${term.cols}&rows=${term.rows}`
    const ws = new WebSocket(url)
    ws.binaryType = 'arraybuffer'
    socketRef.current = ws

    ws.onopen = () => {
      if (socketRef.current !== ws) return
      setStatus('running')
      if (activeRef.current) term.focus()
    }
    ws.onmessage = (event) => {
      if (socketRef.current !== ws) return
      const payload: unknown = event.data
      if (typeof payload === 'string') {
        const frame = parseFrame(payload)
        if (frame?.type === 'exit') {
          setStatus('exited')
          setExitCode(frame.code ?? 0)
        } else if (frame?.type === 'error') {
          setStatus('disconnected')
          const message = frame.message ?? 'terminal error'
          term.write(`\r\n\x1b[31m${message}\x1b[0m\r\n`)
        }
        return
      }
      if (payload instanceof ArrayBuffer) term.write(new Uint8Array(payload))
    }
    ws.onclose = () => {
      if (socketRef.current !== ws) return
      socketRef.current = null
      setStatus((current) => (current === 'exited' ? current : 'disconnected'))
    }

    return () => {
      if (socketRef.current === ws) socketRef.current = null
      ws.onopen = null
      ws.onmessage = null
      ws.onclose = null
      ws.close()
    }
  }, [root, generation])

  // A command queued by another control (the install button) waits until the
  // shell is actually up, so it lands after the prompt rather than in a closed
  // socket. React StrictMode runs effects twice, hence the per-seq guard.
  useEffect(() => {
    if (!pendingCommand || sentCommandSeq.current === pendingCommand.seq) return
    if (status === 'exited' || status === 'disconnected') {
      if (restartedCommandSeq.current === pendingCommand.seq) return
      restartedCommandSeq.current = pendingCommand.seq
      terminalRef.current?.reset()
      setGeneration((value) => value + 1)
      return
    }
    if (status !== 'running') return
    const ws = socketRef.current
    if (ws?.readyState !== WebSocket.OPEN) return
    ws.send(JSON.stringify({ type: 'input', data: `${pendingCommand.command}\r` }))
    sentCommandSeq.current = pendingCommand.seq
    consumeTerminalCommand(pendingCommand.seq)
  }, [pendingCommand, status, consumeTerminalCommand])

  useEffect(() => {
    activeRef.current = active
    if (!active) return
    const frame = window.requestAnimationFrame(() => {
      const term = terminalRef.current
      const element = host.current
      if (!term || !element || element.clientWidth === 0 || element.clientHeight === 0) return
      fitRef.current?.fit()
      term.focus()
    })
    return () => window.cancelAnimationFrame(frame)
  }, [active])

  function restart() {
    terminalRef.current?.reset()
    setGeneration((value) => value + 1)
  }

  const statusLabel = status === 'connecting'
    ? t('terminalConnecting')
    : status === 'running'
      ? t('terminalRunning')
      : status === 'exited'
        ? t('terminalExited', { code: exitCode ?? 0 })
        : t('terminalDisconnected')

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-10 shrink-0 items-center gap-2 border-b border-rule/70 px-2.5">
        <span
          className={cn(
            'h-1.5 w-1.5 shrink-0 rounded-full',
            status === 'running' && 'bg-running',
            status === 'connecting' && 'breathe bg-waiting',
            status === 'disconnected' && 'bg-failed',
            status === 'exited' && 'bg-ink-faint',
          )}
        />
        <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-ink-faint" title={root}>
          {homeRelative(root, home)}
        </span>
        <span className="shrink-0 text-[11px] text-ink-faint">{statusLabel}</span>
        <Button size="icon" variant="quiet" className="h-7 w-7" onClick={restart} title={t('restartTerminal')} aria-label={t('restartTerminal')}>
          <RotateCw size={13} />
        </Button>
      </div>
      <div
        ref={host}
        className="terminal-host min-h-0 flex-1 px-2 pb-2 pt-1"
        onClick={() => terminalRef.current?.focus()}
      />
    </div>
  )
}