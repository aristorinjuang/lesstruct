<script setup lang="ts">
import { computed, ref } from 'vue'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useVisualViewport } from '@/composables/useVisualViewport'
import { assistantStrings } from '@/utils/assistantStrings'
import ContextChip from '@/components/molecules/assistant/ContextChip.vue'

const props = withDefaults(
  defineProps<{
    draft: string
    enabled: boolean
    running: boolean
    sending?: boolean
    suggestions?: string[]
    contextLabel?: string | null
    contextKind?: 'comment' | 'page'
    editMode?: boolean
    maxChars?: number
  }>(),
  {
    sending: false,
    suggestions: () => [],
    contextLabel: null,
    contextKind: 'page',
    editMode: false,
    maxChars: 8000,
  },
)

const emit = defineEmits<{
  'update:draft': [text: string]
  send: []
  stop: []
  pick: [text: string]
  'remove-context': []
  'cancel-edit': []
}>()

const { isMobile } = useBreakpoint()
const { keyboardInset } = useVisualViewport()
const textarea = ref<HTMLTextAreaElement | null>(null)

const overLimit = computed(() => props.draft.length > props.maxChars)
const canSend = computed(
  () => props.draft.trim().length > 0 && !overLimit.value && !props.sending,
)
const showCount = computed(() => props.draft.length > props.maxChars - 500)
const rows = computed(() => Math.min(6, Math.max(1, props.draft.split('\n').length)))
const bottomPadding = computed(() => `${keyboardInset.value}px`)

function onInput(event: Event) {
  emit('update:draft', (event.target as HTMLTextAreaElement).value)
}

function onKeydown(event: KeyboardEvent) {
  // Enter that confirms an IME composition must not send the message.
  if (event.isComposing) return
  if (event.key !== 'Enter' || event.shiftKey) return
  // Wide screens send on Enter; phones keep Enter for a new line and
  // send with the button.
  if (isMobile.value) return
  // While a turn runs the button is Stop: Enter must not send into a
  // busy turn (the server would only refuse it), so leave the newline.
  // The same holds while a send is still in flight: a second send
  // would only land as a refused duplicate.
  if (props.running || props.sending) return
  event.preventDefault()
  if (canSend.value && props.enabled) emit('send')
}

function focus() {
  textarea.value?.focus()
}

defineExpose({ focus })
</script>

<template>
  <div class="ast-composer" :style="{ paddingBottom: `calc(10px + env(safe-area-inset-bottom) + ${bottomPadding})` }">
    <p v-if="!enabled" class="ast-composer__off">{{ assistantStrings.assistantOff }}</p>

    <template v-else>
      <div v-if="editMode" class="ast-composer__edit-mode">
        <span>{{ assistantStrings.editRequestPrompt }}</span>
        <button type="button" class="ast-btn ast-btn--ghost" @click="emit('cancel-edit')">
          {{ assistantStrings.cancel }}
        </button>
      </div>

      <ContextChip
        v-if="contextLabel && !editMode"
        :label="contextLabel"
        :kind="contextKind"
        removable
        @remove="emit('remove-context')"
      />

      <div v-if="suggestions.length && !running" class="ast-composer__suggestions">
        <button
          v-for="suggestion in suggestions"
          :key="suggestion"
          type="button"
          class="ast-suggestion"
          @click="emit('pick', suggestion)"
        >
          {{ suggestion }}
        </button>
      </div>

      <div class="ast-composer__row">
        <textarea
          ref="textarea"
          class="ast-composer__field"
          :value="draft"
          :rows="rows"
          :placeholder="assistantStrings.composerPlaceholder"
          :aria-label="assistantStrings.messageAssistantLabel"
          @input="onInput"
          @keydown="onKeydown"
        ></textarea>
        <button
          v-if="running"
          type="button"
          class="ast-send-btn ast-send-btn--stop"
          :aria-label="assistantStrings.stop"
          @click="emit('stop')"
        >
          <span aria-hidden="true">■</span>
        </button>
        <button
          v-else
          type="button"
          class="ast-send-btn"
          :aria-label="assistantStrings.send"
          :disabled="!canSend"
          @click="emit('send')"
        >
          <span aria-hidden="true">↑</span>
        </button>
      </div>

      <p v-if="showCount" class="ast-composer__count" :class="{ 'ast-composer__count--over': overLimit }">
        {{ draft.length }} / {{ maxChars }}
      </p>
    </template>
  </div>
</template>
