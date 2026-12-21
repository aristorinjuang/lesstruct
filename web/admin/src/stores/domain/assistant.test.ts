import { describe, it, expect, beforeEach, vi } from 'vitest'
import { nextTick, watchEffect } from 'vue'
import { setActivePinia, createPinia } from 'pinia'
import { useAssistantStore, lastOpenedKey, QUEUED_FLUSH_DELAY_MS } from './assistant'
import api from '@/utils/request'
import { clearAuth, setSession } from '@/composables/useAuth'
import type { Message } from '@/types/assistant'

vi.mock('@/utils/request', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
  },
}))

function ownerMessage(id: number, clientMessageId: string, text = 'Hi'): Message {
  return {
    id,
    conversationId: 1,
    role: 'owner',
    text,
    state: 'complete',
    promptTokens: 0,
    completionTokens: 0,
    clientMessageId,
    createdAt: '2026-12-19T00:00:00Z',
  }
}

function assistantMessage(id: number, text = 'Hello'): Message {
  return {
    id,
    conversationId: 1,
    role: 'assistant',
    text,
    state: 'complete',
    promptTokens: 3,
    completionTokens: 2,
    createdAt: '2026-12-19T00:00:01Z',
  }
}

describe('assistant store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    clearAuth()
    localStorage.clear()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
  })

  it('shows the owner message at once while sending', async () => {
    let resolvePost: (value: unknown) => void = () => undefined
    vi.mocked(api.post).mockImplementation(
      () => new Promise((resolve) => { resolvePost = resolve as never }),
    )
    const store = useAssistantStore()
    const pending = store.sendMessage(1, 'Hello there', { clientMessageId: 'c1' })
    const thread = store.threadFor(1)
    expect(thread.messages).toHaveLength(1)
    expect(thread.messages[0]?.text).toBe('Hello there')
    expect(thread.messages[0]?.sending).toBe(true)

    resolvePost({
      data: {
        data: {
          message: assistantMessage(11),
          ownerMessage: ownerMessage(10, 'c1', 'Hello there'),
        },
      },
    })
    await pending
    expect(thread.messages).toHaveLength(2)
    expect(thread.messages.some((m) => m.sending)).toBe(false)
  })

  it('does not duplicate a repeated client_message_id', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { message: assistantMessage(11), ownerMessage: ownerMessage(10, 'c1') } },
    } as never)
    const store = useAssistantStore()
    await store.sendMessage(1, 'Hi', { clientMessageId: 'c1' })
    await store.sendMessage(1, 'Hi', { clientMessageId: 'c1' })
    const owners = store.threadFor(1).messages.filter((m) => m.role === 'owner')
    expect(owners).toHaveLength(1)
  })

  it('applies events in order and drops repeats', () => {
    const store = useAssistantStore()
    store.applyEvent(1, {
      seq: 1,
      type: 'message.upserted',
      payload: assistantMessage(5, 'Hi'),
    })
    store.applyEvent(1, { seq: 1, type: 'message.upserted', payload: assistantMessage(5, 'Stale') })
    store.applyEvent(1, {
      seq: 2,
      type: 'message.delta',
      payload: { messageId: 5, text: 'Streaming…' },
    })
    const thread = store.threadFor(1)
    expect(thread.lastSeq).toBe(2)
    expect(thread.messages[0]?.text).toBe('Streaming…')
  })

  it('queues a send while offline and sends it later', async () => {
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    const store = useAssistantStore()
    store.setDraft(1, 'Later')
    await store.sendMessage(1, 'Later')
    // The persisted queue owns the text now (its bubble is rebuilt by
    // restoreQueuedMessages), so the composer copy is cleared at once.
    expect(store.draftFor(1)).toBe('')
    expect(store.offlineQueue).toHaveLength(1)
    expect(JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]')).toHaveLength(1)
    expect(api.post).not.toHaveBeenCalled()

    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    const clientMessageId = store.offlineQueue[0]?.clientMessageId ?? ''
    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          message: assistantMessage(11),
          ownerMessage: ownerMessage(10, clientMessageId, 'Later'),
        },
      },
    } as never)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    expect(store.draftFor(1)).toBe('')
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  it('flushOfflineQueue keeps the entry queued while still offline', async () => {
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    const store = useAssistantStore()
    store.setDraft(1, 'Later')
    await store.sendMessage(1, 'Later', { clientMessageId: 'off-still' })
    expect(store.offlineQueue).toHaveLength(1)
    // A flush can run regardless of online state (panel reopen,
    // thread switch, mount): a null result means the send was
    // re-queued, so the persisted entry and its bubble must stay.
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(1)
    expect(store.offlineQueue[0]?.clientMessageId).toBe('off-still')
    expect(JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]')).toHaveLength(1)
    expect(api.post).not.toHaveBeenCalled()
    const bubble = store.threadFor(1).messages.find((m) => m.clientMessageId === 'off-still')
    expect(bubble?.queued).toBe(true)
    expect(bubble?.text).toBe('Later')
    // The draft was cleared when the send queued; it stays cleared
    // while the persisted queue owns the text.
    expect(store.draftFor(1)).toBe('')
  })

  it('a queued send survives a reload and its bubble is restored on open', async () => {
    localStorage.setItem(
      'lesstruct_assistant_queue:anon',
      JSON.stringify([
        { conversationId: 1, text: 'Later', clientMessageId: 'persisted1' },
      ]),
    )
    setActivePinia(createPinia())
    const store = useAssistantStore()
    expect(store.offlineQueue).toHaveLength(1)

    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'T', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 4,
          },
          messages: [],
          proposals: [],
          lastSeq: 4,
        },
      },
    } as never)
    const thread = await store.openConversation(1)
    const bubble = thread.messages.find((m) => m.clientMessageId === 'persisted1')
    expect(bubble?.queued).toBe(true)
    expect(bubble?.text).toBe('Later')

    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          message: assistantMessage(11),
          ownerMessage: ownerMessage(10, 'persisted1', 'Later'),
        },
      },
    } as never)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    expect(JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]')).toEqual([])
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  it('openConversation keeps a queued bubble the snapshot does not know', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'snapq1' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'T', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 4,
          },
          messages: [ownerMessage(3, 'earlier')],
          proposals: [],
          lastSeq: 4,
        },
      },
    } as never)
    const thread = await store.openConversation(1)
    const bubble = thread.messages.find((m) => m.clientMessageId === 'snapq1')
    expect(bubble?.queued).toBe(true)
    expect(bubble?.text).toBe('Later')
  })

  it('a successful poll flushes the offline queue', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'Later')
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later')
    const clientMessageId = store.offlineQueue[0]?.clientMessageId ?? ''
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/messages')) {
        return { data: { data: { messages: [], events: [], lastSeq: 0 } } } as never
      }
      if (path.includes('/proposals')) {
        return { data: { data: [] } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0 } } } as never
    })
    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          message: assistantMessage(11),
          ownerMessage: ownerMessage(10, clientMessageId, 'Later'),
        },
      },
    } as never)
    await store.pollThread(1)
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(store.offlineQueue).toHaveLength(0)
    expect(store.draftFor(1)).toBe('')
  })

  it('a retry send does not clear a draft typed since', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'next message typed meanwhile')
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { message: assistantMessage(11), ownerMessage: ownerMessage(10, 'retry1') } },
    } as never)
    await store.sendMessage(1, 'Hi', { clientMessageId: 'retry1' })
    expect(store.draftFor(1)).toBe('next message typed meanwhile')
  })

  it('a retry send clears the draft when it still holds the retried text', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'Hi')
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { message: assistantMessage(11), ownerMessage: ownerMessage(10, 'retry1') } },
    } as never)
    await store.sendMessage(1, 'Hi', { clientMessageId: 'retry1' })
    expect(store.draftFor(1)).toBe('')
  })

  it('a successful normal send clears the composer draft', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'Hi')
    vi.mocked(api.post).mockImplementation(async (_url, body) => {
      const sent = (body as { clientMessageId: string }).clientMessageId
      return {
        data: { data: { message: assistantMessage(11), ownerMessage: ownerMessage(10, sent) } },
      } as never
    })
    await store.sendMessage(1, 'Hi')
    expect(store.draftFor(1)).toBe('')
  })

  it('confirmProposal refreshes the status behind the badge', async () => {
    const store = useAssistantStore()
    store.status = {
      enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
      todayTokens: 0, pendingProposals: 1, hasSiteBrief: false,
      maxConversationsPerUser: 20, sendsPerMinute: 10,
    }
    store.upsertProposal(store.threadFor(1), {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    expect(store.pendingProposals).toBe(1)
    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          proposal: {
            id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
            state: 'applying', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
          },
        },
      },
    } as never)
    vi.mocked(api.get).mockResolvedValue({
      data: { data: { ...store.status, pendingProposals: 0 } },
    } as never)
    await store.confirmProposal(9)
    expect(store.status?.pendingProposals).toBe(0)
    expect(store.pendingProposals).toBe(0)
  })

  it('stopMessage posts to the message stop endpoint', async () => {
    vi.mocked(api.post).mockResolvedValue({ data: { data: {} } } as never)
    const store = useAssistantStore()
    await store.stopMessage(42)
    expect(api.post).toHaveBeenCalledWith('/api/v1/assistant/messages/42/stop', {})
  })

  it('flushOfflineQueue drops a server-refused message instead of re-queueing it', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'Later')
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'off409' })
    expect(store.draftFor(1)).toBe('')
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    const err = Object.assign(new Error('invalid request'), {
      statusCode: 400,
      code: 'invalid_request',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    const message = store.threadFor(1).messages.find((m) => m.clientMessageId === 'off409')
    expect(message?.sendFailed).toBe(true)
    // The draft was cleared when the send queued; dropping the entry
    // must restore the text (like a direct refused send keeps it) or
    // a reload loses it for good.
    expect(store.draftFor(1)).toBe('Later')
  })

  it('flushOfflineQueue appends a refused queued text to a draft typed since', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'off409b' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    store.setDraft(1, 'typed meanwhile')
    const err = Object.assign(new Error('invalid request'), {
      statusCode: 400,
      code: 'invalid_request',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    const message = store.threadFor(1).messages.find((m) => m.clientMessageId === 'off409b')
    expect(message?.sendFailed).toBe(true)
    // The refused text survives on its own line instead of being lost
    // behind the draft the owner typed while it was queued.
    expect(store.draftFor(1)).toBe('typed meanwhile\nLater')
  })

  it('flushOfflineQueue keeps a rate-limited message queued', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'off429' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    const err = Object.assign(new Error('rate limited'), { statusCode: 429 })
    vi.mocked(api.post).mockRejectedValue(err)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(1)
    expect(store.offlineQueue[0]?.clientMessageId).toBe('off429')
  })

  it('a send refused with 429 queues and flushes itself after the window', async () => {
    vi.useFakeTimers()
    try {
      const store = useAssistantStore()
      const err = Object.assign(new Error('rate limited'), { statusCode: 429, code: 'rate_limited' })
      vi.mocked(api.post).mockRejectedValueOnce(err)
      await expect(
        store.sendMessage(1, 'Later', { clientMessageId: 'rl429' }),
      ).rejects.toThrow('rate limited')
      const queued = store.threadFor(1).messages.find((m) => m.clientMessageId === 'rl429')
      expect(queued?.queued).toBe(true)
      expect(queued?.sendFailed).toBe(false)
      expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['rl429'])

      vi.mocked(api.post).mockResolvedValue({
        data: {
          data: {
            message: assistantMessage(31),
            ownerMessage: ownerMessage(30, 'rl429', 'Later'),
          },
        },
      } as never)
      // No poll, reconnect or next send triggers this: the timer that
      // the 429 armed flushes the queue when the window rolls over.
      await vi.advanceTimersByTimeAsync(QUEUED_FLUSH_DELAY_MS)
      expect(store.offlineQueue).toHaveLength(0)
      expect(api.post).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('a flush refused with 429 re-arms itself with a timer', async () => {
    vi.useFakeTimers()
    try {
      const store = useAssistantStore()
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
      await store.sendMessage(1, 'Later', { clientMessageId: 'off429timer' })
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
      const err = Object.assign(new Error('rate limited'), { statusCode: 429, code: 'rate_limited' })
      vi.mocked(api.post).mockRejectedValueOnce(err)
      await store.flushOfflineQueue()
      expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['off429timer'])

      vi.mocked(api.post).mockResolvedValue({
        data: {
          data: {
            message: assistantMessage(31),
            ownerMessage: ownerMessage(30, 'off429timer', 'Later'),
          },
        },
      } as never)
      await vi.advanceTimersByTimeAsync(QUEUED_FLUSH_DELAY_MS)
      expect(store.offlineQueue).toHaveLength(0)
      expect(api.post).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('a send refused with the daily token limit fails locally and does not queue', async () => {
    const store = useAssistantStore()
    const err = Object.assign(new Error("Today's assistant token limit is spent"), {
      statusCode: 429,
      code: 'daily_token_limit',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    await expect(
      store.sendMessage(1, 'Later', { clientMessageId: 'daily429' }),
    ).rejects.toThrow('token limit is spent')
    const message = store.threadFor(1).messages.find((m) => m.clientMessageId === 'daily429')
    expect(message?.sendFailed).toBe(true)
    expect(message?.queued).toBeFalsy()
    expect(store.offlineQueue).toHaveLength(0)
  })

  it('a flush refused with the daily token limit drops the entry and restores the draft', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'offdaily' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    store.setDraft(1, 'typed meanwhile')
    const err = Object.assign(new Error("Today's assistant token limit is spent"), {
      statusCode: 429,
      code: 'daily_token_limit',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    expect(store.draftFor(1)).toBe('typed meanwhile\nLater')
  })

  it('flushOfflineQueue requeues on turn_in_progress instead of refusing', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'off409retry' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    store.setDraft(1, 'typed meanwhile')
    // A turn running elsewhere (another device) answers 409: the
    // send must stay queued, not bounce to a failed bubble plus a
    // draft copy that would duplicate it later.
    const err = Object.assign(new Error('turn in progress'), {
      statusCode: 409,
      code: 'turn_in_progress',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    await store.flushOfflineQueue()
    expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['off409retry'])
    expect(
      JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]'),
    ).toHaveLength(1)
    expect(store.draftFor(1)).toBe('typed meanwhile')
    const queued = store.threadFor(1).messages.find((m) => m.clientMessageId === 'off409retry')
    expect(queued?.queued).toBe(true)
    expect(queued?.sendFailed).toBe(false)

    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          message: assistantMessage(31),
          ownerMessage: ownerMessage(30, 'off409retry', 'Later'),
        },
      },
    } as never)
    await store.flushOfflineQueue()
    expect(store.offlineQueue).toHaveLength(0)
    expect(store.draftFor(1)).toBe('typed meanwhile')
  })

  it('flushOfflineQueue keeps unsettled sends persisted until each settles', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'First later', { clientMessageId: 'hang1' })
    await store.sendMessage(2, 'Second later', { clientMessageId: 'hang2' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })

    let resolveFirst: () => void = () => undefined
    let calls = 0
    vi.mocked(api.post).mockImplementation((_url, body) => {
      calls += 1
      const sent = body as { clientMessageId: string; text: string }
      const payload = {
        data: {
          data: {
            message: assistantMessage(40 + calls),
            ownerMessage: ownerMessage(39 + calls, sent.clientMessageId, sent.text),
          },
        },
      }
      if (calls === 1) {
        return new Promise((resolve) => {
          resolveFirst = () => resolve(payload as never)
        })
      }
      return Promise.resolve(payload as never)
    })

    const flushing = store.flushOfflineQueue()
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    // The first send has not settled: both entries must still be in
    // the persisted queue, or a reload here loses them for good
    // (their drafts were cleared when they queued).
    expect(
      JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]').map(
        (q: { clientMessageId: string }) => q.clientMessageId,
      ),
    ).toEqual(['hang1', 'hang2'])

    resolveFirst()
    await flushing
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(store.offlineQueue).toHaveLength(0)
    expect(JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]')).toEqual([])
  })

  it('flushOfflineQueue posts only the first queued message per conversation', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'First later', { clientMessageId: 'offq1' })
    await store.sendMessage(1, 'Second later', { clientMessageId: 'offq2' })
    expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['offq1', 'offq2'])
    expect(
      JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]'),
    ).toHaveLength(2)

    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    let nextId = 20
    vi.mocked(api.post).mockImplementation(async (_url, body) => {
      const sent = body as { clientMessageId: string; text: string }
      nextId += 2
      return {
        data: {
          data: {
            message: assistantMessage(nextId),
            ownerMessage: ownerMessage(nextId - 1, sent.clientMessageId, sent.text),
          },
        },
      } as never
    })
    // The first send starts the turn, so the second must stay queued
    // (persisted, bubble intact) instead of earning a 409 and vanishing.
    await store.flushOfflineQueue()
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['offq2'])
    expect(
      JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]'),
    ).toHaveLength(1)
    const second = store.threadFor(1).messages.find((m) => m.clientMessageId === 'offq2')
    expect(second?.queued).toBe(true)
    expect(second?.sendFailed).toBe(false)

    await store.flushOfflineQueue()
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(store.offlineQueue).toHaveLength(0)
    expect(JSON.parse(localStorage.getItem('lesstruct_assistant_queue:anon') ?? '[]')).toEqual([])
  })

  it('a turn ending over the stream releases the next queued send', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'First later', { clientMessageId: 'seq1' })
    await store.sendMessage(1, 'Second later', { clientMessageId: 'seq2' })
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    vi.mocked(api.post).mockImplementation(async (_url, body) => {
      const sent = body as { clientMessageId: string; text: string }
      const first = sent.clientMessageId === 'seq1'
      return {
        data: {
          data: {
            message: {
              ...assistantMessage(first ? 21 : 22),
              state: first ? 'running' : 'complete',
            },
            ownerMessage: ownerMessage(first ? 20 : 23, sent.clientMessageId, sent.text),
          },
        },
      } as never
    })
    await store.flushOfflineQueue()
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(store.offlineQueue.map((q) => q.clientMessageId)).toEqual(['seq2'])

    // No manual flush, poll or reconnect: the completion event alone
    // must release the second queued send.
    store.applyEvent(1, {
      seq: 7,
      type: 'message.updated',
      payload: { ...assistantMessage(21, 'Done'), state: 'complete' },
    })
    await vi.waitFor(() => {
      expect(api.post).toHaveBeenCalledTimes(2)
      expect(store.offlineQueue).toHaveLength(0)
    })
    expect(
      store
        .threadFor(1)
        .messages.some((m) => m.clientMessageId === 'seq2' && m.text === 'Second later'),
    ).toBe(true)
  })

  it('running and pending ids include threads flagged by the conversation list', () => {
    const store = useAssistantStore()
    const base = {
      ownerId: 1, title: 'T', createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }
    store.conversations = [
      { ...base, id: 1, status: 'active', running: true },
      { ...base, id: 2, status: 'active', pending: true },
      { ...base, id: 3, status: 'archived', running: true, pending: true },
    ]
    expect(store.runningConversationIds.has(1)).toBe(true)
    expect(store.runningConversationIds.has(2)).toBe(false)
    expect(store.runningConversationIds.has(3)).toBe(false)
    expect(store.pendingConversationIds.has(2)).toBe(true)
    expect(store.pendingConversationIds.has(3)).toBe(false)
    expect(store.anyRunning).toBe(true)
  })

  it('marks a proposal stale when confirm answers stale_proposal', async () => {
    const store = useAssistantStore()
    store.upsertProposal(store.threadFor(1), {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    const err = Object.assign(new Error('stale'), { statusCode: 409, code: 'stale_proposal' })
    vi.mocked(api.post).mockRejectedValue(err)
    await expect(store.confirmProposal(9)).rejects.toThrow('stale')
    expect(store.threadFor(1).proposals[0]?.localStale).toBe(true)
  })

  it('keeps drafts per conversation across reopen', () => {
    const store = useAssistantStore()
    store.setDraft(1, 'half written')
    expect(store.draftFor(1)).toBe('half written')
    expect(store.draftFor(2)).toBe('')
  })

  it('a first thread load notifies watchers (threadFor returns the reactive thread)', async () => {
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'T', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 4,
          },
          messages: [ownerMessage(1, 'a')],
          proposals: [],
          lastSeq: 4,
        },
      },
    } as never)
    const store = useAssistantStore()
    let seen = -1
    const stop = watchEffect(() => {
      seen = store.threadFor(1).messages.length
    })
    await store.openConversation(1)
    await nextTick()
    stop()
    expect(seen).toBe(1)
  })

  it('message.updated events replace the pending assistant message reactively', async () => {
    const store = useAssistantStore()
    store.upsertMessage(store.threadFor(1), {
      ...assistantMessage(5, ''),
      state: 'pending',
    })
    let seenText = ''
    let seenState = ''
    const stop = watchEffect(() => {
      const msg = store.threadFor(1).messages[0]
      seenText = msg?.text ?? ''
      seenState = msg?.state ?? ''
    })
    store.applyEvent(1, {
      seq: 7,
      type: 'message.updated',
      payload: { ...assistantMessage(5, 'Done'), state: 'complete' },
    })
    await nextTick()
    stop()
    expect(seenText).toBe('Done')
    expect(seenState).toBe('complete')
  })

  it('a slow detail load does not overwrite newer streamed state', async () => {
    let resolveGet: (value: unknown) => void = () => undefined
    vi.mocked(api.get).mockImplementation(
      () => new Promise((resolve) => { resolveGet = resolve as never }),
    )
    const store = useAssistantStore()
    const opening = store.openConversation(1)
    // Streamed completion lands while the detail load is in flight.
    store.applyEvent(1, {
      seq: 7,
      type: 'message.updated',
      payload: { ...assistantMessage(5, 'Done'), state: 'complete' },
    })
    resolveGet({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'T', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 3,
          },
          messages: [{ ...assistantMessage(5, ''), state: 'pending' }],
          proposals: [],
          lastSeq: 3,
        },
      },
    })
    const thread = await opening
    expect(thread.messages[0]?.state).toBe('complete')
    expect(thread.messages[0]?.text).toBe('Done')
    expect(thread.lastSeq).toBe(7)
  })

  it('a late send response never regresses a streamed completion', async () => {
    const store = useAssistantStore()
    store.applyEvent(1, {
      seq: 7,
      type: 'message.updated',
      payload: { ...assistantMessage(5, 'Done'), state: 'complete' },
    })
    store.upsertMessage(store.threadFor(1), { ...assistantMessage(5, ''), state: 'pending' })
    expect(store.threadFor(1).messages[0]?.state).toBe('complete')
    expect(store.threadFor(1).messages[0]?.text).toBe('Done')
  })

  it('a late confirm response never regresses an applied proposal', () => {
    const store = useAssistantStore()
    store.applyEvent(1, {
      seq: 9,
      type: 'proposal.upserted',
      payload: {
        id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
        state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
        followups: [{ action: 'activate', label: 'Activate' }],
      },
    })
    store.upsertProposal(store.threadFor(1), {
      id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      state: 'applying', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    expect(store.threadFor(1).proposals[0]?.state).toBe('applied')
  })

  it('streamed or polled applying replaces a failed proposal, but applied still sticks', () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const proposal = {
      id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...proposal, state: 'failed' })
    // A retry's applying lands over the stream or a poll, without the
    // follow-up's forced upsert: it must replace failed, or the card
    // keeps live Retry/Dismiss buttons until the outcome lands.
    store.upsertProposal(thread, { ...proposal, state: 'applying' })
    expect(thread.proposals[0]?.state).toBe('applying')

    store.upsertProposal(thread, { ...proposal, state: 'applied' })
    store.upsertProposal(thread, { ...proposal, state: 'applying' })
    expect(thread.proposals[0]?.state).toBe('applied')
  })

  it('a late confirm 202 does not regress a streamed failure back to queued', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const base = {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...base, state: 'proposed' })
    // The apply fails fast: its failure event lands (over the stream)
    // before the confirm POST answers.
    store.applyEvent(1, {
      seq: 5,
      type: 'proposal.upserted',
      payload: { ...base, state: 'failed', errorCode: 'apply_failed', errorMessage: 'boom' },
    })
    expect(thread.proposals[0]?.state).toBe('failed')
    // The confirm response still carries the applying snapshot it was
    // handed at enqueue time.
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { proposal: { ...base, state: 'applying' } } },
    } as never)
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
          todayTokens: 0, pendingProposals: 0, hasSiteBrief: false,
          maxConversationsPerUser: 20, sendsPerMinute: 10,
        },
      },
    } as never)
    await store.confirmProposal(9)
    expect(thread.proposals[0]?.state).toBe('failed')
  })

  it('a retry follow-up applying replaces a failed proposal', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const base = {
      id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...base, state: 'failed' })
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { ...base, state: 'applying' } },
    } as never)
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
          todayTokens: 0, pendingProposals: 0, hasSiteBrief: false,
          maxConversationsPerUser: 20, sendsPerMinute: 10,
        },
      },
    } as never)
    await store.followUp(3, 'retry')
    expect(thread.proposals[0]?.state).toBe('applying')
  })

  it('a turn_in_progress answer marks the optimistic message failed without queueing it', async () => {
    const err = Object.assign(new Error('turn in progress'), {
      statusCode: 409,
      code: 'turn_in_progress',
    })
    vi.mocked(api.post).mockRejectedValue(err)
    const store = useAssistantStore()
    await expect(store.sendMessage(1, 'Hi', { clientMessageId: 'tip1' })).rejects.toThrow(
      'turn in progress',
    )
    const thread = store.threadFor(1)
    expect(thread.messages[0]?.sendFailed).toBe(true)
    expect(thread.messages[0]?.sending).toBe(false)
    expect(store.offlineQueue).toHaveLength(0)
  })

  it('pollThread applies messages, events and proposals from the server', async () => {
    vi.mocked(api.get).mockImplementation((...args: unknown[]) => {
      const url = String(args[0])
      if (url.includes('/messages')) {
        return Promise.resolve({
          data: {
            data: {
              messages: [ownerMessage(10, 'p1', 'Polled hello')],
              events: [
                {
                  seq: 4,
                  conversationId: 1,
                  type: 'message.upserted',
                  payload: assistantMessage(11, 'Polled reply'),
                },
              ],
              lastSeq: 4,
            },
          },
        } as never)
      }
      if (url.includes('/proposals')) {
        return Promise.resolve({
          data: {
            data: [
              {
                id: 21, conversationId: 1, messageId: 11, kind: 'theme.activate',
                title: 'Activate', state: 'proposed', confirmedBy: 1,
                createdAt: '', decidedAt: '', appliedAt: '',
              },
            ],
          },
        } as never)
      }
      return Promise.resolve({
        data: { data: { enabled: true, pendingProposals: 1 } },
      } as never)
    })
    const store = useAssistantStore()
    await store.pollThread(1)
    const thread = store.threadFor(1)
    expect(thread.messages.map((m) => m.text)).toContain('Polled hello')
    expect(thread.messages.map((m) => m.text)).toContain('Polled reply')
    expect(thread.proposals.map((p) => p.id)).toContain(21)
    expect(thread.lastSeq).toBe(4)
  })

  it('carries localStale over polls while still proposed, and followUp marks it too', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const proposed = {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
      state: 'proposed' as const, confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...proposed, localStale: true })
    store.upsertProposal(thread, proposed)
    expect(thread.proposals[0]?.localStale).toBe(true)
    store.upsertProposal(thread, { ...proposed, state: 'applied' })
    expect(thread.proposals[0]?.localStale).toBeFalsy()

    store.upsertProposal(thread, {
      ...proposed,
      id: 12,
      state: 'failed',
      errorMessage: 'timed out',
    })
    const err = Object.assign(new Error('stale'), { statusCode: 409, code: 'stale_proposal' })
    vi.mocked(api.post).mockRejectedValue(err)
    await expect(store.followUp(12, 'retry')).rejects.toThrow('stale')
    expect(thread.proposals.find((p) => p.id === 12)?.localStale).toBe(true)
  })

  it('openConversation catches up from the server', async () => {
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'T', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 4,
          },
          messages: [ownerMessage(1, 'a')],
          proposals: [],
          lastSeq: 4,
        },
      },
    } as never)
    const store = useAssistantStore()
    const thread = await store.openConversation(1)
    expect(thread.messages).toHaveLength(1)
    expect(thread.lastSeq).toBe(4)
    expect(thread.loaded).toBe(true)
  })

  it('accepts the applying-to-proposed revert but keeps terminal states stuck', () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const proposal = {
      id: 31, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...proposal, state: 'applying' })
    store.upsertProposal(thread, { ...proposal, state: 'proposed' })
    expect(thread.proposals[0]?.state).toBe('proposed')

    store.upsertProposal(thread, { ...proposal, state: 'applied' })
    store.upsertProposal(thread, { ...proposal, state: 'proposed' })
    expect(thread.proposals[0]?.state).toBe('applied')
    store.upsertProposal(thread, { ...proposal, state: 'applying' })
    expect(thread.proposals[0]?.state).toBe('applied')
  })

  it('keeps archived conversations on load and on upsert so they can be unarchived', async () => {
    const store = useAssistantStore()
    const active = {
      id: 1, ownerId: 1, title: 'Active', status: 'active',
      createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }
    const archived = { ...active, id: 2, title: 'Old', status: 'archived' }
    vi.mocked(api.get).mockResolvedValue({ data: { data: [active, archived] } } as never)
    const list = await store.loadConversations()
    expect(list.map((c) => c.id)).toEqual([1, 2])

    // The archived upsert path arrives as a conversation.updated event:
    // the row stays (status archived) instead of disappearing.
    store.applyEvent(1, { seq: 10, type: 'conversation.updated', payload: active })
    expect(store.conversations.map((c) => c.id)).toEqual([1, 2])
    store.applyEvent(1, { seq: 11, type: 'conversation.updated', payload: archived })
    expect(store.conversations.map((c) => c.id)).toEqual([1, 2])
    store.applyEvent(1, {
      seq: 12,
      type: 'conversation.updated',
      payload: { ...active, status: 'archived' },
    })
    expect(store.conversations).toHaveLength(2)
    expect(store.conversations.find((c) => c.id === 1)?.status).toBe('archived')
  })

  it('excludes archived threads from the pending badge count', () => {
    const store = useAssistantStore()
    store.conversations = [{
      id: 1, ownerId: 1, title: 'Active', status: 'active',
      createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }]
    store.upsertProposal(store.threadFor(1), {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    expect(store.pendingProposals).toBe(1)
    store.applyEvent(1, {
      seq: 3,
      type: 'conversation.updated',
      payload: {
        id: 1, ownerId: 1, title: 'Active', status: 'archived',
        createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
      },
    })
    expect(store.pendingProposals).toBe(0)
    expect(store.pendingConversationIds.has(1)).toBe(false)
  })

  it('titles the conversation from the first owner message only', async () => {
    const store = useAssistantStore()
    const text = 'Make me a candle shop theme please, warm amber tones everywhere'
    vi.mocked(api.post).mockImplementation(async (_url, body) => {
      const sent = (body as { clientMessageId: string }).clientMessageId
      return {
        data: {
          data: {
            message: assistantMessage(11),
            ownerMessage: ownerMessage(10, sent, text),
          },
        },
      } as never
    })
    vi.mocked(api.patch).mockImplementation(async (_url, body) => ({
      data: {
        data: {
          id: 1, ownerId: 1, title: String((body as { title: string }).title), status: 'active',
          createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
        },
      },
    }) as never)

    await store.sendMessage(1, text, { clientMessageId: 'title1' })
    expect(api.patch).toHaveBeenCalledTimes(1)
    expect(api.patch).toHaveBeenCalledWith(
      '/api/v1/assistant/conversations/1',
      { title: text.slice(0, 48) },
    )

    await store.sendMessage(1, 'A second message', { clientMessageId: 'title2' })
    expect(api.patch).toHaveBeenCalledTimes(1)
  })

  it('titles the conversation without splitting an emoji at the cut', async () => {
    const store = useAssistantStore()
    const text = `${'a'.repeat(47)}😀bcdefghij`
    vi.mocked(api.post).mockImplementation(async (_url, body) => {
      const sent = (body as { clientMessageId: string }).clientMessageId
      return {
        data: {
          data: {
            message: assistantMessage(11),
            ownerMessage: ownerMessage(10, sent, text),
          },
        },
      } as never
    })
    vi.mocked(api.patch).mockImplementation(async (_url, body) => ({
      data: {
        data: {
          id: 1, ownerId: 1, title: String((body as { title: string }).title), status: 'active',
          createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
        },
      },
    }) as never)

    await store.sendMessage(1, text, { clientMessageId: 'titleEmoji' })
    expect(api.patch).toHaveBeenCalledWith(
      '/api/v1/assistant/conversations/1',
      { title: `${'a'.repeat(47)}😀` },
    )
  })

  it('ensureActiveConversation reopens the last opened conversation', async () => {
    const store = useAssistantStore()
    const base = {
      ownerId: 1, title: 'T', status: 'active',
      createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }
    store.conversations = [
      { ...base, id: 1 },
      { ...base, id: 2 },
    ]
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      const id = Number(String(path).split('/').pop())
      return {
        data: {
          data: {
            conversation: { ...base, id },
            messages: [],
            proposals: [],
            lastSeq: 0,
          },
        },
      } as never
    })

    await store.openConversation(2)
    expect(store.activeConversationId).toBe(2)
    expect(localStorage.getItem('lesstruct_assistant_last_opened:anon')).toBe('2')
    expect(lastOpenedKey(null)).toBe('lesstruct_assistant_last_opened:anon')
    expect(lastOpenedKey(7)).toBe('lesstruct_assistant_last_opened:7')

    store.activeConversationId = null
    await store.ensureActiveConversation()
    expect(store.activeConversationId).toBe(2)

    // A forgotten (or archived/missing) last-opened falls back to the
    // newest active conversation.
    localStorage.removeItem('lesstruct_assistant_last_opened:anon')
    store.activeConversationId = null
    await store.ensureActiveConversation()
    expect(store.activeConversationId).toBe(1)
  })

  it('hello does not swallow the replay that follows it (reconnect and resume)', () => {
    const store = useAssistantStore()
    // Client had seen seq 1; the server replays 2..3 after hello.
    store.applyEvent(1, { seq: 1, type: 'message.upserted', payload: assistantMessage(5, 'Hi') })
    store.applyEvent(1, { seq: 1, type: 'hello', payload: { lastSeq: 3 } })
    store.applyEvent(1, {
      seq: 2,
      type: 'message.delta',
      payload: { messageId: 5, text: 'Streaming…' },
    })
    store.applyEvent(1, {
      seq: 3,
      type: 'message.updated',
      payload: { ...assistantMessage(5, 'Done'), state: 'complete' },
    })
    const thread = store.threadFor(1)
    expect(thread.lastSeq).toBe(3)
    expect(thread.messages[0]?.text).toBe('Done')
    expect(thread.messages[0]?.state).toBe('complete')
  })

  it('a late retry 202 does not undo a streamed applied proposal', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    store.upsertProposal(thread, {
      id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
          state: 'applying', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
        },
      },
    } as never)
    await store.followUp(3, 'retry')
    expect(thread.proposals[0]?.state).toBe('applied')
  })

  it('a successful send clears the offline connection state', async () => {
    const store = useAssistantStore()
    store.connection = 'offline'
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { message: assistantMessage(11), ownerMessage: ownerMessage(10, 'c9') } },
    } as never)
    await store.sendMessage(1, 'Hi', { clientMessageId: 'c9' })
    expect(store.connection).toBe('idle')
  })

  it('marks an offline-queued message queued, not failed', async () => {
    const store = useAssistantStore()
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    await store.sendMessage(1, 'Later', { clientMessageId: 'offq1' })
    const message = store.threadFor(1).messages[0]
    expect(message?.queued).toBe(true)
    expect(message?.sendFailed).toBe(false)
    expect(api.post).not.toHaveBeenCalled()
  })

  it('a network-failure queued send clears the composer draft at once', async () => {
    const store = useAssistantStore()
    store.setDraft(1, 'Later')
    vi.mocked(api.post).mockRejectedValue(new Error('Failed to fetch'))
    await expect(store.sendMessage(1, 'Later')).rejects.toThrow('Failed to fetch')
    expect(store.offlineQueue).toHaveLength(1)
    expect(store.draftFor(1)).toBe('')
  })

  it('a normal send does not clear a draft typed while it is in flight', async () => {
    let resolvePost: (value: unknown) => void = () => undefined
    vi.mocked(api.post).mockImplementation(
      () => new Promise((resolve) => { resolvePost = resolve as never }),
    )
    const store = useAssistantStore()
    store.setDraft(1, 'first')
    const pending = store.sendMessage(1, 'first')
    store.setDraft(1, 'second typed meanwhile')
    resolvePost({
      data: {
        data: {
          message: assistantMessage(11),
          ownerMessage: ownerMessage(10, 'inflight1', 'first'),
        },
      },
    })
    await pending
    expect(store.draftFor(1)).toBe('second typed meanwhile')
  })

  it('the pending badge takes the larger of the local and server counts', () => {
    const store = useAssistantStore()
    store.status = {
      enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
      todayTokens: 0, pendingProposals: 3, hasSiteBrief: false,
      maxConversationsPerUser: 20, sendsPerMinute: 10,
    }
    store.upsertProposal(store.threadFor(1), {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    expect(store.pendingProposals).toBe(3)
    store.upsertProposal(store.threadFor(1), {
      id: 10, conversationId: 1, messageId: 2, kind: 'theme.activate', title: 'Activate',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    store.upsertProposal(store.threadFor(1), {
      id: 11, conversationId: 1, messageId: 2, kind: 'theme.activate', title: 'Activate',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    store.upsertProposal(store.threadFor(1), {
      id: 12, conversationId: 1, messageId: 2, kind: 'theme.activate', title: 'Activate',
      state: 'proposed', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    })
    expect(store.pendingProposals).toBe(4)
  })

  it('a late applying response without a stage keeps the streamed stage', () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    const base = {
      id: 3, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    }
    store.upsertProposal(thread, { ...base, state: 'applying', stage: 'working' })
    store.upsertProposal(thread, { ...base, state: 'applying' })
    expect(thread.proposals[0]?.stage).toBe('working')
    store.upsertProposal(thread, { ...base, state: 'applying', stage: 'validating' })
    expect(thread.proposals[0]?.stage).toBe('validating')
  })

  it('concurrent newConversation calls create only one conversation', async () => {
    let createPosts = 0
    vi.mocked(api.post).mockImplementation(async (url) => {
      if (String(url).endsWith('/conversations')) createPosts += 1
      return {
        data: {
          data: {
            id: 5, ownerId: 1, title: 'New conversation', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
          },
        },
      } as never
    })
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          conversation: {
            id: 5, ownerId: 1, title: 'New conversation', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
          },
          messages: [],
          proposals: [],
          lastSeq: 0,
        },
      },
    } as never)
    const store = useAssistantStore()
    const [a, b] = await Promise.all([store.newConversation(), store.newConversation()])
    expect(a.conversation?.id).toBe(5)
    expect(b.conversation?.id).toBe(5)
    expect(createPosts).toBe(1)
  })

  it('keys drafts and the offline queue by user, so another admin does not inherit them', async () => {
    setSession({ id: 7, username: 'seven', role: 'Admin' })
    localStorage.setItem(
      'lesstruct_assistant_queue:7',
      JSON.stringify([{ conversationId: 1, text: 'Mine', clientMessageId: 'u7q1' }]),
    )
    localStorage.setItem('lesstruct_assistant_drafts:7', JSON.stringify({ 1: 'half written' }))
    setActivePinia(createPinia())
    const store = useAssistantStore()
    expect(store.offlineQueue).toHaveLength(1)
    expect(store.draftFor(1)).toBe('half written')
    store.conversations = [{
      id: 1, ownerId: 7, title: 'Mine', status: 'active',
      createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }]
    store.threadFor(1)
    store.activeConversationId = 1
    store.status = {
      enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
      todayTokens: 0, pendingProposals: 1, hasSiteBrief: true,
      maxConversationsPerUser: 20, sendsPerMinute: 10,
    }
    store.brief = { business: 'Candles' }
    store.briefExists = true
    store.briefLoaded = true

    setSession({ id: 8, username: 'eight', role: 'Admin' })
    await nextTick()
    expect(store.offlineQueue).toHaveLength(0)
    expect(store.draftFor(1)).toBe('')
    expect(Object.keys(store.threads)).toHaveLength(0)
    expect(store.conversations).toEqual([])
    expect(store.activeConversationId).toBeNull()
    expect(store.status).toBeNull()
    expect(store.brief).toEqual({})
    expect(store.briefExists).toBe(false)
    expect(store.briefLoaded).toBe(false)
  })

  it('keeps two trace entries for the same tool when their times differ', () => {
    const store = useAssistantStore()
    store.upsertMessage(store.threadFor(1), assistantMessage(5, 'Hi'))
    const trace = (at: string) => ({
      kind: 'tool',
      tool: 'theme.list',
      text: 'Called theme.list',
      at,
    })
    store.applyEvent(1, { seq: 1, type: 'trace.added', payload: { messageId: 5, trace: trace('2026-12-19T00:00:00Z') } })
    store.applyEvent(1, { seq: 2, type: 'trace.added', payload: { messageId: 5, trace: trace('2026-12-19T00:00:05Z') } })
    store.applyEvent(1, { seq: 3, type: 'trace.added', payload: { messageId: 5, trace: trace('2026-12-19T00:00:00Z') } })
    expect(store.threadFor(1).messages[0]?.trace).toHaveLength(2)
  })

  it('a tool trace clears the lead-in text, a status trace does not', () => {
    const store = useAssistantStore()
    store.upsertMessage(store.threadFor(1), assistantMessage(5, 'Let me look at your themes…'))
    store.applyEvent(1, {
      seq: 1,
      type: 'trace.added',
      payload: { messageId: 5, trace: { kind: 'status', text: 'Reading your site…' } },
    })
    expect(store.threadFor(1).messages[0]?.text).toBe('Let me look at your themes…')
    store.applyEvent(1, {
      seq: 2,
      type: 'trace.added',
      payload: {
        messageId: 5,
        trace: { kind: 'tool', tool: 'theme.list', text: 'Called theme.list' },
      },
    })
    expect(store.threadFor(1).messages[0]?.text).toBe('')
    expect(store.threadFor(1).messages[0]?.trace).toHaveLength(2)
  })

  it('a follow-up clears the source card follow-ups and undo at once', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    store.upsertProposal(thread, {
      id: 9, conversationId: 1, messageId: 2, kind: 'theme.generate', title: 'Create theme x',
      state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
      followups: [{ action: 'activate', label: 'Activate' }],
      undo: { theme: 'x', action: 'delete' },
    })
    vi.mocked(api.post).mockResolvedValue({
      data: {
        data: {
          id: 12, conversationId: 1, messageId: 2, kind: 'followup', title: 'Theme x is live',
          state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
        },
      },
    } as never)
    vi.mocked(api.get).mockResolvedValue({
      data: { data: { enabled: true, pendingProposals: 0 } },
    } as never)
    await store.followUp(9, 'activate')
    const source = thread.proposals.find((p) => p.id === 9)
    expect(source?.followups).toEqual([])
    expect(source?.undo).toBeUndefined()
    expect(thread.proposals.map((p) => p.id)).toContain(12)
  })

  it('an error event marks the message failed with its reason', () => {
    const store = useAssistantStore()
    store.upsertMessage(store.threadFor(1), { ...assistantMessage(5, ''), state: 'running' })
    store.applyEvent(1, {
      seq: 1,
      type: 'error',
      payload: { messageId: 5, code: 'model_unavailable', message: 'The model is unavailable. Please try again.' },
    })
    const message = store.threadFor(1).messages[0]
    expect(message?.state).toBe('failed')
    expect(message?.errorCode).toBe('model_unavailable')
    expect(message?.errorMessage).toBe('The model is unavailable. Please try again.')
  })

  it('loads earlier messages before the oldest loaded id and stops at the first page', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = [ownerMessage(10, 'c10'), assistantMessage(11)]
    thread.hasMore = true
    thread.lastSeq = 7

    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        data: {
          conversation: null,
          messages: [ownerMessage(8, 'c8'), assistantMessage(9)],
          proposals: [],
          lastSeq: 42,
          hasMore: false,
        },
      },
    } as never)

    await store.loadEarlierMessages(1)
    // The ?before= reply carries the current lastSeq with no events:
    // loading it must not move the resume point, or applyEvent would
    // drop in-flight/replayed events as duplicates.
    expect(thread.lastSeq).toBe(7)
    expect(api.get).toHaveBeenCalledWith('/api/v1/assistant/conversations/1', {
      params: { before: 10 },
    })
    expect(thread.messages.map((m) => m.id)).toEqual([8, 9, 10, 11])
    expect(thread.hasMore).toBe(false)

    // No earlier page left: a second load makes no request.
    vi.mocked(api.get).mockClear()
    await store.loadEarlierMessages(1)
    expect(api.get).not.toHaveBeenCalled()
  })

  it('openConversation records hasMore from the detail page', async () => {
    const store = useAssistantStore()
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        data: {
          conversation: {
            id: 1, ownerId: 1, title: 'Chat', status: 'active',
            createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 4,
          },
          messages: [ownerMessage(10, 'c10')],
          proposals: [],
          lastSeq: 4,
          hasMore: true,
        },
      },
    } as never)

    const thread = await store.openConversation(1)
    expect(thread.hasMore).toBe(true)
    expect(thread.messages.map((m) => m.id)).toEqual([10])
  })
})
