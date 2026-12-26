import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { pageBlocks } from '../app/blocks'
import { testArea, testBoard } from '../fixtures/test-board'
import { GROUPS, KIT_ITEMS } from '../features/page'
import { PanelContext } from '../lib/route'
import { Conversation } from './leader/conversation'
import { setTeam } from '../lib/roster'
import { dropLocks } from '../ui/held'
import { PageMenuContext } from '../ui/page-head'
import { memberLine, MemberPage, MemberView, tabOfAnchor, type MemberData } from './team-member'
import { MEMBER_TABS } from './team-route'

import type { Run, StoredAsk } from '../api/area'
import type { Member } from '../api/roster'
import type { Cans, CommandRow, DeckLine, DeliveryPage, DeliveryRow, FeatureRow, InstructionRow } from '../api/web'
import type { AreaCard, Move, Said, SessionRow } from '../lib/types'

const hold = vi.hoisted(
  (): {
    areas: AreaCard[]
    asks: StoredAsk[]
    commands: CommandRow[]
    chats: string[]
    decks: Record<string, DeckLine[]>
    moves: Move[]
  } => ({
    areas: [],
    asks: [],
    moves: [],
    commands: [],
    chats: [],
    decks: {},
  }),
)

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () =>
    testBoard({
      areas: hold.areas,
      steward: {
        issues: [{ id: 12, category: 'bug', text: 'T', source: 'user', age: '1h', at: 1, state: 'landed' }],
        busy: 0,
        slots: 1,
        in_work: 0,
      },
      agent_chats: hold.chats,
      moves: [
        ...hold.asks.map(a => ({
          id: a.id,
          at: a.at,
          kind: 'action',
          sender: a.agent,
          text: a.text,
          command: a.command,
          dir: a.dir,
        })),
        ...hold.moves,
      ],
      commands: hold.commands,
      decks: hold.decks,
      pin_catalog: [
        {
          id: -1,
          route: 'patrol/critters/keeper',
          kind: 'member',
          widget: 'member',
          name: 'Member',
          label: 'keeper',
          cols: 2,
          rows: 1,
          sizes: ['2x1'],
          size: 's',
        },
      ],
    })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const sayMock = vi.hoisted(() => vi.fn((_agent: string, _text: string, _files?: File[]) => Promise.resolve(true)))
const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const memoryFileMock = vi.hoisted(() =>
  vi.fn((_agent: string, path: string, _signal?: AbortSignal) => Promise.resolve('# text of ' + path)),
)
const deliveriesMock = vi.hoisted(() =>
  vi.fn((_f: { member?: string }, _before: string, _signal?: AbortSignal) =>
    Promise.resolve<DeliveryPage>({
      entries: [],
      total: 0,
      window: 30,
      counts: { stuck: 0, failed: 0, retrying: 0, open: 0, settled: 0 },
    }),
  ),
)
const jobRunsMock = vi.hoisted(() =>
  vi.fn((_job: string, _before: number, _signal?: AbortSignal) => Promise.resolve({ runs: [], total: 0 })),
)
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getAreaBanter: () => new Promise(() => {}),
  getJobRuns: jobRunsMock,
  sayArea: sayMock,
  run: runMock,
  getMemoryFile: memoryFileMock,
  getDeliveryWindow: deliveriesMock,
  getMemory: () => Promise.resolve([]),
}))

const now = Math.floor(Date.now() / 1000)

const ask = (over: Partial<StoredAsk>): StoredAsk => ({
  id: 1,
  agent: 'keeper',
  run: 1,
  at: now - 30,
  text: 'ask',
  command: '',
  dir: '',
  state: 'open',
  answer: '',
  answered_at: 0,
  ...over,
})

const run = (over: Partial<Run>): Run => ({
  id: 1,
  area: 'keeper',
  kind: 'deep',
  started: now - 1000,
  ended: now - 900,
  result: 'clean',
  output: { result: 'clean', report: 'nothing to file' },
  outcome: {},
  ...over,
})

const keeper = (over: Partial<AreaCard> = {}) =>
  testArea('keeper', {
    area: { ...testArea('keeper').area, title: 'Integrity', topics: ['database', 'worktrees'] },
    ...over,
  })

const member = (over: Partial<Member> = {}): Member => ({
  role: 'keeper',
  kind: 'squirrel',
  nick: 'Keepnick',
  title: 'Keeper',
  what: 'Keeps patrol tidy',
  model: 'sonnet',
  effort: 'medium',
  roles: ['area'],
  ...over,
})

const session = (name: string, over: Partial<SessionRow> = {}): SessionRow => ({
  name,
  kind: 'step',
  state: 'running',
  ...over,
})

const delivery = (over: Partial<DeliveryRow> = {}): DeliveryRow => ({
  id: 1,
  source: 'delivery',
  recipient: 'keeper',
  member: 'keeper',
  channel: 'session',
  transport: 'queued',
  kind: 'message',
  state: 'queued',
  sender: 'patrol',
  body: 'a job failed',
  at: now - 60,
  attempts: 0,
  limit: 3,
  stuck: false,
  history: [],
  ...over,
})

const instruction = (over: Partial<InstructionRow>): InstructionRow => ({
  id: 1,
  text: 'Name every key',
  target: 'store.rule',
  source: 'user',
  state: 'on',
  ...over,
})

const data = (over: Partial<MemberData> = {}): MemberData => ({
  m: member(),
  card: keeper(),
  runs: [],
  deliveries: [],
  instructions: [],
  targets: [
    {
      id: 'store.rule',
      title: 'Store rule',
      does: 'the keeper reads it',
      repos: 'none',
      readers: ['keeper'],
      reads: [],
    },
    {
      id: 'security.rule',
      title: 'Security rule',
      does: 'the guard reads it',
      repos: 'none',
      readers: ['guard'],
      reads: [],
    },
  ],
  asks: hold.asks,
  security: testBoard().security,
  rollouts: [],
  memory: [],
  plans: [],
  ...over,
})

const view = (
  over: Partial<MemberData> = {},
  extra: { file?: number; showFile?: boolean; opens?: string; memoryText?: string; memoryFile?: string } = {},
) => render(<MemberView {...data(over)} file={0} showFile={false} {...extra} />)

const tabButtons = () => [...(screen.queryByRole('tablist')?.querySelectorAll('button') ?? [])]

const tabNames = () => tabButtons().map(t => t.getAttribute('aria-label'))

const tabButton = (name: string) => tabButtons().find(t => t.getAttribute('aria-label') === name)

const activeTab = () => document.querySelector('[role="tablist"] [aria-current]')?.getAttribute('aria-label')

const openTab = (name: string) => {
  const btn = tabButton(name)
  if (!btn) throw new Error('no tab ' + name)
  fireEvent.click(btn)
}

const withPanels = (role: string, panels: string[]) => member({ role, panels })

beforeEach(() => {
  dropLocks('')
  localStorage.clear()
  location.hash = ''
  sayMock.mockClear()
  runMock.mockClear()
  memoryFileMock.mockClear()
  hold.areas = [keeper()]
  hold.asks = []
  hold.moves = []
  hold.commands = []
  hold.chats = []
  hold.decks = {}
})

const turnIds = (container: HTMLElement) => [...container.querySelectorAll('#banter li[id]')].map(li => li.id)

describe('the banter window', () => {
  it('interleaves messages and runs by time, newest first, a message after the run at its second', () => {
    const c = keeper({
      messages: [
        { id: 1, area: 'keeper', at: now - 500, author: 'user', body: 'second', run: 3 },
        { id: 2, area: 'keeper', at: now - 2000, author: 'user', body: 'first', run: 2 },
      ],
      runs: [run({ id: 2, started: now - 1990 }), run({ id: 3, started: now - 500 })],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    expect(turnIds(container)).toEqual(['run-3', 'message-1', 'run-2', 'message-2'])
  })

  it('puts the deliveries the agent sent the user among the turns, with their answer', () => {
    const c = keeper({
      runs: [run({ id: 2, started: now - 2000 })],
      sent: [{ id: 7, at: now - 1000, kind: 'action', text: 'prune', state: 'done', answer: 'pruned' }],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    expect(turnIds(container)).toEqual(['said-7', 'run-2'])
    expect(container.textContent).toContain('pruned')
  })

  it('keeps every run, message and delivery, and places a reset at its time', () => {
    const c = keeper({
      resets: [{ at: now - 250, by: 'user' }],
      messages: [
        { id: 1, area: 'keeper', at: now - 5000, author: 'user', body: 'old', run: 2 },
        { id: 2, area: 'keeper', at: now - 300, author: 'user', body: 'taken by the open run', run: 4 },
        { id: 3, area: 'keeper', at: now - 100, author: 'user', body: 'queued' },
      ],
      runs: [
        run({ id: 2, started: now - 4990 }),
        run({ id: 3, started: now - 3990 }),
        run({ id: 4, started: now - 290, ended: undefined }),
      ],
      sent: [{ id: 7, at: now - 1000, run: 3, kind: 'action', text: 'old', state: 'open' }],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    const items = [...container.querySelectorAll('#banter ul > li')]
    expect(items.map(li => li.id || 'reset')).toEqual([
      'message-3',
      'reset',
      'run-4',
      'message-2',
      'said-7',
      'run-3',
      'run-2',
      'message-1',
    ])
  })
})

describe('MemberView hero', () => {
  const idle = () => keeper({ runs: [run({ ended: now - 60 })] })

  it('says a line of the member’s deck while idle, Idle without one', () => {
    hold.decks = { keeper: [{ text: '2 runs today' }], coder: [{ text: 'not mine' }] }
    view({ card: idle() })
    expect(screen.getByText('2 runs today')).toBeTruthy()
    expect(screen.queryByText('Idle')).toBeNull()
    expect(screen.queryByText('not mine')).toBeNull()
    cleanup()
    hold.decks = {}
    view({ card: idle() })
    expect(screen.getByText('Idle')).toBeTruthy()
  })

  it('draws an act line: the run at work, the last run idle, the reason away', () => {
    const line = (c: HTMLElement) => c.querySelector('[data-act]')?.textContent
    const lines: (string | null | undefined)[] = []
    const one = (over: Partial<MemberData>) => {
      lines.push(line(view(over).container))
      cleanup()
    }
    one({ card: idle(), runs: [{ session: session('area:keeper:1'), text: 'tidying the db' }] })
    one({ card: idle() })
    one({ card: keeper({ runs: [] }) })
    expect(lines).toEqual(['tidying the db', 'last run 1m ago · clean', 'back when work comes'])
    for (const text of lines) expect(text).not.toMatch(/working|idle|away/i)
  })

  it('memberLine: waits for a message with no finished run, just now for a fresh one', () => {
    const ms = now * 1000
    expect(memberLine(false, [], [], false, false, ms)).toBe('waits for a message')
    expect(memberLine(false, [], [run({ ended: now, result: '' })], false, false, ms)).toBe('last run just now')
    expect(memberLine(false, [], [], true, false, ms)).toBe('')
    const row = { kind: 'message', id: 4, anchor: 'message-4' }
    expect(memberLine(false, [], [], false, false, ms, { reason: 'usage held', queue: [row] })).toBe(
      'usage held · 1 waiting',
    )
    expect(memberLine(false, [], [], false, false, ms, { next: 'deep', queue: [row, row] })).toBe(
      'starts next: deep · 2 waiting',
    )
    expect(memberLine(false, [], [], false, false, ms, { reason: 'usage held' })).toBe('waits for a message')
    expect(memberLine(false, [], [], true, false, ms, { reason: 'usage held', queue: [row] })).toBe(
      'usage held · 1 waiting',
    )
    expect(memberLine(false, [], [], true, true, ms, { reason: 'usage held', queue: [row] })).toBe('')
    const working = [{ session: session('area:keeper:9'), text: 'tidying' }]
    expect(memberLine(true, working, [], false, false, ms, { reason: 'busy with run 9', queue: [row] })).toBe(
      'tidying · busy with run 9 · 1 waiting',
    )
  })

  it('draws the Queue block in the dispatcher’s order, each row linking to its record', () => {
    const queue = [
      { kind: 'message', id: 4, author: 'user', text: 'why?', at: now - 60, anchor: 'message-4' },
      { kind: 'finding', id: 8, author: 'job:keeper/disk', text: 'disk full', at: now - 30, anchor: 'message-8' },
      { kind: 'deep', id: 3, author: 'user', text: 'deep pass', anchor: 'panel-jobs' },
    ]
    const { container } = view({ card: keeper({ wait: { reason: 'deep slots full (1 of 1)', queue } }) })
    expect(tabNames()).toEqual(['Banter', 'Queue', 'Pins'])
    expect(container.querySelector('#st-area-queue')).toBeNull()
    openTab('Queue')
    expect(container.querySelector('#st-area-queue p')?.textContent).toBe('deep slots full (1 of 1)')
    const links = [...container.querySelectorAll<HTMLAnchorElement>('#st-area-queue a')]
    expect(links.map(a => a.getAttribute('href')?.split('#').pop())).toEqual(['message-4', 'message-8', 'panel-jobs'])
    expect(links.map(a => a.textContent)).toEqual([
      expect.stringContaining('why?'),
      expect.stringContaining('disk full'),
      expect.stringContaining('deep pass'),
    ])
    cleanup()
    const full = { card: keeper({ wait: { queue } }) }
    const { rerender } = view(full)
    const show = (over: Partial<MemberData>) => rerender(<MemberView {...data(over)} file={0} showFile={false} />)
    openTab('Queue')
    show({ card: keeper({ wait: { reason: 'usage held' } }) })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
    show(full)
    expect(activeTab()).toBe('Banter')
  })

  it('shows the nick, the name, the roles, the model and effort, read-only, scope, topics and intervals', () => {
    const { container } = view({ m: member({ roles: ['area', 'expert'] }) })
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Keepnick')
    const hero = container.firstElementChild?.textContent ?? ''
    for (const text of ['keeper', 'area', 'expert', 'sonnet · medium', 'read-only', 'scope patrol']) {
      expect(hero, text).toContain(text)
    }
    expect(hero).not.toContain('database, worktrees')
    expect(screen.getByText('scope patrol').getAttribute('title')).toContain('database, worktrees')
    expect(hero).toContain('every 1d')
    expect(hero).toContain('deep 7d')
  })

  const titleLine = (c: HTMLElement) =>
    [...(c.querySelector('[data-testid="title-buttons"]')?.querySelectorAll('a, button:not([aria-hidden])') ?? [])].map(
      e => e.getAttribute('aria-label') ?? e.getAttribute('title'),
    )
  const openMore = () =>
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
  const items = () => [...screen.getByRole('menu').children]
  const rows = () => items().map(i => i.textContent)
  const row = (label: string) => items().find(i => i.textContent === label)

  it('draws the actions as icons in the title line, all of them in ⋯, no Deep pass', () => {
    const { container } = view({ m: member({ prompts: ['.claude/agents/keeper.md'] }) })
    expect(titleLine(container)).toEqual(['Message', 'Chat', 'More'])
    expect(screen.queryByRole('group', { name: 'Actions' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Deep pass' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Message' }).getAttribute('href')).toBe(
      '#/patrol/critters/keeper#st-area-talk',
    )
    openMore()
    expect(rows()).toEqual(['Message', 'Chat'])
  })

  it('draws no action and no ⋯ for a member with neither card nor agent file', () => {
    const { container } = view({ m: member({ role: 'coder', prompts: undefined }), card: undefined })
    expect(titleLine(container)).toEqual([])
  })

  it('keeps the one run’s Stop first in the title line and lists several runs with their Stops', () => {
    const one = { session: session('item:405:coder:1'), text: '#405' }
    const designerCard = { m: member({ role: 'designer', prompts: ['.claude/agents/designer.md'] }) }
    const single = view({ ...designerCard, runs: [one] })
    expect(titleLine(single.container)).toEqual(['Stop item:405:coder:1', 'Message', 'Chat', 'More'])
    expect(single.container.textContent).not.toContain('item:405:coder:1')
    openMore()
    expect(rows()).toEqual(['Stop item:405:coder:1', 'Message', 'Chat', 'Sketch'])
    single.unmount()

    const { container } = view({
      ...designerCard,
      runs: [one, { session: session('item:391:coder:1'), text: '#391' }],
    })
    expect(titleLine(container)).toEqual(['Message', 'Chat', 'Sketch', 'More'])
    expect(container.textContent).toContain('×2')
    const slot = container.querySelector('[data-testid="page-slot"]')
    const stops = screen.getAllByRole('button', { name: /^Stop item:/ })
    expect(stops).toHaveLength(2)
    expect(stops.every(b => slot?.contains(b))).toBe(true)
  })

  it('opens the Sketch launch from ⋯ when it is past the third title button', () => {
    view({
      m: member({ role: 'designer', prompts: ['.claude/agents/designer.md'] }),
      runs: [{ session: session('item:405:coder:1'), text: '#405' }],
    })
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
    openMore()
    fireEvent.click(row('Sketch') ?? document.body)
    expect(screen.getByRole('button', { name: 'Start' })).toBeTruthy()
  })

  it('keeps an open launch and its picks when a run starts', () => {
    hold.chats = ['designer']
    const designer = member({ role: 'designer', prompts: ['.claude/agents/designer.md'] })
    const { container, rerender } = view({ m: designer })
    fireEvent.pointerDown(screen.getByRole('button', { name: /^Sketch/ }), { button: 0, ctrlKey: false })
    fireEvent.click(screen.getByRole('radio', { name: 'Fresh' }))
    const runs = [{ session: session('item:405:coder:1'), text: '#405' }]
    rerender(<MemberView {...data({ m: designer, runs })} file={0} showFile={false} />)
    expect(screen.getByRole('radio', { name: 'Fresh' }).getAttribute('aria-checked')).toBe('true')
    expect(titleLine(container).slice(0, 3)).toEqual(['Stop item:405:coder:1', 'Message', 'Sketch'])
  })

  it('puts Close chat first, with no Stop, while the member’s chat is the one run', () => {
    const { container } = view({
      m: member({ role: 'designer', prompts: ['.claude/agents/designer.md'] }),
      card: keeper({ runs: [run({ id: 9, kind: 'chat', ended: undefined })] }),
      runs: [{ session: session('chat-agent-designer', { kind: 'chat' }), text: 'chat' }],
    })
    expect(titleLine(container).slice(0, 3)).toEqual(['Close chat', 'Message', 'Go to chat'])
    expect(screen.queryByRole('button', { name: /^Stop/ })).toBeNull()
  })

  it('merges the roles into one meta line under the title', () => {
    const { container } = view({ m: member({ roles: ['area', 'expert'] }) })
    const meta = [...container.querySelectorAll('div')].find(d => d.textContent?.startsWith('area · expert · sonnet'))
    expect(meta).toBeTruthy()
    expect([...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)).toEqual(['keeper'])
  })

  it('shows the features as chips in the hero, the lead ones first, each linking its page', () => {
    const features: FeatureRow[] = [
      { name: 'plugins', live: true, ready: true, team: ['keeper'] },
      { name: 'repositories', live: true, ready: false, holder: 'git', lead: 'keeper', team: [] },
      { name: 'docker', live: true, ready: true, team: ['tester'] },
      { name: 'net', live: true, ready: true, expert: 'keeper' },
      { name: 'issues', live: true, ready: true, lead: 'keeper', expert: 'keeper' },
    ]
    view({ features })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
    const chips = [...screen.getByRole('group', { name: 'Features' }).querySelectorAll('a')]
    expect(chips.map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/repositories',
      '#/patrol/feature/issues',
      '#/patrol/feature/net',
      '#/patrol/feature/plugins',
    ])
    expect(chips.map(a => a.textContent)).toEqual(['repositories', 'issues', 'net', 'plugins'])
  })

  it('draws an Access tab with a row per seat linking its feature, with its verbs', () => {
    const features: FeatureRow[] = [
      {
        name: 'issues',
        live: true,
        ready: true,
        seats: [{ agent: 'keeper', verbs: ['issue list', 'issue show'] }],
      },
      { name: 'net', live: true, ready: true, seats: [{ agent: 'other' }] },
      { name: 'roadmap', live: true, ready: true, seats: [{ agent: 'keeper' }] },
    ]
    view({ features })
    expect(tabNames()).toEqual(['Banter', 'Access', 'Pins'])
    openTab('Access')
    const link = screen.getByRole('link', { name: 'issues' })
    expect(link.getAttribute('href')).toBe('#/patrol/feature/issues')
    expect(link.parentElement?.parentElement?.textContent).toContain('2 verbsissue list · issue show')
    const bare = screen.getByRole('link', { name: 'roadmap' }).parentElement?.parentElement
    expect(bare?.textContent).toBe('roadmapno verbs')
    expect(bare?.querySelector('details')).toBeNull()
    expect(screen.queryByRole('link', { name: 'net' })).toBeNull()
  })

  it('windows the Access seats at ten rows with Show more 1 and folds the verbs', () => {
    const features: FeatureRow[] = Array.from({ length: 11 }, (_, k) => ({
      name: 'f' + k,
      live: true,
      ready: true,
      seats: [{ agent: 'keeper', verbs: ['a', 'b', 'c'] }],
    }))
    view({ features })
    openTab('Access')
    expect(screen.queryByRole('link', { name: 'f10' })).toBeNull()
    expect(screen.getAllByText('3 verbs')).toHaveLength(10)
    expect(screen.getAllByText('3 verbs')[0].closest('details')?.open).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(screen.getByRole('link', { name: 'f10' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
  })

  it('draws an Access tab with the run output for a member with outputs and no seats', () => {
    view({ m: member({ outputs: ['issues', 'broken'] }), features: [] })
    expect(tabNames()).toEqual(['Banter', 'Access', 'Pins'])
    openTab('Access')
    expect(screen.getByText('Run output').nextElementSibling?.textContent).toBe('issues · broken')
  })

  it('draws no Access tab for an agent without seats', () => {
    view({ features: [{ name: 'net', live: true, ready: true, seats: [{ agent: 'other' }] }] })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
  })

  it('draws the features as plain links on an `also in` line: no border, size-4 icon, lead in the accent', () => {
    const features: FeatureRow[] = [
      { name: 'issues', live: true, ready: true, lead: 'keeper' },
      { name: 'net', live: true, ready: true, expert: 'keeper' },
    ]
    view({ features })
    const group = screen.getByRole('group', { name: 'Features' })
    expect(group.firstElementChild?.textContent).toBe('also in')
    const chips = [...group.querySelectorAll('a')]
    for (const a of chips) {
      expect(a.className).not.toMatch(/border|bg-raised|h-6/)
      expect(a.className).toContain('hover:underline')
      expect(a.querySelector('svg')?.getAttribute('class')).toContain('size-4')
    }
    expect(chips[0].className).toContain('text-accent')
    expect(chips[1].className).toContain('text-mute')
  })

  it('draws no feature chips for a member in no feature', () => {
    view({ features: [{ name: 'docker', live: true, ready: true, team: ['tester'] }] })
    expect(screen.queryByRole('group', { name: 'Features' })).toBeNull()
  })

  it('lists the card’s runs as History, newest first, each linking its run, ten shown and the rest on Show more 1', () => {
    const runs = Array.from({ length: 11 }, (_, i) =>
      run({
        id: i + 1,
        started: now - 1000 + (i + 1) * 10,
        ...(i === 10 && { kind: 'message', tokens: 84000, minutes: 6 }),
      }),
    )
    const { container } = view({ card: keeper({ runs }) })
    openTab('History')
    const history = container.querySelector('#st-area-history')
    const links = () => [...(history?.querySelectorAll('li a') ?? [])].map(a => a.getAttribute('href'))
    expect(links()).toHaveLength(10)
    expect(links()[0]).toBe('#/patrol/critters/keeper#run-11')
    expect(links()[9]).toBe('#/patrol/critters/keeper#run-2')
    expect(history?.querySelector('li')?.textContent).toContain('message')
    expect(history?.querySelector('li')?.textContent).toContain('clean')
    expect(history?.querySelector('li')?.textContent).toContain('84k tokens')
    expect(history?.querySelector('li')?.textContent).toContain('6 min')
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(links()).toHaveLength(11)
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
  })

  it('draws no History tab for a member without runs', () => {
    view({ card: keeper({ runs: [] }) })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
  })

  it('says writes for a member that writes its own folder, and nothing for one without the area role', () => {
    const { container, unmount } = view({ m: member({ writes: true }) })
    expect(container.textContent).toContain('writes')
    expect(container.textContent).not.toContain('read-only')
    unmount()
    const step = view({ m: member({ role: 'coder', nick: 'Codenick', roles: ['step'] }), card: undefined })
    expect(step.container.textContent).not.toContain('read-only')
    expect(step.container.textContent).not.toContain('writes')
  })

  const chat = () => screen.queryByRole('button', { name: 'Chat' })
  const agentFile = { prompts: ['.claude/agents/keeper.md'] }

  const launch = async (name: string) => {
    fireEvent.pointerDown(screen.getByRole('button', { name: new RegExp('^' + name) }), { button: 0, ctrlKey: false })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    })
  }

  it('sends agent-chat with the agent from the chat popover', async () => {
    view({ m: member(agentFile) })
    await launch('Chat')
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'keeper' })
  })

  const sketch = () => screen.queryByRole('button', { name: /^Sketch/ })
  const designerFile = { role: 'designer', prompts: ['.claude/agents/designer.md'] }
  const openChat = { card: keeper({ runs: [run({ id: 9, kind: 'chat', ended: undefined })] }) }

  // Before the send case: a sent command keeps the same button busy for a moment.
  it('makes Sketch inert while the chat is open, live otherwise', () => {
    const open = view({ m: member(designerFile), ...openChat })
    expect(sketch()).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const item = [...screen.getByRole('menu').children].find(i => i.textContent === 'Sketch')
    expect(item?.getAttribute('aria-disabled')).toBe('true')
    expect(item?.getAttribute('title')).toMatch(/chat.*close it first/)
    open.unmount()

    const deep = view({
      m: member(designerFile),
      card: keeper({ runs: [run({ id: 2, kind: 'deep', ended: undefined })] }),
    })
    expect(sketch()?.getAttribute('aria-disabled')).toBeNull()
    expect(chat()).not.toBeNull()
    deep.unmount()

    view({ m: member(designerFile) })
    expect(sketch()?.getAttribute('aria-disabled')).toBeNull()
  })

  it('has no Continue in the designer’s sketch popover without an old chat', () => {
    view({ m: member(designerFile) })
    fireEvent.pointerDown(screen.getByRole('button', { name: /^Sketch/ }), { button: 0, ctrlKey: false })
    expect(screen.getByRole('button', { name: 'Start' })).toBeTruthy()
    expect(screen.queryByRole('radio', { name: 'Continue' })).toBeNull()
  })

  it('sends agent-sketch with session=new from the designer’s popover once Fresh is picked', async () => {
    hold.chats = ['designer']
    view({ m: member(designerFile) })
    fireEvent.pointerDown(screen.getByRole('button', { name: /^Sketch/ }), { button: 0, ctrlKey: false })
    fireEvent.click(screen.getByRole('radio', { name: 'Fresh' }))
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    })
    expect(runMock).toHaveBeenCalledWith('agent-sketch', { name: 'designer', session: 'new' })
  })

  it('has no sketch icon on another agent, nor on a designer without its file', () => {
    const other = view({ m: member(agentFile) })
    expect(sketch()).toBeNull()
    other.unmount()
    view({ m: member({ role: 'designer', prompts: undefined }) })
    expect(sketch()).toBeNull()
  })

  it('shows the chat icon on a member with deep off', () => {
    view({ m: member(agentFile), card: keeper({ deep_every: undefined }) })
    expect(chat()).not.toBeNull()
  })

  it.each([
    [
      'the planner',
      { role: 'planner', roles: ['planner'], prompts: ['.claude/skills/task-start/SKILL.md', 'CLAUDE.md'] },
    ],
    ['a member whose prompts name another agent file', { role: 'review', prompts: ['.claude/agents/reviewer.md'] }],
    ['a member without prompts', { role: 'shell', prompts: undefined }],
  ])('has no chat icon on %s', (_, over) => {
    view({ m: member(over) })
    expect(chat()).toBeNull()
  })

  it('draws no stack and no Stop for a member that does nothing', () => {
    const { container } = view()
    expect(container.textContent).not.toContain('×')
    expect(screen.queryByRole('button', { name: /^Stop/ })).toBeNull()
  })

  it('shows a failed command of the agent, not one of another target', () => {
    const reason = 'designer has chat run #786 open; start the sketch once it ends'
    hold.commands = [
      { target: 'designer', cmd: 'agent-sketch', state: 'failed', error: reason, ts: 60 },
      { target: 'keeper', cmd: 'area-deep', state: 'failed', error: 'queue full', ts: 60 },
    ]
    view({ m: member(designerFile) })
    expect(screen.getByRole('alert').textContent).toBe('agent-sketch failed: ' + reason)
    expect(screen.queryByText(/queue full/)).toBeNull()
  })

  it('offers go-to and close while the chat is open', async () => {
    view({ m: member(designerFile), ...openChat })
    expect(chat()).toBeNull()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Go to chat' }))
    })
    expect(runMock).toHaveBeenCalledWith('focus', { name: 'chat-agent-designer' })
    const close = screen.getByRole('button', { name: 'Close chat' })
    fireEvent.click(close)
    expect(runMock).toHaveBeenCalledTimes(1)
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Close chat|Confirm/ }))
    })
    expect(runMock).toHaveBeenCalledWith('session-stop', { name: 'chat-agent-designer' })
  })
})

describe('MemberView wide', () => {
  const wide = (over: Partial<MemberData> = {}) =>
    render(
      <PanelContext.Provider value={false}>
        <MemberView {...data(over)} file={0} showFile={false} />
      </PanelContext.Provider>,
    )

  it('draws the hero with the head in its band: one scene, title line and feature chips', () => {
    const features: FeatureRow[] = [{ name: 'issues', live: true, ready: true, lead: 'keeper' }]
    const { container } = wide({ m: member({ prompts: ['.claude/agents/keeper.md'] }), features })
    const hero = container.querySelector('[data-hero]')
    expect(container.querySelectorAll('[data-hero]')).toHaveLength(1)
    expect(hero?.querySelectorAll('[data-testid="scene"]')).toHaveLength(1)
    expect(hero?.querySelector('[data-testid="title-buttons"]')).not.toBeNull()
    expect(hero?.contains(screen.getByRole('heading', { level: 1 }))).toBe(true)
    expect(screen.getAllByRole('group', { name: 'Features' })).toHaveLength(1)
  })

  it('keeps the head, the agent’s failed command alert once, History and the tabs', () => {
    hold.commands = [
      { target: 'keeper', cmd: 'agent-sketch', state: 'failed', error: 'chat run open', ts: 60 },
      { target: 'guard', cmd: 'area-deep', state: 'failed', error: 'queue full', ts: 60 },
    ]
    const { container } = wide({ card: keeper({ runs: [run({ id: 4 })] }) })
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Keepnick')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getByRole('alert').textContent).toBe('agent-sketch failed: chat run open')
    expect(screen.queryByText(/queue full/)).toBeNull()
    expect(container.querySelector('#st-area-history')).toBeNull()
    expect(tabNames()).toEqual(['Banter', 'History', 'Pins'])
  })
})

describe('MemberView page menu item', () => {
  const PIN = { label: 'Copy link', onSelect: () => {} }
  const pinned = (panel: boolean) =>
    render(
      <PanelContext.Provider value={panel}>
        <PageMenuContext.Provider value={[PIN]}>
          <MemberView {...data()} file={0} showFile={false} />
        </PageMenuContext.Provider>
      </PanelContext.Provider>,
    )
  const open = (el: HTMLElement) => fireEvent.pointerDown(el, { button: 0, ctrlKey: false })

  it('shows it once at 430px, in the hero’s ⋯', () => {
    const { container } = pinned(true)
    const more = screen.getAllByRole('button', { name: 'More' })
    expect(more).toHaveLength(1)
    expect(container.querySelector('[data-testid="title-buttons"]')?.contains(more[0])).toBe(true)
    open(more[0])
    expect([...screen.getByRole('menu').children].map(i => i.textContent)).toEqual(['Message', 'Copy link'])
  })

  it('shows it once in Bridge too, in the hero’s ⋯', () => {
    const { container } = pinned(false)
    const more = screen.getAllByRole('button', { name: 'More' })
    expect(more).toHaveLength(1)
    expect(container.querySelector('[data-testid="title-buttons"]')?.contains(more[0])).toBe(true)
    open(more[0])
    expect([...screen.getByRole('menu').children].map(i => i.textContent)).toEqual(['Message', 'Copy link'])
  })
})

describe('MemberView tabs', () => {
  it('draws Banter, Inbox, Jobs, Memory, Instructions, Pins and Prompt in order, then the panels', () => {
    view({
      memory: ['notes.md'],
      m: member({ prompts: ['.claude/agents/keeper.md'], panels: ['disk'] }),
      card: keeper({
        jobs: [{ id: 1, job: 'keeper/check', owner: 'keeper', started: now - 60, ended: now - 50, exit: 0 }],
        subscriptions: [{ id: 7, kind: 'job.failed', text: 'look' }],
      }),
      instructions: [instruction({})],
    })
    expect(tabNames()).toEqual(['Banter', 'Inbox', 'Jobs', 'Memory', 'Instructions', 'Pins', 'Prompt'])
    expect(tabNames()).not.toContain('Features')
  })

  it('draws the Plans tab only for an agent with plans', () => {
    const { unmount } = view()
    expect(tabNames()).not.toContain('Plans')
    unmount()
    view({ plans: [{ agent: 'keeper', slug: 'pond', state: 'open', closed: 0, total: 0, at: now, items: [] }] })
    expect(tabNames().slice(0, 2)).toEqual(['Banter', 'Plans'])
  })

  it('lists the critter widget on the Pins tab, with a Pin icon and no trash', () => {
    view()
    openTab('Pins')
    expect(screen.queryByTitle('Pin to Patrol')).toBeNull()
    fireEvent.click(screen.getAllByRole('option')[0])
    expect(screen.getByTitle('Pin to Patrol')).toBeTruthy()
    expect(screen.getAllByText('keeper').length).toBeGreaterThan(0)
    expect(screen.queryByRole('button', { name: /Remove/ })).toBeNull()
  })

  it('draws Banter with no head in its body, its count on the tab, and no slot on a tab with nothing to count', () => {
    const { container } = view({
      card: keeper({ messages: [{ id: 1, area: 'keeper', at: now - 60, author: 'user', body: 'ping' }] }),
      deliveries: [delivery()],
      memory: [],
    })
    expect(container.querySelector('#st-area-talk h2')).toBeNull()
    expect(tabButton('Banter')?.textContent).toMatch(/1$/)
    cleanup()
    view({ card: keeper() })
    expect(tabButton('Banter')?.querySelector('.tabular-nums')).toBeNull()
    expect(tabButton('Banter')?.textContent).toBe('BanterBanter')
  })

  it('draws the tabs on one line, never wrapped', () => {
    view({ m: withPanels('keeper', ['kit']) })
    const strip = screen.getByRole('tablist')
    expect(strip.className).toContain('overflow-x-auto')
    expect(strip.className).not.toContain('flex-wrap')
  })

  it('does not draw an empty tab', () => {
    view()
    expect(tabNames()).toEqual(['Banter', 'Pins'])
  })

  describe('the user’s Messages tab', () => {
    const said = (id: number, over: Partial<Said> = {}): Said => ({
      id,
      at: now - 100 + id,
      kind: 'message',
      text: 'result ' + id,
      state: 'open',
      ...over,
    })
    const user = member({ role: 'user', kind: 'user', nick: '', title: 'You', roles: ['user'] })
    const page = (areas: AreaCard[]) => {
      hold.areas = areas
      return render(<MemberPage {...{ role: 'user' }} />)
    }

    beforeEach(() => setTeam([{ id: 'u', title: 'U', what: '', members: [user] }]))

    it('lists the open messages of two senders with Read, first among the tabs, the open count on it', () => {
      const { container } = page([
        keeper({ sent: [said(1), said(2, { state: 'read' })] }),
        testArea('guard', { sent: [said(3)] }),
      ])
      expect(tabButtons()[0].getAttribute('aria-label')).toBe('Messages')
      expect(tabButtons()[0].textContent).toMatch(/2$/)
      const ids = [...container.querySelectorAll('li[id^="said-"]')].map(li => li.id)
      expect(ids).toEqual(['said-3', 'said-1', 'said-2'])
      expect(screen.getAllByRole('button', { name: /Read/ })).toHaveLength(2)
      expect(container.textContent).toContain('KEEPER')
      expect(container.textContent).toContain('GUARD')
    })

    it('lists an unread message that is outside its sender’s sent window', () => {
      const move = (id: number, sender: string): Move => ({
        id,
        at: now - 100 + id,
        kind: 'message',
        sender,
        text: 'result ' + id,
      })
      hold.moves = [move(1, 'keeper'), move(2, 'foreman'), move(3, 'keeper')]
      const { container } = page([keeper({ sent: [said(3), said(4, { state: 'read' })] })])
      expect(tabButtons()[0].textContent).toMatch(/3$/)
      const ids = [...container.querySelectorAll('li[id^="said-"]')].map(li => li.id)
      expect(ids).toEqual(['said-3', 'said-2', 'said-1', 'said-4'])
      expect(screen.getAllByRole('button', { name: /Read/ })).toHaveLength(3)
      expect(container.querySelector('#said-2 a')?.textContent).toBe('foreman')
    })

    it('sends delivery-read with the id of the message Read is under', async () => {
      page([keeper({ sent: [said(1)] })])
      fireEvent.click(screen.getByRole('button', { name: /Read/ }))
      await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [1] }))
    })

    it('puts nothing but the tab body under the tab strip', () => {
      page([keeper({ sent: [said(1)] })])
      const strip = screen.getByRole('tablist')
      expect(strip.nextElementSibling).toBeNull()
      expect(strip.parentElement?.parentElement?.nextElementSibling?.querySelector('#st-area-messages')).not.toBeNull()
    })

    it('shows 10 of eleven messages and the eleventh on Show more 1', () => {
      const { container } = page([keeper({ sent: Array.from({ length: 11 }, (_, i) => said(i + 1)) })])
      expect(container.querySelectorAll('li[id^="said-"]')).toHaveLength(10)
      fireEvent.click(screen.getByText('Show more 1'))
      expect(container.querySelectorAll('li[id^="said-"]')).toHaveLength(11)
    })

    it('links the sender of each row to its message in the sender’s banter', () => {
      const { container } = page([keeper({ sent: [said(1)] })])
      expect(container.querySelector('#said-1 a')?.getAttribute('href')).toBe('#/team/keeper#said-1')
    })

    it('draws no Messages tab for another member nor without messages', () => {
      view()
      expect(tabNames()).toEqual(['Banter', 'Pins'])
      cleanup()
      page([keeper()])
      expect(tabNames()).not.toContain('Messages')
    })
  })

  it('opens a step agent with no area card on its tabs, none when it has none', () => {
    const coder = member({ role: 'coder', nick: 'Codenick', roles: ['step'], prompts: ['.claude/agents/coder.md'] })
    const first = view({ m: coder, card: undefined })
    expect(tabNames()).toEqual(['Pins', 'Prompt'])
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Codenick')
    first.unmount()

    const planner = view({ m: member({ role: 'planner', nick: 'Plotnick', roles: ['planner'] }), card: undefined })
    expect(tabNames()).toEqual(['Pins'])
    expect(planner.container.textContent).toContain('Plotnick')
  })

  it('lists the subscriptions as Listens to above the member’s deliveries', () => {
    const { container } = view({
      card: keeper({
        subscriptions: [
          {
            id: 7,
            kind: 'item.state',
            item: 12,
            delay: '24h',
            standing: true,
            text: 'read patrol.log for slow board builds',
          },
          { id: 9, at: now + 3600, text: 'check the store item' },
        ],
      }),
      deliveries: [delivery({ body: 'a job failed' })],
    })
    openTab('Inbox')
    const subs = container.querySelector('#st-area-subscriptions')
    expect(subs?.textContent).toContain('Listens to')
    expect(subs?.textContent).toContain('#7')
    expect(subs?.textContent).toContain('item.state · item 12')
    expect(subs?.querySelector('li')?.textContent).toContain('landed')
    expect(subs?.textContent).toContain('after 24h')
    expect(subs?.textContent).toContain('standing')
    expect(subs?.textContent).toContain('read patrol.log for slow board builds')
    expect(subs?.textContent).toContain('#9')
    const deliveries = container.querySelector('#st-area-deliveries')
    expect(deliveries?.textContent).toContain('a job failed')
    const order = subs?.compareDocumentPosition(deliveries ?? document.body) ?? 0
    expect(order & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('the Deliveries tab reads the member window', async () => {
    setTeam([{ id: 'd', title: 'D', what: '', members: [member()] }])
    const rows = Array.from({ length: 30 }, (_, i) => delivery({ id: i + 1, at: now - i, body: 'job ' + (i + 1) }))
    deliveriesMock.mockResolvedValueOnce({
      entries: rows,
      total: 35,
      before: `${rows[29].at}:delivery:30`,
      window: 30,
      counts: { stuck: 0, failed: 0, retrying: 0, open: 35, settled: 0 },
    })
    render(<MemberPage {...{ role: 'keeper' }} />)

    await waitFor(() => expect(deliveriesMock.mock.calls[0]?.slice(0, 2)).toEqual([{ member: 'keeper' }, '']))
    await waitFor(() => expect(tabButton('Inbox')).toBeTruthy())
    openTab('Inbox')
    expect(await screen.findByText('job 30')).toBeTruthy()
    expect(tabButton('Inbox')?.textContent).toContain('35')
    expect(screen.getByRole('button', { name: 'Show more 5' })).toBeTruthy()
  })

  it('opens the tab its address names, and another one when the address moves', async () => {
    const { rerender } = render(<MemberPage {...{ role: 'keeper', part: 'pins' }} />)
    expect(activeTab()).toBe('Pins')
    rerender(<MemberPage {...{ role: 'keeper', part: 'banter' }} />)
    await waitFor(() => expect(activeTab()).toBe('Banter'))
  })

  it('opens the Memory file its address names', async () => {
    view({ memory: ['notes.md', 'plans/a.md'] }, { opens: 'memory', memoryFile: 'plans/a.md' })
    await waitFor(() => expect(memoryFileMock.mock.calls.at(-1)?.slice(0, 2)).toEqual(['keeper', 'plans/a.md']))
  })

  it('links the Deliveries of the Inbox to the member’s Deliveries page', () => {
    view({ deliveries: [delivery()] })
    openTab('Inbox')
    expect(screen.getByLabelText('Open Deliveries').getAttribute('href')).toBe('#/patrol/feature/bus/deliveries/keeper')
  })

  it('shows the deliveries alone when the member listens to nothing', () => {
    const { container } = view({ deliveries: [delivery()] })
    openTab('Inbox')
    expect(container.querySelector('#st-area-subscriptions')).toBeNull()
    expect(container.querySelector('#st-area-deliveries')).not.toBeNull()
  })

  it('shows a failed job with its output folded', () => {
    const { container } = view({
      card: keeper({
        jobs: [
          {
            id: 1,
            job: 'keeper/check-app',
            owner: 'keeper',
            started: now - 60,
            ended: now - 50,
            exit: 2,
            output: 'FAIL TestX',
          },
          {
            id: 2,
            job: 'keeper/check-db',
            owner: 'keeper',
            started: now - 60,
            ended: now - 55,
            exit: 0,
            output: 'fine',
          },
          { id: 3, job: 'keeper/check-net', owner: 'keeper', started: now - 60, ended: now - 56, exit: 2 },
        ],
      }),
    })
    openTab('Jobs')
    const jobs = container.querySelector('#st-area-jobs')
    expect(jobs?.querySelector('h2')).toBeNull()
    expect(jobs?.textContent).toContain('keeper/check-app')
    expect([...(jobs?.querySelectorAll('.t-claude') ?? [])].map(e => e.textContent)).toContain('finding')
    expect([...(jobs?.querySelectorAll('.t-fail') ?? [])].map(e => e.textContent).filter(Boolean)).toEqual(['failed'])
    const folds = jobs?.querySelectorAll('details') ?? []
    expect(folds.length).toBe(1)
    expect(folds[0].open).toBe(false)
    expect(folds[0].textContent).toContain('FAIL TestX')
  })

  it('lists the deep job first with its period, hold, area run link and a ▶ that sends area-deep', async () => {
    // Another agent than keeper: an earlier test's area-deep keeper still holds that button busy.
    const deep = {
      name: 'steward/deep',
      label: 'deep',
      owner: 'steward',
      does: [],
      state: 'ok' as const,
      every: '1d',
      paused: true,
      held: 'intake off',
      ran: now - 60,
      area_run: 12,
      queued_by: 'renovator',
      queued_why: 'the brief changed',
    }
    const { container } = view({ m: member({ role: 'steward' }), card: testArea('steward', { deep }) })
    expect(tabNames()).toContain('Jobs')
    openTab('Jobs')
    const first = container.querySelector('#st-area-jobs li')
    expect(first?.textContent).toContain('steward/deep')
    expect(first?.textContent).toContain('held · intake off')
    expect(first?.textContent).toContain('queued by renovator')
    expect(first?.textContent).toContain('the brief changed')
    expect(first?.textContent).toContain('every 1d')
    expect(screen.getByRole('link', { name: 'run 12' }).getAttribute('href')).toContain('area_run/12')
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Run steward/deep' }))
    })
    expect(runMock).toHaveBeenCalledWith('area-deep', { name: 'steward' })
  })

  it('opens the last deep run as a chat, Continue only with its conversation kept', async () => {
    const deep = (can: Cans) => ({
      name: 'store/deep',
      label: 'deep',
      owner: 'keeper',
      does: [],
      state: 'ok' as const,
      every: '1d',
      ran: now - 60,
      area_run: 12,
      can,
    })
    const first = view({ card: keeper({ deep: deep({ fresh: true }) }) })
    openTab('Jobs')
    expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Fresh' })).toBeTruthy()
    first.unmount()
    view({ card: keeper({ deep: deep({ continue: true, fresh: true }) }) })
    openTab('Jobs')
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    })
    expect(runMock).toHaveBeenCalledWith('result-chat', { id: 'area:keeper:12', kind: 'deep' })
  })

  it('folds each job’s run history and reads it by the job’s name', async () => {
    const { container } = view({
      card: keeper({
        jobs: [
          { id: 1, job: 'keeper/check-app', owner: 'keeper', started: now - 60, ended: now - 50, exit: 0 },
          { id: 2, job: 'keeper/check-db', owner: 'keeper', started: now - 60, ended: now - 55, exit: 2 },
        ],
      }),
    })
    openTab('Jobs')
    const histories = [...(container.querySelector('#st-area-jobs')?.querySelectorAll('button') ?? [])].filter(
      b => b.textContent === 'History',
    )
    expect(histories).toHaveLength(2)
    await act(async () => {
      fireEvent.click(histories[1])
    })
    expect(jobRunsMock).toHaveBeenCalledWith('keeper/check-db', 0, expect.anything())
  })

  it('draws ten jobs and the rest on Show more 1', () => {
    const jobs = Array.from({ length: 11 }, (_, i) => ({
      id: i + 1,
      job: 'keeper/job-' + i,
      owner: 'keeper',
      started: now - 60,
      ended: now - 50,
      exit: 0,
    }))
    const { container } = view({ card: keeper({ jobs }) })
    openTab('Jobs')
    const list = container.querySelector('#st-area-jobs')
    expect(list?.querySelectorAll('li')).toHaveLength(10)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(list?.querySelectorAll('li')).toHaveLength(11)
  })

  it('draws ten instructions and the rest on Show more 1', () => {
    const instructions = Array.from({ length: 11 }, (_, i) => instruction({ id: i + 1, text: 'Rule ' + (i + 1) }))
    const { container } = view({ instructions })
    openTab('Instructions')
    const list = container.querySelector('#st-area-instructions')
    expect(list?.querySelectorAll('li')).toHaveLength(10)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(list?.querySelectorAll('li')).toHaveLength(11)
  })

  it('lists the instructions that reach the member with its share of the limit', () => {
    const { container } = view({
      instructions: [
        instruction({ id: 1, text: 'Named for keeper' }),
        instruction({ id: 2, text: 'Named for guard', target: 'security.rule' }),
        instruction({ id: 3, text: 'For nobody', target: '' }),
        instruction({ id: 4, text: 'Still proposed', state: 'proposed' }),
        instruction({ id: 5, text: 'Asked off', state: 'off-asked' }),
      ],
      use: { agent: 'keeper', used: 2458, limit: 2048, over: true },
    })
    openTab('Instructions')
    const list = container.querySelector('#st-area-instructions')
    expect(list?.querySelector('h2')).toBeNull()
    expect([...(list?.querySelectorAll('li') ?? [])].map(li => li.textContent)).toEqual([
      expect.stringContaining('Named for keeper'),
      expect.stringContaining('Asked off'),
    ])
    expect(list?.textContent).toContain('2.4 of 2 KB')
    expect(list?.querySelector('.t-fail')?.textContent).toBe('2.4 of 2 KB')
    expect(list?.querySelector('a')?.getAttribute('href')).toBe('#/patrol/feature/prompts/instructions#instruction-1')
  })

  it('shows the prompt files, and the text of the first one in the wide page', () => {
    view({ m: member({ prompts: ['.claude/agents/keeper.md', 'CLAUDE.md'] }) }, { opens: 'prompt' })
    expect(screen.getAllByRole('link').map(a => a.getAttribute('href'))).toEqual(
      expect.arrayContaining(['#/patrol/critters/keeper/0', '#/patrol/critters/keeper/1']),
    )
  })
})

describe('MemberView memory', () => {
  it('lists ten memory files and the rest on Show more 1', () => {
    const memory = Array.from({ length: 11 }, (_, i) => `f${i}.md`)
    view({ memory }, { opens: 'memory', memoryText: 'text' })
    expect(screen.queryByText('f10.md')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(screen.getByText('f10.md')).toBeTruthy()
  })

  it('draws the tab with the file count', () => {
    view({ memory: ['notes.md', 'plans/team.md'] })
    expect(tabButton('Memory')?.textContent).toMatch(/2$/)
    expect(tabNames()).toEqual(['Banter', 'Memory', 'Pins'])
  })

  it('lists the files and shows the picked one as read-only text', async () => {
    view({ memory: ['notes.md', 'plans/team.md'] })
    openTab('Memory')
    await waitFor(() => expect(screen.getByText('text of notes.md')).toBeTruthy())
    expect(memoryFileMock.mock.calls[0].slice(0, 2)).toEqual(['keeper', 'notes.md'])
    fireEvent.click(screen.getByRole('button', { name: 'plans/team.md' }))
    await waitFor(() => expect(screen.getByText('text of plans/team.md')).toBeTruthy())
    expect(memoryFileMock.mock.calls.at(-1)?.slice(0, 2)).toEqual(['keeper', 'plans/team.md'])
    expect(screen.queryByRole('textbox', { name: /Memory|notes/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /Edit|Save|Delete/ })).toBeNull()
  })

  it('keeps the old memory text while the picked file loads', async () => {
    const { container } = view({ memory: ['notes.md', 'plans/team.md'] })
    openTab('Memory')
    await screen.findByText('text of notes.md')
    let load: (text: string) => void = () => {}
    memoryFileMock.mockImplementationOnce(() => new Promise<string>(resolve => (load = resolve)))
    fireEvent.click(screen.getByRole('button', { name: 'plans/team.md' }))
    expect(screen.getByText('text of notes.md')).toBeTruthy()
    expect(container.querySelector('.animate-spin')).toBeNull()
    await act(async () => load('# text of plans/team.md'))
    expect(screen.getByText('text of plans/team.md')).toBeTruthy()
    expect(screen.queryByText('text of notes.md')).toBeNull()
  })
})

describe('MemberView with memoryText', () => {
  it('shows the given text for the picked file and fetches nothing', () => {
    view({ memory: ['notes.md', 'plans/team.md'] }, { opens: 'memory', memoryText: 'given text' })
    expect(screen.getByText('given text')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'plans/team.md' }))
    expect(screen.getByText('given text')).toBeTruthy()
    expect(memoryFileMock).not.toHaveBeenCalled()
  })
})

describe('MemberView banter', () => {
  it('shows the conversation newest first with the box on top and the answer above its message', () => {
    const { container } = view({
      card: keeper({
        messages: [{ id: 4, area: 'keeper', at: now - 1800, author: 'user', body: 'Why does patrol.db grow?', run: 9 }],
        runs: [
          run({ id: 8, kind: 'deep', started: now - 7200, output: { result: 'clean', report: 'earlier pass' } }),
          run({
            id: 9,
            kind: 'message',
            started: now - 1790,
            result: 'answer',
            output: { result: 'answer', report: 'answered', answer: 'The event table keeps every journal line.' },
          }),
        ],
      }),
    })
    const items = [...container.querySelectorAll('#st-area-talk li')]
    expect(items.map(li => li.id)).toEqual(['run-9', 'message-4', 'run-8'])
    expect(items[1].textContent).toContain('You')
    expect(items[1].textContent).toContain('Why does patrol.db grow?')
    expect(items[0].textContent).toContain('message')
    expect(items[0].textContent).toContain('answer')
    expect(items[0].textContent).toContain('The event table keeps every journal line.')
    const box = screen.getByLabelText('Write to KEEPER')
    expect(box.compareDocumentPosition(items[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('renders a message body as markdown, a fenced block with Copy', () => {
    const { container } = view({
      card: keeper({
        messages: [
          { id: 4, area: 'keeper', at: now - 1800, author: 'user', body: 'Run this:\n\n```sh\nmake check\n```' },
        ],
      }),
    })
    const msg = container.querySelector('#message-4')
    expect(msg?.querySelector('pre')?.textContent).toContain('make check')
    expect(msg?.querySelector('button[aria-label="Copy"]')).toBeTruthy()
  })

  it('shows the newest window with Show more for the rest at the bottom', () => {
    const c = keeper({
      runs: Array.from({ length: 22 }, (_, i) =>
        run({ id: i + 1, started: now - 1000 + i, output: { result: 'clean', report: 'r' + (i + 1) } }),
      ),
    })
    const { container } = render(<Conversation c={c} id="talk" />)
    const items = [...container.querySelectorAll('#talk li[id^="run-"]')]
    expect(items).toHaveLength(20)
    expect(items[0].id).toBe('run-22')
    expect(items[19].id).toBe('run-3')
    const more = screen.getByRole('button', { name: 'Show more 2' })
    expect(items[19].compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('shows Q<id> on a message and links Q<id> in a report and an answer to it', () => {
    location.hash = '#/team/keeper'
    const { container } = view({
      card: keeper({
        messages: [{ id: 4, area: 'keeper', at: now - 1800, author: 'user', body: 'Why?', run: 9 }],
        runs: [
          run({
            id: 9,
            kind: 'message',
            started: now - 1790,
            result: 'answer',
            output: { result: 'answer', report: 'answered Q4', answer: 'Q4: because.\n\nQ4 and Q4: twice.' },
          }),
        ],
      }),
    })
    expect(container.querySelector('#message-4')?.textContent).toContain('Q4')
    const links = [...container.querySelectorAll('#run-9 a[href="#/team/keeper#message-4"]')]
    expect(links.map(a => a.textContent)).toEqual(['Q4', 'Q4', 'Q4', 'Q4'])
  })

  it('leaves a Q<id> with no message, or in code, as text', () => {
    location.hash = '#/team/keeper'
    const { container } = view({
      card: keeper({
        messages: [{ id: 5, area: 'keeper', at: now - 1800, author: 'user', body: 'Why?', run: 9 }],
        runs: [
          run({
            id: 9,
            kind: 'message',
            started: now - 1790,
            result: 'answer',
            output: { result: 'answer', report: 'Q99 in Q4 2026', answer: 'Q99, Q4 2026 and `Q5`.\n\n```\nQ5\n```' },
          }),
        ],
      }),
    })
    expect([...container.querySelectorAll('#run-9 a')].map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/record/area_run/9',
    ])
    expect(container.querySelector('#run-9')?.textContent).toContain('Q99 in Q4 2026')
  })

  it('links a message in the window to its place and leaves one outside it as text', () => {
    location.hash = '#/issues'
    const c = keeper({
      messages: [{ id: 5, area: 'keeper', at: now - 100, author: 'user', body: 'new', run: 9 }],
      runs: [
        run({
          id: 9,
          kind: 'message',
          started: now - 90,
          result: 'answer',
          output: { result: 'answer', report: 'Q5 after Q4', answer: 'Q5 and Q4' },
        }),
      ],
    })
    const { container } = render(<Conversation c={c} id="talk" />)
    expect([...container.querySelectorAll('#talk li')].map(li => li.id)).toEqual(['run-9', 'message-5'])
    const hrefs = [...container.querySelectorAll('#run-9 a')].map(a => a.getAttribute('href'))
    expect(hrefs).toEqual(['#/issues#message-5', '#/issues#message-5', '#/patrol/record/area_run/9'])
  })

  it('shows a message with its file and opens the file in place', () => {
    const { container } = view({
      card: keeper({
        messages: [
          {
            id: 4,
            area: 'keeper',
            at: now - 60,
            author: 'user',
            body: 'see this',
            files: [{ kind: 'image', name: 'shot.png', file: '1-shot.png' }],
          },
        ],
      }),
    })
    const img = container.querySelector('#message-4 img')
    expect(img?.getAttribute('src')).toBe('/patrol/api/area/message/4/file/1')
    fireEvent.click(screen.getByTitle('shot.png'))
    expect(screen.getByRole('dialog', { name: 'shot.png' })).toBeTruthy()
  })

  it('marks a message no run took yet as queued', () => {
    const { container } = view({
      card: keeper({ messages: [{ id: 5, area: 'keeper', at: now - 5, author: 'user', body: 'ping' }] }),
    })
    expect(container.querySelector('#message-5')?.textContent).toContain('queued')
  })

  it('shows a run without an end as running', () => {
    const { container } = view({
      card: keeper({ runs: [run({ id: 6, ended: undefined, result: undefined, output: { result: '', report: '' } })] }),
    })
    expect(container.querySelector('#run-6 .t-work')?.textContent).toBe('running')
  })

  it('names why a run has no result', () => {
    const { container } = view({
      card: keeper({ runs: [run({ id: 6, result: 'timeout', output: { result: '', report: '' } })] }),
    })
    expect(container.querySelector('#run-6 .t-fail')?.textContent).toBe('timeout')
  })

  it('shows a chat run with its kind, report and a non-failing tone', () => {
    const { container } = view({
      card: keeper({
        runs: [
          run({ id: 6, kind: 'chat', result: 'answer', output: { result: 'answer', report: 'dropped the old plan' } }),
          run({ id: 7, kind: 'chat', result: 'closed', output: { result: '', report: 'closed without a result' } }),
        ],
      }),
    })
    const done = container.querySelector('#run-6')
    expect(done?.textContent).toContain('chat')
    expect(done?.textContent).toContain('dropped the old plan')
    expect(done?.querySelector('.t-done')?.textContent).toBe('answer')
    const closed = container.querySelector('#run-7')
    expect(closed?.textContent).toContain('closed without a result')
    expect(closed?.querySelector('.t-idle')?.textContent).toBe('closed')
    expect(closed?.querySelector('.t-done')).toBeNull()
    expect(closed?.querySelector('.t-fail')).toBeNull()
  })

  it('links what patrol did with a run and lists its errors', () => {
    const { container } = view({
      card: keeper({
        runs: [
          run({
            id: 6,
            result: 'findings',
            tokens: 84000,
            minutes: 6,
            outcome: { issues: [95, 96], instructions: [12], asks: [3], errors: ['issue 2: title is empty'] },
          }),
        ],
      }),
    })
    const li = container.querySelector('#run-6')
    const hrefs = [...(li?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
    expect(hrefs).toEqual([
      '#/issues/issue/95',
      '#/issues/issue/96',
      '#/patrol/instructions#instruction-12',
      '#/patrol/record/area_run/6',
    ])
    expect(li?.textContent).toContain('asked #3')
    expect(li?.querySelector('.t-fail')?.textContent).toBe('issue 2: title is empty')
    expect(li?.textContent).toContain('84k tokens')
    expect(li?.textContent).toContain('6 min')
  })

  it('names the recipients of a run that only sent messages', () => {
    const { container } = view({
      card: keeper({
        runs: [run({ id: 6, result: 'ok', output: { result: '', report: '' }, outcome: { sent: ['guard', 'K-1'] } })],
      }),
    })
    expect(container.querySelector('#run-6')?.textContent).toContain('wrote to guard, K-1')
  })

  it('sends the trimmed text to the area, then clears the box', async () => {
    view()
    const box = screen.getByLabelText('Write to KEEPER')
    fireEvent.change(box, { target: { value: '  Why is the db big?  ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(sayMock).toHaveBeenCalledWith('keeper', 'Why is the db big?', []))
    await waitFor(() => expect(box).toHaveProperty('value', ''))
  })

  it('sends on ⌘↵ with a dropped file, never on Enter, and ignores an empty box', async () => {
    view()
    const box = screen.getByLabelText('Write to KEEPER')
    fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
    expect(sayMock).not.toHaveBeenCalled()
    fireEvent.change(box, { target: { value: 'hello' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(sayMock).not.toHaveBeenCalled()
    const notes = new File(['# notes'], 'notes.md', { type: 'text/markdown' })
    fireEvent.drop(box, { dataTransfer: { types: ['Files'], files: [notes] } })
    await waitFor(() => expect(screen.getByText('notes.md')).toBeTruthy())
    fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
    await waitFor(() => expect(sayMock).toHaveBeenCalledWith('keeper', 'hello', [notes]))
    await waitFor(() => expect(box).toHaveProperty('value', ''))
    expect(screen.queryByText('notes.md')).toBeNull()
  })

  it('lists the member’s open asks with their command and answers one by id', async () => {
    const { container } = view({
      asks: [
        ask({ id: 8, text: 'Disk is full', command: 'df -h', dir: '/repo' }),
        ask({ id: 7, text: 'Decide the retry budget' }),
        ask({ id: 9, agent: 'guard', text: 'Other agent ask' }),
      ],
    })
    const asks = container.querySelector('#st-area-asks')
    expect([...(asks?.querySelectorAll('li') ?? [])].map(li => li.textContent)).toEqual([
      expect.stringContaining('Disk is full'),
      expect.stringContaining('Decide the retry budget'),
    ])
    expect(asks?.textContent).toContain('/repo')
    expect(asks?.textContent).toContain('df -h')
    expect(screen.queryByText('Other agent ask')).toBeNull()
    const refuse = screen.getAllByRole('button', { name: 'Refuse' })
    expect(refuse).toHaveLength(2)
    await act(async () => {
      fireEvent.click(refuse[1])
    })
    expect(runMock).toHaveBeenCalledWith('area-ask', { id: 7, answer: 'refused' })
  })

  it('sends a typed reply with its id', async () => {
    view({ asks: [ask({ id: 7, text: 'Decide the retry budget' })] })
    fireEvent.change(screen.getByRole('textbox', { name: 'Reply to ask 7' }), { target: { value: 'keep it at 5' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    })
    expect(runMock).toHaveBeenCalledWith('area-ask', { id: 7, answer: 'reply', text: 'keep it at 5' })
  })

  it('renders markdown in an ask text', () => {
    const { container } = view({ asks: [ask({ id: 7, text: 'Pick one:\n- retry five times\n- give up' })] })
    expect([...container.querySelectorAll('#st-area-asks li li')].map(li => li.textContent)).toEqual([
      'retry five times',
      'give up',
    ])
  })

  it('walks Asks and Banter as blocks of their own, in the drawn order', () => {
    view({ asks: [ask({ id: 7, text: 'Decide the retry budget' })] })
    const names = pageBlocks().map(b => b.name)
    expect(names.filter(n => /asks|banter/.test(n))).toEqual(['asks', 'banter'])
    expect(document.querySelector('[data-sub-block="Banter"] #st-area-asks')).toBeNull()
  })

  it.each([
    [false, 1],
    [true, 0],
  ])('passes Escape from the reply field on to the page in Bridge alone (panel %s)', (panel, times) => {
    const onKey = vi.fn()
    addEventListener('keydown', onKey)
    render(
      <PanelContext.Provider value={panel}>
        <MemberView {...data({ asks: [ask({ id: 7, text: 'Decide the retry budget' })] })} file={0} showFile={false} />
      </PanelContext.Provider>,
    )
    fireEvent.keyDown(screen.getByRole('textbox', { name: 'Reply to ask 7' }), { key: 'Escape' })
    removeEventListener('keydown', onKey)
    expect(onKey).toHaveBeenCalledTimes(times)
  })

  it('shows no Asks section while the member has no open asks', () => {
    const { container } = view({ asks: [ask({ id: 9, agent: 'guard', text: 'Other agent ask' })] })
    expect(container.querySelector('#st-area-asks')).toBeNull()
  })
})

// Stays above every test that opens Design: it covers a rule anchor arriving before the tab's lazy module.
describe('MemberView rule anchor', () => {
  it('opens Design on a rule anchor', async () => {
    const resizes: (() => void)[] = []
    const observer = globalThis.ResizeObserver
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(run: () => void) {
          resizes.push(run)
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
    const scrolled: Element[] = []
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this)
    }
    try {
      location.hash = '#/team/designer#rule-tones'
      const { container } = render(
        <PanelContext.Provider value={true}>
          <MemberView
            {...data({ m: withPanels('designer', ['kit', 'docs']), card: testArea('designer') })}
            file={0}
            showFile={false}
          />
        </PanelContext.Provider>,
      )
      expect(activeTab()).toBe('Design')
      const heading = await waitFor(() => {
        const found = container.querySelector('#rule-tones')
        expect(found).not.toBeNull()
        return found
      })
      await waitFor(() => expect(scrolled).toContain(heading))
      const landed = scrolled.length
      act(() => resizes.forEach(run => run()))
      expect(resizes.length).toBeGreaterThan(0)
      expect(scrolled).toHaveLength(landed)
      expect(scrolled.at(-1)).toBe(heading)
    } finally {
      Element.prototype.scrollIntoView = original
      vi.stubGlobal('ResizeObserver', observer)
    }
  })
})

describe('MemberView panels', () => {
  const kitLink = () => screen.getByRole('link', { name: /^UI kit/ })

  it('ends the tabs with a UI kit link for a member holding the kit panel, whatever its name', async () => {
    const { container } = view({ m: withPanels('keeper', ['kit']) })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
    expect(kitLink().getAttribute('href')).toBe('#/patrol/feature/page/ui-kit')
    expect(container.querySelector('[data-testid="tab-row"]')?.lastElementChild).toBe(kitLink())
    expect(kitLink().getAttribute('title')).toBeNull()
    fireEvent.pointerEnter(kitLink())
    await waitFor(() => expect(kitLink().getAttribute('title')).toBe(`${GROUPS.length} groups · ${KIT_ITEMS} items`))
  })

  it('links the UI kit and opens the docs/ui anchors from the docs panel', async () => {
    const { container } = view({ m: withPanels('designer', ['kit', 'docs']), card: testArea('designer') })
    expect(tabNames()).toEqual(['Banter', 'Pins', 'Design'])
    expect(kitLink().textContent).toBe('UI kit')
    expect(kitLink().querySelector('svg')).not.toBeNull()
    openTab('Design')
    await waitFor(() => expect(container.querySelector('#st-area-agent')).not.toBeNull())
    expect([...container.querySelectorAll('[id^="st-area-"]')].map(e => e.id)).toEqual(
      expect.arrayContaining(['st-area-rule-cites', 'st-area-rules', 'st-area-pages', 'st-area-ux', 'st-area-agent']),
    )
    const ids = ['rule-tones', 'rule-controls', 'rule-motion-and-themes', 'rule-type', 'rule-layout', 'rule-pages']
    for (const id of [...ids, 'rule-leader-pages']) {
      expect(container.querySelector('#' + id), id).not.toBeNull()
    }
    const pages = container.querySelector('#st-area-pages #rule-pages')
    const order = [...container.querySelectorAll('#st-area-pages [id^="rule-"]')].map(h => h.id)
    expect(pages).not.toBeNull()
    expect(order.indexOf('rule-pages')).toBe(0)
    expect(order).toContain('rule-leader-pages')
    expect(container.querySelector('#st-area-rules #rule-pages')).toBeNull()
    expect(container.textContent).not.toMatch(/Owner:/)
  })

  it.each(['/?in=cmux', '/?in=cmux&bridge'])('opens the UI kit as its own tab from %s, never Bridge', url => {
    history.replaceState(null, '', url)
    view({ m: withPanels('designer', ['kit']), card: testArea('designer') })
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    kitLink().dispatchEvent(click)
    expect(click.defaultPrevented).toBe(true)
    expect(runMock).toHaveBeenCalledWith('kit', { route: 'patrol/feature/page/ui-kit' })
    expect(runMock).not.toHaveBeenCalledWith('bridge', expect.anything())
    history.replaceState(null, '', '/')
  })

  it('navigates to the UI kit in a browser', async () => {
    view({ m: withPanels('designer', ['kit']), card: testArea('designer') })
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    kitLink().dispatchEvent(click)
    expect(click.defaultPrevented).toBe(false)
    expect(kitLink().getAttribute('href')).toBe('#/patrol/feature/page/ui-kit')
    expect(runMock).not.toHaveBeenCalled()
    await waitFor(() => expect(location.hash).toBe('#/patrol/feature/page/ui-kit'))
  })

  it('links the security checks from the security panel', () => {
    const { container } = view({ m: withPanels('guard', ['security']), card: testArea('guard') })
    openTab('Security')
    expect(container.querySelector('#st-area-security a')?.getAttribute('href')).toBe(
      '#/patrol/critters/guard/security',
    )
  })

  it('opens the bug hunt from the hunt panel', () => {
    const { container } = view({ m: withPanels('mechanic', ['hunt']), card: testArea('mechanic') })
    expect(tabNames()).toEqual(['Banter', 'Pins', 'Bug hunt'])
    openTab('Bug hunt')
    expect(container.textContent).toContain('No hunt yet')
    expect(MEMBER_TABS).toContain('hunt')
  })

  it('draws no panel the member does not hold', () => {
    const { container } = view({ m: withPanels('designer', []), card: testArea('designer') })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
    openTab('Banter')
    expect(container.querySelector('#st-area-kit')).toBeNull()
    expect(container.querySelector('#st-area-rules')).toBeNull()
  })

  it('skips a panel kind it does not know', () => {
    view({ m: withPanels('keeper', ['nope']) })
    expect(tabNames()).toEqual(['Banter', 'Pins'])
  })
})

describe('MemberView anchors', () => {
  it('scrolls the page to the tab strip on a panel anchor', async () => {
    const scrolled: Element[] = []
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this)
    }
    try {
      location.hash = '#/team/designer#panel-docs'
      view({ m: withPanels('designer', ['kit', 'docs']), card: testArea('designer') })
      expect(activeTab()).toBe('Design')
      await waitFor(() => expect(scrolled).toContain(screen.getByTestId('tab-row')))
    } finally {
      Element.prototype.scrollIntoView = original
    }
  })

  it('opens Banter on a message anchor, after another tab was picked', async () => {
    location.hash = '#/team/keeper'
    const { container } = view({
      card: keeper({
        jobs: [{ id: 1, job: 'keeper/check', owner: 'keeper', started: now - 60, ended: now - 50, exit: 0 }],
        messages: [{ id: 4, area: 'keeper', at: now - 60, author: 'user', body: 'ping' }],
      }),
    })
    openTab('Jobs')
    expect(container.querySelector('#message-4')).toBeNull()
    await act(async () => {
      location.hash = '#/team/keeper#message-4'
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    })
    expect(activeTab()).toBe('Banter')
    expect(container.querySelector('#message-4')).not.toBeNull()
  })

  it('opens Banter on a said anchor of an agent and Messages on the user’s, History and Queue on theirs', () => {
    expect(tabOfAnchor('said-5', 'steward')).toBe('banter')
    expect(tabOfAnchor('said-5', 'user')).toBe('messages')
    expect(tabOfAnchor('st-area-history', 'steward')).toBe('history')
    expect(tabOfAnchor('st-area-queue', 'steward')).toBe('queue')
  })

  it('shows an anchored message that sits behind Show more in the banter', () => {
    location.hash = '#/team/keeper#said-1'
    const sent = Array.from({ length: 6 }, (_, i) => ({
      id: i + 1,
      at: now - 100 + i,
      kind: 'message',
      text: 'result ' + (i + 1),
      state: 'open',
    }))
    const { container } = view({ card: keeper({ sent }) })
    expect(container.querySelector('#said-1')).not.toBeNull()
  })

  it('opens Prompt when the route names a file', () => {
    view({ m: member({ prompts: ['.claude/agents/keeper.md'] }) }, { opens: 'prompt', file: 0, showFile: false })
    expect(activeTab()).toBe('Prompt')
  })
})
