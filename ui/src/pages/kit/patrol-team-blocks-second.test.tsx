import { describe, vi } from 'vitest'

import { kitMocks, dryKitRows, patrolTeamSlugs } from './pages-test-kit'

const mocks = kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Patrol and Team blocks', () => {
  dryKitRows(mocks, patrolTeamSlugs(), 1, 2)
})
