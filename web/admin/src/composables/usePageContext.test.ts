import { describe, it, expect } from 'vitest'
import { pageContextLabel } from './usePageContext'

describe('pageContextLabel', () => {
  it('keeps a human item name', () => {
    expect(pageContextLabel('Themes', { name: 'Candle shop' })).toBe('From Themes › Candle shop')
  })

  it('uses the selected item name when no route param carries one', () => {
    expect(pageContextLabel('Themes', {}, 'Candle shop')).toBe('From Themes › Candle shop')
    expect(pageContextLabel('Themes', { id: '3' }, null)).toBe('From Themes')
  })

  it('does not send a raw numeric id', () => {
    expect(pageContextLabel('Content', { id: '12' })).toBe('From Content')
    expect(pageContextLabel('Content', { id: 12 })).toBe('From Content')
  })

  it('is empty without a title', () => {
    expect(pageContextLabel(null, { name: 'Candle shop' })).toBe('')
    expect(pageContextLabel(undefined, {})).toBe('')
  })
})
