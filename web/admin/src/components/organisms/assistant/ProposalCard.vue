<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import type { Proposal } from '@/types/assistant'
import {
  appliedLink,
  hasUndo,
  isProposalStale,
  isRecord,
  parseFollowUps,
  primaryActionLabel,
  proposalStep,
  proposalTheme,
  timeEstimate,
  usesAI,
} from '@/utils/assistant'
import { formatRelativeTime } from '@/utils/date'
import { assistantStrings } from '@/utils/assistantStrings'
import ChangeList from '@/components/molecules/assistant/ChangeList.vue'
import FieldTable from '@/components/molecules/assistant/FieldTable.vue'
import ProgressSteps from '@/components/molecules/assistant/ProgressSteps.vue'

const props = withDefaults(defineProps<{ proposal: Proposal; busy?: boolean }>(), { busy: false })

// While an action is in flight the buttons disable: follow-up
// clicks are claimed server-side without publishing `applying`, so
// a second tap would only earn an error toast.
function act(fn: () => void) {
  if (props.busy) return
  fn()
}

const emit = defineEmits<{
  confirm: [proposal: Proposal]
  reject: [proposal: Proposal]
  dismiss: [proposal: Proposal]
  followup: [proposal: Proposal, action: string]
  undo: [proposal: Proposal]
  retry: [proposal: Proposal]
  'edit-request': [proposal: Proposal]
  preview: [proposal: Proposal]
}>()

const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | null = null

function syncTimer() {
  if (props.proposal.state === 'applying' && timer === null) {
    now.value = Date.now()
    timer = setInterval(() => {
      now.value = Date.now()
    }, 1000)
  } else if (props.proposal.state !== 'applying' && timer !== null) {
    clearInterval(timer)
    timer = null
  }
}

// The normal proposed -> applying move happens after mount, so the
// elapsed ticker must follow the state, not just the mount.
watch(() => props.proposal.state, syncTimer, { immediate: true })
onUnmounted(() => {
  if (timer) clearInterval(timer)
})

const showPreview = computed(
  () => proposalTheme(props.proposal) !== '' && props.proposal.kind !== 'theme.generate',
)
// A generated theme cannot be previewed while proposed (it does not
// exist yet), but once applied it can — like any other theme card.
const canPreviewApplied = computed(
  () =>
    props.proposal.state === 'applied' &&
    proposalTheme(props.proposal) !== '' &&
    (props.proposal.kind === 'theme.generate' || showPreview.value),
)

const stale = computed(() => isProposalStale(props.proposal))
const collapsed = computed(
  () => props.proposal.state === 'rejected' || props.proposal.state === 'undone',
)
const collapsedLabel = computed(() =>
  props.proposal.state === 'undone' ? `${assistantStrings.undone} — ${props.proposal.title}` : `${assistantStrings.dismissed} — ${props.proposal.title}`,
)
const followups = computed(() => parseFollowUps(props.proposal.followups))
const link = computed(() => appliedLink(props.proposal))
const estimate = computed(() => timeEstimate(props.proposal.kind))
const primaryLabel = computed(() => primaryActionLabel(props.proposal.kind))
const isHighRisk = computed(() => props.proposal.risk === 'high')

const elapsed = computed(() => {
  const start = props.proposal.decidedAt || props.proposal.createdAt
  if (!start) return ''
  const startMs = new Date(start).getTime()
  if (Number.isNaN(startMs)) return ''
  const secs = Math.max(0, Math.floor((now.value - startMs) / 1000))
  const m = Math.floor(secs / 60)
  const s = secs % 60
  return m > 0
    ? `${m}:${String(s).padStart(2, '0')} ${assistantStrings.elapsed}`
    : `${s}s ${assistantStrings.elapsed}`
})

const appliedWhen = computed(() => {
  if (!props.proposal.appliedAt) return ''
  const when = formatRelativeTime(props.proposal.appliedAt)
  // "Applied Just now" reads wrong mid-sentence; the relative-time
  // helper capitalises its standalone "Just now".
  return when === 'Just now' ? 'just now' : when
})

const previewFields = computed(() => {
  if (isRecord(props.proposal.preview) && Array.isArray(props.proposal.preview.fields)) {
    return props.proposal.preview.fields
  }
  return undefined
})

const commentPreview = computed(() => {
  if (props.proposal.kind !== 'comment.reply') return null
  const changes = props.proposal.changes
  const first = Array.isArray(changes) ? changes[0] : undefined
  if (!isRecord(first)) return null
  return {
    parentText: String(first.parentText ?? ''),
    parentAuthor: String(first.parentAuthor ?? ''),
    text: String(first.text ?? ''),
  }
})

const highRiskText = computed(() => {
  if (props.proposal.kind === 'comment.reply') {
    return assistantStrings.highRiskReply(commentPreview.value?.parentAuthor ?? '')
  }
  if (props.proposal.kind === 'posttype.delete') return assistantStrings.highRiskDeleteType
  return assistantStrings.highRisk
})

const draftPreview = computed(() => {
  if (!isRecord(props.proposal.preview)) return null
  const title = props.proposal.preview.title
  const content = props.proposal.preview.content
  if (typeof title !== 'string' && typeof content !== 'string') return null
  return { title: String(title ?? ''), content: String(content ?? '') }
})

const genericPreviewRows = computed(() => {
  if (!isRecord(props.proposal.preview)) return []
  if (props.proposal.kind === 'theme.generate' || props.proposal.kind === 'theme.activate') return []
  if (draftPreview.value) return []
  return Object.entries(props.proposal.preview)
    .filter(([key, value]) => key !== 'theme' && value !== undefined && value !== null && typeof value !== 'object')
    .map(([key, value]) => ({ key, value: String(value) }))
})

const showPreviewSection = computed(
  () =>
    commentPreview.value !== null ||
    draftPreview.value !== null ||
    previewFields.value !== undefined ||
    genericPreviewRows.value.length > 0,
)
</script>

<template>
  <section
    v-if="collapsed"
    class="ast-proposal ast-proposal--collapsed"
    :aria-label="proposal.title"
    :data-proposal-state="proposal.state"
  >
    <span>{{ collapsedLabel }}</span>
  </section>

  <section
    v-else
    class="ast-proposal"
    :class="{
      'ast-proposal--stale': stale,
      'ast-proposal--failed': proposal.state === 'failed',
    }"
    role="group"
    :aria-label="proposal.title"
    :data-proposal-state="proposal.state"
  >
    <div class="ast-proposal__title">
      <span aria-hidden="true">
        <template v-if="proposal.state === 'applied'">✓</template>
        <template v-else>✦</template>
      </span>
      <span>{{ proposal.title }}</span>
    </div>

    <p v-if="proposal.summary" class="ast-proposal__summary">{{ proposal.summary }}</p>
    <p v-if="isHighRisk && proposal.state === 'proposed'" class="ast-proposal__risk">
      {{ highRiskText }}
    </p>

    <ChangeList :changes="proposal.changes" />

    <div v-if="showPreviewSection" class="ast-proposal__preview">
      <template v-if="commentPreview">
        <blockquote>
          <strong v-if="commentPreview.parentAuthor">{{ commentPreview.parentAuthor }}</strong>
          {{ commentPreview.parentText }}
        </blockquote>
        <p>{{ commentPreview.text }}</p>
      </template>
      <template v-else-if="draftPreview">
        <strong v-if="draftPreview.title">{{ draftPreview.title }}</strong>
        <p v-if="draftPreview.content">{{ draftPreview.content }}</p>
      </template>
      <FieldTable v-else-if="previewFields" :fields="previewFields" />
      <template v-else>
        <div v-for="row in genericPreviewRows" :key="row.key">
          <strong>{{ row.key }}:</strong> {{ row.value }}
        </div>
      </template>
    </div>

    <div v-if="proposal.state === 'proposed' && !stale" class="ast-proposal__meta">
      <span v-if="estimate">⏱ {{ estimate }}</span>
      <span v-if="usesAI(proposal.kind)" class="ast-ai-tag">{{ assistantStrings.usesAI }}</span>
    </div>

    <!-- Proposed: waiting for the owner -->
    <div v-if="proposal.state === 'proposed' && !stale" class="ast-proposal__actions">
      <button
        v-if="showPreview"
        type="button"
        class="ast-btn ast-btn--ghost"
        @click="emit('preview', proposal)"
      >
        {{ assistantStrings.preview }}
      </button>
      <button type="button" class="ast-btn ast-btn--ghost" :disabled="busy" @click="act(() => emit('edit-request', proposal))">
        {{ assistantStrings.editRequest }}
      </button>
      <span class="ast-spacer"></span>
      <button type="button" class="ast-btn ast-btn--ghost" :disabled="busy" @click="act(() => emit('reject', proposal))">
        {{ assistantStrings.dismiss }}
      </button>
      <button
        type="button"
        class="ast-btn"
        :class="isHighRisk ? 'ast-btn--danger' : 'ast-btn--primary'"
        :disabled="busy"
        @click="act(() => emit('confirm', proposal))"
      >
        {{ primaryLabel }}
      </button>
    </div>

    <!-- Stale -->
    <div v-else-if="stale">
      <p class="ast-proposal__summary">{{ assistantStrings.stale }}</p>
      <div class="ast-proposal__actions">
        <span class="ast-spacer"></span>
        <button type="button" class="ast-btn ast-btn--ghost" :disabled="busy" @click="act(() => emit('dismiss', proposal))">
          {{ assistantStrings.dismiss }}
        </button>
      </div>
    </div>

    <!-- Applying -->
    <template v-else-if="proposal.state === 'applying'">
      <ProgressSteps :step="proposalStep(proposal)" :elapsed="elapsed" />
      <p class="ast-msg__meta">{{ assistantStrings.youCanLeave }}</p>
    </template>

    <!-- Applied -->
    <template v-else-if="proposal.state === 'applied'">
      <p class="ast-proposal__applied-note">
        <span aria-hidden="true">✓</span>
        <span>{{ assistantStrings.appliedAgo }} {{ appliedWhen }}</span>
      </p>
      <div v-if="followups.length || link || hasUndo(proposal) || canPreviewApplied" class="ast-proposal__actions">
        <button
          v-if="canPreviewApplied"
          type="button"
          class="ast-btn ast-btn--ghost"
          @click="emit('preview', proposal)"
        >
          {{ assistantStrings.preview }}
        </button>
        <button
          v-for="followup in followups"
          :key="followup.action"
          type="button"
          class="ast-btn ast-btn--primary"
          :disabled="busy"
          @click="act(() => emit('followup', proposal, followup.action))"
        >
          {{ followup.label || followup.action }}
        </button>
        <a
          v-if="link && link.href === '/'"
          class="ast-btn ast-btn--ghost"
          href="/"
          target="_blank"
          rel="noopener"
        >
          {{ link.label }}
        </a>
        <RouterLink v-else-if="link" class="ast-btn ast-btn--ghost" :to="link.href">
          {{ link.label }}
        </RouterLink>
        <span class="ast-spacer"></span>
        <button
          v-if="hasUndo(proposal)"
          type="button"
          class="ast-btn ast-btn--ghost"
          :disabled="busy"
          @click="act(() => emit('undo', proposal))"
        >
          {{ assistantStrings.undo }}
        </button>
      </div>
    </template>

    <!-- Failed -->
    <template v-else-if="proposal.state === 'failed'">
      <p class="ast-msg__meta ast-msg__meta--danger" role="alert">
        {{ proposal.errorMessage || proposal.errorCode || assistantStrings.failedReasonFallback }}
      </p>
      <div class="ast-proposal__actions">
        <span class="ast-spacer"></span>
        <button type="button" class="ast-btn ast-btn--ghost" :disabled="busy" @click="act(() => emit('dismiss', proposal))">
          {{ assistantStrings.dismiss }}
        </button>
        <button type="button" class="ast-btn ast-btn--primary" :disabled="busy" @click="act(() => emit('retry', proposal))">
          {{ assistantStrings.retry }}
        </button>
      </div>
    </template>
  </section>
</template>
