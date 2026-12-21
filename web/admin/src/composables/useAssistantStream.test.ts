import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { ref } from 'vue'
import { nextTick } from 'vue'
import { backoffMs, parseSseBlock, STREAM_STALL_MS, useAssistantStream } from './useAssistantStream'
import { useAssistantStore } from '@/stores/domain/assistant'
import { setSession, useAuth } from '@/composables/useAuth'

vi.mock('@/utils/request', () => ({
  default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

const pushMock = vi.hoisted(() => vi.fn().mockResolvedValue(undefined))
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

function sseResponse(chunks: string[], status = 200): Response {
  const encoder = new TextEncoder()
  let index = 0
  const body = {
    getReader: () => ({
      read: async () => {
        if (index >= chunks.length) return { done: true, value: undefined }
        return { done: false, value: encoder.encode(chunks[index++]) }
      },
    }),
  }
  return { ok: status >= 200 && status < 300, status, body } as unknown as Response
}

describe('useAssistantStream', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.useFakeTimers()
  })

  it('backs off 1s, 2s, 4s then stays at 15s', () => {
    expect(backoffMs(1)).toBe(1000)
    expect(backoffMs(2)).toBe(2000)
    expect(backoffMs(3)).toBe(4000)
    expect(backoffMs(9)).toBe(15000)
  })

  it('parses SSE blocks by hand', () => {
    expect(parseSseBlock('id: 3\nevent: message.delta\ndata: {"text":"hi"}')).toEqual({
      seq: 3,
      type: 'message.delta',
      payload: { text: 'hi' },
    })
    expect(parseSseBlock(': heartbeat')).toBeNull()
  })

  it('applies streamed events to the store', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      sseResponse([
        'id: 1\nevent: message.upserted\ndata: {"id":5,"conversationId":1,"role":"assistant","text":"A","state":"running","promptTokens":0,"completionTokens":0,"createdAt":""}\n\n',
      ]),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    store.threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(store.threadFor(1).messages).toHaveLength(1))
    expect(store.threadFor(1).messages[0]?.text).toBe('A')
    stream.stop()
    vi.useRealTimers()
  })

  it('connects when a conversation appears after start with none', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      sseResponse(['id: 1\nevent: hello\ndata: {"lastSeq":0}\n\n']),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    const id = ref<number | null>(null)
    const stream = useAssistantStream(id)
    stream.start()
    await vi.waitFor(() => expect(fetchMock).not.toHaveBeenCalled())
    store.threadFor(7).loaded = true
    id.value = 7
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(fetchMock.mock.calls[0]?.[0]).toContain('/conversations/7/events')
    stream.stop()
    vi.useRealTimers()
  })

  it('aborts the previous stream when the conversation changes', async () => {
    const signals: AbortSignal[] = []
    const fetchMock = vi.fn((_url: string, opts?: { signal?: AbortSignal }) => {
      if (opts?.signal) signals.push(opts.signal)
      if (signals.length === 1) {
        return new Promise((_resolve, reject) => {
          opts?.signal?.addEventListener('abort', () => reject(new Error('aborted')))
        })
      }
      return Promise.resolve({
        ok: true,
        status: 200,
        body: { getReader: () => ({ read: () => new Promise(() => undefined) }) },
      } as unknown as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    store.threadFor(1).loaded = true
    store.threadFor(2).loaded = true
    const id = ref<number | null>(1)
    const stream = useAssistantStream(id)
    stream.start()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    id.value = 2
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(signals[0]?.aborted).toBe(true)
    expect(String(fetchMock.mock.calls[1]?.[0])).toContain('/conversations/2/events')
    // The aborted stream must not count as a failure or reconnect.
    await vi.advanceTimersByTimeAsync(1000)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    stream.stop()
    vi.useRealTimers()
  })

  it('reconnects and resumes after the last seq', async () => {
    const store = useAssistantStore()
    store.threadFor(1).loaded = true
    store.threadFor(1).lastSeq = 1
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValue(
        sseResponse([
          'id: 1\nevent: hello\ndata: {"lastSeq":2}\n\n',
          'id: 2\nevent: message.upserted\ndata: {"id":5,"conversationId":1,"role":"assistant","text":"Resumed","state":"running","promptTokens":0,"completionTokens":0,"createdAt":""}\n\n',
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.advanceTimersByTimeAsync(1000)
    await vi.waitFor(() => expect(store.threadFor(1).messages).toHaveLength(1))
    expect(fetchMock.mock.calls[1]?.[0]).toContain('after=1')
    expect(store.threadFor(1).messages[0]?.text).toBe('Resumed')
    expect(store.threadFor(1).lastSeq).toBe(2)
    stream.stop()
    vi.useRealTimers()
  })

  it('switches to polling after three failures', async () => {
    const fetchMock = vi.fn().mockRejectedValue(new Error('down'))
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    store.threadFor(1).loaded = true
    const pollSpy = vi.spyOn(store, 'pollThread').mockResolvedValue()
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.advanceTimersByTimeAsync(1000)
    await vi.advanceTimersByTimeAsync(2000)
    await vi.advanceTimersByTimeAsync(4000)
    expect(stream.state.value).toBe('polling')
    await nextTick()
    await vi.advanceTimersByTimeAsync(10000)
    expect(pollSpy).toHaveBeenCalledTimes(1)
    // The failed stream probe goes straight back to polling on the
    // same cadence instead of restarting the 1/2/4s back-off.
    await vi.advanceTimersByTimeAsync(10000)
    expect(pollSpy).toHaveBeenCalledTimes(2)
    expect(stream.state.value).toBe('polling')
    stream.stop()
    vi.useRealTimers()
  })

  it('aborts a stream that stalls past the watchdog', async () => {
    const signals: AbortSignal[] = []
    const fetchMock = vi.fn((_url: string, opts?: { signal?: AbortSignal }) => {
      if (opts?.signal) signals.push(opts.signal)
      return Promise.resolve({
        ok: true,
        status: 200,
        body: { getReader: () => ({ read: () => new Promise(() => undefined) }) },
      } as unknown as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    useAssistantStore().threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled())
    await vi.advanceTimersByTimeAsync(STREAM_STALL_MS)
    expect(signals[0]?.aborted).toBe(true)
    stream.stop()
    vi.useRealTimers()
  })

  it('reconnects after a 1s floor on a clean server EOF, without a reconnecting state', async () => {
    const fetchMock = vi.fn().mockImplementation(async () =>
      sseResponse(['id: 1\nevent: hello\ndata: {"lastSeq":0}\n\n']),
    )
    vi.stubGlobal('fetch', fetchMock)
    useAssistantStore().threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(stream.state.value).toBe('live'))
    await vi.advanceTimersByTimeAsync(999)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(stream.state.value).not.toBe('reconnecting')
    stream.stop()
    vi.useRealTimers()
  })

  it('a clean EOF after only heartbeats reconnects without a reconnecting state', async () => {
    const fetchMock = vi.fn().mockImplementation(async () =>
      sseResponse([': heartbeat\n\n']),
    )
    vi.stubGlobal('fetch', fetchMock)
    useAssistantStore().threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(stream.state.value).toBe('live'))
    await vi.advanceTimersByTimeAsync(999)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(stream.state.value).not.toBe('reconnecting')
    stream.stop()
    vi.useRealTimers()
  })

  it('a clean EOF that delivered no event counts as a failure, not an instant reconnect', async () => {
    const fetchMock = vi.fn().mockImplementation(async () => sseResponse([]))
    vi.stubGlobal('fetch', fetchMock)
    useAssistantStore().threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(999)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(2000)
    expect(fetchMock).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(4000)
    expect(stream.state.value).toBe('polling')
    stream.stop()
    vi.useRealTimers()
  })

  it('does not connect before the thread snapshot has loaded', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      sseResponse(['id: 1\nevent: hello\ndata: {"lastSeq":0}\n\n']),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.advanceTimersByTimeAsync(100)
    expect(fetchMock).not.toHaveBeenCalled()
    store.threadFor(1).loaded = true
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    stream.stop()
    vi.useRealTimers()
  })

  it('reloads a thread whose snapshot failed to load, then connects', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      sseResponse(['id: 1\nevent: hello\ndata: {"lastSeq":0}\n\n']),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    const openSpy = vi.spyOn(store, 'openConversation').mockImplementation(async (id: number) => {
      const thread = store.threadFor(id)
      thread.loaded = true
      return thread
    })
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.advanceTimersByTimeAsync(100)
    expect(fetchMock).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1400)
    expect(openSpy).toHaveBeenCalledWith(1)
    expect(fetchMock).toHaveBeenCalled()
    stream.stop()
    vi.useRealTimers()
  })

  it('rides back-off into polling when the thread reload keeps failing', async () => {
    const fetchMock = vi.fn().mockRejectedValue(new Error('down'))
    vi.stubGlobal('fetch', fetchMock)
    const store = useAssistantStore()
    const openSpy = vi.spyOn(store, 'openConversation').mockRejectedValue(new Error('500'))
    vi.spyOn(store, 'pollThread').mockResolvedValue()
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.advanceTimersByTimeAsync(1500)
    await vi.advanceTimersByTimeAsync(1000)
    await vi.advanceTimersByTimeAsync(1500)
    await vi.advanceTimersByTimeAsync(2000)
    await vi.advanceTimersByTimeAsync(1500)
    expect(openSpy).toHaveBeenCalledTimes(3)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(stream.state.value).toBe('polling')
    stream.stop()
    vi.useRealTimers()
  })

  it('sends a 401 to the login page instead of showing offline', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 401,
      body: null,
    } as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)
    setSession({ id: 1, username: 'admin', role: 'Admin' })
    useAssistantStore().threadFor(1).loaded = true
    const stream = useAssistantStream(ref(1))
    stream.start()
    await vi.waitFor(() => expect(pushMock).toHaveBeenCalledWith('/login'))
    // The cached session is cleared first, or the router guard would
    // bounce the authenticated /login visit straight back home.
    expect(useAuth().isAuthenticated.value).toBe(false)
    expect(stream.state.value).toBe('idle')
    await vi.advanceTimersByTimeAsync(20000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    stream.stop()
    vi.useRealTimers()
  })
})
