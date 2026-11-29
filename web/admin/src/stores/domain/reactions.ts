import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '@/utils/request'
import type { ReadLaterItem, ReadLaterListResponse } from '@/types/reactions'

export const useReadLaterStore = defineStore('readLater', () => {
  const items = ref<ReadLaterItem[]>([])
  const isLoading = ref(false)
  const error = ref<Error | null>(null)
  const nextCursor = ref<string | null>(null)
  const hasMore = ref(false)

  async function fetchList(cursor?: string | null): Promise<ReadLaterItem[]> {
    isLoading.value = true
    error.value = null
    try {
      const params = new URLSearchParams()
      if (cursor) {
        params.set('cursor', cursor)
      }
      const query = params.toString()
      const url = query ? `/api/v1/my-read-later?${query}` : '/api/v1/my-read-later'
      const response = await api.get<ReadLaterListResponse>(url)
      const list = response.data.data
      const pagination = response.data.meta.pagination
      if (cursor) {
        items.value = [...items.value, ...list]
      } else {
        items.value = list
      }
      nextCursor.value = pagination.nextCursor ?? null
      hasMore.value = pagination.hasMore
      return list
    } catch (err) {
      error.value = err as Error
      throw err
    } finally {
      isLoading.value = false
    }
  }

  async function remove(contentSlug: string): Promise<void> {
    isLoading.value = true
    error.value = null
    try {
      await api.delete(`/api/v1/content_items/${contentSlug}/read-later`)
      items.value = items.value.filter((item) => item.slug !== contentSlug)
    } catch (err) {
      error.value = err as Error
      throw err
    } finally {
      isLoading.value = false
    }
  }

  function reset(): void {
    items.value = []
    nextCursor.value = null
    hasMore.value = false
    error.value = null
  }

  return { items, isLoading, error, nextCursor, hasMore, fetchList, remove, reset }
})
