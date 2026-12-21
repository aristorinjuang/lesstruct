import { describe, it, expect, beforeEach, vi } from 'vitest'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import AssistantConversationView from './AssistantConversationView.vue'
import { useAssistantStore } from '@/stores/domain/assistant'
import { ApiError } from '@/utils/request'

vi.mock('@/utils/request', () => ({
  ApiError: class ApiError extends Error {},
  default: { get: vi.fn().mockResolvedValue({ data: { data: [] } }), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

const pushMock = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => ({ params: { id: '1' }, name: 'assistant-conversation', meta: { title: 'Assistant' } }),
}))

describe('AssistantConversationView', () => {
  let pinia: Pinia

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => undefined)))
  })

  async function mountView(openFailsFirst = false, openErrorValue?: unknown) {
    const store = useAssistantStore()
    vi.spyOn(store, 'loadConversations').mockResolvedValue([])
    vi.spyOn(store, 'loadStatus').mockResolvedValue(store.status)
    vi.spyOn(store, 'loadBrief').mockResolvedValue()
    let openCalls = 0
    vi.spyOn(store, 'openConversation').mockImplementation(async (id: number) => {
      openCalls += 1
      if (openFailsFirst && openCalls === 1) throw openErrorValue ?? new Error('network down')
      const thread = store.threadFor(id)
      thread.conversation = {
        id, ownerId: 1, title: 'Candle shop setup', status: 'active',
        createdAt: '', updatedAt: '', lastMessageAt: '', lastSeq: 0,
      }
      thread.messages = [
        {
          id: 10, conversationId: 1, role: 'owner', text: 'Make me a theme',
          state: 'complete', promptTokens: 0, completionTokens: 0,
          createdAt: '2026-12-19T00:00:00Z',
        },
      ]
      thread.loaded = true
      return thread
    })
    const wrapper = mount(AssistantConversationView, { global: { plugins: [pinia] } })
    await flushPromises()
    return { wrapper, store }
  }

  it('shows the thread for the routed conversation', async () => {
    const { wrapper } = await mountView()
    expect(wrapper.text()).toContain('Make me a theme')
  })

  it('the back button returns to the history', async () => {
    const { wrapper } = await mountView()
    await wrapper.find('.ast-page__back').trigger('click')
    expect(pushMock).toHaveBeenCalledWith('/assistant')
  })

  it('shows an error with Retry instead of bouncing home when opening fails, then recovers', async () => {
    const { wrapper } = await mountView(true)
    expect(wrapper.text()).toContain('Something went wrong. Please try again.')
    expect(wrapper.text()).not.toContain('Make me a theme')
    expect(pushMock).not.toHaveBeenCalledWith('/assistant')
    const retry = wrapper.findAll('button').find((b) => b.text() === 'Retry')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    await nextTick()
    expect(wrapper.text()).toContain('Make me a theme')
    expect(wrapper.text()).not.toContain('Something went wrong. Please try again.')
  })

  it('shows Conversation not found with Back, not Retry, when the thread load is a 404', async () => {
    const notFound = new ApiError('Conversation not found', 404, 'conversation_not_found')
    notFound.statusCode = 404
    const { wrapper } = await mountView(true, notFound)
    expect(wrapper.text()).toContain('Conversation not found')
    expect(wrapper.text()).not.toContain('Something went wrong. Please try again.')
    expect(wrapper.text()).not.toContain('Make me a theme')
    expect(wrapper.findAll('button').some((b) => b.text() === 'Retry')).toBe(false)
    const back = wrapper.findAll('.ast-open-error button').find((b) => b.text() === 'Back')
    expect(back).toBeDefined()
    await back!.trigger('click')
    expect(pushMock).toHaveBeenCalledWith('/assistant')
  })

  it('clears the open error when a background reload loads the thread', async () => {
    const { wrapper, store } = await mountView(true)
    expect(wrapper.text()).toContain('Something went wrong. Please try again.')
    expect(store.threadFor(1).loaded).toBe(false)
    store.threadFor(1).loaded = true
    await nextTick()
    await flushPromises()
    expect(wrapper.text()).not.toContain('Something went wrong. Please try again.')
  })

  it('toasts a failed unarchive instead of staying silent', async () => {
    const { wrapper, store } = await mountView()
    store.conversations = [
      {
        id: 3, ownerId: 1, title: 'Old chat', status: 'archived',
        createdAt: '2026-12-17T00:00:00Z', updatedAt: '2026-12-17T00:00:00Z',
        lastMessageAt: '2026-12-17T00:00:00Z', lastSeq: 0,
      },
    ]
    vi.spyOn(store, 'updateConversation').mockRejectedValue(new Error('network down'))
    await nextTick()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Unarchive')
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Something went wrong. Please try again.')
  })

  it('clears a handed-over comment context when leaving the page', async () => {
    const { wrapper, store } = await mountView()
    store.setDraft(1, '')
    store.requestCommentReply({ id: 7 })
    await nextTick()
    expect(store.pendingContextLabel).toBe('Comment #7')
    expect(store.draftFor(1)).toBe('Please draft a reply to this comment.')
    wrapper.unmount()
    expect(store.pendingContextLabel).toBeNull()
    // The prefilled ask goes with the chip, not into the next send.
    expect(store.draftFor(1)).toBe('')
  })

  it('shows Reconnecting… while the connection is recovering', async () => {
    const { wrapper, store } = await mountView()
    expect(wrapper.text()).not.toContain('Reconnecting…')
    store.connection = 'reconnecting'
    await nextTick()
    expect(wrapper.text()).toContain('Reconnecting…')
  })
})
