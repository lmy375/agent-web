import { asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import {
  ArrowLeft, ArrowUp, ChevronRight, Download, File as FileIcon, Folder, FolderOpen, FolderPlus, Globe, Home,
  LoaderCircle, RefreshCw, Trash2, Upload, X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { ChangeEvent, ReactNode } from 'react'
import { api } from '@/lib/api'
import type { FileEntry } from '@/lib/protocol'
import { baseName, cn } from '@/lib/utils'
import { usePanel } from '@/store/panel'
import { useWorkspace } from '@/store/workspace'
import { ConfirmDialog } from './ConfirmDialog'
import { Button } from './ui/button'
import { Input } from './ui/field'

interface Editing {
  path: string
  content: string
  saved: string
  saving: boolean
}

function joinPath(dir: string, name: string): string {
  return dir.endsWith('/') ? dir + name : `${dir}/${name}`
}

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
  const [editing, setEditing] = useState<Editing | null>(null)
  const [opening, setOpening] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<FileEntry | null>(null)
  const [newFolderIn, setNewFolderIn] = useState<string | null>(null)
  const [discarding, setDiscarding] = useState(false)
  const [uploadingTo, setUploadingTo] = useState<string | null>(null)
  const uploadInput = useRef<HTMLInputElement>(null)
  const uploadTarget = useRef(root)

  const load = useCallback(async (dir: string): Promise<string | null> => {
    setLoadingDirs((prev) => new Set(prev).add(dir))
    try {
      const listing = await api.files.list(dir)
      setTrees((prev) => ({ ...prev, [listing.path]: listing.entries }))
      return listing.path
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
      return null
    } finally {
      setLoadingDirs((prev) => {
        const next = new Set(prev)
        next.delete(dir)
        return next
      })
    }
  }, [])

  useEffect(() => {
    void load(root)
  }, [root, load])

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

  const dirty = editing !== null && editing.content !== editing.saved
  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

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

  async function openFile(entry: FileEntry) {
    setError(null)
    setOpening(entry.path)
    try {
      const file = await api.files.read(entry.path)
      setEditing({ path: file.path, content: file.content, saved: file.content, saving: false })
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
    } finally {
      setOpening(null)
    }
  }

  async function saveFile() {
    if (!editing || editing.saving) return
    const { path, content } = editing
    setError(null)
    setEditing((current) => (current ? { ...current, saving: true } : current))
    try {
      const saved = await api.files.save(path, content)
      setEditing((current) =>
        current && current.path === saved.path
          ? { ...current, saved: saved.content, saving: false }
          : current,
      )
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
      setEditing((current) => (current ? { ...current, saving: false } : current))
    }
  }

  function requestCloseEditor() {
    if (dirty) setDiscarding(true)
    else setEditing(null)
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
      if (editing && (editing.path === entry.path || editing.path.startsWith(entry.path + '/'))) setEditing(null)
      await load(parentPath(entry.path))
    } catch (problem) {
      setError(asDisplayError(problem, 'error.file_invalid'))
    }
  }

  const banner = error && (
    <div className="mx-3 mt-2 flex items-start gap-2 rounded-md border border-failed/30 bg-failed/[0.06] px-2.5 py-1.5 text-xs text-failed">
      <span className="min-w-0 flex-1 break-words">{formatError(error)}</span>
      <button type="button" onClick={() => setError(null)} aria-label={t('dismiss')} className="shrink-0 opacity-70 hover:opacity-100">
        <X size={13} />
      </button>
    </div>
  )

  if (editing) {
    return (
      <div className="flex h-full min-h-0 flex-col">
        <div className="flex h-10 shrink-0 items-center gap-1 border-b border-rule/70 px-2">
          <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('backToFiles')} title={t('backToFiles')} onClick={requestCloseEditor}>
            <ArrowLeft size={15} />
          </Button>
          <span className="min-w-0 flex-1 truncate px-1 font-mono text-[11px] text-ink-soft" title={editing.path}>
            {baseName(editing.path)}
          </span>
          {dirty && <span className="shrink-0 text-[11px] text-waiting">{t('unsaved')}</span>}
          <Button size="sm" variant="solid" disabled={!dirty || editing.saving} onClick={() => void saveFile()}>
            {editing.saving && <LoaderCircle size={12} className="animate-spin" />}{t('save')}
          </Button>
        </div>
        {banner}
        <textarea
          aria-label={t('fileContent')}
          value={editing.content}
          spellCheck={false}
          wrap="off"
          onChange={(event) => {
            const content = event.target.value
            setEditing((current) => (current ? { ...current, content } : current))
          }}
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's') {
              event.preventDefault()
              if (dirty) void saveFile()
            }
          }}
          className="min-h-0 flex-1 resize-none overflow-auto bg-surface p-3 font-mono text-xs leading-relaxed text-ink focus-visible:outline-none"
        />
        {discarding && (
          <ConfirmDialog
            title={t('discardChanges')}
            message={t('discardChangesMessage', { name: baseName(editing.path) })}
            confirmLabel={t('discard')}
            onConfirm={() => { setDiscarding(false); setEditing(null) }}
            onClose={() => setDiscarding(false)}
          />
        )}
      </div>
    )
  }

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
              onClick={() => void openFile(entry)}
              title={entry.path}
              className="flex min-w-0 flex-1 items-center gap-1.5 pl-[19px] text-left"
            >
              <FileIcon size={14} className="shrink-0 text-ink-faint" />
              <span className="truncate">{entry.name}</span>
              {opening === entry.path && <LoaderCircle size={11} className="shrink-0 animate-spin text-ink-faint" />}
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

function NewFolderDialog({ dir, onClose, onCreated }: { dir: string; onClose: () => void; onCreated: (dir: string) => void }) {
  const { t, formatError } = useI18n()
  const [name, setName] = useState('')
  const [problem, setProblem] = useState<DisplayError | null>(null)
  const [busy, setBusy] = useState(false)
  const trimmed = name.trim()
  const valid = trimmed !== '' && trimmed !== '.' && trimmed !== '..' && !/[/\\]/.test(trimmed)

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])

  async function create() {
    if (!valid || busy) return
    setBusy(true)
    setProblem(null)
    try {
      await api.files.mkdir(joinPath(dir, trimmed))
      onCreated(dir)
    } catch (error) {
      setProblem(asDisplayError(error, 'error.file_invalid'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="fixed inset-0 z-30 flex items-start justify-center bg-ink/25 p-6 pt-[16vh]" onClick={onClose}>
      <div
        role="dialog" aria-modal="true" aria-label={t('newFolder')}
        className="w-full max-w-sm rounded-2xl border border-rule bg-paper p-5 shadow-lg"
        onClick={(event) => event.stopPropagation()}
      >
        <h2 className="text-[0.9375rem] font-medium">{t('newFolder')}</h2>
        <p className="mt-1 truncate font-mono text-[11px] text-ink-faint" title={dir}>{dir}</p>
        <Input
          autoFocus
          aria-label={t('newFolderName')}
          placeholder={t('newFolderPlaceholder')}
          value={name}
          spellCheck={false}
          onChange={(event) => setName(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') void create()
          }}
          className="mt-3"
        />
        {problem && <p className="mt-2 break-words text-xs text-failed">{formatError(problem)}</p>}
        <div className="mt-5 flex justify-end gap-2">
          <Button variant="quiet" onClick={onClose}>{t('cancel')}</Button>
          <Button variant="solid" disabled={!valid || busy} onClick={() => void create()}>{t('create')}</Button>
        </div>
      </div>
    </div>
  )
}