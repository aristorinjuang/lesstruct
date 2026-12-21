<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import type { Conversation } from '@/types/assistant'
import { formatRelativeTime } from '@/utils/date'
import { assistantStrings } from '@/utils/assistantStrings'

const props = withDefaults(
  defineProps<{
    conversations: Conversation[]
    activeId?: number | null
    runningIds?: Set<number> | number[]
    pendingIds?: Set<number> | number[]
  }>(),
  { activeId: null, runningIds: () => [], pendingIds: () => [] },
)

const emit = defineEmits<{
  open: [id: number]
  new: []
  rename: [id: number, title: string]
  archive: [id: number]
  unarchive: [id: number]
}>()

const filter = ref('')
const showArchived = ref(false)
const editingId = ref<number | null>(null)
const editingTitle = ref('')
const confirmingArchiveId = ref<number | null>(null)

function asSet(ids: Set<number> | number[]): Set<number> {
  return ids instanceof Set ? ids : new Set(ids)
}

const filtered = computed(() => {
  const base = props.conversations.filter((c) =>
    showArchived.value ? c.status === 'archived' : c.status !== 'archived',
  )
  const q = filter.value.trim().toLowerCase()
  if (!q) return base
  return base.filter((c) => c.title.toLowerCase().includes(q))
})

function startRename(conversation: Conversation) {
  editingId.value = conversation.id
  editingTitle.value = conversation.title
}

const ARCHIVE_CONFIRM_WINDOW_MS = 4000
let archiveTimer: ReturnType<typeof setTimeout> | null = null

function disarmArchive() {
  confirmingArchiveId.value = null
  if (archiveTimer !== null) {
    clearTimeout(archiveTimer)
    archiveTimer = null
  }
}

onUnmounted(disarmArchive)

// Archiving can be undone from the Archived toggle, but the first
// tap still only arms the button: a second tap archives, so a stray
// tap on the icon cannot hide a conversation by accident. Like the
// brief clear, the arm lapses after a few seconds instead of staying
// live indefinitely.
function handleArchive(id: number) {
  if (confirmingArchiveId.value === id) {
    disarmArchive()
    emit('archive', id)
    return
  }
  confirmingArchiveId.value = id
  if (archiveTimer !== null) clearTimeout(archiveTimer)
  archiveTimer = setTimeout(disarmArchive, ARCHIVE_CONFIRM_WINDOW_MS)
}

function commitRename(id: number) {
  const title = editingTitle.value.trim()
  editingId.value = null
  if (title) emit('rename', id, title)
}
</script>

<template>
  <div class="ast-conv-list">
    <button type="button" class="ast-btn ast-btn--primary" @click="emit('new')">
      + {{ assistantStrings.newConversation }}
    </button>
    <input
      v-model="filter"
      class="ast-conv-filter"
      type="search"
      :placeholder="assistantStrings.historyFilter"
      :aria-label="assistantStrings.historyFilter"
    />
    <label class="ast-conv-archived-toggle">
      <input v-model="showArchived" type="checkbox" />
      {{ assistantStrings.archived }}
    </label>
    <div
      v-for="conversation in filtered"
      :key="conversation.id"
      class="ast-conv-row"
      :class="{ 'ast-conv-row--active': conversation.id === activeId }"
    >
      <input
        v-if="editingId === conversation.id"
        v-model="editingTitle"
        class="ast-conv-rename"
        type="text"
        :aria-label="assistantStrings.rename"
        @keydown.enter="commitRename(conversation.id)"
        @blur="commitRename(conversation.id)"
      />
      <button
        v-else
        type="button"
        class="ast-conv-main"
        @click="emit('open', conversation.id)"
      >
        <span class="ast-conv-title">{{ conversation.title }}</span>
        <span class="ast-conv-time">
          {{ formatRelativeTime(conversation.lastMessageAt || conversation.updatedAt) }}
        </span>
      </button>
      <span
        v-if="asSet(runningIds).has(conversation.id)"
        class="ast-conv-spinner"
        role="img"
        :aria-label="assistantStrings.runningStatus"
      ></span>
      <span
        v-else-if="asSet(pendingIds).has(conversation.id)"
        class="ast-conv-dot"
        role="img"
        :aria-label="assistantStrings.changeWaiting"
      ></span>
      <button
        v-if="editingId !== conversation.id"
        type="button"
        class="ast-icon-btn"
        :aria-label="`${assistantStrings.rename} ${conversation.title}`"
        @click="startRename(conversation)"
      >
        ✎
      </button>
      <button
        v-if="conversation.status === 'archived'"
        type="button"
        class="ast-btn ast-btn--ghost"
        :aria-label="`${assistantStrings.unarchive} ${conversation.title}`"
        @click="emit('unarchive', conversation.id)"
      >
        {{ assistantStrings.unarchive }}
      </button>
      <button
        v-else-if="confirmingArchiveId === conversation.id"
        type="button"
        class="ast-btn ast-btn--danger"
        :aria-label="`${assistantStrings.archiveConfirm} ${conversation.title}`"
        @click="handleArchive(conversation.id)"
      >
        {{ assistantStrings.archiveConfirm }}
      </button>
      <button
        v-else
        type="button"
        class="ast-icon-btn"
        :aria-label="`${assistantStrings.archive} ${conversation.title}`"
        @click="handleArchive(conversation.id)"
      >
        ⤓
      </button>
    </div>
    <p v-if="!filtered.length" class="ast-msg__meta">
      {{ showArchived ? assistantStrings.noArchivedConversations : assistantStrings.noConversations }}
    </p>
  </div>
</template>
