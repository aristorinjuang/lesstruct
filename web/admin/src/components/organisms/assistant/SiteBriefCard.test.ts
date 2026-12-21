import { describe, it, expect, vi, afterEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import SiteBriefCard from './SiteBriefCard.vue'
import type { SiteBrief } from '@/types/assistant'

function mountCard(
  onSave: (brief: SiteBrief, done: (ok: boolean) => void) => void,
  brief: SiteBrief = { business: 'Candles' },
  onClear?: () => void,
) {
  const Harness = defineComponent({
    setup() {
      return () =>
        h(SiteBriefCard, {
          brief,
          exists: true,
          onSave,
          onClear,
        })
    },
  })
  return mount(Harness)
}

async function openAndSave(wrapper: ReturnType<typeof mountCard>) {
  const edit = wrapper.findAll('button').find((b) => b.text().trim() === 'Edit')
  await edit!.trigger('click')
  await wrapper.find('input').setValue('Soap')
  const save = wrapper.findAll('button').find((b) => b.text().trim() === 'Save')
  await save!.trigger('click')
  await flushPromises()
}

describe('SiteBriefCard', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it('ignores an immediate second tap, then clears on a deliberate second tap', async () => {
    vi.useFakeTimers()
    const onClear = vi.fn()
    const wrapper = mountCard((_brief, done) => done(true), { business: 'Candles' }, onClear)
    const clear = wrapper.findAll('button').find((b) => b.text().trim() === 'Clear')
    await clear!.trigger('click')
    const confirm = wrapper.findAll('button').find((b) => b.text().trim() === 'Confirm clear')
    await confirm!.trigger('click')
    expect(onClear).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Confirm clear')
    await vi.advanceTimersByTimeAsync(601)
    await confirm!.trigger('click')
    expect(onClear).toHaveBeenCalledTimes(1)
  })

  it('disarms the clear confirm after its window lapses', async () => {
    vi.useFakeTimers()
    const onClear = vi.fn()
    const wrapper = mountCard((_brief, done) => done(true), { business: 'Candles' }, onClear)
    const clear = wrapper.findAll('button').find((b) => b.text().trim() === 'Clear')
    await clear!.trigger('click')
    expect(wrapper.text()).toContain('Confirm clear')
    await vi.advanceTimersByTimeAsync(4001)
    expect(wrapper.text()).not.toContain('Confirm clear')
    expect(wrapper.text()).toContain('Clear')
    expect(onClear).not.toHaveBeenCalled()
  })


  it('keeps the edit form open when saving fails', async () => {
    const wrapper = mountCard((_brief, done) => done(false))
    await openAndSave(wrapper)
    expect(wrapper.find('input').exists()).toBe(true)
    expect((wrapper.find('input').element as HTMLInputElement).value).toBe('Soap')
  })

  it('closes the edit form after a successful save', async () => {
    const wrapper = mountCard((_brief, done) => done(true))
    await openAndSave(wrapper)
    expect(wrapper.find('input').exists()).toBe(false)
  })

  it('requires two taps to clear the brief', async () => {
    vi.useFakeTimers()
    const onClear = vi.fn()
    const wrapper = mountCard((_brief, done) => done(true), { business: 'Candles' }, onClear)
    const clear = wrapper.findAll('button').find((b) => b.text().trim() === 'Clear')
    expect(clear).toBeDefined()
    await clear!.trigger('click')
    expect(onClear).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Confirm clear')
    const confirm = wrapper.findAll('button').find((b) => b.text().trim() === 'Confirm clear')
    await vi.advanceTimersByTimeAsync(601)
    await confirm!.trigger('click')
    expect(onClear).toHaveBeenCalledTimes(1)
  })

  it('shows the empty note outside the definition list', () => {
    const wrapper = mountCard((_brief, done) => done(true), {})
    expect(wrapper.find('dl').exists()).toBe(false)
    expect(wrapper.text()).toContain('No details recorded yet.')
  })
})
