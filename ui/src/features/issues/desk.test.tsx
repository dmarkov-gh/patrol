import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { IssueDesk } from './desk'
import { issueViews, landingOf } from './desk-rows'
import { BoardFixture, PanelContext } from '../../sdk'
import { testBoard } from '../../sdk/testing'

import type { IssueView } from './desk-rows'
import type { PatrolPull } from './issues'
import type { Ask, Board, IssueRow, ItemView, Proposal } from '../../sdk'

const answerOf = (url: string) => {
  if (url.includes('/docs/')) return '[]'
  if (url.includes('/banter')) return '{"entries":[],"total":0,"window":0}'
  return '{"ok":true}'
}
const sent = vi.fn((url: string, _init?: RequestInit) => Promise.resolve(new Response(answerOf(url))))
const writes = () => sent.mock.calls.filter(([, init]) => init?.method === 'POST')
const answers = (ask: number) =>
  writes()
    .filter(([url]) => url === '/patrol/api/ask/' + ask)
    .flatMap(([, init]) => (init?.body instanceof URLSearchParams ? [init.body] : []))
const keysTo = (ask: number) => answers(ask).map(body => body.get('key'))

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  Reflect.set(globalThis, 'innerWidth', 1280)
  vi.stubGlobal('fetch', sent)
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vi.unstubAllGlobals()
})

const press = (code: string, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, ...more })
const enter = (more: KeyboardEventInit = {}) => press('Enter', { key: 'Enter', ...more })
// Into the record, then its main action.
const enterMain = () => {
  enter()
  enter()
}
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
const menu = () => screen.queryByRole('menu')
const footer = () => screen.getByRole('contentinfo')
const said = () => within(footer()).getByRole('status').textContent
// The keys the footer names for Enter.
const onEnter = () => /⏎(.*?)←?↑↓/.exec(footer().textContent)?.[1]

const NOW = Math.floor(Date.now() / 1000)

const REWORK = { key: 'Rework', label: 'Send it back', action: 'reply' }
const LAND: Ask['options'] = [
  { key: 'Land', label: 'Land the change as it is', action: 'land' },
  {
    key: 'Land and reload',
    label: 'Reload patrol right after the land',
    action: 'land',
    switch: true,
    on: true,
    required: false,
  },
  REWORK,
  { key: 'Drop', label: 'close the issue', action: 'drop' },
]
const MOCKUP: Ask['options'] = [{ key: 'Approve', label: 'Go on as drawn', action: 'approve' }, REWORK]

const askOf = (id: number, options: Ask['options'], question = 'What now?'): Ask => ({
  id,
  item: 0,
  at: NOW,
  question,
  options,
})

type State = ItemView['state'] & IssueRow['state']

function issue(id: number, state: State, over: Partial<IssueRow> = {}, flow: Partial<ItemView> = {}): IssueRow {
  return {
    id,
    category: 'friction',
    text: 'Issue ' + id,
    source: 'user',
    size: 'S',
    age: '1h',
    at: NOW - id,
    state,
    ...over,
    flow: {
      id,
      created: NOW,
      updated: NOW,
      kind: 'issue',
      category: 'friction',
      origin: 'user',
      title: 'Issue ' + id,
      state,
      waiting: {},
      shape: { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' },
      files: [],
      attempt: 1,
      column: 'work',
      steps: [],
      ...flow,
    },
  }
}

const asking = (id: number, ask: Ask, flow: Partial<ItemView> = {}) => issue(id, 'asking', { ask }, flow)

const PULL: PatrolPull = {
  number: 7,
  title: 'Fix the clock',
  url: 'https://github.example/pull/7',
  author: 'alice',
  state: 'open',
  check: '',
  take: true,
}

const board = (issues: IssueRow[], over: Partial<Board> = {}): Board =>
  testBoard({ ...over, steward: { issues, cards: issues.flatMap(i => (i.flow ? [i.flow] : [])) } })

const desk = (b: Board) => (
  <BoardFixture.Provider value={b}>
    <IssueDesk q="" setQ={() => {}} />
  </BoardFixture.Provider>
)

describe('the issue views', () => {
  const linked: PatrolPull = { ...PULL, number: 8, take: false, issue: 2, state: 'asking' }
  const b = board(
    [
      asking(1, askOf(10, MOCKUP)),
      issue(2, 'working'),
      issue(3, 'new'),
      issue(4, 'done', { closed_at: NOW }),
      issue(5, 'working'),
      issue(
        6,
        'landed',
        {},
        { actions: [{ id: 1, at: NOW, text: 'See it', state: 'open', bind: 'after:land', agent: 'guard', due: NOW }] },
      ),
      issue(9, 'landed'),
    ],
    {
      patrol_pulls: [PULL, linked],
      moves: [
        { id: 50, at: NOW, kind: 'action', sender: 'coder', text: 'Run it', item: 5, item_kind: 'issue' },
        { id: 51, at: NOW, kind: 'action', sender: 'steward', text: 'See it', item: 9, item_kind: 'issue' },
      ],
    },
  )
  const views = issueViews(b, '')
  const refs = (view: IssueView) => Object.fromEntries(views[view].groups.map(g => [g.id, g.rows.map(r => r.ref)]))

  it('hold their groups', () => {
    expect(refs('open')).toEqual({
      yours: ['#1', '#9', '#5'],
      work: ['#2'],
      queued: ['#3'],
      landed: ['#6'],
      pulls: ['#7', '#8'],
    })
    expect(refs('closed')).toEqual({ closed: ['#4'] })
    expect(views.open.groups.find(g => g.id === 'landed')?.rows[0]).toMatchObject({ state: 'guard', due: NOW })
  })

  it('count a pull request with an issue of its own once, and none as waiting for the user', () => {
    expect(views.open).toMatchObject({ total: 7, yours: 3 })
  })

  it.each([
    ['steward-pulls', { view: 'open', flash: 'steward-pulls' }],
    ['st-board-closed', { view: 'closed', flash: 'st-board-closed' }],
    ['st-board-queued-row-3', { view: 'open', key: 'issue:3', flash: 'st-board-queued' }],
    ['st-board-queued-row-4', { view: 'closed', key: 'issue:4', flash: 'st-board-closed' }],
    ['no-such', undefined],
  ])('land a link to %s', (anchor, want) => expect(landingOf(b, anchor)).toEqual(want))
})

describe('an issue’s question', () => {
  it('opens on Enter, and a quick second Enter sends nothing', () => {
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      render(desk(board([asking(1, askOf(11, MOCKUP, 'Is it right?')), asking(2, askOf(12, MOCKUP))])))
      expect(onEnter()).toBe('open')
      enter()
      expect([onEnter(), menu()]).toEqual(['Answer', null])
      enter()
      expect(menu()?.textContent).toContain('Is it right?')
      expect(menu()?.querySelector('[role="menuitem"]')?.textContent).toContain('Approve')
      vi.advanceTimersByTime(450)
      enter()
      expect(menu()).toBeTruthy()
      expect(writes()).toEqual([])
      vi.advanceTimersByTime(600)
      enter()
      expect(menu()).toBeNull()
      expect(keysTo(11)).toEqual(['Approve'])
      enter()
      expect(said()).toBe('Answer sent')
      expect(writes()).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('is behind the now tab on the others, as the footer says', () => {
    render(desk(board([asking(1, askOf(20, MOCKUP))])))
    press('KeyV')
    enter()
    expect(onEnter()).toBe('now tab')
    enter()
    expect(menu()).toBeNull()
    expect(onEnter()).toBe('Answer')
    enter()
    expect(menu()).toBeTruthy()
  })

  it('gives an old menu’s choice to no new question with the same text', () => {
    const { rerender } = render(desk(board([asking(1, askOf(13, MOCKUP))])))
    enterMain()
    rerender(desk(board([asking(1, askOf(14, MOCKUP))])))
    press('KeyA', { key: 'a' })
    expect(menu()).toBeNull()
    expect(writes()).toEqual([])
    expect(said()).toBe('The question has gone')
  })

  it.each([
    ['as it stands', false, 'Land it on main and reload patrol?', 'Land and reload'],
    ['with the reload turned off', true, 'Land it on main?', 'Land'],
  ])('lands on the second press %s', async (_, turn, confirm, key) => {
    const ask = askOf(turn ? 16 : 15, LAND)
    render(<PanelContext.Provider value={false}>{desk(board([asking(1, ask)]))}</PanelContext.Provider>)
    if (turn) fireEvent.click(screen.getByRole('switch', { name: 'reload' }))
    document.querySelector<HTMLElement>('[data-desk-row][aria-current]')?.focus()
    enterMain()
    expect([...(menu()?.querySelectorAll('[role="menuitem"]') ?? [])]).toHaveLength(4)
    press('KeyA', { key: 'a' })
    expect(menu()?.textContent).toContain(confirm)
    expect(menu()?.querySelector('[role="menuitem"].armed')).toBeTruthy()
    expect(writes()).toEqual([])
    press('KeyA', { key: 'a' })
    await waitFor(() => expect(keysTo(ask.id)).toEqual([key]))
  })

  it('disarms Land when the reload is turned, and sends the new way after its own second press', () => {
    render(<PanelContext.Provider value={false}>{desk(board([asking(1, askOf(21, LAND))]))}</PanelContext.Provider>)
    const land = () => within(screen.getByLabelText('Desk')).getByRole('button', { name: /^(Land|Confirm: Land)/ })
    // The split wrapper shows the armed look for both halves.
    const striped = () => !!land().parentElement?.classList.contains('armed')
    expect(striped()).toBe(false)
    fireEvent.click(land())
    expect(striped()).toBe(true)
    expect(land().getAttribute('aria-label')).toBe('Confirm: Land it on main and reload patrol?')
    fireEvent.click(screen.getByRole('switch', { name: 'reload' }))
    fireEvent.click(land())
    expect(writes()).toEqual([])
    expect(land().getAttribute('aria-label')).toBe('Confirm: Land it on main?')
    fireEvent.click(land())
    expect(keysTo(21)).toEqual(['Land'])
  })

  it('accepts a pull request on the second press of its button', () => {
    const accept: Ask['options'] = [{ key: 'Accept', label: 'Merge the pull request', action: 'approve' }, REWORK]
    render(desk(board([asking(1, askOf(17, accept))])))
    const button = () => within(screen.getByLabelText('Desk')).getByRole('button', { name: /Accept/ })
    fireEvent.click(button())
    expect(button().getAttribute('aria-label')).toBe('Confirm: Accept the pull request?')
    expect(writes()).toEqual([])
    fireEvent.click(button())
    expect(keysTo(17)).toEqual(['Accept'])
  })

  it('takes a draft only with the reply, and says why of the others', async () => {
    render(desk(board([asking(1, askOf(18, LAND))])))
    fireEvent.change(screen.getByRole('textbox', { name: /^Write to/ }), { target: { value: 'rename it' } })
    expect(screen.getByText(/^Land, Drop: takes no comment/)).toBeTruthy()
    document.querySelector<HTMLElement>('[data-desk-row][aria-current]')?.focus()
    enterMain()
    const land = within(menu() ?? document.body).getByRole('menuitem', { name: /^Land/ })
    expect(land.getAttribute('aria-disabled')).toBe('true')
    press('KeyA', { key: 'a' })
    expect(said()).toContain('takes no comment')
    expect(writes()).toEqual([])
    press('KeyB', { key: 'b' })
    await waitFor(() => expect(keysTo(18)).toEqual(['Rework']))
    expect(answers(18)[0].get('text')).toBe('rename it')
  })

  it('offers no Enter while the designer’s chat holds it, and says why', () => {
    render(desk(board([asking(1, askOf(19, MOCKUP), { sketch: 'open' })])))
    enter()
    expect(onEnter()).toBeUndefined()
    expect(screen.getByText(/^The designer's chat on this issue is open/, { selector: 'p' })).toBeTruthy()
    enter()
    expect(menu()).toBeNull()
    expect(said()).toContain("The designer's chat on this issue is open")
    press('Escape', { key: 'Escape' })
    press('Space')
    const [first] = within(menu() ?? document.body).getAllByRole('menuitem')
    expect(first.textContent).toContain('Answer')
    expect(first.getAttribute('aria-disabled')).toBe('true')
    expect(writes()).toEqual([])
  })
})

describe('Enter on an issue with no question', () => {
  const FILE: Proposal = {
    id: 90,
    owner: 'issue:2',
    author: '#2',
    target: 'git',
    repo: 'patrol',
    path: 'config.yml',
    why: 'a new key',
    state: 'open',
    at: NOW,
    current: '',
  }

  it('goes to the field of a step’s question and presses no other block’s button', async () => {
    const b = board([issue(2, 'working')], {
      proposals: [FILE],
      moves: [{ id: 20, at: NOW, kind: 'action', sender: 'coder', text: 'Which port?', item: 2, item_kind: 'issue' }],
    })
    render(desk(b))
    enter()
    expect(onEnter()).toBe('Reply')
    enter()
    await waitFor(() => expect(document.activeElement?.closest('[data-ask]')?.getAttribute('data-ask')).toBe('step-20'))
    expect(writes()).toEqual([])
  })

  it('says why a file cannot be applied', () => {
    render(desk(board([issue(2, 'working')], { proposals: [{ ...FILE, error: 'the file has moved' }] })))
    enter()
    expect(onEnter()).toBeUndefined()
    enter()
    expect(said()).toBe('the file has moved')
    expect(writes()).toEqual([])
  })

  it('opens the page of one that waits for another, and lifts no wait', () => {
    const open = vi.spyOn(globalThis, 'open').mockReturnValue(null)
    render(desk(board([issue(2, 'new', {}, { state: 'waiting', waiting: { reason: 'dep', ref: '9' } })])))
    enter()
    expect(onEnter()).toBe('Open details')
    enter()
    expect(open.mock.calls.map(([url]) => url)).toEqual(['#/issues/issue/2'])
    expect(writes()).toEqual([])
    open.mockRestore()
  })

  it.each([
    ['busy', /^Sketch: The designer has another run open/],
    ['open', /^Sketch: The designer's chat on this issue is open/],
  ])('says beside the buttons why Sketch is off while the designer is %s', (sketch, why) => {
    render(desk(board([issue(2, 'working', {}, { sketch })])))
    expect(screen.getByText(why, { selector: 'p' })).toBeTruthy()
  })

  it('lists a stuck issue the steward asked in its comments as yours, and answers it on Enter', async () => {
    const said = (id: number, author: 'steward' | 'user') => ({ id, item: 2, at: NOW, author, body: 'Which one?' })
    const stuck = (...comments: ReturnType<typeof said>[]) =>
      board([
        issue(
          2,
          'working',
          {},
          {
            held: 'user comment',
            comments,
            trail: [
              { id: 1, attempt: 1, step: 'code', round: 1, role: 'coder', started: 10, ended: 15, result: 'failed' },
            ],
          },
        ),
      ])
    const groups = (b: Board) =>
      Object.fromEntries(issueViews(b, '').open.groups.map(g => [g.id, g.rows.map(r => [r.ref, r.state])]))
    const asked = stuck(said(1, 'steward'))
    expect(groups(asked)).toMatchObject({ yours: [['#2', 'asks you']], work: [], queued: [] })
    expect(issueViews(asked, '').open.yours).toBe(1)
    expect(groups(stuck(said(1, 'steward'), said(2, 'user'))).yours).toEqual([])

    render(desk(asked))
    enter()
    expect(onEnter()).toBe('Answer')
    enter()
    await waitFor(() => expect(document.activeElement?.closest('[data-page-block="activity"]')).toBeTruthy())
    expect(document.activeElement?.tagName).toBe('TEXTAREA')
    expect(writes()).toEqual([])
  })

  it('says why Start is off', () => {
    render(desk(board([issue(2, 'new', {}, { state: 'groomed', held_for: [9] })])))
    enter()
    expect(onEnter()).toBeUndefined()
    enter()
    expect(said()).toContain('#9')
    expect(writes()).toEqual([])
  })
})

describe('the note of a step act', () => {
  const failed = (id: number) =>
    issue(
      id,
      'working',
      {},
      {
        trail: [{ id: 1, attempt: 1, step: 'code', round: 1, role: 'coder', started: 10, ended: 15, result: 'failed' }],
      },
    )
  const comment = () => screen.getByLabelText('Comment to retry code')
  const sentTo = (cmd: string): unknown[] =>
    writes()
      .filter(([url]) => url === '/patrol/' + cmd)
      .map(([, init]) => init?.body instanceof URLSearchParams && JSON.parse(init.body.get('args') ?? ''))

  it('sends nothing on a quick second or a held Enter, and once on one after the pause', () => {
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      render(desk(board([failed(2)])))
      enter()
      expect(onEnter()).toBe('Retry code')
      enter()
      expect(document.activeElement).toBe(comment())
      enter()
      vi.advanceTimersByTime(450)
      enter()
      vi.advanceTimersByTime(600)
      enter({ repeat: true })
      expect(writes()).toEqual([])
      enter()
      enter()
      expect(sentTo('issue-retry')).toEqual([{ id: 2, step: 'code' }])
    } finally {
      vi.useRealTimers()
    }
  })

  it('sends a typed text at once', () => {
    render(desk(board([failed(2)])))
    enterMain()
    fireEvent.change(comment(), { target: { value: 'the port is free' } })
    enter()
    expect(sentTo('issue-retry')).toEqual([{ id: 2, step: 'code', note: 'the port is free' }])
  })

  it('keeps the focus after a pick in the record’s more menu, and closes as wontfix on the second Enter', async () => {
    render(desk(board([failed(2)])))
    const more = screen.getByRole('button', { name: 'More' })
    more.focus()
    fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
    const rows = () => [...document.querySelectorAll('[data-radix-collection-item]')]
    const close = () => rows().find(x => x.textContent === 'Close as wontfix')
    await waitFor(() => expect(close()).toBeTruthy())
    fireEvent.click(close() ?? document.body)
    const reason = await screen.findByLabelText('Reason to close as wontfix')
    await waitFor(() => expect(rows()).toEqual([]))
    // Radix gives the focus back on a timer of its own.
    await new Promise(done => setTimeout(done))
    expect(document.activeElement).toBe(reason)
    fireEvent.change(reason, { target: { value: 'not needed' } })
    enter()
    expect(screen.getByRole('button', { name: 'Confirm: Close it as wontfix?' })).toBeTruthy()
    expect(writes()).toEqual([])
    enter()
    expect(sentTo('issue-close')).toEqual([{ id: 2, text: 'not needed' }])
  })
})

describe('a board that moves under the pick', () => {
  it('closes an open Sketch instead of moving it to the next issue', async () => {
    const sketched = (id: number) => issue(id, 'working', {}, { sketch: 'due' })
    const both = board([sketched(2), sketched(3)])
    const { rerender } = render(desk(both))
    expect(picked()).toBe('issue:2')
    const launch = () => document.querySelector('[aria-label="Sketch launch"]')
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Sketch' }), { button: 0, ctrlKey: false })
    await waitFor(() => expect(launch()).toBeTruthy())
    rerender(desk(board([sketched(3)])))
    expect(picked()).toBe('issue:3')
    await waitFor(() => expect(launch()).toBeNull())
    rerender(desk(both))
    fireEvent.click(document.querySelector('[data-desk-row="issue:2"]') ?? document.body)
    expect(picked()).toBe('issue:2')
    expect(launch()).toBeNull()
    expect(writes()).toEqual([])
  })

  it('offers the step question still open, and none once all are answered', async () => {
    const ask = (id: number) =>
      ({ id, at: NOW, kind: 'action', sender: 'coder', text: 'Ask ' + id, item: 2, item_kind: 'issue' }) as const
    render(desk(board([issue(2, 'working')], { moves: [ask(41), ask(42)] })))
    const field = (id: number) => screen.getByLabelText('Reply to ask ' + id)
    const reply = async (id: number) => {
      fireEvent.change(field(id), { target: { value: 'yes' } })
      fireEvent.keyDown(field(id), { key: 'Enter' })
      await waitFor(() => expect(field(id)).toHaveProperty('readOnly', true))
    }
    await reply(41)
    enter()
    expect(onEnter()).toBe('Reply')
    press('Enter', { key: 'Enter' })
    expect(document.activeElement).toBe(field(42))
    await reply(42)
    await waitFor(() => expect(onEnter()).toBeUndefined())
    fireEvent.keyDown(document.body, { code: 'Enter', key: 'Enter' })
    expect(said()).toBe('Answer sent')
    expect(sent.mock.calls.filter(([url]) => url === '/patrol/area-ask')).toHaveLength(2)
  })
})

describe('the deputy view', () => {
  const deputy: NonNullable<Board['deputy']> = {
    level: '1',
    levels: ['off', '1', '2'].map(level => ({ level, does: 'Does ' + level })),
    left: [{ id: 41, ask: 6, item: 2, title: 'Two', act: 'answer', why: 'the mockup is above level 1', at: NOW }],
    standing: [{ id: 21, decision: 'Ask me first', at: NOW }],
    today_tokens: 0,
  }
  const page = (over: Partial<typeof deputy> = {}) =>
    render(desk(board([issue(2, 'working')], { deputy: { ...deputy, ...over } })))
  const bodies = () =>
    writes().map(([url, init]): [string, unknown] => [
      url,
      init?.body instanceof URLSearchParams && JSON.parse(init.body.get('args') ?? ''),
    ])
  const jumpTo = (key: string) => {
    for (let n = 0; n < 20 && picked() !== key; n++) press('ArrowDown')
    expect(picked()).toBe(key)
  }

  it('opens on p at what is left to the user, whose reason it says, and Enter leads to the issue', () => {
    page()
    press('KeyP')
    expect(picked()).toBe('left:6')
    expect(screen.getByText('Left to you: the mockup is above level 1')).toBeTruthy()
    enterMain()
    expect(picked()).toBe('issue:2')
  })

  it('keeps its tab in the row while other views fold', () => {
    const size = (name: string, value: number) =>
      Object.defineProperty(HTMLElement.prototype, name, { configurable: true, get: () => value })
    size('offsetWidth', 100)
    size('clientWidth', 400)
    try {
      page()
      const tabs = [...screen.getByRole('group', { name: 'Views' }).querySelectorAll('[data-tab]')]
      expect(tabs.map(t => t.hasAttribute('inert'))).toEqual([false, true, true, false])
      expect(tabs[3].textContent).toContain('deputy')
      expect(tabs[3].textContent).not.toMatch(/\d/)
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, 'offsetWidth')
      Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth')
    }
  })

  it('turns the level off on one Enter and up on the second', async () => {
    page()
    press('KeyP')
    press('KeyJ', { shiftKey: true })
    expect(picked()).toBe('level:off')
    const inList = () => waitFor(() => expect(document.activeElement?.getAttribute('data-desk-row')).toBe('level:off'))
    await inList()
    enterMain()
    await waitFor(() => expect(bodies()).toEqual([['/patrol/deputy', { level: 'off' }]]))
    press('Escape', { key: 'Escape' })
    await inList()
    jumpTo('level:2')
    enterMain()
    expect(writes()).toHaveLength(1)
    enter()
    await waitFor(() => expect(bodies().at(1)).toEqual(['/patrol/deputy', { level: '2' }]))
  })

  it('adds a rule on n and deletes it on the second x', async () => {
    page()
    const foot = () => document.querySelector('[data-desk] footer')?.textContent
    press('KeyP')
    expect(document.getElementById('steward-deputy-standing')?.textContent).toContain('nadd')
    press('KeyN')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TEXTAREA'))
    await waitFor(() => expect(foot()).toBe('#2⏎addsescleaves'))
    if (document.activeElement) fireEvent.change(document.activeElement, { target: { value: 'No land on Friday' } })
    enter()
    await waitFor(() => expect(bodies()).toEqual([['/patrol/deputy-standing-add', { text: 'No land on Friday' }]]))
    await waitFor(() => expect(document.querySelector('[data-deputy-form]')).toBeNull())
    jumpTo('standing:21')
    press('KeyX')
    expect(writes()).toHaveLength(1)
    press('KeyX')
    await waitFor(() => expect(bodies().at(1)).toEqual(['/patrol/deputy-standing-drop', { id: 21 }]))
    press('KeyN')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TEXTAREA'))
    press('Escape', { key: 'Escape' })
    expect(document.querySelector('[data-deputy-form]')).toBeNull()
    expect(foot()).toContain('actions')
  })

  it('walks two records of one issue told at one time', () => {
    const idle = { item: 2, title: 'Two', act: 'idle', at: NOW }
    page({
      left: [51, 52].map(id => ({ ...idle, id, why: `comment ${id} has no answer` })),
      decisions: [51, 52].map(id => ({ ...idle, id, outcome: 'left' })),
    })
    press('KeyP')
    const seen = [picked()]
    for (let n = 0; n < 7; n++) {
      press('ArrowDown')
      seen.push(picked())
    }
    expect(seen).toEqual([
      'left:record-51',
      'left:record-52',
      'level:off',
      'level:1',
      'level:2',
      'standing:21',
      'decision:record-51',
      'decision:record-52',
    ])
  })

  it('lands a link to a group on it, and one to a removed group on the first row', () => {
    const b = board([], { deputy })
    const first = { view: 'deputy', key: 'left:6', flash: 'steward-deputy-left' }
    expect(landingOf(b, 'steward-deputy')).toEqual(first)
    expect(landingOf(b, 'steward-deputy-checks')).toEqual(first)
    expect(landingOf(b, 'steward-deputy-standing')).toMatchObject({ key: 'standing:21' })
  })
})

describe('the desk’s own keys', () => {
  it('takes a pull request on Enter', async () => {
    render(desk(board([], { patrol_pulls: [PULL] })))
    expect(picked()).toBe('pull:7')
    enterMain()
    await waitFor(() => expect(writes().map(([url]) => url)).toEqual(['/patrol/pull-take']))
  })

  it('opens the terminal of a step that has one, and leaves the page alone for one with none', async () => {
    const step = { name: 'item:2:coder:1', kind: 'step', state: 'running', item: 'issue' } as const
    const at = (call: boolean) => desk(board([issue(2, 'working')], { sessions: [{ ...step, call }] }))
    const { rerender } = render(at(true))
    press('KeyT')
    expect(said()).toBe('No terminal runs for it')
    expect(location.hash).toBe('')
    rerender(at(false))
    press('KeyT')
    await waitFor(() => expect(writes().map(([url]) => url)).toEqual(['/patrol/focus']))
  })

  it('draws a closed issue whose result has no lines', async () => {
    sent.mockImplementation(url =>
      Promise.resolve(
        new Response(
          url.endsWith('/docs/result')
            ? '[{"version":1,"at":1,"actor":"","body":{"subject":"Say the port","lines":null}}]'
            : answerOf(url),
        ),
      ),
    )
    render(desk(board([issue(4, 'done', { closed_at: NOW, note: 'abc1234' })])))
    press('BracketRight')
    expect(await screen.findByText('abc1234')).toBeTruthy()
    await waitFor(() => expect(screen.queryByRole('status', { name: /^Loading/ })).toBeNull())
    expect(screen.getByText('abc1234')).toBeTruthy()
    sent.mockImplementation(url => Promise.resolve(new Response(answerOf(url))))
  })

  it('shows a landed issue s changed note on its page', () => {
    render(desk(board([issue(6, 'landed', { changed_note: 'it reconnects' })])))
    expect(screen.getByText('it reconnects')).toBeTruthy()
  })

  it('walks the views and opens the new issue’s form', () => {
    render(desk(board([issue(2, 'working'), issue(4, 'done', { closed_at: NOW })])))
    expect(picked()).toBe('issue:2')
    press('BracketRight')
    expect(picked()).toBe('issue:4')
    press('BracketLeft')
    press('KeyN')
    expect(screen.getByRole('dialog', { name: 'New issue' })).toBeTruthy()
  })
})
