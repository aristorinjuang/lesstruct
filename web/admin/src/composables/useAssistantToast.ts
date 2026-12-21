import { ref } from 'vue'
import { ApiError } from '@/utils/request'
import { assistantStrings } from '@/utils/assistantStrings'

export function useAssistantToast() {
  const toastMessage = ref('')
  const toastType = ref<'success' | 'error'>('success')
  const toastVisible = ref(false)
  const toastKey = ref(0)

  function displayToast(message: string, type: 'success' | 'error' = 'error') {
    toastMessage.value = message
    toastType.value = type
    toastKey.value++
    toastVisible.value = true
  }

  function toastApiError(err: unknown, fallback: string) {
    // Only a server ApiError carries a safe message; a plain Error (the
    // 10s abort timeout, a network failure) would toast raw internals
    // like "signal is aborted without reason".
    if (err instanceof ApiError && err.code === 'proposal_not_pending') {
      displayToast(assistantStrings.proposalNotPending, 'error')
      return
    }
    displayToast(err instanceof ApiError ? err.message : fallback, 'error')
  }

  return { toastMessage, toastType, toastVisible, toastKey, displayToast, toastApiError }
}
