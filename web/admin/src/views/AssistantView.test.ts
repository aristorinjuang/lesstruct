import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import AssistantView from './AssistantView.vue'
import { useAssistantStore } from '@/stores/domain/assistant'
import type { Conversation } from '@/types/assistant'

vi.mock('@/utils/request', () => ({
  ApiError: class ApiError extends Error {},
  default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

const pushMock = vi.fn()
const replaceMock = vi.fn().mockResolvedValue(undefined)
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock, replace: replaceMock }),
  useRoute: () => ({ params: {}, name: 'assistant', meta: { title: 'Assistant' } }),
}))

const conversations: Conversation[] = [
  {
    id: 1, ownerId: 1, title: 'Candle shop setup', status: 'active',
    createdAt: '2026-12-19T00:00:00Z', updatedAt: '2026-12-19T00:00:00Z',
    lastMessageAt: '2026-12-19T00:00:00Z', lastSeq: 0,
  },
  {
    id: 2, ownerId: 1, title: 'Write a post', status: 'active',
    createdAt: '2026-12-18T00:00:00Z', updatedAt: '2026-12-18T00:00:00Z',
    lastMessageAt: '2026-12-18T00:00:00Z', lastSeq: 0,
  },
  {
    id: 3, ownerId: 1, title: 'Old chat', status: 'archived',
    createdAt: '2026-12-17T00:00:00Z', updatedAt: '2026-12-17T00:00:00Z',
    lastMessageAt: '2026-12-17T00:00:00Z', lastSeq: 0,
  },
]

describe('AssistantView', () => {
  let pinia: Pinia

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    replaceMock.mockResolvedValue(undefined)
    // Phones keep the bare history; wide screens redirect (below).
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 390 })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  async function mountView() {
    const store = useAssistantStore()
    vi.spyOn(store, 'loadConversations').mockImplementation(async () => {
      store.conversations = conversations
      return conversations
    })
    vi.spyOn(store, 'loadStatus').mockResolvedValue(store.status)
    vi.spyOn(store, 'loadBrief').mockResolvedValue()
    const wrapper = mount(AssistantView, { global: { plugins: [pinia] } })
    await flushPromises()
    return { wrapper, store }
  }

  it('shows a neutral subtitle, not the new-site greeting, when a brief exists', async () => {
    const { wrapper, store } = await mountView()
    store.briefExists = true
    await flushPromises()
    expect(wrapper.find('.page-subtitle').text()).toBe(
      'Continue a conversation, or start a new one.',
    )
    expect(wrapper.text()).not.toContain('tell me in a sentence or two what this site is about')
  })

  it('lists the conversation history', async () => {
    const { wrapper } = await mountView()
    expect(wrapper.text()).toContain('Candle shop setup')
    expect(wrapper.text()).toContain('Write a post')
  })

  it('opens a conversation from the history', async () => {
    const { wrapper } = await mountView()
    const row = wrapper.findAll('.ast-conv-main').find((b) => b.text().includes('Candle shop setup'))
    expect(row).toBeDefined()
    await row!.trigger('click')
    expect(pushMock).toHaveBeenCalledWith('/assistant/1')
  })

  it('hides archived conversations until the Archived toggle, then offers Unarchive', async () => {
    const { wrapper, store } = await mountView()
    expect(wrapper.text()).not.toContain('Old chat')

    const unarchive = vi.spyOn(store, 'updateConversation').mockResolvedValue(conversations[0]!)
    await wrapper.find('input[type="checkbox"]').setValue(true)
    expect(wrapper.text()).toContain('Old chat')
    expect(wrapper.text()).not.toContain('Candle shop setup')

    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Unarchive')
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
    expect(unarchive).toHaveBeenCalledWith(3, { status: 'active' })
  })

  it('toasts a failed unarchive instead of staying silent', async () => {
    const { wrapper, store } = await mountView()
    vi.spyOn(store, 'updateConversation').mockRejectedValue(new Error('network down'))
    await wrapper.find('input[type="checkbox"]').setValue(true)
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Unarchive')
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Something went wrong. Please try again.')
  })

  it('filters the history', async () => {
    const { wrapper } = await mountView()
    await wrapper.find('.ast-conv-filter').setValue('candle')
    expect(wrapper.text()).toContain('Candle shop setup')
    expect(wrapper.text()).not.toContain('Write a post')
  })

  it('redirects to the active conversation on wide screens instead of the bare list', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 })
    const store = useAssistantStore()
    vi.spyOn(store, 'loadConversations').mockImplementation(async () => {
      store.conversations = conversations
      return conversations
    })
    vi.spyOn(store, 'loadStatus').mockResolvedValue(store.status)
    vi.spyOn(store, 'loadBrief').mockResolvedValue()
    vi.spyOn(store, 'ensureActiveConversation').mockResolvedValue({
      conversation: conversations[1],
      messages: [],
      proposals: [],
      lastSeq: 0,
      loaded: true,
    } as never)
    mount(AssistantView, { global: { plugins: [pinia] } })
    await flushPromises()
    expect(replaceMock).toHaveBeenCalledWith('/assistant/2')
    expect(pushMock).not.toHaveBeenCalledWith('/assistant/2')
  })

  it('keeps the bare history at 800px, where the thread page hides the list', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 800 })
    const store = useAssistantStore()
    vi.spyOn(store, 'loadConversations').mockImplementation(async () => {
      store.conversations = conversations
      return conversations
    })
    vi.spyOn(store, 'loadStatus').mockResolvedValue(store.status)
    vi.spyOn(store, 'loadBrief').mockResolvedValue()
    const ensure = vi.spyOn(store, 'ensureActiveConversation').mockResolvedValue({
      conversation: conversations[1],
      messages: [],
      proposals: [],
      lastSeq: 0,
      loaded: true,
    } as never)
    const wrapper = mount(AssistantView, { global: { plugins: [pinia] } })
    await flushPromises()
    expect(replaceMock).not.toHaveBeenCalled()
    expect(ensure).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Candle shop setup')
  })

  it('keeps the bare history on phones', async () => {
    const { wrapper } = await mountView()
    await flushPromises()
    expect(replaceMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Candle shop setup')
  })

  it('disarms the archive confirm after a few seconds', async () => {
    const { wrapper } = await mountView()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const archive = wrapper
      .findAll('button')
      .find((b) => b.attributes('aria-label') === 'Archive Candle shop setup')
    expect(archive).toBeDefined()
    await archive!.trigger('click')
    const confirm = wrapper
      .findAll('button')
      .find((b) => b.attributes('aria-label') === 'Confirm archive Candle shop setup')
    expect(confirm).toBeDefined()
    await vi.advanceTimersByTimeAsync(4000)
    const rearmed = wrapper
      .findAll('button')
      .find((b) => b.attributes('aria-label') === 'Archive Candle shop setup')
    expect(rearmed).toBeDefined()
  })
})
