import { usePanel } from '@/store/panel'
import { useI18n } from '@/i18n'
import { PanelRightOpen } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Button } from './ui/button'

/** The way back to the files, terminal and browser panel once it has been closed. */
export function PanelToggle({ className }: { className?: string }) {
  const { t } = useI18n()
  const { open, toggle } = usePanel()
  if (open) return null
  return (
    <Button
      size="icon"
      variant="quiet"
      onClick={toggle}
      aria-label={t('openPanel')}
      title={t('openPanel')}
      className={cn('shrink-0', className)}
    >
      <PanelRightOpen size={18} strokeWidth={1.5} />
    </Button>
  )
}