<script setup lang="ts">
import { computed } from 'vue'
import { isRecord } from '@/utils/assistant'
import { assistantStrings } from '@/utils/assistantStrings'

const props = defineProps<{ fields?: unknown }>()

interface FieldRow {
  key: string
  type: string
  required: string
}

const rows = computed<FieldRow[]>(() => {
  if (!Array.isArray(props.fields)) return []
  const out: FieldRow[] = []
  for (const field of props.fields) {
    if (typeof field === 'string') {
      out.push({ key: field, type: '', required: '' })
    } else if (isRecord(field)) {
      const key = String(field.key ?? field.name ?? field.slug ?? '')
      if (!key) continue
      out.push({
        key,
        type: String(field.type ?? ''),
        required:
          field.required === true
            ? assistantStrings.yes
            : field.required === false
              ? assistantStrings.no
              : '',
      })
    }
  }
  return out
})
</script>

<template>
  <table v-if="rows.length" class="ast-field-table">
    <thead>
      <tr>
        <th scope="col">{{ assistantStrings.fieldColumn }}</th>
        <th scope="col">{{ assistantStrings.typeColumn }}</th>
        <th scope="col">{{ assistantStrings.requiredColumn }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in rows" :key="row.key">
        <td><code>{{ row.key }}</code></td>
        <td>{{ row.type }}</td>
        <td>{{ row.required }}</td>
      </tr>
    </tbody>
  </table>
</template>
