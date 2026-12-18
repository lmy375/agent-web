import { useState } from 'react'
import { asDisplayError, type DisplayError, type TranslationKey } from '@/i18n/core'

/** Owns the busy flag and localized error a component shows while one async
 *  command runs, so the component keeps only what the command does. */
export function useAction(fallback: TranslationKey) {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<DisplayError | null>(null)

  async function run(action: () => Promise<void>): Promise<void> {
    setBusy(true)
    setProblem(null)
    try {
      await action()
    } catch (error) {
      setProblem(asDisplayError(error, fallback))
    } finally {
      setBusy(false)
    }
  }

  return { busy, problem, setProblem, run }
}