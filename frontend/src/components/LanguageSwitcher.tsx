import { Languages } from 'lucide-react'
import { useI18n } from '@/i18n'
import { LOCALE_OPTIONS } from '@/i18n/core'
import { Picker } from './ui/field'
import { cn } from '@/lib/utils'

export function LanguageSwitcher({ className }: { className?: string }) {
  const { locale, setLocale, t } = useI18n()
  return (
    <div className={cn('inline-flex items-center gap-1 text-ink-soft', className)}>
      <Languages size={15} aria-hidden="true" />
      <Picker
        title={t('language')}
        value={locale}
        options={LOCALE_OPTIONS}
        onChange={(next) => setLocale(next === 'zh' ? 'zh' : 'en')}
      />
    </div>
  )
}
