import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import AssistantMessage from './AssistantMessage.vue'
import type { Message } from '@/types/assistant'

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 5,
    conversationId: 1,
    role: 'assistant',
    text: 'Partial answer kept so far',
    state: 'stopped',
    promptTokens: 0,
    completionTokens: 0,
    createdAt: '2026-12-19T00:00:00Z',
    ...overrides,
  }
}

describe('AssistantMessage', () => {
  it('a stopped reply still shows its kept text', () => {
    const wrapper = mount(AssistantMessage, { props: { message: makeMessage() } })
    expect(wrapper.text()).toContain('Partial answer kept so far')
    expect(wrapper.text()).toContain('Stopped')
    expect(wrapper.text()).toContain('Continue')
    expect(wrapper.text()).not.toContain('Try again')
  })

  it('a running reply follows the last trace entry in its status line', () => {
    const thinking = mount(AssistantMessage, {
      props: { message: makeMessage({ state: 'running', trace: [] }) },
    })
    expect(thinking.text()).toContain('Thinking')

    const status = mount(AssistantMessage, {
      props: {
        message: makeMessage({
          state: 'running',
          trace: [{ kind: 'status', text: 'Reading your themes…' }],
        }),
      },
    })
    expect(status.text()).toContain('Reading your themes…')

    const tool = mount(AssistantMessage, {
      props: {
        message: makeMessage({
          state: 'running',
          trace: [
            { kind: 'status', text: 'Let me check.' },
            { kind: 'tool', tool: 'site.summary', text: 'Called site.summary' },
          ],
        }),
      },
    })
    expect(tool.text()).toContain('Reading your site…')

    const live = tool.find('[aria-live="polite"]')
    expect(live.exists()).toBe(true)
    expect(live.classes()).toContain('ast-visually-hidden')
    expect(live.text()).toContain('Reading your site…')
  })

  it('a queued owner message says queued, not failed', () => {
    const wrapper = mount(AssistantMessage, {
      props: {
        message: makeMessage({
          role: 'owner',
          text: 'Sent while offline',
          state: 'pending',
          queued: true,
        }),
      },
    })
    expect(wrapper.text()).toContain('Queued — will send when possible.')
    expect(wrapper.text()).not.toContain('Not sent.')
  })
})
