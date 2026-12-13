import { afterEach, describe, expect, it } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { setShownRows, shownRows } from './rows'
import { normalize } from './store'

describe('shownRows', () => {
  const was = shownRows()
  afterEach(() => setShownRows(was))

  it('follows the window of each board and ignores a board with none', () => {
    normalize(testBoard({ window: 4 }))
    expect(shownRows()).toBe(4)
    normalize(testBoard({ window: 0 }))
    expect(shownRows()).toBe(4)
  })
})
