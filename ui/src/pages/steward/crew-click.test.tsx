import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { setRegistry } from '../../lib/registry'
import { summed } from '../kit/fixtures'
import { STEWARD } from '../leader/leader'
import { CrewRun, placeCrew } from '../../features/issues'
import { Doer, type Placed } from './lanes'

import type { IssueRow, SessionRow } from '../../lib/types'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

afterEach(() => {
  cleanup()
  runMock.mockClear()
})

const issue: IssueRow = {
  id: 7,
  category: 'bug',
  text: 'T',
  source: 'user',
  age: '1h',
  at: 7,
  state: 'working',
  stage: 'code',
}
const step = (over: Partial<SessionRow> = {}): SessionRow => ({
  name: 'item:7:coder:1',
  kind: 'step',
  state: 'running',
  item: 'issue',
  call: true,
  ...over,
})

function placed(s: SessionRow): Placed {
  const p = placeCrew(undefined, [issue], [s]).get('7')?.[0]
  if (!p) throw new Error('step not placed')
  return p
}

const views = [(p: Placed) => <Doer p={p} size={20} />, (p: Placed) => <CrewRun list={[p]} />]
const named = [
  ['a lane', views[0]],
  ['the issues table', views[1]],
] as const

describe('a step on the steward page', () => {
  it.each(named)('in %s opens its issue without a focus', (_, view) => {
    location.hash = ''
    render(view(placed(step())))
    const btn = screen.getByRole('button')
    expect(btn.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(btn)
    expect(location.hash).toBe('#/issues/issue/7')
    expect(runMock).not.toHaveBeenCalled()
  })

  it.each([
    ['a part step', step({ task: 'AB-1', item: 'part' }), '#/task/AB-1'],
    ['a review step', step({ name: 'item:7:reviewer:1', item: 'review' }), '#/reviews/7'],
  ])('of %s opens its page without a focus', (_, s, hash) => {
    expect(placed(s).s).toBe(s)
    for (const view of views) {
      location.hash = ''
      render(view(placed(s)))
      fireEvent.click(screen.getByRole('button'))
      expect(location.hash).toBe(hash)
      cleanup()
    }
    expect(runMock).not.toHaveBeenCalled()
  })

  it('stays disabled when its session has no page', () => {
    location.hash = ''
    const s = step({ name: 'ask:sage:1', item: undefined })
    render(<Doer p={{ ...placed(step()), s }} size={20} />)
    const btn = screen.getByRole('button')
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(btn)
    expect(location.hash).toBe('')
    expect(runMock).not.toHaveBeenCalled()
  })
})

describe('a designer step on a task', () => {
  const flow: IssueRow['flow'] = summed({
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
    steps: [{ id: 1, item: 7, attempt: 1, step: 'mockup', round: 1, role: 'designer', started: 1, output: {} }],
  } satisfies IssueRow['flow'])

  it('stands on mockup while a mockup step runs', () => {
    setRegistry({
      roles: [
        { key: 'designer', label: 'Designer', name: 'Dot', critter: 'designer', stage: 'design', verb: 'designing' },
      ],
      steps: [
        { key: 'mockup', stage: 'mockup', role: 'designer' },
        { key: 'design', stage: 'design', role: 'designer' },
      ],
      stages: ['plan', 'mockup', 'code', 'design'],
      routes: [],
      moved: {},
    })
    const designing = step({ name: 'item:7:designer:1' })
    const p = placeCrew(undefined, [{ ...issue, stage: 'design', flow }], [designing]).get('7')?.[0]
    expect(p?.stage).toBe('mockup')
  })
})

describe('an agent and a shell under a steward session', () => {
  const steward = step({
    name: 'area:steward:1',
    item: undefined,
    agents: [{ id: 'a1', desc: 'explore', model: 'sonnet', type: 'explore' }],
    shells: [{ id: 'sh1', desc: 'make', cmd: 'make check' }],
  })
  const crew = () => placeCrew(steward, [issue], []).get(STEWARD) ?? []

  it('carry the session', () => {
    expect(crew().map(p => p.key)).toEqual(['a1', 'sh1'])
    for (const p of crew()) expect(p.s).toBe(steward)
  })

  it.each(named)('in %s open the steward area without a focus', (_, view) => {
    for (const p of crew()) {
      location.hash = ''
      render(view(p))
      fireEvent.click(screen.getByRole('button'))
      expect(location.hash).toBe('#/team/steward')
      cleanup()
    }
    expect(runMock).not.toHaveBeenCalled()
  })
})
