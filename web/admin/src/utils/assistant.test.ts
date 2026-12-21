import { describe, expect, it } from 'vitest'
import type { Proposal } from '@/types/assistant'
import {
  formatAssistantText,
  normalizeChanges,
  primaryActionLabel,
  parseFollowUps,
  appliedLink,
  isProposalStale,
  proposalStep,
  proposalTheme,
} from './assistant'

describe('formatAssistantText', () => {
  it('renders a script tag as plain text, never markup', () => {
    const blocks = formatAssistantText('<script>alert(1)</script>')
    expect(blocks).toHaveLength(1)
    expect(blocks[0]?.text).toContain('<script>')
  })

  it('splits paragraphs on blank lines', () => {
    const blocks = formatAssistantText('First.\n\nSecond\nstill second.')
    expect(blocks.map((b) => b.type)).toEqual(['paragraph', 'paragraph'])
    expect(blocks[1]?.text).toBe('Second\nstill second.')
  })

  it('turns dash lines into bullets', () => {
    const blocks = formatAssistantText('Things:\n\n- one\n- two\n\nAfter.')
    expect(blocks.map((b) => b.type)).toEqual(['paragraph', 'bullets', 'paragraph'])
    expect(blocks[1]?.items).toEqual(['one', 'two'])
  })

  it('renders triple backticks as a code block', () => {
    const blocks = formatAssistantText('Look:\n\n```\nconst x = 1 < 2\n```')
    expect(blocks[1]?.type).toBe('code')
    expect(blocks[1]?.text).toBe('const x = 1 < 2')
  })

  it('keeps an unclosed code block as code to the end', () => {
    const blocks = formatAssistantText('```\nunterminated')
    expect(blocks).toEqual([{ type: 'code', text: 'unterminated' }])
  })
})

describe('normalizeChanges', () => {
  it('marks creates with + and keeps slug values readable', () => {
    const rows = normalizeChanges([
      { action: 'create', theme: 'candle-shop', description: 'Warm amber' },
    ])
    expect(rows).toEqual([{ symbol: '+', label: 'theme: candle-shop · description: Warm amber' }])
  })

  it('marks deletes with − and updates with ~', () => {
    expect(normalizeChanges([{ action: 'delete', theme: 'old' }])[0]?.symbol).toBe('−')
    expect(normalizeChanges([{ action: 'update_brief', business: 'Candles' }])[0]?.symbol).toBe('~')
    expect(normalizeChanges([{ action: 'revise', theme: 'candle-shop', feedback: 'smaller header' }])[0]?.symbol).toBe('~')
    expect(normalizeChanges([{ action: 'relabel_field', field: 'price', from: 'Price', to: 'Cost' }])[0]?.symbol).toBe('~')
    expect(normalizeChanges([{ action: 'retype_field', field: 'price', from: 'text', to: 'number' }])[0]?.symbol).toBe('~')
    expect(normalizeChanges([{ action: 'move_field', field: 'price', from: 'fields', to: 'systemFields' }])[0]?.symbol).toBe('~')
  })

  it('renders a field map row per field', () => {
    const rows = normalizeChanges({ business: 'Candles', tone: 'Warm' })
    expect(rows).toHaveLength(2)
    expect(rows[0]?.label).toContain('business: Candles')
  })

  it('returns no rows for empty input', () => {
    expect(normalizeChanges(undefined)).toEqual([])
    expect(normalizeChanges([])).toEqual([])
  })
})

describe('proposal helpers', () => {
  it('names the primary action after the change', () => {
    expect(primaryActionLabel('theme.generate')).toBe('Create')
    expect(primaryActionLabel('plugin.generate')).toBe('Generate')
    expect(primaryActionLabel('module.generate')).toBe('Generate')
    expect(primaryActionLabel('theme.revise')).toBe('Revise')
    expect(primaryActionLabel('plugin.revise')).toBe('Revise')
    expect(primaryActionLabel('module.revise')).toBe('Revise')
    expect(primaryActionLabel('comment.reply')).toBe('Post reply')
    expect(primaryActionLabel('theme.activate')).toBe('Activate')
  })

  it('parses follow-ups and drops malformed entries', () => {
    expect(parseFollowUps([{ action: 'activate', label: 'Activate' }, { nope: 1 }])).toHaveLength(1)
    expect(parseFollowUps(undefined)).toEqual([])
  })

  it('derives the editor link for an applied draft', () => {
    const link = appliedLink({
      id: 1, conversationId: 1, messageId: 1, kind: 'content.create_draft', title: 'Draft',
      state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
      result: { contentId: 7 },
    })
    expect(link).toEqual({ href: '/content/7/edit', label: 'Open editor' })
  })

  it('derives page links for applied plugin, module, and theme-revise cards', () => {
    const base = {
      id: 3, conversationId: 1, messageId: 1, title: 'X',
      state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
    } as unknown as Proposal
    expect(appliedLink({ ...base, kind: 'plugin.generate', result: { plugin: 'my-plugin' } })).toEqual({
      href: '/plugins', label: 'Open plugins',
    })
    expect(appliedLink({ ...base, kind: 'plugin.revise', result: { plugin: 'my-plugin' } })).toEqual({
      href: '/plugins', label: 'Open plugins',
    })
    expect(appliedLink({ ...base, kind: 'module.generate', result: { module: 'forum' } })).toEqual({
      href: '/modules', label: 'Open modules',
    })
    expect(appliedLink({ ...base, kind: 'module.revise', result: { module: 'forum' } })).toEqual({
      href: '/modules', label: 'Open modules',
    })
    expect(appliedLink({ ...base, kind: 'theme.revise', result: { theme: 'candle-shop' } })).toEqual({
      href: '/themes', label: 'Open themes',
    })
    expect(appliedLink({ ...base, kind: 'plugin.generate', result: {} })).toBeNull()
    expect(appliedLink({ ...base, kind: 'module.revise', result: {} })).toBeNull()
  })

  it('offers View site for an applied theme follow-up record', () => {
    const link = appliedLink({
      id: 2, conversationId: 1, messageId: 1, kind: 'followup', title: 'Theme Candle Shop is live',
      state: 'applied', confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
      result: { theme: 'candle-shop' },
    })
    expect(link).toEqual({ href: '/', label: 'View site' })
  })

  it('falls back to arguments.name only for theme proposals', () => {
    const base = {
      id: 1, conversationId: 1, messageId: 1, title: 'X', state: 'proposed',
      confirmedBy: 1, createdAt: '', decidedAt: '', appliedAt: '',
      arguments: { name: 'candle-shop' },
    } as unknown as Proposal
    expect(proposalTheme({ ...base, kind: 'theme.generate' })).toBe('candle-shop')
    expect(proposalTheme({ ...base, kind: 'posttype.create' })).toBe('')
  })

  it('detects locally stale proposals', () => {
    expect(isProposalStale({ state: 'proposed', localStale: true } as never)).toBe(true)
    expect(isProposalStale({ state: 'proposed' } as never)).toBe(false)
  })

  it('maps published apply stages onto progress steps', () => {
    const withStage = (stage?: string): Proposal =>
      ({ state: 'applying', stage }) as unknown as Proposal
    expect(proposalStep(withStage())).toBe(0)
    expect(proposalStep(withStage('planning'))).toBe(1)
    expect(proposalStep(withStage('working'))).toBe(1)
    expect(proposalStep(withStage('drafting'))).toBe(1)
    expect(proposalStep(withStage('validating'))).toBe(2)
    expect(proposalStep(withStage('installing'))).toBe(2)
    expect(proposalStep(withStage('done'))).toBe(3)
  })
})
