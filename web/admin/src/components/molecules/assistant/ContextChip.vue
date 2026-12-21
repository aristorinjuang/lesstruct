<script setup lang="ts">
import { computed } from 'vue'
import { assistantStrings } from '@/utils/assistantStrings'

const props = withDefaults(
  defineProps<{ label: string; kind?: 'comment' | 'page'; removable?: boolean }>(),
  { kind: 'page', removable: false },
)

const emit = defineEmits<{ remove: [] }>()

const removeLabel = computed(() =>
  props.kind === 'comment'
    ? assistantStrings.removeCommentContext
    : assistantStrings.removePageContext,
)
</script>

<template>
  <span v-if="label" class="ast-context-chip">
    {{ label }}
    <button
      v-if="removable"
      type="button"
      class="ast-context-chip__remove"
      :aria-label="removeLabel"
      @click="emit('remove')"
    >
      ×
    </button>
  </span>
</template>
