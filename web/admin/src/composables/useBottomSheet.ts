import { ref } from 'vue'

/** Dragging the sheet handle down past this many pixels closes it. */
export const SHEET_CLOSE_THRESHOLD_PX = 80

/**
 * Bottom-sheet drag handling for phones: track the finger on the
 * handle, offset the sheet while dragging, and close when the drag
 * passes the threshold.
 */
export function useBottomSheet(onClose: () => void) {
  const offset = ref(0)
  let startY: number | null = null

  function onTouchStart(event: TouchEvent) {
    startY = event.touches[0]?.clientY ?? null
  }

  function onTouchMove(event: TouchEvent) {
    if (startY === null) return
    const y = event.touches[0]?.clientY ?? startY
    offset.value = Math.max(0, y - startY)
  }

  function onTouchEnd() {
    if (startY !== null && offset.value > SHEET_CLOSE_THRESHOLD_PX) {
      offset.value = 0
      startY = null
      onClose()
      return
    }
    offset.value = 0
    startY = null
  }

  return { offset, onTouchStart, onTouchMove, onTouchEnd }
}
