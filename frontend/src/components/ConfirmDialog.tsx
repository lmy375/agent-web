import { useId } from 'react'
import { useI18n } from '@/i18n'
import { useEscape } from '@/lib/useEscape'
import { Button } from './ui/button'

/** The one question worth stopping for, asked in this page's own voice rather
 *  than the browser's: `confirm()` is modal to the whole tab, unstyled, and
 *  says the origin's name back to the owner. */
export function ConfirmDialog({ title, message, confirmLabel, onConfirm, onClose }: {
  title: string
  message: string
  confirmLabel: string
  onConfirm: () => void
  onClose: () => void
}) {
  const { t } = useI18n()
  const titleID = useId()

  useEscape(onClose)

  return (
    <div className="fixed inset-0 z-30 flex items-start justify-center bg-ink/20 p-6 pt-[16vh] backdrop-blur-[2px]" onClick={onClose}>
      <div
        role="dialog" aria-modal="true" aria-labelledby={titleID}
        className="w-full max-w-sm rounded-[22px] border border-rule bg-surface p-6 shadow-[0_24px_70px_-20px_rgba(0,0,0,0.3)]"
        onClick={(event) => event.stopPropagation()}
      >
        <h2 id={titleID} className="text-[16px] font-semibold tracking-tight">{title}</h2>
        <p className="mt-2 text-[13px] leading-relaxed text-ink-soft">{message}</p>
        <div className="mt-6 flex justify-end gap-2">
          <Button variant="quiet" onClick={onClose}>{t('cancel')}</Button>
          <Button autoFocus variant="danger" onClick={() => { onClose(); onConfirm() }}>{confirmLabel}</Button>
        </div>
      </div>
    </div>
  )
}
