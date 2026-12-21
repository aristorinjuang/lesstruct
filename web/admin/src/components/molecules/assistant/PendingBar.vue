<script setup lang="ts">
import { assistantStrings } from '@/utils/assistantStrings'

defineProps<{ count: number }>()

const emit = defineEmits<{ jump: [] }>()
</script>

<template>
  <button v-if="count > 0" type="button" class="ast-pending-bar" @click="emit('jump')">
    <span aria-hidden="true">✦</span>
    <span>
      {{ count }}
      {{ count === 1 ? assistantStrings.waitingBar : assistantStrings.waitingBarMany }}
    </span>
  </button>
</template>
