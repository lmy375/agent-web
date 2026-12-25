import { SERVER_EVENT_TYPES, type AgentDescriptor, type AuthStatus, type BrowserProbe, type ClientCommand, type CreateThread, type DirListing, type DirectoryList, type FileEntry, type FileListing, type ModelConfig, type ModelOption, type ServerConfig, type ServerEvent, type SyncResult, type SystemInfo, type TextFile, type ThreadDetail, type ThreadList, type ThreadSummary, type TranscriptPage, type WorktreeList, type WorkspaceSettings } from './protocol'

export class ApiError extends Error {
  code: string
  status: number
  constructor(code: string, message: string, status: number) {
    super(message)
    this.code = code
    this.status = status
  }
}

async function failure(response: Response): Promise<ApiError> {
  const body = (await response.json().catch(() => null)) as { detail?: { code: string; message: string } } | null
  return new ApiError(body?.detail?.code ?? 'unknown', body?.detail?.message ?? response.statusText, response.status)
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const json = init?.body !== undefined && !(init.body instanceof FormData)
  const response = await fetch('/api' + path, {
    ...init,
    headers: json ? { 'Content-Type': 'application/json', ...init?.headers } : init?.headers,
  })
  if (!response.ok) throw await failure(response)
  if (response.status === 204) return undefined as T
  return (await response.json()) as T
}

const post = <T>(path: string, body: unknown) => call<T>(path, { method: 'POST', body: JSON.stringify(body) })

async function uploadFile(dir: string, file: File): Promise<FileEntry> {
  const form = new FormData()
  form.set('dir', dir)
  form.set('file', file, file.name)
  const response = await fetch('/api/files/upload', { method: 'POST', body: form })
  if (!response.ok) throw await failure(response)
  return (await response.json()) as FileEntry
}

export const api = {
  authStatus: () => call<AuthStatus>('/auth/status'),
  login: (password: string) => post<AuthStatus>('/auth/login', { password }),
  logout: () => post<AuthStatus>('/auth/logout', {}),

  config: () => call<ServerConfig>('/config'),
  settings: () => call<WorkspaceSettings>('/settings'),
  saveSettings: (settings: WorkspaceSettings) =>
    call<WorkspaceSettings>('/settings', { method: 'PUT', body: JSON.stringify(settings) }),
  fetchModels: (config: Pick<ModelConfig, 'base_url' | 'api_key'>) => post<ModelOption[]>('/models/fetch', config),
  agents: () => call<AgentDescriptor[]>('/agents'),
  system: () => call<SystemInfo>('/system'),
  dirs: (path?: string) => call<DirListing>('/fs/dirs' + (path ? `?path=${encodeURIComponent(path)}` : '')),
  gitBranch: (path: string) => call<{ branch: string }>(`/git?path=${encodeURIComponent(path)}`),

  directories: (cursor?: string) =>
    call<DirectoryList>('/index/directories' + (cursor ? `?cursor=${encodeURIComponent(cursor)}` : '')),
  worktrees: (directory: string) =>
    call<WorktreeList>(`/index/worktrees?directory=${encodeURIComponent(directory)}`),
  indexedThreads: (directory: string, worktree?: string) =>
    call<ThreadList>(`/index/threads?directory=${encodeURIComponent(directory)}` + (worktree ? `&worktree=${encodeURIComponent(worktree)}` : '')),
  waitingThreads: () => call<ThreadList>('/index/waiting'),
  syncIndex: () => post<SyncResult>('/index/sync', {}),
  createThread: (body: CreateThread) => post<ThreadSummary>('/threads', body),
  thread: (id: string) => call<ThreadDetail>(`/threads/${encodeURIComponent(id)}`),
  rename: (id: string, title: string) =>
    call<ThreadSummary>(`/threads/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify({ title }) }),
  remove: (id: string) => call<void>(`/threads/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  messages: (id: string, before?: string) =>
    call<TranscriptPage>(`/threads/${encodeURIComponent(id)}/messages` + (before ? `?before=${encodeURIComponent(before)}` : '')),
  send: (id: string, command: ClientCommand) => post<void>(`/threads/${encodeURIComponent(id)}/input`, command),
  searchFiles: (id: string, query: string) =>
    call<{ paths: string[]; truncated: boolean }>(
      `/threads/${encodeURIComponent(id)}/files/search?q=${encodeURIComponent(query)}`,
    ),

  files: {
    list: (path: string) => call<FileListing>(`/files/tree?path=${encodeURIComponent(path)}`),
    read: (path: string) => call<TextFile>(`/files/content?path=${encodeURIComponent(path)}`),
    save: (path: string, content: string) =>
      call<TextFile>('/files/content', { method: 'PUT', body: JSON.stringify({ path, content }) }),
    mkdir: (path: string) => post<void>('/files/folder', { path }),
    remove: (path: string) => call<void>(`/files?path=${encodeURIComponent(path)}`, { method: 'DELETE' }),
    upload: uploadFile,
    downloadUrl: (path: string) => `/api/files/download?path=${encodeURIComponent(path)}`,
  },

  browser: {
    probe: (url: string, origin: string) =>
      call<BrowserProbe>(`/browser/probe?url=${encodeURIComponent(url)}&origin=${encodeURIComponent(origin)}`),
  },
}

/**
 * Subscribe to a thread's events, or to the directory stream when `threadID` is
 * null. EventSource reconnects on its own; `onOpen` fires on every connection,
 * which is where a caller resyncs the state the gap may have changed.
 */
export function subscribe(
  threadID: string | null,
  handlers: { onEvent: (event: ServerEvent) => void; onOpen?: () => void },
): () => void {
  const path = threadID === null ? '/api/events' : `/api/threads/${encodeURIComponent(threadID)}/events`
  const source = new EventSource(path)
  // Every event type is its own SSE event name, so one generic listener has to
  // be attached per name rather than to `message`.
  const names: ServerEvent['type'][] = Object.values(SERVER_EVENT_TYPES)
  const listener = (event: MessageEvent<string>) => handlers.onEvent(JSON.parse(event.data) as ServerEvent)
  for (const name of names) source.addEventListener(name, listener as EventListener)
  if (handlers.onOpen) source.addEventListener('open', handlers.onOpen)
  return () => {
    for (const name of names) source.removeEventListener(name, listener as EventListener)
    source.close()
  }
}
