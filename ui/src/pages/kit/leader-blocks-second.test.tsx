import { cleanup, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { item, kitMocks, dryKitRows, openKit, slugsOf } from './pages-test-kit'

const mocks = kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Leader blocks', () => {
  const alone = (name: string, fixture: string) => {
    cleanup()
    return item(openKit('leaders-issues', new URLSearchParams({ fixture, item: name }).toString()), name)
  }

  dryKitRows(mocks, slugsOf('Leader blocks'), 1, 4)

  it('shapes the steward blocks by the fixture', () => {
    expect(alone('AskLines', 'failing')?.textContent).toContain('checks failed three times')
    expect(alone('IssueActions', 'failing')?.textContent).toContain('waits for #405 to land')
    const issueCard = alone('IssueCard', 'failing')
    expect(issueCard).not.toBeNull()
    const card = within(issueCard ?? document.body)
    expect(card.queryByRole('button', { name: 'Land and reload' })).toBeNull()
    expect(card.getAllByRole('button', { name: 'Land' })).toHaveLength(4)
    const toggles = card.getAllByRole('switch', { name: 'reload' })
    expect(toggles.map(t => t.getAttribute('aria-checked'))).toEqual(['false', 'true', 'true'])
    expect(alone('AskLines', 'waiting')?.textContent).toContain('+1 more')
    expect(alone('Lanes', 'empty')?.textContent).toContain('no issue in work')
  })
})
