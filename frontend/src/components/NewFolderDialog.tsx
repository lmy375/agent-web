import { asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { useEffect, useState } from 'react'
import { api } from '@/lib/api'
import { Button } from './ui/button'
import { Input } from './ui/field'

function joinPath(dir: string, name: string): string {
  return dir.endsWith('/') ? dir + name : `${dir}/${name}`
}

/** Asks for a folder name under `dir` and creates it there. */
export function NewFolderDialog({ dir, onClose, onCreated }: { dir: string; onClose: () => void; onCreated: (dir: string) => void }) {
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