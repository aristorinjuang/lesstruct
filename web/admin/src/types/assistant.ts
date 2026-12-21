/**
 * Shapes of the assistant API (`/api/v1/assistant`), mirroring the Go
 * domain types in `modules/assistant/domain/types.go`. JSON payloads the
 * server stores as raw JSON (changes, preview, result, follow-ups) arrive
 * parsed, so they are `unknown` here and narrowed at render time.
 */

export type MessageRole = 'owner' | 'assistant'
export type MessageState = 'pending' | 'running' | 'complete' | 'failed' | 'stopped'
export type ProposalState =
  | 'proposed'
  | 'applying'
  | 'applied'
  | 'failed'
  | 'rejected'
  | 'undone'
export type ProposalRisk = 'low' | 'medium' | 'high'
export type FollowUpAction = 'activate' | 'undo' | 'retry'

export interface Conversation {
  id: number
  ownerId: number
  title: string
  status: string
  createdAt: string
  updatedAt: string
  lastMessageAt: string
  lastSeq: number
  /** List-only: a turn or apply is running in this conversation. */
  running?: boolean
  /** List-only: a proposal is waiting in this conversation. */
  pending?: boolean
}

export interface TraceEntry {
  kind: string
  tool?: string
  text: string
  at?: string
  durationMs?: number
  status?: string
}

export interface Message {
  id: number
  conversationId: number
  role: MessageRole | string
  text: string
  state: MessageState | string
  pageContext?: string
  trace?: TraceEntry[]
  errorCode?: string
  errorMessage?: string
  promptTokens: number
  completionTokens: number
  clientMessageId?: string
  context?: unknown
  createdAt: string
  /** Local-only: the optimistic copy has not been acknowledged yet. */
  sending?: boolean
  /** Local-only: sending failed and the message can be retried. */
  sendFailed?: boolean
  /** Local-only: queued offline; it sends itself when the connection returns. */
  queued?: boolean
}

export interface ProposalFollowUp {
  action: string
  label?: string
  [key: string]: unknown
}

export interface Proposal {
  id: number
  conversationId: number
  messageId: number
  kind: string
  title: string
  summary?: string
  changes?: unknown
  preview?: unknown
  risk?: ProposalRisk | string
  state: ProposalState | string
  /** Live apply stage while `state` is `applying` (transient, not stored). */
  stage?: string
  arguments?: unknown
  fingerprint?: string
  jobId?: string
  result?: unknown
  undo?: unknown
  followups?: ProposalFollowUp[] | unknown
  confirmedBy: number
  errorCode?: string
  errorMessage?: string
  createdAt: string
  decidedAt: string
  appliedAt: string
  /** Local-only: a confirm answered `stale_proposal` for this card. */
  localStale?: boolean
}

export interface AssistantEvent {
  seq: number
  conversationId: number
  type: string
  payload?: unknown
  createdAt?: string
}

export interface SiteBrief {
  business?: string
  audience?: string
  tone?: string
  look?: string
  mustHave?: string
  avoid?: string
}

export interface AssistantStatus {
  enabled: boolean
  maxReadRounds: number
  maxContextMessages: number
  dailyTokens: number
  todayTokens: number
  pendingProposals: number
  hasSiteBrief: boolean
  maxConversationsPerUser: number
  sendsPerMinute: number
}

export interface ConversationDetail {
  conversation: Conversation
  messages: Message[]
  proposals: Proposal[]
  lastSeq: number
  /** True while an earlier message page exists behind `before`. */
  hasMore: boolean
}

export interface SendMessageResponse {
  message: Message
  ownerMessage: Message
  proposal?: Proposal
  jobId?: string
}

export interface ConfirmResponse {
  proposal: Proposal
  jobId?: string
}

export interface ThreadState {
  conversation: Conversation | null
  messages: Message[]
  proposals: Proposal[]
  lastSeq: number
  loaded: boolean
  /** True while an earlier message page can still be loaded. */
  hasMore?: boolean
  /** Local-only: an earlier page is being fetched. */
  loadingEarlier?: boolean
}
