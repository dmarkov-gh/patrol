import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { CrewMini } from './tiles'
import { setTeam } from '../lib/roster'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { Crew, CREW_OFF, CREW_ON, CrewList } from './crew-section'
import { crewEntries } from './families'

import type { RolloutRow, SessionRow } from '../lib/types'
import type { CrewScope, Entry } from './families'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const hold = vi.hoisted((): { sessions: SessionRow[]; rollouts: RolloutRow[] } => ({ sessions: [], rollouts: [] }))
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () => ({ ...testBoard(), sessions: hold.sessions, rollouts: hold.rollouts })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

afterEach(() => {
  hold.sessions = []
  hold.rollouts = []
  localStorage.clear()
  cleanup()
  runMock.mockClear()
})

const session = (name: string, kind: SessionRow['kind'], over: Partial<SessionRow> = {}): SessionRow => ({
  name,
  kind,
  state: 'running',
  ...over,
})

const planner = session('AB-1', 'planner', { task: 'AB-1' })
const onCall = Object.assign(session('AB-2', 'planner', { task: 'AB-2' }), { call: true })
const step = session('item:7:coder:3', 'step', { task: 'AB-1' })
const rollout = session('rollout:svc:prod:v1', 'rollout')
const parked = session('chat-2', 'chat', { state: 'parked' })

const entries = (): Entry[] => [
  ...[planner, onCall, step, rollout, parked].map((s): Entry => ({ key: s.name, type: 'session', s })),
  {
    key: 'a1',
    type: 'agent',
    a: { id: 'a1', desc: '#7 explore', model: 'sonnet', type: 'explore' },
    parent: step,
    issue: '7',
  },
  {
    key: 'sh1',
    type: 'shell',
    sh: { id: 'sh1', desc: 'make', cmd: 'make check' },
    parent: step,
    issue: '7',
  },
]

const stops = () => screen.queryAllByRole('button', { name: /^Stop / }).map(b => b.getAttribute('aria-label'))

describe('the crew Stop', () => {
  it.each(['pets', 'list'] as const)(
    'shows on a running session but a rollout, an agent or a shell in %s mode',
    mode => {
      render(<CrewList entries={entries()} mode={mode} />)
      expect(stops()).toEqual(['Stop AB-1', 'Stop AB-2', 'Stop item:7:coder:3'])
    },
  )

  it('sends session-stop for an on-call planner', async () => {
    render(<CrewList entries={entries()} mode="pets" />)
    const btn = screen.getByRole('button', { name: 'Stop AB-2' })
    fireEvent.click(btn)
    fireEvent.click(btn)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('session-stop', { name: 'AB-2' }))
  })

  describe('of a rollout', () => {
    const row = (over: Partial<RolloutRow> = {}): RolloutRow => ({
      id: 5,
      service: 'svc',
      env: 'prod',
      ref: 'v1',
      status: 'checking',
      tone: 'work',
      checks: [],
      can: { stop: true },
      ...over,
    })
    const roll: Entry[] = [{ key: rollout.name, type: 'session', s: rollout }]

    it('sends rollout-stop with the row id when the row allows it', async () => {
      hold.rollouts = [row({ id: 4, can: {} }), row({ id: 5 })]
      render(<CrewList entries={roll} mode="pets" />)
      const btn = screen.getByRole('button', { name: 'Stop ' + rollout.name })
      fireEvent.click(btn)
      expect(btn.getAttribute('aria-label')).toContain('End the running check?')
      fireEvent.click(btn)
      await waitFor(() => expect(runMock).toHaveBeenCalledWith('rollout-stop', { id: 5 }))
    })

    it('has no Stop when the row does not allow it or is missing', () => {
      hold.rollouts = [row({ can: {} })]
      render(<CrewList entries={roll} mode="pets" />)
      expect(stops()).toEqual([])
      cleanup()
      hold.rollouts = []
      render(<CrewList entries={roll} mode="pets" />)
      expect(stops()).toEqual([])
    })
  })

  it('is absent in the mini mode', () => {
    render(<CrewList entries={entries()} mode="mini" />)
    expect(stops()).toEqual([])
  })

  it('asks to confirm, then sends session-stop with the name', async () => {
    render(<CrewList entries={entries()} mode="pets" />)
    const btn = screen.getByRole('button', { name: 'Stop item:7:coder:3' })
    fireEvent.click(btn)
    expect(runMock).not.toHaveBeenCalled()
    expect(btn.getAttribute('aria-label')).toMatch(/^Confirm: /)
    fireEvent.click(btn)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('session-stop', { name: 'item:7:coder:3' }))
  })

  it('says a planner stop ends it without saving', () => {
    render(<CrewList entries={entries()} mode="pets" />)
    const btn = screen.getByRole('button', { name: 'Stop AB-1' })
    fireEvent.click(btn)
    expect(btn.getAttribute('aria-label')).toContain('without saving')
  })

  it('is the kit size, untoned at rest and fail once armed', () => {
    render(<CrewList entries={entries()} mode="pets" />)
    const btn = screen.getByRole('button', { name: 'Stop AB-1' })
    expect(btn.className).toContain('h-7')
    expect(btn.className).not.toContain('t-fail')
    fireEvent.click(btn)
    expect(btn.className).toContain('t-fail')
    expect(btn.getAttribute('aria-label')).toMatch(/^Confirm: /)
  })

  it('leaves the age of a tile beside it', () => {
    const s = { ...step, epoch: Math.floor(Date.now() / 1000) - 3600 }
    render(<CrewList entries={[{ key: s.name, type: 'session', s }]} mode="pets" />)
    const btn = screen.getByRole('button', { name: 'Stop item:7:coder:3' })
    const tile = btn.closest('.tile')
    expect(tile?.querySelector('time')?.textContent).toBe('1h')
  })

  it('keeps the state word whole beside it and shrinks the chip', () => {
    render(<CrewList entries={[{ key: step.name, type: 'session', s: step }]} mode="pets" />)
    const tile = screen.getByRole('button', { name: 'Stop item:7:coder:3' }).closest('.tile')
    const chip = tile?.querySelector('.chip-t')
    const word = chip?.nextElementSibling
    expect(chip?.className).toContain('truncate')
    expect(word?.textContent).toBeTruthy()
    expect(word?.className).toContain('flex-none')
    expect(word?.className).toContain('whitespace-nowrap')
    expect(word?.className).not.toContain('truncate')
  })

  it('draws a planner tile without a chip and keeps the chip on its line', () => {
    const entry: Entry[] = [{ key: planner.name, type: 'session', s: planner }]
    const pets = render(<CrewList entries={entry} mode="pets" />)
    const tile = screen.getByRole('button', { name: 'Stop AB-1' }).closest('.tile')
    expect(tile?.querySelector('.chip-t')).toBeNull()
    pets.unmount()
    const list = render(<CrewList entries={entry} mode="list" />)
    expect(list.container.querySelector('.chip-t')?.textContent).toBe('Planner')
  })

  it('does not nest the buttons of a line', () => {
    render(<CrewList entries={entries()} mode="list" />)
    for (const btn of screen.getAllByRole('button', { name: /^Stop / }))
      expect(btn.parentElement?.closest('button')).toBeNull()
  })
})

describe('crewEntries', () => {
  const sessions: SessionRow[] = [
    session('item:3:reviewer:1', 'step', { item: 'issue' }),
    session('item:9:reviewer:1', 'step', { item: 'review' }),
    session('item:9:refuter:1', 'step', { item: 'review' }),
    session('item:9:poster:1', 'step', { item: 'review' }),
    session('item:10:reviewer:1', 'step', { item: 'review' }),
    session('area:keeper:2', 'step'),
    session('area:steward:1', 'step'),
    session('area:foreman:1', 'step'),
    session('area:inspector:1', 'step'),
    session('AB-1', 'planner', { task: 'AB-1' }),
    session('item:7:coder:3', 'step', {
      item: 'part',
      task: 'AB-1',
      agents: [{ id: 'a1', desc: '#7 explore', model: 'sonnet', type: 'explore' }],
      shells: [{ id: 'sh1', desc: 'make', cmd: 'make check', agent: 'a1' }],
    }),
    session('AB-2', 'planner', { task: 'AB-2' }),
    session('item:8:coder:1', 'step', { item: 'part', task: 'AB-2' }),
    session('chat-AB-1', 'chat', { task: 'AB-1' }),
    session('chat-2', 'chat', { state: 'parked' }),
    session('rollout:svc:prod:v1', 'rollout'),
    session('rollout:svc:prod:v9', 'rollout'),
    session('ask:sage:1', 'step', { call: true, caller: 'item:3:reviewer:1' }),
    session('ask:sage:2', 'step', { call: true, caller: 'AB-1' }),
    session('ask:sage:3', 'step', { call: true, caller: 'item:7:coder:3' }),
    session('ask:sage:4', 'step', { call: true, caller: 'item:9:reviewer:1' }),
    session('ask:steward:5', 'step', { call: true }),
    session('ask:sage:6', 'step', { call: true }),
    session('ask:sage:7', 'step', { call: true, caller: 'area:keeper:2' }),
  ]
  const rollouts: RolloutRow[] = [
    {
      id: 1,
      service: 'svc',
      env: 'prod',
      ref: 'v1',
      status: 'checking',
      tone: 'work',
      key: 'AB-1',
      checks: [],
      can: {},
    },
  ]
  const keys = (scope: CrewScope) => crewEntries(sessions, scope, rollouts).map(e => e.key)
  const AB1 = ['AB-1', 'ask:sage:2', 'item:7:coder:3', 'a1', 'sh1', 'ask:sage:3', 'chat-AB-1', 'rollout:svc:prod:v1']

  it('takes issue steps, steward runs and their asks on the steward', () => {
    expect(keys({ kind: 'steward' })).toEqual(['item:3:reviewer:1', 'ask:sage:1', 'area:steward:1', 'ask:steward:5'])
  })

  it('takes the planner, steps, research chat, rollout and their asks on task', () => {
    expect(keys({ kind: 'task', key: 'AB-1' })).toEqual(AB1)
    expect(keys({ kind: 'task', key: 'AB-2' })).toEqual(['AB-2', 'item:8:coder:1'])
  })

  it('adds the foreman runs to every task crew on tasks', () => {
    expect(keys({ kind: 'tasks' })).toEqual([...AB1, 'AB-2', 'item:8:coder:1', 'area:foreman:1'])
  })

  it('takes review steps, inspector runs and their asks on reviews', () => {
    expect(keys({ kind: 'reviews' })).toEqual([
      'item:9:reviewer:1',
      'ask:sage:4',
      'item:9:refuter:1',
      'item:9:poster:1',
      'item:10:reviewer:1',
      'area:inspector:1',
    ])
  })

  it('takes only that review steps and their asks on a review', () => {
    expect(keys({ kind: 'review', id: '9' })).toEqual([
      'item:9:reviewer:1',
      'ask:sage:4',
      'item:9:refuter:1',
      'item:9:poster:1',
    ])
    expect(keys({ kind: 'review', id: '3' })).toEqual([])
  })

  it('takes only that part steps, their agents, shells and asks on a part', () => {
    expect(keys({ kind: 'part', id: '7' })).toEqual(['item:7:coder:3', 'a1', 'sh1', 'ask:sage:3'])
    expect(keys({ kind: 'part', id: '8' })).toEqual(['item:8:coder:1'])
    expect(keys({ kind: 'part', id: '9' })).toEqual([])
    expect(keys({ kind: 'part', id: '3' })).toEqual([])
  })

  it('takes every running session on patrol, steps and chats included, and no parked chat', () => {
    expect(keys({ kind: 'patrol' })).toEqual(sessions.filter(s => s.name !== 'chat-2').map(s => s.name))
  })

  it('puts the busy sessions first on patrol', () => {
    const all = [session('AB-1', 'planner'), session('item:7:coder:3', 'step', { busy: true })]
    expect(crewEntries(all, { kind: 'patrol' }).map(e => e.key)).toEqual(['item:7:coder:3', 'AB-1'])
  })
})

describe('the Crew block', () => {
  it('shows a one-row switched-off bulb scene and caption with nobody working', () => {
    render(<Crew scope={{ kind: 'reviews' }} />)
    expect(screen.getByText(CREW_OFF)).toBeTruthy()
    expect(screen.queryByText('Nobody is working here.')).toBeNull()
    expect(screen.queryByText(/steward/i)).toBeNull()
    for (const name of ['Pets', 'List', 'Mini']) expect(screen.queryByLabelText(name)).toBeNull()
  })

  it('lights the bulb with the wall switch and puts it out again', () => {
    render(<Crew scope={{ kind: 'reviews' }} />)
    const sw = screen.getByRole('button', { name: 'Light switch' })
    expect(sw.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(sw)
    expect(sw.getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText(CREW_ON)).toBeTruthy()
    fireEvent.click(sw)
    expect(sw.getAttribute('aria-pressed')).toBe('false')
    expect(screen.getByText(CREW_OFF)).toBeTruthy()
  })

  it('keeps the mode toggle when a session works', () => {
    hold.sessions = [planner]
    render(<Crew scope={{ kind: 'task', key: 'AB-1' }} />)
    for (const name of ['Pets', 'List', 'Mini']) expect(screen.getByLabelText(name)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Light switch' })).toBeNull()
  })

  it('drops the Crew label and keeps the toggle in one row in the mini mode', () => {
    localStorage.setItem('patrol:crew:mode', JSON.stringify('mini'))
    hold.sessions = [planner]
    render(<Crew id="crew" scope={{ kind: 'task', key: 'AB-1' }} />)
    expect(screen.queryByText('Crew')).toBeNull()
    const toggle = screen.getByLabelText('Mini')
    const critter = screen
      .getAllByRole('button')
      .find(b => !['Pets', 'List', 'Mini'].includes(b.getAttribute('aria-label') ?? ''))
    const row = document.getElementById('crew')
    if (!critter || !row) throw new Error('crew row or critter missing')
    expect(row.className).toContain('flex')
    expect(row.contains(toggle) && row.contains(critter)).toBe(true)
    expect(row.children).toHaveLength(2)
  })

  it.each(['pets', 'list'])('keeps the Crew label in the %s mode', mode => {
    localStorage.setItem('patrol:crew:mode', JSON.stringify(mode))
    hold.sessions = [planner]
    render(<Crew scope={{ kind: 'task', key: 'AB-1' }} />)
    expect(screen.getByText('Crew')).toBeTruthy()
  })
})

describe('a tap on a crew member', () => {
  const agent = (parent: SessionRow): Entry => ({
    key: 'a1',
    type: 'agent',
    a: { id: 'a1', desc: '#7 explore', model: 'sonnet', type: 'explore' },
    parent,
    issue: '7',
  })
  const own = (s: SessionRow): Entry => ({ key: s.name, type: 'session', s })
  const tap = (e: Entry) => {
    render(<CrewList entries={[e]} mode="pets" />)
    fireEvent.click(screen.getAllByRole('button')[0])
  }

  it.each([
    ['an issue step', session('item:7:coder:1', 'step', { item: 'issue', call: true }), '#/issues/issue/7'],
    ['a part step', session('item:8:coder:1', 'step', { item: 'part', task: 'AB-1', call: true }), '#/task/AB-1'],
    ['a review step', session('item:9:reviewer:1', 'step', { item: 'review', call: true }), '#/reviews/9'],
    ['an area run', session('area:keeper:2', 'step', { call: true }), '#/team/keeper'],
    ['an on-call planner', session('AB-3', 'planner', { task: 'AB-3', call: true }), '#/task/AB-3'],
  ])('on %s opens its page without a focus', (_, s, hash) => {
    for (const make of [own, agent]) {
      location.hash = ''
      tap(make(s))
      expect(location.hash).toBe(hash)
      cleanup()
    }
    expect(runMock).not.toHaveBeenCalled()
  })

  it('on a rollout with a task opens the task', () => {
    hold.rollouts = [
      {
        id: 5,
        service: 'svc',
        env: 'prod',
        ref: 'v1',
        status: '',
        tone: 'work',
        checks: [],
        can: {},
        key: 'AB-9',
      },
    ]
    location.hash = ''
    tap(own(session('rollout:svc:prod:v1', 'rollout', { call: true })))
    expect(location.hash).toBe('#/task/AB-9')
  })

  it('on an expert call of a roster member opens its Team page', () => {
    setTeam([{ id: 'd', title: 'D', what: '', members: [{ role: 'sage', kind: 'sage', title: 'Sage', what: '' }] }])
    location.hash = ''
    tap(own(session('ask:sage:1', 'step', { call: true })))
    expect(location.hash).toBe('#/team/sage')
  })

  it('on a session without a page does nothing', () => {
    location.hash = ''
    tap(own(session('ask:nobody:1', 'step', { call: true })))
    expect(location.hash).toBe('')
    expect(runMock).not.toHaveBeenCalled()
  })

  it('on a session with a tab brings it forward', () => {
    location.hash = ''
    tap(own(session('chat-1', 'chat')))
    expect(location.hash).toBe('')
    expect(runMock).toHaveBeenCalledWith('focus', { name: 'chat-1' })
  })
})

describe('a crew member without a page', () => {
  const NO_PAGE = 'No page to open'
  const ask = session('ask:nobody:1', 'step', { call: true })
  const agentOf = (parent: SessionRow): Entry => ({
    key: 'a1',
    type: 'agent',
    a: { id: 'a1', desc: 'explore', model: 'sonnet', type: 'explore' },
    parent,
    issue: '',
  })
  const own = (s: SessionRow): Entry => ({ key: s.name, type: 'session', s })
  const button = (e: Entry, mode: 'pets' | 'list' | 'mini') => {
    render(<CrewList entries={[e]} mode={mode} />)
    return screen.getAllByRole('button')[0]
  }

  it.each(['pets', 'list', 'mini'] as const)('is inert in %s mode, a session and its agent alike', mode => {
    for (const e of [own(ask), agentOf(ask)]) {
      const btn = button(e, mode)
      expect(btn.getAttribute('aria-disabled')).toBe('true')
      expect(btn.getAttribute('title')).toMatch(new RegExp(NO_PAGE + '$'))
      expect(btn.querySelector('.sr-only')?.textContent).toContain(NO_PAGE)
      expect(btn.className).not.toContain('cursor-pointer')
      if (mode === 'pets') expect(btn.closest('.tile')?.className).not.toContain('hover:')
      if (mode === 'list') expect(btn.parentElement?.className).not.toContain('hover:')
      if (mode === 'pets') expect(btn.className).toContain('text-mute')
      if (mode === 'list') expect(btn.querySelector('.font-semibold')?.className).toContain('text-mute')
      cleanup()
    }
  })

  it('is inert for a rollout without a task', () => {
    const btn = button(own(session('rollout:svc:prod:v1', 'rollout', { call: true })), 'pets')
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    expect(btn.getAttribute('title')).toMatch(new RegExp(NO_PAGE + '$'))
  })

  it('keeps a live title out of text-mute', () => {
    for (const mode of ['pets', 'list'] as const) {
      const btn = button(own(session('chat-1', 'chat')), mode)
      expect(btn.className).not.toContain('text-mute')
      expect(btn.querySelector('.font-semibold')?.className ?? '').not.toContain('text-mute')
      cleanup()
    }
  })

  it.each(['pets', 'list', 'mini'] as const)('is live in %s mode when its step has a page or a tab', mode => {
    const live = [session('item:7:coder:1', 'step', { item: 'issue', call: true }), session('chat-1', 'chat')]
    for (const s of live) {
      const btn = button(own(s), mode)
      expect(btn.getAttribute('aria-disabled')).toBeNull()
      expect(btn.className).toContain('cursor-pointer')
      expect(btn.querySelector('.sr-only')).toBeNull()
      cleanup()
    }
  })
})

describe('CrewMini in the update trail', () => {
  afterEach(() => vi.unstubAllGlobals())

  const noted = (name: string) => Number(updateTrail().split(`${name}×`)[1]?.split(',')[0] ?? 0)

  // Stubs ResizeObserver; the result runs every observer made.
  const firingResize = () => {
    const runs: (() => void)[] = []
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(run: () => void) {
          runs.push(run)
        }
        observe() {}
        disconnect() {}
      },
    )
    return () => runs.forEach(run => run())
  }

  it('notes a changed fit only', () => {
    freezeTrailClock()
    const fire = firingResize()
    const width = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100)
    const before = noted('CrewMini')
    render(<CrewMini items={[]} />)
    expect(noted('CrewMini')).toBe(before + 1)
    act(fire)
    expect(noted('CrewMini')).toBe(before + 1)
    width.mockReturnValue(300)
    act(fire)
    expect(noted('CrewMini')).toBe(before + 2)
    width.mockRestore()
  })
})
