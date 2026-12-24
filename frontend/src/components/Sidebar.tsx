import { relativeTime } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { useMemo, useState } from 'react'
import type { CSSProperties } from 'react'
import { NavLink, useLocation, useMatch, useNavigate } from 'react-router-dom'
import { ChevronRight, Folder, FolderOpen, PanelLeftClose, Plus, Settings2, SquarePen, Trash2, UserRound } from 'lucide-react'
import { useWorkspace } from '@/store/workspace'
import { isWorking, type ThreadSummary } from '@/lib/protocol'
import { AgentMark } from './AgentMark'
import { ConfirmDialog } from './ConfirmDialog'
import { SidebarResizer } from './SidebarResizer'
import { Button } from './ui/button'
import { useSidebarWidth } from '@/lib/sidebarWidth'
import { baseName, cn, shortenPath } from '@/lib/utils'

export function Sidebar({ className, onCollapse }: { className?: string; onCollapse: () => void }) {
  const { t } = useI18n()
  const { threads, nextCursor, loadMore } = useWorkspace()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const onNew = useMatch('/new') !== null
  const onSettings = useMatch('/settings') !== null
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())
  const { width, setWidth, commit } = useSidebarWidth()
  const labelChars = Math.max(12, Math.floor((width - 96) / 6.6))
  const openThread = useMatch('/t/:id')?.params.id ?? null
  const waiting = useMemo(() => threads.filter((t) => t.run_state === 'waiting_input'), [threads])
  const projects = useMemo(() => {
    const groups = new Map<string, ThreadSummary[]>()
    for (const thread of threads) {
      const group = groups.get(thread.cwd) ?? []
      group.push(thread)
      groups.set(thread.cwd, group)
    }
    return [...groups]
  }, [threads])

  function toggle(cwd: string) {
    setCollapsed((current) => {
      const next = new Set(current)
      if (next.has(cwd)) next.delete(cwd)
      else next.add(cwd)
      return next
    })
  }

  return (
    <aside style={{ '--sidebar-width': `${width}px` } as CSSProperties} className={cn('relative w-full shrink-0 flex-col border-r border-rule/60 bg-paper md:w-(--sidebar-width) md:max-w-[50vw]', className)}>
      <header className="flex h-14 shrink-0 items-center gap-2 px-4 pt-0.5">
        <span className="flex-1 truncate text-[17px] font-semibold tracking-tight text-ink">agent-web</span>
        <Button size="icon" variant="quiet" className="h-8 w-8 text-ink-faint" onClick={onCollapse} aria-label={t('collapseSidebar')} title={t('collapseSidebar')}>
          <PanelLeftClose size={17} strokeWidth={1.7} />
        </Button>
      </header>

      <div className="px-2 pb-2">
        <button onClick={() => navigate('/new')} className={cn('flex w-full items-center gap-2.5 rounded-xl px-3 py-2.5 text-left text-[14px] font-medium text-ink transition-colors hover:bg-sunken', onNew && 'bg-sunken')}>
          <SquarePen size={17} strokeWidth={1.8} className="shrink-0 text-ink-soft" />
          {t('newThread')}
        </button>
      </div>

      <nav aria-label={t('threads')} className="min-h-0 flex-1 overflow-y-auto px-2 pb-4">
        {waiting.length > 0 && (
          <section className="mb-3 rounded-2xl bg-waiting/[0.08] p-1">
            <div className="px-2 py-1.5 text-xs font-medium text-waiting">{t('waitingForYou', { count: waiting.length })}</div>
            {waiting.map((thread) => <ThreadRow key={thread.thread_id} thread={thread} open={thread.thread_id === openThread} />)}
          </section>
        )}
        {!!threads.length && <div className="px-3 pb-1 pt-2 text-xs font-medium text-ink-faint">{t('threads')}</div>}
        {projects.map(([cwd, group]) => (
          <section key={cwd} className="mb-1.5">
            <div className="group/project mb-0.5 flex items-center gap-0.5">
              <button onClick={() => toggle(cwd)} aria-expanded={!collapsed.has(cwd)} className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[13px] font-medium text-ink transition-colors hover:bg-sunken/70" title={cwd}>
                <Folder size={15} strokeWidth={1.7} className="shrink-0 text-ink-faint" />
                <span className="truncate">{shortenPath(cwd, labelChars)}</span>
                <ChevronRight size={13} className={cn('shrink-0 text-ink-faint transition-transform', !collapsed.has(cwd) && 'rotate-90')} />
              </button>
              <Button size="icon" variant="quiet" className="h-7 w-7 opacity-0 group-hover/project:opacity-100 focus-visible:opacity-100" onClick={() => navigate(`/new?cwd=${encodeURIComponent(cwd)}`)} aria-label={t('newInProject', { project: baseName(cwd) })} title={t('newInThisProject')}><Plus size={14} /></Button>
            </div>
            {!collapsed.has(cwd) && group.map((thread) => <ThreadRow key={thread.thread_id} thread={thread} open={thread.thread_id === openThread} />)}
          </section>
        ))}
        {!threads.length && (
          <div className="px-3 py-6 text-[13px] leading-relaxed text-ink-faint">
            <FolderOpen size={22} strokeWidth={1.4} className="mb-3" />
            <p>{t('emptyProjects')}</p>
            <p className="mt-1">{t('emptyProjectsHint')}</p>
          </div>
        )}
        {nextCursor && <Button variant="quiet" size="sm" className="ml-6 mt-1" onClick={() => void loadMore()}>{t('showMore')}</Button>}
      </nav>

      <div className="border-t border-rule/60 px-2 py-2">
        <button
          onClick={() => !onSettings && navigate('/settings', { state: { from: pathname } })}
          title={t('settings')}
          className={cn('flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-left transition-colors hover:bg-sunken/70', onSettings && 'bg-sunken')}
        >
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-running/[0.09] text-running"><UserRound size={16} strokeWidth={1.8} /></span>
          <p className="min-w-0 flex-1 truncate text-[13.5px] font-medium text-ink">{t('localWorkspace')}</p>
          <Settings2 size={16} strokeWidth={1.6} className="shrink-0 text-ink-faint" aria-label={t('settings')} />
        </button>
      </div>
      <SidebarResizer className="hidden md:block" width={width} onResize={setWidth} onCommit={commit} />
    </aside>
  )
}

/** The row carries its own deletion: the thread it names is the only thing a
 *  row is about, and the open thread's header should not have to hold a control
 *  for it. Hover swaps the state dot for the button, so neither crowds the
 *  title. */
function ThreadRow({ thread, open }: { thread: ThreadSummary; open: boolean }) {
  const { t, locale } = useI18n()
  const navigate = useNavigate()
  const remove = useWorkspace((s) => s.remove)
  const [confirming, setConfirming] = useState(false)
  const running = isWorking(thread.run_state)
  // A thread between turns with background work in flight is still busy, and
  // the hollow dot says the harness is working with nobody's turn open.
  const background = thread.run_state === 'background'

  async function onDelete() {
    await remove(thread.thread_id)
    if (open) navigate('/')
  }

  return (
    <div className="group relative mb-0.5">
      <NavLink to={`/t/${encodeURIComponent(thread.thread_id)}`} title={`${thread.title ?? t('untitled')} · ${relativeTime(locale, Date.parse(thread.updated_at))}`} className={({ isActive }) => cn('flex min-w-0 items-center gap-2.5 rounded-xl py-2 pl-3 pr-9 text-ink-soft transition-colors hover:bg-sunken/70 hover:text-ink', isActive && 'bg-sunken font-medium text-ink')}>
        <AgentMark kind={thread.agent_kind} className="h-4 w-4" />
        <span className="min-w-0 flex-1 truncate text-[13px]">{thread.title ?? t('untitled')}</span>
      </NavLink>
      {/* The fade sits on a wrapper because `breathe` animates the dot's own
          opacity, and an animation outranks whatever hover sets on it. */}
      <span
        aria-label={t(`state.${thread.run_state}`)}
        className="pointer-events-none absolute right-3.5 top-1/2 -translate-y-1/2 transition-opacity group-hover:opacity-0 group-has-[button:focus-visible]:opacity-0"
      >
        <span
          className={cn(
            'block h-1.5 w-1.5 rounded-full border border-ink-faint/45',
            running && 'breathe border-running bg-running',
            background && 'breathe border-running',
            thread.run_state === 'waiting_input' && 'border-waiting bg-waiting',
          )}
        />
      </span>
      <Button
        size="icon"
        variant="quiet"
        aria-label={t('deleteThread')}
        title={t('deleteThread')}
        onClick={() => setConfirming(true)}
        className="absolute right-1 top-1/2 h-7 w-7 -translate-y-1/2 opacity-0 transition-opacity hover:bg-rule hover:text-failed group-hover:opacity-100 focus-visible:opacity-100"
      >
        <Trash2 size={14} strokeWidth={1.5} />
      </Button>
      {confirming && (
        <ConfirmDialog
          title={t('deleteThread')}
          message={t('confirmDelete')}
          confirmLabel={t('delete')}
          onConfirm={() => void onDelete()}
          onClose={() => setConfirming(false)}
        />
      )}
    </div>
  )
}