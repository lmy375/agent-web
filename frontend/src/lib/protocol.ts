/**
 * The wire protocol, mirrored from agent-one/protocol. Nothing here is
 * specific to an agent: the client renders whatever a descriptor offers, so a
 * check on `agent_kind` anywhere outside the identity chip is a defect.
 */

export type AgentKind = 'claude_code' | 'codex' | 'opencode' | 'pi' | 'dsh' | 'doubao' | 'workbuddy'
export type ContextBoundaryReason = 'auto_compaction' | 'manual_compaction'
export type Locale = 'en' | 'zh'
export type NoticeKind = 'rate_limit'
export type RememberScope = 'session' | 'always'
export type StreamErrorCode = 'harness_exited' | 'credential' | 'rate_limited' | 'context_overflow' | 'unrenderable' | 'stream_overflow' | 'other'
export type SystemPromptMode = 'append' | 'replace'
export type TaskStatus = 'completed' | 'failed' | 'stopped'
export type RunState = 'starting' | 'idle' | 'running' | 'waiting_input' | 'background'
export type ToolCallStatus = 'pending' | 'completed' | 'failed'
export type ToolKind = 'shell' | 'file_edit' | 'file_write' | 'file_read' | 'search' | 'todo' | 'mcp' | 'subagent' | 'web' | 'other'
export type TurnStatus = 'completed' | 'interrupted' | 'failed'

export interface ServerConfig { root_dir: string; home_dir: string }
export interface AuthStatus { password_required: boolean; signed_in: boolean }
export interface DirListing { path: string; parent: string; dirs: { name: string; path: string }[] }
export interface FileEntry { name: string; path: string; is_dir: boolean; size: number; modified_at: string }
export interface FileListing { path: string; entries: FileEntry[] }
export interface TextFile { path: string; content: string; size: number; modified_at: string }
export interface BrowserProbe { url: string; embeddable: boolean; reason?: string }

export interface SystemHost {
  hostname: string
  os: string
  version: string
  kernel: string
  arch: string
  uptime_seconds: number
}

export interface SystemCPU {
  model: string
  physical_cores: number
  logical_cores: number
  usage_percent: number
  per_core: number[]
}

export interface SystemMemory {
  total_bytes: number
  used_bytes: number
  available_bytes: number
  swap_total_bytes: number
  swap_used_bytes: number
}

export interface SystemDisk {
  mount: string
  device: string
  filesystem: string
  total_bytes: number
  used_bytes: number
  free_bytes: number
  used_percent: number
}

export interface SystemGPU {
  name: string
  vendor?: string
  cores?: number
  memory_total_bytes?: number
  driver?: string
}

export interface SystemInfo {
  host: SystemHost
  cpu: SystemCPU
  memory: SystemMemory
  disks: SystemDisk[]
  gpus: SystemGPU[]
}

export type OptionPlacement = 'reasoning'
export type ImageMediaType = 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp'

interface EventBase { ts: string; thread_id: string; _meta?: EventMeta }

export interface AgentCapabilities {
  max_images_per_prompt: number
  max_image_bytes: number
  supports_steer: boolean
  reports_cost: boolean
  supports_interrupt: boolean
  system_prompt_support: '' | SystemPromptMode
}

export interface AgentDescriptor {
  kind: AgentKind
  label: string
  install_command: string
  capabilities: AgentCapabilities
  runtime: AgentRuntimeInfo
}

export interface AgentOneMeta {
  message_id?: string
  block_index?: number
  parent_tool_use_id?: string | null
  client_message_id?: string | null
  tool_kind?: ToolKind
  partial_json_delta?: string
  output_delta?: string
}

export interface AgentRuntimeInfo {
  unavailable_reason: string | null
  models: ModelOption[]
  groups: OptionGroup[]
  default_cwd: string
  defaults: ThreadOptions
  commands: SlashCommandInfo[]
}

export interface BackgroundTask {
  task_id: string
  task_type: string
  description: string
  ambient: boolean
}

export interface ContextCategory {
  name: string
  tokens: number
}

export interface ContextUsage {
  total_tokens: number
  max_tokens: number
  categories: ContextCategory[]
  auto_compact_threshold_tokens: number | null
}

export interface ImageBlock {
  type: 'image'
  media_type: ImageMediaType
  'data_base64': string
}

export interface InteractionRequest {
  request_id: string
  created_at: string
  payload: InteractionPayload
}

export interface EventMeta {
  'agent-one'?: AgentOneMeta
}

export interface ModelConfig {
  enabled: boolean
  base_url: string
  api_key: string
  model: string
}

export interface ModelOption {
  id: string
  label: string
  description: string | null
  default?: boolean
}

export interface OptionChoice {
  value: string
  label: string
  description: string | null
}

export interface OptionGroup {
  id: string
  label: string
  options: OptionChoice[]
  placement?: OptionPlacement
}

export interface PermissionPayload {
  kind: 'permission'
  tool_use_id: string
  tool_name: string
  tool_kind: ToolKind
  tool_input: Record<string, unknown>
  suggestions: PermissionSuggestion[]
}

export interface PermissionSuggestion {
  rule: string
  scope: RememberScope
}

export interface PlanPayload {
  kind: 'plan'
  plan_markdown: string
}

export interface Question {
  id: string
  prompt: string
  options: QuestionOption[]
  multi_select: boolean
}

export interface QuestionAnswer {
  question_id: string
  answers: string[]
}

export interface QuestionOption {
  label: string
  description: string | null
}

export interface QuestionPayload {
  kind: 'question'
  questions: Question[]
}

export interface RunningTurn {
  client_message_id: string
  started_at: string
  usage: Usage | null
}

export interface SlashCommandInfo {
  name: string
  description: string
  argument_hint: string
}

export interface SystemPrompt {
  text: string
  mode: SystemPromptMode
}

export interface TextBlock {
  type: 'text'
  text: string
}

export interface ThinkingBlock {
  type: 'thinking'
  text: string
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

export interface ThreadOptions {
  model: string | null
  settings: Record<string, string>
}

export interface ThreadSummary {
  thread_id: string
  agent_kind: AgentKind
  title: string | null
  cwd: string
  directory: string
  worktree: string
  branch: string
  directory_missing: boolean
  worktree_missing: boolean
  updated_at: string
  run_state: RunState
  options: ThreadOptions
}

export interface DirectorySummary {
  path: string
  updated_at: string
  thread_count: number
  worktree_count: number
  missing: boolean
}

export interface DirectoryList {
  directories: DirectorySummary[]
  next_cursor: string | null
}

export interface WorktreeSummary {
  path: string
  branch: string
  main: boolean
  updated_at: string
  thread_count: number
  missing: boolean
}

export interface WorktreeList {
  worktrees: WorktreeSummary[]
}

export interface SyncResult {
  threads: number
  directories: number
}

export interface ToolCallContent {
  type: 'content' | 'diff' | 'terminal'
  content?: UpdateContent
  path?: string
  oldText?: string | null
  newText?: string
  terminalId?: string
}

export interface ToolResultBlock {
  type: 'tool_result'
  tool_use_id: string
  content: ContentBlock[]
  is_error: boolean
}

export interface ToolUseBlock {
  type: 'tool_use'
  id: string
  name: string
  tool_kind: ToolKind
  input: Record<string, unknown>
}

export interface TranscriptPage {
  entries: TranscriptEntry[]
  next_cursor: string | null
}

export interface TurnSummary {
  status: TurnStatus
  usage: Usage | null
  cost_usd: number | null
  started_at: string
  finished_at: string
}

export interface UpdateContent {
  type: 'text' | 'image'
  text?: string
  data?: string
  mimeType?: string
}

export interface Usage {
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number | null
}

export interface WorkspaceSettings {
  locale: '' | Locale
  system_prompt: SystemPrompt
  model: ModelConfig
  show_deleted_directories: boolean
}

export type ContentBlock = ImageBlock | TextBlock | ThinkingBlock | ToolResultBlock | ToolUseBlock
export type UserBlock = ImageBlock | TextBlock

export type TranscriptEntry = Extract<ServerEvent, { type: 'user_message' | 'assistant_message' | 'tool_call_update' | 'context_boundary' | 'background_task_finished' }>

export type ServerEvent =
  | (EventBase & { type: 'thread_updated'; summary: ThreadSummary })
  | (EventBase & { type: 'thread_deleted' })
  | (EventBase & { type: 'context_usage'; usage: ContextUsage })
  | (EventBase & { type: 'turn_started'; client_message_id: string; started_at: string })
  | (EventBase & { type: 'turn_usage'; client_message_id: string; usage: Usage })
  | (EventBase & { type: 'turn_finished'; client_message_id: string; summary: TurnSummary })
  | (EventBase & { type: 'user_message'; message_id: string; blocks: UserBlock[]; client_message_id: string | null; parent_tool_use_id: string | null })
  | (EventBase & { type: 'assistant_message'; message_id: string; blocks: ContentBlock[]; parent_tool_use_id: string | null })
  | (EventBase & { type: 'user_message_chunk'; content: UpdateContent; _meta?: EventMeta })
  | (EventBase & { type: 'agent_message_chunk'; content: UpdateContent; _meta?: EventMeta })
  | (EventBase & { type: 'agent_thought_chunk'; content: UpdateContent; _meta?: EventMeta })
  | (EventBase & { type: 'tool_call'; toolCallId: string; title: string; kind?: string; status?: ToolCallStatus; content?: ToolCallContent[]; rawInput?: Record<string, unknown>; rawOutput?: unknown; _meta?: EventMeta })
  | (EventBase & { type: 'tool_call_update'; toolCallId: string; title?: string; kind?: string; status?: ToolCallStatus; content?: ToolCallContent[]; rawInput?: Record<string, unknown>; rawOutput?: unknown; _meta?: EventMeta })
  | (EventBase & { type: 'interaction_request'; request: InteractionRequest })
  | (EventBase & { type: 'interaction_resolved'; request_id: string; decision: InteractionDecision | null })
  | (EventBase & { type: 'context_boundary'; reason: ContextBoundaryReason; tokens_before: number | null })
  | (EventBase & { type: 'background_tasks'; tasks: BackgroundTask[] })
  | (EventBase & { type: 'background_task_finished'; task_id: string; status: TaskStatus; summary: string })
  | (EventBase & { type: 'notice'; kind: NoticeKind; message: string })
  | (EventBase & { type: 'error'; code: StreamErrorCode; message: string; fatal: boolean })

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

export type InteractionPayload = PermissionPayload | QuestionPayload | PlanPayload

export type ClientCommand =
  | { type: 'prompt'; client_message_id: string; text: string; images?: ImageBlock[] }
  | { type: 'interrupt' }
  | { type: 'steer'; text: string }
  | { type: 'set_options'; options: Partial<ThreadOptions> }
  | { type: 'interaction_response'; request_id: string; decision: InteractionDecision }
  | { type: 'stop_task'; task_id: string }

export type InteractionDecision =
  | { type: 'allow'; updated_input?: Record<string, unknown>; remember?: PermissionSuggestion }
  | { type: 'deny'; message?: string; interrupt?: boolean }
  | { type: 'answer'; answers: { question_id: string; answers: string[] }[] }

export interface CreateThread {
  agent_kind: AgentKind
  cwd?: string
  options?: Partial<ThreadOptions>
}

/** A thread whose harness is doing work of its own: starting up or mid-turn. */
export function isWorking(state: RunState): boolean {
  return state === 'running' || state === 'starting'
}

export function agentOneMeta(event: { _meta?: EventMeta }): AgentOneMeta {
  return event._meta?.['agent-one'] ?? {}
}
