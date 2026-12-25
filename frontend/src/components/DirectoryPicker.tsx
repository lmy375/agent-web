import type { DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ChevronDown, FolderOpen } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { api } from '@/lib/api'
import type { DirListing } from '@/lib/protocol'
import { cn, homeRelative, shortenPath } from '@/lib/utils'
import { Button } from './ui/button'
import { Input } from './ui/field'
import { PathText } from './PathText'

/** Browse the machine this server runs on, and pick where a thread will work.
 *  The list is a popover rather than a standing panel: the path is usually
 *  typed or already right, and browsing for it is the exception. */
export function DirectoryPicker({
  value, home, onChange,
}: {
  value: string
  home: string | null
  onChange: (path: string) => void
}) {
  const { t, formatError } = useI18n()
  const [listing, setListing] = useState<DirListing | null>(null)
  const [typed, setTyped] = useState(value)
  const [syncedValue, setSyncedValue] = useState(value)
  const [problem, setProblem] = useState<DisplayError | null>(null)
  const [browsing, setBrowsing] = useState(false)
  const root = useRef<HTMLDivElement>(null)

  // A path chosen elsewhere, such as from the popover, replaces the draft.
  if (syncedValue !== value) {
    setSyncedValue(value)
    setTyped(value)
  }

  // Listed even while the popover is shut, because a typed path that cannot be
  // read should say so before the thread is started.
  useEffect(() => {
    let live = true
    api
      .dirs(value)
      .then((result) => live && (setListing(result), setProblem(null)))
      .catch((error: Error) => live && setProblem(error))
    return () => {
      live = false
    }
  }, [value])

  // Escape and clicks elsewhere close the list; neither may reach the dialog
  // this picker sits in and close that instead.
  useEffect(() => {
    if (!browsing) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.stopPropagation()
      setBrowsing(false)
    }
    const onPointer = (event: MouseEvent) => {
      if (!root.current?.contains(event.target as Node)) setBrowsing(false)
    }
    document.addEventListener('keydown', onKey, true)
    document.addEventListener('mousedown', onPointer, true)
    return () => {
      document.removeEventListener('keydown', onKey, true)
      document.removeEventListener('mousedown', onPointer, true)
    }
  }, [browsing])

  return (
    <div ref={root} className="relative inline-flex min-w-0 max-w-full">
      <button
        type="button"
        aria-label={t('workingDirectory')}
        title={value}
        aria-expanded={browsing}
        onClick={() => setBrowsing((open) => !open)}
        className="flex min-w-0 max-w-full items-center gap-1.5 rounded-full bg-running/[0.08] px-2.5 py-1.5 text-xs text-running transition-colors hover:bg-running/[0.13]"
      >
        <FolderOpen size={13} strokeWidth={1.8} className="shrink-0" aria-hidden="true" />
        <span className="min-w-0 truncate font-mono">{shortenPath(homeRelative(value, home) || '—', 40)}</span>
        <ChevronDown size={13} strokeWidth={1.8} className={cn('shrink-0 transition-transform', browsing && 'rotate-180')} aria-hidden="true" />
      </button>

      {browsing && (
        <div className="absolute bottom-full left-0 z-20 mb-2 w-[min(24rem,calc(100vw-2rem))] rounded-2xl border border-rule bg-surface p-2 shadow-[0_16px_48px_-16px_rgba(0,0,0,0.26)]">
          <Input
            autoFocus
            aria-label={t('workingDirectory')}
            value={typed}
            spellCheck={false}
            onChange={(e) => setTyped(e.target.value)}
            onBlur={() => typed !== value && onChange(typed)}
            onKeyDown={(e) => e.key === 'Enter' && onChange(typed)}
            className="h-8 font-mono text-xs"
          />
          <PathText path={homeRelative(value, home)} title={value} className="mt-1.5 block truncate px-1 font-mono text-[11px] text-ink-faint" />
          {problem && <div className="mt-1 px-1 text-xs text-failed">{formatError(problem)}</div>}
          <div className="mt-2 max-h-[min(14rem,35vh)] overflow-y-auto border-t border-rule/70 pt-1">
            {listing && listing.parent !== listing.path && (
              <Row label=".." onClick={() => onChange(listing.parent)} />
            )}
            {listing?.dirs.map((dir) => <Row key={dir.path} label={dir.name} onClick={() => onChange(dir.path)} />)}
            {listing && !listing.dirs.length && (
              <div className="px-3 py-2 text-xs text-ink-faint">{t('noSubdirectories')}</div>
            )}
          </div>
          <div className="mt-1 flex justify-end border-t border-rule/70 px-1 pt-2">
            <Button size="sm" variant="solid" onClick={() => setBrowsing(false)}>{t('useThisDirectory')}</Button>
          </div>
        </div>
      )}
    </div>
  )
}

function Row({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="block w-full truncate rounded-lg px-2.5 py-1.5 text-left font-mono text-xs transition-colors hover:bg-sunken">
      {label}
    </button>
  )
}