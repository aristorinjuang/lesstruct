<script setup lang="ts">
import '@/assets/assistant.css'
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useAssistantStore } from '@/stores/domain/assistant'
import ConversationList from '@/components/organisms/assistant/ConversationList.vue'
import Toast from '@/components/molecules/Toast.vue'
import { useAssistantToast } from '@/composables/useAssistantToast'
import { assistantStrings } from '@/utils/assistantStrings'

const store = useAssistantStore()
const router = useRouter()

const { toastMessage, toastType, toastVisible, toastKey, toastApiError } = useAssistantToast()

onMounted(async () => {
  void store.loadConversations().catch(() => undefined)
  void store.loadStatus().catch(() => undefined)
  void store.loadBrief().catch(() => undefined)
  // Wide screens show the history beside the thread (design §
  // "Full page"), so landing on the bare list with no composer is a
  // dead end: go straight to the last-opened conversation (or a new
  // one), where the list sits beside it. The redirect must match the
  // stylesheet, which hides the list on the thread page only up to
  // 900px (assistant.css): at 768–900px the thread would hide the
  // history and Back would redirect straight back here, stranding
  // the owner. At or below 900px keep the bare list, whose row tap
  // opens the thread on its own screen.
  if (typeof window !== 'undefined' && window.innerWidth > 900) {
    try {
      const thread = await store.ensureActiveConversation()
      const id = thread.conversation?.id ?? store.activeConversationId
      if (id !== null && id !== undefined) {
        void router.replace(`/assistant/${id}`).catch(() => undefined)
      }
    } catch {
      // Stay on the history when the thread cannot be opened.
    }
  }
})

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
    // Stay on the history.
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
</script>

<template>
  <div class="ast-root ast-history-page">
    <Toast
      v-if="toastMessage"
      :key="toastKey"
      :message="toastMessage"
      :type="toastType"
      :visible="toastVisible"
      @dismiss="toastVisible = false"
    />
    <h1 class="page-title">{{ assistantStrings.dockLabel }}</h1>
    <p class="page-subtitle">{{ assistantStrings.historySubtitle }}</p>
    <ConversationList
      :conversations="store.conversations"
      :active-id="store.activeConversationId"
      :running-ids="store.runningConversationIds"
      :pending-ids="store.pendingConversationIds"
      @open="openConversation"
      @new="handleNew"
      @rename="handleRename"
      @archive="handleArchive"
      @unarchive="handleUnarchive"
    />
  </div>
</template>
