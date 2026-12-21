<script setup lang="ts">
import '@/assets/assistant.css'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useAssistantStream } from '@/composables/useAssistantStream'
import { assistantStrings } from '@/utils/assistantStrings'
import ConversationList from '@/components/organisms/assistant/ConversationList.vue'
import AssistantThread from '@/components/organisms/assistant/AssistantThread.vue'
import Toast from '@/components/molecules/Toast.vue'
import { useAssistantToast } from '@/composables/useAssistantToast'
import { ApiError } from '@/utils/request'

const store = useAssistantStore()
const route = useRoute()
const router = useRouter()

const conversationId = computed(() => {
  const raw = route.params.id
  const id = Number(Array.isArray(raw) ? raw[0] : raw)
  return Number.isFinite(id) && id > 0 ? id : null
})
const streamId = ref<number | null>(null)
const stream = useAssistantStream(streamId)
// A failed open (a transient network error, say) must not bounce the
// owner to the history with no explanation: stay on this page, say
// so, and offer Retry, like the dock's open retry. A 404 is different:
// the conversation does not exist, so Retry can never succeed — say
// so and offer Back instead.
const openError = ref(false)
const openNotFound = ref(false)
const showReconnecting = computed(
  () =>
    stream.state.value === 'reconnecting' ||
    store.connection === 'reconnecting' ||
    store.connection === 'offline',
)
const connLabel = computed(() =>
  store.connection === 'offline' ? assistantStrings.offline : assistantStrings.reconnecting,
)

const { toastMessage, toastType, toastVisible, toastKey, toastApiError } = useAssistantToast()

onMounted(async () => {
  void store.loadConversations().catch(() => undefined)
  void store.loadStatus().catch(() => undefined)
  void store.loadBrief().catch(() => undefined)
  if (conversationId.value !== null) {
    await openRoutedConversation(conversationId.value)
  }
})

onUnmounted(() => {
  stream.stop()
  // A handed-over comment context belongs to this page visit: the
  // dock's Open full page bypasses closePanel, so leaving here must
  // drop the chip and its prefilled ask (when the draft is still
  // exactly that ask) instead of carrying them into a thread
  // opened from an unrelated page.
  const currentId = conversationId.value
  if (currentId !== null && store.draftFor(currentId) === assistantStrings.replyDraft) {
    store.setDraft(currentId, '')
  }
  store.clearPendingContext()
})

watch(conversationId, async (id) => {
  if (id === null) return
  await openRoutedConversation(id)
})

// After an in-page navigation the stream's background reload may land
// the thread while this page's own open failed: clear the error panel
// as soon as the routed thread reports loaded, instead of leaving it
// up until a manual Retry.
watch(
  () => {
    const id = conversationId.value
    return id === null ? false : (store.threads[id]?.loaded ?? false)
  },
  (loaded) => {
    if (loaded) {
      openError.value = false
      openNotFound.value = false
    }
  },
)

async function openRoutedConversation(id: number) {
  streamId.value = id
  try {
    await store.openConversation(id)
    openError.value = false
    openNotFound.value = false
    stream.start()
  } catch (err) {
    openError.value = true
    openNotFound.value = err instanceof ApiError && err.statusCode === 404
  }
}

function retryOpen() {
  if (conversationId.value !== null) {
    void openRoutedConversation(conversationId.value)
  }
}

function openConversation(id: number) {
  void router.push(`/assistant/${id}`)
}

async function handleNew() {
  try {
    await store.newConversation()
    if (store.activeConversationId !== null) {
      void router.push(`/assistant/${store.activeConversationId}`)
    }
  } catch {
    // Stay on the current thread.
  }
}

async function handleRename(id: number, title: string) {
  try {
    await store.updateConversation(id, { title })
  } catch (err) {
    // Keep the old title.
    toastApiError(err, assistantStrings.failedReasonFallback)
  }
}

async function handleArchive(id: number) {
  try {
    await store.updateConversation(id, { status: 'archived' })
    if (id === conversationId.value) {
      void router.push('/assistant')
    }
  } catch (err) {
    // Keep the conversation listed.
    toastApiError(err, assistantStrings.failedReasonFallback)
  }
}

async function handleUnarchive(id: number) {
  try {
    await store.updateConversation(id, { status: 'active' })
  } catch (err) {
    // Keep the conversation archived.
    toastApiError(err, assistantStrings.failedReasonFallback)
  }
}

function goBack() {
  void router.push('/assistant')
}
</script>

<template>
  <div class="ast-root">
    <Toast
      v-if="toastMessage"
      :key="toastKey"
      :message="toastMessage"
      :type="toastType"
      :visible="toastVisible"
      @dismiss="toastVisible = false"
    />
    <div class="ast-page ast-page--thread">
      <aside class="ast-page__list" :aria-label="assistantStrings.conversations">
        <ConversationList
          :conversations="store.conversations"
          :active-id="conversationId"
          :running-ids="store.runningConversationIds"
          :pending-ids="store.pendingConversationIds"
          @open="openConversation"
          @new="handleNew"
          @rename="handleRename"
          @archive="handleArchive"
          @unarchive="handleUnarchive"
        />
      </aside>
      <section class="ast-page__thread" :aria-label="assistantStrings.conversation">
        <button type="button" class="ast-btn ast-btn--ghost ast-page__back" @click="goBack">
          ‹ {{ assistantStrings.back }}
        </button>
        <p v-if="showReconnecting" class="ast-dock__conn" role="status">
          {{ connLabel }}
        </p>
        <div v-if="openError" class="ast-open-error" role="alert">
          <template v-if="openNotFound">
            <p>{{ assistantStrings.conversationNotFound }}</p>
            <button type="button" class="ast-btn" @click="goBack">
              {{ assistantStrings.back }}
            </button>
          </template>
          <template v-else>
            <p>{{ assistantStrings.failedReasonFallback }}</p>
            <button type="button" class="ast-btn" @click="retryOpen">
              {{ assistantStrings.retry }}
            </button>
          </template>
        </div>
        <AssistantThread
          v-else-if="conversationId !== null"
          :conversation-id="conversationId"
        />
      </section>
    </div>
  </div>
</template>
