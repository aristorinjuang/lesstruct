import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { effectScope, nextTick } from 'vue'
import { useAssistantNotifications } from './useAssistantNotifications'
import { useAssistantStore } from '@/stores/domain/assistant'
import type { Proposal } from '@/types/assistant'

vi.mock('@/utils/request', () => ({
  default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

class FakeNotification {
  static permission: NotificationPermission = 'granted'
  static instances: Array<{ title: string; body?: string }> = []
  static requestPermission = vi.fn(async () => 'granted' as NotificationPermission)

  constructor(title: string, options?: { body?: string }) {
    FakeNotification.instances.push({ title, body: options?.body })
  }
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', {
    configurable: true,
    writable: true,
    value: hidden,
  })
}

function makeProposal(overrides: Partial<Proposal> = {}): Proposal {
  return {
    id: 9,
    conversationId: 1,
    messageId: 10,
    kind: 'theme.generate',
    title: 'Create theme "candle-shop"',
    state: 'applying',
    confirmedBy: 1,
    createdAt: '2026-12-19T00:00:00Z',
    decidedAt: '',
    appliedAt: '',
    arguments: { name: 'candle-shop' },
    ...overrides,
  }
}

describe('useAssistantNotifications', () => {
  let pinia: Pinia

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    localStorage.clear()
    FakeNotification.instances = []
    FakeNotification.permission = 'granted'
    FakeNotification.requestPermission.mockResolvedValue('granted')
    setHidden(true)
    vi.stubGlobal('Notification', FakeNotification)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    setHidden(true)
  })

  it('notifies once when work finishes in a hidden tab', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.proposals = [makeProposal()]
    thread.messages = [
      {
        id: 11, conversationId: 1, role: 'assistant', text: '', state: 'running',
        promptTokens: 0, completionTokens: 0, createdAt: '',
      },
    ]

    const scope = effectScope()
    scope.run(() => useAssistantNotifications())
    // Seeded states announce nothing.
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)

    store.upsertProposal(thread, makeProposal({ state: 'applied' }))
    await nextTick()
    expect(FakeNotification.instances).toEqual([
      { title: 'AI assistant', body: 'Theme "candle-shop" is ready.' },
    ])

    store.upsertMessage(thread, {
      id: 11, conversationId: 1, role: 'assistant', text: 'Done', state: 'complete',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    })
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(2)
    expect(FakeNotification.instances[1]?.body).toBe('The assistant finished its reply.')
    scope.stop()
  })

  it('notifies when an apply fails in a hidden tab', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.proposals = [makeProposal()]
    thread.messages = []

    const scope = effectScope()
    scope.run(() => useAssistantNotifications())
    // Seeded states announce nothing.
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)

    store.upsertProposal(thread, makeProposal({ state: 'failed' }))
    await nextTick()
    expect(FakeNotification.instances).toEqual([
      { title: 'AI assistant', body: 'Create theme "candle-shop" failed.' },
    ])

    // The same failed state polled again is not news twice.
    store.upsertProposal(thread, makeProposal({ state: 'failed' }))
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(1)
    scope.stop()
  })

  it('notifies when a reply fails in a hidden tab, but stays silent when it is stopped', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.proposals = []
    thread.messages = [
      {
        id: 11, conversationId: 1, role: 'assistant', text: '', state: 'running',
        promptTokens: 0, completionTokens: 0, createdAt: '',
      },
      {
        id: 12, conversationId: 1, role: 'assistant', text: '', state: 'running',
        promptTokens: 0, completionTokens: 0, createdAt: '',
      },
    ]

    const scope = effectScope()
    scope.run(() => useAssistantNotifications())
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)

    store.upsertMessage(thread, {
      id: 11, conversationId: 1, role: 'assistant', text: '', state: 'failed',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    })
    await nextTick()
    expect(FakeNotification.instances).toEqual([
      { title: 'AI assistant', body: 'The assistant could not finish its reply.' },
    ])

    // A turn stopped on another device is deliberate, not a
    // failure: no "could not finish" notice.
    store.upsertMessage(thread, {
      id: 12, conversationId: 1, role: 'assistant', text: 'Partial…', state: 'stopped',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    })
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(1)
    scope.stop()
  })

  it('notifies when a follow-up or undo record first lands applied', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.proposals = []
    thread.messages = []

    const scope = effectScope()
    scope.run(() => useAssistantNotifications())
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)

    // Follow-up records are created already applied and never pass
    // through `applying`, so their arrival is the finish. Their
    // titles are finished sentences, so the body is the title as-is.
    store.upsertProposal(
      thread,
      makeProposal({
        id: 12,
        kind: 'followup',
        state: 'applied',
        title: 'Theme candle-shop is live',
        appliedAt: new Date().toISOString(),
      }),
    )
    await nextTick()
    expect(FakeNotification.instances).toEqual([
      { title: 'AI assistant', body: 'Theme candle-shop is live' },
    ])

    store.upsertProposal(
      thread,
      makeProposal({
        id: 13,
        kind: 'undo',
        state: 'applied',
        title: 'Theme candle-shop removed',
        appliedAt: new Date().toISOString(),
      }),
    )
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(2)
    expect(FakeNotification.instances[1]?.body).toBe('Theme candle-shop removed')
    scope.stop()
  })

  it('does not announce an old follow-up first seen on a thread load', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.proposals = []
    thread.messages = []

    const scope = effectScope()
    scope.run(() => useAssistantNotifications())
    await nextTick()

    // A record applied long ago that this tab only now loads (a
    // closed poll filling the thread while hidden) is history,
    // not a finish.
    store.upsertProposal(
      thread,
      makeProposal({
        id: 14,
        kind: 'followup',
        state: 'applied',
        title: 'Theme candle-shop is live',
        appliedAt: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
      }),
    )
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)

    store.upsertProposal(
      thread,
      makeProposal({
        id: 15,
        kind: 'undo',
        state: 'applied',
        title: 'Theme candle-shop removed',
        appliedAt: new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString(),
      }),
    )
    await nextTick()
    expect(FakeNotification.instances).toHaveLength(0)
    scope.stop()
  })

  it('sends nothing while the tab is visible', async () => {
    const scope = effectScope()
    const notifications = scope.run(() => useAssistantNotifications())
    setHidden(false)
    expect(notifications?.notifyFinished('Theme "x" is ready.')).toBe(false)
    expect(FakeNotification.instances).toHaveLength(0)
    scope.stop()
  })

  it('returns false instead of throwing when the Notification constructor throws', async () => {
    vi.stubGlobal(
      'Notification',
      class {
        static permission = 'granted' as NotificationPermission

        constructor() {
          throw new Error('notification unavailable')
        }
      },
    )
    const scope = effectScope()
    const notifications = scope.run(() => useAssistantNotifications())
    expect(() => notifications?.notifyFinished('Theme "x" is ready.')).not.toThrow()
    expect(notifications?.notifyFinished('Theme "x" is ready.')).toBe(false)
    scope.stop()
  })

  it('the switch turns notices off and remembers it', async () => {
    const scope = effectScope()
    const notifications = scope.run(() => useAssistantNotifications())
    notifications?.setEnabled(false)
    expect(localStorage.getItem('lesstruct_assistant_notifications')).toBe('off')
    expect(notifications?.notifyFinished('Theme "x" is ready.')).toBe(false)
    expect(FakeNotification.instances).toHaveLength(0)

    const again = scope.run(() => useAssistantNotifications())
    expect(again?.enabled.value).toBe(false)
    scope.stop()
  })

  it('asks for permission once only', async () => {
    FakeNotification.permission = 'default'
    FakeNotification.requestPermission.mockResolvedValue('denied')
    const scope = effectScope()
    const notifications = scope.run(() => useAssistantNotifications())

    await notifications?.askPermissionOnce()
    await notifications?.askPermissionOnce()
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1)
    expect(
      localStorage.getItem('lesstruct_assistant_notification_asked'),
    ).toBe('1')
    scope.stop()
  })

  it('does not ask again when permission was already decided', async () => {
    FakeNotification.permission = 'denied'
    const scope = effectScope()
    const notifications = scope.run(() => useAssistantNotifications())

    await notifications?.askPermissionOnce()
    expect(FakeNotification.requestPermission).not.toHaveBeenCalled()
    scope.stop()
  })
})
