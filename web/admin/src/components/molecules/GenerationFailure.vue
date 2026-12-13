<script setup lang="ts">
import { computed } from 'vue'
import type { GenerationJobError } from '@/types/generationJob'

interface Props {
  error: GenerationJobError
  title?: string
}

const props = withDefaults(defineProps<Props>(), {
  title: 'Generation failed',
})
const emit = defineEmits<{ retry: [] }>()

interface Finding {
  rule?: string
  severity?: string
  message?: string
}

const findings = computed<Finding[]>(() => {
  const details = props.error.details as { findings?: unknown } | undefined
  if (!Array.isArray(details?.findings)) return []
  return details.findings.filter((f): f is Finding => typeof f === 'object' && f !== null)
})
</script>

<template>
  <div class="generation-failure" role="alert">
    <p class="generation-failure__title">{{ title }}</p>
    <p class="generation-failure__message">{{ error.message }}</p>
    <ul v-if="findings.length > 0" class="generation-failure__findings">
      <li v-for="(finding, index) in findings" :key="index">
        <strong>{{ finding.severity }}</strong>
        <span v-if="finding.rule"> · {{ finding.rule }}</span>
        <span>: {{ finding.message }}</span>
      </li>
    </ul>
    <button type="button" class="generation-failure__retry" @click="emit('retry')">
      Try again
    </button>
  </div>
</template>

<style scoped>
.generation-failure {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 1rem;
  border: 1px solid var(--color-warning-border, #f59e0b);
  border-radius: 0.5rem;
  background: var(--color-warning-bg, #fffbeb);
}
.generation-failure__title {
  margin: 0;
  font-weight: 700;
}
.generation-failure__message {
  margin: 0;
}
.generation-failure__findings {
  margin: 0;
  padding-left: 1.25rem;
}
.generation-failure__retry {
  align-self: flex-start;
  padding: 0.4rem 0.9rem;
  border-radius: 0.375rem;
  border: 1px solid var(--color-border);
  background: var(--color-background);
  cursor: pointer;
  font-weight: 600;
}
</style>
