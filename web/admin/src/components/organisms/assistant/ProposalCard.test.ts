import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ProposalCard from './ProposalCard.vue'
import type { Proposal } from '@/types/assistant'

function makeProposal(overrides: Partial<Proposal> = {}): Proposal {
  return {
    id: 1,
    conversationId: 1,
    messageId: 2,
    kind: 'theme.generate',
    title: 'Create theme "candle-shop"',
    summary: 'Generates a new theme from your description.',
    changes: [{ action: 'create', theme: 'candle-shop' }],
    preview: { theme: 'candle-shop' },
    risk: 'medium',
    state: 'proposed',
    confirmedBy: 1,
    createdAt: '2026-12-19T00:00:00Z',
    decidedAt: '',
    appliedAt: '',
    ...overrides,
  }
}

function mountCard(proposal: Proposal, busy = false) {
  return mount(ProposalCard, {
    props: { proposal, busy },
    global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
  })
}

function buttonByText(wrapper: ReturnType<typeof mountCard>, text: string) {
  return wrapper.findAll('button').find((b) => b.text().trim() === text)
}

describe('ProposalCard states', () => {
  it('proposed (medium risk): primary names the action and emits confirm once', async () => {
    const wrapper = mountCard(makeProposal())
    expect(wrapper.text()).toContain('Create theme "candle-shop"')
    expect(wrapper.text()).toContain('theme: candle-shop')
    expect(wrapper.text()).toContain('uses AI')
    const primary = buttonByText(wrapper, 'Create')
    expect(primary).toBeDefined()
    await primary!.trigger('click')
    expect(wrapper.emitted('confirm')).toHaveLength(1)
  })

  it('busy: action buttons are disabled and emit nothing', async () => {
    const wrapper = mountCard(
      makeProposal({
        state: 'applied',
        appliedAt: new Date().toISOString(),
        result: { theme: 'candle-shop' },
        undo: { theme: 'candle-shop', action: 'delete' },
        followups: [{ action: 'activate', label: 'Activate', theme: 'candle-shop' }],
      }),
      true,
    )
    const activate = buttonByText(wrapper, 'Activate')
    const undo = buttonByText(wrapper, 'Undo')
    expect(activate?.attributes('disabled')).toBeDefined()
    expect(undo?.attributes('disabled')).toBeDefined()
    await activate!.trigger('click')
    await undo!.trigger('click')
    expect(wrapper.emitted('followup')).toBeUndefined()
    expect(wrapper.emitted('undo')).toBeUndefined()
  })

  it('proposed theme.generate has no Preview (the theme does not exist yet)', () => {
    const wrapper = mountCard(makeProposal())
    expect(buttonByText(wrapper, 'Preview')).toBeUndefined()
  })

  it('proposed theme.activate offers a Preview', () => {
    const wrapper = mountCard(
      makeProposal({
        kind: 'theme.activate',
        title: 'Activate theme "candle-shop"',
        changes: [{ action: 'activate', theme: 'candle-shop' }],
        preview: { theme: 'candle-shop' },
      }),
    )
    expect(buttonByText(wrapper, 'Preview')).toBeDefined()
  })

  it('the elapsed ticker starts when a mounted card moves to applying', async () => {
    vi.useFakeTimers()
    try {
      const decidedAt = new Date(Date.now() - 65_000).toISOString()
      const wrapper = mountCard(makeProposal({ decidedAt }))
      await wrapper.setProps({ proposal: makeProposal({ state: 'applying', decidedAt }) })
      await nextTick()
      expect(wrapper.text()).toContain('1:05 elapsed')
      vi.advanceTimersByTime(3000)
      await nextTick()
      expect(wrapper.text()).toContain('1:08 elapsed')
    } finally {
      vi.useRealTimers()
    }
  })

  it('proposed (low risk): draft card names its action', () => {
    const wrapper = mountCard(
      makeProposal({
        kind: 'content.create_draft',
        risk: 'low',
        title: 'Draft: Hello',
        changes: [{ action: 'create_draft', title: 'Hello', postType: 'post' }],
        preview: { title: 'Hello', content: 'First lines.' },
      }),
    )
    expect(buttonByText(wrapper, 'Create draft')).toBeDefined()
    expect(wrapper.text()).toContain('First lines.')
  })

  it('proposed (high risk): shows the consequence and a danger primary', () => {
    const wrapper = mountCard(
      makeProposal({
        kind: 'comment.reply',
        risk: 'high',
        title: 'Reply to a comment',
        summary: 'Posts this reply publicly under a comment by Ana.',
        changes: [{ action: 'reply', parentAuthor: 'Ana', parentText: 'Do you ship?', text: 'Yes, worldwide.' }],
        preview: undefined,
      }),
    )
    expect(wrapper.text()).toContain('Posts this reply publicly')
    expect(wrapper.text()).toContain('This reply is public. It answers a comment by Ana.')
    expect(wrapper.text()).toContain('Do you ship?')
    expect(wrapper.text()).toContain('Yes, worldwide.')
    const primary = buttonByText(wrapper, 'Post reply')
    expect(primary).toBeDefined()
    expect(primary!.classes()).toContain('ast-btn--danger')
  })

  it('reject emits once from Dismiss', async () => {
    const wrapper = mountCard(makeProposal())
    await buttonByText(wrapper, 'Dismiss')!.trigger('click')
    expect(wrapper.emitted('reject')).toHaveLength(1)
  })

  it('applying: shows steps, elapsed and the leave-anytime note', () => {
    const wrapper = mountCard(
      makeProposal({ state: 'applying', stage: 'working', decidedAt: new Date().toISOString() }),
    )
    expect(wrapper.text()).toContain('Working')
    expect(wrapper.text()).toContain('You can leave')
    expect(wrapper.find('.ast-progress__step--active').text()).toBe('Working')
  })

  it('applying without a published stage is still queued', () => {
    const wrapper = mountCard(
      makeProposal({ state: 'applying', decidedAt: new Date().toISOString() }),
    )
    expect(wrapper.find('.ast-progress__step--active').text()).toBe('Queued')
  })

  it('applying follows the published stage to validating', () => {
    const wrapper = mountCard(
      makeProposal({ state: 'applying', stage: 'validating', decidedAt: new Date().toISOString() }),
    )
    expect(wrapper.find('.ast-progress__step--active').text()).toBe('Validating')
  })

  it('applied: follow-up, link and undo are offered and emitted once', async () => {
    const wrapper = mountCard(
      makeProposal({
        state: 'applied',
        appliedAt: new Date().toISOString(),
        result: { theme: 'candle-shop' },
        undo: { theme: 'candle-shop', action: 'delete' },
        followups: [{ action: 'activate', label: 'Activate', theme: 'candle-shop' }],
      }),
    )
    expect(wrapper.text()).toContain('Applied just now')
    await buttonByText(wrapper, 'Activate')!.trigger('click')
    expect(wrapper.emitted('followup')).toHaveLength(1)
    expect(wrapper.emitted('followup')?.[0]).toEqual([expect.anything(), 'activate'])
    await buttonByText(wrapper, 'Undo')!.trigger('click')
    expect(wrapper.emitted('undo')).toHaveLength(1)
  })

  it('applied theme.generate offers a Preview that emits once', async () => {
    const wrapper = mountCard(
      makeProposal({
        state: 'applied',
        appliedAt: new Date().toISOString(),
        result: { theme: 'candle-shop' },
      }),
    )
    await buttonByText(wrapper, 'Preview')!.trigger('click')
    expect(wrapper.emitted('preview')).toHaveLength(1)
  })

  it('failed: shows the reason and retries', async () => {
    const wrapper = mountCard(
      makeProposal({ state: 'failed', errorMessage: 'The generator timed out.' }),
    )
    expect(wrapper.text()).toContain('The generator timed out.')
    await buttonByText(wrapper, 'Retry')!.trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
  })

  it('stale: amber explanation, no primary action', () => {
    const wrapper = mountCard(makeProposal({ localStale: true }))
    expect(wrapper.text()).toContain('Things changed since I suggested this')
    expect(buttonByText(wrapper, 'Create')).toBeUndefined()
  })

  it('rejected: collapses to one line', () => {
    const wrapper = mountCard(makeProposal({ state: 'rejected' }))
    expect(wrapper.findAll('button')).toHaveLength(0)
    expect(wrapper.text()).toContain('Dismissed')
  })

  it('undone: collapses with its title', () => {
    const wrapper = mountCard(makeProposal({ state: 'undone' }))
    expect(wrapper.text()).toContain('Undone —')
    expect(wrapper.text()).not.toContain('Undo:')
    expect(wrapper.findAll('button')).toHaveLength(0)
  })
})
