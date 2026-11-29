import { describe, it, expect, beforeEach, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mount, flushPromises } from '@vue/test-utils'
import type { Pinia } from 'pinia'
import MyReadLaterView from './MyReadLaterView.vue'
import api from '@/utils/request'

vi.mock('@/utils/request', () => ({
  default: {
    get: vi.fn(),
    delete: vi.fn(),
  },
}))

const mockItems = [
  {
    contentId: 1,
    slug: 'hello-world',
    title: 'Hello World',
    excerpt: 'Excerpt',
    imageUrl: '',
    language: 'en',
    postType: 'post',
    markedAt: '2026-04-28T10:30:00Z',
  },
]

const emptyPage = (nextCursor?: string) => ({
  data: {
    data: [],
    meta: { pagination: { nextCursor, hasMore: nextCursor !== undefined } },
  },
})

const itemsPage = (hasMore = false, nextCursor?: string) => ({
  data: {
    data: mockItems,
    meta: { pagination: { nextCursor, hasMore } },
  },
})

describe('MyReadLaterView', () => {
  let pinia: Pinia

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()
    vi.mocked(api.get).mockResolvedValue(itemsPage())
  })

  const createWrapper = async () => {
    const wrapper = mount(MyReadLaterView, {
      global: {
        plugins: [pinia],
        stubs: {
          Button: { template: '<button><slot /></button>' },
        },
      },
    })
    await flushPromises()
    return wrapper
  }

  it('renders saved posts', async () => {
    const wrapper = await createWrapper()
    expect(wrapper.text()).toContain('Hello World')
  })

  it('links each saved post to the public page in a new tab', async () => {
    const wrapper = await createWrapper()
    const cards = wrapper.findAll('.read-later-card')
    expect(cards.length).toBe(1)
    const link = wrapper.find('a.read-later-card__link')
    expect(link.exists()).toBe(true)
    expect(link.attributes('href')).toBe('/hello-world')
    expect(link.attributes('target')).toBe('_blank')
    expect(link.attributes('rel')).toBe('noopener noreferrer')
    expect(link.text()).toBe('Hello World')
    expect(cards[0].find('a.read-later-card__link').exists()).toBe(true)
  })

  it('shows empty state when no items', async () => {
    vi.mocked(api.get).mockResolvedValue(emptyPage())
    const wrapper = await createWrapper()
    expect(wrapper.text()).toContain('No saved posts yet')
  })

  it('does not render the empty state together with the error alert', async () => {
    vi.mocked(api.get).mockRejectedValue(new Error('network down'))
    const wrapper = await createWrapper()
    expect(wrapper.find('.alert-error').exists()).toBe(true)
    expect(wrapper.text()).toContain('network down')
    expect(wrapper.text()).not.toContain('No saved posts yet')
  })

  it('removes an item after confirm', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    vi.mocked(api.delete).mockResolvedValue({ data: {} })
    const wrapper = await createWrapper()
    const buttons = wrapper.findAll('button')
    const removeButton = buttons[buttons.length - 1]
    if (!removeButton) throw new Error('remove button missing')
    await removeButton.trigger('click')
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/api/v1/content_items/hello-world/read-later')
    expect(wrapper.text()).not.toContain('Hello World')
    expect(wrapper.text()).toContain('No saved posts yet')
  })

  it('keeps fetching while a page returns no items and hasMore is true', async () => {
    vi.mocked(api.get)
      .mockResolvedValueOnce(emptyPage('cursor-abc'))
      .mockResolvedValueOnce(itemsPage())
    const wrapper = await createWrapper()
    const urls = vi.mocked(api.get).mock.calls.map((call) => call[0])
    expect(urls).toHaveLength(2)
    expect(urls[1]).toContain('?cursor=cursor-abc')
    expect(wrapper.text()).toContain('Hello World')
  })

  it('stops paging after five pages of empty results', async () => {
    vi.mocked(api.get).mockResolvedValue(emptyPage('cursor-next'))
    const wrapper = await createWrapper()
    expect(vi.mocked(api.get)).toHaveBeenCalledTimes(5)
    expect(wrapper.text()).toContain('No saved posts yet')
  })
})
