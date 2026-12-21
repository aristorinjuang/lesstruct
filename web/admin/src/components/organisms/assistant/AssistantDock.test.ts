import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import AssistantDock from './AssistantDock.vue'
import { useConfig } from '@/composables/useConfig'
import { useRoleStore } from '@/stores/domain/role'
import { useAssistantStore } from '@/stores/domain/assistant'
import { clearAuth, setSession, useAuth } from '@/composables/useAuth'
import api from '@/utils/request'

vi.mock('@/utils/request', () => ({
  ApiError: class ApiError extends Error {},
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
  },
}))

const conversation = {
  id: 1, ownerId: 1, title: 'First chat', status: 'active',
  createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
}

describe('AssistantDock', () => {
  let pinia: Pinia
  let dockWrapper: { unmount: () => void } | null = null
  const { assistantEnabled } = useConfig()

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    assistantEnabled.value = true
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/roles')) {
        return { data: { data: { roles: [], me: { role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true } } } } as never
      }
      if (path.endsWith('/conversations')) {
        return { data: { data: [conversation] } } as never
      }
      if (path.includes('/conversations/')) {
        return { data: { data: { conversation, messages: [], proposals: [], lastSeq: 0 } } } as never
      }
      if (path.includes('/site-brief')) {
        return { data: { data: { exists: false, brief: {} } } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 2, hasSiteBrief: false } } } as never
    })
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => undefined)))
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 })
  })

  afterEach(() => {
    dockWrapper?.unmount()
    dockWrapper = null
    document.body.innerHTML = ''
    assistantEnabled.value = false
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  async function mountDock(beforeMount?: (store: ReturnType<typeof useAssistantStore>) => void) {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: { template: '<div />' } },
        { path: '/assistant', name: 'assistant', component: { template: '<div />' } },
        { path: '/assistant/:id', name: 'assistant-conversation', component: { template: '<div />' } },
      ],
    })
    await router.push('/')
    const roleStore = useRoleStore()
    roleStore.me = { role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true }
    const store = useAssistantStore()
    store.status = {
      enabled: true, maxReadRounds: 3, maxContextMessages: 30, dailyTokens: 0,
      todayTokens: 0, pendingProposals: 2, hasSiteBrief: false,
      maxConversationsPerUser: 20, sendsPerMinute: 10,
    }
    beforeMount?.(store)
    const wrapper = mount(AssistantDock, {
      global: { plugins: [pinia, router] },
      attachTo: document.body,
    })
    dockWrapper = wrapper
    await flushPromises()
    return { wrapper, store, router }
  }

  it('shows the floating button with the waiting-proposals badge', async () => {
    const { wrapper } = await mountDock()
    const fab = wrapper.find('.ast-dock__fab')
    expect(fab.exists()).toBe(true)
    expect(fab.text()).toContain('Assistant')
    expect(wrapper.find('.ast-dock__badge').text()).toBe('2')
  })

  it('opens the panel and closes it again', async () => {
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    expect(wrapper.find('.ast-dock__handle').exists()).toBe(true)
    expect(wrapper.find('.ast-dock__panel').attributes('role')).toBe('dialog')

    await wrapper.find('button[aria-label="Close"]').trigger('click')
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
  })

  it('opens when another surface requests the panel for a comment reply', async () => {
    const { wrapper, store } = await mountDock()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    store.requestCommentReply({ id: 7 })
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    expect(wrapper.text()).toContain('Comment #7')
    expect(wrapper.find('.ast-dock__panel textarea').exists()).toBe(true)
    // The preset draft persists per user in localStorage; clear it
    // so later tests in this file start from an empty composer.
    localStorage.clear()
  })

  it('clears a handed-over comment context when the panel closes without sending', async () => {
    const { wrapper, store } = await mountDock()
    store.requestCommentReply({ id: 7 })
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    expect(store.pendingContextLabel).toBe('Comment #7')
    expect(store.draftFor(1)).toBe('Please draft a reply to this comment.')

    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    expect(store.pendingContextLabel).toBeNull()
    // The prefilled ask goes with the chip: a later send in this
    // thread must not ask for a reply to a comment it no longer
    // names.
    expect(store.draftFor(1)).toBe('')
    localStorage.clear()
  })

  it('keeps a handed-over comment when the dock lands on another thread than the previously active one', async () => {
    const landed = { ...conversation, id: 2, title: 'Landed chat' }
    const { wrapper, store } = await mountDock()
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/roles')) {
        return { data: { data: { roles: [], me: { role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true } } } } as never
      }
      if (path.endsWith('/conversations')) {
        return { data: { data: [landed] } } as never
      }
      if (path.includes('/conversations/2')) {
        return { data: { data: { conversation: landed, messages: [], proposals: [], lastSeq: 0 } } } as never
      }
      if (path.includes('/site-brief')) {
        return { data: { data: { exists: false, brief: {} } } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })
    localStorage.clear()
    store.conversations = []
    store.activeConversationId = 1
    store.setDraft(1, '')
    store.setDraft(2, '')
    store.requestCommentReply({ id: 7 })
    await flushPromises()
    await nextTick()
    await flushPromises()

    // The thread mounts only on the landed conversation, so the
    // chip survives and the prefilled ask lands in that thread's
    // draft, not the previously active thread's.
    expect(store.activeConversationId).toBe(2)
    expect(store.draftFor(2)).toBe('Please draft a reply to this comment.')
    expect(store.draftFor(1)).toBe('')
    expect(wrapper.find('.ast-context-chip').exists()).toBe(true)
    expect(wrapper.find('.ast-context-chip').text()).toContain('Comment #7')
    localStorage.clear()
  })

  it('opens on mount when the open signal arrived before the lazy dock mounted', async () => {
    const { wrapper, store } = await mountDock((s) => s.requestAssistantDock())
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    // Handled signals are zeroed so a remount does not replay them.
    expect(store.dockOpenSignal).toBe(0)
  })

  it('the notification switch turns notices off', async () => {
    vi.stubGlobal(
      'Notification',
      class {
        static permission = 'granted'
      },
    )
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const toggle = wrapper.find('.ast-dock__notices-label')
    expect(toggle.text()).toContain('Notify me when work finishes')
    const checkbox = wrapper.find('.ast-dock__notices-label input')
    expect((checkbox.element as HTMLInputElement).checked).toBe(true)
    await checkbox.setValue(false)
    expect(localStorage.getItem('lesstruct_assistant_notifications')).toBe('off')
    expect((checkbox.element as HTMLInputElement).checked).toBe(false)
    localStorage.clear()
  })

  it('hides the notices switch when the browser has no Notification API', async () => {
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__notices-label').exists()).toBe(false)
  })

  it('hides the notices switch when notification permission is denied', async () => {
    vi.stubGlobal(
      'Notification',
      class {
        static permission = 'denied'
      },
    )
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__notices-label').exists()).toBe(false)
  })

  it('asks for notification permission when closed while work runs, and hides the switch after a denial', async () => {
    class FakeNotification {
      static permission: NotificationPermission = 'default'
      static requestPermission = vi.fn(async () => {
        FakeNotification.permission = 'denied'
        return 'denied' as NotificationPermission
      })
    }
    vi.stubGlobal('Notification', FakeNotification)
    localStorage.removeItem('lesstruct_assistant_notification_asked')
    const { wrapper, store } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    // While permission is still 'default' nothing would arrive, so
    // no switch is offered yet.
    expect(wrapper.find('.ast-dock__notices-label').exists()).toBe(false)

    store.upsertMessage(store.threadFor(1), {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    } as never)
    expect(store.anyRunning).toBe(true)

    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1)
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)

    // The denial decided during the close is picked up: reopening
    // no longer offers a switch the browser will never honour.
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    expect(wrapper.find('.ast-dock__notices-label').exists()).toBe(false)
    localStorage.clear()
  })

  it('does not ask for notification permission on close when notices are off', async () => {
    class FakeNotification {
      static permission: NotificationPermission = 'default'
      static requestPermission = vi.fn(async () => 'granted' as NotificationPermission)
    }
    vi.stubGlobal('Notification', FakeNotification)
    localStorage.clear()
    localStorage.setItem('lesstruct_assistant_notifications', 'off')
    localStorage.removeItem('lesstruct_assistant_notification_asked')
    const { wrapper, store } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()

    store.upsertMessage(store.threadFor(1), {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    } as never)
    expect(store.anyRunning).toBe(true)

    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    expect(FakeNotification.requestPermission).not.toHaveBeenCalled()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    localStorage.clear()
  })

  it('reveals the notices switch after permission is granted on close', async () => {
    class FakeNotification {
      static permission: NotificationPermission = 'default'
      static requestPermission = vi.fn(async () => {
        FakeNotification.permission = 'granted'
        return 'granted' as NotificationPermission
      })
    }
    vi.stubGlobal('Notification', FakeNotification)
    localStorage.clear()
    const { wrapper, store } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__notices-label').exists()).toBe(false)

    store.upsertMessage(store.threadFor(1), {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    } as never)
    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1)

    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const toggle = wrapper.find('.ast-dock__notices-label')
    expect(toggle.exists()).toBe(true)
    const checkbox = wrapper.find('.ast-dock__notices-label input')
    expect((checkbox.element as HTMLInputElement).checked).toBe(true)
    localStorage.clear()
  })

  it('returns focus to the floating button on close', async () => {
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    const fab = wrapper.find('.ast-dock__fab')
    expect(fab.exists()).toBe(true)
    expect(document.activeElement).toBe(fab.element)
  })

  it('keeps polling a running thread after close until it settles', async () => {
    const { wrapper, store } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const runningMessage = {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    }
    store.upsertMessage(store.threadFor(1), runningMessage as never)
    expect(store.anyRunning).toBe(true)

    let pollCalls = 0
    let settled = false
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/messages')) {
        pollCalls += 1
        return {
          data: {
            data: {
              messages: [{ ...runningMessage, state: settled ? 'complete' : 'running' }],
              events: [],
              lastSeq: 0,
            },
          },
        } as never
      }
      if (path.includes('/proposals')) {
        return { data: { data: [] } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })

    vi.useFakeTimers()
    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await nextTick()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)

    await vi.advanceTimersByTimeAsync(10000)
    expect(pollCalls).toBe(1)
    expect(store.anyRunning).toBe(true)

    settled = true
    await vi.advanceTimersByTimeAsync(10000)
    expect(pollCalls).toBe(2)
    expect(store.anyRunning).toBe(false)

    await vi.advanceTimersByTimeAsync(30000)
    expect(pollCalls).toBe(2)
  })

  it('starts polling a running thread that appears while the panel stays closed', async () => {
    const { store } = await mountDock()
    const runningMessage = {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    }
    let pollCalls = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/messages')) {
        pollCalls += 1
        return {
          data: {
            data: {
              messages: [{ ...runningMessage, state: 'complete' }],
              events: [],
              lastSeq: 0,
            },
          },
        } as never
      }
      if (path.includes('/proposals')) {
        return { data: { data: [] } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })

    vi.useFakeTimers()
    // No open->close transition: work simply appears while closed
    // (e.g. the owner left the full page mid-turn).
    store.upsertMessage(store.threadFor(1), runningMessage as never)
    await nextTick()
    expect(store.anyRunning).toBe(true)

    await vi.advanceTimersByTimeAsync(10000)
    expect(pollCalls).toBe(1)
    expect(store.anyRunning).toBe(false)
  })

  it('skips the status poll while the document is hidden', async () => {
    // Fake timers must be installed before mount: the status poll
    // interval starts on mount, and only the timer functions (not
    // setImmediate, which flushPromises needs) are faked.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    await mountDock()
    let statusCalls = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path === '/api/v1/assistant') statusCalls += 1
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })
    Object.defineProperty(document, 'hidden', { configurable: true, writable: true, value: true })
    await vi.advanceTimersByTimeAsync(10000)
    expect(statusCalls).toBe(0)
    Object.defineProperty(document, 'hidden', { configurable: true, writable: true, value: false })
    await vi.advanceTimersByTimeAsync(10000)
    expect(statusCalls).toBe(1)
  })

  it('traps Tab focus inside the open panel', async () => {
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const textarea = wrapper.find('.ast-dock__panel textarea')
    ;(textarea.element as HTMLTextAreaElement).focus()
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }),
    )
    const first = wrapper.find('.ast-dock__fullpage-btn')
    expect(document.activeElement).toBe(first.element)
  })

  it('shows Offline, not Reconnecting, while offline', async () => {
    const { wrapper, store } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    store.connection = 'offline'
    await nextTick()
    expect(wrapper.text()).toContain('Offline')
    expect(wrapper.text()).not.toContain('Reconnecting…')
  })

  it('uses the sheet panel class at phone width', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 390 })
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const panel = wrapper.find('.ast-dock__panel')
    expect(panel.exists()).toBe(true)
    expect(panel.classes()).toContain('ast-dock__panel')
    expect(wrapper.find('.ast-dock__handle').exists()).toBe(true)
  })

  it('does not closed-poll while the full assistant page streams', async () => {
    const { store, router } = await mountDock()
    const runningMessage = {
      id: 99, conversationId: 1, role: 'assistant', text: '', state: 'running',
      promptTokens: 0, completionTokens: 0, createdAt: '',
    }
    let pollCalls = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/messages')) {
        pollCalls += 1
        return {
          data: {
            data: {
              messages: [{ ...runningMessage, state: 'complete' }],
              events: [],
              lastSeq: 0,
            },
          },
        } as never
      }
      if (path.includes('/proposals')) {
        return { data: { data: [] } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })

    vi.useFakeTimers()
    await router.push('/assistant/1')
    await nextTick()
    store.upsertMessage(store.threadFor(1), runningMessage as never)
    await nextTick()
    await vi.advanceTimersByTimeAsync(20000)
    expect(pollCalls).toBe(0)

    await router.push('/')
    await nextTick()
    await vi.advanceTimersByTimeAsync(10000)
    expect(pollCalls).toBe(1)
  })

  it('drops the previous user capabilities on an account switch without reload', async () => {
    const { wrapper } = await mountDock()
    expect(wrapper.find('.ast-dock__fab').exists()).toBe(true)
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/roles')) {
        return {
          data: {
            data: {
              roles: [],
              me: { role: 'Contributor', postTypes: [], publish: false, media: false, comments: false, isAdmin: false },
            },
          },
        } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })
    clearAuth()
    setSession({ id: 2, username: 'contrib', role: 'Contributor' })
    await flushPromises()
    expect(wrapper.find('.ast-dock__fab').exists()).toBe(false)
    clearAuth()
    setSession({ id: 1, username: 'admin', role: 'Admin' })
    await flushPromises()
  })

  it('does not focus the composer when opened on a phone', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 390 })
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const textarea = wrapper.find('.ast-dock__panel textarea')
    expect(textarea.exists()).toBe(true)
    expect(document.activeElement).not.toBe(textarea.element)
    // Focus moves into the aria-modal sheet itself instead of the
    // body (the FAB unmounts while open); tabindex=-1 keeps that
    // from raising the keyboard like a textarea focus would.
    const panel = wrapper.find('.ast-dock__panel')
    expect(panel.attributes('tabindex')).toBe('-1')
    expect(document.activeElement).toBe(panel.element)
  })

  it('focuses the composer when opened on a wide screen', async () => {
    const { wrapper } = await mountDock()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await flushPromises()
    const textarea = wrapper.find('.ast-dock__panel textarea')
    expect(textarea.exists()).toBe(true)
    expect(document.activeElement).toBe(textarea.element)
  })

  it('retries a failed first open with back-off and immediately on online', async () => {
    const { wrapper, store } = await mountDock()
    store.conversations = []
    store.activeConversationId = null
    let attempts = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.endsWith('/conversations')) {
        attempts += 1
        if (attempts <= 2) throw new Error('network down')
        return { data: { data: [conversation] } } as never
      }
      if (path.includes('/conversations/')) {
        return { data: { data: { conversation, messages: [], proposals: [], lastSeq: 0 } } } as never
      }
      if (path.includes('/site-brief')) {
        return { data: { data: { exists: false, brief: {} } } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })

    vi.useFakeTimers()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    expect(wrapper.text()).toContain('Reconnecting…')
    expect(store.activeConversationId).toBeNull()
    expect(wrapper.find('.ast-dock__panel textarea').exists()).toBe(false)
    expect(attempts).toBe(1)

    await vi.advanceTimersByTimeAsync(1000)
    expect(attempts).toBe(2)
    expect(store.activeConversationId).toBeNull()
    expect(wrapper.text()).toContain('Reconnecting…')

    window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(0)
    expect(attempts).toBe(3)
    expect(store.activeConversationId).toBe(1)
    expect(wrapper.find('.ast-dock__panel textarea').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('Reconnecting…')
  })

  it('a failed first open while offline shows Offline, not Reconnecting', async () => {
    Object.defineProperty(navigator, 'onLine', { configurable: true, value: false })
    try {
      const { wrapper, store } = await mountDock()
      store.conversations = []
      store.activeConversationId = null
      vi.mocked(api.get).mockImplementation(async (path: string) => {
        if (path.endsWith('/conversations')) throw new Error('network down')
        if (path.includes('/site-brief')) {
          return { data: { data: { exists: false, brief: {} } } } as never
        }
        return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
      })

      vi.useFakeTimers()
      await wrapper.find('.ast-dock__fab').trigger('click')
      await vi.advanceTimersByTimeAsync(0)
      expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
      expect(store.connection).toBe('offline')
      expect(wrapper.text()).toContain('Offline')
      expect(wrapper.text()).not.toContain('Reconnecting…')
    } finally {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: true })
    }
  })

  it('a 401 on first open clears the session and stops retrying', async () => {
    const { wrapper, router } = await mountDock()
    let detailAttempts = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/roles')) {
        return { data: { data: { roles: [], me: { role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true } } } } as never
      }
      if (path.endsWith('/conversations')) {
        return { data: { data: [conversation] } } as never
      }
      if (path.includes('/conversations/')) {
        detailAttempts += 1
        throw Object.assign(new Error('unauthorized'), { statusCode: 401 })
      }
      if (path.includes('/site-brief')) {
        return { data: { data: { exists: false, brief: {} } } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })
    setSession({ id: 1, username: 'admin', role: 'Admin' })
    await flushPromises()

    vi.useFakeTimers()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    await flushPromises()
    expect(detailAttempts).toBe(1)
    expect(useAuth().userId.value).toBeNull()
    expect(router.currentRoute.value.path).toBe('/login')

    await vi.advanceTimersByTimeAsync(20000)
    expect(detailAttempts).toBe(1)
  })

  it('a 404 on first open reloads the conversation list before retrying', async () => {
    const { wrapper, store } = await mountDock()
    const second = { ...conversation, id: 2, title: 'Second chat' }
    let listCalls = 0
    let staleAttempts = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.includes('/roles')) {
        return { data: { data: { roles: [], me: { role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true } } } } as never
      }
      if (path.endsWith('/conversations')) {
        listCalls += 1
        return { data: { data: [second] } } as never
      }
      if (path.includes('/conversations/1')) {
        staleAttempts += 1
        throw Object.assign(new Error('not found'), { statusCode: 404 })
      }
      if (path.includes('/conversations/2')) {
        return { data: { data: { conversation: second, messages: [], proposals: [], lastSeq: 0 } } } as never
      }
      if (path.includes('/site-brief')) {
        return { data: { data: { exists: false, brief: {} } } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })

    vi.useFakeTimers()
    await wrapper.find('.ast-dock__fab').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(staleAttempts).toBe(1)
    expect(listCalls).toBe(1)
    expect(wrapper.text()).toContain('Reconnecting…')

    await vi.advanceTimersByTimeAsync(1000)
    expect(store.activeConversationId).toBe(2)
    expect(staleAttempts).toBe(1)
    expect(wrapper.find('.ast-dock__panel textarea').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('Reconnecting…')
  })

  it('does not open the panel with Ctrl+K on the full assistant page', async () => {
    const { wrapper, router } = await mountDock()
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }),
    )
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
    await wrapper.find('button[aria-label="Close"]').trigger('click')
    await flushPromises()
    await router.push('/assistant/1')
    await nextTick()
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }),
    )
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
  })

  it('does not open the panel with Ctrl+K while a modal is open', async () => {
    const { wrapper } = await mountDock()
    const overlay = document.createElement('div')
    overlay.className = 'modal__overlay'
    document.body.appendChild(overlay)
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }),
    )
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    overlay.remove()
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }),
    )
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(true)
  })

  it('hides when the assistant is off', async () => {
    assistantEnabled.value = false
    const { wrapper } = await mountDock()
    expect(wrapper.find('.ast-dock__fab').exists()).toBe(false)
  })

  it('flushes the offline queue on mount while the panel is closed', async () => {
    let flushSpy: ReturnType<typeof vi.spyOn> | null = null
    const { wrapper } = await mountDock((store) => {
      flushSpy = vi.spyOn(store, 'flushOfflineQueue').mockResolvedValue()
    })
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    expect(flushSpy).toHaveBeenCalledTimes(1)
  })

  it('flushes the offline queue on online even while the panel is closed', async () => {
    let flushSpy: ReturnType<typeof vi.spyOn> | null = null
    const { wrapper } = await mountDock((store) => {
      flushSpy = vi.spyOn(store, 'flushOfflineQueue').mockResolvedValue()
    })
    await flushPromises()
    vi.mocked(flushSpy!).mockClear()
    window.dispatchEvent(new Event('online'))
    await flushPromises()
    expect(wrapper.find('.ast-dock__panel').exists()).toBe(false)
    expect(flushSpy).toHaveBeenCalledTimes(1)
  })

  it('polls the conversation list every ten seconds while closed', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    await mountDock()
    let listCalls = 0
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.endsWith('/conversations')) {
        listCalls += 1
        return { data: { data: [conversation] } } as never
      }
      return { data: { data: { enabled: true, pendingProposals: 0, hasSiteBrief: false } } } as never
    })
    await vi.advanceTimersByTimeAsync(10000)
    expect(listCalls).toBe(1)
    await vi.advanceTimersByTimeAsync(10000)
    expect(listCalls).toBe(2)
  })
})
