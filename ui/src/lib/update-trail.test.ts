import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { noteUpdate, updateTrail } from './update-trail'

describe('updateTrail', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('counts, bounds and expires entries', () => {
    expect(updateTrail()).toBe('')
    noteUpdate('Fold')
    noteUpdate('ChipLine')
    noteUpdate('ChipLine')
    expect(updateTrail()).toBe('ChipLine×2, Fold×1')
    for (let i = 0; i < 99; i++) noteUpdate('A')
    expect(updateTrail()).toBe('A×99, ChipLine×1')
    vi.advanceTimersByTime(5001)
    expect(updateTrail()).toBe('')
  })
})
