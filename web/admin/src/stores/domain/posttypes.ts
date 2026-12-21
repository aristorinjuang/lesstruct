import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '@/utils/request'
import type { PostType, PostTypesResponse } from '@/types/posttype'
import type { DashboardStats } from '@/types/dashboard'
import type { FieldSchema } from '@/types/customfield'

export interface PostTypePayload {
  name: string
  slug: string
  description?: string
  name_id?: string
  description_id?: string
  supports: string[]
  fields?: FieldSchema[]
  systemFields?: FieldSchema[]
  hidden?: boolean
}

interface DashboardStatsResponse {
  data: DashboardStats
  error: null
}

export const usePostTypesStore = defineStore('posttypes', () => {
  const postTypes = ref<PostType[]>([])
  const contentCounts = ref<Record<string, number | null>>({})
  const isLoading = ref(false)
  const error = ref<Error | null>(null)

  // Counts come from the one admin dashboard stats call (contentByType
  // GROUP BYs content_items by post_type across every status) instead
  // of one content_items request per type, which tripped the browser
  // rate limit on large registries. Any failure or absent shape leaves
  // counts unknown (null), so the delete flow stays blocked.
  async function fetchContentCounts(types: PostType[]): Promise<Record<string, number | null>> {
    const unknown = (): Record<string, number | null> =>
      Object.fromEntries(types.map((pt) => [pt.slug, null] as const))
    try {
      const response = await api.get<DashboardStatsResponse>('/api/v1/dashboard/stats')
      const stats = response.data.data
      if (!stats) {
        return unknown()
      }
      // The stats encoder omits an empty contentByType slice (all content
      // belongs to hidden types, or there is none): a present stats object
      // with no entry for a slug then proves a visible type's count is zero,
      // while a hidden type's count stays unknown (see the mapping below).
      const entries = Array.isArray(stats.contentByType) ? stats.contentByType : []
      const bySlug = new Map<string, number>()
      for (const entry of entries) {
        if (entry && typeof entry.postType === 'string' && typeof entry.count === 'number') {
          bySlug.set(entry.postType, entry.count)
        }
      }
      return Object.fromEntries(
        types.map((pt) => {
          const count = bySlug.get(pt.slug)
          // The dashboard drops hidden types from its breakdown, so a
          // missing entry there is unknown rather than zero; for visible
          // types the GROUP BY simply has no row when the count is zero.
          return [pt.slug, count ?? (pt.hidden ? null : 0)] as const
        }),
      )
    } catch {
      return unknown()
    }
  }

  async function fetchPostTypes(): Promise<PostType[]> {
    isLoading.value = true
    error.value = null
    try {
      const response = await api.get<PostTypesResponse>('/api/v1/post_types')
      postTypes.value = response.data.data ?? []
      contentCounts.value = await fetchContentCounts(postTypes.value)
      return postTypes.value
    } catch (err) {
      error.value = err as Error
      throw err
    } finally {
      isLoading.value = false
    }
  }

  async function createPostType(payload: PostTypePayload): Promise<PostType> {
    const response = await api.post<{ data: PostType }>(
      '/api/v1/post_types',
      payload as unknown as Record<string, unknown>,
    )
    return response.data.data
  }

  async function updatePostType(slug: string, payload: PostTypePayload): Promise<PostType> {
    const response = await api.put<{ data: PostType }>(
      `/api/v1/post_types/${slug}`,
      payload as unknown as Record<string, unknown>,
    )
    return response.data.data
  }

  async function deletePostType(slug: string): Promise<void> {
    await api.delete(`/api/v1/post_types/${slug}`)
  }

  return {
    postTypes,
    contentCounts,
    isLoading,
    error,
    fetchPostTypes,
    createPostType,
    updatePostType,
    deletePostType,
  }
})
