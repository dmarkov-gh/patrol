import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { frameBlock } from '../app/blocks'
import { useKeyEcho, watchKeys } from '../app/key-echo'
import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { CrewSlot, HeroBand } from '../scene/hero'
import { LayoutContext } from '../lib/panel'
import { setTeam } from '../lib/roster'
import { Crew, CREW_OFF, CREW_ON, CrewList, StopBtn, stopOf } from './crew-section'
import { crewEntries, featureOf } from './families'

import type { FeatureRow } from '../api/web'
import type { RolloutRow, SessionRow } from '../lib/types'
import type { CrewScope, Entry } from './families'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const phone = vi.hoisted((): { why?: string } => ({}))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: runMock,
  phoneWhy: () => phone.why,
}))

const hold = vi.hoisted((): { sessions: SessionRow[]; rollouts: RolloutRow[]; features: FeatureRow[] } => ({
  sessions: [],
  rollouts: [],
  features: [],
}))
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () => ({ ...testBoard(), sessions: hold.sessions, rollouts: hold.rollouts, features: hold.features })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

afterEach(() => {
  hold.sessions = []
  hold.rollouts = []
  hold.features = []
  phone.why = undefined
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

// Opens the card of the member `key`.
const openCard = async (key: string) => {
  const head = document.querySelector<HTMLElement>(`[data-crew-agent="${key}"]`)
  if (head) fireEvent.click(head)
  return screen.findByRole('menu')
}
const stopItem = (card: HTMLElement) => within(card).queryByRole('menuitem', { name: /Stop|click again/ })

describe('the crew Stop', () => {
  it('is in the card of a running session, not of a rollout, an agent, a shell or a parked chat', async () => {
    render(<CrewList entries={entries()} />)
    const stops: string[] = []
    for (const e of entries()) {
      const card = await openCard(e.key)
      if (stopItem(card)) stops.push(e.key)
      fireEvent.keyDown(card, { key: 'Escape', code: 'Escape' })
    }
    expect(stops).toEqual(['AB-1', 'AB-2', 'item:7:coder:3'])
  })

  it.each([
    ['an on-call planner', 'AB-2'],
    ['a step', 'item:7:coder:3'],
  ])('asks to confirm, then sends session-stop with the name of %s', async (_, name) => {
    render(<CrewList entries={entries()} />)
    const card = await openCard(name)
    fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('session-stop', { name }))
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
      render(<CrewList entries={roll} />)
      const card = await openCard(rollout.name)
      fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
      fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
      await waitFor(() => expect(runMock).toHaveBeenCalledWith('rollout-stop', { id: 5 }))
    })

    it('has no Stop when the row does not allow it or is missing', () => {
      expect(stopOf(rollout, [row({ can: {} })])).toBeUndefined()
      expect(stopOf(rollout, [])).toBeUndefined()
    })
  })

  it('says a planner stop ends it without saving', () => {
    expect(stopOf(planner, [])?.confirm).toContain('without saving')
  })

  it('is the kit size, untoned at rest and fail once armed', () => {
    const stop = stopOf(planner, [])
    if (!stop) throw new Error('no stop')
    render(<StopBtn stop={stop} />)
    const btn = screen.getByRole('button', { name: 'Stop AB-1' })
    expect(btn.className).toContain('h-7')
    expect(btn.className).not.toContain('t-fail')
    fireEvent.click(btn)
    expect(btn.className).toContain('t-fail')
    expect(btn.getAttribute('aria-label')).toMatch(/^Confirm: /)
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
    session('ask:lead:8', 'step', { call: true, caller: 'deputy' }),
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
    const steward = ['item:3:reviewer:1', 'ask:sage:1', 'area:steward:1', 'ask:steward:5', 'ask:lead:8']
    expect(keys({ kind: 'steward' })).toEqual(steward)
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

const experts: FeatureRow[] = [
  ['issues', 'steward'],
  ['tasks', 'foreman'],
  ['costs', 'treasurer'],
  ['knowledge', 'sage'],
].map(([name, expert]) => ({ name, expert, live: true, ready: true }))

describe('featureOf', () => {
  const caller = session('item:7:coder:3', 'step', { item: 'part' })
  const ask = (agent: string, from?: string) => session(`ask:${agent}:1`, 'step', { call: true, caller: from })
  const board = { ...testBoard(), sessions: [caller], features: experts }

  it.each([
    ['an issue step', session('item:7:coder:1', 'step', { item: 'issue' }), 'issues'],
    ['a part step', caller, 'tasks'],
    ['a review step', session('item:9:reviewer:1', 'step', { item: 'review' }), 'reviews'],
    ['a planner', planner, 'tasks'],
    ['a rollout', rollout, 'rollouts'],
    ['a task chat', session('chat-AB-1', 'chat', { task: 'AB-1' }), 'tasks'],
    ['a review chat', session('chat-review-9', 'chat'), 'reviews'],
    ['an agent chat', session('chat-agent-treasurer', 'chat'), 'costs'],
    ['a plain chat', parked, undefined],
    ['a worktree chat', session('chat-agent-coder', 'chat'), undefined],
    ['an area run', session('area:treasurer:2', 'step'), 'costs'],
    ['an ask by a session', ask('sage', caller.name), 'tasks'],
    ['an ask by an ended area run', ask('sage', 'area:treasurer:2'), 'costs'],
    ['an ask by the deputy', ask('sage', 'deputy'), 'issues'],
    ['an ask by nobody', ask('sage'), 'knowledge'],
    ['an ask by nobody of no feature', ask('scout'), 'issues'],
  ])('names the feature of %s', (_, s, feature) => {
    expect(featureOf({ key: s.name, type: 'session', s }, board)).toBe(feature)
  })

  it('gives a subagent and a shell their session feature', () => {
    const below = entries().filter(e => e.type !== 'session')
    expect(below.map(e => featureOf({ ...e, parent: caller }, board))).toEqual(['tasks', 'tasks'])
  })

  it('shows on the head’s tip and the card', async () => {
    hold.features = experts
    const s = session('area:treasurer:2', 'step', { shells: [{ id: 'sh1', desc: 'make' }] })
    const both: Entry[] = [
      { key: s.name, type: 'session', s },
      { key: 'sh1', type: 'shell', sh: { id: 'sh1', desc: 'make' }, parent: s, issue: '' },
    ]
    render(<CrewList entries={both} />)
    const [own, shell] = screen.getAllByRole('button')
    expect(own.title).toContain(' · costs · ')
    expect(shell.title).toBe('shell · costs · make')
    fireEvent.click(shell)
    expect(within(await screen.findByRole('menu')).getByText('costs')).toBeTruthy()
  })
})

describe('the Crew block', () => {
  it('shows a one-row switched-off bulb scene and caption with nobody working', () => {
    render(<Crew scope={{ kind: 'reviews' }} />)
    expect(screen.getByText(CREW_OFF)).toBeTruthy()
    expect(screen.queryByText('Nobody is working here.')).toBeNull()
    expect(screen.queryByText(/steward/i)).toBeNull()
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

  it('draws every head with more agents than fit one row, whatever `crew:mode` holds', () => {
    localStorage.setItem('patrol:crew:mode', '"list"')
    hold.sessions = Array.from({ length: 40 }, (_, i) => session('s' + i, 'step', { task: 'AB-1' }))
    render(<Crew scope={{ kind: 'task', key: 'AB-1' }} />)
    expect(document.querySelectorAll('button[data-crew-agent]')).toHaveLength(40)
    expect(screen.getAllByRole('button')).toHaveLength(40)
    expect(screen.queryByText('Crew')).toBeNull()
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
  // Taps the member and reads its card: the address of Open page and the labels of the actions.
  const tap = async (e: Entry) => {
    render(<CrewList entries={[e]} />)
    const btn = document.querySelector<HTMLElement>('[data-crew-agent]') ?? document.body
    fireEvent.click(btn)
    const card = await screen.findByRole('menu')
    const items = within(card).queryAllByRole('menuitem')
    const page = items.find(i => i.textContent?.includes('Open page'))?.getAttribute('href')
    const facts = Object.fromEntries(
      [...card.querySelectorAll('dt')].map(t => [t.textContent, t.nextElementSibling?.textContent]),
    )
    return { btn, card, page, facts, has: (label: string) => items.some(i => i.textContent?.includes(label)) }
  }

  it.each([
    ['an issue step', session('item:7:coder:1', 'step', { item: 'issue', call: true }), '#/issues/issue/7'],
    ['a part step', session('item:8:coder:1', 'step', { item: 'part', task: 'AB-1', call: true }), '#/task/AB-1'],
    ['a review step', session('item:9:reviewer:1', 'step', { item: 'review', call: true }), '#/reviews/9'],
    ['an area run', session('area:keeper:2', 'step', { call: true }), '#/team/keeper'],
    ['an on-call planner', session('AB-3', 'planner', { task: 'AB-3', call: true }), '#/task/AB-3'],
  ])('on %s opens a card that links its page and no terminal', async (_, s, hash) => {
    for (const make of [own, agent]) {
      location.hash = ''
      const card = await tap(make(s))
      expect(card.page).toBe(hash)
      expect(card.has('Terminal')).toBe(false)
      expect(location.hash).toBe('')
      cleanup()
    }
    expect(runMock).not.toHaveBeenCalled()
  })

  it('on a rollout with a task links the task', async () => {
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
    expect((await tap(own(session('rollout:svc:prod:v1', 'rollout', { call: true })))).page).toBe('#/task/AB-9')
  })

  it('on an expert call of a roster member links its Team page', async () => {
    setTeam([{ id: 'd', title: 'D', what: '', members: [{ role: 'sage', kind: 'sage', title: 'Sage', what: '' }] }])
    expect((await tap(own(session('ask:sage:1', 'step', { call: true })))).page).toBe('#/team/sage')
  })

  it('without a page or a tab offers neither', async () => {
    const lone = session('ask:nobody:1', 'step', { call: true })
    for (const e of [own(lone), agent(lone), own(session('rollout:a:b:c', 'rollout', { call: true }))]) {
      const card = await tap(e)
      expect([card.page, card.has('Terminal')]).toEqual([undefined, false])
      expect(card.btn.getAttribute('aria-expanded')).toBe('true')
      cleanup()
    }
  })

  it('shows its facts, and Terminal brings the tab forward and hands the focus back', async () => {
    const chat = session('chat-1', 'chat', { profile: 'work', model: 'opus', ctx: 55, tokens: 412_000 })
    const { btn, card, facts } = await tap(own(chat))
    expect(facts).toMatchObject({ state: 'asleep', profile: 'work', model: 'opus', tokens: '412k', context: '55%' })
    expect(facts.role).toBeTruthy()
    fireEvent.keyDown(card, { key: 'е', code: 'KeyT' })
    expect(runMock).toHaveBeenCalledWith('focus', { name: 'chat-1' })
    expect(screen.queryByRole('menu')).toBeNull()
    expect(document.activeElement).toBe(btn)
  })

  it('names a step’s role and no profile, and a shell’s command where its name is not it', async () => {
    const own7 = await tap(own({ ...step, profile: 'patrol' }))
    expect(own7.facts.role).toBeTruthy()
    expect(own7.facts.profile).toBeUndefined()
    cleanup()
    const shell = (desc: string): Entry => ({
      key: 'sh1',
      type: 'shell',
      sh: { id: 'sh1', desc, cmd: 'make check' },
      parent: step,
      issue: '7',
    })
    expect((await tap(shell('make'))).facts).toMatchObject({ role: 'shell', command: 'make check' })
    cleanup()
    expect((await tap(shell('shell'))).facts.command).toBeUndefined()
  })

  it('stops the session on the second press only', async () => {
    const { card } = await tap(own(step))
    fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
    for (let n = 0; n < 3; n++) fireEvent.keyDown(card, { key: 'x', code: 'KeyX', repeat: true })
    expect(runMock).not.toHaveBeenCalled()
    expect(within(card).getByText('click again')).toBeTruthy()
    fireEvent.keyDown(card, { key: 'x', code: 'KeyX' })
    expect(runMock.mock.calls).toEqual([['session-stop', { name: step.name }]])
  })

  it('holds what the phone may not send, with the reason in the card', async () => {
    phone.why = 'only on the Mac'
    const { card } = await tap(own(session('chat-1', 'chat')))
    for (const label of ['Terminal', 'Stop']) {
      const item = within(card).getByRole('menuitem', { name: new RegExp(label) })
      expect(item.getAttribute('aria-disabled')).toBe('true')
      expect(within(item).getByText('only on the Mac')).toBeTruthy()
      fireEvent.click(item)
      fireEvent.click(item)
    }
    expect(runMock).not.toHaveBeenCalled()
  })
})

describe('the crew keys', () => {
  // jsdom matches no `:focus-visible`.
  beforeEach(() => {
    const matches = Reflect.get(Element.prototype, 'matches')
    vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, sel: string) {
      return matches.call(this, sel === ':focus-visible' ? ':focus' : sel)
    })
  })
  afterEach(() => vi.restoreAllMocks())

  const agents = () => [...document.querySelectorAll<HTMLElement>('[data-crew-agent]')]
  const press = (code: string) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code })
  const lead = { ...planner, model: 'opus', ctx: 55, tokens: 412_000 }
  let redraw = (_: SessionRow[]) => {}
  const draw = () => {
    hold.sessions = [lead, step]
    const hero = document.createElement('div')
    hero.dataset.pageBlock = 'hero'
    const slot = document.createElement('div')
    hero.append(slot)
    document.body.append(hero)
    const page = () => (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <CrewSlot.Provider value={slot}>
          <Crew scope={{ kind: 'task', key: 'AB-1' }} />
        </CrewSlot.Provider>
        <button>outside</button>
      </LayoutContext.Provider>
    )
    const { rerender } = render(page())
    redraw = sessions => {
      hold.sessions = sessions
      rerender(page())
    }
    const root = document.querySelector<HTMLElement>('[data-page-block="crew"]') ?? document.body
    root.tabIndex = -1
    root.focus()
    return root
  }
  afterEach(() => document.querySelectorAll('[data-page-block="hero"]').forEach(h => h.remove()))
  const framed = () => (document.activeElement instanceof HTMLElement ? document.activeElement.dataset.pageBlock : null)

  it('walks the agents with the arrows, showing the facts of each, and opens its card on a press', async () => {
    draw()
    const [first, second] = agents()
    first.getBoundingClientRect = () => new DOMRect(0, 0, 90, 20)
    second.getBoundingClientRect = () => new DOMRect(200, 0, 90, 20)
    act(() => first.focus())
    const card = await screen.findByRole('tooltip')
    const facts = () => [...card.querySelectorAll('dt')].map(t => [t.textContent, t.nextElementSibling?.textContent])
    expect(facts()).toEqual([
      ['role', 'Planner'],
      ['state', 'asleep'],
      ['feature', 'tasks'],
      ['model', 'opus'],
      ['tokens', '412k'],
      ['context', '55%'],
    ])
    expect(screen.queryByRole('menu')).toBeNull()
    press('ArrowRight')
    press('ArrowRight')
    expect(document.activeElement).toBe(second)
    expect(screen.getByRole('tooltip').textContent).not.toContain('opus')
    press('ArrowUp')
    expect(document.activeElement).toBe(second)
    press('ArrowLeft')
    expect(document.activeElement).toBe(first)
    fireEvent.click(first)
    expect(await screen.findByRole('menu')).toBeTruthy()
  })

  it('leaves the arrows on the frame to the page and answers Space with no action', () => {
    const root = draw()
    onTestFinished(watchKeys(() => true))
    const Echo = () => <output>{useKeyEcho()?.text}</output>
    const echo = render(<Echo />)
    expect([press('ArrowDown'), press('ArrowRight')]).toEqual([true, true])
    expect(document.activeElement).toBe(root)
    let kept = true
    act(() => {
      kept = press('Space')
    })
    expect(kept).toBe(false)
    expect(echo.container.textContent).toBe('no action here')
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('steps a card with a held arrow and names Enter on an armed Stop', async () => {
    draw()
    act(() => agents()[0].focus())
    fireEvent.click(agents()[0])
    const card = await screen.findByRole('menu')
    for (let n = 0; n < 2; n++) fireEvent.keyDown(card, { key: 'ArrowDown', code: 'ArrowDown', repeat: true })
    fireEvent.keyDown(card, { key: 'Enter', code: 'Enter' })
    expect(within(card).getByText('⏎ again')).toBeTruthy()
    expect(runMock).not.toHaveBeenCalled()
  })

  it.each([
    ['its button', false],
    ['its open card', true],
  ])('frames the crew when the agent ends with the focus on %s, and its namesake opens nothing', async (_, open) => {
    draw()
    act(() => agents()[0].focus())
    if (open) {
      fireEvent.click(agents()[0])
      await screen.findByRole('menu')
    }
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView').mockClear()
    redraw([step])
    await waitFor(() => expect(framed()).toBe('crew'))
    expect(scroll).not.toHaveBeenCalled()
    redraw([lead, step])
    expect(screen.queryByRole('menu')).toBeNull()
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it.each([
    ['an agent', 'agent'],
    ['the frame', ''],
  ])('frames the hero when the last agent leaves with the focus on %s', async (_, code) => {
    draw()
    if (code === 'agent') act(() => agents()[0].focus())
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView').mockClear()
    redraw([])
    await waitFor(() => expect(framed()).toBe('hero'))
    expect(scroll).not.toHaveBeenCalled()
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('leaves the focus on a control outside when the agent ends', () => {
    draw()
    act(() => agents()[0].focus())
    const outside = screen.getByRole('button', { name: 'outside' })
    outside.focus()
    redraw([step])
    expect(document.activeElement).toBe(outside)
  })

  const folded = (n: number) => {
    hold.sessions = Array.from({ length: n }, (_, i) => session('s' + i, 'step', { task: 'AB-1' }))
    return (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded: true }}>
          <CrewSlot.Provider value={document.body}>
            <Crew scope={{ kind: 'task', key: 'AB-1' }} />
          </CrewSlot.Provider>
        </HeroBand.Provider>
      </LayoutContext.Provider>
    )
  }

  it('opens every agent of a folded hero from its +N and from Space on the frame', async () => {
    render(folded(6))
    const panel = () => document.querySelector<HTMLElement>('[data-hero-panel="crew"]')
    const heads = () => [...(panel()?.querySelectorAll<HTMLElement>('[data-crew-agent]') ?? [])]
    onTestFinished(stubLayout())
    act(() => agents()[0].focus())
    press('ArrowDown')
    press('ArrowDown')
    const more = document.activeElement
    expect(more?.matches('[data-crew-more]')).toBe(true)
    if (more) fireEvent.click(more)
    expect(heads()).toHaveLength(6)
    const walked = [0, 1, 2, 3, 4, 5].map(n => {
      const on = heads().findIndex(t => t === document.activeElement)
      if (n < 5) press('ArrowDown')
      return on
    })
    expect(walked).toEqual([0, 1, 2, 3, 4, 5])
    press('Escape')
    expect(panel()).toBeNull()
    expect(document.activeElement).toBe(more)

    frameBlock('crew')
    press('Space')
    fireEvent.keyDown(await screen.findByRole('menu', { name: 'Crew' }), { key: 'Enter', code: 'Enter' })
    expect(heads()[0]).toBe(document.activeElement)
    press('KeyZ')
    expect(panel()).toBeNull()
    expect(framed()).toBe('crew')
  })

  it('walks the panel by what stands on each side', () => {
    render(folded(8))
    const more = document.querySelector<HTMLElement>('[data-crew-more]')
    if (more) fireEvent.click(more)
    const heads = [...document.querySelectorAll<HTMLElement>('[data-hero-panel="crew"] [data-crew-agent]')]
    expect(heads).toHaveLength(8)
    const widths = [180, 20, 90, 30, 170, 60, 190, 40]
    heads.forEach((t, i) => {
      const box = new DOMRect((i % 3) * 200, Math.floor(i / 3) * 80, widths[i], 20)
      vi.spyOn(t, 'getBoundingClientRect').mockReturnValue(box)
    })
    const walk = (from: number, ...codes: string[]) => {
      heads[from].focus()
      return codes.map(code => (press(code), heads.findIndex(t => t === document.activeElement)))
    }
    expect(walk(0, 'ArrowUp', 'ArrowDown', 'ArrowDown', 'ArrowDown')).toEqual([0, 3, 6, 6])
    expect(walk(2, 'ArrowDown', 'ArrowDown', 'ArrowUp', 'ArrowUp')).toEqual([5, 5, 2, 2])
    expect(walk(2, 'ArrowRight', 'ArrowLeft')).toEqual([2, 1])
  })

  it.each([
    [1280, 2],
    [1488, 4],
    [1728, 6],
  ])('draws heads and a +N in a folded hero, at %i px', (width, heads) => {
    const { innerWidth } = globalThis
    Reflect.set(globalThis, 'innerWidth', width)
    const { rerender } = render(folded(9))
    const block = () => document.querySelector('[data-page-block="crew"]')
    expect(agents()).toHaveLength(heads)
    expect(screen.getByText('+' + (9 - heads)).title.split('\n')).toHaveLength(9 - heads)
    rerender(folded(0))
    expect(block()).toBeNull()
    Reflect.set(globalThis, 'innerWidth', innerWidth)
  })

  it('marks no block outside a hero band', () => {
    hold.sessions = [planner]
    render(<Crew scope={{ kind: 'task', key: 'AB-1' }} />)
    expect(document.querySelector('[data-page-block]')).toBeNull()
  })
})
