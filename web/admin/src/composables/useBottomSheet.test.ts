import { describe, it, expect, vi } from 'vitest'
import { useBottomSheet, SHEET_CLOSE_THRESHOLD_PX } from './useBottomSheet'

function touch(clientY: number): TouchEvent {
  return { touches: [{ clientY }] } as unknown as TouchEvent
}

describe('useBottomSheet', () => {
  it('offsets the sheet while dragging and resets on release', () => {
    const onClose = vi.fn()
    const sheet = useBottomSheet(onClose)
    sheet.onTouchStart(touch(100))
    sheet.onTouchMove(touch(150))
    expect(sheet.offset.value).toBe(50)
    sheet.onTouchEnd()
    expect(sheet.offset.value).toBe(0)
    expect(onClose).not.toHaveBeenCalled()
  })

  it('closes when the drag passes the threshold', () => {
    const onClose = vi.fn()
    const sheet = useBottomSheet(onClose)
    sheet.onTouchStart(touch(100))
    sheet.onTouchMove(touch(100 + SHEET_CLOSE_THRESHOLD_PX + 1))
    sheet.onTouchEnd()
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(sheet.offset.value).toBe(0)
  })

  it('does not close at exactly the threshold and never offsets upward', () => {
    const onClose = vi.fn()
    const sheet = useBottomSheet(onClose)
    sheet.onTouchStart(touch(100))
    sheet.onTouchMove(touch(40))
    expect(sheet.offset.value).toBe(0)
    sheet.onTouchMove(touch(100 + SHEET_CLOSE_THRESHOLD_PX))
    sheet.onTouchEnd()
    expect(onClose).not.toHaveBeenCalled()
  })
})
