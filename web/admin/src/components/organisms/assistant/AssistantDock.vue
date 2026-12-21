<script setup lang="ts">
import '@/assets/assistant.css'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import IconSparkles from '@/components/icons/IconSparkles.vue'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useConfig } from '@/composables/useConfig'
import { clearAuth, useAuth } from '@/composables/useAuth'
import { useRoleStore } from '@/stores/domain/role'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useAssistantStream } from '@/composables/useAssistantStream'
import { useAssistantNotifications } from '@/composables/useAssistantNotifications'
import { useBottomSheet } from '@/composables/useBottomSheet'
import { assistantStrings } from '@/utils/assistantStrings'
import AssistantThread from './AssistantThread.vue'

const { assistantEnabled } = useConfig()
const { role, userId } = useAuth()
const { isMobile } = useBreakpoint()
const roleStore = useRoleStore()
const store = useAssistantStore()
const route = useRoute()
const router = useRouter()

const open = ref(false)
// The thread mounts only once ensureActiveConversation has landed
// the conversation it opens: mounting it against the previously
// active id first would let its thread-switch watcher clear a
// handed-over comment context (and write its prefilled ask into
// the previous thread's draft) before the switch to the landed
// thread happens.
const panelReady = ref(false)
const fabEl = ref<HTMLButtonElement | null>(null)
const panelEl = ref<HTMLElement | null>(null)
let previouslyFocused: HTMLElement | null = null

const isAdmin = computed(() => {
  if (roleStore.me) return roleStore.me.isAdmin
  return role.value?.toLowerCase() === 'admin'
})
const visible = computed(() => assistantEnabled.value && isAdmin.value)
// The notices switch must not promise what the browser cannot do:
// no Notification API, or permission already denied, hides the row.
// Notification.permission is not reactive, so it is mirrored into a
// ref and re-read after each permission ask.
function readNotificationPermission(): NotificationPermission | undefined {
  if (typeof window === 'undefined' || !('Notification' in window)) return undefined
  return window.Notification.permission
}
const notificationPermission = ref<NotificationPermission | undefined>(readNotificationPermission())
function refreshNotificationPermission() {
  notificationPermission.value = readNotificationPermission()
}
// Only a granted permission can actually deliver a notice, so the
// switch appears only then; while permission is still 'default'
// nothing would arrive, and after the ask on close the refreshed
// permission reveals the switch when it was granted.
const noticesAvailable = computed(() => notificationPermission.value === 'granted')
const isAssistantRoute = computed(
  () => route.name === 'assistant' || route.name === 'assistant-conversation',
)
const activeId = computed(() => (open.value ? store.activeConversationId : null))
const stream = useAssistantStream(activeId)
const notifications = useAssistantNotifications()
const sheet = useBottomSheet(() => {
  void closePanel()
})

const title = computed(() => {
  const id = store.activeConversationId
  const conversation = id ? store.threads[id]?.conversation ?? store.conversations.find((c) => c.id === id) : null
  return conversation?.title || assistantStrings.dockLabel
})
const showReconnecting = computed(
  () =>
    stream.state.value === 'reconnecting' ||
    store.connection === 'reconnecting' ||
    store.connection === 'offline',
)
const connLabel = computed(() =>
  store.connection === 'offline' ? assistantStrings.offline : assistantStrings.reconnecting,
)

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('online', onOnline)
  void roleStore.load()
  if (visible.value) {
    void store.loadStatus().catch(() => undefined)
    void store.loadConversations().catch(() => undefined)
    void store.loadBrief().catch(() => undefined)
    // A send queued while no panel was mounted (offline, then a
    // reload) goes out now instead of waiting for a thread to open.
    void store.flushOfflineQueue().catch(() => undefined)
    startStatusPoll()
  }
  syncClosedPoll()
  maybeOpenFromSignal()
})

onUnmounted(() => {
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('online', onOnline)
  stopOpenRetry()
  stopClosedPoll()
  stopStatusPoll()
})

// An account switch without a reload must not keep gating the dock
// with the previous user's capabilities: drop them and refetch.
watch(userId, (id) => {
  roleStore.reset()
  if (id !== null) void roleStore.load()
})

watch(visible, (next) => {
  if (next) {
    void store.loadStatus().catch(() => undefined)
    void store.loadConversations().catch(() => undefined)
    void store.loadBrief().catch(() => undefined)
    void store.flushOfflineQueue().catch(() => undefined)
    startStatusPoll()
    syncClosedPoll()
    maybeOpenFromSignal()
  } else {
    stopStatusPoll()
    stopClosedPoll()
  }
})

// Closing the panel stops the stream, but work may still be running:
// keep polling those threads every ten seconds until nothing runs, so
// the pulse stops and a finished proposal reaches the badge.
let closedPollTimer: ReturnType<typeof setInterval> | null = null
let closedPolling = false

function stopClosedPoll() {
  if (closedPollTimer !== null) {
    clearInterval(closedPollTimer)
    closedPollTimer = null
  }
}

async function pollClosedThreads() {
  if (closedPolling) return
  closedPolling = true
  try {
    for (const id of store.runningConversationIds) {
      await store.pollThread(id).catch(() => undefined)
    }
  } finally {
    closedPolling = false
  }
  if (!store.anyRunning) stopClosedPoll()
}

// Work can start running without any open->close transition (the
// owner leaves the full page mid-turn, another device sends), so the
// closed poll follows anyRunning itself, including at mount.
function syncClosedPoll() {
  // On the full assistant page its own stream follows the thread, so
  // a closed dock poll there would only duplicate it.
  if (!open.value && !isAssistantRoute.value && store.anyRunning) {
    if (closedPollTimer === null) {
      closedPollTimer = setInterval(() => {
        void pollClosedThreads()
      }, 10000)
    }
  } else {
    stopClosedPoll()
  }
}

watch(
  () => store.anyRunning,
  () => syncClosedPoll(),
)

watch(isAssistantRoute, () => syncClosedPoll())

// Another surface asked for the panel (a comment to reply to, the
// dashboard welcome card): open it the same way the FAB does,
// unless a modal or the full assistant page already has the thread.
// The signal is zeroed once handled so a remount does not replay a
// stale request; a signal raised before this (lazy) dock mounted is
// picked up by the mount and visibility checks below.
function maybeOpenFromSignal() {
  if (
    !store.dockOpenSignal ||
    !visible.value ||
    open.value ||
    isAssistantRoute.value ||
    modalIsOpen()
  )
    return
  store.dockOpenSignal = 0
  void openPanel()
}

watch(
  () => store.dockOpenSignal,
  () => maybeOpenFromSignal(),
)

watch(open, (next) => {
  if (next) {
    stopClosedPoll()
    stream.start()
  } else {
    stopOpenRetry()
    stream.stop()
    syncClosedPoll()
  }
})

// The badge counts proposals waiting on the server, which this
// client may not know about yet (created elsewhere, or finished
// while nothing was running locally): refresh the status on the
// same ten-second cadence (design §9).
let statusPollTimer: ReturnType<typeof setInterval> | null = null

function startStatusPoll() {
  if (statusPollTimer !== null) return
  statusPollTimer = setInterval(() => {
    // A hidden tab needs no badge refresh; the next visible tick or
    // the next open catches up.
    if (document.hidden) return
    void store.loadStatus().catch(() => undefined)
    // Idle list poll (design §9): work started on another device
    // shows its pulse in the history without a reload. The badge
    // above already updates from the status; this keeps the list
    // itself fresh while the panel is closed.
    if (!open.value) void store.loadConversations().catch(() => undefined)
  }, 10000)
}

function stopStatusPoll() {
  if (statusPollTimer !== null) {
    clearInterval(statusPollTimer)
    statusPollTimer = null
  }
}

// A failed first open (the list load or the create when every
// conversation is archived) must not strand an empty panel: show
// Reconnecting… and retry ensureActiveConversation with growing
// pauses while the panel stays open, or at once when the browser
// reports it is back online.
const openRetryDelaysMs = [1000, 2000, 4000]
let openRetryTimer: ReturnType<typeof setTimeout> | null = null
let openRetryFailures = 0
let openRetryInFlight = false

function stopOpenRetry() {
  if (openRetryTimer !== null) {
    clearTimeout(openRetryTimer)
    openRetryTimer = null
  }
  openRetryFailures = 0
}

async function attemptEnsureActiveConversation(): Promise<boolean> {
  if (!open.value || openRetryInFlight) return store.activeConversationId !== null
  openRetryInFlight = true
  if (openRetryTimer !== null) {
    clearTimeout(openRetryTimer)
    openRetryTimer = null
  }
  try {
    await store.ensureActiveConversation()
    panelReady.value = true
    openRetryFailures = 0
    if (store.connection === 'reconnecting') store.connection = 'idle'
    return true
  } catch (err) {
    panelReady.value = false
    if (!open.value) return false
    const statusCode = (err as { statusCode?: number })?.statusCode
    // Mirror the stream's 401 handling: an expired session will not
    // heal by retrying the same open, so take the login path instead
    // of sitting on "Reconnecting…" forever.
    if (statusCode === 401) {
      stopOpenRetry()
      store.connection = 'idle'
      clearAuth()
      void router.push('/login').catch(() => undefined)
      return false
    }
    // A cached conversation the server no longer has (deleted
    // elsewhere, or another user's) 404s on every retry: reload the
    // list so the next attempt opens a conversation that exists.
    if (statusCode === 404) {
      await store.loadConversations().catch(() => undefined)
      if (!open.value) return false
    }
    store.connection =
      typeof navigator !== 'undefined' && navigator.onLine === false ? 'offline' : 'reconnecting'
    const delay =
      openRetryDelaysMs[Math.min(openRetryFailures, openRetryDelaysMs.length - 1)] ?? 1000
    openRetryFailures += 1
    openRetryTimer = setTimeout(() => {
      openRetryTimer = null
      void attemptEnsureActiveConversation()
    }, delay)
    return false
  } finally {
    openRetryInFlight = false
  }
}

function onOnline() {
  // Unconditional on the panel being open: a message queued offline
  // must send when the connection returns even if the owner never
  // reopens the panel (the copy promises exactly that).
  if (visible.value) void store.flushOfflineQueue().catch(() => undefined)
  if (!open.value || openRetryInFlight) return
  if (openRetryTimer !== null || store.activeConversationId === null) {
    void attemptEnsureActiveConversation()
  }
}

async function openPanel() {
  previouslyFocused = document.activeElement as HTMLElement | null
  open.value = true
  panelReady.value = false
  stopOpenRetry()
  await attemptEnsureActiveConversation()
  await nextTick()
  // Focusing the composer on phones pops the keyboard over the
  // thread, so move focus into the sheet itself instead (the FAB
  // unmounts while open, leaving focus on the body otherwise).
  // Focusing a tabindex="-1" panel does not raise the keyboard.
  if (isMobile.value) {
    panelEl.value?.focus()
  } else {
    const textarea = document.querySelector<HTMLTextAreaElement>('.ast-dock__panel textarea')
    textarea?.focus()
  }
}

async function closePanel() {
  // A handed-over comment context belongs to this panel visit: leaving
  // without sending must not carry its chip (or its prefilled reply
  // ask, when the draft is still exactly that ask) into a later
  // thread opened from another page.
  const activeIdValue = store.activeConversationId
  if (activeIdValue !== null && store.draftFor(activeIdValue) === assistantStrings.replyDraft) {
    store.setDraft(activeIdValue, '')
  }
  store.clearPendingContext()
  // Closing the panel while work runs is the one moment a
  // notification earns its keep; ask for permission then, once.
  if (store.anyRunning && notifications.enabled.value) {
    void notifications.askPermissionOnce().then(refreshNotificationPermission)
  }
  panelReady.value = false
  open.value = false
  await nextTick()
  // The FAB unmounts while the panel is open, so the element captured
  // on open is detached by now; focus the remounted FAB instead.
  if (fabEl.value) {
    fabEl.value.focus()
  } else {
    previouslyFocused?.focus?.()
  }
}

// A shared Modal (z-index 60) already traps focus when open; the
// panel (z-index 1202) opening over it via Ctrl+K would stack a
// second trap. The FAB sits at z-index 30, unreachable under a
// modal, so guarding the open path covers the click too.
function modalIsOpen(): boolean {
  return document.querySelector('.modal__overlay, .media-detail-modal__backdrop') !== null
}

function togglePanel() {
  if (open.value) {
    void closePanel()
  } else if (!modalIsOpen()) {
    void openPanel()
  }
}

function trapTab(event: KeyboardEvent) {
  if (event.key !== 'Tab' || !open.value || !panelEl.value) return
  const focusables = [
    ...panelEl.value.querySelectorAll<HTMLElement>(
      'button:not([disabled]), textarea:not([disabled]), input:not([disabled]), [href], [tabindex]:not([tabindex="-1"])',
    ),
  ]
  if (!focusables.length) return
  const first = focusables[0] as HTMLElement
  const last = focusables[focusables.length - 1] as HTMLElement
  const active = document.activeElement as HTMLElement | null
  if (!active || !panelEl.value.contains(active)) {
    event.preventDefault()
    first.focus()
  } else if (event.shiftKey && active === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && active === last) {
    event.preventDefault()
    first.focus()
  }
}

function onKeydown(event: KeyboardEvent) {
  if (!visible.value) return
  trapTab(event)
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
    // The full assistant page already shows the thread; the shortcut
    // must not stack the dock panel on top of it.
    if (isAssistantRoute.value) return
    event.preventDefault()
    togglePanel()
    return
  }
  if (event.key === 'Escape' && open.value) {
    void closePanel()
  }
}

async function handleNew() {
  try {
    await store.newConversation()
  } catch {
    // Keep the current thread.
  }
}

function openFullPage() {
  const id = store.activeConversationId
  open.value = false
  void router.push(id ? `/assistant/${id}` : '/assistant')
}
</script>

<template>
  <div v-if="visible" class="ast-root">
    <button
      v-if="!open && !isAssistantRoute"
      ref="fabEl"
      type="button"
      class="ast-dock__fab"
      :class="{ 'ast-dock__fab--running': store.anyRunning }"
      :aria-label="assistantStrings.dockLabel"
      @click="togglePanel"
    >
      <IconSparkles aria-hidden="true" />
      <span class="ast-dock__fab-label">{{ assistantStrings.dockLabel }}</span>
      <span v-if="store.pendingProposals > 0" class="ast-dock__badge">
        {{ store.pendingProposals }}
      </span>
    </button>

    <template v-if="open">
      <div class="ast-dock__scrim" aria-hidden="true" @click="closePanel"></div>
      <aside
        ref="panelEl"
        class="ast-dock__panel"
        tabindex="-1"
        role="dialog"
        aria-modal="true"
        :aria-label="assistantStrings.dockLabel"
        :style="sheet.offset.value ? { transform: `translateY(${sheet.offset.value}px)` } : undefined"
      >
        <div
          class="ast-dock__handle"
          aria-hidden="true"
          @touchstart="sheet.onTouchStart"
          @touchmove="sheet.onTouchMove"
          @touchend="sheet.onTouchEnd"
        >
          <span class="ast-dock__handle-bar"></span>
        </div>
        <div class="ast-dock__header">
          <span class="ast-dock__title">{{ title }}</span>
          <span v-if="showReconnecting" class="ast-dock__conn" role="status">
            {{ connLabel }}
          </span>
          <button type="button" class="ast-icon-btn ast-dock__fullpage-btn" @click="openFullPage">
            <span class="ast-dock__fullpage-full">{{ assistantStrings.openFullPage }}</span>
            <span class="ast-dock__fullpage-short">{{ assistantStrings.openFullPageShort }}</span>
          </button>
          <button type="button" class="ast-icon-btn" :aria-label="assistantStrings.newConversation" @click="handleNew">
            +
          </button>
          <button type="button" class="ast-icon-btn" :aria-label="assistantStrings.close" @click="closePanel">
            ×
          </button>
        </div>
        <div v-if="noticesAvailable" class="ast-dock__notices">
          <label class="ast-dock__notices-label">
            <input
              type="checkbox"
              :checked="notifications.enabled.value"
              @change="(event: Event) => notifications.setEnabled((event.target as HTMLInputElement).checked)"
            />
            {{ assistantStrings.notificationsToggle }}
          </label>
        </div>
        <AssistantThread
          v-if="panelReady && store.activeConversationId !== null"
          :conversation-id="store.activeConversationId"
        />
      </aside>
    </template>
  </div>
</template>
