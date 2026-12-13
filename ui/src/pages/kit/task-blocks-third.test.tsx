import { describe, vi } from 'vitest'

import { kitMocks, dryKitRows, slugsOf } from './pages-test-kit'

const mocks = kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Task blocks', () => {
  dryKitRows(mocks, slugsOf('Task blocks'), 2, 3)
})
