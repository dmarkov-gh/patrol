import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { setFold } from '../../sdk'
import { summed, testBoard } from '../../sdk/testing'
import { Board as IssueBoard } from './board'
import { IssueCard } from './issue-card'
import { IssueLine, PullRequests } from './issues'

import type { Board, IssueRow, ItemView } from '../../sdk'

const hold = vi.hoisted((): { issues: IssueRow[] } => ({ issues: [] }))
const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  getIssue: () => new Promise(() => {}),
  getItemDocs: () => new Promise(() => {}),
  getIssueBanter: () => new Promise(() => {}),
  getDeliveries: () => new Promise(() => {}),
  getSubscriptions: () => new Promise(() => {}),
}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const pull = (number: number, over = {}) => ({
    number,
    title: `T${number}`,
    author: 'octocat',
    url: `https://github.com/octo/patrol/pull/${number}`,
    check: 'passed',
    ...over,
  })
  const b = () =>
    testBoard({
      steward: { issues: hold.issues, busy: 0, slots: 1, in_work: 0 },
      patrol_pulls: [
        pull(11, { take: true }),
        pull(12, { check: 'running' }),
        pull(13, { issue: 112, state: 'asking', step: 'review', result: 'clean' }),
        pull(9, { issue: 113, state: 'asking', step: 'checks', result: 'failed', stuck: true }),
        pull(8, { issue: 114, state: 'landed', step: 'checks', result: 'passed', sha: '4f2a9c1aaaa' }),
        pull(7, { issue: 115, state: 'done', step: 'checks', result: 'passed', sha: '9e1b0d2bbbb' }),
      ],
    })
  return {
    ...real,
    useBoard: b,
    useLoadedBoard: b,
    useBoardKey: (pick: (x: Board) => unknown) => pick(b()),
    useSteward: () => b().steward,
  }
})

const issue = (state: IssueRow['state'] & ItemView['state'], plan?: string): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'T7',
  source: 'area:guard',
  age: '1h',
  at: 7,
  state,
  flow: summed<NonNullable<IssueRow['flow']>>({
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'area:guard',
    title: 'T7',
    state,
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    steps: [],
    plan,
  }),
})

afterEach(cleanup)

it.each([
  ['a landed row', 'landed', (i: IssueRow) => <IssueLine i={i} />],
  ['a closed row', 'done', (i: IssueRow) => <IssueLine i={i} />],
  ['a lane of the Board', 'working', () => <IssueBoard />],
  ['a queued row of the Board', 'new', () => <IssueBoard />],
  ['the issue page', 'working', (i: IssueRow) => <IssueCard id="7" issue={i} />],
] as const)('marks an issue of a plan with its item on %s and leaves any other bare', (_, state, draw) => {
  const marks = (plan?: string) => {
    const i = issue(state, plan)
    hold.issues = [i]
    const { container, unmount } = render(draw(i))
    expect(container.textContent).toContain('T7')
    const found = [...container.querySelectorAll('a[href*="/plans/"]')].map(a => [
      a.getAttribute('href'),
      a.textContent,
    ])
    unmount()
    return found
  }
  expect(marks('pond 3')).toEqual([['#/patrol/critters/guard/plans/pond', 'plan pond · 3']])
  expect(marks()).toEqual([])
})

it('takes a pull request and links a taken one', () => {
  setFold('steward-pulls', true)
  render(<PullRequests />)

  expect(screen.getAllByRole('button', { name: /^Take #/ })).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: 'Take #11' }))
  expect(runMock).toHaveBeenCalledWith('pull-take', { number: 11 })

  const link = (name: string) => screen.getByRole('link', { name }).getAttribute('href')
  expect(link('Answer #13')).toBe('#/issues/issue/112')
  expect(link('Open #9')).toBe('#/issues/issue/113')
  expect(link('Open #8')).toBe('#/issues/issue/114')

  expect(screen.getByRole('link', { name: /T12/ }).getAttribute('href')).toBe('https://github.com/octo/patrol/pull/12')
  expect(screen.queryByRole('link', { name: 'Open #12' })).toBeNull()

  for (const state of ['check passed', 'check running', 'asks you', 'checks failed', 'landed 4f2a9c1', 'done 9e1b0d2'])
    expect(screen.getByText(state)).toBeTruthy()
})
