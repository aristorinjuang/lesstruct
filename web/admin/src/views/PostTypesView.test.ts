import { describe, it, expect, beforeEach, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import PostTypesView from './PostTypesView.vue'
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
    details?: unknown

    constructor(message: string, statusCode = 0, code?: string, details?: unknown) {
      super(message)
      this.statusCode = statusCode
      this.code = code
      this.details = details
    }
  },
}))

const runtimeType = {
  name: 'Recipe',
  slug: 'recipe',
  description: 'Cooked things',
  name_id: 'Resep',
  description_id: 'Makanan yang dimasak',
  supports: ['title', 'content'],
  fields: [
    { name: 'Price', slug: 'price', type: 'number', required: true, min: 1, max: 10 },
    { name: 'Category', slug: 'category', type: 'select', options: ['Pastry', 'Bread'] },
    { name: 'Notes', slug: 'notes', type: 'text', maxLength: 100 },
  ],
  systemFields: [{ name: 'Internal note', slug: 'internal_note', type: 'text' }],
  source: 'runtime',
}

const configType = {
  name: 'Portfolio',
  slug: 'portfolio',
  supports: ['title'],
  fields: [],
  source: 'config',
}

function mockBackend(recipeCount = 2) {
  vi.mocked(api.get).mockImplementation(async (url: string) => {
    if (url === '/api/v1/post_types') {
      return { data: { data: [runtimeType, configType] } }
    }
    if (url === '/api/v1/dashboard/stats') {
      const contentByType =
        recipeCount > 0 ? [{ postType: 'recipe', count: recipeCount }] : []
      return { data: { data: { totalContent: recipeCount, contentByType } } }
    }
    throw new Error(`unexpected GET ${url}`)
  })
}

function mountView() {
  setActivePinia(createPinia())
  return mount(PostTypesView, {
    global: { plugins: [createPinia()] },
  })
}

function buttonByText(wrapper: ReturnType<typeof mountView>, text: string) {
  return wrapper.findAll('button').find((b) => b.text().trim() === text)
}

describe('PostTypesView', () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset()
    vi.mocked(api.post).mockReset()
    vi.mocked(api.put).mockReset()
    vi.mocked(api.delete).mockReset()
    mockBackend()
    vi.mocked(api.post).mockResolvedValue({ data: { data: { ...runtimeType } } })
    vi.mocked(api.put).mockResolvedValue({ data: { data: { ...runtimeType, name: 'Recipe Box' } } })
    vi.mocked(api.delete).mockResolvedValue({ data: null })
  })

  it('lists types with field and content counts, runtime actions only', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Recipe')
    expect(wrapper.text()).toContain('portfolio')
    expect(wrapper.text()).toContain('Read-only')
    expect(wrapper.find('.post-types-view__table-wrap').exists()).toBe(true)
    expect(buttonByText(wrapper, 'Edit')).toBeTruthy()
    expect(buttonByText(wrapper, 'Delete')).toBeTruthy()
  })

  it('creates a type with a field from the form', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'New post type')?.trigger('click')
    await flushPromises()
    await wrapper.find('input[placeholder="Recipe"]').setValue('Recipe')
    await wrapper.find('input[placeholder="recipe"]').setValue('recipe')

    await buttonByText(wrapper, 'Add field')?.trigger('click')
    await flushPromises()
    await wrapper.find('input[placeholder="Label"]').setValue('Price')
    await wrapper.find('input[placeholder="key"]').setValue('price')

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(api.post).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.post).mock.calls[0]?.[1] as {
      slug: string
      fields: { slug: string; type: string }[]
    }
    expect(payload.slug).toBe('recipe')
    expect(payload.fields[0]?.slug).toBe('price')
    expect(wrapper.text()).toContain('Post type Recipe created')
  })

  it('edits a runtime type by slug', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Edit')?.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('System fields are kept as they are: internal_note')
    await wrapper.find('input[placeholder="Recipe"]').setValue('Recipe Box')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(vi.mocked(api.put).mock.calls[0]?.[0]).toBe('/api/v1/post_types/recipe')
    const payload = vi.mocked(api.put).mock.calls[0]?.[1] as {
      name_id?: string
      description_id?: string
      fields: {
        slug: string
        min?: number
        max?: number
        maxLength?: number
        options?: string[]
      }[]
    }
    expect(payload.name_id).toBe('Resep')
    expect(payload.description_id).toBe('Makanan yang dimasak')
    expect(payload.fields.find((f) => f.slug === 'price')).toMatchObject({ min: 1, max: 10 })
    expect(payload.fields.find((f) => f.slug === 'notes')).toMatchObject({ maxLength: 100 })
    expect(payload.fields.find((f) => f.slug === 'category')).toMatchObject({
      options: ['Pastry', 'Bread'],
    })
    expect(wrapper.text()).toContain('Post type Recipe Box updated')
  })

  it('drops stale options when a select field is retyped to text', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Edit')?.trigger('click')
    await flushPromises()
    await wrapper.findAll('select')[1]?.setValue('text')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const payload = vi.mocked(api.put).mock.calls[0]?.[1] as {
      fields: { slug: string; type: string; options?: string[] }[]
    }
    const category = payload.fields.find((f) => f.slug === 'category')
    expect(category?.type).toBe('text')
    expect(category?.options).toBeUndefined()
  })

  it('drops bounds that are invalid for the retyped field type', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Edit')?.trigger('click')
    await flushPromises()
    await wrapper.findAll('select')[0]?.setValue('text')
    await wrapper.findAll('select')[2]?.setValue('number')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const payload = vi.mocked(api.put).mock.calls[0]?.[1] as {
      fields: {
        slug: string
        type: string
        min?: number
        max?: number
        maxLength?: number
      }[]
    }
    const price = payload.fields.find((f) => f.slug === 'price')
    expect(price?.type).toBe('text')
    expect(price?.min).toBeUndefined()
    expect(price?.max).toBeUndefined()
    const notes = payload.fields.find((f) => f.slug === 'notes')
    expect(notes?.type).toBe('number')
    expect(notes?.maxLength).toBeUndefined()
  })

  it('says the count could not be loaded when the count request fails', async () => {
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return { data: { data: [runtimeType, configType] } }
      }
      throw new Error('count down')
    })
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Delete')?.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('content count for this type could not be loaded')
    expect(wrapper.text()).not.toContain('Delete is blocked while content of this type exists')
    expect(api.delete).not.toHaveBeenCalled()
  })

  it('says a hidden type must be unhidden first when its count is unavailable', async () => {
    const hiddenType = { ...runtimeType, hidden: true }
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/v1/post_types') {
        return { data: { data: [hiddenType, configType] } }
      }
      if (url === '/api/v1/dashboard/stats') {
        return { data: { data: { totalContent: 2, contentByType: [{ postType: 'portfolio', count: 2 }] } } }
      }
      throw new Error(`unexpected GET ${url}`)
    })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Hidden')
    await buttonByText(wrapper, 'Delete')?.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('This post type is hidden')
    expect(wrapper.text()).toContain('Unhide it first')
    expect(wrapper.text()).not.toContain('content count for this type could not be loaded')
    expect(api.delete).not.toHaveBeenCalled()
  })

  it('shows the refusal without a dialog when deleting a type that still has content', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Delete')?.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Delete is blocked while content of this type exists (2 item(s))')
    expect(wrapper.find('button[aria-label="Delete type"]').exists()).toBe(false)
    expect(api.delete).not.toHaveBeenCalled()
  })

  it('opens the confirm dialog without a blocked note when the type is empty', async () => {
    mockBackend(0)
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Delete')?.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Delete post type')
    expect(wrapper.text()).not.toContain('Delete is blocked')

    await wrapper.find('button[aria-label="Delete type"]').trigger('click')
    await flushPromises()

    expect(api.delete).toHaveBeenCalledWith('/api/v1/post_types/recipe')
    expect(wrapper.text()).toContain('Post type recipe deleted')
  })

  it('keeps field bounds when a field key is renamed', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Edit')?.trigger('click')
    await flushPromises()
    await wrapper.findAll('input[placeholder="key"]')[0]?.setValue('cost')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const payload = vi.mocked(api.put).mock.calls[0]?.[1] as {
      fields: { slug: string; min?: number; max?: number }[]
    }
    expect(payload.fields.find((f) => f.slug === 'cost')).toMatchObject({ min: 1, max: 10 })
  })

  it('reads select options one per line so commas stay inside an option', async () => {
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'Edit')?.trigger('click')
    await flushPromises()
    await wrapper.find('textarea')?.setValue('Pastry, sliced\nBread')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const payload = vi.mocked(api.put).mock.calls[0]?.[1] as {
      fields: { slug: string; options?: string[] }[]
    }
    expect(payload.fields.find((f) => f.slug === 'category')?.options).toEqual([
      'Pastry, sliced',
      'Bread',
    ])
  })

  it('replaces the New button with a notice when runtime types are disabled', async () => {
    const disabled = Object.assign(new Error('runtime post types are not enabled'), {
      code: 'post_type_runtime_disabled',
      statusCode: 404,
    })
    vi.mocked(api.post).mockRejectedValueOnce(disabled)
    const wrapper = mountView()
    await flushPromises()

    await buttonByText(wrapper, 'New post type')?.trigger('click')
    await flushPromises()
    await wrapper.find('input[placeholder="Recipe"]').setValue('Recipe')
    await wrapper.find('input[placeholder="recipe"]').setValue('recipe')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('not available in this edition')
    expect(buttonByText(wrapper, 'New post type')).toBeUndefined()
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('refreshes the content type list after a create', async () => {
    const wrapper = mountView()
    await flushPromises()
    const postTypeGets = () =>
      vi
        .mocked(api.get)
        .mock.calls.filter(([url]) => url === '/api/v1/post_types').length
    const before = postTypeGets()

    await buttonByText(wrapper, 'New post type')?.trigger('click')
    await flushPromises()
    await wrapper.find('input[placeholder="Recipe"]').setValue('Recipe')
    await wrapper.find('input[placeholder="recipe"]').setValue('recipe')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    // One refresh for the content store plus the panel's own reload.
    expect(postTypeGets()).toBe(before + 2)
  })

  it('refreshes the content type list after a delete', async () => {
    mockBackend(0)
    const wrapper = mountView()
    await flushPromises()
    const postTypeGets = () =>
      vi
        .mocked(api.get)
        .mock.calls.filter(([url]) => url === '/api/v1/post_types').length
    const before = postTypeGets()

    await buttonByText(wrapper, 'Delete')?.trigger('click')
    await flushPromises()
    await wrapper.find('button[aria-label="Delete type"]').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Post type recipe deleted')
    expect(postTypeGets()).toBe(before + 2)
  })

  it('shows an error when the types cannot be loaded', async () => {
    vi.mocked(api.get).mockRejectedValue(new Error('Network down'))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Network down')
  })
})
