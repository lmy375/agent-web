/**
 * The wire protocol, mirrored from backend/internal/protocol. Nothing here is
 * specific to an agent: the client renders whatever a descriptor offers, so a
 * check on `agent_kind` anywhere outside the identity chip is a defect.
 */

export type AgentKind = 'claude_code' | 'codex' | 'dsh' | 'opencode' | 'pi'
export type RunState = 'starting' | 'idle' | 'running' | 'waiting_input' | 'background'
export type TaskStatus = 'completed' | 'failed' | 'stopped'
export type TurnStatus = 'completed' | 'interrupted' | 'failed'
export type ToolKind =
  | 'shell' | 'file_edit' | 'file_write' | 'file_read' | 'search'
  | 'todo' | 'mcp' | 'subagent' | 'web' | 'other'
export type ImageMediaType = 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp'

/** What the workspace prompt does to a harness's own instructions. */
export type SystemPromptMode = 'append' | 'replace'

export interface SystemPrompt {
  text: string
  mode: SystemPromptMode
}

/** What is true of the whole workspace rather than of one thread. An empty
 *  `locale` is an install nobody has chosen a language for, which leaves the
 *  browser's own preferences deciding. */
export interface WorkspaceSettings {
  locale: '' | 'en' | 'zh'
  system_prompt: SystemPrompt
  model: ModelConfig
}

/** The owner's own OpenAI-compatible endpoint. Empty `base_url` and `model`
 *  leave every agent on its own default model; `api_key` may be empty for
 *  local endpoints. */
export interface ModelConfig {
  base_url: string
  api_key: string
  model: string
}

export interface ThreadOptions {
  model: string | null
  /** Keyed by OptionGroup.id, with the harness's own values. */
  settings: Record<string, string>
}

export interface ThreadSummary {
  thread_id: string
  agent_kind: AgentKind
  title: string | null
  cwd: string
  updated_at: string
  run_state: RunState
  options: ThreadOptions
}

export interface ContextUsage {
  total_tokens: number
  max_tokens: number
  categories: { name: string; tokens: number }[]
  auto_compact_threshold_tokens: number | null
}

export interface Usage {
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number | null
}

export interface TurnSummary {
  status: TurnStatus
  usage: Usage | null
  cost_usd: number | null
  started_at: string
  finished_at: string
}

/** The turn under way right now. The stream replays nothing on reconnect, so
 *  this is how a reloaded page learns when the running turn began and what it
 *  has spent. */
export interface RunningTurn {
  /** Empty for a turn the harness opened by itself. */
  client_message_id: string
  started_at: string
  usage: Usage | null
}

/** One piece of work the harness carries outside a turn: a backgrounded shell
 *  command, a subagent, a workflow. Ambient tasks are housekeeping and are
 *  listed without counting as work the thread is doing. */
export interface BackgroundTask {
  task_id: string
  /** The harness's own vocabulary, e.g. local_bash, local_agent, local_workflow. */
  task_type: string
  description: string
  ambient: boolean
}

export interface ThreadDetail {
  summary: ThreadSummary
  pending: InteractionRequest[]
  context_usage: ContextUsage | null
  current_turn: RunningTurn | null
  last_turn: TurnSummary | null
  background_tasks: BackgroundTask[]
}

export interface ThreadList {
  threads: ThreadSummary[]
  next_cursor: string | null
}

// --- workspace, files and browser ---

export interface ServerConfig { root_dir: string; home_dir: string }
export interface AuthStatus { password_required: boolean; signed_in: boolean }
export interface DirListing { path: string; parent: string; dirs: { name: string; path: string }[] }
export interface FileEntry { name: string; path: string; is_dir: boolean; size: number; modified_at: string }
export interface FileListing { path: string; entries: FileEntry[] }
export interface TextFile { path: string; content: string; size: number; modified_at: string }
export interface BrowserProbe { url: string; embeddable: boolean; reason?: string }

/** A thread whose harness is doing work of its own: starting up or mid-turn. */
export function isWorking(state: RunState): boolean {
  return state === 'running' || state === 'starting'
}

// --- descriptors ---

export interface ModelOption {
  id: string
  label: string
  description: string | null
  /** The harness's own default choice; the client shows its label in the
   *  workspace language. */
  default?: boolean
}

export interface OptionChoice {
  value: string
  label: string
  description: string | null
}

/** Where the composer keeps a knob; `reasoning` sits beside the model picker. */
export type OptionPlacement = 'reasoning'

/** One knob a harness offers, named and valued the way that harness names and
 *  values it. Nothing here is translated or folded together. */
export interface OptionGroup {
  id: string
  label: string
  options: OptionChoice[]
  placement?: OptionPlacement
}

export interface SlashCommandInfo {
  name: string
  description: string
  argument_hint: string
}

export interface AgentCapabilities {
  max_images_per_prompt: number
  max_image_bytes: number
  supports_steer: boolean
  reports_cost: boolean
  supports_interrupt: boolean
  /** The most this harness does with the workspace prompt: replace its own
   *  instructions, only add to them, or `''` for take none at all. */
  system_prompt_support: '' | SystemPromptMode
}

export interface AgentRuntimeInfo {
  unavailable_reason: string | null
  models: ModelOption[]
  groups: OptionGroup[]
  default_cwd: string
  defaults: ThreadOptions
  commands: SlashCommandInfo[]
}

export interface AgentDescriptor {
  kind: AgentKind
  label: string
  /** Shell command that installs this harness's CLI on the server's machine,
   *  run in the panel terminal from the install button. */
  install_command: string
  capabilities: AgentCapabilities
  runtime: AgentRuntimeInfo
}

// --- content blocks ---

export interface TextBlock { type: 'text'; text: string }
export interface ThinkingBlock { type: 'thinking'; text: string }
export interface ImageBlock { type: 'image'; media_type: ImageMediaType; data_base64: string }
export interface ToolUseBlock {
  type: 'tool_use'
  id: string
  name: string
  tool_kind: ToolKind
  input: Record<string, unknown>
}
export interface ToolResultBlock {
  type: 'tool_result'
  tool_use_id: string
  content: (TextBlock | ImageBlock)[]
  is_error: boolean
}

export type ContentBlock = TextBlock | ThinkingBlock | ImageBlock | ToolUseBlock | ToolResultBlock
export type UserBlock = TextBlock | ImageBlock

// --- interactions ---

export interface PermissionSuggestion { rule: string; scope: 'session' | 'always' }

export interface PermissionPayload {
  kind: 'permission'
  tool_use_id: string
  tool_name: string
  tool_kind: ToolKind
  tool_input: Record<string, unknown>
  suggestions: PermissionSuggestion[]
}

export interface Question {
  id: string
  prompt: string
  options: { label: string; description: string | null }[]
  multi_select: boolean
}

export interface QuestionPayload { kind: 'question'; questions: Question[] }
export interface PlanPayload { kind: 'plan'; plan_markdown: string }

export type InteractionPayload = PermissionPayload | QuestionPayload | PlanPayload

export interface InteractionRequest {
  request_id: string
  created_at: string
  payload: InteractionPayload
}

export type InteractionDecision =
  | { type: 'allow'; updated_input?: Record<string, unknown>; remember?: PermissionSuggestion }
  | { type: 'deny'; message?: string; interrupt?: boolean }
  | { type: 'answer'; answers: { question_id: string; answers: string[] }[] }

// --- server events ---

/** ACP ContentBlock shape used by streamed updates. */
export interface UpdateContent {
  type: 'text' | 'image'
  text?: string
  data?: string
  mimeType?: string
}

/** ACP ToolCallContent shape used by tool result updates. */
export interface ToolCallContent {
  type: 'content' | 'diff' | 'terminal'
  content?: UpdateContent
  path?: string
  oldText?: string | null
  newText?: string
  terminalId?: string
}

export type ToolCallStatus = 'pending' | 'in_progress' | 'completed' | 'failed'

/** Agent-one's fields inside an ACP update's _meta bag. */
export interface AgentOneMeta {
  message_id?: string
  block_index?: number
  parent_tool_use_id?: string | null
  client_message_id?: string | null
  tool_kind?: ToolKind
  partial_json_delta?: string
  output_delta?: string
}

export interface EventMeta {
  'agent-one'?: AgentOneMeta
}

interface EventBase { ts: string; thread_id: string; _meta?: EventMeta }

export function agentOneMeta(event: { _meta?: EventMeta }): AgentOneMeta {
  return event._meta?.['agent-one'] ?? {}
}

export type ServerEvent =
  | (EventBase & { type: 'thread_updated'; summary: ThreadSummary })
  | (EventBase & { type: 'thread_deleted' })
  | (EventBase & { type: 'context_usage'; usage: ContextUsage })
  | (EventBase & { type: 'turn_started'; client_message_id: string; started_at: string })
  | (EventBase & { type: 'turn_usage'; client_message_id: string; usage: Usage })
  | (EventBase & { type: 'turn_finished'; client_message_id: string; summary: TurnSummary })
  | (EventBase & { type: 'user_message'; message_id: string; blocks: UserBlock[]; client_message_id: string | null; parent_tool_use_id: string | null })
  | (EventBase & { type: 'assistant_message'; message_id: string; blocks: ContentBlock[]; parent_tool_use_id: string | null })
  | (EventBase & { type: 'user_message_chunk'; content: UpdateContent })
  | (EventBase & { type: 'agent_message_chunk'; content: UpdateContent })
  | (EventBase & { type: 'agent_thought_chunk'; content: UpdateContent })
  | (EventBase & { type: 'tool_call'; toolCallId: string; title: string; kind?: string; status?: ToolCallStatus; content?: ToolCallContent[]; rawInput?: Record<string, unknown>; rawOutput?: unknown })
  | (EventBase & { type: 'tool_call_update'; toolCallId: string; title?: string; kind?: string; status?: ToolCallStatus; content?: ToolCallContent[]; rawInput?: Record<string, unknown>; rawOutput?: unknown })
  | (EventBase & { type: 'interaction_request'; request: InteractionRequest })
  | (EventBase & { type: 'interaction_resolved'; request_id: string; decision: InteractionDecision | null })
  | (EventBase & { type: 'context_boundary'; reason: 'auto_compaction' | 'manual_compaction'; tokens_before: number | null })
  | (EventBase & { type: 'background_tasks'; tasks: BackgroundTask[] })
  | (EventBase & { type: 'background_task_finished'; task_id: string; status: TaskStatus; summary: string })
  | (EventBase & { type: 'notice'; kind: 'rate_limit' | 'account'; message: string })
  | (EventBase & { type: 'error'; code: StreamErrorCode; message: string; fatal: boolean })

/** Every ServerEvent type name once, keyed by the union so a new event cannot
 *  be added without being listed here. */
export const SERVER_EVENT_TYPES: { [K in ServerEvent['type']]: K } = {
  thread_updated: 'thread_updated',
  thread_deleted: 'thread_deleted',
  context_usage: 'context_usage',
  turn_started: 'turn_started',
  turn_usage: 'turn_usage',
  turn_finished: 'turn_finished',
  user_message: 'user_message',
  assistant_message: 'assistant_message',
  user_message_chunk: 'user_message_chunk',
  agent_message_chunk: 'agent_message_chunk',
  agent_thought_chunk: 'agent_thought_chunk',
  tool_call: 'tool_call',
  tool_call_update: 'tool_call_update',
  interaction_request: 'interaction_request',
  interaction_resolved: 'interaction_resolved',
  context_boundary: 'context_boundary',
  background_tasks: 'background_tasks',
  background_task_finished: 'background_task_finished',
  notice: 'notice',
  error: 'error',
}

export type StreamErrorCode =
  | 'harness_exited' | 'credential' | 'rate_limited'
  | 'context_overflow' | 'unrenderable' | 'stream_overflow' | 'other'

/** What both harnesses persist. A page of these renders exactly like the stream. */
export type TranscriptEntry = Extract<
  ServerEvent,
  { type: 'user_message' | 'assistant_message' | 'tool_call_update' | 'context_boundary' | 'background_task_finished' }
>

export interface TranscriptPage {
  entries: TranscriptEntry[]
  next_cursor: string | null
}

// --- commands ---

export type ClientCommand =
  | { type: 'prompt'; client_message_id: string; text: string; images?: ImageBlock[] }
  | { type: 'interrupt' }
  | { type: 'steer'; text: string }
  | { type: 'set_options'; options: Partial<ThreadOptions> }
  | { type: 'interaction_response'; request_id: string; decision: InteractionDecision }
  | { type: 'stop_task'; task_id: string }

/** Body of POST /threads: a name is derived by the harness later. */
export interface CreateThread {
  agent_kind: AgentKind
  cwd?: string
  options?: Partial<ThreadOptions>
}
