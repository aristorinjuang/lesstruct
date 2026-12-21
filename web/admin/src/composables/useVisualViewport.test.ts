import { describe, it, expect, afterEach, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { useVisualViewport } from './useVisualViewport'

function stubViewport(height: number, scale: number) {
  Object.defineProperty(window, 'visualViewport', {
    configurable: true,
    value: {
      height,
      scale,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    },
  })
  Object.defineProperty(window, 'innerHeight', { configurable: true, writable: true, value: 800 })
}

function mountInset() {
  const wrapper = mount(
    defineComponent({
      setup() {
        const { keyboardInset } = useVisualViewport()
        return () => h('div', String(keyboardInset.value))
      },
    }),
  )
  return wrapper
}

describe('useVisualViewport', () => {
  afterEach(() => {
    Object.defineProperty(window, 'visualViewport', { configurable: true, value: undefined })
  })

  it('reports the keyboard inset at scale 1', async () => {
    stubViewport(500, 1)
    const wrapper = mountInset()
    await nextTick()
    expect(wrapper.text()).toBe('300')
    wrapper.unmount()
  })

  it('ignores the inset while pinch-zoomed', async () => {
    stubViewport(500, 2)
    const wrapper = mountInset()
    await nextTick()
    expect(wrapper.text()).toBe('0')
    wrapper.unmount()
  })
})
