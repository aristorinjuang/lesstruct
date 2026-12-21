<script setup lang="ts">
import { computed } from 'vue'
import { assistantStrings } from '@/utils/assistantStrings'

const props = defineProps<{ step: number; elapsed?: string }>()

const steps = computed(() => [
  assistantStrings.queued,
  assistantStrings.working,
  assistantStrings.validating,
  assistantStrings.done,
])

function stepClass(i: number): string {
  if (i < props.step) return 'ast-progress__step--done'
  if (i === props.step) return 'ast-progress__step--active'
  return ''
}
</script>

<template>
  <div>
    <ol class="ast-progress" :aria-label="assistantStrings.progress">
      <li
        v-for="(label, i) in steps"
        :key="label"
        class="ast-progress__step"
        :class="stepClass(i)"
        :aria-current="i === step ? 'step' : undefined"
      >
        {{ label }}
      </li>
    </ol>
    <div v-if="step < 3" class="ast-progress-bar" aria-hidden="true">
      <div class="ast-progress-bar__fill"></div>
    </div>
    <p v-if="elapsed" class="ast-msg__meta">{{ elapsed }}</p>
  </div>
</template>
