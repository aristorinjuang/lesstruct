import { onUnmounted, ref, watch, type Ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAssistantStore, type ConnectionState } from '@/stores/domain/assistant'
import { clearAuth } from '@/composables/useAuth'

/**
 * Back-off between stream attempts: 1s, 2s, 4s, then 15s repeatedly.
 * After three failures the stream gives up and polling takes over.
 */
export function backoffMs(failures: number): number {
  const schedule = [1000, 2000, 4000]
  if (failures <= schedule.length) return schedule[Math.max(0, failures - 1)] ?? 1000
  return 15000
}

export const MAX_STREAM_FAILURES = 3

/** The server heartbeats every 15s; three missed beats means the
 *  connection died without a FIN and the read will never settle. */
export const STREAM_STALL_MS = 45000

/** Delay before reloading a thread whose snapshot never loaded, so a
 *  single failed open does not leave the panel without a stream. */
export const UNLOADED_THREAD_RETRY_MS = 1500

interface SseEvent {
  seq: number
  type: string
  payload: unknown
}

/** Parse one SSE block (`id:`/`event:`/`data:` lines) into an event. */
export function parseSseBlock(block: string): SseEvent | null {
  let id = 0
  let type = ''
  const dataLines: string[] = []
  for (const line of block.split('\n')) {
    if (line.startsWith(':')) continue
    const colon = line.indexOf(':')
    if (colon === -1) continue
    const field = line.slice(0, colon)
    let value = line.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'id') id = Number(value) || 0
    else if (field === 'event') type = value
    else if (field === 'data') dataLines.push(value)
  }
  if (!type && dataLines.length === 0) return null
  let payload: unknown = null
  const raw = dataLines.join('\n')
  if (raw) {
    try {
      payload = JSON.parse(raw)
    } catch {
      payload = raw
    }
  }
  return { seq: id, type: type || 'message', payload }
}

/** Whether an SSE block is only comments (the server's `: heartbeat`):
 *  proof the endpoint really is the event stream, unlike an SPA
 *  fallback or captive-portal page that also answers 200. */
export function isCommentBlock(block: string): boolean {
  const lines = block.split('\n')
  return (
    lines.some((line) => line.startsWith(':')) &&
    lines.every((line) => line === '' || line.startsWith(':'))
  )
}

/**
 * Live stream for one conversation. Uses `fetch` with the browser
 * session cookie (like `request.ts`) instead of `EventSource`, so a
 * 401 reads like any other expired request and reconnect policy stays
 * here: resume after the last seq, back off 1/2/4s up to 15s, and
 * after three failures poll the store (1.5s while work runs, 10s
 * otherwise) until stopped.
 */
export function useAssistantStream(conversationId: Ref<number | null>) {
  const router = useRouter()
  const store = useAssistantStore()
  const state = ref<ConnectionState>('idle')
  let controller: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  let running = false
  let failures = 0

  function setState(next: ConnectionState) {
    state.value = next
    store.connection = next
  }

  function clearTimer() {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function pollDelay(): number {
    const id = conversationId.value
    if (id === null) return 10000
    const thread = store.threads[id]
    const busy =
      thread?.messages.some(
        (m) => m.role === 'assistant' && (m.state === 'pending' || m.state === 'running'),
      ) || thread?.proposals.some((p) => p.state === 'applying')
    return busy ? 1500 : 10000
  }

  function schedule(fn: () => void, ms: number) {
    clearTimer()
    timer = setTimeout(() => {
      timer = null
      fn()
    }, ms)
  }

  function schedulePoll() {
    setState('polling')
    schedule(() => {
      void pollNow().then(() => {
        // Polling is a fallback, not a migration: each cycle tries the
        // stream again, and its failure path re-enters polling here.
        if (running) {
          // Keep failures at the polling threshold across the probe:
          // a failed probe must go straight back to polling on the
          // 1.5s/10s cadence, not restart the 1/2/4s back-off.
          failures = Math.max(failures, MAX_STREAM_FAILURES)
          void connect()
        }
      })
    }, pollDelay())
  }

  async function pollNow() {
    const id = conversationId.value
    if (id === null) return
    try {
      await store.pollThread(id)
    } catch {
      // Polling retries on its own cadence.
    }
  }

  function handleFailure() {
    failures += 1
    if (failures >= MAX_STREAM_FAILURES) {
      schedulePoll()
      return
    }
    setState('reconnecting')
    schedule(() => {
      void connect()
    }, backoffMs(failures))
  }

  async function reloadUnloadedThread(id: number) {
    if (!running || conversationId.value !== id) return
    if (store.threadFor(id).loaded) {
      void connect()
      return
    }
    try {
      await store.openConversation(id)
    } catch {
      // Ride the existing back-off/polling path instead of sitting
      // deaf until the panel is closed and reopened.
      if (running && conversationId.value === id) handleFailure()
      return
    }
    if (running && conversationId.value === id) void connect()
  }

  async function connect() {
    const id = conversationId.value
    if (id === null || !running) return
    // Stream only once the snapshot is loaded: connecting earlier
    // replays every event from the cached seq (0 on first open). A
    // failed snapshot load leaves `loaded` false forever, so schedule
    // a reload instead of returning silently.
    if (!store.threadFor(id).loaded) {
      schedule(() => {
        void reloadUnloadedThread(id)
      }, UNLOADED_THREAD_RETRY_MS)
      return
    }
    clearTimer()
    // Switching conversations (or reconnecting) must not leave the old
    // stream running until the server's 10-minute close; abort it.
    controller?.abort()
    const mine = new AbortController()
    controller = mine
    setState(failures > 0 ? 'reconnecting' : 'connecting')
    // A stream whose headers never arrive must not stall the panel in
    // "connecting" forever: abort and let the failure path reconnect
    // or fall back to polling.
    const connectTimeout = setTimeout(() => mine.abort(), 20000)
    const thread = store.threadFor(id)
    const after = thread.lastSeq
    let response: Response
    try {
      const baseUrl = import.meta.env.VITE_API_BASE_URL || ''
      response = await fetch(`${baseUrl}/api/v1/assistant/conversations/${id}/events?after=${after}`, {
        headers: { Accept: 'text/event-stream' },
        credentials: 'include',
        signal: mine.signal,
      })
    } catch {
      clearTimeout(connectTimeout)
      // A superseded stream (aborted by a newer connect) must not count
      // as a failure for the current conversation.
      if (running && controller === mine) handleFailure()
      return
    }
    clearTimeout(connectTimeout)
    if (!response.ok || !response.body) {
      // An expired session will not heal by polling: take the same
      // session-expired path as any other expired request (the login
      // page) instead of sitting on an offline banner forever.
      if (response.status === 401 && running && controller === mine) {
        running = false
        clearTimer()
        setState('idle')
        // Clear the cached session first: the router guard bounces an
        // authenticated visit to /login back home, so the push alone
        // would be a no-op and strand the panel on an expired session.
        clearAuth()
        void router?.push('/login').catch(() => undefined)
        return
      }
      if (running && controller === mine) handleFailure()
      return
    }
    clearTimer()
    setState('live')
    // A stream that connected proves the network is back: send
    // anything queued while the panel was closed or offline.
    void store.flushOfflineQueue().catch(() => undefined)
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let cleanEof = false
    let delivered = false
    let watchdog: ReturnType<typeof setTimeout> | null = null
    const armWatchdog = () => {
      if (watchdog !== null) clearTimeout(watchdog)
      watchdog = setTimeout(() => mine.abort(), STREAM_STALL_MS)
    }
    armWatchdog()
    try {
      for (;;) {
        const { done, value } = await reader.read()
        if (done) {
          cleanEof = true
          break
        }
        armWatchdog()
        buffer += decoder.decode(value, { stream: true })
        let boundary = buffer.indexOf('\n\n')
        while (boundary >= 0) {
          const block = buffer.slice(0, boundary)
          buffer = buffer.slice(boundary + 2)
          const event = parseSseBlock(block)
          if (event) {
            delivered = true
            failures = 0
            store.applyEvent(id, event)
          } else if (isCommentBlock(block)) {
            // A heartbeat chunk is not an event, but it proves the
            // real stream is talking — count it delivered so the
            // server's clean ten-minute close reconnects promptly
            // instead of counting as a failure.
            delivered = true
            failures = 0
          }
          boundary = buffer.indexOf('\n\n')
        }
      }
    } catch {
      // Fall through to reconnect handling.
    }
    if (watchdog !== null) clearTimeout(watchdog)
    if (running && controller === mine) {
      if (cleanEof && delivered) {
        // The server closes the stream cleanly after ten minutes so
        // no proxy holds one connection for good. That is not a
        // failure, but reconnecting still waits a second so a busy
        // loop cannot spin fetches back-to-back. A clean EOF that
        // delivered no event was not a stream at all (SPA fallback,
        // captive portal) and counts as a failure below.
        failures = 0
        schedule(() => {
          void connect()
        }, 1000)
        return
      }
      handleFailure()
    }
  }

  function start() {
    if (running) return
    running = true
    failures = 0
    void connect()
  }

  // The dock starts the stream before a conversation may exist (it is
  // created asynchronously on open); connect as soon as one appears
  // and its snapshot has loaded.
  watch(
    [
      conversationId,
      () => {
        const id = conversationId.value
        return id === null ? false : (store.threads[id]?.loaded ?? false)
      },
    ],
    ([id, loaded]) => {
      if (running && id !== null && loaded) void connect()
    },
  )

  function stop() {
    running = false
    clearTimer()
    controller?.abort()
    controller = null
    setState('idle')
  }

  onUnmounted(stop)

  return { state, start, stop, pollNow }
}
