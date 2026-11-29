<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useReadLaterStore } from '@/stores/domain/reactions'
import Button from '@/components/atoms/Button.vue'
import type { ReadLaterItem } from '@/types/reactions'

const store = useReadLaterStore()

const isLoading = ref(false)
const error = ref('')
const removingSlug = ref<string | null>(null)

onMounted(async () => {
  await loadList()
})

async function loadList() {
  isLoading.value = true
  error.value = ''
  try {
    store.reset()
    let items = await store.fetchList()
    let pages = 1
    while (items.length === 0 && store.hasMore && store.nextCursor && pages < 5) {
      items = await store.fetchList(store.nextCursor)
      pages += 1
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : 'Failed to load reading list'
  } finally {
    isLoading.value = false
  }
}

async function loadMore() {
  if (!store.hasMore || !store.nextCursor) return
  isLoading.value = true
  try {
    await store.fetchList(store.nextCursor)
  } catch (err) {
    error.value = err instanceof Error ? err.message : 'Failed to load more'
  } finally {
    isLoading.value = false
  }
}

async function removeItem(item: ReadLaterItem) {
  if (!window.confirm(`Remove "${item.title}" from Read later?`)) return
  removingSlug.value = item.slug
  try {
    await store.remove(item.slug)
  } catch (err) {
    error.value = err instanceof Error ? err.message : 'Failed to remove item'
  } finally {
    removingSlug.value = null
  }
}

function formatDate(dateStr: string): string {
  const date = new Date(dateStr)
  return date.toLocaleDateString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}
</script>

<template>
  <div class="my-read-later">
    <h1 class="page-title">Read later</h1>

    <div v-if="error" class="alert alert-error">
      {{ error }}
    </div>

    <div v-if="isLoading && store.items.length === 0" class="state-loading">
      Loading reading list...
    </div>

    <div v-else-if="!error && store.items.length === 0" class="my-read-later__empty">
      <p>No saved posts yet. Mark a post Read Later to find it here.</p>
    </div>

    <div v-else class="my-read-later__list">
      <article v-for="item in store.items" :key="item.contentId" class="read-later-card">
        <a :href="'/' + item.slug" target="_blank" rel="noopener noreferrer" class="read-later-card__link">
          {{ item.title }}
        </a>
        <p v-if="item.excerpt" class="read-later-card__excerpt">{{ item.excerpt }}</p>
        <div class="read-later-card__meta">
          <time :datetime="item.markedAt">{{ formatDate(item.markedAt) }}</time>
          <Button :disabled="removingSlug === item.slug" @click="removeItem(item)">
            Remove
          </Button>
        </div>
      </article>
    </div>

    <div v-if="store.hasMore" class="my-read-later__more">
      <Button :disabled="isLoading" @click="loadMore">Load more</Button>
    </div>
  </div>
</template>

<style scoped>
.my-read-later__list { display: flex; flex-direction: column; gap: 1rem; margin-top: 1.5rem; }
.read-later-card { padding: 1.25rem; background-color: var(--brand-light-1); border: 1px solid var(--brand-light-2); border-radius: 0.5rem; }
.read-later-card__link { display: inline-block; font-size: 1.125rem; font-weight: 700; color: var(--brand-dark-1); text-decoration: none; }
.read-later-card__link:hover { color: var(--brand-primary); text-decoration: none; }
.read-later-card__link:focus-visible { outline: 2px solid var(--brand-primary); outline-offset: 2px; }
.read-later-card__excerpt { margin: 0.5rem 0 0; color: var(--brand-dark-2); }
.read-later-card__meta { display: flex; align-items: center; justify-content: space-between; gap: 0.75rem; margin-top: 0.875rem; }
.read-later-card__meta time { font-size: 0.875rem; color: var(--brand-dark-2); }
.my-read-later__empty { padding: 3rem 1rem; text-align: center; color: var(--brand-dark-2); }
.my-read-later__more { display: flex; justify-content: center; margin-top: 1.5rem; }
@media (max-width: 640px) { .read-later-card__meta { flex-direction: column; align-items: flex-start; gap: 0.5rem; } }
</style>
