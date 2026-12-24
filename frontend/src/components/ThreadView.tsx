import type { DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { ArrowLeft } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { useThread } from '@/store/thread'
import { useShallow } from 'zustand/react/shallow'
import { useWorkspace } from '@/store/workspace'
import { Transcript } from './Transcript'
import { Composer } from './Composer'
import { InteractionPanel } from './dialogs/InteractionPanel'
import { BackgroundTasks } from './BackgroundTasks'
import { RunStatus } from './RunStatus'
import { AgentMark } from './AgentMark'
import { SystemMonitor } from './SystemMonitor'
import { PanelToggle } from './PanelToggle'
import { Button } from './ui/button'
import { isWorking, type ImageBlock } from '@/lib/protocol'
import { cn } from '@/lib/utils'

interface InitialPrompt {
  text: string
  images: ImageBlock[]
}

export function ThreadView({ sidebarOpen }: { sidebarOpen: boolean }) {
  const { t, formatError } = useI18n()
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const location = useLocation()
  const { descriptor, rename, threads } = useWorkspace()
  const thread = useThread(useShallow((s) => ({
    id: s.id,
    loading: s.loading,
    summary: s.summary,
    transcript: s.transcript,
    pending: s.pending,
    backgroundTasks: s.backgroundTasks,
    contextUsage: s.contextUsage,
    currentTurn: s.currentTurn,
    lastTurn: s.lastTurn,
    olderCursor: s.olderCursor,
    prompting: s.prompting,
    error: s.error,
    loadOlder: s.loadOlder,
    prompt: s.prompt,
    send: s.send,
    respond: s.respond,
    stopTask: s.stopTask,
    clearError: s.clearError,
  })))
  const open = useThread((s) => s.open)
  const promptThread = useThread((s) => s.prompt)
  const [renaming, setRenaming] = useState(false)
  const [handoff] = useState<{ threadID: string; prompt: InitialPrompt } | null>(() => {
    const prompt = (location.state as { initialPrompt?: InitialPrompt } | null)?.initialPrompt
    return prompt ? { threadID: id, prompt } : null
  })
  const sentInitial = useRef(false)

  useEffect(() => open(id), [id, open])

  // Drop the handoff from history so a reload or a back step does not send it twice.
  useEffect(() => {
    if (!handoff) return
    navigate(location.pathname, { replace: true, state: null })
  }, [handoff, location.pathname, navigate])

  // The directory row is the freshest source of run state, since it also
  // arrives while this thread's own stream is reconnecting.
  const summary = threads.find((t) => t.thread_id === id) ?? thread.summary

  // A prompt typed on the new-conversation page starts the thread once the
  // stream and history for it are in place.
  useEffect(() => {
    if (!handoff || sentInitial.current || handoff.threadID !== id) return
    if (thread.id !== id || thread.loading || !summary) return
    sentInitial.current = true
    void promptThread(handoff.prompt.text, handoff.prompt.images)
  }, [handoff, id, summary, promptThread, thread.id, thread.loading])
  const agent = summary ? descriptor(summary.agent_kind) : undefined
  // `prompting` covers the gap a cold harness opens: the prompt is on screen
  // and sent, but no run state has come back to say a turn is under way. The
  // `background` state is deliberately not busy: the harness carrying a task
  // between turns is what the task panel says, and the composer stays open
  // because the CLI takes a prompt while background work runs.
  const busy = (summary ? isWorking(summary.run_state) : false) || thread.prompting

  if (thread.error && !summary) {
    return <Missing message={thread.error} onBack={() => navigate('/')} />
  }
  if (!summary) return <div className="flex-1" />

  return (
    <main className="flex min-w-0 flex-1 flex-col bg-surface">
      <header className={cn('flex h-14 shrink-0 items-center gap-3 px-5 md:px-7', !sidebarOpen && 'md:pl-16')}>
        <Link to="/" className="-ml-1 px-1 text-ink-faint hover:text-ink md:hidden" aria-label={t('backToThreads')}>
          <ArrowLeft size={19} />
        </Link>
        <span className="flex h-8 w-8 items-center justify-center rounded-xl bg-paper">
          <AgentMark kind={summary.agent_kind} label={agent?.label} className="h-[18px] w-[18px]" />
        </span>
        {renaming ? (
          <input
            autoFocus
            defaultValue={summary.title ?? ''}
            placeholder={t('nameThread')}
            onBlur={(e) => {
              const value = e.target.value.trim()
              if (value && value !== summary.title) void rename(id, value)
              setRenaming(false)
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') e.currentTarget.blur()
              if (e.key === 'Escape') setRenaming(false)
            }}
            className="min-w-0 flex-1 rounded-lg bg-sunken px-2 py-1 text-[14px] focus-visible:outline-none"
          />
        ) : (
          <button onClick={() => setRenaming(true)} className="min-w-0 truncate text-[15px] font-semibold tracking-tight hover:underline" title={t('rename')}>
            {summary.title ?? <span className="font-normal text-ink-soft">{t('untitled')}</span>}
          </button>
        )}
        <div className="flex-1" />
        <SystemMonitor />
        <PanelToggle />
      </header>

      <Transcript
        key={`transcript:${id}`}
        active={busy}
        items={thread.transcript.items}
        olderCursor={thread.olderCursor}
        onLoadOlder={() => void thread.loadOlder()}
        footer={
          <>
            <RunStatus
              running={busy}
              state={summary.run_state}
              items={thread.transcript.items}
              current={thread.currentTurn}
              last={thread.lastTurn}
            />
            <BackgroundTasks tasks={thread.backgroundTasks} onStop={(taskID) => void thread.stopTask(taskID)} />
            <InteractionPanel requests={thread.pending} onRespond={(request, decision) => void thread.respond(request, decision)} />
          </>
        }
      />

      {thread.error && (
        <div className="border-t border-failed/20 bg-failed/[0.05] px-5 py-2">
          <div className="mx-auto flex w-full max-w-[960px] items-center justify-between gap-3 text-xs text-failed">
            <span>{formatError(thread.error)}</span>
            <button onClick={thread.clearError} className="shrink-0 opacity-70 hover:opacity-100">{t('dismiss')}</button>
          </div>
        </div>
      )}

      <Composer
        key={`composer:${id}`}
        thread={summary}
        descriptor={agent}
        busy={busy}
        onPrompt={(text, images) => thread.prompt(text, images)}
        onSteer={(text) => void thread.send({ type: 'steer', text })}
        onInterrupt={() => void thread.send({ type: 'interrupt' })}
        onOptions={(options) => void thread.send({ type: 'set_options', options })}
        usage={thread.contextUsage}
        lastTurn={thread.lastTurn}
      />
    </main>
  )
}

function Missing({ message, onBack }: { message: DisplayError; onBack: () => void }) {
  const { t, formatError } = useI18n()
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
      <p className="text-[14px] text-ink-soft">{formatError(message)}</p>
      <Button onClick={onBack}>{t('backToThreadList')}</Button>
    </main>
  )
}
