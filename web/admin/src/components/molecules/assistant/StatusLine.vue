<script setup lang="ts">
defineProps<{ text: string }>()
</script>

<template>
  <p v-if="text" class="ast-status-line" aria-hidden="true">{{ text }}</p>
  <span class="ast-visually-hidden" role="status" aria-live="polite">{{ text }}</span>
</template>
