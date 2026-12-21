<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useThemegenStore } from '@/stores/domain/themegen'
import { usePageContext } from '@/composables/usePageContext'
import { useAuth } from '@/composables/useAuth'
import { isProposalStale, proposalTheme } from '@/utils/assistant'
import Toast from '@/components/molecules/Toast.vue'
import { useAssistantToast } from '@/composables/useAssistantToast'
import { ApiError } from '@/utils/request'
import { assistantStrings } from '@/utils/assistantStrings'
import type { Message, Proposal, SiteBrief } from '@/types/assistant'
import AssistantMessage from './AssistantMessage.vue'
import AssistantComposer from './AssistantComposer.vue'
import ProposalCard from './ProposalCard.vue'
import SiteBriefCard from './SiteBriefCard.vue'
import PendingBar from '@/components/molecules/assistant/PendingBar.vue'
import AssistantAvatar from '@/components/molecules/assistant/AssistantAvatar.vue'

const props = defineProps<{ conversationId: number }>()

const store = useAssistantStore()
const route = useRoute()
const themegen = useThemegenStore()
const { userId } = useAuth()
const { label: pageLabel, suggestions: pageSuggestions } = usePageContext()

const scrollEl = ref<HTMLElement | null>(null)
const composerEl = ref<InstanceType<typeof AssistantComposer> | null>(null)
const contextDismissed = ref(false)
const editingProposal = ref<Proposal | null>(null)
// Cards whose action is still in flight: the server claims
// follow-ups without publishing `applying`, so the card itself
// must stay busy until the request settles.
const busyProposals = ref<Set<number>>(new Set())
const sending = ref(false)
const atBottom = ref(true)
const hasNewBelow = ref(false)
const awayBanner = ref<string | null>(null)
const awayProposalIds = ref<number[]>([])
let awayCheckedFor = -1
const { toastMessage, toastType, toastVisible, toastKey, toastApiError } = useAssistantToast()

store.threadFor(props.conversationId)
const thread = computed(() => store.threadFor(props.conversationId))
const messages = computed(() => thread.value.messages)
const proposals = computed(() => thread.value.proposals)
const pendingCount = computed(() => proposals.value.filter((p) => p.state === 'proposed').length)
const runningMessage = computed(
  () =>
    messages.value.find(
      (m) => m.role === 'assistant' && (m.state === 'pending' || m.state === 'running'),
    ) ?? null,
)
const draft = computed({
  get: () => store.draftFor(props.conversationId),
  set: (text: string) => store.setDraft(props.conversationId, text),
})
const isFirstConversation = computed(() => {
  const list = store.conversations
  if (!list.length) return true
  if (list[list.length - 1]?.id === props.conversationId) return true
  // The cap auto-archives the oldest thread, which would bury the
  // brief card in the archived history; the oldest active thread
  // carries it too so it stays one tap away.
  const oldestActive = [...list].reverse().find((c) => c.status !== 'archived')
  return oldestActive?.id === props.conversationId
})
const showGreeting = computed(
  () => store.briefLoaded && messages.value.length === 0 && !store.briefExists,
)
const suggestions = computed(() => {
  if (runningMessage.value) return [] as string[]
  if (showGreeting.value) return [...assistantStrings.suggestionsNewSite]
  return [...pageSuggestions.value]
})
const contextLabel = computed(() => {
  if (contextDismissed.value) return null
  // A context handed over from another surface (the comment being
  // replied to) replaces the page label and rides the next send.
  if (store.pendingContextLabel) return store.pendingContextLabel
  // The assistant's own pages are not "context" worth sending. Compare
  // route names, not label text: the display name ("AI assistant") and
  // the route title ("Assistant") legitimately differ.
  if (route.name === 'assistant' || route.name === 'assistant-conversation') return null
  const label = pageLabel.value
  if (!label) return null
  return label
})
const composerEnabled = computed(() => store.status?.enabled !== false)
// The chip's kind rides alongside its label so the remove button's
// aria-label never has to guess the kind from the label's wording.
const contextKind = computed<'comment' | 'page'>(() =>
  !contextDismissed.value && store.pendingContextLabel ? 'comment' : 'page',
)

// A handed-over context (a comment to reply to) starts the composer
// with the ask already written, without clobbering a draft the
// owner typed themselves.
watch(
  () => store.pendingContextLabel,
  (label) => {
    if (label && !draft.value.trim()) draft.value = assistantStrings.replyDraft
  },
  { immediate: true },
)

function removeContext() {
  // Removing the chip also drops the prefilled reply ask when the
  // draft is still exactly that ask; an owner-edited draft stays.
  if (draft.value === assistantStrings.replyDraft) draft.value = ''
  contextDismissed.value = true
  store.clearPendingContext()
}

function proposalsFor(messageId: number): Proposal[] {
  return proposals.value.filter((p) => p.messageId === messageId)
}
const orphanProposals = computed(() => {
  const ids = new Set(messages.value.map((m) => m.id))
  const orphans = proposals.value.filter((p) => !ids.has(p.messageId))
  // Long threads load one message page, but every proposal comes
  // back: cards for unloaded older messages would dump at the
  // bottom after the newest message. While an earlier page is
  // unloaded, only live cards (waiting, working, failed) stay;
  // settled ones reappear under their message once it loads.
  if (!thread.value.hasMore) return orphans
  const oldest = messages.value.find((m) => m.id > 0)?.id
  if (oldest === undefined) return orphans
  return orphans.filter(
    (p) =>
      p.messageId >= oldest ||
      p.state === 'proposed' ||
      p.state === 'applying' ||
      p.state === 'failed',
  )
})

function scrollToBottom() {
  const el = scrollEl.value
  if (el) el.scrollTop = el.scrollHeight
  hasNewBelow.value = false
  atBottom.value = true
}

function onScroll() {
  const el = scrollEl.value
  if (!el) return
  atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 80
  if (atBottom.value) hasNewBelow.value = false
  // Reaching the top loads the earlier page, keeping the reading
  // position stable across the prepend.
  if (
    el.scrollTop <= 24 &&
    thread.value.loaded &&
    thread.value.hasMore &&
    !thread.value.loadingEarlier
  ) {
    void loadEarlierKeepingPosition()
  }
}

async function loadEarlierKeepingPosition() {
  const el = scrollEl.value
  if (!el) return
  const previousHeight = el.scrollHeight
  const previousTop = el.scrollTop
  try {
    await store.loadEarlierMessages(props.conversationId)
  } catch {
    // The next scroll to the top retries.
    return
  }
  await nextTick()
  const current = scrollEl.value
  if (current) current.scrollTop = current.scrollHeight - previousHeight + previousTop
}

let prevFirstServerId: number | null = null
let prevLastMessageId: number | null = null

watch(
  () =>
    [
      messages.value.map((m) => `${m.id}:${m.text.length}:${m.state}`).join('|'),
      // A proposal card landing (or changing state) after the last
      // message update — the polling-fallback path — must be followed too.
      proposals.value.map((p) => `${p.id}:${p.state}`).join('|'),
    ].join('#'),
  () => {
    const firstServerId = messages.value.find((m) => m.id > 0)?.id ?? null
    const lastMessageId = messages.value[messages.value.length - 1]?.id ?? null
    // A prepended earlier page (first id moves back, last id stays)
    // is above the reading position, not new below it: neither
    // scroll nor raise the pill for it.
    const isPrepend =
      prevFirstServerId !== null &&
      firstServerId !== null &&
      firstServerId < prevFirstServerId &&
      lastMessageId !== null &&
      lastMessageId === prevLastMessageId
    prevFirstServerId = firstServerId
    prevLastMessageId = lastMessageId
    if (isPrepend) return
    if (atBottom.value) {
      void nextTick(scrollToBottom)
    } else {
      hasNewBelow.value = true
    }
  },
)

watch(
  () => props.conversationId,
  (_newId, oldId) => {
    // Switching threads is leaving this one: stamp it seen now, not
    // only on unmount, or switching away and back re-announces the
    // same away banner.
    if (oldId !== undefined) markSeen(oldId)
    contextDismissed.value = false
    // A handed-over context belongs to the thread it was opened in:
    // drop its prefilled reply ask from that thread's draft too,
    // when the draft is still exactly that ask.
    if (oldId !== undefined && store.draftFor(oldId) === assistantStrings.replyDraft) {
      store.setDraft(oldId, '')
    }
    store.clearPendingContext()
    editingProposal.value = null
    awayBanner.value = null
    awayProposalIds.value = []
    awayCheckedFor = -1
    prevFirstServerId = null
    prevLastMessageId = null
    atBottom.value = true
    void store.flushOfflineQueue().catch(() => undefined)
    void nextTick(scrollToBottom)
  },
)

function onOnline() {
  void store.flushOfflineQueue().catch(() => undefined)
}

function seenKey(conversationId: number = props.conversationId): string {
  // Per user in localStorage (like the store's drafts/queue keys): a
  // new tab or another client must still get the away banner, and
  // another admin on this browser must not inherit the timestamp.
  return `lesstruct_assistant_seen:${userId.value ?? 'anon'}:${conversationId}`
}

function markSeen(conversationId: number) {
  try {
    localStorage.setItem(seenKey(conversationId), String(Date.now()))
  } catch {
    // Ignore.
  }
}

// A banner summarises what was applied while this thread was closed. It
// must be compared only once openConversation has loaded the thread;
// at mount the proposals are usually still empty.
function checkAwayBanner() {
  if (awayCheckedFor === props.conversationId) return
  awayCheckedFor = props.conversationId
  try {
    const seen = localStorage.getItem(seenKey())
    if (!seen) return
    const fresh = thread.value.proposals.filter(
      (p) =>
        p.state === 'applied' &&
        p.appliedAt &&
        new Date(p.appliedAt).getTime() > Number(seen),
    )
    if (fresh.length) {
      awayBanner.value = `${assistantStrings.awayPrefix} ${fresh.map((p) => p.title).join(', ')}.`
      awayProposalIds.value = fresh.map((p) => p.id)
    }
  } catch {
    // Local storage unavailable: no banner.
  }
}

watch(
  () => thread.value.loaded,
  (loaded) => {
    // openConversation flips loaded false->true on every open, so the
    // banner is re-checked against the fresh snapshot, not just once
    // at mount on possibly stale cached proposals.
    if (loaded) checkAwayBanner()
    else awayCheckedFor = -1
  },
  { immediate: true },
)

onMounted(() => {
  window.addEventListener('online', onOnline)
  // A send queued while the panel was closed (or before a reload)
  // goes out as soon as a thread is shown again.
  void store.flushOfflineQueue().catch(() => undefined)
  void nextTick(scrollToBottom)
})

onUnmounted(() => {
  window.removeEventListener('online', onOnline)
  markSeen(props.conversationId)
})

async function handleSend() {
  // One send in flight at a time: a double tap must not spend a
  // second bubble that the server then refuses while a turn runs.
  if (sending.value) return
  const text = draft.value
  if (!text.trim()) return
  sending.value = true
  try {
    if (editingProposal.value) {
      const edited = editingProposal.value
      editingProposal.value = null
      // The edited card stays live until the owner dismisses it:
      // auto-rejecting it when a same-kind replacement lands cannot
      // be undone, and the owner may still want the original.
      try {
        await store.sendMessage(
          props.conversationId,
          `${assistantStrings.aboutProposal(edited.title)}${text.trim()}`,
        )
        // The store clears only an exact draft match, which the
        // "About …:" prefix defeats; clear here when the composer
        // still holds the submitted text. A null result means the send
        // was queued, and the store's persisted queue now owns the
        // text, so the composer copy goes too.
        if (draft.value === text) draft.value = ''
      } catch (err) {
        // A server refusal keeps the draft for a retry and says why. A
        // network failure queued the send in the store instead, so the
        // composer copy goes with the queued entry.
        if ((err as ApiError)?.statusCode) {
          toastApiError(err, assistantStrings.failedReasonFallback)
        } else if (draft.value === text) {
          draft.value = ''
        }
      }
      return
    }
    try {
      await store.sendMessage(props.conversationId, text, {
        pageContext: contextLabel.value ?? undefined,
      })
      // The handed-over context rode this send; it is one-shot, so
      // the next message goes back to plain page context.
      store.clearPendingContext()
    } catch (err) {
      // The optimistic message shows its own retry affordance; a
      // server refusal (429, daily limit, turn_in_progress) also
      // surfaces its reason instead of only "Not sent".
      if ((err as ApiError)?.statusCode) toastApiError(err, assistantStrings.failedReasonFallback)
    }
  } finally {
    sending.value = false
  }
}

function handlePick(text: string) {
  draft.value = text
  composerEl.value?.focus()
}

async function handleRetry(message: Message) {
  if (message.role === 'owner') {
    try {
      await store.sendMessage(props.conversationId, message.text, {
        clientMessageId: message.clientMessageId,
        pageContext: message.pageContext,
      })
    } catch {
      // Still queued or failed; the bubble keeps its retry.
    }
    return
  }
  if (message.state === 'stopped') {
    try {
      await store.sendMessage(props.conversationId, assistantStrings.continue)
    } catch {
      // The new optimistic message carries the retry.
    }
    return
  }
  const index = messages.value.findIndex((m) => m.id === message.id)
  const owner = messages.value.slice(0, index)
    .reverse()
    .find((m) => m.role === 'owner')
  if (owner) {
    try {
      await store.sendMessage(props.conversationId, owner.text, {
        pageContext: owner.pageContext,
      })
    } catch {
      // The new optimistic message carries the retry.
    }
  }
}

async function handleStop() {
  if (runningMessage.value) {
    try {
      await store.stopMessage(runningMessage.value.id)
    } catch {
      // The stream will settle the message state.
    }
  }
}

function focusComposer() {
  composerEl.value?.focus()
}

async function withBusy(proposal: Proposal, fn: () => Promise<void>): Promise<boolean> {
  if (busyProposals.value.has(proposal.id)) return false
  busyProposals.value = new Set([...busyProposals.value, proposal.id])
  try {
    await fn()
    return true
  } finally {
    busyProposals.value = new Set([...busyProposals.value].filter((id) => id !== proposal.id))
  }
}

async function handleConfirm(proposal: Proposal) {
  await withBusy(proposal, async () => {
    try {
      await store.confirmProposal(proposal.id)
    } catch (err) {
      // Stale proposals are marked on the card by the store.
      toastApiError(err, assistantStrings.failedReasonFallback)
    }
  })
}

async function handleReject(proposal: Proposal) {
  await withBusy(proposal, async () => {
    try {
      await store.rejectProposal(proposal.id)
    } catch (err) {
      toastApiError(err, assistantStrings.failedReasonFallback)
    }
  })
}

async function handleDismiss(proposal: Proposal) {
  await withBusy(proposal, async () => {
    // A stale card hides a still-proposed server proposal, and a failed
    // card must be dismissed on the server too; dismissing either only
    // locally would leave the row (and its badge) behind on reopen.
    if (
      (isProposalStale(proposal) && proposal.state === 'proposed') ||
      proposal.state === 'failed'
    ) {
      // Inline (not handleReject): the busy guard above already
      // holds this card, and a nested withBusy would no-op.
      try {
        await store.rejectProposal(proposal.id)
      } catch (err) {
        toastApiError(err, assistantStrings.failedReasonFallback)
      }
    }
    // Dismiss is only offered on stale or failed cards, handled above;
    // there is no local-only dismiss left to record.
  })
}

async function handleFollowUp(proposal: Proposal, action: string) {
  await withBusy(proposal, async () => {
    try {
      await store.followUp(proposal.id, action as 'activate' | 'undo' | 'retry')
    } catch (err) {
      toastApiError(err, assistantStrings.failedReasonFallback)
    }
  })
}

async function handleUndo(proposal: Proposal) {
  await withBusy(proposal, async () => {
    try {
      await store.followUp(proposal.id, 'undo')
    } catch (err) {
      toastApiError(err, assistantStrings.failedReasonFallback)
    }
  })
}

async function handleRetryProposal(proposal: Proposal) {
  await withBusy(proposal, async () => {
    try {
      await store.followUp(proposal.id, 'retry')
    } catch (err) {
      toastApiError(err, assistantStrings.failedReasonFallback)
    }
  })
}

function handleEditRequest(proposal: Proposal) {
  editingProposal.value = proposal
  focusComposer()
}

async function handlePreview(proposal: Proposal) {
  const theme = proposalTheme(proposal)
  if (!theme) return
  try {
    await themegen.preview(theme)
    window.open('/', '_blank', 'noopener')
  } catch (err) {
    toastApiError(err, assistantStrings.failedReasonFallback)
  }
}

async function handleSaveBrief(next: SiteBrief, done?: (ok: boolean) => void) {
  try {
    await store.saveBrief(next)
    done?.(true)
  } catch (err) {
    toastApiError(err, assistantStrings.failedReasonFallback)
    // The brief card keeps its edit form open on failure.
    done?.(false)
  }
}

async function handleClearBrief() {
  try {
    await store.saveBrief({})
  } catch (err) {
    toastApiError(err, assistantStrings.failedReasonFallback)
  }
}

function scrollToProposal(id: number) {
  document
    .getElementById(`proposal-${id}`)
    ?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  atBottom.value = false
}

function jumpToPending() {
  const first = proposals.value.find((p) => p.state === 'proposed')
  if (!first) return
  scrollToProposal(first.id)
}

// The away banner lists applied proposals, so its Show button jumps to
// the first of those, not to whatever happens to be proposed.
function jumpToAway() {
  const first =
    proposals.value.find((p) => awayProposalIds.value.includes(p.id)) ??
    proposals.value.find((p) => p.state === 'applied')
  if (!first) return
  scrollToProposal(first.id)
}
</script>

<template>
  <div class="ast-root ast-thread">
    <Toast
      v-if="toastMessage"
      :key="toastKey"
      :message="toastMessage"
      :type="toastType"
      :visible="toastVisible"
      @dismiss="toastVisible = false"
    />
    <div ref="scrollEl" class="ast-thread__scroll" role="log" aria-live="polite" :aria-label="assistantStrings.conversationLog" @scroll="onScroll">
      <div class="ast-thread__column">
        <SiteBriefCard
          v-if="store.briefExists && isFirstConversation"
          :brief="store.brief"
          :exists="store.briefExists"
          @save="handleSaveBrief"
          @clear="handleClearBrief"
        />

        <div v-if="awayBanner" class="ast-away-banner" role="status">
          <span>{{ awayBanner }}</span>
          <button type="button" class="ast-btn ast-btn--ghost" @click="jumpToAway">
            {{ assistantStrings.show }}
          </button>
        </div>

        <p v-if="thread.loadingEarlier" class="ast-thread__loading-earlier" role="status">
          {{ assistantStrings.loadingEarlier }}
        </p>
        <!-- Hidden only while a page is loading or none is left, so a
             failed load keeps the retry affordance on screen. -->
        <button
          v-else-if="thread.hasMore"
          type="button"
          class="ast-btn ast-btn--ghost ast-thread__load-earlier"
          @click="loadEarlierKeepingPosition"
        >
          {{ assistantStrings.loadEarlier }}
        </button>

        <article v-if="showGreeting" class="ast-msg ast-msg--assistant" :aria-label="assistantStrings.assistantMessageLabel">
          <div class="ast-msg__header">
            <AssistantAvatar />
            <span class="ast-msg__name">{{ assistantStrings.assistantName }}</span>
          </div>
          <div class="ast-msg__text">
            <p>{{ assistantStrings.greeting }}</p>
          </div>
        </article>

        <template v-for="message in messages" :key="message.id">
          <AssistantMessage :message="message" @retry="handleRetry" />
          <div
            v-for="proposal in proposalsFor(message.id)"
            :id="`proposal-${proposal.id}`"
            :key="proposal.id"
          >
            <ProposalCard
              :proposal="proposal"
              :busy="busyProposals.has(proposal.id)"
              @confirm="handleConfirm"
              @reject="handleReject"
              @dismiss="handleDismiss"
              @followup="handleFollowUp"
              @undo="handleUndo"
              @retry="handleRetryProposal"
              @edit-request="handleEditRequest"
              @preview="handlePreview"
            />
          </div>
        </template>

        <div
          v-for="proposal in orphanProposals"
          :id="`proposal-${proposal.id}`"
          :key="proposal.id"
        >
          <ProposalCard
            :proposal="proposal"
            :busy="busyProposals.has(proposal.id)"
            @confirm="handleConfirm"
            @reject="handleReject"
            @dismiss="handleDismiss"
            @followup="handleFollowUp"
            @undo="handleUndo"
            @retry="handleRetryProposal"
            @edit-request="handleEditRequest"
            @preview="handlePreview"
          />
        </div>
      </div>
    </div>

    <div class="ast-thread__footer">
      <button
        v-if="hasNewBelow && !atBottom"
        type="button"
        class="ast-btn ast-thread__new-pill"
        @click="scrollToBottom"
      >
        {{ assistantStrings.newMessages }}
      </button>

      <PendingBar :count="pendingCount" @jump="jumpToPending" />

      <AssistantComposer
        ref="composerEl"
        v-model:draft="draft"
        :enabled="composerEnabled"
        :running="runningMessage !== null"
        :sending="sending"
        :suggestions="suggestions"
        :context-label="contextLabel"
        :context-kind="contextKind"
        :edit-mode="editingProposal !== null"
        @send="handleSend"
        @stop="handleStop"
        @pick="handlePick"
        @remove-context="removeContext"
        @cancel-edit="editingProposal = null"
      />
    </div>
  </div>
</template>
