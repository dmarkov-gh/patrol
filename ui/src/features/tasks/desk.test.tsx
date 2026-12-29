import type { ContextType } from 'react'

import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { TaskDesk } from './desk'
import { deskViews, epicPanes, startable } from './desk-rows'
import { Foreman } from './foreman'
import { BoardFixture, mrAnchor, setFold, TaskFixture } from '../../sdk'
import { stubLayout, testArea, testBoard } from '../../sdk/testing'

import type { DeskView } from './desk-rows'
import type { EpicChildRow } from './epics'
import type { Board, ItemView, MRRow, PlannerAsk, ReleaseRow, RolloutRow, TaskRow } from '../../sdk'

const sent = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('{"ok":true}')))
const posts = (path: string) => sent.mock.calls.filter(([url]) => url.startsWith(path))
const argsOf = (init?: RequestInit) => (init?.body instanceof URLSearchParams ? init.body.get('args') : null)

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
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
// Into the record, then its main action.
const enterMain = () => {
  press('Enter', { key: 'Enter' })
  press('Enter', { key: 'Enter' })
}
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')

const NOW = Math.floor(Date.now() / 1000)
const ahead = (minutes: number) => NOW + minutes * 60

const row = (key: string, over: Partial<TaskRow> = {}): TaskRow => ({
  key,
  summary: 'Task ' + key,
  status: 'In Progress',
  line: '',
  tone: 'idle',
  stage: '',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  ...over,
})

const child = (key: string, over: Partial<EpicChildRow> = {}): EpicChildRow => ({
  key,
  url: 'https://jira.example/browse/' + key,
  summary: 'Task ' + key,
  status: 'To Do',
  assignee: '',
  blocked_by: [],
  ...over,
})

const EPIC = row('DEMO-200', {
  epic: {
    done: 1,
    total: 6,
    children: [
      child('DEMO-105', { mine: true, working: true, card: true }),
      child('DEMO-121', { mine: true }),
      child('DEMO-122'),
      child('DEMO-123', { blocked_by: ['DEMO-105', 'DEMO-121'] }),
      child('DEMO-124', { assignee: 'alice' }),
      child('DEMO-115', { mine: true, done: true }),
    ],
  },
})

const SHIP_PART: ItemView = {
  id: 311,
  created: NOW,
  updated: NOW,
  kind: 'part',
  category: 'friction',
  origin: 'user',
  task: 'DEMO-101',
  name: 'gate',
  repo: 'acme/gate',
  branch: 'DEMO-101-gate',
  title: 'Gate the split',
  state: 'asking',
  waiting: {},
  shape: { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' },
  files: [],
  attempt: 1,
  column: 'mr',
  route: [
    { step: 'code', status: 'done' },
    { step: 'ship', status: 'current' },
  ],
  asks: [
    {
      id: 3110,
      item: 311,
      at: NOW,
      question: 'The MR is drafted; ship it?',
      options: [{ key: 'Ship', label: 'squash, push and open the MR', action: 'ship', pick: ['anna'] }],
    },
  ],
}

const QUESTION: PlannerAsk = {
  id: 3,
  at: NOW,
  question: 'Tag now, or wait for the lesson?',
  options: [
    { key: 'tag', label: 'Tag now', action: '' },
    { key: 'wait', label: 'Wait for the lesson', action: '' },
  ],
}

const LOOSE_MR: MRRow = {
  name: 'tools!7',
  url: '#tools-7',
  title: 'Bump the linter',
  badge: '2 threads',
  tone: 'you',
  sha: 'abc1234',
  approvals: 0,
  threads: 2,
  behind: 0,
  draft: false,
  can: {},
}

const rollout = (id: number, over: Partial<RolloutRow>): RolloutRow => ({
  id,
  service: 'gate',
  env: 'stage',
  ref: 'v1.2.' + id,
  key: 'DEMO-101',
  status: 'running',
  tone: 'work',
  ts: NOW,
  checks: [],
  can: {},
  ...over,
})

const RUN = {
  id: 31,
  area: 'foreman',
  kind: 'deep',
  started: ahead(-130),
  ended: ahead(-120),
  result: 'clean',
  output: { result: 'clean', report: 'Every task moves.' },
  outcome: {},
}

const BOARD = testBoard({
  groups: [
    { name: 'Epics', open: true, tasks: [EPIC] },
    {
      name: 'In Progress',
      open: true,
      tasks: [
        row('DEMO-101', { stage: 'parts', planner: true, tone: 'work', line: 'gate: ship the MR?' }),
        row('DEMO-105', { stage: 'design', tone: 'you', you: true, line: 'design ready' }),
        row('NOTASK-3', { stage: 'parts', tone: 'work', line: 'code', no_card: true }),
      ],
    },
    {
      name: 'To Do',
      open: true,
      tasks: ['DEMO-110', 'DEMO-121', 'DEMO-122'].map(key => row(key, { status: 'To Do', can: { begin: true } })),
    },
    { name: 'Backlog', open: false, tasks: [row('DEMO-111', { status: 'Backlog' })] },
  ],
  tasks: [{ key: 'DEMO-101', summary: 'Task DEMO-101', stage: 'parts', planner: true, parts: [SHIP_PART] }],
  task_queue: ['DEMO-130', 'DEMO-131'].map(key => ({ key, summary: 'Task ' + key, status: 'To Do', card: false })),
  chats: [
    { name: 'chat-12', title: 'Why does the gate split twice?' },
    { name: 'chat-13', title: 'Sketch the export', parked: true },
  ],
  research: [{ slug: 'gate-split', title: 'How the gate splits', at: NOW, files: [] }],
  mrs: [LOOSE_MR],
  rollouts: [
    rollout(1, { status: 'done', tone: 'done' }),
    rollout(2, { checks: [{ name: '30m', mark: '…', tone: 'work', due: ahead(30) }] }),
  ],
  areas: [testArea('steward', { runs: [{ ...RUN, id: 32, area: 'steward' }] }), testArea('foreman', { runs: [RUN] })],
  leaders: [
    {
      role: 'steward',
      name: 'Steward',
      intake: true,
      slots: 4,
      used: 0,
      busy: 0,
      cards: [],
    },
    {
      role: 'foreman',
      name: 'Foreman',
      intake: true,
      slots: 4,
      used: 0,
      busy: 0,
      cards: [],
      next: [
        {
          kind: 'job',
          name: 'stuck tasks',
          does: 'Looks for a task that stopped moving',
          at: ahead(12),
          start: ahead(-60),
          ended: ahead(-59),
        },
        {
          kind: 'deep',
          name: 'deep pass',
          does: 'Reads its zone',
          at: ahead(90),
          start: ahead(-130),
          ended: ahead(-120),
        },
      ],
    },
  ],
})

const DATA: NonNullable<ContextType<typeof TaskFixture>> = {
  detail: { key: 'DEMO-101', card: '', files: [], journal: [], trees: [], stage: 'parts', parts: [SHIP_PART] },
  events: [],
}

const WAITING: typeof DATA = {
  ...DATA,
  detail: DATA.detail && { ...DATA.detail, parts: [], waiting: 1, call: 'waiting', asks: [QUESTION] },
}

const PROPOSAL = {
  id: 1,
  owner: 'task:DEMO-101',
  author: 'DEMO-101',
  target: 'git',
  repo: 'gate',
  path: 'Makefile',
  why: 'run the retry tests',
  state: 'open',
  at: NOW,
  current: '',
}

const desk = (b: Board, data = DATA) => (
  <BoardFixture.Provider value={b}>
    <TaskFixture.Provider value={data}>
      <TaskDesk q="" setQ={() => {}} />
    </TaskFixture.Provider>
  </BoardFixture.Provider>
)

it('draws the MR events in the Banter column, Tab and ↓ walking its turns', async () => {
  onTestFinished(() => history.replaceState(null, '', '/'))
  history.replaceState(null, '', '/#/tasks/banter')
  const events = ['tools!7 merged', 'tools!7 opened'].map((body, n) => ({ key: body, at: NOW - n, lead: null, body }))
  render(
    <BoardFixture.Provider value={BOARD}>
      <TaskFixture.Provider value={DATA}>
        <TaskDesk q="" setQ={() => {}} events={events} />
      </TaskFixture.Provider>
    </BoardFixture.Provider>,
  )
  const turns = (await screen.findByText('tools!7 merged')).closest('ul')?.children ?? []
  // jsdom lays nothing out: the turns stand one under another.
  Array.from(turns).forEach((li, n) =>
    vi.spyOn(li, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100 + n * 50, 300, 40)),
  )
  const field = document.querySelector<HTMLTextAreaElement>('[data-banter] textarea')
  field?.focus()
  fireEvent.keyDown(field ?? document.body, { key: 'Tab', code: 'Tab' })
  expect(document.activeElement?.textContent).toContain('tools!7 merged')
  press('ArrowDown', { key: 'ArrowDown' })
  expect(document.activeElement?.textContent).toContain('tools!7 opened')
})

describe('the desk views', () => {
  const views = deskViews(BOARD, '')
  const refs = (view: DeskView) => Object.fromEntries(views[view].groups.map(g => [g.id, g.rows.map(r => r.ref)]))

  it('hold their groups', () => {
    expect(refs('jira')).toMatchObject({
      yours: ['DEMO-101', 'DEMO-105'],
      queued: ['DEMO-110', 'DEMO-121', 'DEMO-122', 'DEMO-111'],
      queue: ['DEMO-130', 'DEMO-131'],
    })
    expect(refs('local')).toMatchObject({ yours: ['tools!7'], work: ['NOTASK-3'], chats: ['chat-12', 'chat-13'] })
    expect(refs('research')).toEqual({ research: ['gate-split'] })
    const log = views.log.groups.map(g => [g.id, g.rows.map(r => [r.ref, r.title, r.state])])
    expect(log).toEqual([
      [
        'next',
        [
          ['check', 'Looks for a task that stopped moving', expect.stringMatching(/^last /)],
          ['deploy', 'gate · stage v1.2.2', 'checking 30m'],
          ['deep pass', 'Reads its zone', 'when due'],
        ],
      ],
      [
        'done',
        [
          ['deploy', 'gate · stage v1.2.1', 'checked'],
          ['deep pass', 'Every task moves.', 'no action'],
        ],
      ],
    ])
  })

  it.each(['jira', 'local', 'research', 'log'] as const)('count the rows of %s that wait for the user', view => {
    const rows = views[view].groups.flatMap(g => g.rows)
    expect(views[view].yours).toBe(rows.filter(r => r.yours).length)
    expect(new Set(rows.map(r => r.key)).size).toBe(rows.length)
  })

  it('give a task two epics list a row of its own in each', () => {
    const [first, ...groups] = BOARD.groups
    const twins = { ...first, tasks: [EPIC, { ...EPIC, key: 'DEMO-201' }] }
    const panes = epicPanes({ ...BOARD, groups: [twins, ...groups] }, '')
    expect(new Set(panes.flatMap(p => p.rows.map(r => r.key))).size).toBe(12)
  })
})

describe('the health key', () => {
  it('leaves h to a focused Next item, which drops it', async () => {
    const health = { figures: [], findings: [] }
    const b = { ...BOARD, areas: [testArea('foreman', { health })] }
    const items = [{ id: 51, kind: 'plain', text: 'check the logs', state: 'open' }] as const
    render(desk(b, { ...DATA, detail: DATA.detail && { ...DATA.detail, items: [...items], can_edit_items: true } }))
    setFold('t-next', true)
    const row = screen.getByRole('button', { name: /^Health/ })
    const drop = await screen.findByRole('button', { name: 'Drop: check the logs' })
    drop.focus()
    press('KeyH')
    await waitFor(() => expect(posts('/patrol/task-item-drop')).toHaveLength(1))
    expect(row.getAttribute('aria-pressed')).toBe('false')
  })
})

describe('the epic’s ready tasks', () => {
  it('leave out the blocked, the held and the ones of others', () => {
    expect(startable(BOARD, EPIC)).toEqual(['DEMO-121', 'DEMO-122'])
    const held = BOARD.groups.map(g => ({
      ...g,
      tasks: g.tasks.map(t => (t.key === 'DEMO-122' ? { ...t, can: {} } : t)),
    }))
    expect(startable({ ...BOARD, groups: held }, EPIC)).toEqual(['DEMO-121'])
  })

  it('unfold on Enter at Show more, the next pane capped with ⇧J', () => {
    const agent = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh)')
    const children = Array.from({ length: 30 }, (_, n) => child(`DEMO-${400 + n}`))
    const long = { ...EPIC, epic: { done: 0, total: children.length, children } }
    const [first, ...groups] = BOARD.groups
    const open_epics = [{ key: 'DEMO-300', summary: 'Free epic', status: 'To Do', why: '', can: { start: true } }]
    render(desk({ ...BOARD, groups: [{ ...first, tasks: [long] }, ...groups], open_epics }))
    press('KeyE')
    const drawn = () => document.querySelectorAll('[data-desk-row]').length
    for (let n = 0; n < children.length && !picked()?.startsWith('more:'); n++) press('ArrowDown')
    expect(picked()).toBe('more:epic:DEMO-200')
    const head = screen.getByText('Epics not taken').closest('h2')?.parentElement
    expect(head?.querySelector('kbd')?.textContent).toBe('⇧J')
    const before = drawn()
    press('Enter', { key: 'Enter' })
    expect(drawn()).toBeGreaterThan(before)
    expect(picked()).toMatch(/DEMO-4/)
    agent.mockRestore()
  })

  it('start on the second `a`', async () => {
    render(desk(BOARD))
    press('KeyE')
    expect(screen.getByText('◆ epic')).toBeTruthy()
    while (picked() !== 'task:DEMO-200') press('ArrowDown')
    press('Enter', { key: 'Enter' })
    expect(document.activeElement?.closest('section')?.querySelector('h3')).toBeTruthy()
    expect(document.activeElement?.textContent).toContain('DEMO-1')
    press('Escape', { key: 'Escape' })
    press('KeyA')
    press('KeyA', { repeat: true })
    expect(posts('/patrol/start')).toHaveLength(0)
    expect(document.querySelector('[data-desk-detail] button[data-armed]')?.textContent).toContain('Start 2 ready')
    press('KeyA')
    await waitFor(() => expect(posts('/patrol/start')).toHaveLength(2))
    expect(posts('/patrol/start').map(([, init]) => argsOf(init))).toEqual([
      '{"task":"DEMO-121"}',
      '{"task":"DEMO-122"}',
    ])
  })
})

describe('an epic that cannot be taken', () => {
  const onEpic = (why?: string, features?: Board['features']) => {
    const open_epics = [{ key: 'DEMO-300', summary: 'Free epic', status: 'To Do', why, can: { start: !why } }]
    render(desk({ ...BOARD, open_epics, features }))
    press('KeyE')
    while (!picked()?.endsWith('DEMO-300')) press('ArrowDown')
  }
  const footer = () => screen.getByRole('contentinfo')
  const said = () => within(footer()).getByRole('status').textContent
  const described = (el: HTMLElement) => document.getElementById(el.getAttribute('aria-describedby') ?? '')?.textContent

  it('says why on its disabled menu row, and in the footer on Enter or its letter', async () => {
    const why = 'stopping: DEMO-300 saving'
    onEpic(why)
    expect(footer().textContent).toContain('keys')
    // The arrows' row focus is still queued for the next frame.
    press('Space')
    const menu = screen.getByRole('menu')
    const item = within(menu).getByRole('menuitem', { name: 'Take into work' })
    expect(described(item)).toBe(why)
    press('Enter', { key: 'Enter' })
    await new Promise(r => requestAnimationFrame(r))
    expect(document.activeElement).toBe(menu)
    expect(said()).toBe(why)
    expect(footer().textContent).toContain(why + '?keys')
    expect(footer().textContent).toContain('actions')
    press('Escape', { key: 'Escape' })
    expect(screen.queryByRole('menu')).toBeNull()
    press('Space')
    const letter = screen.getByRole('menu').querySelector('kbd')?.textContent ?? ''
    press('Key' + letter.toUpperCase(), { key: letter })
    expect(said()).toBe(why)
    press('Escape', { key: 'Escape' })
    expect(screen.queryByRole('menu')).toBeNull()
    expect(posts('/patrol/start')).toHaveLength(0)
  })

  it.each([
    ['the epic’s own cause', 'its research chat is open', undefined, 'its research chat is open'],
    [
      'tasks off',
      undefined,
      [{ name: 'tasks', live: true, ready: false, off_by: 'you' }],
      'tasks turned off by you (you)',
    ],
  ])('says %s beside its button and offers no Enter', (_, why, features, want) => {
    onEpic(why, features)
    expect(screen.getByRole('button', { name: /^Take into work/ }).textContent).toBe(`Take into work (${want})`)
    expect(screen.getByText(want, { selector: 'p' })).toBeTruthy()
    press('Enter')
    expect(footer().textContent).not.toContain('⏎')
    press('Enter')
    expect(said()).toBe(want)
    expect(posts('/patrol/start')).toHaveLength(0)
  })
})

describe('the desk keys', () => {
  it('put what Enter runs first in the actions, Stop last, and keep the desk’s letters', () => {
    const groups = BOARD.groups.map(g => ({
      ...g,
      tasks: g.tasks.map(t => (t.key === 'DEMO-101' ? { ...t, can: { stop: true, card: true } } : t)),
    }))
    const sessions: Board['sessions'] = [{ name: 'DEMO-101', kind: 'planner', task: 'DEMO-101', state: 'running' }]
    render(desk({ ...BOARD, groups, sessions }))
    press('Space')
    const items = [...document.querySelectorAll('[role="menuitem"]')].map(x => ({
      letter: x.querySelector('kbd')?.textContent,
      label: x.querySelector('.truncate')?.textContent,
    }))
    expect([items.at(0)?.label, items.at(-1)?.label]).toEqual(['Ship', 'Stop'])
    const own = items.filter(x => /^[adejknotvwxz]$/.test(x.letter ?? ''))
    expect(own).toEqual([
      { letter: 'o', label: 'Widen' },
      { letter: 't', label: 'Terminal' },
      { letter: 'd', label: 'Diff' },
      { letter: 'x', label: 'Stop' },
    ])
    expect(items.map(x => x.label)).toEqual(expect.arrayContaining(['Stop the task', 'Open parts']))
    const menu = document.querySelector('[role="menu"]')
    if (!menu) throw new Error('no menu')
    fireEvent.keyDown(menu, { key: 'Enter', code: 'Enter' })
    expect(screen.getByLabelText('Confirm: Ship it?')).toBeTruthy()
    expect(posts('/patrol/api/part/')).toHaveLength(0)
  })

  it('stops a held task from its head on the second press, a working one by the run pair alone', async () => {
    const boardOf = (run?: string, force?: boolean) => ({
      ...BOARD,
      groups: BOARD.groups.map(g => ({
        ...g,
        tasks: g.tasks.map(t => (t.key === 'DEMO-101' ? { ...t, run, can: { stop: true, force } } : t)),
      })),
      tasks: BOARD.tasks.map(t => ({ ...t, can: { stop: true, force } })),
    })
    const inHead = () => within(document.querySelector<HTMLElement>('[data-desk-detail]') ?? document.body)
    const view = render(desk(boardOf()))
    const stops = inHead().getAllByRole('button', { name: /Stop/ })
    expect(stops.map(b => b.hasAttribute('data-run-stop'))).toEqual([true])
    for (const code of ['KeyX', 'KeyX']) press(code)
    expect(screen.getByRole('contentinfo').textContent).toContain('Press x again')
    fireEvent.click(stops[0])
    expect([stops[0].title, posts('/patrol/item-stop').length]).toEqual(['Stop work on this task?', 0])
    expect(screen.getByRole('contentinfo').textContent).not.toContain('Press x again')
    stops[0].focus()
    view.rerender(desk(boardOf('stop', true)))
    expect(inHead().getByRole('button', { name: /Force stop/ })).toBeTruthy()
    expect([document.activeElement, stops[0].getAttribute('title')?.startsWith('Start')]).toEqual([stops[0], true])
    view.unmount()
    render(desk(boardOf('stop')))
    fireEvent.click(inHead().getByRole('button', { name: /Stop/ }))
    expect(posts('/patrol/stop')).toHaveLength(0)
    fireEvent.click(inHead().getByRole('button', { name: 'Confirm: Stop work on this task?' }))
    await waitFor(() => expect(posts('/patrol/stop')).toHaveLength(1))
  })

  it('ship a part on the Enter after its confirm, past a proposed file above it', async () => {
    render(desk(BOARD, { ...DATA, detail: DATA.detail && { ...DATA.detail, proposals: [PROPOSAL] } }))
    expect(picked()).toBe('task:DEMO-101')
    expect(screen.getByText('Apply')).toBeTruthy()
    press('Enter')
    expect(document.activeElement?.textContent).toMatch(/^Ship/)
    press('Enter', { repeat: true })
    expect(screen.queryByLabelText('Confirm: Ship it?')).toBeNull()
    press('Enter')
    expect(screen.getByLabelText('Confirm: Ship it?')).toBeTruthy()
    press('Enter', { repeat: true })
    expect(posts('/patrol/api/part/')).toHaveLength(0)
    press('Enter')
    await waitFor(() => expect(posts('/patrol/api/part/311/ship')).toHaveLength(1))
  })

  it('ask a second press for Mark ready in the actions menu', () => {
    render(desk({ ...BOARD, mrs: [{ ...LOOSE_MR, draft: true, can: { draft: true } }] }))
    press('BracketRight')
    press('Space')
    fireEvent.click(within(screen.getByRole('menu')).getByText('Mark ready'), { detail: 1 })
    expect(screen.getByLabelText('Mark ready: Mark ready?')).toBeTruthy()
    expect(posts('/patrol/mr-draft')).toHaveLength(0)
  })

  it('leave Stage alone on an MR with open threads', () => {
    render(desk({ ...BOARD, mrs: [{ ...LOOSE_MR, can: { stage: true } }] }))
    press('BracketRight')
    expect(picked()).toBe('mr:' + LOOSE_MR.url)
    enterMain()
    expect(screen.queryByLabelText(/^Confirm: /)).toBeNull()
  })

  it('merge the entered MR on the Enter after its confirm, never its Stage', async () => {
    const mrs = [{ ...LOOSE_MR, can: { stage: true, merge: true } }]
    render(desk({ ...BOARD, mrs }))
    press('BracketRight')
    press('Enter', { key: 'Enter' })
    expect(document.activeElement?.hasAttribute('data-record-row')).toBe(true)
    press('Space', { key: ' ' })
    expect(screen.getByRole('menu').getAttribute('aria-label')).toBe(LOOSE_MR.title)
    press('Escape', { key: 'Escape' })
    press('Enter', { key: 'Enter' })
    expect(posts('/patrol/merge')).toHaveLength(0)
    press('Enter', { key: 'Enter' })
    await waitFor(() => expect(posts('/patrol/merge')).toHaveLength(1))
    expect(posts('/patrol/stage')).toHaveLength(0)
  })

  it.each([
    ['a question', SHIP_PART, [], 2],
    ['a proposal', { ...SHIP_PART, state: 'working', asks: [] }, [PROPOSAL], 2],
    ['nothing', { ...SHIP_PART, state: 'working', asks: [] }, [], 1],
  ] as const)('reach the first part past %s in one press a row', (_, part, proposals, presses) => {
    const parts: ItemView[] = [{ ...part, asks: [...(part.asks ?? [])] }]
    const tasks = BOARD.tasks.map(t => ({ ...t, parts }))
    const detail = DATA.detail && { ...DATA.detail, parts, proposals: [...proposals] }
    render(desk({ ...BOARD, tasks }, { ...DATA, detail }))
    while (picked() !== 'task:DEMO-101') press('ArrowDown')
    const inParts = () => document.activeElement?.closest('section')?.getAttribute('aria-label') === 'Parts'
    onTestFinished(stubLayout())
    press('Enter', { key: 'Enter' })
    let n = 1
    for (; n < 20 && !inParts(); n++) press('ArrowDown')
    expect([n, document.activeElement?.hasAttribute('data-record-row')]).toEqual([presses, true])
  })

  it('give a part row’s steps a card and mark the skipped one', async () => {
    const route = [
      { step: 'review', status: 'skipped' },
      { step: 'ship', status: 'current' },
    ]
    const parts: ItemView[] = [{ ...SHIP_PART, route }]
    const tasks = BOARD.tasks.map(t => ({ ...t, parts }))
    const detail = DATA.detail && { ...DATA.detail, parts }
    const registry = { ...BOARD.registry, routes: [{ kind: 'part' as const, steps: ['review', 'ship'] }] }
    render(desk({ ...BOARD, registry, tasks }, { ...DATA, detail }))
    while (picked() !== 'task:DEMO-101') press('ArrowDown')
    const step = within(screen.getByRole('region', { name: 'Parts' })).getByRole('button', { name: 'review' })
    expect(step.querySelector('.lucide-ban')).not.toBeNull()
    expect(step.getAttribute('tabindex')).toBe('0')
    fireEvent.focus(step)
    expect((await screen.findByRole('tooltip')).textContent).toContain('no review step for this part')
  })

  it('ask for the tag on Enter on an MR that merges with one', async () => {
    const mrs = [{ ...LOOSE_MR, url: '#tools-90', next_tag: 'v1.2.3', can: { merge: true, tags: true } }]
    render(desk({ ...BOARD, mrs }))
    press('BracketRight')
    enterMain()
    const field = await screen.findByRole('textbox')
    await waitFor(() => expect(document.activeElement).toBe(field))
    expect(posts('/patrol/merge')).toHaveLength(0)
    fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' })
    await waitFor(() => expect(posts('/patrol/merge')).toHaveLength(1))
  })

  it('arm the prod deploy a task waits for, past its next tag', () => {
    const release: ReleaseRow = {
      name: 'gate!17',
      url: '#gate-17',
      title: 'Gate the split',
      key: 'DEMO-101',
      tag: 'v1.2.3',
      next: 'v1.2.4',
      pipeline: 'success',
      stage: 'success',
      prod: 'manual',
      tone: 'you',
      can: { tag: true, prod: true },
    }
    const tasks = BOARD.tasks.map(t => ({ ...t, parts: [] }))
    render(
      desk({ ...BOARD, tasks, releases: [release] }, { ...DATA, detail: DATA.detail && { ...DATA.detail, parts: [] } }),
    )
    press('Enter')
    expect(screen.getByRole('contentinfo').textContent).toContain('⏎Prod')
    press('Enter')
    expect(screen.getByLabelText('Confirm: Deploy v1.2.3 to prod?')).toBeTruthy()
  })

  it('queue a planned deep pass on Enter', async () => {
    render(desk(BOARD))
    press('BracketLeft')
    while (picked() !== 'next:foreman:deep:deep pass') press('ArrowDown')
    enterMain()
    await waitFor(() =>
      expect(posts('/patrol/area-deep').map(([, init]) => argsOf(init))).toEqual(['{"name":"foreman"}']),
    )
  })

  const openDeep = { ...RUN, id: 33, ended: undefined, result: '', output: { result: '', report: '' } }

  it.each([
    ['deep pass queued', { deep_due: true, runs: [RUN] }, 'next:foreman:deep:deep pass'],
    ['deep pass running', { runs: [openDeep] }, 'next:foreman:deep:deep pass'],
  ])('turn Deep pass off with %s', (why, card, key) => {
    render(desk({ ...BOARD, areas: [testArea('foreman', card)] }))
    press('BracketLeft')
    while (picked() !== key) press('ArrowDown')
    press('Space')
    const item = within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Deep pass' })
    expect(document.getElementById(item.getAttribute('aria-describedby') ?? '')?.textContent).toBe(why)
  })

  it('speak of a running run in the present tense', () => {
    render(desk({ ...BOARD, areas: [testArea('foreman', { runs: [openDeep] })] }))
    press('BracketLeft')
    while (picked() !== 'run:33') press('ArrowDown')
    expect(document.querySelector('[data-desk-detail]')?.textContent).toContain(
      'What Foreman is looking for in everything it owns.',
    )
  })

  it('keep the record tab for the next visit', () => {
    const tab = () =>
      within(screen.getByLabelText('Record')).getByRole('button', { name: 'activity' }).getAttribute('aria-pressed')
    const { unmount } = render(desk(BOARD))
    expect(tab()).toBe('false')
    press('KeyV')
    unmount()
    render(desk(BOARD))
    expect(tab()).toBe('true')
  })

  const onEpics = () => !!screen.queryByText('◆ epic')

  it('opens on the saved view and grouping', () => {
    localStorage.setItem('patrol:desk:view', '"local"')
    localStorage.setItem('patrol:desk:epics', 'true')
    render(desk(BOARD))
    expect(picked()).toBe('mr:' + LOOSE_MR.url)
    press('BracketLeft')
    expect(onEpics()).toBe(true)
    press('BracketRight')
    press('BracketLeft')
    expect(onEpics()).toBe(true)
  })

  it.each([
    ['tasks-progress', 'jira', 'task:DEMO-101'],
    [mrAnchor(LOOSE_MR), 'local', 'mr:' + LOOSE_MR.url],
  ])('lands a link to %s on its row, out of the epics grouping', async (anchor, view, key) => {
    localStorage.setItem('patrol:desk:epics', 'true')
    location.hash = '#/tasks#' + anchor
    try {
      render(desk(BOARD))
      expect(onEpics()).toBe(true)
      await waitFor(() => expect(picked()).toBe(key))
      expect(onEpics()).toBe(false)
      expect(localStorage.getItem('patrol:desk:view')).toBe(`"${view}"`)
      expect(localStorage.getItem('patrol:desk:epics')).toBe(view === 'jira' ? 'false' : 'true')
      await waitFor(() => expect(location.hash).not.toContain(anchor))
    } finally {
      cleanup()
      location.hash = ''
    }
  })

  it.each([
    ['tasks-chats', 'local', 'chat:chat-12', BOARD],
    ['tasks-loose', 'local', 'mr:' + LOOSE_MR.url, { ...BOARD, mrs: [{ ...LOOSE_MR, tone: 'work' as const }] }],
    ['tasks-research', 'research', 'research:gate-split', BOARD],
    [
      'tasks-progress',
      'jira',
      'task:DEMO-106',
      {
        ...BOARD,
        groups: BOARD.groups.map(g =>
          g.name === 'In Progress' ? { ...g, tasks: [...g.tasks, row('DEMO-106', { stage: 'parts' })] } : g,
        ),
      },
    ],
    ['tasks-g-To%20Do', 'jira', 'task:DEMO-110', BOARD],
    ['tasks-chats', 'local', 'mr:' + LOOSE_MR.url, { ...BOARD, chats: [] }],
    ['tasks-g-Gone', 'jira', 'task:DEMO-101', BOARD],
    [
      'sh-board-work',
      'jira',
      'task:DEMO-106',
      {
        ...BOARD,
        groups: BOARD.groups.map(g =>
          g.name === 'In Progress' ? { ...g, tasks: [...g.tasks, row('DEMO-106', { stage: 'parts' })] } : g,
        ),
      },
    ],
    [
      'sh-board-work',
      'local',
      'task:NOTASK-1',
      { ...BOARD, groups: [{ name: 'In Progress', open: true, tasks: [row('NOTASK-1', { stage: 'parts' })] }] },
    ],
  ])('picks on %s the row of its list, else the first of the view', async (anchor, view, key, board) => {
    localStorage.setItem('patrol:desk:view', '"log"')
    location.hash = '#/tasks#' + anchor
    try {
      render(desk(board))
      await waitFor(() => expect(picked()).toBe(key))
      expect(localStorage.getItem('patrol:desk:view')).toBe(`"${view}"`)
    } finally {
      cleanup()
      location.hash = ''
    }
  })

  it('switches the jira grouping under its tab, and on no other one', () => {
    localStorage.setItem('patrol:desk:view', '"local"')
    render(desk(BOARD))
    press('KeyE')
    expect(localStorage.getItem('patrol:desk:view')).toBe('"local"')
    expect(screen.queryByRole('group', { name: 'jira modes' })).toBeNull()
    fireEvent.click(within(screen.getByLabelText('Views')).getByRole('button', { name: /^jira/ }))
    const epics = () => within(screen.getByRole('group', { name: 'jira modes' })).getByRole('button', { name: 'epics' })
    fireEvent.click(epics())
    expect(onEpics()).toBe(true)
    expect(epics().getAttribute('aria-pressed')).toBe('true')
    expect(localStorage.getItem('patrol:desk:epics')).toBe('true')
    press('KeyE')
    expect(onEpics()).toBe(false)
    expect(localStorage.getItem('patrol:desk:epics')).toBe('false')
  })

  it('open the views, the actions and the launcher', () => {
    render(desk(BOARD))
    const views = within(screen.getByLabelText('Views'))
    const view = (name: string) => views.getByText(name).closest('button')?.getAttribute('aria-pressed')
    press('BracketRight')
    expect(view('local')).toBe('true')
    press('BracketLeft')
    expect(view('jira')).toBe('true')
    press('Space')
    const menu = document.querySelector('[role="menu"]')
    if (!menu) throw new Error('no menu')
    fireEvent.keyDown(menu, { key: 'Escape', code: 'Escape' })
    expect(document.querySelector('[role="menu"]')).toBeNull()
    press('KeyN')
    expect([...screen.getByLabelText('Mode').querySelectorAll('button')].map(m => m.textContent)).toEqual([
      'Chat',
      '/research',
      '/incident',
      '/task-new',
      'Repos chat',
    ])
  })
})

describe('the picked row', () => {
  // An answered ask stays held by its id, so each test that sends has its own.
  const askingAs = (id: number): Board => {
    const { at, question: text, options } = QUESTION
    return {
      ...BOARD,
      moves: [{ id, at, kind: 'question', sender: 'DEMO-101', task: 'DEMO-101', text, options }],
    }
  }
  const asking = askingAs(QUESTION.id)
  const quiet: Board = { ...BOARD, tasks: BOARD.tasks.map(t => ({ ...t, parts: [] })) }

  it('hands over to the next Your move row after an answer', async () => {
    const { rerender } = render(desk(asking, WAITING))
    expect(picked()).toBe('task:DEMO-101')
    fireEvent.click(screen.getByText('Tag now'))
    rerender(desk(quiet))
    await waitFor(() => expect(picked()).toBe('task:DEMO-105'))
  })

  it('stays on a task that stopped waiting by itself', () => {
    const { rerender } = render(desk(asking, WAITING))
    rerender(desk(quiet))
    expect(picked()).toBe('task:DEMO-101')
  })

  const PLAIN: ItemView = {
    ...SHIP_PART,
    asks: [
      {
        id: 3111,
        item: 311,
        at: NOW,
        question: 'The tests are red; what now?',
        options: [
          { key: 'Rework', label: 'send it back with your text', action: 'reply' },
          { key: 'Retry', label: 'run the checks again' },
          { key: 'Drop', label: 'close the part', action: 'drop' },
        ],
      },
    ],
  }
  const partDesk = (...parts: ItemView[]) =>
    desk(
      { ...BOARD, tasks: BOARD.tasks.map(t => ({ ...t, parts })) },
      { ...DATA, detail: DATA.detail && { ...DATA.detail, parts } },
    )
  const menu = () => screen.queryByRole('menu')
  const answers = (path: string) =>
    posts(path).flatMap(([, init]) => (init?.body instanceof URLSearchParams ? [init.body.get('key')] : []))

  it('answers the planner from the question menu by letter, once, and picks the next row', async () => {
    const { rerender } = render(desk(askingAs(4), WAITING))
    enterMain()
    expect(menu()?.textContent).toContain(QUESTION.question)
    press('Enter', { key: 'Enter', repeat: true })
    expect(answers('/patrol/api/task/')).toEqual([])
    press('KeyB', { key: 'b' })
    expect(menu()).toBeNull()
    press('Enter', { key: 'Enter' })
    press('Enter', { key: 'Enter', repeat: true })
    await waitFor(() => expect(answers('/patrol/api/task/DEMO-101/ask/4')).toEqual(['wait']))
    press('Enter', { key: 'Enter' })
    expect(menu()).toBeNull()
    expect(screen.getByRole('status').textContent).toBe('Answer sent')
    expect(sent.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(1)
    rerender(desk(quiet))
    await waitFor(() => expect(picked()).toBe('task:DEMO-105'))
  })

  it('sends nothing on a quick double Enter, and the first option on one after the menu was seen', () => {
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      render(desk(askingAs(5), WAITING))
      enterMain()
      press('Enter', { key: 'Enter' })
      vi.advanceTimersByTime(150)
      press('Enter', { key: 'Enter' })
      vi.advanceTimersByTime(450)
      press('Enter', { key: 'Enter' })
      expect(menu()).toBeTruthy()
      expect(answers('/patrol/api/task/')).toEqual([])
      vi.advanceTimersByTime(600)
      press('Enter', { key: 'Enter' })
      expect(menu()).toBeNull()
      expect(answers('/patrol/api/task/DEMO-101/ask/5')).toEqual(['tag'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('drops a part from the question menu on the second Enter', async () => {
    const [ask] = PLAIN.asks ?? []
    render(partDesk({ ...PLAIN, asks: [{ ...ask, id: 3112 }] }))
    enterMain()
    press('ArrowDown', { key: 'ArrowDown' })
    press('ArrowDown', { key: 'ArrowDown' })
    press('Enter', { key: 'Enter' })
    expect(menu()?.textContent).toContain('Drop the part?')
    expect(answers('/patrol/api/ask/')).toEqual([])
    press('Enter', { key: 'Enter' })
    await waitFor(() => expect(answers('/patrol/api/ask/3112')).toEqual(['Drop']))
    expect(menu()).toBeNull()
  })

  it('ships a part with its blockers on the second press of the letter', async () => {
    const options = [
      { key: 'Ship', label: 'Ship it with the blockers', action: 'land' },
      { key: 'Drop', label: 'close the part', action: 'drop' },
    ]
    render(
      partDesk({ ...PLAIN, asks: [{ id: 3113, item: 311, at: NOW, question: 'Two blockers are left.', options }] }),
    )
    enterMain()
    press('KeyA', { key: 'a' })
    expect(menu()?.textContent).toContain('Ship with the blockers?')
    expect(answers('/patrol/api/ask/')).toEqual([])
    press('KeyA', { key: 'a' })
    await waitFor(() => expect(answers('/patrol/api/ask/3113')).toEqual(['Ship']))
    expect(menu()).toBeNull()
  })

  it.each([
    ['Rework', 321],
    ['busy', 331],
  ])('never presses another part’s Ship when the offered one is %s', async (state, id) => {
    const [ship] = SHIP_PART.asks ?? []
    const first: ItemView = { ...SHIP_PART, id, asks: [{ ...ship, id: id * 10, item: id }] }
    const options = [{ key: 'Ship', label: 'Ship it with the blockers', action: 'land' }]
    const second: ItemView = {
      ...SHIP_PART,
      id: id + 1,
      name: 'export',
      asks: [{ id: id * 10 + 1, item: id + 1, at: NOW, question: 'Two blockers are left.', options }],
    }
    render(partDesk(first, second))
    const block = document.querySelector<HTMLElement>(`[data-ask="${id}"]`)
    if (!block) throw new Error('no block')
    if (state === 'busy') {
      enterMain()
      press('Enter')
      await waitFor(() => expect(posts(`/patrol/api/part/${id}/ship`)).toHaveLength(1))
    } else {
      fireEvent.change(within(block).getByRole('textbox', { name: 'Comment to the coder' }), {
        target: { value: 'rename it' },
      })
    }
    const before = sent.mock.calls.filter(([, init]) => init?.method === 'POST').length
    for (let n = 0; n < 2; n++) {
      if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
      press('Enter', { key: 'Enter' })
      expect(screen.queryByLabelText('Confirm: Ship with the blockers?')).toBeNull()
      expect(menu()).toBeNull()
      expect(block.contains(document.activeElement)).toBe(true)
    }
    expect(sent.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(before)
  })

  it('gives an old menu’s choice to no new question with the same text', () => {
    const { rerender } = render(desk(askingAs(6), WAITING))
    enterMain()
    rerender(desk(askingAs(7), WAITING))
    press('KeyB', { key: 'b' })
    expect(menu()).toBeNull()
    expect(answers('/patrol/api/task/')).toEqual([])
    expect(screen.getByRole('status').textContent).toBe('The question has gone')
  })

  const spec = {
    name: 'api',
    repo: 'acme/api',
    branch: 'DEMO-101-api',
    title: 'API',
    items: ['x'],
    done_when: ['y'],
    size: 'M',
  }
  it.each([
    ['design', 'Approve the design?', { design: true }, { design: { parts: [spec] } }, {}],
    ['done', 'Move to Released and purge?', {}, {}, { release: true }],
  ])('arms what a task in %s offers', (stage, confirm, card, more, can) => {
    const groups = BOARD.groups.map(g => ({
      ...g,
      tasks: g.tasks.map(t => (t.key === 'DEMO-101' ? { ...t, stage, can, planner: false } : t)),
    }))
    const tasks = BOARD.tasks.map(t => ({ ...t, ...card, stage, planner: false, parts: [] }))
    const detail = DATA.detail && { ...DATA.detail, ...more, stage, parts: [] }
    render(desk({ ...BOARD, groups, tasks }, { ...DATA, detail }))
    expect(picked()).toBe('task:DEMO-101')
    enterMain()
    expect(screen.getByLabelText('Confirm: ' + confirm)).toBeTruthy()
  })

  it.each([
    ['own words', 'KeyW'],
    ['an option that needs a text', 'KeyA'],
  ])('opens the field for %s', async (_, code) => {
    render(partDesk(PLAIN))
    enterMain()
    press(code)
    expect(menu()).toBeNull()
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'What to change' })))
    expect(answers('/patrol/api/ask/')).toEqual([])
  })

  it.each([{ switch: true }, { pick: ['anna'] }])('keeps a question with %o in the card', extra => {
    const [ask] = PLAIN.asks ?? []
    const options = ask.options.map((o, n) => (n === 1 ? { ...o, ...extra } : o))
    render(partDesk({ ...PLAIN, asks: [{ ...ask, options }] }))
    enterMain()
    expect(menu()).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'What to change' }))
  })
})

describe('the desk by keyboard', () => {
  const tabbed = (tab: string) => localStorage.setItem('patrol:desk:tab', JSON.stringify(tab))
  const footer = () => screen.getByRole('contentinfo').textContent
  const feed = () => screen.getByRole('heading', { name: /^Activity/ }).closest('section')

  it('scrolls nothing on a row click', async () => {
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    render(desk(BOARD))
    const other = document.querySelector<HTMLElement>('[data-desk-row="task:DEMO-105"]')
    if (!other) throw new Error('no row')
    fireEvent.click(other)
    await waitFor(() => expect(document.activeElement).toBe(other))
    expect(scrolled).not.toHaveBeenCalled()
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView')
  })

  it('draws a chat’s row or its feed', () => {
    render(desk({ ...BOARD, mrs: [] }))
    press('BracketRight')
    while (picked()?.startsWith('chat:') !== true) press('ArrowDown')
    const bodies = () => [...document.querySelectorAll('[data-desk-body]')].map(b => !!feed()?.contains(b))
    expect(bodies()).toEqual([false])
    press('KeyV')
    expect(bodies()).toEqual([true])
  })

  const MERGEABLE: MRRow = {
    ...LOOSE_MR,
    threads: 0,
    tone: 'done',
    next_tag: 'v1.2.0',
    can: { merge: true, tags: true },
  }
  // By keyboard alone: the field has the focus, Tab stays inside, Enter confirms.
  const confirm = async (mr: MRRow) => {
    const dialog = await screen.findByRole('dialog', { name: 'Merge & tag' })
    const field = within(dialog).getByRole('textbox', { name: 'Tag' })
    expect(document.activeElement).toBe(field)
    press('Tab', { key: 'Tab' })
    expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }))
    press('Tab', { key: 'Tab' })
    press('Tab', { key: 'Tab' })
    expect(dialog.contains(document.activeElement)).toBe(true)
    field.focus()
    press('Enter', { key: 'Enter', repeat: true })
    expect(posts('/patrol/merge')).toHaveLength(0)
    press('Enter', { key: 'Enter' })
    await waitFor(() => expect(posts('/patrol/merge')).toHaveLength(1))
    expect(JSON.parse(argsOf(posts('/patrol/merge')[0][1]) ?? '{}')).toEqual({
      mr: mr.url,
      sha: mr.sha,
      tag: 'v1.2.0',
    })
  }

  it('opens Merge & tag of a task’s MR from `:`', async () => {
    render(desk({ ...BOARD, mrs: [{ ...MERGEABLE, key: 'DEMO-101' }] }))
    press('Semicolon')
    fireEvent.click(screen.getByRole('menuitem', { name: /tools!7 · Merge & tag/ }))
    await confirm(MERGEABLE)
  })

  const CHECKED: Board = {
    ...BOARD,
    rollouts: [rollout(1, { checks: [{ name: '0m', mark: '✓', tone: 'done', text: 'all calm' }] })],
  }

  it('opens a rollout’s report from the row’s menu by r', () => {
    render(desk(CHECKED))
    press('BracketLeft')
    while (picked() !== 'ro:1') press('ArrowDown')
    press('Space')
    press('KeyR', { key: 'r' })
    expect(screen.getByRole('dialog').textContent).toContain('all calm')
  })

  it('shows the x cap on a running rollout’s Stop', () => {
    const agent = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh)')
    render(desk({ ...BOARD, rollouts: [rollout(1, { can: { stop: true } })] }))
    press('BracketLeft')
    while (picked() !== 'ro:1') press('ArrowDown')
    const stop = within(document.querySelector<HTMLElement>('[data-desk-detail]') ?? document.body)
    expect(stop.getByRole('button', { name: /Stop/ }).querySelector('kbd')?.textContent).toBe('x')
    agent.mockRestore()
  })

  it('stops a rollout check on one click', async () => {
    render(desk({ ...BOARD, rollouts: [rollout(1, { can: { stop: true } })] }))
    press('BracketLeft')
    while (picked() !== 'ro:1') press('ArrowDown')
    const record = within(document.querySelector<HTMLElement>('[data-desk-detail]') ?? document.body)
    fireEvent.click(record.getByRole('button', { name: /Stop/ }), { detail: 1 })
    await waitFor(() => expect(posts('/patrol/rollout-stop')).toHaveLength(1))
  })

  it('opens a task’s rollout report from `:`', () => {
    render(desk(CHECKED))
    press('Semicolon')
    fireEvent.click(screen.getByRole('menuitem', { name: /gate · Report/ }))
    expect(screen.getByRole('dialog').textContent).toContain('all calm')
  })

  it('ignores a remembered tab on a record without tabs', () => {
    tabbed('diff')
    const release: ReleaseRow = {
      name: 'gate!17',
      url: '#gate-17',
      title: 'Gate the split',
      key: '',
      tag: 'v1.2.3',
      next: '',
      pipeline: 'success',
      stage: 'success',
      prod: 'manual',
      tone: 'you',
      can: { prod: true },
    }
    render(desk({ ...BOARD, mrs: [], releases: [release] }))
    press('BracketRight')
    while (picked() !== 'rel:' + release.url) press('ArrowDown')
    expect(footer()).not.toContain('escback')
    enterMain()
    expect(screen.getByLabelText('Confirm: Deploy v1.2.3 to prod?')).toBeTruthy()
    expect(localStorage.getItem('patrol:desk:tab')).toBe('"diff"')
  })

  it('closes a chat’s open feed on Esc', () => {
    tabbed('activity')
    render(desk({ ...BOARD, mrs: [] }))
    press('BracketRight')
    while (picked()?.startsWith('chat:') !== true) press('ArrowDown')
    expect(footer()).toContain('escback')
    press('Escape')
    expect(localStorage.getItem('patrol:desk:tab')).toBe('"now"')
  })

  const block = () =>
    document.activeElement instanceof HTMLElement ? document.activeElement.dataset.pageBlock : undefined
  const holds = (...words: string[]) => words.filter(w => !footer()?.includes(w))

  it('goes up from the record to the list and its frame on Esc, and stops there', () => {
    render(desk(BOARD))
    press('Enter')
    expect(footer()).toContain('esclist')
    press('Escape')
    expect(footer()).toContain('escblocks')
    expect(block()).toBeUndefined()
    press('Escape')
    press('Escape')
    expect(block()).toBe('list')
    const row = picked()
    press('Escape')
    press('ArrowDown')
    expect([block(), picked()]).toEqual(['list', row])
    expect(footer()).toMatch(/^list/)
  })

  it('keeps the keys that move and act in the footer, and runs e and n without naming them', () => {
    render(desk(BOARD))
    expect(holds('⏎', '↑↓', 'space', 'esc')).toEqual([])
    expect(footer()).not.toMatch(/epics|new/)
    press('KeyE')
    expect(screen.getByText('◆ epic')).toBeTruthy()
    press('KeyN')
    expect(screen.getByLabelText('Mode')).toBeTruthy()
  })

  const folded = () => localStorage.getItem('patrol:hero:folded')

  it.each(['KeyC', 'KeyM', 'KeyU'])('leaves the hero folded on %s and the key to the page', code => {
    render(desk(BOARD))
    press('KeyZ')
    expect(press(code)).toBe(true)
    expect(folded()).toBe('true')
  })

  it('goes up a level on Esc with the hero folded', () => {
    render(desk(BOARD))
    press('KeyZ')
    for (const code of ['Enter', 'Escape', 'Escape', 'Escape']) press(code)
    expect([block(), folded()]).toEqual(['list', 'true'])
  })

  it.each(['KeyT', 'KeyN', 'KeyV', 'KeyZ'])('runs %s once while it is held', async code => {
    render(desk(BOARD))
    const seen = () => [document.body.innerHTML, sent.mock.calls.length, folded()]
    const before = seen()
    expect(press(code, { repeat: true })).toBe(false)
    expect(seen()).toEqual(before)
    press(code)
    await waitFor(() => expect(seen()).not.toEqual(before))
  })

  it('scrolls a long report with the arrows', () => {
    render(desk(BOARD))
    press('BracketLeft')
    while (picked() !== 'run:31') press('ArrowDown')
    press('Enter')
    const body = document.querySelector<HTMLElement>('[data-desk-body]')
    if (!body) throw new Error('no body')
    Object.defineProperties(body, { clientHeight: { value: 300 }, scrollHeight: { value: 900 } })
    press('ArrowDown')
    press('ArrowDown')
    expect(body.scrollTop).toBeGreaterThan(0)
  })
})

describe('the Tasks main page', () => {
  const page = () => (
    <BoardFixture.Provider value={BOARD}>
      <TaskFixture.Provider value={DATA}>
        <Foreman q="" setQ={() => {}} />
      </TaskFixture.Provider>
    </BoardFixture.Provider>
  )

  it('draws the desk and no lists in Bridge', async () => {
    const { container } = render(page())
    await waitFor(() => expect(container.querySelector('[data-desk]')).toBeTruthy())
    expect(container.querySelector('#tasks-jira')).toBeNull()
  })

  it('draws the lists and no desk in Lookout', () => {
    Reflect.set(globalThis, 'innerWidth', 430)
    const { container } = render(page())
    expect(container.querySelector('#tasks-jira')).toBeTruthy()
    expect(container.querySelector('[data-desk]')).toBeNull()
  })
})
