import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import CommentsPanel from './CommentsPanel.vue'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useRoleStore } from '@/stores/domain/role'
import { useConfig } from '@/composables/useConfig'
import api from '@/utils/request'

vi.mock('@/utils/request', () => ({
  default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() },
}))

const comment = {
  id: 42,
  contentId: 3,
  userId: 7,
  comment: 'Lovely candles, do you ship to Bali?',
  status: 'approved',
  author: 'Ana',
  username: 'ana',
  createdAt: '2026-12-19T00:00:00Z',
  updatedAt: '2026-12-19T00:00:00Z',
}

describe('CommentsPanel assistant reply', () => {
  let pinia: Pinia
  const { assistantEnabled } = useConfig()

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    assistantEnabled.value = true
    vi.mocked(api.get).mockResolvedValue({ data: { data: [comment] } } as never)
  })

  afterEach(() => {
    assistantEnabled.value = false
    localStorage.clear()
  })

  it('hands the comment reference to the assistant and re-signals on a second click', async () => {
    const roleStore = useRoleStore()
    roleStore.me = {
      role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true,
    }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/content', component: { template: '<div />' } }],
    })
    await router.push('/content')
    const wrapper = mount(CommentsPanel, {
      props: { contentId: 3, contentSlug: 'candle-post' },
      global: { plugins: [pinia, router] },
    })
    await flushPromises()

    const store = useAssistantStore()
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Reply with assistant')
    expect(button).toBeDefined()
    await button!.trigger('click')
    // Only the comment's identity is handed over, never the
    // visitor-authored body.
    expect(store.pendingContextLabel).toBe('Comment #42')
    expect(store.pendingContextLabel).not.toContain('Lovely candles')
    expect(store.dockOpenSignal).toBe(1)

    await button!.trigger('click')
    // A repeat click re-signals: the dock may not have mounted yet.
    expect(store.dockOpenSignal).toBe(2)
  })

  it('hides the action for a non-admin', async () => {
    const roleStore = useRoleStore()
    roleStore.me = {
      role: 'Contributor', postTypes: [], publish: false, media: false, comments: true, isAdmin: false,
    }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/content', component: { template: '<div />' } }],
    })
    await router.push('/content')
    const wrapper = mount(CommentsPanel, {
      props: { contentId: 3, contentSlug: 'candle-post' },
      global: { plugins: [pinia, router] },
    })
    await flushPromises()
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Reply with assistant')
    expect(button).toBeUndefined()
  })

  it('hides the action when the assistant is off', async () => {
    assistantEnabled.value = false
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/content', component: { template: '<div />' } }],
    })
    await router.push('/content')
    const wrapper = mount(CommentsPanel, {
      props: { contentId: 3, contentSlug: 'candle-post' },
      global: { plugins: [pinia, router] },
    })
    await flushPromises()
    const button = wrapper.findAll('button').find((b) => b.text().trim() === 'Reply with assistant')
    expect(button).toBeUndefined()
  })
})
