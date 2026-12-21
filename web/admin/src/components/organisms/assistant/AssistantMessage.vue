<script setup lang="ts">
import { computed } from 'vue'
import type { Message } from '@/types/assistant'
import { formatAssistantText } from '@/utils/assistant'
import { formatRelativeTime } from '@/utils/date'
import { assistantStrings } from '@/utils/assistantStrings'
import AssistantAvatar from '@/components/molecules/assistant/AssistantAvatar.vue'
import StatusLine from '@/components/molecules/assistant/StatusLine.vue'
import ToolTrace from '@/components/molecules/assistant/ToolTrace.vue'
import ContextChip from '@/components/molecules/assistant/ContextChip.vue'

const props = defineProps<{ message: Message }>()

const emit = defineEmits<{ retry: [message: Message] }>()

const isOwner = computed(() => props.message.role === 'owner')
const isRunningAssistant = computed(
  () =>
    !isOwner.value &&
    (props.message.state === 'running' || props.message.state === 'pending'),
)
const blocks = computed(() => formatAssistantText(props.message.text))
const statusText = computed(() => {
  if (!isRunningAssistant.value) return ''
  const last = (props.message.trace ?? [])[(props.message.trace ?? []).length - 1]
  if (!last) return assistantStrings.thinking
  if (last.kind === 'tool') return assistantStrings.reading
  return last.text || assistantStrings.thinking
})
const relativeTime = computed(() =>
  props.message.createdAt ? formatRelativeTime(props.message.createdAt) : '',
)
</script>

<template>
  <div v-if="isOwner" class="ast-msg ast-msg--owner">
    <ContextChip :label="message.pageContext ?? ''" />
    <div class="ast-bubble">{{ message.text }}</div>
    <p v-if="message.sending" class="ast-msg__meta">{{ assistantStrings.sending }}</p>
    <p v-else-if="message.queued" class="ast-msg__meta">{{ assistantStrings.queuedSend }}</p>
    <p v-else-if="message.sendFailed" class="ast-msg__meta ast-msg__meta--danger">
      {{ assistantStrings.notSent }}
      <button type="button" class="ast-msg__retry" @click="emit('retry', message)">
        {{ assistantStrings.retry }}
      </button>
    </p>
  </div>

  <article v-else class="ast-msg ast-msg--assistant" :aria-label="assistantStrings.assistantMessageLabel">
    <div class="ast-msg__header">
      <AssistantAvatar />
      <span class="ast-msg__name">{{ assistantStrings.assistantName }}</span>
      <time v-if="relativeTime" class="ast-msg__time" :datetime="message.createdAt">
        {{ relativeTime }}
      </time>
    </div>

    <StatusLine :text="statusText" />

    <div v-if="message.state === 'failed'" class="ast-msg--failed" role="alert">
      <span>{{ message.errorMessage || assistantStrings.failedReasonFallback }}</span>
      <div>
        <button type="button" class="ast-btn ast-btn--ghost" @click="emit('retry', message)">
          {{ assistantStrings.tryAgain }}
        </button>
      </div>
    </div>

    <div v-else-if="message.state === 'stopped'" class="ast-msg--stopped">
      <div v-if="blocks.length" class="ast-msg__text">
        <template v-for="(block, i) in blocks" :key="i">
          <p v-if="block.type === 'paragraph'">{{ block.text }}</p>
          <ul v-else-if="block.type === 'bullets'">
            <li v-for="(item, j) in block.items" :key="j">{{ item }}</li>
          </ul>
          <pre v-else class="ast-msg__code">{{ block.text }}</pre>
        </template>
      </div>
      <span>{{ assistantStrings.stopped }}</span>
      <button type="button" class="ast-btn ast-btn--ghost" @click="emit('retry', message)">
        {{ assistantStrings.continue }}
      </button>
    </div>

    <div v-else class="ast-msg__text">
      <template v-for="(block, i) in blocks" :key="i">
        <p v-if="block.type === 'paragraph'">{{ block.text }}</p>
        <ul v-else-if="block.type === 'bullets'">
          <li v-for="(item, j) in block.items" :key="j">{{ item }}</li>
        </ul>
        <pre v-else class="ast-msg__code">{{ block.text }}</pre>
      </template>
      <span v-if="isRunningAssistant" class="ast-caret" aria-hidden="true"></span>
    </div>

    <ToolTrace :trace="message.trace ?? []" />
  </article>
</template>
