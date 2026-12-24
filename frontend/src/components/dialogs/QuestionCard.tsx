import { useI18n } from '@/i18n'
import { useState } from 'react'
import type { InteractionDecision, QuestionPayload } from '@/lib/protocol'
import { Button } from '../ui/button'
import { Textarea } from '../ui/field'
import { Ask } from './InteractionPanel'

export function QuestionCard({
  payload, onRespond,
}: {
  payload: QuestionPayload
  onRespond: (decision: InteractionDecision) => void
}) {
  const { t } = useI18n()
  const [picked, setPicked] = useState<Record<string, string[]>>({})
  const [written, setWritten] = useState<Record<string, string>>({})

  const toggle = (id: string, label: string, multi: boolean) =>
    setPicked((current) => {
      const existing = current[id] ?? []
      if (!multi) return { ...current, [id]: existing.includes(label) ? [] : [label] }
      return {
        ...current,
        [id]: existing.includes(label) ? existing.filter((l) => l !== label) : [...existing, label],
      }
    })

  const answerFor = (id: string) => {
    const extra = written[id]?.trim()
    return [...(picked[id] ?? []), ...(extra ? [extra] : [])]
  }
  const complete = payload.questions.every((q) => answerFor(q.id).length > 0)

  return (
    <Ask
      title={payload.questions.length > 1 ? t('questions', { count: payload.questions.length }) : t('question')}
      actions={
        <>
          <Button
            variant="solid"
            disabled={!complete}
            onClick={() =>
              onRespond({
                type: 'answer',
                answers: payload.questions.map((q) => ({ question_id: q.id, answers: answerFor(q.id) })),
              })
            }
          >{t('answer')}</Button>
          <Button variant="quiet" onClick={() => onRespond({ type: 'deny', message: 'The user skipped the question.' })}>{t('skip')}</Button>
        </>
      }
    >
      <div className="space-y-4">
        {payload.questions.map((question) => (
          <div key={question.id}>
            <div className="mb-1.5 text-[14px] leading-snug text-ink">{question.prompt}</div>
            <div className="grid gap-2 sm:grid-cols-2">
              {question.options.map((option) => {
                const on = (picked[question.id] ?? []).includes(option.label)
                return (
                  <button
                    key={option.label}
                    onClick={() => toggle(question.id, option.label, question.multi_select)}
                    className={
                      'rounded-2xl border px-3 py-2 text-left text-[13px] transition-[border-color,background-color,box-shadow] ' +
                      (on ? 'border-running/45 bg-running/[0.04] ring-2 ring-running/10' : 'border-rule/80 bg-paper/60 hover:border-rule hover:bg-paper')
                    }
                  >
                    <div className="font-medium">{option.label}</div>
                    {option.description && <div className="text-xs text-ink-soft">{option.description}</div>}
                  </button>
                )
              })}
            </div>
            <Textarea
              rows={1}
              aria-label={question.prompt}
              className="mt-2"
              placeholder={t('ownAnswer')}
              value={written[question.id] ?? ''}
              onChange={(e) => setWritten((w) => ({ ...w, [question.id]: e.target.value }))}
            />
          </div>
        ))}
      </div>
    </Ask>
  )
}
