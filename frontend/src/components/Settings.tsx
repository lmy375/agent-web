import { LOCALE_OPTIONS } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowLeft, CircleHelp, Download, LogOut, RefreshCw } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { api } from '@/lib/api'
import { useWorkspace } from '@/store/workspace'
import { usePanel } from '@/store/panel'
import type { AgentDescriptor, ModelOption, SystemPromptMode, WorkspaceSettings } from '@/lib/protocol'
import { AgentMark } from './AgentMark'
import { SystemMonitor } from './SystemMonitor'
import { PanelToggle } from './PanelToggle'
import { Button } from './ui/button'
import { Input, Picker, Textarea } from './ui/field'
import { Tooltip } from './ui/tooltip'
import { cn } from '@/lib/utils'
import { useAction } from '@/lib/useAction'

/** The same cap the server holds, so the count runs out here rather than in a
 *  rejected save. Both count bytes: a prompt reaches two of the harnesses as a
 *  command-line argument, which is what the limit is really about. */
const maxSystemPromptBytes = 16 << 10

/** The page has its own address, so a reload can land on it before the
 *  workspace has loaded. The draft waits for the server's answer rather than
 *  starting from defaults, which would show an empty prompt over a workspace
 *  that has one. */
export function Settings({ sidebarOpen }: { sidebarOpen: boolean }) {
  const settings = useWorkspace((s) => s.settings)
  if (!settings) return <div className="flex-1" />
  return <SettingsPage settings={settings} sidebarOpen={sidebarOpen} />
}

/** What is true of the whole workspace rather than of one thread: the language
 *  it speaks, the system prompt its threads are created with, and what this
 *  machine can run. The prompt is a draft until it is saved, so the language
 *  beside it waits for the same button rather than applying under the typing. */
function SettingsPage({ settings, sidebarOpen }: { settings: WorkspaceSettings; sidebarOpen: boolean }) {
  const { t, locale, formatError } = useI18n()
  const { agents, auth, saveSettings, signOut, refreshAgents } = useWorkspace()
  const runInTerminal = usePanel((s) => s.runInTerminal)
  const navigate = useNavigate()
  /** Where the page was opened from, so leaving it returns the thread that was
   *  on screen rather than the start page. */
  const from = (useLocation().state as { from?: string } | null)?.from ?? '/'
  const [draft, setDraft] = useState<WorkspaceSettings>(settings)
  const { busy, problem, run } = useAction('error.settings_invalid')
  const [models, setModels] = useState<ModelOption[] | null>(null)
  const {
    busy: fetchingModels, problem: modelProblem, setProblem: setModelProblem, run: runFetchModels,
  } = useAction('error.model_fetch_failed')

  const size = new TextEncoder().encode(draft.system_prompt.text).length
  const tooLong = size > maxSystemPromptBytes
  const modelOptions = (models ?? []).map((model) => ({
    value: model.id,
    label: model.label || model.id,
    description: model.description,
  }))
  if (draft.model.model && !modelOptions.some((option) => option.value === draft.model.model)) {
    modelOptions.unshift({ value: draft.model.model, label: draft.model.model, description: null })
  }

  useEffect(() => { void refreshAgents() }, [refreshAgents])

  async function save() {
    await run(async () => {
      await saveSettings({ ...draft, locale: draft.locale || locale })
      // The descriptor lists changed with the model endpoint, and the next
      // screen reads them from the store rather than asking again.
      await refreshAgents()
      navigate(from)
    })
  }

  async function fetchModels() {
    await runFetchModels(async () => {
      setModels(await api.fetchModels({ base_url: draft.model.base_url.trim(), api_key: draft.model.api_key.trim() }))
    })
  }

  return (
    <main className="flex min-w-0 flex-1 flex-col bg-surface">
      <header className={cn('flex h-14 shrink-0 items-center gap-3 px-5 md:px-7', !sidebarOpen && 'md:pl-16')}>
        <Link to={from} className="-ml-1 px-1 text-ink-faint hover:text-ink md:hidden" aria-label={t('backToThreads')}>
          <ArrowLeft size={19} />
        </Link>
        <h1 className="text-[16px] font-semibold tracking-tight">{t('settings')}</h1>
        <div className="flex-1" />
        {problem && <span className="min-w-0 truncate text-xs text-failed">{formatError(problem)}</span>}
        <Button variant="quiet" onClick={() => navigate(from)}>{t('cancel')}</Button>
        <Button variant="solid" disabled={busy || tooLong} onClick={() => void save()}>{t('save')}</Button>
        <SystemMonitor />
        <PanelToggle />
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto px-5 pb-24 pt-2 md:px-7">
        <div className="mx-auto flex w-full max-w-3xl flex-col gap-4">
          <Row title={t('language')}>
            <Picker
              variant="field"
              className="max-w-56"
              title={t('language')}
              value={draft.locale || locale}
              options={LOCALE_OPTIONS}
              onChange={(next) => setDraft((d) => ({ ...d, locale: next === 'zh' ? 'zh' : 'en' }))}
            />
          </Row>

          <Row title={t('deletedDirectories')}>
            <div className="flex items-center justify-between gap-4">
              <span className="flex items-center gap-1.5 text-[13px] font-medium text-ink">
                {t('showDeletedDirectories')}
                <HelpTip>
                  <span className="mb-1.5 block font-medium text-ink">{t('howItWorks')}</span>
                  <p className="text-ink-soft">{t('showDeletedDirectoriesHint')}</p>
                </HelpTip>
              </span>
              <Toggle
                checked={draft.show_deleted_directories}
                label={t('showDeletedDirectories')}
                onChange={() => setDraft((d) => ({ ...d, show_deleted_directories: !d.show_deleted_directories }))}
              />
            </div>
          </Row>

          <Row
            title={t('systemPrompt')}
            help={
              <HelpTip placement="bottom">
                <span className="mb-1.5 block font-medium text-ink">{t('howItWorks')}</span>
                <ul className="grid gap-1 text-ink-soft">
                  <li>{t('systemPromptNoteShared')}</li>
                  <li>{t('systemPromptNoteReplace')}</li>
                  <li>{t('systemPromptNoteNew')}</li>
                  <li>{t('systemPromptNoteScope')}</li>
                </ul>
              </HelpTip>
            }
          >
            <Textarea
              id="system-prompt"
              aria-label={t('systemPrompt')}
              rows={10}
              value={draft.system_prompt.text}
              placeholder={t('systemPromptPlaceholder')}
              onChange={(e) => setDraft((d) => ({ ...d, system_prompt: { ...d.system_prompt, text: e.target.value } }))}
              className="min-h-40 resize-y leading-relaxed"
            />
            <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className="text-xs text-ink-soft">{t('systemPromptMode')}</span>
              <Picker
                variant="chip"
                title={t('systemPromptMode')}
                value={draft.system_prompt.mode}
                options={[
                  { value: 'append', label: t('systemPromptAppend') },
                  { value: 'replace', label: t('systemPromptReplace') },
                ]}
                onChange={(next) =>
                  setDraft((d) => ({ ...d, system_prompt: { ...d.system_prompt, mode: next as SystemPromptMode } }))}
              />
              <span className="flex-1" />
              <span className={cn('text-xs tabular-nums text-ink-faint', tooLong && 'text-failed')}>
                {t('systemPromptSize', { count: size, limit: maxSystemPromptBytes })}
              </span>
            </div>
          </Row>

          <Row title={t('modelConfig')}>
            <div className="flex items-center justify-between gap-4">
              <span className="flex items-center gap-1.5 text-[13px] font-medium text-ink">
                {t('useCustomModel')}
                <HelpTip>
                  <span className="mb-1.5 block font-medium text-ink">{t('howItWorks')}</span>
                  <p className="text-ink-soft">{t('modelConfigNote')}</p>
                </HelpTip>
              </span>
              <Toggle
                checked={draft.model.enabled}
                label={t('useCustomModel')}
                onChange={() => setDraft((d) => ({ ...d, model: { ...d.model, enabled: !d.model.enabled } }))}
              />
            </div>

            {draft.model.enabled && (
              <div className="mt-4 grid gap-3">
                <label className="block">
                  <span className="mb-1.5 block text-xs text-ink-soft">{t('modelBaseURL')}</span>
                  <Input
                    aria-label={t('modelBaseURL')}
                    value={draft.model.base_url}
                    placeholder="https://api.openai.com/v1"
                    spellCheck={false}
                    autoComplete="off"
                    onChange={(e) => {
                      const base_url = e.target.value
                      setDraft((d) => ({ ...d, model: { ...d.model, base_url } }))
                      setModels(null)
                      setModelProblem(null)
                    }}
                  />
                </label>
                <label className="block">
                  <span className="mb-1.5 block text-xs text-ink-soft">{t('modelAPIKey')}</span>
                  <Input
                    type="password"
                    aria-label={t('modelAPIKey')}
                    value={draft.model.api_key}
                    placeholder={t('modelAPIKeyPlaceholder')}
                    autoComplete="off"
                    onChange={(e) => setDraft((d) => ({ ...d, model: { ...d.model, api_key: e.target.value } }))}
                  />
                </label>
                <div>
                  <div className="mb-1.5 flex items-center justify-between gap-2">
                    <span className="text-xs text-ink-soft">{t('modelName')}</span>
                    <Button
                      size="sm"
                      variant="quiet"
                      disabled={!draft.model.base_url.trim() || fetchingModels}
                      onClick={() => void fetchModels()}
                    >
                      <RefreshCw size={13} strokeWidth={1.6} className={cn(fetchingModels && 'animate-spin')} />
                      {fetchingModels ? t('fetchingModels') : t('fetchModels')}
                    </Button>
                  </div>
                  <Picker
                    variant="field"
                    title={t('modelName')}
                    value={draft.model.model}
                    options={modelOptions}
                    onChange={(next) => setDraft((d) => ({ ...d, model: { ...d.model, model: next } }))}
                  />
                  {!draft.model.model && (
                    <span className="mt-1.5 block text-xs text-ink-faint">{t('modelPickHint')}</span>
                  )}
                  {modelProblem && <div className="mt-2 text-xs text-failed">{formatError(modelProblem)}</div>}
                  {models && !models.length && !modelProblem && (
                    <div className="mt-2 text-xs text-ink-soft">{t('noModelsFound')}</div>
                  )}
                </div>
              </div>
            )}
          </Row>

          <Row title={t('agentsOnThisMachine')}>
            <div className="mb-2 flex justify-end">
              <Button size="sm" variant="quiet" onClick={() => void refreshAgents()}>
                <RefreshCw size={13} strokeWidth={1.6} />
                {t('refreshAgents')}
              </Button>
            </div>
            <div className="grid gap-2">
              {agents.map((agent) => (
                <div
                  key={agent.kind}
                  className="flex items-center gap-3 rounded-2xl border border-rule/70 bg-paper px-3.5 py-3"
                >
                  <span className={cn('flex min-w-0 flex-1 items-center gap-2.5', agent.runtime.unavailable_reason && 'opacity-55')}>
                    <AgentMark kind={agent.kind} label={agent.label} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13px] font-medium">{agent.label}</span>
                      <span className="block truncate text-xs text-ink-soft">{agent.runtime.unavailable_reason ?? t('ready')}</span>
                    </span>
                    <span className="shrink-0 rounded-full bg-surface px-2.5 py-1 text-xs text-ink-soft">
                      {t(promptBehaviour(agent, draft.system_prompt.mode))}
                    </span>
                  </span>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={!agent.install_command}
                    title={agent.install_command ? `${t('installAgent', { agent: agent.label })} · ${agent.install_command}` : undefined}
                    onClick={() => runInTerminal(agent.install_command)}
                  >
                    <Download size={13} strokeWidth={1.6} />
                    {t('install')}
                  </Button>
                </div>
              ))}
              {!agents.length && <div className="text-xs text-ink-soft">{t('noAgents')}</div>}
            </div>
          </Row>

          {auth?.password_required && (
            <Row title={t('account')}>
              <Button onClick={() => void signOut()}><LogOut size={15} strokeWidth={1.5} />{t('signOut')}</Button>
            </Row>
          )}
        </div>
      </div>
    </main>
  )
}

function Toggle({ checked, label, onChange }: { checked: boolean; label: string; onChange: () => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      onClick={onChange}
      className={cn(
        'relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors',
        checked ? 'bg-running' : 'bg-rule',
      )}
    >
      <span
        aria-hidden
        className={cn(
          'inline-block size-[18px] rounded-full bg-white shadow-[0_1px_3px_rgba(0,0,0,0.24)] transition-transform',
          checked ? 'translate-x-[23px]' : 'translate-x-[3px]',
        )}
      />
    </button>
  )
}

/** One setting to a row: what it is on the left, what you set it with on the
 *  right. The two columns stack once the pane is too narrow to hold both. */
function Row({ title, help, children }: { title: string; help?: ReactNode; children: ReactNode }) {
  return (
    <section className="grid gap-4 rounded-[22px] border border-rule/70 bg-surface p-6 md:grid-cols-[11rem_1fr] md:gap-8">
      <div className="flex items-center gap-1 md:self-start">
        <h2 className="text-[14px] font-semibold tracking-tight">{title}</h2>
        {help}
      </div>
      <div className="min-w-0">{children}</div>
    </section>
  )
}

/** A small question mark whose explanation appears on hover. */
function HelpTip({ children, placement = 'top' }: { children: ReactNode; placement?: 'top' | 'bottom' }) {
  const { t } = useI18n()
  return (
    <span className="group relative inline-flex shrink-0 items-center">
      <button
        type="button"
        aria-label={t('howItWorks')}
        className="flex size-5 items-center justify-center rounded-full text-ink-faint transition-colors hover:text-ink focus-visible:text-ink"
      >
        <CircleHelp size={14} strokeWidth={1.7} />
      </button>
      <Tooltip
        placement={placement}
        className="w-72 max-w-[calc(100vw-3rem)] font-normal leading-relaxed tracking-normal"
      >
        {children}
      </Tooltip>
    </span>
  )
}

/** What the workspace prompt does at one agent, which is the descriptor's
 *  answer and never a guess from the kind: an agent that cannot stand its own
 *  instructions down appends whatever the chosen mode says. */
function promptBehaviour(agent: AgentDescriptor, mode: SystemPromptMode) {
  const support = agent.capabilities.system_prompt_support
  if (!support) return 'systemPromptDoesNothing'
  if (mode === 'replace' && support === 'replace') return 'systemPromptDoesReplace'
  return 'systemPromptDoesAppend'
}
