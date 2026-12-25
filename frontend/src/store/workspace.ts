import { asDisplayError, type DisplayError } from '@/i18n/core'
/** Everything that is true across threads: who is signed in, which agents this
 *  machine has, and the database-backed directory tree with its live updates. */
import { create } from 'zustand'
import { api, subscribe } from '@/lib/api'
import { useLanguage } from '@/i18n'
import type { AgentDescriptor, AgentKind, AuthStatus, DirectorySummary, ServerConfig, ServerEvent, ThreadOptions, ThreadSummary, WorktreeSummary, WorkspaceSettings } from '@/lib/protocol'

export function leafKey(directory: string, worktree: string): string {
  return `${directory}\n${worktree}`
}

interface WorkspaceState {
  auth: AuthStatus | null
  /** Why the very first call failed. Until it is answered one way or the
   *  other, there is nothing the app can honestly render. */
  unreachable: DisplayError | null
  config: ServerConfig | null
  /** Null until the first load; every reader wants the server's answer rather
   *  than a guess at it. */
  settings: WorkspaceSettings | null
  agents: AgentDescriptor[]
  directories: DirectorySummary[]
  directoriesLoaded: boolean
  nextCursor: string | null
  loadingMore: boolean
  waiting: ThreadSummary[]
  worktreesByDirectory: Record<string, WorktreeSummary[]>
  threadsByLeaf: Record<string, ThreadSummary[]>
  loadedWorktrees: Record<string, boolean>
  loadedLeaves: Record<string, boolean>
  loadingWorktrees: Record<string, boolean>
  loadingLeaves: Record<string, boolean>
  /** Loaded thread summaries kept for open-thread lookups and the waiting strip. */
  threads: ThreadSummary[]
  /** Bumped whenever the tree is rebuilt so late layer responses cannot write stale rows. */
  treeVersion: number
  syncing: boolean
  /** Why a directory-tree request failed, shown inside the sidebar. */
  treeError: DisplayError | null
  /** Why the directory could not be read, shown in place of the list. */
  error: DisplayError | null

  checkAuth: () => Promise<void>
  signIn: (password: string) => Promise<DisplayError | null>
  signOut: () => Promise<void>
  load: () => Promise<void>
  reloadTree: () => Promise<void>
  loadMore: () => Promise<void>
  loadWorktrees: (directory: string) => Promise<void>
  loadLeaf: (directory: string, worktree: string) => Promise<void>
  syncIndex: () => Promise<void>
  watchDirectory: () => () => void
  refreshAgents: () => Promise<void>
  saveSettings: (settings: WorkspaceSettings) => Promise<void>
  create: (kind: AgentKind, cwd: string, options?: Partial<ThreadOptions>) => Promise<ThreadSummary>
  rename: (id: string, title: string) => Promise<void>
  remove: (id: string) => Promise<void>
  descriptor: (kind: AgentKind) => AgentDescriptor | undefined
}

/** Newest first, which is the only order the directory is ever shown in. */
function sortedThreads(threads: ThreadSummary[]): ThreadSummary[] {
  return [...threads].sort((a, b) => {
    const byTime = Date.parse(b.updated_at) - Date.parse(a.updated_at)
    return byTime === 0 ? b.thread_id.localeCompare(a.thread_id) : byTime
  })
}

function sortedDirectories(directories: DirectorySummary[]): DirectorySummary[] {
  return [...directories].sort((a, b) => {
    const byTime = Date.parse(b.updated_at) - Date.parse(a.updated_at)
    return byTime === 0 ? b.path.localeCompare(a.path) : byTime
  })
}

function sortedWorktrees(worktrees: WorktreeSummary[]): WorktreeSummary[] {
  return [...worktrees].sort((a, b) => {
    if (a.main !== b.main) return a.main ? -1 : 1
    const byTime = Date.parse(b.updated_at) - Date.parse(a.updated_at)
    return byTime === 0 ? b.path.localeCompare(a.path) : byTime
  })
}

/** The directory has three sources -- a page, a command's reply, and the live
 *  stream -- and they race: a new thread is published before its own POST has
 *  returned. All three fold in through here, keyed by thread id, so a row can
 *  only ever exist once however it arrived. */
function mergeThreads(existing: ThreadSummary[], incoming: ThreadSummary[]): ThreadSummary[] {
  const rows = new Map(existing.map((t) => [t.thread_id, t]))
  for (const row of incoming) rows.set(row.thread_id, row)
  return sortedThreads([...rows.values()])
}

function mergeDirectories(existing: DirectorySummary[], incoming: DirectorySummary[]): DirectorySummary[] {
  const rows = new Map(existing.map((d) => [d.path, d]))
  for (const row of incoming) rows.set(row.path, row)
  return sortedDirectories([...rows.values()])
}

function clearedTree() {
  return {
    worktreesByDirectory: {} as Record<string, WorktreeSummary[]>,
    threadsByLeaf: {} as Record<string, ThreadSummary[]>,
    loadedWorktrees: {} as Record<string, boolean>,
    loadedLeaves: {} as Record<string, boolean>,
    loadingWorktrees: {} as Record<string, boolean>,
    loadingLeaves: {} as Record<string, boolean>,
    threads: [] as ThreadSummary[],
    loadingMore: false,
  }
}

function updateThreadCaches(state: WorkspaceState, summary: ThreadSummary): Partial<WorkspaceState> {
  const key = leafKey(summary.directory, summary.worktree)
  const threadsByLeaf = { ...state.threadsByLeaf }
  if (state.loadedLeaves[key]) {
    threadsByLeaf[key] = mergeThreads(threadsByLeaf[key] ?? [], [summary])
  }
  const threads = mergeThreads(state.threads, [summary])
  let waiting = state.waiting
  const hidden = !state.settings?.show_deleted_directories && (summary.directory_missing || summary.worktree_missing)
  if (summary.run_state === 'waiting_input' && !hidden) {
    waiting = mergeThreads(waiting, [summary])
  } else if (waiting.some((t) => t.thread_id === summary.thread_id)) {
    waiting = waiting.filter((t) => t.thread_id !== summary.thread_id)
  }
  let directories = state.directories
  const directoryIndex = directories.findIndex((d) => d.path === summary.directory)
  if (directoryIndex >= 0 && Date.parse(summary.updated_at) > Date.parse(directories[directoryIndex].updated_at)) {
    const next = [...directories]
    next[directoryIndex] = { ...next[directoryIndex], updated_at: summary.updated_at }
    directories = sortedDirectories(next)
  }
  let worktreesByDirectory = state.worktreesByDirectory
  const worktrees = worktreesByDirectory[summary.directory]
  if (worktrees && summary.worktree) {
    const index = worktrees.findIndex((w) => w.path === summary.worktree)
    if (index >= 0 && Date.parse(summary.updated_at) > Date.parse(worktrees[index].updated_at)) {
      const next = [...worktrees]
      next[index] = { ...next[index], updated_at: summary.updated_at, branch: summary.branch || next[index].branch }
      worktreesByDirectory = { ...worktreesByDirectory, [summary.directory]: sortedWorktrees(next) }
    }
  }
  return { threads, threadsByLeaf, waiting, directories, worktreesByDirectory }
}

function removeThreadCaches(state: WorkspaceState, threadID: string): Partial<WorkspaceState> {
  const threadsByLeaf: Record<string, ThreadSummary[]> = {}
  for (const [key, rows] of Object.entries(state.threadsByLeaf)) {
    threadsByLeaf[key] = rows.filter((t) => t.thread_id !== threadID)
  }
  return {
    threads: state.threads.filter((t) => t.thread_id !== threadID),
    waiting: state.waiting.filter((t) => t.thread_id !== threadID),
    threadsByLeaf,
  }
}

/** An install nobody has chosen a language for leaves the browser's own
 *  preferences deciding, which is what the mirror already resolved. */
function applyLocale(settings: WorkspaceSettings) {
  if (settings.locale) useLanguage.getState().setLocale(settings.locale)
}

export const useWorkspace = create<WorkspaceState>((set, get) => ({
  auth: null,
  unreachable: null,
  config: null,
  settings: null,
  agents: [],
  directories: [],
  directoriesLoaded: false,
  nextCursor: null,
  loadingMore: false,
  waiting: [],
  worktreesByDirectory: {},
  threadsByLeaf: {},
  loadedWorktrees: {},
  loadedLeaves: {},
  loadingWorktrees: {},
  loadingLeaves: {},
  threads: [],
  treeVersion: 0,
  syncing: false,
  treeError: null,
  error: null,

  async checkAuth() {
    try {
      set({ auth: await api.authStatus(), unreachable: null })
    } catch (error) {
      set({ unreachable: asDisplayError(error, 'error.unreachable') })
    }
  },

  async signIn(password) {
    try {
      set({ auth: await api.login(password) })
      return null
    } catch (error) {
      return asDisplayError(error, 'error.signIn')
    }
  },

  async signOut() {
    const auth = await api.logout()
    set((state) => ({ auth, waiting: [], directories: [], nextCursor: null, agents: [], settings: null, directoriesLoaded: false, treeVersion: state.treeVersion + 1, ...clearedTree() }))
  },

  async load() {
    try {
      const [config, agents, directories, settings, waiting] = await Promise.all([
        api.config(), api.agents(), api.directories(), api.settings(), api.waitingThreads(),
      ])
      set((state) => ({
        config, agents, settings,
        directories: directories.directories,
        nextCursor: directories.next_cursor,
        directoriesLoaded: true,
        waiting: waiting.threads,
        treeVersion: state.treeVersion + 1,
        ...clearedTree(),
        treeError: null,
        error: null,
      }))
      applyLocale(settings)
    } catch (error) {
      set({ error: asDisplayError(error, 'error.unreachable') })
    }
  },

  async reloadTree() {
    try {
      const [directories, waiting] = await Promise.all([api.directories(), api.waitingThreads()])
      set((state) => ({
        directories: directories.directories,
        nextCursor: directories.next_cursor,
        directoriesLoaded: true,
        waiting: waiting.threads,
        treeVersion: state.treeVersion + 1,
        ...clearedTree(),
        treeError: null,
      }))
    } catch (error) {
      set({ treeError: asDisplayError(error, 'error.unreachable') })
    }
  },

  async refreshAgents() {
    try {
      set({ agents: await api.agents() })
    } catch (error) {
      set({ error: asDisplayError(error, 'error.unreachable') })
    }
  },

  // The language applies once the server has taken it, so a save that fails
  // leaves the app speaking the language the server still holds.
  async saveSettings(next) {
    const previous = get().settings
    const settings = await api.saveSettings(next)
    set({ settings })
    applyLocale(settings)
    if (previous?.show_deleted_directories !== settings.show_deleted_directories) await get().reloadTree()
  },

  async loadMore() {
    const { nextCursor, loadingMore, treeVersion } = get()
    if (!nextCursor || loadingMore) return
    set({ loadingMore: true })
    try {
      const list = await api.directories(nextCursor)
      if (get().treeVersion !== treeVersion) return
      set((state) => ({
        directories: mergeDirectories(state.directories, list.directories),
        nextCursor: list.next_cursor,
        treeError: null,
      }))
    } catch (error) {
      if (get().treeVersion === treeVersion) set({ treeError: asDisplayError(error, 'error.unreachable') })
    } finally {
      if (get().treeVersion === treeVersion) set({ loadingMore: false })
    }
  },

  async loadWorktrees(directory) {
    if (get().loadedWorktrees[directory] || get().loadingWorktrees[directory]) return
    const treeVersion = get().treeVersion
    set((state) => ({ loadingWorktrees: { ...state.loadingWorktrees, [directory]: true } }))
    try {
      const list = await api.worktrees(directory)
      if (get().treeVersion !== treeVersion) return
      set((state) => ({
        worktreesByDirectory: { ...state.worktreesByDirectory, [directory]: sortedWorktrees(list.worktrees) },
        loadedWorktrees: { ...state.loadedWorktrees, [directory]: true },
        loadingWorktrees: { ...state.loadingWorktrees, [directory]: false },
        treeError: null,
      }))
    } catch (error) {
      if (get().treeVersion !== treeVersion) return
      set((state) => ({
        loadingWorktrees: { ...state.loadingWorktrees, [directory]: false },
        treeError: asDisplayError(error, 'error.unreachable'),
      }))
    }
  },

  async loadLeaf(directory, worktree) {
    const key = leafKey(directory, worktree)
    if (get().loadedLeaves[key] || get().loadingLeaves[key]) return
    const treeVersion = get().treeVersion
    set((state) => ({ loadingLeaves: { ...state.loadingLeaves, [key]: true } }))
    try {
      const list = await api.indexedThreads(directory, worktree)
      if (get().treeVersion !== treeVersion) return
      set((state) => ({
        threadsByLeaf: { ...state.threadsByLeaf, [key]: sortedThreads(list.threads) },
        loadedLeaves: { ...state.loadedLeaves, [key]: true },
        loadingLeaves: { ...state.loadingLeaves, [key]: false },
        threads: mergeThreads(state.threads, list.threads),
        treeError: null,
      }))
    } catch (error) {
      if (get().treeVersion !== treeVersion) return
      set((state) => ({
        loadingLeaves: { ...state.loadingLeaves, [key]: false },
        treeError: asDisplayError(error, 'error.unreachable'),
      }))
    }
  },

  async syncIndex() {
    if (get().syncing) return
    set({ syncing: true, treeError: null })
    try {
      await api.syncIndex()
      await get().reloadTree()
    } catch (error) {
      set({ treeError: asDisplayError(error, 'error.unreachable') })
    } finally {
      set({ syncing: false })
    }
  },

  // The directory stream is why a thread another tab is running shows as
  // running here, without anyone polling.
  watchDirectory() {
    return subscribe(null, {
      onEvent(event: ServerEvent) {
        if (event.type === 'thread_updated') {
          set((state) => updateThreadCaches(state, event.summary))
        } else if (event.type === 'thread_deleted') {
          set((state) => removeThreadCaches(state, event.thread_id))
        }
      },
      onOpen: () => void get().load(),
    })
  },

  async create(kind, cwd, options) {
    const summary = await api.createThread({ agent_kind: kind, cwd, options })
    set((state) => updateThreadCaches(state, summary))
    void get().reloadTree()
    return summary
  },

  async rename(id, title) {
    const summary = await api.rename(id, title)
    set((state) => updateThreadCaches(state, summary))
  },

  async remove(id) {
    await api.remove(id)
    set((state) => removeThreadCaches(state, id))
    await get().reloadTree()
  },

  descriptor: (kind) => get().agents.find((a) => a.kind === kind),
}))
