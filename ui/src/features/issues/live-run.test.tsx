import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { LiveRun } from './live-run'
import { BoardFixture, PanelContext } from '../../sdk'
import { testBoard } from '../../sdk/testing'

import type { CallRow, IssueRow, SessionRow, StepHead } from '../../sdk'

const getCalls = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), getCalls }))

const SESSION: SessionRow = { name: 'item:7:coder:1', kind: 'step', state: 'running', item: 'issue' }

const stepOf = (step: string, ended?: number): StepHead => ({
  id: 13,
  attempt: 1,
  step,
  round: 2,
  role: 'coder',
  started: 100,
  ended,
})

const issueOf = (trail: StepHead[]): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'Issue seven',
  source: 'user',
  size: 'S',
  age: '1h',
  at: 1,
  state: 'working',
  flow: {
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'Issue seven',
    state: 'working',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    column: 'work',
    trail,
  },
})

const call = (id: number, command: string): CallRow => ({
  id,
  at: id,
  session: SESSION.name,
  who: 'coder',
  tool: 'Bash',
  kind: 'git',
  target: 'lanes/i7',
  command,
  status: 'ok',
})

const answer = (rows: CallRow[], bare?: boolean) => ({
  entries: rows,
  total: rows.length,
  window: 20,
  kinds: [],
  statuses: [],
  bare,
})

const draw = (i: IssueRow, { panel = false, sessions = [SESSION] } = {}) =>
  render(
    <BoardFixture value={testBoard({ sessions })}>
      <PanelContext.Provider value={panel}>
        <LiveRun i={i} />
      </PanelContext.Provider>
    </BoardFixture>,
  )

const rows = () => screen.queryAllByRole('listitem').map(x => x.textContent)
const link = () => screen.queryByRole('link', { name: 'Open run' })

beforeEach(() => {
  getCalls.mockReset()
  getCalls.mockResolvedValue(answer([]))
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('LiveRun', () => {
  it('shows a started step with no call, and nothing for an issue with no step at work', async () => {
    draw(issueOf([stepOf('code')]))
    expect(await screen.findByText('Step started, no action yet')).toBeTruthy()
    expect(document.querySelector('[data-live-run]')?.textContent).toContain('code · round 2')
    expect(rows()).toEqual([])
    for (const [trail, sessions] of [
      [[stepOf('code')], []],
      [[stepOf('code', 200)], [SESSION]],
    ] as const) {
      cleanup()
      draw(issueOf([...trail]), { sessions: [...sessions] })
      expect(document.querySelector('[data-live-run]')).toBeNull()
    }
  })

  it('adds the calls of a later read above, the link kept, a bare call as kind and target', async () => {
    vi.useFakeTimers()
    const read = () => act(() => vi.advanceTimersByTimeAsync(3000))
    getCalls.mockResolvedValue(answer([call(1, 'git status')]))
    draw(issueOf([stepOf('code')]))
    await read()
    expect(getCalls).toHaveBeenCalledWith('session=item%3A7%3Acoder%3A1&from=100', '', expect.anything())
    const kept = link()
    kept?.focus()
    getCalls.mockResolvedValue(answer([call(2, 'git diff'), call(1, 'git status')]))
    await read()
    expect(rows()).toEqual([expect.stringContaining('git diff'), expect.stringContaining('git status')])
    expect(document.querySelector('[aria-current]')?.textContent).toBe('git diff')
    expect(link()).toBe(kept)
    expect(document.activeElement).toBe(kept)
    getCalls.mockResolvedValue(answer([call(2, '')], true))
    await read()
    expect(document.querySelector('[aria-current]')?.textContent).toBe('git · lanes/i7')
  })

  it('lists the 2 newest calls when short', async () => {
    getCalls.mockResolvedValue(answer([call(3, 'git log'), call(2, 'git diff'), call(1, 'git status')]))
    render(
      <BoardFixture value={testBoard({ sessions: [SESSION] })}>
        <LiveRun i={issueOf([stepOf('code')])} short />
      </BoardFixture>,
    )
    await screen.findByText('git log')
    expect(rows()).toEqual([expect.stringContaining('git log'), expect.stringContaining('git diff')])
  })

  it.each([
    ['Bridge', false, 'code', '#/issues/issue/7/now/run/13'],
    ['Lookout', true, 'code', '#/issues/issue/7#step-13'],
    ['Lookout on a groom', true, 'groom', undefined],
  ])('links the run in %s', (_, panel, step, to) => {
    draw(issueOf([stepOf(step)]), { panel })
    expect(link()?.getAttribute('href')).toBe(to)
  })
})
