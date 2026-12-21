import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { usePostTypesStore } from './posttypes'
import api from '@/utils/request'

vi.mock('@/utils/request', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
  ApiError: class ApiError extends Error {
    statusCode: number
    code?: string

    constructor(message: string, statusCode = 0, code?: string) {
      super(message)
      this.statusCode = statusCode
      this.code = code
    }
  },
}))

const samplePayload = {
  name: 'Recipe',
  slug: 'recipe',
  supports: ['title', 'content'],
  fields: [{ name: 'Price', slug: 'price', type: 'number' as const, required: true }],
}

describe('usePostTypesStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(api.get).mockReset()
    vi.mocked(api.post).mockReset()
    vi.mocked(api.put).mockReset()
    vi.mocked(api.delete).mockReset()
  })

  it('fetches types and content counts from one dashboard stats call', async () => {
    const urls: string[] = []
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      urls.push(url)
      if (url === '/api/v1/post_types') {
        return {
          data: {
            data: [
              { name: 'Recipe', slug: 'recipe', supports: ['title'] },
              { name: 'Note', slug: 'note', supports: ['title'] },
            ],
          },
        }
      }
      return { data: { data: { totalContent: 4, contentByType: [{ postType: 'recipe', count: 4 }] } } }
    })
    const store = usePostTypesStore()

    const types = await store.fetchPostTypes()

    expect(types).toHaveLength(2)
    expect(store.contentCounts['recipe']).toBe(4)
    expect(store.contentCounts['note']).toBe(0)
    expect(urls).toEqual(['/api/v1/post_types', '/api/v1/dashboard/stats'])
  })

  it('keeps a hidden type count unknown when the dashboard drops it', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return {
          data: { data: [{ name: 'Secret', slug: 'secret', supports: ['title'], hidden: true }] },
        }
      }
      return { data: { data: { totalContent: 2, contentByType: [{ postType: 'recipe', count: 2 }] } } }
    })
    const store = usePostTypesStore()

    await store.fetchPostTypes()

    expect(store.contentCounts['secret']).toBeNull()
  })

  it('treats omitted contentByType with zero total content as zero counts', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return { data: { data: [{ name: 'Recipe', slug: 'recipe', supports: ['title'] }] } }
      }
      return { data: { data: { totalContent: 0 } } }
    })
    const store = usePostTypesStore()

    await store.fetchPostTypes()

    expect(store.contentCounts['recipe']).toBe(0)
  })

  it('treats omitted contentByType with positive total content as zero for visible types and unknown for hidden types', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return {
          data: {
            data: [
              { name: 'Recipe', slug: 'recipe', supports: ['title'] },
              { name: 'Secret', slug: 'secret', supports: ['title'], hidden: true },
            ],
          },
        }
      }
      return { data: { data: { totalContent: 3 } } }
    })
    const store = usePostTypesStore()

    await store.fetchPostTypes()

    expect(store.contentCounts['recipe']).toBe(0)
    expect(store.contentCounts['secret']).toBeNull()
  })

  it('degrades absent stats to null instead of failing the list', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return { data: { data: [{ name: 'Recipe', slug: 'recipe', supports: ['title'] }] } }
      }
      return { data: { data: null } }
    })
    const store = usePostTypesStore()

    await store.fetchPostTypes()

    expect(store.contentCounts['recipe']).toBeNull()
  })

  it('degrades a failed stats call to null instead of failing the list', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return { data: { data: [{ name: 'Recipe', slug: 'recipe', supports: ['title'] }] } }
      }
      throw new Error('count down')
    })
    const store = usePostTypesStore()

    await store.fetchPostTypes()

    expect(store.contentCounts['recipe']).toBeNull()
  })

  it('propagates a failed list fetch', async () => {
    vi.mocked(api.get).mockRejectedValue(new Error('Network down'))
    const store = usePostTypesStore()

    await expect(store.fetchPostTypes()).rejects.toThrow('Network down')
    expect(store.error?.message).toBe('Network down')
  })

  it('creates, updates, and deletes through the write endpoints', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { ...samplePayload, source: 'runtime' } },
    })
    vi.mocked(api.put).mockResolvedValue({
      data: { data: { ...samplePayload, name: 'Recipe Box' } },
    })
    vi.mocked(api.delete).mockResolvedValue({ data: null })
    const store = usePostTypesStore()

    const created = await store.createPostType(samplePayload)
    expect(created.source).toBe('runtime')
    expect(api.post).toHaveBeenCalledWith('/api/v1/post_types', samplePayload)

    const updated = await store.updatePostType('recipe', { ...samplePayload, name: 'Recipe Box' })
    expect(updated.name).toBe('Recipe Box')
    expect(api.put).toHaveBeenCalledWith('/api/v1/post_types/recipe', {
      ...samplePayload,
      name: 'Recipe Box',
    })

    await store.deletePostType('recipe')
    expect(api.delete).toHaveBeenCalledWith('/api/v1/post_types/recipe')
  })
})
