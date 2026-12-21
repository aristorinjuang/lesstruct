import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import api from '@/utils/request'
import { useAuth } from '@/composables/useAuth'
import type {
  AssistantEvent,
  AssistantStatus,
  Conversation,
  ConversationDetail,
  FollowUpAction,
  Message,
  Proposal,
  SendMessageResponse,
  SiteBrief,
  ThreadState,
} from '@/types/assistant'
import { isRecord } from '@/utils/assistant'
import { assistantStrings } from '@/utils/assistantStrings'

const BASE = '/api/v1/assistant'
const DRAFTS_KEY = 'lesstruct_assistant_drafts'
const QUEUE_KEY = 'lesstruct_assistant_queue'
const LAST_OPENED_KEY = 'lesstruct_assistant_last_opened'
const MAX_MESSAGE_CHARS = 8000
/** Delay before a rate-limited (429) queued send flushes itself: one
 *  send window (the server limits sends per minute), so a refused send
 *  retries on its own instead of waiting for a poll, a reconnect or
 *  the owner's next message — none of which may ever come. */
export const QUEUED_FLUSH_DELAY_MS = 60000

export type ConnectionState = 'idle' | 'connecting' | 'live' | 'reconnecting' | 'polling' | 'offline'

export interface QueuedSend {
  conversationId: number
  text: string
  pageContext?: string
  clientMessageId: string
}

function loadDrafts(key: string): Record<number, string> {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, string>
    const out: Record<number, string> = {}
    for (const [entryKey, value] of Object.entries(parsed)) {
      const id = Number(entryKey)
      if (Number.isFinite(id) && typeof value === 'string') out[id] = value
    }
    return out
  } catch {
    return {}
  }
}

function persistDrafts(drafts: Record<number, string>, key: string) {
  try {
    localStorage.setItem(key, JSON.stringify(drafts))
  } catch {
    // Storage unavailable: drafts live in memory only.
  }
}

function loadQueuedSends(key: string): QueuedSend[] {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return []
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed)) return []
    const out: QueuedSend[] = []
    for (const item of parsed) {
      if (!isRecord(item)) continue
      if (
        typeof item.conversationId === 'number' &&
        typeof item.text === 'string' &&
        typeof item.clientMessageId === 'string' &&
        item.clientMessageId
      ) {
        out.push({
          conversationId: item.conversationId,
          text: item.text,
          pageContext: typeof item.pageContext === 'string' ? item.pageContext : undefined,
          clientMessageId: item.clientMessageId,
        })
      }
    }
    return out
  } catch {
    return []
  }
}

function persistQueuedSends(queue: QueuedSend[], key: string) {
  try {
    localStorage.setItem(key, JSON.stringify(queue))
  } catch {
    // Storage unavailable: the queue lives in memory only.
  }
}

let localMessageSeq = 0

/**
 * Progress rank of a proposal state. Only terminal states rank above
 * proposed/applying: the server legitimately moves applying back to
 * proposed when the apply job cannot be enqueued, and that revert must
 * land instead of leaving the card applying forever. The way back
 * from failed is a retry: PrepareRetry publishes applying before the
 * follow-up answers, so streamed/polled applying replaces failed (or
 * the card keeps live Retry/Dismiss buttons answering 400/409 for the
 * whole retried run). The one snapshot that must NOT regress a
 * terminal state is the confirm 202: it carries the applying snapshot
 * from enqueue time, and when the job already failed fast (its event
 * consumed) letting it land parks the starting tab on
 * applying-with-no-stage ("Queued") forever — confirmProposal passes
 * strictRank to refuse exactly that.
 */
function proposalStateRank(state: string): number {
  switch (state) {
    case 'proposed':
    case 'applying':
      return 0
    case 'applied':
    case 'failed':
    case 'undone':
    case 'rejected':
      return 2
    default:
      return 0
  }
}

/** Progress rank of a message state; terminal states share the top rank. */
function messageStateRank(state: string): number {
  switch (state) {
    case 'pending':
      return 0
    case 'running':
      return 1
    case 'complete':
    case 'failed':
    case 'stopped':
      return 2
    default:
      return 0
  }
}

export function newClientMessageId(): string {
  localMessageSeq += 1
  return `web-${Date.now()}-${localMessageSeq}`
}

/** Storage key remembering one user's last opened conversation. */
export function lastOpenedKey(userId: string | number | null | undefined): string {
  return `${LAST_OPENED_KEY}:${userId ?? 'anon'}`
}

export const useAssistantStore = defineStore('assistant', () => {
  // Drafts and the offline queue are per user: another admin signing
  // in on the same browser must never see (or flush) a previous
  // user's queued send, which the server would refuse as not theirs.
  const auth = useAuth()
  const userId = auth.userId ?? computed(() => null)
  function draftsKey(): string {
    return `${DRAFTS_KEY}:${userId.value ?? 'anon'}`
  }
  function queueKey(): string {
    return `${QUEUE_KEY}:${userId.value ?? 'anon'}`
  }
  function rememberLastOpened(conversationId: number) {
    try {
      localStorage.setItem(lastOpenedKey(userId.value), String(conversationId))
    } catch {
      // Storage unavailable: the dock falls back to the newest thread.
    }
  }
  function lastOpenedConversationId(): number | null {
    try {
      const raw = localStorage.getItem(lastOpenedKey(userId.value))
      const id = raw ? Number(raw) : Number.NaN
      return Number.isFinite(id) && id > 0 ? id : null
    } catch {
      return null
    }
  }
  const status = ref<AssistantStatus | null>(null)
  const conversations = ref<Conversation[]>([])
  const threads = ref<Record<number, ThreadState>>({})
  const activeConversationId = ref<number | null>(null)
  const drafts = ref<Record<number, string>>(loadDrafts(draftsKey()))
  const connection = ref<ConnectionState>('idle')
  const offlineQueue = ref<QueuedSend[]>(loadQueuedSends(queueKey()))
  // One flush at a time: sendMessage flushes on success, so a flush
  // that posts through sendMessage would otherwise re-enter and post
  // the items it just re-queued for the next turn.
  let flushingOfflineQueue = false
  // The pending timer that re-flushes a queue a 429 left behind.
  let queueFlushTimer: ReturnType<typeof setTimeout> | null = null
  const brief = ref<SiteBrief>({})
  const briefExists = ref(false)
  const briefLoaded = ref(false)
  const error = ref<Error | null>(null)
  // A context handed over from another surface (a comment to reply
  // to): the dock thread shows it as the composer chip and sends it
  // as the message's page context. One-shot: sending or removing
  // the chip clears it.
  const pendingContextLabel = ref<string | null>(null)
  // Bumped to ask the dock to open (comment reply, dashboard card).
  // The dock owns the open state; this is only the request.
  const dockOpenSignal = ref(0)

  watch(userId, () => {
    drafts.value = loadDrafts(draftsKey())
    offlineQueue.value = loadQueuedSends(queueKey())
    // Logout/login does not reload the page, so the previous user's
    // threads would otherwise drive the badge/pulse and could be
    // picked as the active conversation before the new user's list
    // lands. Drop every per-user cache; it reloads from the server.
    threads.value = {}
    conversations.value = []
    activeConversationId.value = null
    status.value = null
    brief.value = {}
    briefExists.value = false
    briefLoaded.value = false
    pendingContextLabel.value = null
  })

  const enabled = computed(() => status.value?.enabled === true)
  // Archived threads keep their rows (the history can show and
  // unarchive them), but their proposals must not count toward the
  // badge or the running pulse: with no visible card left, those
  // counts would never return to zero.
  function threadArchived(conversationId: number, thread: ThreadState): boolean {
    if (thread.conversation?.status === 'archived') return true
    return conversations.value.some((c) => c.id === conversationId && c.status === 'archived')
  }
  const pendingProposals = computed(() => {
    let count = 0
    for (const [key, thread] of Object.entries(threads.value)) {
      if (threadArchived(Number(key), thread)) continue
      for (const p of thread.proposals) {
        if (p.state === 'proposed') count += 1
      }
    }
    return Math.max(count, status.value?.pendingProposals ?? 0)
  })
  const runningConversationIds = computed(() => {
    const ids = new Set<number>()
    // The list DTO flags threads running elsewhere (never opened in
    // this tab); a locally loaded thread below is fresher, so its
    // flag wins over the list copy.
    for (const c of conversations.value) {
      if (c.running && c.status !== 'archived' && !threads.value[c.id]?.loaded) ids.add(c.id)
    }
    for (const [key, thread] of Object.entries(threads.value)) {
      if (threadArchived(Number(key), thread)) continue
      const running = thread.messages.some(
        (m) => m.role === 'assistant' && (m.state === 'pending' || m.state === 'running'),
      ) || thread.proposals.some((p) => p.state === 'applying')
      if (running) ids.add(Number(key))
    }
    return ids
  })
  const anyRunning = computed(() => runningConversationIds.value.size > 0)
  const pendingConversationIds = computed(() => {
    const ids = new Set<number>()
    for (const c of conversations.value) {
      if (c.pending && c.status !== 'archived' && !threads.value[c.id]?.loaded) ids.add(c.id)
    }
    for (const [key, thread] of Object.entries(threads.value)) {
      if (threadArchived(Number(key), thread)) continue
      if (thread.proposals.some((p) => p.state === 'proposed')) ids.add(Number(key))
    }
    return ids
  })

  function threadFor(conversationId: number): ThreadState {
    let thread = threads.value[conversationId]
    if (!thread) {
      threads.value = {
        ...threads.value,
        [conversationId]: {
          conversation: null, messages: [], proposals: [], lastSeq: 0, loaded: false, hasMore: false,
        },
      }
      // Return the reactive proxy, not the raw object just stored:
      // mutations through the raw reference would not trigger updates.
      thread = threads.value[conversationId] as ThreadState
    }
    return thread
  }

  function requestAssistantDock() {
    dockOpenSignal.value += 1
  }

  function requestCommentReply(comment: { id?: number }) {
    // Only the comment's identity (its id) rides the context, never
    // its text or author: both are visitor-chosen, so they stay out
    // of the prompt and the model reads the comment itself through
    // comment.list.
    const label = assistantStrings.commentContext(comment.id)
    if (pendingContextLabel.value !== label) {
      pendingContextLabel.value = label
    }
    // Always bump, even when the chip is already in place: the dock
    // may not be mounted yet (lazy load) to see the first signal, and
    // the dock zeroes the signal once it handles it.
    requestAssistantDock()
  }

  function clearPendingContext() {
    pendingContextLabel.value = null
  }

  function setDraft(conversationId: number, text: string) {
    drafts.value = { ...drafts.value, [conversationId]: text }
    persistDrafts(drafts.value, draftsKey())
  }

  function draftFor(conversationId: number): string {
    return drafts.value[conversationId] ?? ''
  }

  function setOfflineQueue(next: QueuedSend[]) {
    offlineQueue.value = next
    persistQueuedSends(next, queueKey())
  }

  /**
   * Show a queued send as its bubble again after a reload or a thread
   * snapshot replaced the local messages: the queue entry is the only
   * copy left until its flush lands on the server.
   */
  function restoreQueuedMessages(conversationId: number) {
    const thread = threadFor(conversationId)
    for (const [index, item] of offlineQueue.value.entries()) {
      if (item.conversationId !== conversationId) continue
      if (thread.messages.some((m) => m.clientMessageId === item.clientMessageId)) continue
      thread.messages = [
        ...thread.messages,
        {
          id: -(index + 1),
          conversationId,
          role: 'owner',
          text: item.text,
          state: 'pending',
          pageContext: item.pageContext,
          promptTokens: 0,
          completionTokens: 0,
          clientMessageId: item.clientMessageId,
          createdAt: new Date().toISOString(),
          queued: true,
        },
      ]
    }
  }

  async function loadStatus(): Promise<AssistantStatus | null> {
    try {
      const response = await api.get<{ data: AssistantStatus }>(`${BASE}`)
      status.value = response.data.data
      return status.value
    } catch (err) {
      error.value = err as Error
      return null
    }
  }

  async function loadBrief(): Promise<void> {
    try {
      const response = await api.get<{ data: { exists: boolean; brief: SiteBrief } }>(
        `${BASE}/site-brief`,
      )
      briefExists.value = response.data.data.exists
      brief.value = response.data.data.brief ?? {}
      if (status.value && briefExists.value) {
        status.value = { ...status.value, hasSiteBrief: true }
      }
    } catch {
      // The brief card simply stays hidden.
    } finally {
      briefLoaded.value = true
    }
  }

  async function saveBrief(next: SiteBrief): Promise<void> {
    const response = await api.put<{ data: { exists: boolean; brief: SiteBrief } }>(
      `${BASE}/site-brief`,
      { ...next } as unknown as Record<string, unknown>,
    )
    briefExists.value = response.data.data.exists
    brief.value = response.data.data.brief ?? {}
    briefLoaded.value = true
    if (status.value) status.value = { ...status.value, hasSiteBrief: briefExists.value }
  }

  async function loadConversations(): Promise<Conversation[]> {
    const response = await api.get<{ data: Conversation[] }>(`${BASE}/conversations`)
    // Archived rows stay in the list: the history hides them behind
    // its Archived toggle, where they can be unarchived. Dropping
    // them here would strand their waiting proposals forever.
    const list = Array.isArray(response.data.data) ? response.data.data : []
    conversations.value = list
    return list
  }

  let createInFlight: Promise<Conversation> | null = null

  function createConversation(title = ''): Promise<Conversation> {
    // A fast close/reopen or a double tap on "+" must not spend two
    // empty conversations: coalesce concurrent creates into one.
    if (createInFlight) return createInFlight
    createInFlight = (async () => {
      try {
        const response = await api.post<{ data: Conversation }>(
          `${BASE}/conversations`,
          title ? { title } : {},
        )
        const conversation = response.data.data
        conversations.value = [conversation, ...conversations.value]
        activeConversationId.value = conversation.id
        threadFor(conversation.id)
        return conversation
      } finally {
        createInFlight = null
      }
    })()
    return createInFlight
  }

  function upsertConversation(conversation: Conversation) {
    const index = conversations.value.findIndex((c) => c.id === conversation.id)
    if (index >= 0) {
      conversations.value = conversations.value.map((c, i) => (i === index ? conversation : c))
    } else {
      conversations.value = [conversation, ...conversations.value]
    }
    const thread = threads.value[conversation.id]
    if (thread) thread.conversation = conversation
  }

  function upsertMessage(thread: ThreadState, message: Message) {
    const byId = thread.messages.findIndex((m) => m.id === message.id)
    if (byId >= 0) {
      // A fast turn can complete over the stream before the send
      // response (a pending snapshot) lands; never regress state.
      if (messageStateRank(message.state) < messageStateRank(thread.messages[byId]?.state ?? '')) {
        return
      }
      thread.messages = thread.messages.map((m, i) => (i === byId ? message : m))
      return
    }
    if (message.clientMessageId) {
      const byClient = thread.messages.findIndex(
        (m) => m.clientMessageId === message.clientMessageId,
      )
      if (byClient >= 0) {
        thread.messages = thread.messages.map((m, i) => (i === byClient ? message : m))
        return
      }
    }
    thread.messages = [...thread.messages, message]
  }

  function upsertProposal(
    thread: ThreadState,
    proposal: Proposal,
    opts: { allowRegress?: boolean; strictRank?: boolean } = {},
  ) {
    const index = thread.proposals.findIndex((p) => p.id === proposal.id)
    if (index >= 0) {
      // As with messages, a slow response must not regress a proposal
      // that already reached a terminal state: applied always sticks,
      // and failed sticks too — except for a retry's applying, which
      // the server publishes before its 202 (see the rank note). The
      // confirm 202 (strictRank) is the one snapshot refused that
      // exception: it is stale by construction.
      const existingState = thread.proposals[index]?.state ?? ''
      const retryApplying =
        !opts.strictRank && existingState === 'failed' && proposal.state === 'applying'
      if (
        !opts.allowRegress &&
        !retryApplying &&
        proposalStateRank(proposal.state) < proposalStateRank(existingState)
      ) {
        return
      }
      // A locally stale proposal stays stale across polls/reopens while
      // the server still has it proposed; only a server decision clears it.
      // A late confirm/poll response carries no live `stage`; keep the
      // streamed one instead of falling back to Queued.
      const existing = thread.proposals[index]
      const carried = {
        ...proposal,
        ...(existing?.localStale && proposal.state === 'proposed' ? { localStale: true } : {}),
        ...(proposal.state === 'applying' && !proposal.stage && existing?.stage
          ? { stage: existing.stage }
          : {}),
      }
      thread.proposals = thread.proposals.map((p, i) => (i === index ? carried : p))
    } else {
      thread.proposals = [...thread.proposals, proposal].sort((a, b) => a.id - b.id)
    }
  }

  /** Apply one stored event in seq order; duplicates are dropped. */
  function applyEvent(conversationId: number, event: { seq: number; type: string; payload?: unknown }) {
    const thread = threadFor(conversationId)
    if (event.seq > 0 && event.seq <= thread.lastSeq && event.type !== 'hello') {
      return
    }
    if (event.seq > thread.lastSeq) thread.lastSeq = event.seq
    const payload = event.payload
    switch (event.type) {
      case 'hello': {
        // The server sends hello before replaying events after `after`;
        // raising lastSeq to the server's value here would drop every
        // replayed event as a duplicate. The replayed events (and the
        // generic seq advance above) move lastSeq themselves.
        break
      }
      case 'message.upserted':
      case 'message.updated': {
        if (isRecord(payload)) upsertMessage(thread, payload as unknown as Message)
        break
      }
      case 'message.delta': {
        if (isRecord(payload) && typeof payload.messageId === 'number' && typeof payload.text === 'string') {
          const index = thread.messages.findIndex((m) => m.id === payload.messageId)
          if (index >= 0) {
            thread.messages = thread.messages.map((m, i) =>
              i === index ? { ...m, text: payload.text as string } : m,
            )
          }
        }
        break
      }
      case 'trace.added': {
        if (isRecord(payload) && typeof payload.messageId === 'number' && isRecord(payload.trace)) {
          const entry = payload.trace as unknown as { kind: string; tool?: string; text: string; at?: string }
          const index = thread.messages.findIndex((m) => m.id === payload.messageId)
          if (index >= 0) {
            const existing = thread.messages[index]?.trace ?? []
            const duplicate = existing.some(
              (t) =>
                t.kind === entry.kind && t.tool === entry.tool && t.text === entry.text && t.at === entry.at,
            )
            if (!duplicate) {
              thread.messages = thread.messages.map((m, i) =>
                i === index
                  ? {
                      ...m,
                      // A read round's lead-in was shown as a status
                      // line, not the reply: clear it when the tool
                      // trace lands instead of leaving it as text
                      // until round two's first delta.
                      ...(entry.kind === 'tool' ? { text: '' } : {}),
                      trace: [...existing, entry],
                    }
                  : m,
              )
            }
          }
        }
        break
      }
      case 'proposal.upserted': {
        if (isRecord(payload)) upsertProposal(thread, payload as unknown as Proposal)
        break
      }
      case 'conversation.updated': {
        if (isRecord(payload)) upsertConversation(payload as unknown as Conversation)
        break
      }
      case 'error': {
        if (isRecord(payload) && typeof payload.messageId === 'number') {
          const index = thread.messages.findIndex((m) => m.id === payload.messageId)
          if (index >= 0) {
            thread.messages = thread.messages.map((m, i) =>
              i === index
                ? {
                    ...m,
                    state: 'failed',
                    errorCode: String(payload.code ?? m.errorCode ?? ''),
                    errorMessage: String(payload.message ?? m.errorMessage ?? ''),
                  }
                : m,
            )
          }
        }
        break
      }
      default:
        break
    }
    // A turn that just ended releases the next queued send for this
    // conversation at once; without this the second queued message
    // waits for a stream reconnect, a poll, or a reopen.
    if (
      (event.type === 'message.updated' || event.type === 'error') &&
      offlineQueue.value.length > 0 &&
      !thread.messages.some(
        (m) => m.role === 'assistant' && (m.state === 'pending' || m.state === 'running'),
      )
    ) {
      void flushOfflineQueue().catch(() => undefined)
    }
  }

  function applyEvents(conversationId: number, events: AssistantEvent[]) {
    for (const event of events) {
      applyEvent(conversationId, { seq: event.seq, type: event.type, payload: event.payload })
    }
  }

  async function openConversation(conversationId: number): Promise<ThreadState> {
    activeConversationId.value = conversationId
    rememberLastOpened(conversationId)
    const thread = threadFor(conversationId)
    // Mark unloaded while the snapshot loads: the stream then resumes
    // after the snapshot's seq instead of replaying from the cached
    // one, and the away banner re-checks against fresh proposals.
    thread.loaded = false
    const response = await api.get<{ data: ConversationDetail }>(
      `${BASE}/conversations/${conversationId}`,
    )
    const detail = response.data.data
    thread.conversation = detail.conversation
    // A slow detail load must not overwrite newer streamed state: if
    // events advanced past the snapshot's seq while it was in flight,
    // the thread already reflects (or is ahead of) the snapshot.
    if (thread.lastSeq <= (detail.lastSeq ?? 0)) {
      // Local bubbles the server has not acknowledged yet (in flight,
      // queued or failed) survive the snapshot: replacing the list
      // outright would make an unsent message vanish on reopen.
      const serverClientIds = new Set(
        (detail.messages ?? []).map((m) => m.clientMessageId).filter((id) => !!id),
      )
      const localOnly = thread.messages.filter(
        (m) =>
          !!m.clientMessageId &&
          (m.sending || m.queued || m.sendFailed) &&
          !serverClientIds.has(m.clientMessageId),
      )
      thread.messages = [...(detail.messages ?? []), ...localOnly]
      thread.hasMore = detail.hasMore ?? false
      const staleIds = new Set(
        thread.proposals.filter((p) => p.localStale && p.state === 'proposed').map((p) => p.id),
      )
      thread.proposals = [...(detail.proposals ?? [])]
        .map((p) => (staleIds.has(p.id) && p.state === 'proposed' ? { ...p, localStale: true } : p))
        .sort((a, b) => a.id - b.id)
    }
    thread.lastSeq = Math.max(thread.lastSeq, detail.lastSeq ?? 0)
    thread.loaded = true
    restoreQueuedMessages(conversationId)
    if (detail.conversation) upsertConversation(detail.conversation)
    return thread
  }

  /**
   * Load the page before the oldest loaded message and prepend it.
   * No-op without an earlier page, while a page is already loading,
   * or before any server message is loaded.
   */
  async function loadEarlierMessages(conversationId: number): Promise<void> {
    const thread = threadFor(conversationId)
    if (!thread.hasMore || thread.loadingEarlier) return
    const oldest = thread.messages.find((m) => m.id > 0)
    if (!oldest) return
    thread.loadingEarlier = true
    try {
      const response = await api.get<{ data: ConversationDetail }>(
        `${BASE}/conversations/${conversationId}`,
        { params: { before: oldest.id } },
      )
      const detail = response.data.data
      const known = new Set(thread.messages.map((m) => m.id))
      const earlier = (detail.messages ?? []).filter((m) => !known.has(m.id))
      thread.messages = [...earlier, ...thread.messages]
      thread.hasMore = detail.hasMore ?? false
      for (const proposal of detail.proposals ?? []) upsertProposal(thread, proposal)
      // No lastSeq move: the ?before= reply carries the conversation's
      // current lastSeq with no events, and raising the resume point
      // here would make applyEvent drop in-flight/replayed events.
    } finally {
      thread.loadingEarlier = false
    }
  }

  /** Polling fallback: refresh one thread from its last seen seq. */
  async function pollThread(conversationId: number): Promise<void> {
    const thread = threadFor(conversationId)
    const response = await api.get<{
      data: { messages: Message[]; events: AssistantEvent[]; lastSeq: number; hasMore?: boolean }
    }>(`${BASE}/conversations/${conversationId}/messages`, {
      params: { after: thread.lastSeq },
    })
    const data = response.data.data
    for (const message of data.messages ?? []) {
      // A polling reply carries the newest message page (like the
      // conversation detail); the optimistic local copies are
      // replaced by their server ids via clientMessageId, and any
      // genuinely new message belongs at the end.
      upsertMessage(thread, message)
    }
    applyEvents(conversationId, data.events ?? [])
    if (typeof data.lastSeq === 'number' && data.lastSeq > thread.lastSeq) {
      thread.lastSeq = data.lastSeq
    }
    // Proposals ride their own endpoint; refresh them so applying and
    // applied states land even when no event was replayed.
    try {
      const proposalsResponse = await api.get<{ data: Proposal[] }>(`${BASE}/proposals`, {
        params: { conversationId },
      })
      const list = Array.isArray(proposalsResponse.data.data) ? proposalsResponse.data.data : []
      for (const proposal of list) upsertProposal(thread, proposal)
    } catch {
      // Events already applied; the next poll retries.
    }
    await loadStatus().catch(() => undefined)
    // A poll that got through proves the network is back: send
    // anything still queued instead of waiting for a browser event
    // or a later manual send.
    await flushOfflineQueue().catch(() => undefined)
  }

  async function ensureActiveConversation(): Promise<ThreadState> {
    if (conversations.value.length === 0) {
      await loadConversations()
    }
    const lastOpenedId = lastOpenedConversationId()
    const first =
      conversations.value.find((c) => c.id === lastOpenedId && c.status !== 'archived') ??
      conversations.value.find((c) => c.status !== 'archived')
    if (!first) {
      const created = await createConversation()
      return openConversation(created.id)
    }
    activeConversationId.value = first.id
    return openConversation(first.id)
  }

  async function newConversation(): Promise<ThreadState> {
    const created = await createConversation()
    return openConversation(created.id)
  }

  async function updateConversation(
    conversationId: number,
    patch: { title?: string; status?: string },
  ): Promise<Conversation> {
    const response = await api.patch<{ data: Conversation }>(
      `${BASE}/conversations/${conversationId}`,
      { ...patch } as unknown as Record<string, unknown>,
    )
    const conversation = response.data.data
    upsertConversation(conversation)
    await loadStatus()
    return conversation
  }

  function markLocalFailed(conversationId: number, clientMessageId: string) {
    const thread = threadFor(conversationId)
    thread.messages = thread.messages.map((m) =>
      m.clientMessageId === clientMessageId && m.role === 'owner'
        ? { ...m, sending: false, sendFailed: true, queued: false }
        : m,
    )
  }

  function markQueued(conversationId: number, clientMessageId: string) {
    const thread = threadFor(conversationId)
    thread.messages = thread.messages.map((m) =>
      m.clientMessageId === clientMessageId && m.role === 'owner'
        ? { ...m, sending: false, sendFailed: false, queued: true }
        : m,
    )
  }

  async function sendMessage(
    conversationId: number,
    text: string,
    opts: { pageContext?: string; clientMessageId?: string } = {},
  ): Promise<SendMessageResponse | null> {
    const trimmed = text.trim()
    if (!trimmed || trimmed.length > MAX_MESSAGE_CHARS) return null
    const clientMessageId = opts.clientMessageId ?? newClientMessageId()
    const thread = threadFor(conversationId)
    // The history title is the first owner message (see the history
    // spec): no acknowledged owner message before this send means this
    // send names the conversation. A queued first message still counts
    // once its flush lands, because its local copy is excluded here.
    const isFirstOwnerMessage = !thread.messages.some(
      (m) =>
        m.role === 'owner' &&
        m.clientMessageId !== clientMessageId &&
        !m.sending &&
        !m.sendFailed &&
        !m.queued,
    )
    const alreadyThere = thread.messages.some((m) => m.clientMessageId === clientMessageId)
    if (!alreadyThere) {
      const optimistic: Message = {
        id: -Date.now() - localMessageSeq,
        conversationId,
        role: 'owner',
        text: trimmed,
        state: 'pending',
        pageContext: opts.pageContext,
        promptTokens: 0,
        completionTokens: 0,
        clientMessageId,
        createdAt: new Date().toISOString(),
        sending: true,
      }
      thread.messages = [...thread.messages, optimistic]
    } else {
      thread.messages = thread.messages.map((m) =>
        m.clientMessageId === clientMessageId
          ? { ...m, sending: true, sendFailed: false, queued: false }
          : m,
      )
    }

    const offline =
      typeof navigator !== 'undefined' && navigator.onLine === false
    if (offline) {
      if (!offlineQueue.value.some((q) => q.clientMessageId === clientMessageId)) {
        setOfflineQueue([
          ...offlineQueue.value,
          { conversationId, text: trimmed, pageContext: opts.pageContext, clientMessageId },
        ])
      }
      markQueued(conversationId, clientMessageId)
      // The queue entry is persisted now and restoreQueuedMessages
      // rebuilds the bubble after a reload, so the composer copy goes:
      // keeping it would let a second Enter queue a duplicate.
      if (draftFor(conversationId) === trimmed) {
        setDraft(conversationId, '')
      }
      connection.value = 'offline'
      return null
    }

    try {
      const response = await api.post<{ data: SendMessageResponse }>(
        `${BASE}/conversations/${conversationId}/messages`,
        {
          text: trimmed,
          context: opts.pageContext ?? '',
          pageContext: opts.pageContext ?? '',
          clientMessageId,
        },
      )
      const data = response.data.data
      if (data?.ownerMessage) upsertMessage(thread, data.ownerMessage)
      if (data?.message) upsertMessage(thread, data.message)
      if (data?.proposal) upsertProposal(thread, data.proposal)
      // The optimistic copy is replaced by the server owner message
      // (matched by clientMessageId in upsertMessage); drop any stale
      // local duplicate left behind by an offline retry.
      thread.messages = thread.messages.filter(
        (m) => !(m.sending && m.clientMessageId === clientMessageId && m.id !== data?.ownerMessage?.id),
      )
      if (connection.value === 'offline') connection.value = 'idle'
      // A successful retry (clientMessageId set) lands the same way:
      // clear the draft only when it still holds the sent text, so a
      // draft typed since the failed attempt survives.
      if (draftFor(conversationId) === trimmed) {
        setDraft(conversationId, '')
      }
      if (isFirstOwnerMessage) {
        const knownTitle =
          thread.conversation?.title ??
          conversations.value.find((c) => c.id === conversationId)?.title
        if (!knownTitle || knownTitle === assistantStrings.newConversation) {
          try {
            await updateConversation(conversationId, {
              title: Array.from(trimmed).slice(0, 48).join(''),
            })
          } catch {
            // The send landed; the default title stays until a later reload.
          }
        }
      }
      await flushOfflineQueue()
      return data
    } catch (err) {
      const statusCode = (err as { statusCode?: number })?.statusCode
      const code = (err as { code?: string })?.code
      // The per-minute limiter (429 rate_limited) queues and retries
      // after the window; the daily token cap is also a 429
      // (daily_token_limit) but must NOT queue — it stays spent until
      // tomorrow, and a queued bubble retrying every minute with a
      // toast each time only makes noise.
      const rateLimited = statusCode === 429 && code !== 'daily_token_limit'
      if (!statusCode || rateLimited) {
        // Network failure or rate limiting: queue it, and arm the
        // flush timer so it sends itself once the send window rolls
        // over. The bubble says queued, not failed, because it will
        // send itself.
        markQueued(conversationId, clientMessageId)
        // The entry is persisted below, so the draft goes with it (see
        // the offline path); a kept copy would queue a duplicate.
        if (!offlineQueue.value.some((q) => q.clientMessageId === clientMessageId)) {
          setOfflineQueue([
            ...offlineQueue.value,
            { conversationId, text: trimmed, pageContext: opts.pageContext, clientMessageId },
          ])
        }
        if (draftFor(conversationId) === trimmed) {
          setDraft(conversationId, '')
        }
        if (statusCode === 429) scheduleQueueFlush()
      } else {
        markLocalFailed(conversationId, clientMessageId)
      }
      throw err
    }
  }

  /** Arm (or re-arm) the timer that flushes a 429-limited queue once
   *  the send window rolls over — the only flush trigger a rate-limited
   *  send can rely on when the panel sits idle on a live stream. */
  function scheduleQueueFlush() {
    if (queueFlushTimer !== null) clearTimeout(queueFlushTimer)
    queueFlushTimer = setTimeout(() => {
      queueFlushTimer = null
      void flushOfflineQueue().catch(() => undefined)
    }, QUEUED_FLUSH_DELAY_MS)
  }

  function clearQueueFlushTimer() {
    if (queueFlushTimer !== null) {
      clearTimeout(queueFlushTimer)
      queueFlushTimer = null
    }
  }

  async function flushOfflineQueue(): Promise<void> {
    if (flushingOfflineQueue || offlineQueue.value.length === 0) return
    flushingOfflineQueue = true
    clearQueueFlushTimer()
    try {
      // Entries leave the persisted queue one at a time, as each send
      // settles: clearing up front would leave the rest existing only
      // in this closure (their drafts are already gone), so a reload
      // mid-flush would lose them for good.
      const queued = [...offlineQueue.value]
      const removeQueued = (clientMessageId: string) => {
        setOfflineQueue(
          offlineQueue.value.filter((q) => q.clientMessageId !== clientMessageId),
        )
      }
      // One turn per conversation at a time (design §4): once a send
      // lands for a conversation — or a turn is already running there
      // locally — the rest stay queued (persisted, with their bubbles)
      // for the next flush, which every successful poll or stream
      // connect triggers. Posting them back to back would earn a 409
      // turn_in_progress for each and drop the text for good.
      const sentConversationIds = new Set<number>()
      for (const item of queued) {
        const thread = threads.value[item.conversationId]
        const turnRunning =
          thread?.messages.some(
            (m) => m.role === 'assistant' && (m.state === 'pending' || m.state === 'running'),
          ) ?? false
        if (sentConversationIds.has(item.conversationId) || turnRunning) {
          continue
        }
        try {
          const sent = await sendMessage(item.conversationId, item.text, {
            pageContext: item.pageContext,
            clientMessageId: item.clientMessageId,
          })
          // A null result means the send was re-queued offline (or
          // otherwise not sent): the entry must stay persisted, or
          // the text is lost for good.
          if (sent === null) continue
          removeQueued(item.clientMessageId)
          sentConversationIds.add(item.conversationId)
        } catch (err) {
          // A network failure (no status), rate limiting, or a turn
          // already running (possibly on another device) may send
          // itself later: the entry stays queued and persisted. Any
          // other server refusal drops the entry and restores the
          // draft below instead of retrying on its own.
          const statusCode = (err as { statusCode?: number })?.statusCode
          const code = (err as { code?: string })?.code
          // As in sendMessage: the daily token cap (429
          // daily_token_limit) is a hard refusal, not a queue — it
          // drops to the draft-restore branch below instead of
          // retrying every minute until midnight.
          const rateLimited = statusCode === 429 && code !== 'daily_token_limit'
          if (
            statusCode === undefined ||
            rateLimited ||
            statusCode === 409 ||
            code === 'turn_in_progress'
          ) {
            markQueued(item.conversationId, item.clientMessageId)
            // A rate-limited flush re-arms itself: without a timer the
            // entry would wait for a poll/reconnect/next send that may
            // never come while the panel sits idle.
            if (rateLimited) scheduleQueueFlush()
          } else {
            removeQueued(item.clientMessageId)
            // The queue entry owned the only copy of the text (the
            // draft was cleared when it queued); a server refusal
            // drops the entry, so put the text back in the composer
            // instead of losing it on reload. Append when the owner
            // has typed something since, rather than stranding the
            // refused text in a bubble that vanishes on reload.
            const currentDraft = draftFor(item.conversationId)
            if (currentDraft !== item.text) {
              setDraft(
                item.conversationId,
                currentDraft ? `${currentDraft}\n${item.text}` : item.text,
              )
            }
          }
        }
      }
    } finally {
      flushingOfflineQueue = false
    }
  }

  async function stopMessage(messageId: number): Promise<void> {
    await api.post(`${BASE}/messages/${messageId}/stop`, {})
  }

  async function confirmProposal(proposalId: number): Promise<Proposal | null> {
    const thread = Object.values(threads.value).find((t) =>
      t.proposals.some((p) => p.id === proposalId),
    )
    try {
      const response = await api.post<{ data: { proposal: Proposal } }>(
        `${BASE}/proposals/${proposalId}/confirm`,
        {},
      )
      const proposal = response.data.data.proposal
      // strictRank: this snapshot was taken at enqueue time. If the
      // job already failed (or applied) over the stream, the 202 must
      // not regress the card — see the rank note in upsertProposal.
      if (thread && proposal) upsertProposal(thread, proposal, { strictRank: true })
      await loadStatus()
      return proposal
    } catch (err) {
      const code = (err as { code?: string })?.code
      if (code === 'stale_proposal' && thread) {
        thread.proposals = thread.proposals.map((p) =>
          p.id === proposalId ? { ...p, localStale: true } : p,
        )
      }
      throw err
    }
  }

  async function rejectProposal(proposalId: number): Promise<Proposal> {
    const response = await api.post<{ data: Proposal }>(`${BASE}/proposals/${proposalId}/reject`, {})
    const proposal = response.data.data
    const thread = threadFor(proposal.conversationId)
    upsertProposal(thread, proposal)
    await loadStatus()
    return proposal
  }

  async function followUp(proposalId: number, action: FollowUpAction): Promise<Proposal | null> {
    const thread = Object.values(threads.value).find((t) =>
      t.proposals.some((p) => p.id === proposalId),
    )
    try {
      const response = await api.post<{ data: Proposal | { proposal: Proposal } }>(
        `${BASE}/proposals/${proposalId}/follow-up`,
        { action },
      )
      const payload = response.data.data as { proposal?: Proposal } | Proposal
      const proposal = 'proposal' in payload && payload.proposal ? payload.proposal : (payload as Proposal)
      if (proposal && typeof proposal.id === 'number') {
        const target = threadFor(proposal.conversationId)
        // A retry legitimately moves a failed proposal back to applying,
        // but only while the card is still failed by the time the late
        // 202 lands; a streamed applied/failed must never be undone.
        const current = target.proposals.find((p) => p.id === proposal.id)
        upsertProposal(target, proposal, {
          allowRegress: action === 'retry' && current?.state === 'failed' && proposal.state === 'applying',
        })
        // Activate/undo answer with a NEW record; the source card keeps
        // its live follow-ups/undo until the streamed/polled source
        // upsert lands (up to 10s on the polling fallback). Clear them
        // now so the consumed action cannot be clicked again.
        if (proposal.id !== proposalId) {
          target.proposals = target.proposals.map((p) =>
            p.id === proposalId ? { ...p, followups: [], undo: undefined } : p,
          )
        }
      }
      await loadStatus()
      return proposal
    } catch (err) {
      const code = (err as { code?: string })?.code
      if (code === 'stale_proposal' && thread) {
        thread.proposals = thread.proposals.map((p) =>
          p.id === proposalId ? { ...p, localStale: true } : p,
        )
      }
      throw err
    }
  }

  return {
    // State
    status,
    conversations,
    threads,
    activeConversationId,
    drafts,
    connection,
    offlineQueue,
    brief,
    briefExists,
    briefLoaded,
    error,
    // Getters
    pendingContextLabel,
    dockOpenSignal,
    enabled,
    pendingProposals,
    runningConversationIds,
    anyRunning,
    pendingConversationIds,
    // Actions
    threadFor,
    requestAssistantDock,
    requestCommentReply,
    clearPendingContext,
    setDraft,
    draftFor,
    loadStatus,
    loadBrief,
    saveBrief,
    loadConversations,
    createConversation,
    ensureActiveConversation,
    newConversation,
    updateConversation,
    openConversation,
    loadEarlierMessages,
    pollThread,
    applyEvent,
    applyEvents,
    upsertMessage,
    upsertProposal,
    sendMessage,
    flushOfflineQueue,
    stopMessage,
    confirmProposal,
    rejectProposal,
    followUp,
  }
})
