<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useGenerationJobsStore } from '@/stores/ui/generationJobs'
import type { GenerationJobKey } from '@/types/generationJob'

const router = useRouter()
const jobs = useGenerationJobsStore()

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

const META: Record<GenerationJobKey, { label: string; path: string }> = {
  modgen: { label: 'module', path: '/module-generator' },
  themegen: { label: 'theme', path: '/theme-generator' },
  plugingen: { label: 'plugin', path: '/plugin-generator' },
  'plugin-build': { label: 'plugin build', path: '/plugin-generator' },
}

const FALLBACK_META = { label: 'generation', path: '/dashboard' }

function metaFor(key: GenerationJobKey): { label: string; path: string } {
  return META[key] ?? FALLBACK_META
}

function formatElapsed(ms: number): string {
  const totalSeconds = Math.max(0, Math.floor(ms / 1000))
  if (totalSeconds < 60) return `${totalSeconds} s`
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  if (minutes < 60) return `${minutes} m ${seconds} s`
  const hours = Math.floor(minutes / 60)
  return `${hours} h ${minutes % 60} m`
}

const oldestActive = computed(() => {
  const records = jobs.activeRecords
  if (records.length === 0) return null
  const createdAt = (r: (typeof records)[number]) => {
    const parsed = r.job?.createdAt ? Date.parse(r.job.createdAt) : NaN
    return Number.isNaN(parsed) ? Number.POSITIVE_INFINITY : parsed
  }
  return [...records].sort(
    (a, b) => createdAt(a) - createdAt(b) || a.jobId.localeCompare(b.jobId),
  )[0]
})

const activeText = computed(() => {
  const records = jobs.activeRecords
  if (records.length === 0) return ''
  if (records.length > 1) return `${records.length} jobs running…`
  const record = records[0]
  if (!record) return ''
  const created = record.job?.createdAt ? Date.parse(record.job.createdAt) : NaN
  const elapsed = Number.isNaN(created) ? '' : ` ${formatElapsed(now.value - created)}`
  return `Generating ${metaFor(record.key).label}…${elapsed}`
})

const notice = computed(() => {
  const recent = jobs.recent
  if (!recent) return null
  if (now.value - recent.at > 8000) return null
  const meta = metaFor(recent.key)
  const capitalized = meta.label.charAt(0).toUpperCase() + meta.label.slice(1)
  if (recent.job.state === 'succeeded') {
    const name = recent.resultName ? ` ${recent.resultName}` : ''
    return {
      text: `${capitalized}${name} is ready — View`,
      path: meta.path,
    }
  }
  return {
    text: `${capitalized} generation failed — View details`,
    path: meta.path,
  }
})

function openActive() {
  if (oldestActive.value) {
    void router.push(metaFor(oldestActive.value.key).path)
  }
}

function openNotice() {
  if (notice.value) {
    void router.push(notice.value.path)
  }
}
</script>

<template>
  <button
    v-if="jobs.isActive"
    type="button"
    class="generation-indicator generation-indicator--active"
    :aria-label="activeText"
    @click="openActive"
  >
    {{ activeText }}
  </button>
  <button
    v-else-if="notice"
    type="button"
    class="generation-indicator generation-indicator--notice"
    :aria-label="notice.text"
    @click="openNotice"
  >
    {{ notice.text }}
  </button>
</template>

<style scoped>
.generation-indicator {
  border: 1px solid var(--color-border);
  background: var(--color-background);
  color: var(--color-text);
  border-radius: 999px;
  padding: 0.3rem 0.75rem;
  font-size: 0.8rem;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.generation-indicator--notice {
  background: var(--color-warning-bg, #fffbeb);
}
@media (max-width: 767px) {
  .generation-indicator {
    max-width: 120px;
  }
}
</style>
