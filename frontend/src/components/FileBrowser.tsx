import { asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import {
  ArrowUp, ChevronRight, Download, File as FileIcon, Folder, FolderOpen, FolderPlus, Globe, Home,
  LoaderCircle, RefreshCw, Trash2, Upload, X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { ChangeEvent, ReactNode } from 'react'
import { api } from '@/lib/api'
import type { FileEntry } from '@/lib/protocol'
import { cn } from '@/lib/utils'
import { usePanel } from '@/store/panel'
import { useWorkspace } from '@/store/workspace'
import { ConfirmDialog } from './ConfirmDialog'
import { FileEditor } from './FileEditor'
import { NewFolderDialog } from './NewFolderDialog'
import { Button } from './ui/button'
import { Input } from './ui/field'

function parentPath(path: string): string {
  const index = path.lastIndexOf('/')
  return index <= 0 ? '/' : path.slice(0, index)
}

/** A lazily loaded file tree rooted at the active thread's directory. */
export function FileBrowser({ root }: { root: string }) {
  const { t, formatError } = useI18n()
  const home = useWorkspace((s) => s.config?.home_dir ?? null)
  const openBrowser = usePanel((s) => s.openBrowser)
  const [cwd, setCwd] = useState(root)
  const [draft, setDraft] = useState(root)
  const [trees, setTrees] = useState<Record<string, FileEntry[]>>({})
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set())
  const [loadingDirs, setLoadingDirs] = useState<ReadonlySet<string>>(new Set())
  const [error, setError] = useState<DisplayError | null>(null)
  const [editingPath, setEditingPath] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<FileEntry | null>(null)
  const [newFolderIn, setNewFolderIn] = useState<string | null>(null)
  const [uploadingTo, setUploadingTo] = useState<string | null>(null)
  const uploadInput = useRef<HTMLInputElement>(null)
  const uploadTarget = useRef(root)

  const listDir = useCallback((dir: string): Promise<string | null> =>
    api.files.list(dir).then(
      (listing) => {
        setTrees((prev) => ({ ...prev, [listing.path]: listing.entries }))
        return listing.path
      },
      (problem) => {
        setError(asDisplayError(problem, 'error.file_invalid'))
        return null
      },
    ), [])

  const load = useCallback(async (dir: string): Promise<string | null> => {
    setLoadingDirs((prev) => new Set(prev).add(dir))
    try {
      return await listDir(dir)
    } finally {
      setLoadingDirs((prev) => {
        const next = new Set(prev)
        next.delete(dir)
        return next
      })
    }
  }, [listDir])

  useEffect(() => {
    void listDir(root)
  }, [root, listDir])

  async function goTo(target: string) {
    const next = target.trim()
    if (!next) {
      setDraft(cwd)
      return
    }
    setError(null)
    const resolved = await load(next)
    if (resolved === null) {
      setDraft(cwd)
      return
    }
    setCwd(resolved)
    setDraft(resolved)
  }

  function expand(path: string) {
    setExpanded((prev) => new Set(prev).add(path))
  }

  async function toggleDir(path: string) {
    if (expanded.has(path)) {
      setExpanded((prev) => {
        const next = new Set(prev)
        next.delete(path)
        return next
      })
      return
    }
    expand(path)
    if (!trees[path]) await load(path)
  }

  function refresh() {
    setError(null)
    void load(cwd)
    for (const dir of expanded) {
      if (dir !== cwd) void load(dir)
    }
  }

  function chooseUpload(dir: string) {
    uploadTarget.current = dir
    setError(null)
    uploadInput.current?.click()
  }

  async function onFilesPicked(event: ChangeEvent<HTMLInputElement>) {
    const files = Array.from(event.target.files ?? [])
    event.target.value = ''
    if (!files.length) return
    const dir = uploadTarget.current
    setError(null)
    setUploadingTo(dir)
    try {
      for (const file of files) await api.files.upload(dir, file)
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
    } finally {
      setUploadingTo(null)
      if (dir !== cwd) expand(dir)
      await load(dir)
    }
  }

  async function removeEntry(entry: FileEntry) {
    setError(null)
    try {
      await api.files.remove(entry.path)
      setTrees((prev) => {
        const next = { ...prev }
        for (const key of Object.keys(next)) {
          if (key === entry.path || key.startsWith(entry.path + '/')) delete next[key]
        }
        return next
      })
      setExpanded((prev) =>
        new Set([...prev].filter((path) => path !== entry.path && !path.startsWith(entry.path + '/'))),
      )
      await load(parentPath(entry.path))
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
    }
  }

  if (editingPath !== null) {
    return <FileEditor path={editingPath} onClose={() => setEditingPath(null)} />
  }

  const banner = error && (
    <div className="mx-3 mt-2 flex items-start gap-2 rounded-md border border-failed/30 bg-failed/[0.06] px-2.5 py-1.5 text-xs text-failed">
      <span className="min-w-0 flex-1 break-words">{formatError(error)}</span>
      <button type="button" onClick={() => setError(null)} aria-label={t('dismiss')} className="shrink-0 opacity-70 hover:opacity-100">
        <X size={13} />
      </button>
    </div>
  )

  function renderDir(dir: string, depth: number): ReactNode {
    const entries = trees[dir]
    if (!entries) {
      return (
        <div className="py-1.5 text-xs text-ink-faint" style={{ paddingLeft: depth * 14 + 26 }}>
          {loadingDirs.has(dir) ? t('loading') : ''}
        </div>
      )
    }
    if (!entries.length) {
      return (
        <div className="py-1.5 text-xs text-ink-faint" style={{ paddingLeft: depth * 14 + 26 }}>
          {t('emptyFolder')}
        </div>
      )
    }
    return entries.map((entry) => (
      <div key={entry.path}>
        <div
          className="group flex h-7 items-center rounded-md pr-1 text-[13px] text-ink-soft hover:bg-sunken/70 hover:text-ink"
          style={{ paddingLeft: depth * 14 + 4 }}
        >
          {entry.is_dir ? (
            <button
              type="button"
              onClick={() => void toggleDir(entry.path)}
              aria-expanded={expanded.has(entry.path)}
              title={entry.path}
              className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
            >
              <ChevronRight size={13} className={cn('shrink-0 text-ink-faint transition-transform', expanded.has(entry.path) && 'rotate-90')} />
              {expanded.has(entry.path)
                ? <FolderOpen size={14} className="shrink-0 text-ink-faint" />
                : <Folder size={14} className="shrink-0 text-ink-faint" />}
              <span className="truncate">{entry.name}</span>
              {loadingDirs.has(entry.path) && <LoaderCircle size={11} className="shrink-0 animate-spin text-ink-faint" />}
            </button>
          ) : (
            <button
              type="button"
              onClick={() => setEditingPath(entry.path)}
              title={entry.path}
              className="flex min-w-0 flex-1 items-center gap-1.5 pl-[19px] text-left"
            >
              <FileIcon size={14} className="shrink-0 text-ink-faint" />
              <span className="truncate">{entry.name}</span>
            </button>
          )}
          <div className="flex shrink-0 items-center opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
            {entry.is_dir ? (
              <>
                <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('uploadTo', { name: entry.name })} title={t('uploadTo', { name: entry.name })} onClick={() => chooseUpload(entry.path)} disabled={uploadingTo !== null}>
                  {uploadingTo === entry.path ? <LoaderCircle size={13} className="animate-spin" /> : <Upload size={13} />}
                </Button>
                <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('newFolderIn', { name: entry.name })} title={t('newFolderIn', { name: entry.name })} onClick={() => setNewFolderIn(entry.path)}>
                  <FolderPlus size={13} />
                </Button>
              </>
            ) : (
              <>
                {/\.html?$/i.test(entry.name) && (
                  <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('openInBrowser')} title={t('openInBrowser')} onClick={() => openBrowser(entry.path)}>
                    <Globe size={13} />
                  </Button>
                )}
                <a
                  href={api.files.downloadUrl(entry.path)}
                  download={entry.name}
                  title={t('downloadFile', { name: entry.name })}
                  aria-label={t('downloadFile', { name: entry.name })}
                  className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-ink-soft transition-colors hover:bg-rule/70 hover:text-ink"
                >
                  <Download size={13} />
                </a>
              </>
            )}
            <Button size="iconSm" variant="quiet" className="hover:bg-rule/70 hover:text-failed" aria-label={t('deleteItem', { name: entry.name })} title={t('deleteItem', { name: entry.name })} onClick={() => setDeleting(entry)}>
              <Trash2 size={13} />
            </Button>
          </div>
        </div>
        {entry.is_dir && expanded.has(entry.path) && renderDir(entry.path, depth + 1)}
      </div>
    ))
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-10 shrink-0 items-center gap-1 border-b border-rule/70 px-2">
        <Button
          size="iconSm" variant="quiet" className="hover:bg-rule/70"
          aria-label={t('parentDirectory')} title={t('parentDirectory')}
          disabled={cwd === '/'} onClick={() => void goTo(parentPath(cwd))}
        >
          <ArrowUp size={14} />
        </Button>
        {home && (
          <Button
            size="iconSm" variant="quiet" className="hover:bg-rule/70"
            aria-label={t('homeDirectory')} title={t('homeDirectory')}
            onClick={() => void goTo(home)}
          >
            <Home size={14} />
          </Button>
        )}
        <Input
          aria-label={t('currentDirectory')}
          title={cwd}
          value={draft}
          spellCheck={false}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') void goTo(draft)
            if (event.key === 'Escape') setDraft(cwd)
          }}
          onBlur={() => {
            if (draft !== cwd) void goTo(draft)
          }}
          className="h-7 min-w-0 flex-1 px-1.5 font-mono text-[11px]"
        />
        <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('uploadFiles')} title={t('uploadFiles')} onClick={() => chooseUpload(cwd)} disabled={uploadingTo !== null}>
          {uploadingTo === cwd ? <LoaderCircle size={14} className="animate-spin" /> : <Upload size={14} />}
        </Button>
        <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('newFolder')} title={t('newFolder')} onClick={() => setNewFolderIn(cwd)}>
          <FolderPlus size={14} />
        </Button>
        <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('refreshFiles')} title={t('refreshFiles')} onClick={refresh}>
          <RefreshCw size={14} />
        </Button>
      </div>
      {banner}
      <div role="tree" aria-label={t('files')} className="min-h-0 flex-1 overflow-auto py-2">
        {trees[cwd] !== undefined ? renderDir(cwd, 0) : (
          <div className="px-3 py-2 text-xs text-ink-faint">{t('loading')}</div>
        )}
      </div>

      <input ref={uploadInput} type="file" multiple className="hidden" onChange={(event) => void onFilesPicked(event)} />
      {newFolderIn !== null && (
        <NewFolderDialog
          dir={newFolderIn}
          onClose={() => setNewFolderIn(null)}
          onCreated={(dir) => {
            setNewFolderIn(null)
            if (dir !== cwd) expand(dir)
            void load(dir)
          }}
        />
      )}
      {deleting && (
        <ConfirmDialog
          title={t('deleteItem', { name: deleting.name })}
          message={t('confirmDeleteItem', { name: deleting.name })}
          confirmLabel={t('delete')}
          onConfirm={() => { const entry = deleting; setDeleting(null); void removeEntry(entry) }}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  )
}