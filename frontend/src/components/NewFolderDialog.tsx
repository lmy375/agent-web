import { useI18n } from '@/i18n'
import { useState } from 'react'
import { api } from '@/lib/api'
import { useAction } from '@/lib/useAction'
import { useEscape } from '@/lib/useEscape'
import { Button } from './ui/button'
import { Input } from './ui/field'
import { PathText } from './PathText'

function joinPath(dir: string, name: string): string {
  return dir.endsWith('/') ? dir + name : `${dir}/${name}`
}

/** Asks for a folder name under `dir` and creates it there. */
export function NewFolderDialog({ dir, onClose, onCreated }: { dir: string; onClose: () => void; onCreated: (dir: string) => void }) {
  const { t, formatError } = useI18n()
  const [name, setName] = useState('')
  const { busy, problem, run } = useAction('error.file_invalid')
  const trimmed = name.trim()
  const valid = trimmed !== '' && trimmed !== '.' && trimmed !== '..' && !/[/\\]/.test(trimmed)

  useEscape(onClose)

  async function create() {
    if (!valid || busy) return
    await run(async () => {
      await api.files.mkdir(joinPath(dir, trimmed))
      onCreated(dir)
    })
  }

  return (
    <div className="fixed inset-0 z-30 flex items-start justify-center bg-ink/20 p-6 pt-[16vh] backdrop-blur-[2px]" onClick={onClose}>
      <div
        role="dialog" aria-modal="true" aria-label={t('newFolder')}
        className="w-full max-w-sm rounded-[22px] border border-rule bg-surface p-6 shadow-[0_24px_70px_-20px_rgba(0,0,0,0.3)]"
        onClick={(event) => event.stopPropagation()}
      >
        <h2 className="text-[16px] font-semibold tracking-tight">{t('newFolder')}</h2>
        <PathText path={dir} className="mt-1 block truncate font-mono text-[11px] text-ink-faint" />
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
        <div className="mt-6 flex justify-end gap-2">
          <Button variant="quiet" onClick={onClose}>{t('cancel')}</Button>
          <Button variant="solid" disabled={!valid || busy} onClick={() => void create()}>{t('create')}</Button>
        </div>
      </div>
    </div>
  )
}