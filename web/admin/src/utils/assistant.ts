import type { Proposal, ProposalFollowUp } from '@/types/assistant'
import { assistantStrings } from '@/utils/assistantStrings'

/**
 * The assistant writes plain text only: paragraphs are blank-line
 * separated, lines starting with "- " are bullets, and triple backticks
 * mark a code block. This formatter turns that text into blocks; every
 * block carries plain text and components render it with text
 * interpolation, so no markup can ever come from the text itself.
 */
export interface AssistantBlock {
  type: 'paragraph' | 'bullets' | 'code'
  text: string
  items?: string[]
}

/**
 * The applying card's progress step (0 Queued … 3 Done), driven by the
 * stage the server publishes on proposal events. No stage yet means the
 * apply job has not started, so the card is still queued.
 */
export function proposalStep(proposal: Proposal): number {
  switch (proposal.stage) {
    case 'validating':
    case 'installing':
      return 2
    case 'done':
      return 3
    case 'queued':
    case '':
    case undefined:
      return 0
    default:
      return 1
  }
}

/** Split assistant text into paragraph, bullet and code blocks. */
export function formatAssistantText(text: string): AssistantBlock[] {
  const blocks: AssistantBlock[] = []
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  let paragraph: string[] = []
  let bullets: string[] = []
  let code: string[] | null = null

  const flushParagraph = () => {
    const joined = paragraph.join('\n').trim()
    if (joined) blocks.push({ type: 'paragraph', text: joined })
    paragraph = []
  }
  const flushBullets = () => {
    if (bullets.length) blocks.push({ type: 'bullets', text: bullets.join('\n'), items: [...bullets] })
    bullets = []
  }

  for (const line of lines) {
    if (code !== null) {
      if (line.trim() === '```') {
        blocks.push({ type: 'code', text: code.join('\n') })
        code = null
      } else {
        code.push(line)
      }
      continue
    }
    if (line.trim().startsWith('```')) {
      flushParagraph()
      flushBullets()
      code = []
      continue
    }
    if (line.trim() === '') {
      flushParagraph()
      flushBullets()
      continue
    }
    if (line.trimStart().startsWith('- ')) {
      flushParagraph()
      bullets.push(line.trimStart().slice(2))
      continue
    }
    flushBullets()
    paragraph.push(line)
  }
  if (code !== null) blocks.push({ type: 'code', text: code.join('\n') })
  flushParagraph()
  flushBullets()
  return blocks
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/** One row of a proposal's change set. */
export interface ChangeRow {
  symbol: '+' | '~' | '−'
  label: string
}

function symbolForAction(action: string): ChangeRow['symbol'] {
  const a = action.toLowerCase()
  if (a.includes('delete') || a.includes('remove') || a === 'undo') return '−'
  if (
    a.includes('update') ||
    a.includes('activate') ||
    a.includes('moderate') ||
    a.includes('revise') ||
    a.includes('change') ||
    a.includes('modify') ||
    a.includes('relabel') ||
    a.includes('move') ||
    a.includes('retype')
  ) {
    return '~'
  }
  return '+'
}

function humanValue(value: unknown): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
    return String(value)
  }
  return JSON.stringify(value)
}

/**
 * Render a change set (arrays of small objects from the tools, or a
 * field map for brief updates) as rows: `+` added, `~` changed, `−`
 * removed. The action field picks the symbol and is not repeated in
 * the label; the remaining fields read as `key: value`.
 */
export function normalizeChanges(changes: unknown): ChangeRow[] {
  if (Array.isArray(changes)) {
    const rows: ChangeRow[] = []
    for (const item of changes) {
      rows.push(...normalizeOne(item))
    }
    return rows
  }
  if (isRecord(changes)) {
    if (typeof changes.action === 'string') return normalizeOne(changes)
    return Object.entries(changes)
      .filter(([, value]) => humanValue(value) !== '')
      .map(([key, value]) => ({ symbol: '~' as const, label: `${key}: ${humanValue(value)}` }))
  }
  if (changes !== undefined) {
    return normalizeOne(changes)
  }
  return []
}

function normalizeOne(item: unknown): ChangeRow[] {
  if (typeof item === 'string' || typeof item === 'number') {
    return [{ symbol: '+', label: String(item) }]
  }
  if (!isRecord(item)) return []
  const action = typeof item.action === 'string' ? item.action : ''
  const parts: string[] = []
  for (const [key, value] of Object.entries(item)) {
    if (key === 'action') continue
    const rendered = humanValue(value)
    if (rendered === '') continue
    if (key === 'content' || rendered.length > 120) {
      parts.push(rendered)
    } else {
      parts.push(`${key}: ${rendered}`)
    }
  }
  const label = parts.join(' · ') || action || assistantStrings.changeFallback
  return [{ symbol: symbolForAction(action || 'create'), label }]
}

/** The primary button names the action the owner is confirming. */
export function primaryActionLabel(kind: string): string {
  switch (kind) {
    case 'theme.generate':
      return assistantStrings.actionCreate
    case 'plugin.generate':
    case 'module.generate':
      return assistantStrings.actionGenerate
    case 'theme.revise':
    case 'plugin.revise':
    case 'module.revise':
      return assistantStrings.actionRevise
    case 'theme.activate':
      return assistantStrings.actionActivate
    case 'content.create_draft':
      return assistantStrings.actionCreateDraft
    case 'comment.reply':
      return assistantStrings.actionPostReply
    case 'comment.moderate':
      return assistantStrings.actionModerate
    case 'site.update_brief':
      return assistantStrings.actionUpdateBrief
    case 'posttype.create':
      return assistantStrings.actionCreateType
    case 'posttype.update':
      return assistantStrings.actionUpdateType
    case 'posttype.delete':
      return assistantStrings.actionDeleteType
    default:
      return assistantStrings.actionApply
  }
}

/** Rough time estimate shown on cards whose tool takes a while. */
export function timeEstimate(kind: string): string {
  if (kind.includes('generate') || kind.includes('revise')) return assistantStrings.timeEstimateGenerate
  return ''
}

/** Whether applying this kind spends a model call. */
export function usesAI(kind: string): boolean {
  return kind.includes('generate') || kind.includes('revise')
}

export function parseFollowUps(raw: unknown): ProposalFollowUp[] {
  if (!Array.isArray(raw)) return []
  return raw.filter(
    (f): f is ProposalFollowUp => isRecord(f) && typeof f.action === 'string',
  )
}

export function hasUndo(proposal: Proposal): boolean {
  return proposal.undo !== undefined && proposal.undo !== null &&
    !(typeof proposal.undo === 'object' && Object.keys(proposal.undo as object).length === 0)
}

export interface AppliedLink {
  href: string
  label: string
}

/**
 * The link an applied card offers. The apply outcome's link is not
 * stored on the proposal, so it is derived from the kind and result.
 */
export function appliedLink(proposal: Proposal): AppliedLink | null {
  if (!isRecord(proposal.result)) return null
  const result = proposal.result
  if (typeof result.contentId === 'number') {
    return { href: `/content/${result.contentId}/edit`, label: assistantStrings.linkOpenEditor }
  }
  // A follow-up record (kind "followup", e.g. "Theme X is live" after
  // activating a generated theme) carries the activated theme in its
  // result; it offers the same View site link as theme.activate.
  if (
    (proposal.kind === 'theme.activate' || proposal.kind === 'followup') &&
    typeof result.theme === 'string'
  ) {
    return { href: '/', label: assistantStrings.linkViewSite }
  }
  if (
    (proposal.kind === 'theme.generate' || proposal.kind === 'theme.revise') &&
    typeof result.theme === 'string'
  ) {
    return { href: '/themes', label: assistantStrings.linkOpenThemes }
  }
  if (
    (proposal.kind === 'plugin.generate' || proposal.kind === 'plugin.revise') &&
    typeof result.plugin === 'string'
  ) {
    return { href: '/plugins', label: assistantStrings.linkOpenPlugins }
  }
  if (
    (proposal.kind === 'module.generate' || proposal.kind === 'module.revise') &&
    typeof result.module === 'string'
  ) {
    return { href: '/modules', label: assistantStrings.linkOpenModules }
  }
  if (typeof result.postType === 'string') {
    return { href: '/post-types', label: assistantStrings.linkOpenPostTypes }
  }
  return null
}

/** The theme a theme proposal preview or follow-up refers to, if any. */
export function proposalTheme(proposal: Proposal): string {
  const sources = [proposal.preview, proposal.result, proposal.changes]
  for (const source of sources) {
    if (isRecord(source) && typeof source.theme === 'string') return source.theme
    if (Array.isArray(source)) {
      for (const item of source) {
        if (isRecord(item) && typeof item.theme === 'string') return item.theme
      }
    }
  }
  // The arguments.name fallback is theme-only: a non-theme tool with a
  // name argument (e.g. a post type slug) must not offer a theme
  // Preview that 404s.
  const args = proposal.arguments
  if (proposal.kind.startsWith('theme.') && isRecord(args) && typeof args.name === 'string') {
    return args.name
  }
  return ''
}

export function isProposalStale(proposal: Proposal): boolean {
  return proposal.localStale === true || (proposal.state as string) === 'stale'
}
