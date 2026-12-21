import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import AssistantComposer from './AssistantComposer.vue'

function setWidth(width: number) {
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: width })
}

function mountComposer(props: Record<string, unknown> = {}) {
  return mount(AssistantComposer, {
    props: { draft: 'hello', enabled: true, running: false, ...props },
  })
}

describe('AssistantComposer', () => {
  beforeEach(() => {
    setWidth(1200)
  })

  it('Enter sends on a wide screen, Shift+Enter does not', async () => {
    const wrapper = mountComposer()
    const field = wrapper.find('textarea')
    await field.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('send')).toHaveLength(1)
    await field.trigger('keydown', { key: 'Enter', shiftKey: true })
    expect(wrapper.emitted('send')).toHaveLength(1)
  })

  it('Enter during IME composition does not send', async () => {
    const wrapper = mountComposer()
    await wrapper.find('textarea').trigger('keydown', { key: 'Enter', isComposing: true })
    expect(wrapper.emitted('send')).toBeUndefined()
  })

  it('Enter does not send while a turn runs', async () => {
    const wrapper = mountComposer({ running: true })
    await wrapper.find('textarea').trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('send')).toBeUndefined()
  })

  it('Enter adds a line on a phone', async () => {
    setWidth(390)
    const wrapper = mountComposer()
    await wrapper.find('textarea').trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('send')).toBeUndefined()
  })

  it('shows the character count near the limit and blocks sending over it', async () => {
    const wrapper = mountComposer({ draft: 'x'.repeat(8000) })
    expect(wrapper.text()).toContain('8000 / 8000')
    const over = mountComposer({ draft: 'x'.repeat(8001) })
    expect(over.find('.ast-composer__count--over').exists()).toBe(true)
    expect(over.find('button[aria-label="Send"]').attributes('disabled')).toBeDefined()
  })

  it('turns into a stop button while a turn runs', async () => {
    const wrapper = mountComposer({ running: true })
    const stop = wrapper.find('button[aria-label="Stop"]')
    expect(stop.exists()).toBe(true)
    await stop.trigger('click')
    expect(wrapper.emitted('stop')).toHaveLength(1)
    expect(wrapper.find('button[aria-label="Send"]').exists()).toBe(false)
  })

  it('blocks sending while a send is in flight', async () => {
    const wrapper = mountComposer({ sending: true })
    expect(wrapper.find('button[aria-label="Send"]').attributes('disabled')).toBeDefined()
    await wrapper.find('textarea').trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('send')).toBeUndefined()
  })

  it('restores the draft text in the field', () => {
    const wrapper = mountComposer({ draft: 'kept draft' })
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('kept draft')
  })

  it('removing the context chip emits once', async () => {
    const wrapper = mountComposer({ contextLabel: 'From Themes' })
    expect(wrapper.text()).toContain('From Themes')
    await wrapper.find('button[aria-label="Remove page context"]').trigger('click')
    expect(wrapper.emitted('remove-context')).toHaveLength(1)
  })

  it('replaces the field with one sentence when the assistant is off', () => {
    const wrapper = mountComposer({ enabled: false })
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(wrapper.text()).toContain('not available on this site')
  })

  it('edit mode asks what should change and Cancel emits cancel-edit', async () => {
    const wrapper = mountComposer({ editMode: true, contextLabel: 'From Themes' })
    expect(wrapper.text()).toContain('What should change?')
    expect(wrapper.text()).not.toContain('From Themes')
    const cancel = wrapper.findAll('button').find((b) => b.text().trim() === 'Cancel')
    expect(cancel).toBeDefined()
    await cancel!.trigger('click')
    expect(wrapper.emitted('cancel-edit')).toHaveLength(1)
  })

  it('picking a suggestion emits its text', async () => {
    const wrapper = mountComposer({ suggestions: ['Set up my site'] })
    await wrapper.find('.ast-suggestion').trigger('click')
    expect(wrapper.emitted('pick')).toEqual([['Set up my site']])
  })
})
