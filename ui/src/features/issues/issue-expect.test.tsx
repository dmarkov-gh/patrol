import { render } from '@testing-library/react'
import { expect, it, onTestFinished, vi } from 'vitest'

import { BoardFixture, toIssueRow } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { IssueCard } from './issue-card'

import type { Expected } from '../../sdk/testing'

const promising = (over: Partial<Expected>) =>
  toIssueRow({
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'new',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    steps: [],
    expect: {
      figure: 'own-time-ui',
      label: 'own time · with UI',
      from: '25.8m',
      to: '18.0m',
      days: 7,
      item: 7,
      title: 'x',
      ...over,
    },
  })

const cardOf = (over: Partial<Expected>) => (
  <BoardFixture.Provider value={testBoard({})}>
    <IssueCard id="7" issue={promising(over)} />
  </BoardFixture.Provider>
)

it('shows on the card the gain the issue promises and what came of it', () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(() => new Promise(() => {})),
  )
  onTestFinished(() => void vi.unstubAllGlobals())
  const { container, rerender } = render(cardOf({}))
  expect(container.textContent).not.toContain('expected gain·')
  expect(container.textContent).toContain('own time · with UI: 25.8m → 18.0m within 7d after land')

  rerender(cardOf({ verdict: 'met', value: '17.2m', n: 14, due: 1, settled: 1 }))
  expect(container.textContent).toContain('expected gain· met')
  expect(container.textContent).toContain('got 17.2m over 14 issues')
})
