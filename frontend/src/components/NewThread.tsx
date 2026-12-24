import { LocalizedError, asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowLeft, ArrowUp, Code2, CornerDownLeft, Plus } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { useWorkspace } from '@/store/workspace'
import type { AgentKind, ImageBlock, ThreadOptions } from '@/lib/protocol'
import { imageFiles, toAttachment, toBlock, attachmentSrc, type Attachment } from '@/lib/images'
import { modelChoices, settingValue } from '@/lib/descriptors'
import { useAction } from '@/lib/useAction'
import { displayGroup } from '@/lib/utils'
import { AgentMark } from './AgentMark'
import { DirectoryPicker } from './DirectoryPicker'
import { PanelToggle } from './PanelToggle'
import { SystemMonitor } from './SystemMonitor'
import { Button } from './ui/button'
import { Picker } from './ui/field'

/** The new-conversation page. Agent and directory are chosen here, and the
 *  first prompt starts the thread without an intermediate blank transcript. */
export function NewThread() {
  const location = useLocation()
  const cwd = new URLSearchParams(location.search).get('cwd') ?? undefined
  return <NewThreadPage key={location.key} initialCwd={cwd} />
}

function NewThreadPage({ initialCwd }: { initialCwd?: string }) {
  const { t, formatError } = useI18n()
  const { agents, config, create } = useWorkspace()
  const navigate = useNavigate()
  const [chosen, setChosen] = useState<AgentKind | null>(null)
  const [picked, setPicked] = useState<string | null>(null)
  const [overrides, setOverrides] = useState<Partial<ThreadOptions>>({})
  const [text, setText] = useState('')
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [localProblem, setLocalProblem] = useState<DisplayError | null>(null)
  const { busy, problem: createProblem, run } = useAction('error.createThread')
  const fileInput = useRef<HTMLInputElement>(null)
  const input = useRef<HTMLTextAreaElement>(null)

  const ready = agents.filter((a) => !a.runtime.unavailable_reason)
  const kind = chosen && !agents.find((a) => a.kind === chosen)?.runtime.unavailable_reason
    ? chosen
    : ready[0]?.kind ?? null
  const cwd = picked ?? initialCwd ?? config?.root_dir ?? ''
  const descriptor = agents.find((a) => a.kind === kind)
  const defaults = descriptor?.runtime.defaults
  const model = overrides.model ?? defaults?.model ?? ''
  const groups = (descriptor?.runtime.groups ?? []).map(displayGroup)
  const modelOptions = modelChoices(descriptor?.runtime.models ?? [], t)
  // An agent that names no default model lets the harness decide, and that has
  // to stay reachable once something else has been chosen.
  if (modelOptions.length && !defaults?.model) modelOptions.unshift({ value: '', label: t('modelDefault') })

  const capabilities = descriptor?.capabilities
  const canAttach = (capabilities?.max_images_per_prompt ?? 0) > 0
  const problem = localProblem ?? createProblem
  const canSubmit = !!kind && !!cwd && !busy && (text.trim() !== '' || attachments.length > 0)
  const agentOptions = [...agents]
    .sort((a, b) => Number(!!a.runtime.unavailable_reason) - Number(!!b.runtime.unavailable_reason))
    .map((agent) => ({
      value: agent.kind,
      label: agent.label,
      description: agent.runtime.unavailable_reason ?? t('agentOptions', { models: agent.runtime.models.length, knobs: agent.runtime.groups.length }),
      disabled: !!agent.runtime.unavailable_reason,
      icon: <AgentMark kind={agent.kind} label={agent.label} className="h-4 w-4" />,
    }))

  // The textarea grows with the prompt and stops before it eats the page.
  useEffect(() => {
    const node = input.current
    if (!node) return
    node.style.height = 'auto'
    node.style.height = `${Math.min(node.scrollHeight, 320)}px`
  }, [text])

  function setKind(next: AgentKind) {
    setChosen(next)
    // A model id or a knob's value belongs to one agent, never to the next one.
    setOverrides({})
  }

  async function attach(list: File[]) {
    const room = (capabilities?.max_images_per_prompt ?? 0) - attachments.length
    if (room <= 0) return setLocalProblem(new LocalizedError('imageLimit', { agent: descriptor?.label ?? t('agent'), count: capabilities?.max_images_per_prompt ?? 0 }))
    for (const file of list.slice(0, room)) {
      try {
        const attachment = await toAttachment(file, t('pastedImage'))
        setAttachments((current) => [...current, attachment])
      } catch (error) {
        setLocalProblem(asDisplayError(error, 'error.imageRead'))
      }
    }
  }

  async function submit() {
    if (!kind || !cwd || busy) return
    const body = text.trim()
    if (!body && !attachments.length) return
    setLocalProblem(null)
    const images: ImageBlock[] = attachments.map(toBlock)
    await run(async () => {
      const settings = Object.fromEntries(
        groups.map((group) => [group.id, settingValue(overrides, defaults, group.id)]).filter(([, value]) => value),
      )
      const thread = await create(kind, cwd, {
        ...(model ? { model } : {}),
        ...(Object.keys(settings).length ? { settings } : {}),
      })
      navigate(`/t/${encodeURIComponent(thread.thread_id)}`, {
        state: { initialPrompt: { text: body, images } },
      })
    })
  }

  return (
    <main className="relative flex min-w-0 flex-1 flex-col bg-surface">
      <Link to="/" className="absolute left-4 top-4 z-10 inline-flex h-8 w-8 items-center justify-center rounded-full text-ink-faint transition-colors hover:bg-sunken hover:text-ink md:hidden" aria-label={t('backToThreads')}>
        <ArrowLeft size={19} />
      </Link>
      <div className="absolute right-4 top-4 z-10 flex items-center gap-2 md:right-5 md:top-5"><SystemMonitor /><PanelToggle /></div>

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        <div className="flex flex-1 flex-col items-center justify-center px-6 pb-10 pt-16 text-center md:px-10">
          <div className="mb-6 flex h-[72px] w-[72px] items-center justify-center rounded-full bg-running/[0.09] ring-8 ring-running/[0.04]">
            <Code2 size={30} strokeWidth={1.7} className="text-running" />
          </div>
          <p className="mb-2.5 text-xs font-medium uppercase tracking-[0.12em] text-ink-faint">{t('newThread')}</p>
          <h1 className="text-[30px] font-semibold leading-tight tracking-[-0.02em] text-ink md:text-[32px]">{t('startTitle')}</h1>
          {!ready.length && (
            <p className="mt-3 max-w-lg text-[14.5px] leading-7 text-ink-soft">{t('noAgentHint')}</p>
          )}
        </div>

        <div className="shrink-0 pb-3 md:pb-6">
          <div className="conversation-width px-4 md:px-10">
            {problem && (
              <div className="mb-2 flex items-center justify-between rounded-xl bg-failed/10 px-3 py-1.5 text-xs text-failed">
                <span className="min-w-0 break-words">{formatError(problem)}</span>
                <button onClick={() => setLocalProblem(null)} className="ml-3 shrink-0 opacity-70 hover:opacity-100">{t('dismiss')}</button>
              </div>
            )}

            <div className="mb-2 flex min-w-0 flex-wrap items-center gap-2 px-1">
              {!!agents.length && (
                <Picker
                  variant="chip"
                  title={t('agent')}
                  value={kind ?? ''}
                  placeholder={t('agent')}
                  options={agentOptions}
                  onChange={(next) => setKind(next as AgentKind)}
                />
              )}
              <DirectoryPicker value={cwd} home={config?.home_dir ?? null} onChange={setPicked} />
            </div>

            <div className="relative rounded-[26px] border border-rule bg-surface shadow-[0_8px_30px_-12px_rgba(0,0,0,0.14),0_1px_2px_rgba(0,0,0,0.04)] transition-[border-color,box-shadow] focus-within:border-rule focus-within:shadow-[0_12px_38px_-14px_rgba(0,0,0,0.18),0_1px_2px_rgba(0,0,0,0.04)]">
              {attachments.length > 0 && (
                <div className="flex flex-wrap gap-2 px-5 pt-4">
                  {attachments.map((a) => (
                    <button
                      key={a.id}
                      onClick={() => setAttachments((current) => current.filter((x) => x.id !== a.id))}
                      title={t('removeImage', { name: a.name || t('pastedImage') })}
                      className="group relative"
                    >
                      <img src={attachmentSrc(a)} alt={a.name || t('pastedImage')} className="h-14 w-14 rounded-xl border border-rule object-cover" />
                      <span className="absolute inset-0 hidden items-center justify-center rounded-xl bg-ink/70 text-xs text-white group-hover:flex">{t('remove')}</span>
                    </button>
                  ))}
                </div>
              )}

              <textarea
                ref={input}
                rows={1}
                aria-label={t('message')}
                value={text}
                placeholder={t('promptPlaceholder', { agent: descriptor?.label ?? t('agent') })}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault()
                    void submit()
                  }
                }}
                onPaste={(e) => {
                  const images = imageFiles(e.clipboardData)
                  if (images.length) {
                    e.preventDefault()
                    void attach(images)
                  }
                }}
                onDrop={(e) => {
                  const images = imageFiles(e.dataTransfer)
                  if (images.length) {
                    e.preventDefault()
                    void attach(images)
                  }
                }}
                className="block min-h-[68px] w-full resize-none bg-transparent px-5 pb-1 pt-4 text-[15px] leading-7 text-ink placeholder:text-ink-faint focus-visible:outline-none"
              />

              <div className="flex flex-wrap items-center gap-x-1 gap-y-2 px-3.5 pb-3 pt-1">
                {canAttach && (
                  <>
                    <input ref={fileInput} type="file" accept="image/*" multiple className="hidden" onChange={(event) => { void attach(Array.from(event.target.files ?? [])); event.target.value = '' }} />
                    <Button variant="quiet" size="icon" className="h-8 w-8 shrink-0" onClick={() => fileInput.current?.click()} aria-label={t('attachImages')} title={t('attachImages')}><Plus size={18} strokeWidth={1.7} /></Button>
                  </>
                )}
                <span className="ml-1 hidden items-center gap-1 text-[11px] text-ink-faint xl:flex"><CornerDownLeft size={12} />{t('enterToSend')}</span>
                <div className="flex-1" />
                {modelOptions.length > 0 && (
                  <Picker
                    title={t('model')}
                    value={model}
                    options={modelOptions}
                    onChange={(next) => setOverrides((o) => ({ ...o, model: next }))}
                  />
                )}
                {groups.map((group) => (
                  <Picker
                    key={group.id}
                    variant="chip"
                    title={group.label}
                    value={settingValue(overrides, defaults, group.id)}
                    options={group.options}
                    onChange={(next) => setOverrides((o) => ({ ...o, settings: { ...o.settings, [group.id]: next } }))}
                  />
                ))}
                <Button
                  size="icon"
                  variant="solid"
                  className="h-9 w-9 shrink-0"
                  disabled={!canSubmit}
                  onClick={() => void submit()}
                  aria-label={t('sendMessage')}
                  title={t('sendMessage')}
                >
                  <ArrowUp size={18} />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </main>
  )
}