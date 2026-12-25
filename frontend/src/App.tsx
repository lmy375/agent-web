import { LanguageSwitcher } from '@/components/LanguageSwitcher'
import { localeTag, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowUpRight, Code2, PanelLeftOpen, Plus } from 'lucide-react'
import { NewThread } from '@/components/NewThread'
import { AgentMark } from '@/components/AgentMark'
import { useEffect, useState } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useLocation, useMatch, useNavigate } from 'react-router-dom'
import { useWorkspace } from '@/store/workspace'
import { useThread } from '@/store/thread'
import { Sidebar } from '@/components/Sidebar'
import { ThreadView } from '@/components/ThreadView'
import { Settings } from '@/components/Settings'
import { SignIn } from '@/components/SignIn'
import { ToolPanel } from '@/components/ToolPanel'
import { SystemMonitor } from '@/components/SystemMonitor'
import { PanelToggle } from '@/components/PanelToggle'
import { Button } from '@/components/ui/button'

export default function App() {
  const { locale } = useI18n()
  useEffect(() => { document.documentElement.lang = localeTag[locale] }, [locale])
  const { auth, unreachable, checkAuth } = useWorkspace()
  useEffect(() => {
    void checkAuth()
  }, [checkAuth])

  if (unreachable) return <Unreachable message={unreachable} onRetry={checkAuth} />
  // Nothing renders until the answer is in, so the workspace never flashes
  // behind a sign-in screen that is about to replace it.
  if (!auth) return null
  if (auth.password_required && !auth.signed_in) return <SignIn />
  return <Workspace />
}

/** The server is down or still starting. A blank page would say nothing at all,
 *  and this is the one screen that cannot rely on anything having loaded. */
function Unreachable({ message, onRetry }: { message: DisplayError; onRetry: () => Promise<void> }) {
  const { t, formatError } = useI18n()
  return (
    <div className="relative flex h-full items-center justify-center bg-surface px-6">
      <LanguageSwitcher className="absolute right-4 top-4" />
      <div className="max-w-sm text-center">
        <div className="mx-auto mb-5 flex h-14 w-14 items-center justify-center rounded-full bg-running/[0.09] ring-8 ring-running/[0.04]">
          <Code2 size={24} strokeWidth={1.7} className="text-running" />
        </div>
        <h1 className="text-[18px] font-semibold tracking-tight">agent-web</h1>
        <p className="mt-2 text-[14px] leading-relaxed text-ink-soft">
          {t('serverDown', { command: 'go run ./cmd/agentweb', directory: 'backend/' })}
        </p>
        <p className="mt-1.5 font-mono text-[11px] text-ink-faint">{formatError(message)}</p>
        <RetryButton className="mt-4" action={onRetry} />
      </div>
    </div>
  )
}

function Workspace() {
  const { load, watchDirectory } = useWorkspace()
  useEffect(() => {
    void load()
    return watchDirectory()
  }, [load, watchDirectory])

  return (
    <BrowserRouter>
      <Panes />
    </BrowserRouter>
  )
}

/** One pane at a time on a narrow screen: the directory, or whatever has an
 *  address of its own -- a thread, or the settings page. */
function Panes() {
  const { t } = useI18n()
  const { config } = useWorkspace()
  const openThreadCwd = useThread((s) => s.summary?.cwd ?? null)
  const location = useLocation()
  const [sidebarOpen, setSidebarOpen] = useState(true)
  const threadID = useMatch('/t/:id')?.params.id
  const onThread = threadID !== undefined
  const onSettings = useMatch('/settings') !== null
  const onNew = useMatch('/new') !== null
  const onPage = onThread || onSettings || onNew
  const newCwd = onNew ? new URLSearchParams(location.search).get('cwd') : null
  // The file browser, terminal and browser follow the open thread's directory;
  // outside a thread they fall back to the workspace root.
  const panelRoot = openThreadCwd ?? newCwd ?? config?.root_dir ?? null
  return (
    <div className="flex h-full bg-surface">
      <Sidebar onCollapse={() => setSidebarOpen(false)} className={onPage ? (sidebarOpen ? 'hidden md:flex' : 'hidden') : (sidebarOpen ? 'flex' : 'flex md:hidden')} />
      {!sidebarOpen && <Button size="icon" variant="quiet" className="fixed left-4 top-4 z-10 hidden md:inline-flex" onClick={() => setSidebarOpen(true)} aria-label={t('expandSidebar')} title={t('expandSidebar')}><PanelLeftOpen size={18} /></Button>}
      <div className="flex min-w-0 flex-1">
        <Routes>
          <Route path="/" element={<Start />} />
          <Route path="/new" element={<NewThread />} />
          <Route path="/t/:id" element={<ThreadView sidebarOpen={sidebarOpen} />} />
          <Route path="/settings" element={<Settings sidebarOpen={sidebarOpen} />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </div>
      <ToolPanel root={panelRoot} />
    </div>
  )
}

/** A retry button that stays disabled while its action runs. */
function RetryButton({ action, className }: { action: () => Promise<void>; className?: string }) {
  const { t } = useI18n()
  const [retrying, setRetrying] = useState(false)
  return (
    <Button
      className={className}
      disabled={retrying}
      onClick={async () => {
        setRetrying(true)
        try {
          await action()
        } finally {
          setRetrying(false)
        }
      }}
    >{t('retry')}</Button>
  )
}

function Start() {
  const { t, formatError } = useI18n()
  const navigate = useNavigate()
  const { agents, error, load } = useWorkspace()
  const ready = agents.filter((a) => !a.runtime.unavailable_reason)

  if (error) {
    return (
      <main className="hidden flex-1 flex-col items-center justify-center gap-3 px-6 text-center md:flex">
        <p className="max-w-sm text-[14px] text-ink-soft">{formatError(error)}</p>
        <RetryButton action={load} />
      </main>
    )
  }

  return (
    <main className="relative hidden flex-1 flex-col items-center justify-center px-8 md:flex">
      <div className="flex w-full max-w-xl flex-col items-center pb-14 text-center">
        <div className="mb-6 flex h-[72px] w-[72px] items-center justify-center rounded-full bg-running/[0.09] ring-8 ring-running/[0.04]">
          <Code2 size={30} strokeWidth={1.7} className="text-running" />
        </div>
        <p className="mb-2.5 text-xs font-medium tracking-[0.12em] text-ink-faint uppercase">{t('workspaceEyebrow')}</p>
        <h1 className="text-[30px] font-semibold leading-tight tracking-[-0.02em] text-ink md:text-[32px]">{t('startTitle')}</h1>
        {!ready.length && (
          <p className="mt-3 max-w-lg text-[14.5px] leading-7 text-ink-soft">{t('noAgentHint')}</p>
        )}
        <Button className="mt-7 h-11 px-6 text-[14px]" onClick={() => navigate('/new')}><Plus size={17} />{t('newThread')}<ArrowUpRight size={15} className="ml-3 opacity-60" /></Button>
        <div className="mt-8 flex flex-wrap justify-center gap-2">
          {ready.map((a) => (
            <span key={a.kind} className="flex items-center gap-2 rounded-full border border-rule/80 bg-paper px-3 py-1.5 text-xs text-ink-soft">
              <AgentMark kind={a.kind} label={a.label} className="h-4 w-4" />
              {a.label}
            </span>
          ))}
        </div>
      </div>
      <div className="absolute right-5 top-5 flex items-center gap-2"><SystemMonitor /><PanelToggle /></div>
    </main>
  )
}
