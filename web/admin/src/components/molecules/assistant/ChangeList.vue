<script setup lang="ts">
import { computed } from 'vue'
import { normalizeChanges } from '@/utils/assistant'

const props = defineProps<{ changes?: unknown }>()

const rows = computed(() => normalizeChanges(props.changes))

function rowClass(symbol: string): string {
  if (symbol === '+') return 'ast-change-row--plus'
  if (symbol === '−') return 'ast-change-row--minus'
  return 'ast-change-row--change'
}
</script>

<template>
  <ul v-if="rows.length" class="ast-change-list">
    <li v-for="(row, i) in rows" :key="i" class="ast-change-row" :class="rowClass(row.symbol)">
      <span class="ast-change-row__symbol" aria-hidden="true">{{ row.symbol }}</span>
      <span>{{ row.label }}</span>
    </li>
  </ul>
</template>
