/**
 * Folds the event stream into the tree the transcript renders. The same
 * function handles live events and replayed history, which is the point of the
 * protocol: a settled transcript entry is the same shape as the event that
 * announced it, so nothing renders differently after a reload.
 */
import {
  agentOneMeta, type ContentBlock, type ImageBlock, type ImageMediaType, type ServerEvent, type TaskStatus, type TextBlock,
  type ToolCallContent, type ToolKind, type TranscriptEntry, type UserBlock,
} from '@/lib/protocol'

export interface ToolBlock {
  type: 'tool'
  id: string
  name: string
  toolKind: ToolKind
  input: Record<string, unknown>
  /** Streaming argument JSON, before rawInput settles `input`. */
  partialJson?: string
  /** Streamed stdout, for a harness that sends it. */
  output?: string
  result?: { content: (TextBlock | ImageBlock)[]; isError: boolean }
  /** A subagent's own transcript, routed here by `parent_tool_use_id`. */
  children: Item[]
}

type UiBlock =
  | { type: 'text'; text: string; final: boolean }
  | { type: 'thinking'; text: string; final: boolean }
  | ToolBlock

export type Item =
  /** `clientMessageID` is set while this is our own prompt, not yet echoed back. */
  | { kind: 'user'; id: string; blocks: UserBlock[]; clientMessageID?: string }
  | { kind: 'assistant'; id: string; blocks: UiBlock[]; streaming: boolean }
  | { kind: 'note'; id: string; label: string; contextBoundary?: boolean; tokensBefore?: number | null; taskStatus?: TaskStatus }
  | { kind: 'alert'; id: string; code: string; message: string; fatal: boolean }

export interface Transcript {
  items: Item[]
  /** Ids already folded in, so replayed history never doubles a live event. */
  seen: Set<string>
}

export const emptyTranscript = (): Transcript => ({ items: [], seen: new Set() })

let counter = 0
const localID = () => `local-${++counter}`

/** Text the harnesses wrap around their own injected context, never the owner's. */
const SYSTEM_REMINDER = /<system-reminder>[\s\S]*?<\/system-reminder>/g

function findTool(items: Item[], toolUseID: string): ToolBlock | null {
  for (const item of items) {
    if (item.kind !== 'assistant') continue
    for (const block of item.blocks) {
      if (block.type !== 'tool') continue
      if (block.id === toolUseID) return block
      const nested = findTool(block.children, toolUseID)
      if (nested) return nested
    }
  }
  return null
}

/** The list an event belongs to: the transcript, or one subagent's children. */
function listFor(t: Transcript, parent: string | null | undefined): Item[] | null {
  if (!parent) return t.items
  return findTool(t.items, parent)?.children ?? null
}

function assistantItem(list: Item[], messageID: string, streaming: boolean) {
  for (let i = list.length - 1; i >= 0; i--) {
    const item = list[i]
    if (item.kind === 'assistant' && item.id === messageID) return item
  }
  const created: Item = { kind: 'assistant', id: messageID, blocks: [], streaming }
  list.push(created)
  return created as Extract<Item, { kind: 'assistant' }>
}

/** Place a streamed block at the index the harness numbered it. */
function blockAt(item: Extract<Item, { kind: 'assistant' }>, index: number, make: () => UiBlock): UiBlock {
  const existing = item.blocks[index]
  if (existing) return existing
  while (item.blocks.length < index) item.blocks.push({ type: 'text', text: '', final: true })
  const created = make()
  item.blocks[index] = created
  return created
}

function toolKindFromACP(kind: string | undefined): ToolKind {
  switch (kind) {
    case 'read': return 'file_read'
    case 'edit': return 'file_edit'
    case 'execute': return 'shell'
    case 'search': return 'search'
    case 'fetch': return 'web'
    default: return 'other'
  }
}

function toolResultBlocks(contents: ToolCallContent[] | undefined): (TextBlock | ImageBlock)[] {
  const out: (TextBlock | ImageBlock)[] = []
  for (const item of contents ?? []) {
    if (item.type !== 'content' || !item.content) continue
    if (item.content.type === 'text') {
      out.push({ type: 'text', text: item.content.text ?? '' })
    } else if (item.content.type === 'image') {
      out.push({
        type: 'image',
        media_type: (item.content.mimeType ?? 'image/png') as ImageMediaType,
        data_base64: item.content.data ?? '',
      })
    }
  }
  return out
}

function toUiBlock(block: ContentBlock): UiBlock | null {
  switch (block.type) {
    case 'text': {
      const text = block.text.replace(SYSTEM_REMINDER, '').trim()
      return text ? { type: 'text', text, final: true } : null
    }
    case 'thinking':
      return block.text ? { type: 'thinking', text: block.text, final: true } : null
    case 'tool_use':
      return { type: 'tool', id: block.id, name: block.name, toolKind: block.tool_kind, input: block.input, children: [] }
    default:
      return null
  }
}

/**
 * Settle an assistant message. The event carries the message's whole content
 * array, so a block's position in it is the index the deltas streamed under:
 * each settled block replaces what was streamed at its own position, and a
 * block beyond the array is kept rather than deleted. A tool call keeps the
 * result already attached to it, which the message never had.
 */
function settle(item: Extract<Item, { kind: 'assistant' }>, blocks: ContentBlock[]) {
  blocks.forEach((raw, index) => {
    const next = toUiBlock(raw)
    if (!next) {
      // An encrypted reasoning block arrives empty, and the summary streamed
      // under the same index is all there is to show of it.
      if (!item.blocks[index]) item.blocks[index] = { type: 'text', text: '', final: true }
      return
    }
    if (next.type === 'tool') {
      const existing = findTool([item], next.id)
      if (existing) {
        existing.input = next.input
        existing.partialJson = undefined
        item.blocks[index] = existing
        return
      }
    }
    item.blocks[index] = next
  })
  item.streaming = false
}

function userBlocks(blocks: UserBlock[]): UserBlock[] {
  const out: UserBlock[] = []
  for (const block of blocks) {
    if (block.type !== 'text') {
      out.push(block)
      continue
    }
    const text = block.text.replace(SYSTEM_REMINDER, '').trim()
    if (text) out.push({ type: 'text', text })
  }
  return out
}

/**
 * The item this client put on screen itself, still waiting to be echoed back.
 * Only owner prompts are ever local, so the top level is the only place to look.
 */
function localEcho(items: Item[], clientMessageID: string) {
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i]
    if (item.kind === 'user' && item.clientMessageID === clientMessageID) return item
  }
  return null
}

/**
 * Show an owner prompt at once, before the command has even left the browser.
 * A cold harness takes seconds to start and cannot echo the prompt until it
 * has, so waiting for the echo leaves the composer cleared and the screen
 * unchanged. The id is the one claude_code and opencode will echo, so `seen`
 * settles those two on its own; codex and pi rename it and are claimed by
 * `client_message_id` instead.
 */
export function localPrompt(t: Transcript, clientMessageID: string, blocks: UserBlock[]): Transcript {
  const id = `prompt-${clientMessageID}`
  t.seen.add(id)
  return { ...t, items: [...t.items, { kind: 'user', id, blocks, clientMessageID }] }
}

/** Take one back off: the command never reached the harness. */
export function dropLocalPrompt(t: Transcript, clientMessageID: string): Transcript {
  const item = localEcho(t.items, clientMessageID)
  if (!item) return t
  t.seen.delete(item.id)
  return { ...t, items: t.items.filter((i) => i !== item) }
}

export function applyEvent(t: Transcript, event: ServerEvent): Transcript {
  switch (event.type) {
    case 'user_message': {
      const local = event.client_message_id ? localEcho(t.items, event.client_message_id) : null
      if (local) {
        local.clientMessageID = undefined
        const settled = userBlocks(event.blocks)
        // The local id stays: the item is already mounted under it, and `seen`
        // is what keeps replayed history from doubling it.
        if (settled.length) local.blocks = settled
        t.seen.add(event.message_id)
        return { ...t }
      }
      if (t.seen.has(event.message_id)) return t
      t.seen.add(event.message_id)
      const list = listFor(t, event.parent_tool_use_id)
      const blocks = userBlocks(event.blocks)
      if (!list || !blocks.length) return t
      list.push({ kind: 'user', id: event.message_id, blocks })
      return { ...t }
    }

    case 'assistant_message': {
      const list = listFor(t, event.parent_tool_use_id)
      if (!list) return t
      if (t.seen.has(event.message_id) && !list.some((i) => i.kind === 'assistant' && i.id === event.message_id)) return t
      t.seen.add(event.message_id)
      settle(assistantItem(list, event.message_id, false), event.blocks)
      return { ...t }
    }

    case 'agent_message_chunk':
    case 'agent_thought_chunk': {
      const meta = agentOneMeta(event)
      const list = listFor(t, meta.parent_tool_use_id)
      if (!list || event.content.type !== 'text') return t
      const messageID = meta.message_id || 'acp'
      const item = assistantItem(list, messageID, true)
      item.streaming = true
      const kind = event.type === 'agent_message_chunk' ? 'text' : 'thinking'
      const block = blockAt(item, meta.block_index ?? 0, () => ({ type: kind, text: '', final: false }))
      if (block.type === kind) block.text += event.content.text ?? ''
      return { ...t }
    }

    case 'tool_call': {
      const meta = agentOneMeta(event)
      const list = listFor(t, meta.parent_tool_use_id)
      if (!list || findTool(t.items, event.toolCallId)) return t
      const item = assistantItem(list, meta.message_id || 'acp', true)
      const index = meta.block_index ?? item.blocks.length
      const input = event.rawInput ?? {}
      blockAt(item, index, () => ({
        type: 'tool', id: event.toolCallId, name: event.title,
        toolKind: meta.tool_kind ?? toolKindFromACP(event.kind),
        input, partialJson: event.rawInput === undefined ? '' : undefined, children: [],
      }))
      return { ...t }
    }

    case 'tool_call_update': {
      const tool = findTool(t.items, event.toolCallId)
      if (!tool) return t
      const meta = agentOneMeta(event)
      if (event.title) tool.name = event.title
      if (meta.tool_kind) tool.toolKind = meta.tool_kind
      if (meta.partial_json_delta) tool.partialJson = (tool.partialJson ?? '') + meta.partial_json_delta
      if (meta.output_delta) tool.output = (tool.output ?? '') + meta.output_delta
      if (event.rawInput !== undefined) {
        tool.input = event.rawInput
        tool.partialJson = undefined
      }
      if (event.status === 'completed' || event.status === 'failed') {
        tool.result = { content: toolResultBlocks(event.content), isError: event.status === 'failed' }
      }
      return { ...t }
    }

    case 'context_boundary': {
      t.items.push({ kind: 'note', id: localID(), label: '', contextBoundary: true, tokensBefore: event.tokens_before })
      return { ...t }
    }

    case 'notice': {
      t.items.push({ kind: 'note', id: localID(), label: event.message })
      return { ...t }
    }

    // A background task reporting back is also where the conversation picks
    // itself up again, so the note says why a turn nobody prompted follows it.
    case 'background_task_finished': {
      t.items.push({ kind: 'note', id: localID(), label: event.summary, taskStatus: event.status })
      return { ...t }
    }

    case 'error': {
      t.items.push({ kind: 'alert', id: localID(), code: event.code, message: event.message, fatal: event.fatal })
      return { ...t }
    }

    case 'turn_finished': {
      let changed = false
      const stop = (items: Item[]) => {
        for (const item of items) {
          if (item.kind !== 'assistant') continue
          if (item.streaming) {
            item.streaming = false
            changed = true
          }
          for (const block of item.blocks) if (block.type === 'tool') stop(block.children)
        }
      }
      stop(t.items)
      return changed ? { ...t } : t
    }

    default:
      return t
  }
}

/**
 * Fold a page of older history in front of what is already on screen. The page
 * is read after the stream is open, so anything it repeats is dropped.
 */
export function prependHistory(t: Transcript, entries: TranscriptEntry[]): Transcript {
  const older = emptyTranscript()
  for (const entry of entries) applyEvent(older, entry)
  const fresh = older.items.filter((item) => !(item.kind !== 'note' && item.kind !== 'alert' && t.seen.has(item.id)))
  for (const id of older.seen) t.seen.add(id)
  return { items: [...fresh, ...t.items], seen: t.seen }
}
