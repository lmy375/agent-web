import { asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowLeft, LoaderCircle, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '@/lib/api'
import { baseName } from '@/lib/utils'
import { ConfirmDialog } from './ConfirmDialog'
import { Button } from './ui/button'

/** Full-pane text editor for one workspace file, guarding unsaved changes. */
export function FileEditor({ path, onClose }: { path: string; onClose: () => void }) {
  const { t, formatError } = useI18n()
  const [content, setContent] = useState<string | null>(null)
  const [saved, setSaved] = useState('')
  const [saving, setSaving] = useState(false)
  const [problem, setProblem] = useState<DisplayError | null>(null)
  const [discarding, setDiscarding] = useState(false)
  const dirty = content !== null && content !== saved

  useEffect(() => {
    let live = true
    api.files
      .read(path)
      .then((file) => {
        if (!live) return
        setContent(file.content)
        setSaved(file.content)
      })
      .catch((error) => {
        if (live) setProblem(asDisplayError(error, 'error.file_invalid'))
      })
    return () => {
      live = false
    }
  }, [path])

  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  async function save() {
    if (content === null || saving) return
    setProblem(null)
    setSaving(true)
    try {
      const file = await api.files.save(path, content)
      setSaved(file.content)
    } catch (error) {
      setProblem(asDisplayError(error, 'error.file_invalid'))
    } finally {
      setSaving(false)
    }
  }

  function requestClose() {
    if (dirty) setDiscarding(true)
    else onClose()
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-10 shrink-0 items-center gap-1 border-b border-rule/70 px-2">
        <Button size="iconSm" variant="quiet" className="hover:bg-rule/70" aria-label={t('backToFiles')} title={t('backToFiles')} onClick={requestClose}>
          <ArrowLeft size={15} />
        </Button>
        <span className="min-w-0 flex-1 truncate px-1 font-mono text-[11px] text-ink-soft" title={path}>
          {baseName(path)}
        </span>
        {dirty && <span className="shrink-0 text-[11px] text-waiting">{t('unsaved')}</span>}
        <Button size="sm" variant="solid" disabled={!dirty || saving} onClick={() => void save()}>
          {saving && <LoaderCircle size={12} className="animate-spin" />}{t('save')}
        </Button>
      </div>
      {problem && (
        <div className="mx-3 mt-2 flex items-start gap-2 rounded-md border border-failed/30 bg-failed/[0.06] px-2.5 py-1.5 text-xs text-failed">
          <span className="min-w-0 flex-1 break-words">{formatError(problem)}</span>
          <button type="button" onClick={() => setProblem(null)} aria-label={t('dismiss')} className="shrink-0 opacity-70 hover:opacity-100">
            <X size={13} />
          </button>
        </div>
      )}
      {content === null ? (
        !problem && <div className="px-3 py-2 text-xs text-ink-faint">{t('loading')}</div>
      ) : (
        <textarea
          aria-label={t('fileContent')}
          value={content}
          spellCheck={false}
          wrap="off"
          onChange={(event) => setContent(event.target.value)}
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's') {
              event.preventDefault()
              if (dirty) void save()
            }
          }}
          className="min-h-0 flex-1 resize-none overflow-auto bg-surface p-3 font-mono text-xs leading-relaxed text-ink focus-visible:outline-none"
        />
      )}
      {discarding && (
        <ConfirmDialog
          title={t('discardChanges')}
          message={t('discardChangesMessage', { name: baseName(path) })}
          confirmLabel={t('discard')}
          onConfirm={() => { setDiscarding(false); onClose() }}
          onClose={() => setDiscarding(false)}
        />
      )}
    </div>
  )
}