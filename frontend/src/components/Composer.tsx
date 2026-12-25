import { LocalizedError, asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowUp, CornerDownLeft, FolderOpen, GitBranch, Plus, Square } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { AgentDescriptor, ContextUsage, ImageBlock, OptionGroup, ThreadOptions, ThreadSummary, TurnSummary } from '@/lib/protocol'
import { api } from '@/lib/api'
import { imageFiles, toAttachment, toBlock, attachmentSrc, type Attachment } from '@/lib/images'
import { ContextMeter } from './ContextMeter'
import { AgentMark } from './AgentMark'
import { useWorkspace } from '@/store/workspace'
import { Button } from './ui/button'
import { Picker } from './ui/field'
import { modelChoices, settingValue } from '@/lib/descriptors'
import { cn, displayGroup, homeRelative, shortenPath } from '@/lib/utils'

interface ComposerProps {
  thread: ThreadSummary
  descriptor: AgentDescriptor | undefined
  busy: boolean
  /** Resolves false when the prompt never reached the harness. */
  onPrompt: (text: string, images: ImageBlock[]) => Promise<boolean>
  onSteer: (text: string) => void
  onInterrupt: () => void
  onOptions: (options: Partial<ThreadOptions>) => void
  usage: ContextUsage | null
  lastTurn: TurnSummary | null
}

/** What `/` and `@` are completing right now. */
type Menu = { kind: 'slash' | 'file'; query: string; from: number } | null

export function Composer({ thread, descriptor, busy, onPrompt, onSteer, onInterrupt, onOptions, usage, lastTurn }: ComposerProps) {
  const { t, formatError } = useI18n()
  const [text, setText] = useState('')
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [problem, setProblem] = useState<DisplayError | null>(null)
  const [branch, setBranch] = useState('')
  const [menu, setMenu] = useState<Menu>(null)
  const [fileResult, setFileResult] = useState<{ query: string; paths: string[] }>({ query: '', paths: [] })
  const [highlight, setHighlight] = useState(0)
  const home = useWorkspace((s) => s.config?.home_dir ?? null)
  const fileInput = useRef<HTMLInputElement>(null)
  const input = useRef<HTMLTextAreaElement>(null)

  const capabilities = descriptor?.capabilities
  const runtime = descriptor?.runtime
  const canSteer = capabilities?.supports_steer === true && busy
  const canInterrupt = capabilities?.supports_interrupt !== false

  // The textarea grows with the prompt and stops before it eats the transcript.
  useEffect(() => {
    const node = input.current
    if (!node) return
    node.style.height = 'auto'
    node.style.height = `${Math.min(node.scrollHeight, 320)}px`
  }, [text])

  useEffect(() => {
    let live = true
    setBranch('')
    api.gitBranch(thread.cwd).then(
      (info) => { if (live) setBranch(info.branch) },
      () => {},
    )
    return () => { live = false }
  }, [thread.cwd])

  const commands = useMemo(() => {
    if (menu?.kind !== 'slash') return []
    const query = menu.query.toLowerCase()
    return (runtime?.commands ?? []).filter((c) => c.name.toLowerCase().includes(query)).slice(0, 8)
  }, [menu, runtime])

  useEffect(() => {
    if (menu?.kind !== 'file' || menu.query.length < 1) return
    const query = menu.query
    let live = true
    const timer = setTimeout(async () => {
      const result = await api.searchFiles(thread.thread_id, query).catch(() => null)
      if (live && result) setFileResult({ query, paths: result.paths })
    }, 120)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [menu, thread.thread_id])

  const files = menu?.kind === 'file' && fileResult.query === menu.query ? fileResult.paths : []

  /** A menu opens on a `/` at the very start, or on an `@` anywhere. */
  function readMenu(value: string, caret: number) {
    const before = value.slice(0, caret)
    const slash = /^\/([\w:-]*)$/.exec(before)
    const at = slash ? null : /(^|\s)@([^\s]*)$/.exec(before)
    const next: Menu = slash
      ? { kind: 'slash', query: slash[1], from: 0 }
      : at ? { kind: 'file', query: at[2], from: caret - at[2].length - 1 } : null
    if (next?.kind !== menu?.kind || next?.query !== menu?.query) setHighlight(0)
    setMenu(next)
  }

  function accept(value: string) {
    const node = input.current
    if (!node || !menu) return
    const caret = node.selectionStart
    const head = text.slice(0, menu.from)
    const tail = text.slice(caret)
    const inserted = menu.kind === 'slash' ? `/${value} ` : `@${value} `
    setText(head + inserted + tail)
    setMenu(null)
    queueMicrotask(() => {
      node.focus()
      const at = head.length + inserted.length
      node.setSelectionRange(at, at)
    })
  }

  async function attach(list: File[]) {
    const room = (capabilities?.max_images_per_prompt ?? 0) - attachments.length
    if (room <= 0) return setProblem(new LocalizedError('imageLimit', { agent: descriptor?.label ?? thread.agent_kind, count: capabilities?.max_images_per_prompt ?? 0 }))
    for (const file of list.slice(0, room)) {
      try {
        const attachment = await toAttachment(file, t('pastedImage'))
        setAttachments((current) => [...current, attachment])
      } catch (error) {
        setProblem(asDisplayError(error, 'error.imageRead'))
      }
    }
  }

  async function submit() {
    if (busy && !canSteer) return
    const body = text.trim()
    if (!body && !attachments.length) return
    if (canSteer && attachments.length) return setProblem(new LocalizedError('imageWait'))
    const sent = attachments
    setText('')
    setAttachments([])
    setMenu(null)
    if (canSteer && body) return onSteer(body)
    if (await onPrompt(body, sent.map(toBlock))) return
    // The prompt never left, so hand the typing back rather than make the
    // owner write it again -- unless they have already started something new.
    setText((current) => current || body)
    setAttachments((current) => (current.length ? current : sent))
  }

  const suggestions = menu?.kind === 'slash' ? commands.map((c) => ({ value: c.name, hint: c.description })) : files.map((p) => ({ value: p, hint: '' }))

  function onKeyDown(event: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (menu && suggestions.length) {
      if (event.key === 'ArrowDown') {
        event.preventDefault()
        return setHighlight((h) => (h + 1) % suggestions.length)
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault()
        return setHighlight((h) => (h - 1 + suggestions.length) % suggestions.length)
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault()
        return accept(suggestions[highlight].value)
      }
      if (event.key === 'Escape') return setMenu(null)
    }
    if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault()
      void submit()
    }
  }

  // A thread stored before a knob existed has no value for it, and the
  // harness will use its own default; showing that default is what the next
  // turn will actually do.
  const setting = (id: string) => settingValue(thread.options, runtime?.defaults, id)
  const model = thread.options.model ?? runtime?.defaults?.model ?? ''
  const modelOptions = modelChoices(runtime?.models ?? [], t)
  const groups = (runtime?.groups ?? []).map(displayGroup)
  // Where a group sits in the row is the harness's declaration, so the
  // reasoning knob stays next to the model it affects.
  const reasoningGroups = groups.filter((group) => group.placement === 'reasoning')
  const otherGroups = groups.filter((group) => group.placement !== 'reasoning')
  const groupPicker = (group: OptionGroup) => (
    <Picker
      key={group.id}
      variant="chip"
      title={group.label}
      value={setting(group.id)}
      options={group.options}
      onChange={(value) => onOptions({ settings: { [group.id]: value } })}
    />
  )

  return (
    <div className="shrink-0 bg-surface">
      <div className="conversation-width px-4 pb-3 pt-1 md:px-10 md:pb-5">
        <div className="mb-2 flex min-w-0 flex-wrap items-center gap-2 px-1">
          <span className="flex min-w-0 max-w-full items-center gap-1.5 rounded-full bg-paper px-2.5 py-1.5 text-xs text-ink-soft">
            <AgentMark kind={thread.agent_kind} label={descriptor?.label} className="h-4 w-4" />
            <span className="truncate">{descriptor?.label ?? thread.agent_kind}</span>
          </span>
          <span className="flex min-w-0 max-w-[24rem] items-center gap-1.5 rounded-full bg-running/[0.08] px-2.5 py-1.5 text-xs text-running" title={thread.cwd}>
            <FolderOpen size={13} strokeWidth={1.8} className="shrink-0" aria-hidden="true" />
            <span className="truncate font-mono">{shortenPath(homeRelative(thread.cwd, home), 40)}</span>
          </span>
          {branch && (
            <span className="flex max-w-[12rem] min-w-0 items-center gap-1.5 rounded-full bg-paper px-2.5 py-1.5 text-xs text-ink-soft" title={branch}>
              <GitBranch size={13} strokeWidth={1.8} className="shrink-0" aria-hidden="true" />
              <span className="truncate">{branch}</span>
            </span>
          )}
        </div>

        {problem && (
          <div className="mb-2 flex items-center justify-between rounded-xl bg-failed/10 px-3 py-1.5 text-xs text-failed">
            {formatError(problem)}
            <button onClick={() => setProblem(null)} className="ml-3 shrink-0 opacity-70 hover:opacity-100">{t('dismiss')}</button>
          </div>
        )}

        <div className="relative rounded-[26px] border border-rule bg-surface shadow-[0_8px_30px_-12px_rgba(0,0,0,0.14),0_1px_2px_rgba(0,0,0,0.04)] transition-[border-color,box-shadow] focus-within:border-rule focus-within:shadow-[0_12px_38px_-14px_rgba(0,0,0,0.18),0_1px_2px_rgba(0,0,0,0.04)]">
          {menu && suggestions.length > 0 && (
            <ul className="absolute bottom-full left-0 z-10 mb-2 max-h-64 w-full overflow-y-auto rounded-2xl border border-rule bg-surface p-1.5 shadow-[0_14px_44px_-14px_rgba(0,0,0,0.24)]">
              {suggestions.map((s, i) => (
                <li key={s.value}>
                  <button
                    onMouseDown={(e) => {
                      e.preventDefault()
                      accept(s.value)
                    }}
                    onMouseEnter={() => setHighlight(i)}
                    className={cn(
                      'flex w-full items-baseline gap-2 rounded-xl px-3 py-1.5 text-left',
                      i === highlight && 'bg-sunken',
                    )}
                  >
                    <span className="font-mono text-xs text-ink">{s.value}</span>
                    {s.hint && <span className="truncate text-xs text-ink-faint">{s.hint}</span>}
                  </button>
                </li>
              ))}
            </ul>
          )}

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
            placeholder={canSteer ? t('steerPlaceholder') : t('promptPlaceholder', { agent: descriptor?.label ?? t('agent') })}
            onChange={(e) => {
              setText(e.target.value)
              readMenu(e.target.value, e.target.selectionStart)
            }}
            onKeyDown={onKeyDown}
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
            {!!capabilities?.max_images_per_prompt && (
              <>
                <input ref={fileInput} type="file" accept="image/*" multiple className="hidden" onChange={(event) => { void attach(Array.from(event.target.files ?? [])); event.target.value = '' }} />
                <Button variant="quiet" size="icon" className="h-8 w-8 shrink-0" onClick={() => fileInput.current?.click()} aria-label={t('attachImages')} title={t('attachImages')}><Plus size={18} strokeWidth={1.7} /></Button>
              </>
            )}
            {otherGroups.map(groupPicker)}
            <ContextMeter usage={usage} lastTurn={lastTurn} className="ml-0.5" />
            <span className="ml-1 hidden items-center gap-1 text-[11px] text-ink-faint xl:flex"><CornerDownLeft size={12} />{t('enterToSend')}</span>
            <div className="flex-1" />
            {modelOptions.length > 0 && <Picker title={t('model')} value={model} options={modelOptions} onChange={(model) => onOptions({ model })} />}
            {reasoningGroups.map(groupPicker)}
            {canSteer && canInterrupt && <Button size="sm" variant="quiet" onClick={onInterrupt}><Square size={11} />{t('stop')}</Button>}
            {busy && !canSteer && canInterrupt ? (
              <Button size="icon" onClick={onInterrupt} aria-label={t('stopResponse')} title={t('stopResponse')} className="h-9 w-9 shrink-0"><Square size={13} fill="currentColor" /></Button>
            ) : (
              <Button size="icon" variant="solid" className="h-9 w-9 shrink-0" disabled={(!text.trim() && !attachments.length) || (busy && !canSteer)} onClick={() => void submit()} aria-label={canSteer ? t('steer') : t('sendMessage')} title={canSteer ? t('steer') : t('sendMessage')}><ArrowUp size={18} /></Button>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
