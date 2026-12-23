import claudeCodeIcon from '@/assets/agents/claude-code.svg'
import codexIcon from '@/assets/agents/codex.svg'
import doubaoIcon from '@/assets/agents/doubao.svg'
import dshIcon from '@/assets/agents/dsh.svg'
import opencodeIcon from '@/assets/agents/opencode.svg'
import piIcon from '@/assets/agents/pi.svg'
import workbuddyIcon from '@/assets/agents/workbuddy.svg'
import type { AgentKind } from '@/lib/protocol'
import { cn } from '@/lib/utils'

/**
 * Agent identity, and the only place a kind is allowed to change what is drawn.
 * Icons are bundled locally; everything else about an agent is rendered from
 * its descriptor. Asset sources and licensing live in assets/agents/README.md.
 */
const marks: Record<AgentKind, { src: string; label: string }> = {
  claude_code: { src: claudeCodeIcon, label: 'Claude Code' },
  codex: { src: codexIcon, label: 'Codex' },
  dsh: { src: dshIcon, label: 'DeepSeek Harness' },
  opencode: { src: opencodeIcon, label: 'OpenCode' },
  pi: { src: piIcon, label: 'Pi' },
  doubao: { src: doubaoIcon, label: '豆包' },
  workbuddy: { src: workbuddyIcon, label: 'WorkBuddy' },
}

export function AgentMark({ kind, label, className }: { kind: AgentKind; label?: string; className?: string }) {
  const mark = marks[kind]
  const name = label ?? mark?.label ?? kind
  return (
    <span
      role="img"
      aria-label={name}
      title={name}
      className={cn(
        'inline-flex h-5 w-5 shrink-0 items-center justify-center text-ink-soft',
        className,
      )}
    >
      <img src={mark.src} alt="" aria-hidden="true" className="h-full w-full object-contain" draggable={false} />
    </span>
  )
}
