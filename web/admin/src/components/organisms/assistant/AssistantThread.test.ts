import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import AssistantThread from './AssistantThread.vue'
import { ApiError } from '@/utils/request'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useThemegenStore } from '@/stores/domain/themegen'
import type { Proposal } from '@/types/assistant'

vi.mock('@/utils/request', () => ({
  ApiError: class ApiError extends Error {
    statusCode: number
    code?: string
    constructor(message: string, statusCode: number, code?: string) {
      super(message)
      this.name = 'ApiError'
      this.statusCode = statusCode
      this.code = code
    }
  },
  default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn() }),
  useRoute: () => ({ params: {}, name: 'assistant', meta: { title: 'Assistant' } }),
}))

function makeProposal(overrides: Partial<Proposal> = {}): Proposal {
  return {
    id: 9,
    conversationId: 1,
    messageId: 10,
    kind: 'theme.generate',
    title: 'Create theme "candle-shop"',
    state: 'proposed',
    confirmedBy: 1,
    createdAt: '2026-12-19T00:00:00Z',
    decidedAt: '',
    appliedAt: '',
    ...overrides,
  }
}

describe('AssistantThread', () => {
  let pinia: Pinia
  const mounted: Array<{ unmount: () => void }> = []

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    sessionStorage.clear()
    localStorage.clear()
  })

  afterEach(() => {
    for (const wrapper of mounted) wrapper.unmount()
    mounted.length = 0
    document.body.innerHTML = ''
  })

  function seed(proposal: Proposal) {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = [
      {
        id: 10, conversationId: 1, role: 'owner', text: 'Make me a theme',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:00Z',
      },
    ]
    thread.proposals = [proposal]
    thread.loaded = true
    return store
  }

  function mountThread(store: ReturnType<typeof useAssistantStore>) {
    void store
    const wrapper = mount(AssistantThread, {
      props: { conversationId: 1 },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    mounted.push(wrapper)
    return wrapper
  }

  it('dismissing a stale card rejects the proposal on the server', async () => {
    const store = seed(makeProposal({ localStale: true }))
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(
      makeProposal({ state: 'rejected' }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const dismiss = wrapper.findAll('button').find((b) => b.text().trim() === 'Dismiss')
    expect(dismiss).toBeDefined()
    await dismiss!.trigger('click')
    await flushPromises()
    expect(rejectSpy).toHaveBeenCalledWith(9)
  })

  it('dismissing a failed card rejects it on the server', async () => {
    const store = seed(makeProposal({ state: 'failed', errorMessage: 'boom' }))
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(
      makeProposal({ state: 'rejected' }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const dismiss = wrapper.findAll('button').find((b) => b.text().trim() === 'Dismiss')
    expect(dismiss).toBeDefined()
    await dismiss!.trigger('click')
    await flushPromises()
    expect(rejectSpy).toHaveBeenCalledWith(9)
  })

  it('toasts a failed card action', async () => {
    const store = seed(makeProposal({ kind: 'theme.activate', state: 'proposed' }))
    vi.spyOn(store, 'confirmProposal').mockRejectedValue(new ApiError('confirm exploded', 500))
    const wrapper = mountThread(store)
    await flushPromises()
    const primary = wrapper.findAll('button').find((b) => b.text().trim() === 'Activate')
    expect(primary).toBeDefined()
    await primary!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('confirm exploded')
  })

  it('toasts the fallback, not a plain error message, for a non-ApiError failure', async () => {
    const store = seed(makeProposal({ kind: 'theme.activate', state: 'proposed' }))
    vi.spyOn(store, 'confirmProposal').mockRejectedValue(new Error('signal is aborted without reason'))
    const wrapper = mountThread(store)
    await flushPromises()
    const primary = wrapper.findAll('button').find((b) => b.text().trim() === 'Activate')
    expect(primary).toBeDefined()
    await primary!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Something went wrong. Please try again.')
    expect(wrapper.text()).not.toContain('signal is aborted without reason')
  })

  it('a second click while a card action is in flight does not repeat it', async () => {
    const store = seed(makeProposal({ kind: 'theme.activate', state: 'proposed' }))
    let resolveConfirm: (value: Proposal) => void = () => undefined
    const confirmSpy = vi.spyOn(store, 'confirmProposal').mockImplementation(
      () =>
        new Promise<Proposal>((resolve) => {
          resolveConfirm = resolve
        }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const primary = wrapper.findAll('button').find((b) => b.text().trim() === 'Activate')
    expect(primary).toBeDefined()
    await primary!.trigger('click')
    await flushPromises()
    expect(primary!.attributes('disabled')).toBeDefined()
    await primary!.trigger('click')
    await flushPromises()
    expect(confirmSpy).toHaveBeenCalledTimes(1)
    resolveConfirm(makeProposal({ kind: 'theme.activate', state: 'applying' }))
    await flushPromises()
  })

  it('shows the away banner once the thread has loaded', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = []
    thread.proposals = [
      makeProposal({ state: 'applied', appliedAt: new Date().toISOString() }),
    ]
    thread.loaded = false
    localStorage.setItem(
      'lesstruct_assistant_seen:anon:1',
      String(Date.now() - 60_000),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).not.toContain('While you were away')
    thread.loaded = true
    await nextTick()
    await flushPromises()
    expect(wrapper.text()).toContain('While you were away')
  })

  it("the away banner's Show jumps to the applied card it lists", async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = [
      {
        id: 10, conversationId: 1, role: 'owner', text: 'Make me a theme',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:00Z',
      },
    ]
    thread.proposals = [
      makeProposal({ id: 9, state: 'applied', appliedAt: new Date().toISOString() }),
      makeProposal({ id: 11, state: 'proposed' }),
    ]
    thread.loaded = false
    localStorage.setItem(
      'lesstruct_assistant_seen:anon:1',
      String(Date.now() - 60_000),
    )
    const scrolledTo: string[] = []
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      value: function (this: HTMLElement) {
        scrolledTo.push(this.id)
      },
    })
    const wrapper = mountThread(store)
    await flushPromises()
    thread.loaded = true
    await nextTick()
    await flushPromises()
    const show = wrapper.findAll('button').find((b) => b.text().trim() === 'Show')
    expect(show).toBeDefined()
    await show!.trigger('click')
    expect(scrolledTo).toEqual(['proposal-9'])
  })

  it('switching threads stamps the previous thread seen so the banner does not repeat', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = []
    thread.proposals = [
      makeProposal({ state: 'applied', appliedAt: new Date().toISOString() }),
    ]
    thread.loaded = true
    const seenAt = Date.now() - 60_000
    localStorage.setItem('lesstruct_assistant_seen:anon:1', String(seenAt))
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).toContain('While you were away')
    await wrapper.setProps({ conversationId: 2 })
    await flushPromises()
    expect(Number(localStorage.getItem('lesstruct_assistant_seen:anon:1'))).toBeGreaterThan(
      seenAt,
    )
  })

  it('switching threads drops the prefilled reply ask from the previous draft', async () => {
    const store = seed(makeProposal())
    store.requestCommentReply({ id: 7 })
    const wrapper = mountThread(store)
    await flushPromises()
    expect(store.draftFor(1)).toBe('Please draft a reply to this comment.')
    await wrapper.setProps({ conversationId: 2 })
    await flushPromises()
    // The chip belonged to thread 1, so its prefilled ask leaves
    // with it; thread 2 starts from its own draft.
    expect(store.pendingContextLabel).toBeNull()
    expect(store.draftFor(1)).toBe('')
    expect(store.draftFor(2)).toBe('')
  })

  it('shows the site brief card in the oldest active thread when the oldest is archived', async () => {
    const store = seed(makeProposal())
    store.briefExists = true
    store.brief = { business: 'Candles' }
    const base = {
      ownerId: 1, title: 'T', createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
    }
    store.conversations = [
      { ...base, id: 3, status: 'active' },
      { ...base, id: 2, status: 'active' },
      { ...base, id: 1, status: 'archived' },
    ]
    const wrapper = mount(AssistantThread, {
      props: { conversationId: 2 },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    mounted.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain('Site brief')
    expect(wrapper.text()).toContain('Candles')
  })

  it("a stopped reply's Continue sends a continuation, not the owner's text again", async () => {
    const store = seed(makeProposal())
    store.threadFor(1).messages = [
      ...store.threadFor(1).messages,
      {
        id: 11, conversationId: 1, role: 'assistant', text: 'Partial…',
        state: 'stopped', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:00Z',
      },
    ]
    const sendSpy = vi.spyOn(store, 'sendMessage').mockResolvedValue(null)
    const wrapper = mountThread(store)
    await flushPromises()
    const cont = wrapper.findAll('button').find((b) => b.text().trim() === 'Continue')
    expect(cont).toBeDefined()
    await cont!.trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledWith(1, 'Continue')
  })

  it('a send-failed owner bubble shows Not sent and Retry resends it', async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = [
      {
        id: 10, conversationId: 1, role: 'owner', text: 'Make me a theme',
        state: 'pending', promptTokens: 0, completionTokens: 0,
        clientMessageId: 'c1', pageContext: 'From Themes',
        sendFailed: true, createdAt: '2026-12-19T00:00:00Z',
      },
    ]
    thread.proposals = []
    thread.loaded = true
    const sendSpy = vi.spyOn(store, 'sendMessage').mockResolvedValue(null)
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).toContain('Not sent.')
    const retry = wrapper.findAll('button').find((b) => b.text().trim() === 'Retry')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledWith(1, 'Make me a theme', {
      clientMessageId: 'c1',
      pageContext: 'From Themes',
    })
  })

  it("a failed reply's Try again resends the previous owner text", async () => {
    const store = useAssistantStore()
    const thread = store.threadFor(1)
    thread.messages = [
      {
        id: 10, conversationId: 1, role: 'owner', text: 'Make me a theme',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        pageContext: 'From Themes', createdAt: '2026-12-19T00:00:00Z',
      },
      {
        id: 11, conversationId: 1, role: 'assistant', text: '',
        state: 'failed', promptTokens: 0, completionTokens: 0,
        errorMessage: 'The model is unavailable.', createdAt: '2026-12-19T00:00:01Z',
      },
    ]
    thread.proposals = []
    thread.loaded = true
    const sendSpy = vi.spyOn(store, 'sendMessage').mockResolvedValue(null)
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).toContain('The model is unavailable.')
    const again = wrapper.findAll('button').find((b) => b.text().trim() === 'Try again')
    expect(again).toBeDefined()
    await again!.trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledWith(1, 'Make me a theme', {
      pageContext: 'From Themes',
    })
  })

  it('sending an edit request leaves the old proposal live when the replacement lands', async () => {
    const store = seed(makeProposal())
    const sendSpy = vi.spyOn(store, 'sendMessage').mockResolvedValue({} as never)
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(makeProposal({ state: 'rejected' }))
    const wrapper = mountThread(store)
    await flushPromises()
    const edit = wrapper.findAll('button').find((b) => b.text().trim() === 'Edit request')
    expect(edit).toBeDefined()
    await edit!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('What should change?')
    await wrapper.find('textarea').setValue('make it blue')
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledWith(
      1,
      'About "Create theme "candle-shop"": make it blue',
    )
    // The "About …:" prefix defeats the store's exact-match clear, so
    // the thread clears the submitted draft itself.
    expect(store.draftFor(1)).toBe('')
    expect(rejectSpy).not.toHaveBeenCalled()
    store.threadFor(1).proposals = [
      ...store.threadFor(1).proposals,
      makeProposal({ id: 12, messageId: 11 }),
    ]
    await flushPromises()
    // The old card is not auto-rejected: only the owner dismisses
    // it, since a server-side reject cannot be undone.
    expect(rejectSpy).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Create theme "candle-shop"')
  })

  it('proposals landing for an edit request do not reject the edited card', async () => {
    const store = seed(makeProposal())
    vi.spyOn(store, 'sendMessage').mockResolvedValue({} as never)
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(
      makeProposal({ state: 'rejected' }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const edit = wrapper.findAll('button').find((b) => b.text().trim() === 'Edit request')
    expect(edit).toBeDefined()
    await edit!.trigger('click')
    await flushPromises()
    await wrapper.find('textarea').setValue('make it blue')
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    // A different-kind proposal landing does not reject the card.
    store.threadFor(1).proposals = [
      ...store.threadFor(1).proposals,
      makeProposal({ id: 12, messageId: 11, kind: 'theme.activate', title: 'Activate theme' }),
    ]
    await flushPromises()
    expect(rejectSpy).not.toHaveBeenCalled()
    // Neither does a same-kind replacement: the owner dismisses it.
    store.threadFor(1).proposals = [
      ...store.threadFor(1).proposals,
      makeProposal({ id: 13, messageId: 11 }),
    ]
    await flushPromises()
    expect(rejectSpy).not.toHaveBeenCalled()
  })

  it('an edit turn that ends without a proposal leaves the old card live for later proposals', async () => {
    const store = seed(makeProposal())
    vi.spyOn(store, 'sendMessage').mockImplementation(async () => {
      store.threadFor(1).messages = [
        ...store.threadFor(1).messages,
        {
          id: 11, conversationId: 1, role: 'assistant', text: '', state: 'running',
          promptTokens: 0, completionTokens: 0, createdAt: '2026-12-19T00:00:01Z',
        },
      ]
      return {} as never
    })
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(
      makeProposal({ state: 'rejected' }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const edit = wrapper.findAll('button').find((b) => b.text().trim() === 'Edit request')
    expect(edit).toBeDefined()
    await edit!.trigger('click')
    await flushPromises()
    await wrapper.find('textarea').setValue('make it blue')
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    // The edit turn ends in plain text: no replacement proposal.
    store.threadFor(1).messages = store.threadFor(1).messages.map((m) =>
      m.id === 11 ? { ...m, state: 'complete' as const, text: 'Here is the change.' } : m,
    )
    await flushPromises()
    // A later unrelated proposal must not reject the old card.
    store.threadFor(1).proposals = [
      ...store.threadFor(1).proposals,
      makeProposal({ id: 12, messageId: 11 }),
    ]
    await flushPromises()
    expect(rejectSpy).not.toHaveBeenCalled()
  })

  it('cancelling an edit request leaves the proposal waiting and sends nothing', async () => {
    const store = seed(makeProposal())
    const sendSpy = vi.spyOn(store, 'sendMessage').mockResolvedValue(null)
    const rejectSpy = vi.spyOn(store, 'rejectProposal').mockResolvedValue(makeProposal({ state: 'rejected' }))
    const wrapper = mountThread(store)
    await flushPromises()
    const edit = wrapper.findAll('button').find((b) => b.text().trim() === 'Edit request')
    expect(edit).toBeDefined()
    await edit!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('What should change?')
    const cancel = wrapper.findAll('button').find((b) => b.text().trim() === 'Cancel')
    expect(cancel).toBeDefined()
    await cancel!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('What should change?')
    expect(sendSpy).not.toHaveBeenCalled()
    expect(rejectSpy).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Create theme "candle-shop"')
  })

  it('suggestions show in an idle thread that already has owner messages', async () => {
    const store = seed(makeProposal())
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).toContain('Set up my site')
  })

  it('a second send while one is in flight does not repeat it', async () => {
    const store = seed(makeProposal())
    let resolveSend: (value: unknown) => void = () => undefined
    const sendSpy = vi.spyOn(store, 'sendMessage').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSend = resolve as never
        }),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    await wrapper.find('textarea').setValue('hello')
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.find('button[aria-label="Send"]').attributes('disabled')).toBeDefined()
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledTimes(1)
    resolveSend(null)
    await flushPromises()
    expect(wrapper.find('button[aria-label="Send"]').attributes('disabled')).toBeUndefined()
  })

  it('toasts the server reason when a send is refused', async () => {
    const store = seed(makeProposal())
    const err = new ApiError('Daily limit reached', 429)
    vi.spyOn(store, 'sendMessage').mockRejectedValue(err)
    const wrapper = mountThread(store)
    await flushPromises()
    await wrapper.find('textarea').setValue('hello')
    await wrapper.find('button[aria-label="Send"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Daily limit reached')
  })

  it('does not flash the greeting before the brief has loaded', async () => {
    const store = useAssistantStore()
    store.threadFor(1).messages = []
    store.briefExists = false
    store.briefLoaded = false
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).not.toContain('the Lesstruct AI assistant. I can set up your site')
    store.briefLoaded = true
    await nextTick()
    expect(wrapper.text()).toContain('the Lesstruct AI assistant. I can set up your site')
  })

  it('exposes the thread as a polite log and each card as a labelled group', async () => {
    const store = seed(makeProposal())
    const wrapper = mountThread(store)
    await flushPromises()
    const log = wrapper.find('[role="log"]')
    expect(log.exists()).toBe(true)
    expect(log.attributes('aria-live')).toBe('polite')
    expect(log.attributes('aria-label')).toBe('Conversation')
    const group = wrapper.find('[role="group"]')
    expect(group.exists()).toBe(true)
    expect(group.attributes('aria-label')).toBe('Create theme "candle-shop"')
  })

  it('the composer stop button stops the running assistant message', async () => {
    const store = seed(makeProposal())
    store.threadFor(1).messages = [
      ...store.threadFor(1).messages,
      {
        id: 11, conversationId: 1, role: 'assistant', text: 'Working…',
        state: 'running', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:01Z',
      },
    ]
    const stopSpy = vi.spyOn(store, 'stopMessage').mockResolvedValue()
    const wrapper = mountThread(store)
    await flushPromises()
    const stop = wrapper.find('button[aria-label="Stop"]')
    expect(stop.exists()).toBe(true)
    await stop.trigger('click')
    await flushPromises()
    expect(stopSpy).toHaveBeenCalledWith(11)
  })

  it('a follow-up button on an applied card calls followUp with its action', async () => {
    const store = seed(
      makeProposal({
        state: 'applied',
        appliedAt: new Date().toISOString(),
        followups: [{ action: 'activate', label: 'Activate', theme: 'candle-shop' }],
      }),
    )
    const followUpSpy = vi.spyOn(store, 'followUp').mockResolvedValue(makeProposal({ state: 'applied' }))
    const wrapper = mountThread(store)
    await flushPromises()
    const activate = wrapper.findAll('button').find((b) => b.text().trim() === 'Activate')
    expect(activate).toBeDefined()
    await activate!.trigger('click')
    await flushPromises()
    expect(followUpSpy).toHaveBeenCalledWith(9, 'activate')
  })

  it('the Undo button on an applied card calls followUp with undo', async () => {
    const store = seed(
      makeProposal({
        state: 'applied',
        appliedAt: new Date().toISOString(),
        undo: { theme: 'candle-shop', action: 'delete' },
      }),
    )
    const followUpSpy = vi.spyOn(store, 'followUp').mockResolvedValue(makeProposal({ state: 'applied' }))
    const wrapper = mountThread(store)
    await flushPromises()
    const undo = wrapper.findAll('button').find((b) => b.text().trim() === 'Undo')
    expect(undo).toBeDefined()
    await undo!.trigger('click')
    await flushPromises()
    expect(followUpSpy).toHaveBeenCalledWith(9, 'undo')
  })

  it('the Retry button on a failed card calls followUp with retry', async () => {
    const store = seed(makeProposal({ state: 'failed', errorMessage: 'boom' }))
    const followUpSpy = vi.spyOn(store, 'followUp').mockResolvedValue(makeProposal({ state: 'failed' }))
    const wrapper = mountThread(store)
    await flushPromises()
    const retry = wrapper.findAll('button').find((b) => b.text().trim() === 'Retry')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    expect(followUpSpy).toHaveBeenCalledWith(9, 'retry')
  })

  it('Preview on a theme card previews the theme and opens the site', async () => {
    const store = seed(
      makeProposal({
        kind: 'theme.activate',
        preview: { theme: 'candle-shop' },
      }),
    )
    const themegen = useThemegenStore()
    const previewSpy = vi.spyOn(themegen, 'preview').mockResolvedValue()
    const openSpy = vi.fn()
    vi.stubGlobal('open', openSpy)
    try {
      const wrapper = mountThread(store)
      await flushPromises()
      const preview = wrapper.findAll('button').find((b) => b.text().trim() === 'Preview')
      expect(preview).toBeDefined()
      await preview!.trigger('click')
      await flushPromises()
      expect(previewSpy).toHaveBeenCalledWith('candle-shop')
      expect(openSpy).toHaveBeenCalledWith('/', '_blank', 'noopener')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('the pending bar counts waiting proposals and jumps to the first card', async () => {
    const store = seed(makeProposal())
    const scrolledTo: string[] = []
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      value: function (this: HTMLElement) {
        scrolledTo.push(this.id)
      },
    })
    const wrapper = mountThread(store)
    await flushPromises()
    const bar = wrapper.find('.ast-pending-bar')
    expect(bar.exists()).toBe(true)
    expect(bar.text()).toContain('1 change is waiting for you')
    await bar.trigger('click')
    expect(scrolledTo).toEqual(['proposal-9'])
  })

  it('shows the New messages pill when content arrives while scrolled up, and it jumps to the bottom', async () => {
    const store = seed(makeProposal())
    const wrapper = mountThread(store)
    await flushPromises()
    const scroller = wrapper.find('.ast-thread__scroll')
    const el = scroller.element as HTMLElement
    Object.defineProperties(el, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 200 },
    })
    el.scrollTop = 0
    await scroller.trigger('scroll')
    await flushPromises()
    expect(wrapper.find('.ast-thread__new-pill').exists()).toBe(false)
    store.threadFor(1).messages = [
      ...store.threadFor(1).messages,
      {
        id: 12, conversationId: 1, role: 'assistant', text: 'A fresh reply',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:02Z',
      },
    ]
    await flushPromises()
    await nextTick()
    const pill = wrapper.find('.ast-thread__new-pill')
    expect(pill.exists()).toBe(true)
    expect(pill.text()).toContain('New messages')
    await pill.trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-thread__new-pill').exists()).toBe(false)
  })

  it('a handed-over comment context chips the composer and sends once', async () => {
    const store = seed(makeProposal())
    store.requestCommentReply({ id: 7 })
    let resolveSend: (value: unknown) => void = () => undefined
    const sendSpy = vi.spyOn(store, 'sendMessage').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSend = resolve as never
        }),
    )
    const wrapper = mountThread(store)
    await flushPromises()

    // The chip carries the comment reference (no visitor text), and
    // the composer starts with the ask.
    expect(wrapper.find('.ast-context-chip').text()).toContain('Comment #7')
    expect(wrapper.find('.ast-context-chip').text()).not.toContain('Lovely candles')
    expect(
      wrapper.find('.ast-context-chip__remove').attributes('aria-label'),
    ).toBe('Remove comment context')
    const textarea = wrapper.find('textarea')
    expect((textarea.element as HTMLTextAreaElement).value).toBe(
      'Please draft a reply to this comment.',
    )

    const send = wrapper.find('button[aria-label="Send"]')
    await send.trigger('click')
    await flushPromises()
    // A second click while the send is in flight repeats nothing.
    await send.trigger('click')
    await flushPromises()
    expect(sendSpy).toHaveBeenCalledTimes(1)
    expect(sendSpy).toHaveBeenCalledWith(1, 'Please draft a reply to this comment.', {
      pageContext: 'Comment #7',
    })
    resolveSend(null)
    await flushPromises()
    // The context is one-shot: the chip is gone after the send.
    await nextTick()
    expect(wrapper.find('.ast-context-chip').exists()).toBe(false)
  })

  it('removing the comment chip clears the prefilled reply draft', async () => {
    const store = seed(makeProposal())
    store.requestCommentReply({ id: 7 })
    const wrapper = mountThread(store)
    await flushPromises()
    const textarea = wrapper.find('textarea')
    expect((textarea.element as HTMLTextAreaElement).value).toBe(
      'Please draft a reply to this comment.',
    )
    await wrapper.find('.ast-context-chip__remove').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-context-chip').exists()).toBe(false)
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('')
  })

  it('removing the comment chip keeps an owner-edited draft', async () => {
    const store = seed(makeProposal())
    store.requestCommentReply({ id: 7 })
    const wrapper = mountThread(store)
    await flushPromises()
    await wrapper.find('textarea').setValue('Please draft a reply, but mention shipping')
    await wrapper.find('.ast-context-chip__remove').trigger('click')
    await flushPromises()
    expect(wrapper.find('.ast-context-chip').exists()).toBe(false)
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe(
      'Please draft a reply, but mention shipping',
    )
  })

  it('with more pages unloaded, settled cards for older messages do not dump at the bottom', async () => {
    const store = seed(
      makeProposal({
        id: 20, messageId: 5, state: 'applied', title: 'Old applied theme',
        appliedAt: new Date().toISOString(),
      }),
    )
    store.threadFor(1).hasMore = true
    store.threadFor(1).proposals = [
      ...store.threadFor(1).proposals,
      makeProposal({ id: 21, messageId: 6, state: 'proposed', title: 'Old proposed theme' }),
      makeProposal({ id: 22, messageId: 4, state: 'rejected', title: 'Old rejected theme' }),
    ]
    const wrapper = mountThread(store)
    await flushPromises()
    expect(wrapper.text()).not.toContain('Old applied theme')
    expect(wrapper.text()).not.toContain('Old rejected theme')
    // A live card for an unloaded message still shows.
    expect(wrapper.text()).toContain('Old proposed theme')
    // Once no earlier page is left, every card shows again.
    store.threadFor(1).hasMore = false
    await flushPromises()
    await nextTick()
    expect(wrapper.text()).toContain('Old applied theme')
  })

  it('prepending an earlier page while scrolled up does not raise the New messages pill', async () => {
    const store = seed(makeProposal())
    const wrapper = mountThread(store)
    await flushPromises()
    // Establish the watcher's first/last ids from the loaded thread.
    store.threadFor(1).messages = store.threadFor(1).messages.map((m) =>
      m.id === 10 ? { ...m, text: 'Make me a theme!' } : m,
    )
    await flushPromises()
    const scroller = wrapper.find('.ast-thread__scroll')
    const el = scroller.element as HTMLElement
    Object.defineProperties(el, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 200 },
    })
    el.scrollTop = 0
    await scroller.trigger('scroll')
    await flushPromises()
    store.threadFor(1).messages = [
      {
        id: 5, conversationId: 1, role: 'owner', text: 'Earlier',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:00Z',
      },
      ...store.threadFor(1).messages,
    ]
    await flushPromises()
    await nextTick()
    expect(wrapper.find('.ast-thread__new-pill').exists()).toBe(false)
    // A genuinely new message below still raises it.
    store.threadFor(1).messages = [
      ...store.threadFor(1).messages,
      {
        id: 12, conversationId: 1, role: 'assistant', text: 'A fresh reply',
        state: 'complete', promptTokens: 0, completionTokens: 0,
        createdAt: '2026-12-19T00:00:02Z',
      },
    ]
    await flushPromises()
    await nextTick()
    expect(wrapper.find('.ast-thread__new-pill').exists()).toBe(true)
  })

  it('a repeat confirm toasts This proposal was already handled', async () => {
    const store = seed(makeProposal({ kind: 'theme.activate', state: 'proposed' }))
    vi.spyOn(store, 'confirmProposal').mockRejectedValue(
      new ApiError('raw server wording', 409, 'proposal_not_pending'),
    )
    const wrapper = mountThread(store)
    await flushPromises()
    const primary = wrapper.findAll('button').find((b) => b.text().trim() === 'Activate')
    expect(primary).toBeDefined()
    await primary!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('This proposal was already handled')
    expect(wrapper.text()).not.toContain('raw server wording')
  })

  it('scrolling to the top loads earlier messages', async () => {
    const store = seed(makeProposal())
    store.threadFor(1).hasMore = true
    const loadSpy = vi.spyOn(store, 'loadEarlierMessages').mockResolvedValue()
    const wrapper = mountThread(store)
    await flushPromises()

    const scroller = wrapper.find('.ast-thread__scroll')
    const el = scroller.element as HTMLElement
    Object.defineProperties(el, {
      scrollHeight: { configurable: true, value: 1000 },
      clientHeight: { configurable: true, value: 200 },
    })
    el.scrollTop = 0
    await scroller.trigger('scroll')
    await flushPromises()
    expect(loadSpy).toHaveBeenCalledWith(1)
  })

  it('a failed earlier load keeps the Load earlier button to retry', async () => {
    const store = seed(makeProposal())
    store.threadFor(1).hasMore = true
    const loadSpy = vi
      .spyOn(store, 'loadEarlierMessages')
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValue()
    const wrapper = mountThread(store)
    await flushPromises()
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Load earlier messages')
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
    expect(loadSpy).toHaveBeenCalledTimes(1)
    // The failure caught in the thread leaves the retry in place.
    const retry = wrapper.findAll('button').find((b) => b.text().trim() === 'Load earlier messages')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    expect(loadSpy).toHaveBeenCalledTimes(2)
  })
})
