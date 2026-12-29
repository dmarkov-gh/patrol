import { render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { IssueGist } from './issue-card'

import type { IssueRow } from '../../sdk'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({})
  return {
    ...real,
    useBoard: b,
    useLoadedBoard: b,
    useBoardKey: (f: Parameters<typeof real.useBoardKey>[0]) => f(b()),
    useSteward: () => b().steward,
  }
})

const row: IssueRow = {
  id: 7,
  category: 'bug',
  text: 'T7',
  source: 'user',
  age: '1h',
  at: 7,
  state: 'working',
  flow: {
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'working',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    comments: [],
    steps: [],
    actions: [
      {
        id: 3,
        at: 1,
        text: 'Run the old binary.',
        command: 'make run',
        bind: 'before:review',
        state: 'open',
        held: true,
      },
    ],
  },
}

it('shows a held ask with no command and no answer control', () => {
  const talk = { rows: null, more: null, viewer: null, count: 0, settled: true, texts: {}, onSent: () => {} }
  render(<IssueGist i={row} talk={talk} />)
  expect(screen.getByText('Run the old binary.')).toBeTruthy()
  expect(screen.getByText(/asks you once the flow gets there/)).toBeTruthy()
  expect(screen.queryByText('make run')).toBeNull()
  expect(screen.queryByRole('button', { name: /^(Done|Refuse|Reply…)$/ })).toBeNull()
})
