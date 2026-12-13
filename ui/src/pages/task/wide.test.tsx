import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { TaskWide } from './wide'

import type { TaskDetail, TaskRow } from '../../lib/types'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = testBoard()
  return { ...real, useBoard: () => b, useLoadedBoard: () => b }
})

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getDiff: () => new Promise(() => undefined),
  getFile: () => Promise.resolve('card text'),
}))

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const task = {
  key: 'K-1',
  summary: 'Retry',
  line: 'plan approved',
  tone: 'work',
  worktrees: [],
  can: {},
} as unknown as TaskRow

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const detail = {
  key: 'K-1',
  card: '',
  files: [
    { name: 'task.md', size: 1, at: 1 },
    { name: 'plan-pictures.md', size: 1, at: 2 },
  ],
  journal: [],
  trees: [],
  proposals: [
    {
      id: 4,
      owner: 'task:K-1',
      author: 'K-1:pictures',
      target: 'repo',
      repo: 'acme/pictures',
      branch: 'K-1-retry',
      path: 'Makefile',
      why: 'run the retry tests alone',
      state: 'open',
      at: 3,
      current: 'a'.repeat(64),
      patch: 'diff --git a/Makefile b/Makefile\n@@ -1,1 +1,2 @@\n a\n+b\n',
    },
  ],
} as unknown as TaskDetail

const titles = () => screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)

const view = (tab: string, sub?: string) =>
  render(<TaskWide t={task} taskKey="K-1" detail={detail} sessions={[]} tab={tab} sub={sub} total={0} />)

beforeEach(() => localStorage.clear())
afterEach(cleanup)

describe('TaskWide', () => {
  it('shows each view once, with no tab strip', () => {
    for (const [tab, want] of [
      ['activity', ['Activity']],
      ['changes', ['Chains', 'Files', 'Diff']],
      ['files', ['Proposed', 'Card', 'Makefile']],
    ] as const) {
      view(tab)
      expect(titles()).toEqual(want)
      expect(document.querySelectorAll('button[aria-label="Activity"], button[aria-label="Changes"]')).toHaveLength(0)
      cleanup()
    }
  })

  it('links the task epic and lists the tasks of an epic', () => {
    const child = { key: 'K-7', url: '', summary: 'Child task', status: 'To Do', assignee: '', blocked_by: [] }
    const t: TaskRow = {
      ...task,
      in_epic: { key: 'E-1', title: 'Posters', led: true },
      epic: { done: 0, total: 1, children: [{ ...child, mine: false, working: false, done: false, card: true }] },
    }
    render(<TaskWide t={t} taskKey="K-1" detail={detail} sessions={[]} tab="activity" total={0} />)
    expect(screen.getByRole('link', { name: 'E-1' }).getAttribute('href')).toBe('#/task/E-1')
    expect(titles()).toEqual(['Tasks', 'Activity'])
    expect(screen.getByText('Child task')).toBeTruthy()
  })

  it('opens the proposal first and its ask with Apply and Reject', () => {
    view('files')
    expect(screen.getByText('asks you')).toBeTruthy()
    expect(screen.getAllByRole('button', { name: /^(Apply|Reject)$/ })).toHaveLength(2)
  })

  it('falls back to the first proposal when the route names a file that is gone', () => {
    view('files', 'proposal-99')
    expect(titles()).toEqual(['Proposed', 'Card', 'Makefile'])
    expect(screen.getByText('asks you')).toBeTruthy()
  })

  it('tells worktrees of one repo apart by branch suffix', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const two = {
      ...task,
      worktrees: [
        { repo: 'pictures', dir: '/r/a', branch: 'K-1-retry' },
        { repo: 'pictures', dir: '/r/b', branch: 'hotfix' },
      ],
    } as unknown as TaskRow
    render(<TaskWide t={two} taskKey="K-1" detail={detail} sessions={[]} tab="changes" total={0} />)
    const rows = [...document.querySelectorAll('span.font-mono')].map(e => e.textContent)
    expect(rows).toContain('pictures · retry')
    expect(rows).toContain('pictures · hotfix')
  })

  it('opens a picked card file instead', () => {
    view('files', 'task.md')
    expect(titles()).toEqual(['Proposed', 'Card', 'task.md'])
    expect(screen.queryByText('asks you')).toBeNull()
  })
})
