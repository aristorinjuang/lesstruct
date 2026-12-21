<script setup lang="ts">
import { computed, ref } from 'vue'
import type { TraceEntry } from '@/types/assistant'
import { assistantStrings } from '@/utils/assistantStrings'

const props = defineProps<{ trace: TraceEntry[] }>()

const open = ref(false)
const toolCount = computed(() => props.trace.filter((t) => t.kind === 'tool').length)
const summary = computed(() =>
  toolCount.value > 0
    ? `${assistantStrings.traceLookedAt} ${toolCount.value} ${toolCount.value === 1 ? assistantStrings.traceThing : assistantStrings.traceThings}`
    : assistantStrings.traceShowedWork,
)

function entryTime(entry: TraceEntry): string {
  if (!entry.at) return ''
  const date = new Date(entry.at)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleTimeString()
}

function entryDuration(entry: TraceEntry): string {
  if (typeof entry.durationMs !== 'number' || entry.durationMs < 0) return ''
  if (entry.durationMs < 1000) return `${Math.round(entry.durationMs)}ms`
  return `${(entry.durationMs / 1000).toFixed(1)}s`
}

function entryOutcome(entry: TraceEntry): string {
  if (entry.status === 'ok') return assistantStrings.traceOk
  if (entry.status === 'failed') return assistantStrings.traceFailed
  return ''
}
</script>

<template>
  <div v-if="trace.length" class="ast-trace">
    <button
      type="button"
      class="ast-trace__toggle"
      :aria-expanded="open"
      @click="open = !open"
    >
      <span aria-hidden="true">{{ open ? '▾' : '▸' }}</span>{{ summary }}
    </button>
    <ul v-if="open" class="ast-trace__list">
      <li v-for="(entry, i) in trace" :key="i">
        <span v-if="entry.tool">{{ assistantStrings.toolLabel(entry.tool) }}</span>
        <span v-else>{{ entry.text }}</span>
        <span v-if="entry.tool && entry.text !== assistantStrings.calledTool(entry.tool)"> — {{ entry.text }}</span>
        <span v-if="entryDuration(entry)"> · {{ entryDuration(entry) }}</span>
        <span v-if="entryOutcome(entry)"> · {{ entryOutcome(entry) }}</span>
        <span v-else-if="entryTime(entry)"> · {{ entryTime(entry) }}</span>
      </li>
    </ul>
  </div>
</template>
