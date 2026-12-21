<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import type { SiteBrief } from '@/types/assistant'
import { assistantStrings } from '@/utils/assistantStrings'

const props = defineProps<{ brief: SiteBrief; exists: boolean }>()

const emit = defineEmits<{
  save: [brief: SiteBrief, done: (ok: boolean) => void]
  clear: []
}>()

const FIELDS: { key: keyof SiteBrief; label: string }[] = [
  { key: 'business', label: assistantStrings.briefBusiness },
  { key: 'audience', label: assistantStrings.briefAudience },
  { key: 'tone', label: assistantStrings.briefTone },
  { key: 'look', label: assistantStrings.briefLook },
  { key: 'mustHave', label: assistantStrings.briefMustHave },
  { key: 'avoid', label: assistantStrings.briefAvoid },
]

const editing = ref(false)
const form = ref<SiteBrief>({})
const confirmingClear = ref(false)

const knownFields = computed(() =>
  FIELDS.filter((f) => (props.brief[f.key] ?? '').trim() !== ''),
)

function startEdit() {
  form.value = { ...props.brief }
  editing.value = true
}

const CLEAR_IGNORE_MS = 600
const CLEAR_CONFIRM_WINDOW_MS = 4000
let clearArmedAt = 0
let clearTimer: ReturnType<typeof setTimeout> | null = null

function disarmClear() {
  confirmingClear.value = false
  if (clearTimer !== null) {
    clearTimeout(clearTimer)
    clearTimer = null
  }
}

onUnmounted(disarmClear)

// Clearing wipes the brief in one tap otherwise; the first tap arms
// the button and only a second tap clears (like archive). A second
// tap inside CLEAR_IGNORE_MS is the same stray tap that armed it, so
// it is ignored; the arm also lapses after CLEAR_CONFIRM_WINDOW_MS.
function handleClear() {
  if (confirmingClear.value) {
    if (Date.now() - clearArmedAt < CLEAR_IGNORE_MS) return
    disarmClear()
    emit('clear')
    return
  }
  confirmingClear.value = true
  clearArmedAt = Date.now()
  clearTimer = setTimeout(disarmClear, CLEAR_CONFIRM_WINDOW_MS)
}

function save() {
  // The parent reports the outcome through the callback; keep the form
  // (and its edit) open until the request lands, so a failure cannot
  // drop the edit.
  emit('save', { ...form.value }, (ok) => {
    if (ok) editing.value = false
  })
}
</script>

<template>
  <section v-if="exists" class="ast-brief" :aria-label="assistantStrings.siteBrief">
    <div class="ast-brief__title">
      <span>{{ assistantStrings.siteBrief }}</span>
      <span>
        <button type="button" class="ast-btn ast-btn--ghost" @click="startEdit">
          {{ assistantStrings.edit }}
        </button>
        <button
          type="button"
          class="ast-btn ast-btn--ghost"
          :aria-label="confirmingClear ? assistantStrings.clearConfirm : assistantStrings.clear"
          @click="handleClear"
        >
          {{ confirmingClear ? assistantStrings.clearConfirm : assistantStrings.clear }}
        </button>
      </span>
    </div>

    <div v-if="editing" class="ast-brief__edit">
      <label v-for="field in FIELDS" :key="field.key">
        {{ field.label }}
        <input v-model="form[field.key]" type="text" />
      </label>
      <div class="ast-proposal__actions">
        <span class="ast-spacer"></span>
        <button type="button" class="ast-btn ast-btn--ghost" @click="editing = false">
          {{ assistantStrings.cancel }}
        </button>
        <button type="button" class="ast-btn ast-btn--primary" @click="save">
          {{ assistantStrings.save }}
        </button>
      </div>
    </div>

    <template v-else>
      <dl v-if="knownFields.length" class="ast-brief__fields">
        <template v-for="field in knownFields" :key="field.key">
          <dt>{{ field.label }}</dt>
          <dd>{{ brief[field.key] }}</dd>
        </template>
      </dl>
      <p v-else class="ast-msg__meta">{{ assistantStrings.briefEmpty }}</p>
    </template>
  </section>
</template>
