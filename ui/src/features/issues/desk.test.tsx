import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { IssueDesk } from './desk'
import { issueViews, landingOf } from './desk-rows'
import { BoardFixture, PanelContext } from '../../sdk'
import { testArea, testBoard } from '../../sdk/testing'

import type { IssueView } from './desk-rows'
import type { PatrolPull } from './issues'
import type { Ask, Board, IssueRow, ItemView, Proposal } from '../../sdk'

const answerOf = (url: string) => {
  if (url.includes('/docs/')) return '[]'
  if (url.endsWith('/diff')) return '{"patch":""}'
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
  vi.restoreAllMocks()
  sent.mockClear()
  vi.unstubAllGlobals()
})

const press = (code: string, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, ...more })
const enter = (more: KeyboardEventInit = {}) => press('Enter', { key: 'Enter', ...more })
const enterMain = () => [enter(), enter()]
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

it('lands a row anchor once the board brings its issue', async () => {
  onTestFinished(() => {
    cleanup()
    location.hash = ''
  })
  location.hash = '#/issues#st-board-row-41'
  const { rerender } = render(desk(board([issue(2, 'working')])))
  await waitFor(() => expect(picked()).toBe('issue:2'))
  expect(location.hash).toBe('#/issues#st-board-row-41')
  rerender(desk(board([issue(2, 'working'), issue(41, 'new')])))
  await waitFor(() => expect(picked()).toBe('issue:41'))
  expect(location.hash).toBe('#/issues')
})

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
    const closed = issueViews(b, '', true).open.groups
    expect(closed.map(g => [g.id, g.rows.map(r => r.ref)])).toEqual([['closed', ['#4']]])
    expect(views.open.groups.find(g => g.id === 'landed')?.rows[0]).toMatchObject({ state: 'guard', due: NOW })
  })

  it('count a pull request with an issue of its own once, and none as waiting for the user', () => {
    expect(views.open).toMatchObject({ total: 7, yours: 3 })
  })

  it.each([
    ['steward-pulls', { view: 'open', flash: 'steward-pulls' }],
    ['st-board', { view: 'open', flash: 'st-board' }],
    ['st-board-work', { view: 'open', key: 'issue:2', flash: 'st-board-work' }],
    ['st-board-closed', { view: 'open', mode: 'closed', key: 'issue:4', flash: 'st-board-closed' }],
    ['st-board-queued-row-9999', undefined],
    ['st-board-queued-row-3', { view: 'open', key: 'issue:3', flash: 'st-board-queued' }],
    ['st-board-queued-row-4', { view: 'open', mode: 'closed', key: 'issue:4', flash: 'st-board-closed' }],
    ['no-such', undefined],
  ])('land a link to %s', (anchor, want) => expect(landingOf(b, anchor)).toEqual(want))
})

it('draws the record of a planned check in the log with its schedule, next start and no wait', () => {
  const check = { kind: 'job', name: 'stuck', does: 'Looks for issues', every: '1h', at: NOW + 600, start: NOW - 60 }
  const leader = { role: 'steward', name: 'Steward', intake: true, slots: 4, used: 0, busy: 0, cards: [] }
  render(desk(board([], { leaders: [{ ...leader, next: [{ ...check, ended: NOW - 30 }] }] })))
  press('BracketRight')
  expect(document.querySelector('[data-desk-row="next:steward:job:stuck"]')?.textContent).toMatch(/^check.*last /)
  const record = document.querySelector('[data-desk-detail]')?.textContent
  expect(record).toContain('every 1h')
  expect(record).toContain('next in ')
  expect(record).toContain('Nothing here waits for you.')
})

it('marks the row and the record of an issue of a plan, which g opens, and leaves any other bare', () => {
  history.replaceState(null, '', '/#/issues')
  const plain = render(desk(board([issue(1, 'working', { source: 'area:guard' })])))
  expect(plain.container.querySelector('a[href*="/plans/"]')).toBeNull()
  press('KeyG', { key: 'g' })
  expect(location.hash).toBe('#/issues')
  plain.unmount()
  const { container } = render(desk(board([issue(1, 'working', { source: 'area:guard' }, { plan: 'pond 3' })])))
  expect(container.querySelector('[data-desk-row="issue:1"]')?.textContent).toContain('plan pond · 3')
  expect(container.querySelector('a[href="#/patrol/critters/guard/plans/pond"]')?.textContent).toBe('plan pond · 3')
  press('KeyG', { key: 'g' })
  expect(location.hash).toBe('#/patrol/critters/guard/plans/pond')
  history.replaceState(null, '', '/')
})

it('draws now or the activity, never both', () => {
  render(desk(board([issue(1, 'working', {}, { body: 'What it is about' })])))
  const feed = () => document.querySelector('[data-page-block="activity"]')
  const text = () => screen.queryByText('What it is about')
  expect([feed(), !!text()]).toEqual([null, true])
  press('KeyV')
  expect([!!feed(), text()]).toEqual([true, null])
  press('KeyV')
  expect([feed(), !!text()]).toEqual([null, true])
})

const GROOM = { cause: 'c', fix: [], done_when: ['the port is named', 'the log says it'], not_doing: [] }

it('draws what a waiting issue waits for, its text and when it is done, all unfolded', () => {
  const waits = { after: [9], body: 'The long story', docs: { groom: GROOM } }
  const { unmount } = render(desk(board([issue(2, 'new', {}, waits)])))
  const record = () => within(document.querySelector<HTMLElement>('[data-desk-body]') ?? document.body)
  expect(document.querySelector('[data-wait]')?.textContent).toBe('after #9')
  expect(record().getByRole('link', { name: '#9' })).toBeTruthy()
  expect(document.querySelector('[data-desk-row="issue:2"]')?.textContent).toContain('after #9')
  for (const words of ['The long story', 'the port is named', 'the log says it'])
    expect(record().getByText(words)).toBeTruthy()
  expect(record().queryByText('Filed')).toBeNull()
  unmount()
  render(desk(board([issue(2, 'new', {}, { body: 'Issue 2' })])))
  expect(document.querySelector('[data-desk-body] [data-fold]')).toBeNull()
})

it('draws a lean card’s text and done-when once the full record is here', async () => {
  const full = issue(4, 'done', { closed_at: NOW }, { body: 'The long story', docs: { groom: GROOM } })
  sent.mockImplementation(url =>
    Promise.resolve(new Response(url.endsWith('/issue/4') ? JSON.stringify(full.flow) : answerOf(url))),
  )
  onTestFinished(() => void sent.mockImplementation(url => Promise.resolve(new Response(answerOf(url)))))
  render(desk(board([issue(4, 'done', { closed_at: NOW }, { lean: true, steps: undefined })])))
  press('KeyE')
  expect(screen.queryByText('Done when')).toBeNull()
  expect(await screen.findByText('The long story')).toBeTruthy()
  expect(screen.getByText('the port is named')).toBeTruthy()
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

  it('stays the main action over a text and a groom, the groom left folded', () => {
    const groom = { cause: 'c', fix: [], done_when: ['done'], not_doing: [] }
    const docs = { groom }
    sent.mockImplementation(url =>
      Promise.resolve(
        new Response(
          url.endsWith('/docs/groom')
            ? JSON.stringify([{ version: 2, at: NOW, actor: 'lead', body: groom }])
            : answerOf(url),
        ),
      ),
    )
    onTestFinished(() => void sent.mockImplementation(url => Promise.resolve(new Response(answerOf(url)))))
    render(desk(board([asking(1, askOf(22, MOCKUP), { body: 'The long story', docs })])))
    enter()
    expect(onEnter()).toBe('Answer')
    expect(document.activeElement?.textContent).not.toContain('Groom')
    expect(screen.queryByText('Cause')).toBeNull()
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
    expect(land().parentElement?.classList.contains('t-done')).toBe(true)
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

  it('draws the step at work on now, and Enter opens its run', () => {
    const open = vi.spyOn(globalThis, 'open').mockReturnValue(null)
    const trail = [{ id: 5, attempt: 1, step: 'code', round: 1, role: 'coder', started: NOW }]
    const step = { name: 'item:2:coder:1', kind: 'step', state: 'running', item: 'issue' } as const
    render(desk(board([issue(2, 'working', {}, { trail })], { sessions: [step] })))
    expect(screen.getByRole('link', { name: 'Open run' })).toBeTruthy()
    enter()
    expect(onEnter()).toBe('Open run')
    enter()
    expect(open.mock.calls.map(([url]) => url)).toEqual(['#/issues/issue/2/now/run/5'])
    expect(writes()).toEqual([])
    open.mockRestore()
  })

  it('opens one on the second Enter from the diff tab, and reloads no diff', async () => {
    const open = vi.spyOn(globalThis, 'open').mockReturnValue(null)
    const b = board([issue(2, 'new', { note: 'abc1234' }, { state: 'waiting', waiting: { reason: 'dep', ref: '9' } })])
    render(desk(b))
    press('KeyD', { key: 'd' })
    const reads = () => sent.mock.calls.filter(([url]) => url.endsWith('/issue/2/diff')).length
    await screen.findByRole('button', { name: 'Reload the diff' })
    enter()
    expect(onEnter()).toBe('Open details')
    enter()
    expect(open.mock.calls.map(([url]) => url)).toEqual(['#/issues/issue/2'])
    expect(reads()).toBe(1)
    open.mockRestore()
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
  const jumpUp = (key: string) => {
    for (let n = 0; n < 20 && picked() !== key; n++) press('ArrowUp')
    expect(picked()).toBe(key)
  }

  const tab = () => within(screen.getByRole('group', { name: 'Views' })).getByRole('button', { name: /^deputy/ })
  const open = () => fireEvent.click(tab())

  it('marks the level rows and the group’s head in Roman', () => {
    page()
    open()
    expect(document.querySelector('[data-desk-row="level:2"]')?.textContent).toContain('II· Does 2')
    expect(screen.getByText('now I')).toBeTruthy()
    expect(screen.getAllByRole('heading', { name: /^Level/ })[0].textContent).toBe('Level')
  })

  it.each([
    [{ level: '1' }, 'deputyI'],
    [{ level: '2' }, 'deputyII'],
    [{ level: '3' }, 'deputyIII'],
    [{ level: 'off' }, 'deputy'],
    [{ level: '' }, 'deputy'],
  ])('marks the tab with the level of %o', (over, want) => {
    page(over)
    expect(tab().textContent).toBe(want)
  })

  it.each([
    ['the level that is on', {}, 'level:1'],
    ['off', { level: 'off' }, 'level:off'],
    ['the first row with none chosen', { level: '' }, 'level:off'],
  ])('picks %s on entry, by ] as by a click', (_, over, want) => {
    page(over)
    press('BracketLeft')
    expect(picked()).toBe(want)
    press('BracketRight')
    open()
    expect(picked()).toBe(want)
  })

  it('picks the level that is on as the desk opens on the kept deputy', () => {
    localStorage.setItem('patrol:desk:issues:view', '"deputy"')
    page()
    expect(picked()).toBe('level:1')
  })

  it.each(['log', 'deputy'])('keeps the view on e, n and h, and draws no Health, on %s', view => {
    render(desk(board([], { deputy, areas: [testArea('steward', { health: { figures: [], findings: [] } })] })))
    const views = within(screen.getByRole('group', { name: 'Views' }))
    fireEvent.click(views.getByRole('button', { name: new RegExp('^' + view) }))
    for (const code of ['KeyE', 'KeyN', 'KeyH']) press(code)
    expect(screen.queryByRole('button', { name: /^Health/ })).toBeNull()
    expect(views.getByRole('button', { name: new RegExp('^' + view) }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByRole('dialog', { name: 'New issue' })).toBeNull()
  })

  it('turns the level off on one Enter and up on the second', async () => {
    page()
    open()
    jumpUp('level:off')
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

  it('opens Instructions filtered to its rules on Enter', async () => {
    page()
    open()
    jumpTo('rules')
    await new Promise(requestAnimationFrame) // the desk's first focus comes a frame late
    enter()
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 200, 28))
    footer().getBoundingClientRect = () => new DOMRect(0, 700, 1000, 32)
    await waitFor(() => expect(document.querySelector('[data-cue="edge"][style*="border-width: 1.5px"]')).toBeTruthy())
    enter()
    expect(location.hash).toBe('#/patrol/instructions')
    location.hash = ''
    expect(localStorage.getItem('patrol:patrol:instructions:target-id')).toBe('"issues.deputy"')
  })

  it('walks a recheck and two records of one issue told at one time, the recheck leading to the issue', async () => {
    const idle = { item: 2, title: 'Two', act: 'idle', at: NOW }
    const row = { ...idle, answer: 'Land', answered: NOW, filed: 9 }
    const decisions = [51, 52].map(id => ({ ...idle, id, outcome: 'left' }))
    page({ decisions, recheck: { counted: 4, of: 10, checked: 1, wrong: 1, rows: [row] } })
    open()
    expect(document.getElementById('steward-deputy-checks')?.textContent).toContain('1 rechecked · 1 wrong')
    jumpTo('rules')
    for (const key of ['recheck:2', 'decision:record-51', 'decision:record-52']) {
      press('ArrowDown')
      expect(picked()).toBe(key)
    }
    jumpUp('recheck:2')
    expect(screen.getByRole('button', { name: /Go to #9/ })).toBeTruthy()
    enterMain()
    await waitFor(() => expect(picked()).toBe('issue:2'))
  })

  const summary = {
    id: 3,
    since: NOW - 10 * 3600,
    until: NOW - 3600,
    cause: 'return',
    at: NOW - 3600,
    opening: 'All is done.',
    lines: [{ section: 'waiting', items: [2], ask: 6, at: NOW, text: 'Your word is needed' }],
  }
  const mark = () => screen.queryByRole('img', { name: /^unread summary/ })

  it('marks the tab from any view, and reads the unread summary on e', async () => {
    page({ summaries: [summary] })
    expect(mark()?.textContent).toBe('1')
    open()
    jumpUp('summary:3')
    expect(screen.getByRole('article').textContent).toContain('All is done.')
    press('KeyE')
    await waitFor(() => expect(bodies()).toEqual([['/patrol/deputy-summary-read', { id: 3 }]]))
    expect(picked()).toBe('summary:3')
    press('ArrowDown')
    press('KeyE')
    expect(tab().getAttribute('aria-pressed')).toBe('true')
    expect(writes()).toHaveLength(1)
  })

  it('leads from a line of the summary to its issue', async () => {
    page({ summaries: [summary] })
    open()
    jumpUp('summary:3')
    fireEvent.click(within(screen.getByRole('article')).getByRole('link', { name: '#2' }))
    await waitFor(() => expect(picked()).toBe('issue:2'))
  })

  it('asks for a summary on s, in the deputy view alone, and says why none can be asked for', async () => {
    const { unmount } = page()
    press('KeyS')
    expect(writes()).toHaveLength(0)
    open()
    press('KeyS')
    await waitFor(() => expect(writes().map(([url]) => url)).toEqual(['/patrol/deputy-summary']))
    unmount()
    page({ summaries: [{ ...summary, read: true }], summary_off: 'nothing new since the last one' })
    expect(mark()).toBeNull()
    open()
    press('KeyS')
    expect(writes()).toHaveLength(1)
  })

  it('lands a link to the deputy on the level that is on', () => {
    const b = board([], { deputy: { ...deputy, summaries: [summary] } })
    const want = { view: 'deputy', key: 'level:1', flash: 'steward-deputy-level' }
    expect(landingOf(b, 'steward-deputy')).toEqual(want)
  })

  it('lands a link to a group on it, and one to a removed group on the first row', () => {
    const b = board([], { deputy })
    expect(landingOf(b, 'steward-deputy-standing')).toMatchObject({ key: 'level:off', flash: 'steward-deputy-level' })
    expect(landingOf(b, 'steward-deputy-rules')).toMatchObject({ key: 'rules' })
  })
})

describe('the desk’s own keys', () => {
  it('takes a pull request on Enter', async () => {
    render(desk(board([], { patrol_pulls: [PULL] })))
    expect(picked()).toBe('pull:7')
    enterMain()
    await waitFor(() => expect(writes().map(([url]) => url)).toEqual(['/patrol/pull-take']))
  })

  it('takes the picked issue’s question from the deputy on i, once, and says why there is none to take', async () => {
    const waits = { judge_wait: 'waits for a test' }
    const { unmount } = render(desk(board([asking(1, askOf(60, MOCKUP), waits)])))
    press('KeyI')
    press('KeyI')
    await waitFor(() => expect(writes().map(([url]) => url)).toEqual(['/patrol/deputy-mine']))
    expect(String(writes()[0][1]?.body)).toContain('60')
    unmount()
    render(desk(board([asking(2, askOf(61, MOCKUP))])))
    press('KeyI')
    expect(said()).toContain('No question')
    expect(writes()).toHaveLength(1)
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

  it('opens health on h in place of the record, every finding a link, and Esc brings the record back', async () => {
    const findings = [1, 2, 3, 4].map(n => ({ rule: 'retried-twice', subject: `#${n}`, since: NOW, text: `#${n}: x` }))
    render(desk(board([], { areas: [testArea('steward', { health: { figures: [], findings } })] })))
    const row = screen.getByRole('button', { name: /^Health/ })
    press('KeyH')
    await waitFor(() => expect(document.activeElement?.textContent).toBe('#1'))
    expect(screen.getByRole('link', { name: '#4' })).toBeTruthy()
    expect(row.getAttribute('aria-pressed')).toBe('true')
    press('Escape')
    expect(row.getAttribute('aria-pressed')).toBe('false')
    expect(screen.queryByRole('link', { name: '#4' })).toBeNull()
    // Back on the view it was opened over, it stays shut.
    press('KeyH')
    press('BracketRight')
    press('BracketLeft')
    expect(screen.getByRole('button', { name: /^Health/ }).getAttribute('aria-pressed')).toBe('false')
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
    press('KeyE')
    expect(await screen.findByText('abc1234')).toBeTruthy()
    await waitFor(() => expect(screen.queryByRole('status', { name: /^Loading/ })).toBeNull())
    expect(screen.getByText('abc1234')).toBeTruthy()
    sent.mockImplementation(url => Promise.resolve(new Response(answerOf(url))))
  })

  it('shows the changed note of a landed issue and of a closed one', () => {
    const noted = { changed_note: 'it reconnects', awaits_build: true }
    const landed = render(desk(board([issue(6, 'landed', noted)])))
    expect(screen.getByText('it reconnects')).toBeTruthy()
    landed.unmount()
    render(desk(board([issue(4, 'done', { ...noted, closed_at: NOW })])))
    press('KeyE')
    expect(screen.getByText('it reconnects')).toBeTruthy()
    expect(screen.queryByText('needs reload', { exact: false })).toBeNull()
  })

  it('widens by o and folds back by o and Esc, on the same row and address', async () => {
    const issues = [issue(2, 'working'), issue(3, 'working')]
    const { rerender } = render(desk(board(issues)))
    const spine = () => document.querySelector('[data-spine]')
    const inRecord = () => !!document.activeElement?.closest('[data-desk-detail]')
    const onRow = () => document.activeElement?.getAttribute('data-desk-row')
    const widen = [
      () => press('KeyO', { key: 'o' }),
      () => {
        press('Space')
        fireEvent.click(screen.getByRole('menuitem', { name: /Widen/ }))
      },
    ]
    const fold = [() => press('KeyO', { key: 'o' }), () => press('Escape', { key: 'Escape' })]
    const row = picked()
    for (const [n, by] of widen.entries()) {
      by()
      await waitFor(() => expect(inRecord() && !!spine()).toBe(true))
      expect(footer().textContent).toContain('ofold back')
      expect(location.hash).toBe('')
      fold[n]()
      await waitFor(() => expect(onRow()).toBe(row))
      expect(spine()).toBeNull()
      expect(picked()).toBe(row)
      expect(location.hash).toBe('')
    }
    // A link to the widened row brings the list back too.
    press('KeyO', { key: 'o' })
    await waitFor(() => expect(spine()).toBeTruthy())
    onTestFinished(() => void (location.hash = ''))
    location.hash = `#/issues#st-board-row-${row?.split(':')[1]}`
    await waitFor(() => expect(spine()).toBeNull())
    expect(picked()).toBe(row)
    press('KeyO', { key: 'o' })
    await waitFor(() => expect(spine()).toBeTruthy())
    rerender(desk(board(issues.filter(i => 'issue:' + i.id !== row))))
    await waitFor(() => expect(spine()).toBeNull())
  })

  it('walks the views and opens the new issue’s form', () => {
    render(desk(board([issue(2, 'working')], { patrol_pulls: [PULL] })))
    press('BracketRight')
    expect(picked()).toBeUndefined()
    press('BracketLeft')
    expect(picked()).toBe('issue:2')
    press('KeyN')
    expect(screen.getByRole('dialog', { name: 'New issue' })).toBeTruthy()
  })

  it('switches open and closed by e and its words, and to the mode that lists a linked issue', () => {
    const linked: PatrolPull = { ...PULL, take: false, issue: 4 }
    render(desk(board([issue(2, 'working'), issue(4, 'done', { closed_at: NOW })], { patrol_pulls: [linked] })))
    const tab = () => screen.getByRole('group', { name: 'Views' }).querySelector('[data-tab]')?.textContent
    const modes = () => screen.getByRole('group', { name: 'issues modes' })
    const word = (name: string) => within(modes()).getByRole('button', { name })
    const mode = () => within(modes()).getByRole('button', { pressed: true }).getAttribute('aria-label')
    expect([picked(), tab(), mode()]).toEqual(['issue:2', 'issues1', 'open'])
    press('KeyE')
    expect([picked(), tab(), mode()]).toEqual(['issue:4', 'issues1', 'closed'])
    press('BracketRight')
    expect(screen.queryByRole('group', { name: 'issues modes' })).toBeNull()
    press('BracketLeft')
    expect(picked()).toBe('issue:4')
    press('KeyE')
    expect([picked(), mode()]).toEqual(['issue:2', 'open'])
    fireEvent.click(word('closed'))
    expect(picked()).toBe('issue:4')
    fireEvent.click(word('open'))
    press('ArrowDown')
    expect(picked()).toBe('pull:7')
    enterMain()
    expect([picked(), mode()]).toEqual(['issue:4', 'closed'])
  })
})
