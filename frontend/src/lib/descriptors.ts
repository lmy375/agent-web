import type { TranslationKey } from '@/i18n/core'
import type { OptionGroup, ThreadOptions } from '@/lib/protocol'
import { displayGroup } from '@/lib/utils'

type Translate = (key: TranslationKey) => string

/** Picker choices for a harness's models, with the CLI's own default label
 *  shown in the workspace language. */
export function modelChoices(models: { id: string; label: string }[], t: Translate) {
  return models.map((model) => ({
    value: model.id,
    label: model.label === 'Default (recommended)' ? t('modelDefault') : model.label,
  }))
}

/** The value a knob shows: the thread's override, then the harness default. */
export function settingValue(overrides: Partial<ThreadOptions> | undefined, defaults: ThreadOptions | undefined, id: string): string {
  return overrides?.settings?.[id] ?? defaults?.settings?.[id] ?? ''
}

/** Knob groups with display-ready labels. */
export function displayGroups(groups: OptionGroup[]): OptionGroup[] {
  return groups.map(displayGroup)
}
