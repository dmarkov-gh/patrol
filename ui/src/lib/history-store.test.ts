import { afterEach, expect, it, vi } from 'vitest'

import { keepForEntry } from './history-store'

afterEach(() => {
  vi.restoreAllMocks()
  sessionStorage.clear()
})

it('keeps the keys of the last 50 history entries and survives a failing write', () => {
  for (let n = 0; n < 50; n++) {
    keepForEntry(`e${n}`, `columns:e${n}`, '{}')
    keepForEntry(`e${n}`, `scroll:e${n}:#/patrol`, '1')
  }
  // Written again, the first entry outlives the second.
  keepForEntry('e0', 'columns:e0', '{}')
  keepForEntry('e50', 'columns:e50', '{}')
  const held = (entry: string) => Object.keys(sessionStorage).filter(k => k.split(':')[1] === entry).length
  expect(['e0', 'e1', 'e2', 'e50'].map(held)).toEqual([2, 0, 2, 1])

  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new DOMException('full', 'QuotaExceededError')
  })
  expect(() => keepForEntry('e51', 'columns:e51', '{}')).not.toThrow()
})
