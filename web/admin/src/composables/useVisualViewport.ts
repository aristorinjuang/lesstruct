import { onMounted, onUnmounted, ref } from 'vue'

/**
 * The space the on-screen keyboard takes, in pixels: how much the
 * visual viewport is shorter than the layout viewport. Composers at
 * the bottom of a sheet or panel pad by this so the keyboard never
 * covers the field.
 */
export function useVisualViewport() {
  const keyboardInset = ref(0)

  function update() {
    if (typeof window === 'undefined') return
    const viewport = window.visualViewport
    if (!viewport) {
      keyboardInset.value = 0
      return
    }
    // Pinch-zoom shrinks the visual viewport too, but no keyboard is
    // up: padding by the difference would bury the composer.
    if (viewport.scale > 1) {
      keyboardInset.value = 0
      return
    }
    keyboardInset.value = Math.max(0, window.innerHeight - viewport.height)
  }

  onMounted(() => {
    update()
    window.visualViewport?.addEventListener('resize', update)
    window.visualViewport?.addEventListener('scroll', update)
  })

  onUnmounted(() => {
    window.visualViewport?.removeEventListener('resize', update)
    window.visualViewport?.removeEventListener('scroll', update)
  })

  return { keyboardInset }
}
