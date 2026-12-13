import { describe } from 'vitest'

import { heroActRows, kitMocks } from './pages-test-kit'

kitMocks()

describe('Hero act line', () => {
  heroActRows(1, 2)
})
