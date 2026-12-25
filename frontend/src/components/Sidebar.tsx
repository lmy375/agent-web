import { relativeTime } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import { NavLink, useLocation, useMatch, useNavigate } from 'react-router-dom'
import { ChevronRight, ChevronsDownUp, ChevronsUpDown, Folder, FolderOpen, FolderX, GitBranch, PanelLeftClose, Plus, RefreshCw, Settings2, SquarePen, Trash2, UserRound } from 'lucide-react'
import { leafKey, useWorkspace } from '@/store/workspace'
import { isWorking, type DirectorySummary, type ThreadSummary, type WorktreeSummary } from '@/lib/protocol'
import { AgentMark } from './AgentMark'
import { ConfirmDialog } from './ConfirmDialog'
import { PathText } from './PathText'
import { SidebarResizer } from './SidebarResizer'
import { Button } from './ui/button'
import { useSidebarWidth } from '@/lib/sidebarWidth'
import { baseName, cn, shortenPath } from '@/lib/utils'

const directoryKey = (path: string) => `dir:${path}`
const worktreeKey = (directory: string, worktree: string) => `wt:${directory}\n${worktree}`

export function Sidebar({ className, onCollapse }: { className?: string; onCollapse: () => void }) {
  const { t, formatError } = useI18n()
  const {
    directories, directoriesLoaded, nextCursor, loadMore, loadingMore,
    waiting, treeError, syncing, syncIndex,
  } = useWorkspace()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const onNew = useMatch('/new') !== null
  const onSettings = useMatch('/settings') !== null
  // The tree starts closed and only records folders opened by hand. Folders
  // arriving later from pagination or a refresh therefore stay closed, and each
  // level is fetched when its own folder is opened.
  const [expanded, setExpanded] = useState<Set<string>>(new Set())
  const navRef = useRef<HTMLElement>(null)
  const { width, setWidth, commit } = useSidebarWidth()
  const labelChars = Math.max(12, Math.floor((width - 96) / 6.6))
  const openThread = useMatch('/t/:id')?.params.id ?? null
  const waitingThreads = useMemo(() => waiting.filter((t) => t.run_state === 'waiting_input'), [waiting])
  const isCollapsed = (key: string) => !expanded.has(key)
  const allCollapsed = directories.length > 0 && directories.every((directory) => isCollapsed(directoryKey(directory.path)))

  function toggle(key: string) {
    setExpanded((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  function toggleAll() {
    setExpanded(allCollapsed ? new Set(directories.map((directory) => directoryKey(directory.path))) : new Set())
  }

  // Loading the next folder page as the directory nears its end, and refilling
  // when the first page is too short to make the directory scrollable at all.
  useEffect(() => {
    const nav = navRef.current
    if (!nav) return
    const check = () => {
      if (nav.scrollHeight - nav.scrollTop - nav.clientHeight <= 120) void loadMore()
    }
    check()
    const observer = new ResizeObserver(check)
    observer.observe(nav)
    return () => observer.disconnect()
  }, [loadMore, loadingMore, nextCursor, directories.length])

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

      <nav
        ref={navRef}
        aria-label={t('threads')}
        className="min-h-0 flex-1 overflow-y-auto px-2 pb-4"
        onScroll={(event) => {
          const nav = event.currentTarget
          if (nav.scrollHeight - nav.scrollTop - nav.clientHeight <= 120) void loadMore()
        }}
      >
        {waitingThreads.length > 0 && (
          <section className="mb-3 rounded-2xl bg-waiting/[0.08] p-1">
            <div className="px-2 py-1.5 text-xs font-medium text-waiting">{t('waitingForYou', { count: waitingThreads.length })}</div>
            {waitingThreads.map((thread) => (
              <ThreadRow key={thread.thread_id} thread={thread} open={thread.thread_id === openThread} worktree={waitingWorktreeMark(thread)} />
            ))}
          </section>
        )}
        <div className="flex items-center justify-between pb-1 pl-3 pr-1 pt-2">
          <span className="text-xs font-medium text-ink-faint">{t('threads')}</span>
          <div className="flex items-center gap-0.5">
            <Button
              size="iconSm"
              variant="quiet"
              className="text-ink-faint"
              disabled={syncing}
              onClick={() => void syncIndex()}
              aria-label={syncing ? t('syncingThreads') : t('refreshThreads')}
              title={syncing ? t('syncingThreads') : t('refreshThreads')}
            >
              <RefreshCw size={14} strokeWidth={1.7} className={cn(syncing && 'animate-spin')} />
            </Button>
            {directories.length > 0 && (
              <Button
                size="iconSm"
                variant="quiet"
                className="text-ink-faint"
                onClick={toggleAll}
                aria-label={allCollapsed ? t('expandAllProjects') : t('collapseAllProjects')}
                title={allCollapsed ? t('expandAllProjects') : t('collapseAllProjects')}
              >
                {allCollapsed ? <ChevronsUpDown size={14} strokeWidth={1.7} /> : <ChevronsDownUp size={14} strokeWidth={1.7} />}
              </Button>
            )}
          </div>
        </div>
        {treeError && (
          <div className="mx-2 mb-2 rounded-lg bg-failed/10 px-2.5 py-1.5 text-xs text-failed">{formatError(treeError)}</div>
        )}
        {directories.map((directory) => (
          <DirectorySection
            key={directory.path}
            directory={directory}
            openThread={openThread}
            labelChars={labelChars}
            collapsed={isCollapsed(directoryKey(directory.path))}
            onToggle={() => toggle(directoryKey(directory.path))}
            isCollapsed={isCollapsed}
            onToggleNode={toggle}
          />
        ))}
        {!directoriesLoaded && !treeError && (
          <div className="px-3 py-6 text-xs text-ink-faint">{t('loading')}</div>
        )}
        {directoriesLoaded && !directories.length && (
          <div className="px-3 py-6 text-[13px] leading-relaxed text-ink-faint">
            <FolderOpen size={22} strokeWidth={1.4} className="mb-3" />
            <p>{t('emptyProjects')}</p>
            <p className="mt-1">{t('emptyProjectsHint')}</p>
          </div>
        )}
        {loadingMore && <div className="px-3 py-2 text-xs text-ink-faint">{t('loading')}</div>}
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

function DirectorySection({
  directory, openThread, labelChars, collapsed, onToggle, isCollapsed, onToggleNode,
}: {
  directory: DirectorySummary
  openThread: string | null
  labelChars: number
  collapsed: boolean
  onToggle: () => void
  isCollapsed: (key: string) => boolean
  onToggleNode: (key: string) => void
}) {
  const { t } = useI18n()
  const navigate = useNavigate()
  const isGit = directory.worktree_count > 0
  const directLeaf = leafKey(directory.path, '')
  const worktrees = useWorkspace((s) => s.worktreesByDirectory[directory.path])
  const loadedWorktrees = useWorkspace((s) => s.loadedWorktrees[directory.path] === true)
  const loadingWorktrees = useWorkspace((s) => s.loadingWorktrees[directory.path] === true)
  const directThreads = useWorkspace((s) => s.threadsByLeaf[directLeaf])
  const loadedLeaf = useWorkspace((s) => s.loadedLeaves[directLeaf] === true)
  const loadingLeaf = useWorkspace((s) => s.loadingLeaves[directLeaf] === true)
  const loadWorktrees = useWorkspace((s) => s.loadWorktrees)
  const loadLeaf = useWorkspace((s) => s.loadLeaf)

  useEffect(() => {
    if (collapsed) return
    if (isGit) {
      if (!loadedWorktrees && !loadingWorktrees) void loadWorktrees(directory.path)
    } else if (!loadedLeaf && !loadingLeaf) {
      void loadLeaf(directory.path, '')
    }
  }, [collapsed, isGit, loadedWorktrees, loadingWorktrees, loadedLeaf, loadingLeaf, directory.path, loadWorktrees, loadLeaf])

  return (
    <section className="mb-1.5">
      <div className="group/project mb-0.5 flex items-center gap-0.5">
        <button onClick={onToggle} aria-expanded={!collapsed} className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[13px] font-medium text-ink transition-colors hover:bg-sunken/70" title={`${directory.path}${directory.missing ? ` · ${t('folderMissing')}` : ''}`}>
          <FolderMark size={15} missing={directory.missing} label={t('folderMissing')} />
          <span className="truncate">{shortenPath(directory.path, labelChars)}</span>
          <ChevronRight size={13} className={cn('shrink-0 text-ink-faint transition-transform', !collapsed && 'rotate-90')} />
        </button>
        <Button size="icon" variant="quiet" className="h-7 w-7 opacity-0 group-hover/project:opacity-100 focus-visible:opacity-100" onClick={() => navigate(`/new?cwd=${encodeURIComponent(directory.path)}`)} aria-label={t('newInProject', { project: baseName(directory.path) })} title={t('newInThisProject')}><Plus size={14} /></Button>
      </div>
      {!collapsed && (isGit ? (
        <>
          {!loadedWorktrees && <div className="px-4 py-1.5 text-xs text-ink-faint">{t('loading')}</div>}
          {(worktrees ?? []).map((worktree) => (
            <WorktreeSection
              key={worktree.path}
              directory={directory.path}
              worktree={worktree}
              openThread={openThread}
              collapsed={isCollapsed(worktreeKey(directory.path, worktree.path))}
              onToggle={() => onToggleNode(worktreeKey(directory.path, worktree.path))}
            />
          ))}
        </>
      ) : (
        <>
          {!loadedLeaf && <div className="px-4 py-1.5 text-xs text-ink-faint">{t('loading')}</div>}
          {(directThreads ?? []).map((thread) => (
            <ThreadRow key={thread.thread_id} thread={thread} open={thread.thread_id === openThread} />
          ))}
        </>
      ))}
    </section>
  )
}

function WorktreeSection({
  directory, worktree, openThread, collapsed, onToggle,
}: {
  directory: string
  worktree: WorktreeSummary
  openThread: string | null
  collapsed: boolean
  onToggle: () => void
}) {
  const { t } = useI18n()
  const key = leafKey(directory, worktree.path)
  const threads = useWorkspace((s) => s.threadsByLeaf[key])
  const loaded = useWorkspace((s) => s.loadedLeaves[key] === true)
  const loading = useWorkspace((s) => s.loadingLeaves[key] === true)
  const loadLeaf = useWorkspace((s) => s.loadLeaf)

  useEffect(() => {
    if (collapsed) return
    if (!loaded && !loading) void loadLeaf(directory, worktree.path)
  }, [collapsed, loaded, loading, directory, worktree.path, loadLeaf])

  return (
    <div className="ml-2 border-l border-rule/60 pl-1">
      <button
        onClick={onToggle}
        aria-expanded={!collapsed}
        title={`${worktree.path}${worktree.branch ? ` · ${worktree.branch}` : ''}${worktree.missing ? ` · ${t('folderMissing')}` : ''}`}
        className="flex w-full min-w-0 items-center gap-1.5 rounded-lg px-2 py-1.5 text-left text-[12.5px] text-ink-soft transition-colors hover:bg-sunken/70"
      >
        <FolderMark size={13} missing={worktree.missing} label={t('folderMissing')} />
        <PathText path={worktree.path} className="min-w-0 flex-1 truncate" />
        {worktree.main && (
          <span className="shrink-0 rounded-md bg-sunken px-1.5 py-0.5 text-[10px] leading-none text-ink-faint">{t('mainWorktree')}</span>
        )}
        {worktree.branch && (
          <span className="flex min-w-0 max-w-[48%] shrink-0 items-center gap-1 rounded-md border border-rule/70 bg-paper px-1.5 py-0.5 leading-none text-ink">
            <GitBranch size={11} strokeWidth={1.9} className="shrink-0 text-ink-soft" />
            <span className="truncate text-[11px] font-medium">{worktree.branch}</span>
          </span>
        )}
        <ChevronRight size={12} className={cn('shrink-0 text-ink-faint transition-transform', !collapsed && 'rotate-90')} />
      </button>
      {!collapsed && (
        <>
          {!loaded && <div className="px-3 py-1.5 text-xs text-ink-faint">{t('loading')}</div>}
          {(threads ?? []).map((thread) => (
            <ThreadRow key={thread.thread_id} thread={thread} open={thread.thread_id === openThread} nested />
          ))}
        </>
      )}
    </div>
  )
}

/** The row carries its own deletion: the thread it names is the only thing a
 *  row is about, and the open thread's header should not have to hold a control
 *  for it. Hover swaps the state dot for the button, so neither crowds the
 *  title. */
interface WorktreeMark {
  path: string
  branch: string
  missing: boolean
}

function waitingWorktreeMark(thread: ThreadSummary): WorktreeMark | undefined {
  if (!thread.worktree || thread.worktree === thread.directory) return undefined
  return {
    path: thread.worktree,
    branch: thread.branch,
    missing: thread.worktree_missing === true,
  }
}

function FolderMark({ size, missing, label }: { size: number; missing?: boolean; label: string }) {
  if (missing) return <FolderX size={size} strokeWidth={1.7} className="shrink-0 text-failed" aria-label={label} />
  return <Folder size={size} strokeWidth={1.7} className="shrink-0 text-ink-faint" />
}

function ThreadRow({ thread, open, worktree, nested = false }: { thread: ThreadSummary; open: boolean; worktree?: WorktreeMark; nested?: boolean }) {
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
      <NavLink
        to={`/t/${encodeURIComponent(thread.thread_id)}`}
        title={`${thread.title ?? t('untitled')} · ${relativeTime(locale, Date.parse(thread.updated_at))}${worktree ? ` · ${worktree.path}` : ''}`}
        className={({ isActive }) => cn(
          'flex min-w-0 items-center gap-2.5 rounded-xl py-2 pr-9 text-ink-soft transition-colors hover:bg-sunken/70 hover:text-ink',
          nested ? 'pl-5' : 'pl-3',
          isActive && 'bg-sunken font-medium text-ink',
        )}
      >
        <AgentMark kind={thread.agent_kind} className="h-4 w-4" />
        <span className="min-w-0 flex-1 truncate text-[13px]">{thread.title ?? t('untitled')}</span>
        {worktree && (
          <span
            title={`${worktree.path}${worktree.branch ? ` · ${worktree.branch}` : ''}${worktree.missing ? ` · ${t('folderMissing')}` : ''}`}
            className="flex min-w-0 max-w-[56%] shrink-0 items-center gap-1.5 rounded-md border border-rule/70 bg-paper px-1.5 py-0.5 text-[11px] leading-none text-ink-soft"
          >
            <FolderMark size={10} missing={worktree.missing} label={t('folderMissing')} />
            <span className="min-w-0 flex-1 truncate">{shortenPath(worktree.path, 24)}</span>
            {worktree.branch && (
              <span className="flex min-w-0 flex-[1.3] items-center gap-1 text-ink">
                <GitBranch size={11} strokeWidth={1.9} className="shrink-0 text-ink-soft" />
                <span className="min-w-0 truncate text-[11px] font-medium">{worktree.branch}</span>
              </span>
            )}
          </span>
        )}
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
