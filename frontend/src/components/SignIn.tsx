import { Code2 } from 'lucide-react'
import { LanguageSwitcher } from './LanguageSwitcher'
import type { DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { useState } from 'react'
import { useWorkspace } from '@/store/workspace'
import { Button } from './ui/button'
import { Input } from './ui/field'

export function SignIn() {
  const { t, formatError } = useI18n()
  const signIn = useWorkspace((s) => s.signIn)
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState<DisplayError | null>(null)
  const [busy, setBusy] = useState(false)

  async function submit(event: React.FormEvent) {
    event.preventDefault()
    setBusy(true)
    setProblem(await signIn(password))
    setBusy(false)
  }

  return (
    <div className="relative flex h-full items-center justify-center bg-surface px-6">
      <LanguageSwitcher className="absolute right-4 top-4" />
      <form onSubmit={submit} className="w-full max-w-sm rounded-[24px] border border-rule/80 bg-surface p-7 shadow-[0_16px_50px_-24px_rgba(0,0,0,0.22)]">
        <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-full bg-running/[0.09] ring-8 ring-running/[0.04]">
          <Code2 size={22} strokeWidth={1.7} className="text-running" />
        </div>
        <h1 className="text-[18px] font-semibold tracking-tight">agent-web</h1>
        <p className="mt-1.5 text-[13px] leading-relaxed text-ink-soft">{t('signInHint')}</p>
        <Input
          autoFocus
          type="password"
          aria-label={t('password')}
          value={password}
          placeholder={t('password')}
          onChange={(e) => setPassword(e.target.value)}
          className="mt-4 h-10"
        />
        {problem && <div className="mt-1.5 text-xs text-failed">{formatError(problem)}</div>}
        <Button type="submit" variant="solid" disabled={busy || !password} className="mt-3 h-10 w-full text-[14px]">{t('signIn')}</Button>
      </form>
    </div>
  )
}