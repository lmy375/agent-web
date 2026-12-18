import type { DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { X } from 'lucide-react'

/** A dismissible inline error row shared by the file browser and editor. */
export function InlineError({ error, onDismiss }: { error: DisplayError; onDismiss: () => void }) {
  const { t, formatError } = useI18n()
  return (
    <div className="mx-3 mt-2 flex items-start gap-2 rounded-md border border-failed/30 bg-failed/[0.06] px-2.5 py-1.5 text-xs text-failed">
      <span className="min-w-0 flex-1 break-words">{formatError(error)}</span>
      <button type="button" onClick={onDismiss} aria-label={t('dismiss')} className="shrink-0 opacity-70 hover:opacity-100">
        <X size={13} />
      </button>
    </div>
  )
}