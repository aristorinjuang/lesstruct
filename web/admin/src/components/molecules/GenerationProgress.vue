<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import GenerationStepper from '@/components/molecules/GenerationStepper.vue'
import type { GenerationJob, GenerationQueue } from '@/types/generationJob'

interface Props {
  job: GenerationJob | null
  queue?: GenerationQueue | null
  queued?: boolean
  reconnecting?: boolean
  lost?: boolean
  kind?: 'generator' | 'build'
}

const props = withDefaults(defineProps<Props>(), {
  queue: null,
  queued: false,
  reconnecting: false,
  lost: false,
  kind: 'generator',
})

const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => {
  timer = setInterval(() => {
    now.value = Date.now()
  }, 1000)
})

onUnmounted(() => {
  if (timer !== null) clearInterval(timer)
})

function formatElapsed(ms: number): string {
  const totalSeconds = Math.max(0, Math.floor(ms / 1000))
  if (totalSeconds < 60) return `${totalSeconds} s`
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  if (minutes < 60) return `${minutes} m ${seconds} s`
  const hours = Math.floor(minutes / 60)
  return `${hours} h ${minutes % 60} m`
}

const elapsed = computed(() => {
  if (!props.job?.createdAt) return ''
  const created = Date.parse(props.job.createdAt)
  if (Number.isNaN(created)) return ''
  return formatElapsed(now.value - created)
})

const stageHeadline = computed(() => {
  switch (props.job?.stage) {
    case 'drafting':
      return 'Generating'
    case 'validating':
      return 'Validating'
    case 'repairing':
      return `Repairing, attempt ${props.job.attempt} of 2`
    case 'installing':
      return 'Installing'
    case 'compiling':
      return 'Compiling'
    default:
      return props.kind === 'build' ? 'Building' : 'Generating'
  }
})

const headline = computed(() => {
  if (props.lost) return 'Generation lost'
  if (props.reconnecting) return 'Reconnecting…'
  if (props.queued || props.job?.state === 'queued') {
    if (props.queue) {
      return `Queued — waiting for a free slot. ${props.queue.running} running, ${props.queue.waiting} waiting.`
    }
    return 'Queued — waiting for a free slot.'
  }
  const label = stageHeadline.value
  return elapsed.value ? `${label}… ${elapsed.value}` : `${label}…`
})
</script>

<template>
  <div class="generation-progress" role="status" aria-live="polite">
    <p v-if="lost" class="generation-progress__headline">
      The server restarted, so this generation's result is gone. Generate again.
    </p>
    <template v-else>
      <p class="generation-progress__headline">{{ headline }}</p>
      <GenerationStepper
        v-if="job"
        :kind="kind"
        :stage="job.stage"
        :attempt="job.attempt"
        :state="job.state"
      />
      <div v-if="job?.state !== 'queued'" class="generation-progress__bar" aria-hidden="true">
        <div class="generation-progress__bar-fill" />
      </div>
      <p class="generation-progress__note">
        You can leave this page. The generation keeps running, and the result will be waiting here.
      </p>
    </template>
  </div>
</template>

<style scoped>
.generation-progress {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  padding: 1rem;
  border: 1px solid var(--color-border);
  border-radius: 0.5rem;
  background: var(--color-background);
}
.generation-progress__headline {
  margin: 0;
  font-weight: 600;
}
.generation-progress__bar {
  height: 6px;
  background: var(--brand-light-2, #e5e7eb);
  border-radius: 3px;
  overflow: hidden;
}
.generation-progress__bar-fill {
  height: 100%;
  width: 40%;
  background: var(--brand-primary, #2563eb);
  border-radius: 3px;
  animation: generation-progress-slide 1.4s ease-in-out infinite;
}
@keyframes generation-progress-slide {
  0% {
    transform: translateX(-110%);
  }
  100% {
    transform: translateX(280%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .generation-progress__bar-fill {
    animation: none;
    transform: none;
    width: 100%;
  }
}
.generation-progress__note {
  margin: 0;
  color: var(--color-text-muted, #6b7280);
  font-size: 0.875rem;
}
</style>
