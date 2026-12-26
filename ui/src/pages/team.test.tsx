import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
import { KIT_ROUTE } from '../features/page'
import { members, setTeam } from '../lib/roster'
import { setPersistent } from '../lib/store'
import { coatOf } from '../scene/critter'
import { Critters, CrittersGallery, Team, TeamList, type DirectoryMember } from './team'
import { teamRoute } from './team-route'
import { CRITTERS_VIEW, garageCount, groupOf, inboxCounts, reaching, runsByMember } from './team-data'

import type { Member } from '../api/roster'
import type { DeliveryRow, DiskClass, FeatureRow, InstructionRow } from '../api/web'
import type { AreaCard, SessionRow } from '../lib/types'

const hold = vi.hoisted((): { areas: AreaCard[] } => ({ areas: [] }))

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () => testBoard({ areas: hold.areas })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getDeliveries: () => Promise.resolve([]),
}))

const now = Math.floor(Date.now() / 1000)

const m = (role: string, roles: string[], over: Partial<Member> = {}): Member => ({
  role,
  kind: 'kitten',
  nick: role[0].toUpperCase() + role.slice(1),
  title: role,
  what: 'does ' + role,
  roles,
  ...over,
})

const dm = (member: Member, over: Partial<DirectoryMember> = {}): DirectoryMember => ({
  ...member,
  runs: [],
  inbox: 0,
  garage: 0,
  ...over,
})

const session = (name: string, over: Partial<SessionRow> = {}): SessionRow => ({
  name,
  kind: 'step',
  state: 'running',
  ...over,
})

const delivery = (recipient: string, over: Partial<DeliveryRow> = {}): DeliveryRow => ({
  id: 1,
  source: 'delivery',
  recipient,
  member: recipient,
  channel: 'session',
  transport: 'queued',
  kind: 'message',
  state: 'queued',
  sender: 'patrol',
  body: 'x',
  at: now,
  attempts: 0,
  limit: 3,
  stuck: false,
  history: [],
  ...over,
})

const MEMBERS = [
  dm(m('steward', ['leader', 'area', 'step']), {
    runs: [{ session: session('item:405:steward:1'), text: 'grooms #405' }],
    garage: 1,
    inbox: 3,
  }),
  dm(m('planner', ['planner']), {
    runs: [
      { session: session('DEMO-1', { kind: 'planner' }), text: 'DEMO-1' },
      { session: session('DEMO-2', { kind: 'planner' }), text: 'DEMO-2' },
    ],
  }),
  dm(m('designer', ['area', 'step'])),
  dm(m('guard', ['area', 'expert'], { what: 'Watches security and what sessions may write' })),
  dm(m('coder', ['step'])),
  dm(m('sage', ['expert'])),
  dm(m('chat', ['chat'])),
  dm(m('patrol', [], { title: 'Patrol' })),
]

const groupTitles = (c: HTMLElement) =>
  [...c.querySelectorAll('section[aria-label]')].map(s => s.getAttribute('aria-label'))

const linesOf = (c: HTMLElement, title: string) =>
  [...(c.querySelector(`section[aria-label="${title}"]`)?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))

beforeEach(() => {
  localStorage.clear()
  location.hash = ''
  hold.areas = []
})

afterEach(cleanup)

describe('TeamList', () => {
  it('groups each member once by its first role, a roleless row under Other', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    expect(groupTitles(container)).toEqual(['Leaders', 'Planner', 'Area agents', 'Steps', 'Experts', 'Chats', 'Other'])
    expect(linesOf(container, 'Leaders')).toEqual(['#/patrol/critters/steward'])
    expect(linesOf(container, 'Area agents')).toEqual(['#/patrol/critters/designer', '#/patrol/critters/guard'])
    expect(linesOf(container, 'Steps')).toEqual(['#/patrol/critters/coder'])
    expect(linesOf(container, 'Experts')).toEqual(['#/patrol/critters/sage'])
    expect(linesOf(container, 'Other')).toEqual(['#/patrol/critters/patrol'])
    const all = [...container.querySelectorAll('a[href^="#/patrol/critters/"]')]
    expect(all).toHaveLength(MEMBERS.length)
  })

  it('folds a role group past 10 members behind Show more M', () => {
    const many = Array.from({ length: 12 }, (_, i) => dm(m('step' + i, ['step'])))
    const { container } = render(<TeamList members={many} />)
    expect(linesOf(container, 'Steps')).toHaveLength(10)
    expect(container.querySelector('section[aria-label="Steps"]')?.textContent).toContain('Steps 12')
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    expect(linesOf(container, 'Steps')).toHaveLength(12)
  })

  it('draws no role tabs, only the group headers', () => {
    render(<TeamList members={MEMBERS} />)
    expect(screen.queryByRole('group', { name: 'Role' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Steps' })).toBeNull()
    expect(screen.getByRole('region', { name: 'Steps' })).toBeTruthy()
  })

  it('searches by name and by role', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    const box = screen.getByLabelText('Search members')
    expect(box.getAttribute('placeholder')).toBe('Name, role or topic')
    fireEvent.change(box, { target: { value: 'guar' } })
    expect(linesOf(container, 'Area agents')).toEqual(['#/patrol/critters/guard'])
    expect(groupTitles(container)).toEqual(['Area agents'])
    fireEvent.change(box, { target: { value: 'expert' } })
    expect(groupTitles(container)).toEqual(['Area agents', 'Experts'])
    expect(linesOf(container, 'Area agents')).toEqual(['#/patrol/critters/guard'])
  })

  it('finds a member by a word of its what', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    fireEvent.change(screen.getByLabelText('Search members'), { target: { value: 'security' } })
    expect(groupTitles(container)).toEqual(['Area agents'])
    expect(linesOf(container, 'Area agents')).toEqual(['#/patrol/critters/guard'])
  })

  it('says Nobody matches for an unmatched query', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    fireEvent.change(screen.getByLabelText('Search members'), { target: { value: 'nothing like this' } })
    expect(container.textContent).toContain('Nobody matches.')
    expect(groupTitles(container)).toEqual([])
  })

  it('shows a working member’s runs in blue instead of what, a stack ×N for several runs, no Working now', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    const steward = container.querySelector('a[href="#/patrol/critters/steward"]')
    expect(steward?.textContent).toContain('working · grooms #405')
    expect(steward?.textContent).not.toContain('does steward')
    expect(steward?.textContent).not.toContain('×')
    const planner = container.querySelector('a[href="#/patrol/critters/planner"]')
    expect(planner?.textContent).toContain('working · DEMO-1 · DEMO-2')
    expect(planner?.textContent).not.toContain('does planner')
    expect([...(planner?.querySelectorAll('.t-work') ?? [])].map(e => e.textContent)).toContain(
      'working · DEMO-1 · DEMO-2',
    )
    expect(planner?.textContent).toContain('×2')
    expect(container.textContent).not.toContain('Working now')
    expect(container.textContent).toContain('8 · 2 working')
  })

  it('shows an idle member’s what in up to two lines', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    const sage = container.querySelector('a[href="#/patrol/critters/sage"]')
    const what = [...(sage?.querySelectorAll('span') ?? [])].find(s => s.textContent === 'does sage')
    expect(what?.className).toContain('line-clamp-2')
    expect(sage?.textContent).not.toContain('working')
  })

  it('words the marks: the other roles, the open inbox and, in red, what needs a look', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    const steward = container.querySelector('a[href="#/patrol/critters/steward"]')
    expect(steward?.textContent).toContain('also area, step')
    expect(steward?.textContent).toContain('3 in inbox')
    expect(steward?.querySelector('.t-fail')?.textContent).toBe('1 to look at')
    expect(steward?.querySelector('[title^="Needs a look"]')).not.toBeNull()
    const guard = container.querySelector('a[href="#/patrol/critters/guard"]')
    expect(guard?.textContent).toContain('also expert')
    expect(guard?.querySelector('.t-fail')).toBeNull()
    expect(guard?.textContent).not.toContain('inbox')
    const sage = container.querySelector('a[href="#/patrol/critters/sage"]')
    expect(sage?.textContent).not.toContain('also')
  })

  it('leaves the heading and the switch to the Critters page', () => {
    const { container } = render(<TeamList members={MEMBERS} />)
    expect(container.querySelector('h1')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Gallery' })).toBeNull()
  })
})

describe('Critters', () => {
  beforeEach(() => {
    setTeam([
      {
        id: 'ops',
        title: 'Ops',
        what: '',
        members: [
          m('guard', ['area', 'expert'], { nick: 'Guardnick', what: 'Watches security' }),
          m('coder', ['step'], { nick: 'Codenick', what: 'Codes the parts', many: ['kitten', 'kitten-2'] }),
        ],
      },
    ])
  })

  it('draws the heading and a list by default, with the switch and nothing else', () => {
    const { container } = render(<Critters />)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Critters')
    expect(screen.getByRole('button', { name: 'List' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('button', { name: 'Gallery' }).getAttribute('aria-pressed')).toBe('false')
    expect(screen.getByLabelText('Search members')).toBeTruthy()
    expect(container.textContent).toContain('Watches security')
  })

  it('switches to the gallery: each critter with only its nick and role', () => {
    const { container } = render(<Critters />)
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    expect(screen.getByRole('button', { name: 'Gallery' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByLabelText('Search members')).toBeTruthy()
    const cards = [...container.querySelectorAll('a[href^="#/patrol/critters/"]')]
    const words = (a: Element) => [...a.querySelectorAll('span')].map(s => s.textContent)
    expect(cards.map(words)).toEqual([
      ['Guardnick', 'guard'],
      ['Codenick', 'coder'],
    ])
    expect(container.textContent).not.toContain('Watches security')
    expect(container.textContent).not.toContain('also')
    expect(container.querySelector('svg[width="96"]')).not.toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'List' }))
    expect(screen.getByLabelText('Search members')).toBeTruthy()
    expect(container.textContent).toContain('Watches security')
  })

  const variants = (container: HTMLElement) =>
    [...container.querySelectorAll('[data-variant]')].map(e => e.getAttribute('data-variant'))

  it('keeps every gallery critter still', () => {
    vi.useFakeTimers()
    try {
      const { container } = render(<Critters />)
      fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
      const drawn = () => ({
        variants: variants(container),
        bodies: [...container.querySelectorAll('svg.critter')].map(e => e.getAttribute('data-body')),
      })
      const first = drawn()
      for (let s = 0; s < 30; s++) {
        act(() => {
          vi.advanceTimersByTime(1000)
        })
        expect(drawn()).toEqual(first)
      }
      expect(first.bodies).not.toContain('sleep')
      expect(container.querySelectorAll('[data-still]')).toHaveLength(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('draws a second critter of another coat for a role of many', () => {
    const many = (role: string, names: string[]) => m(role, [], { kind: role, many: names })
    setTeam([
      {
        id: 'core',
        title: 'Core',
        what: '',
        members: [
          many('planner', ['DEMO-1', 'DEMO-2', 'DEMO-5']),
          many('shell', ['b1', 'b2', 'b3']),
          many('coder', ['opus', 'sonnet', 'haiku']),
          many('chat', ['chat-1', 'chat-1']),
          m('guard', []),
        ],
      },
    ])
    const { container } = render(<CrittersGallery members={members()} />)
    const tile = (role: string) => {
      const a = container.querySelector(`a[href="#/patrol/critters/${role}"]`)
      if (!a) throw new Error('no tile of ' + role)
      return a
    }
    for (const role of ['planner', 'shell', 'coder']) {
      const front = tile(role).querySelector('[data-variant]')?.getAttribute('data-variant') ?? ''
      const behind = tile(role).querySelector('[data-behind]')?.getAttribute('data-behind') ?? ''
      expect(coatOf(role, behind)).not.toEqual(coatOf(role, front))
      expect(tile(role).querySelectorAll('svg.critter')).toHaveLength(2)
      expect(tile(role).getAttribute('title')).toBe('Comes in several coats')
    }
    for (const role of ['chat', 'guard']) {
      expect(tile(role).querySelectorAll('svg.critter')).toHaveLength(1)
      expect(tile(role).hasAttribute('title')).toBe(false)
    }
  })

  it('draws the coats when the gallery opens and holds them', async () => {
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    try {
      const { container } = render(<Critters />)
      const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
      const search = (q: string) => fireEvent.change(screen.getByLabelText('Search members'), { target: { value: q } })
      press('Gallery')
      expect(variants(container)).toContain('kitten')
      random.mockReturnValue(0.9)
      search('security')
      search('')
      await act(() => Promise.resolve())
      expect(variants(container)).toContain('kitten')
      press('List')
      press('Gallery')
      expect(variants(container)).toContain('kitten-2')
    } finally {
      random.mockRestore()
    }
  })

  it('draws patrol in its normal pose, never at rest', () => {
    setTeam([{ id: 'core', title: 'Core', what: '', members: [m('patrol', [], { kind: 'patrol' })] }])
    const { container } = render(<Critters />)
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    const label = container.querySelector('svg[width="96"]')?.getAttribute('aria-label')
    expect(label).toBe('robot waits')
  })

  it('filters the gallery by the search, a miss says Nobody matches', () => {
    const { container } = render(<Critters />)
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    const cards = () =>
      [...container.querySelectorAll('a[href^="#/patrol/critters/"]')].map(a => a.getAttribute('href'))
    fireEvent.change(screen.getByLabelText('Search members'), { target: { value: 'security' } })
    expect(cards()).toEqual(['#/patrol/critters/guard'])
    expect(container.textContent).not.toContain('Nobody matches.')
    fireEvent.change(screen.getByLabelText('Search members'), { target: { value: 'nothing like this' } })
    expect(cards()).toEqual([])
    expect(container.textContent).toContain('Nobody matches.')
  })

  it('keeps the query across the list and the gallery', () => {
    const { container } = render(<Critters />)
    fireEvent.change(screen.getByLabelText('Search members'), { target: { value: 'security' } })
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    expect(screen.getByLabelText<HTMLInputElement>('Search members').value).toBe('security')
    expect(container.querySelectorAll('a[href^="#/patrol/critters/"]')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'List' }))
    expect(screen.getByLabelText<HTMLInputElement>('Search members').value).toBe('security')
    expect(container.querySelectorAll('a[href^="#/patrol/critters/"]')).toHaveLength(1)
  })

  it('in the desk it leaves the head and the switch to the desk, which turns the view', () => {
    const { container } = render(<Critters desk />)
    expect(container.querySelector('h1')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Gallery' })).toBeNull()
    expect(container.textContent).toContain('Watches security')
    act(() => setPersistent(CRITTERS_VIEW, 'gallery'))
    expect(container.querySelector('svg[width="96"]')).not.toBeNull()
    expect(screen.getByLabelText('Search members')).toBeTruthy()
  })

  it('keeps the view the user picked', () => {
    const first = render(<Critters />)
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    first.unmount()
    render(<Critters />)
    expect(screen.getByRole('button', { name: 'Gallery' }).getAttribute('aria-pressed')).toBe('true')
  })
})

describe('groupOf', () => {
  it('is the first role, else other', () => {
    expect(groupOf(m('a', ['area', 'step']))).toBe('area')
    expect(groupOf(m('a', []))).toBe('other')
    expect(groupOf({ ...m('a', []), roles: undefined })).toBe('other')
    expect(groupOf(m('a', ['nope']))).toBe('other')
  })
})

describe('runsByMember', () => {
  it('maps step, area, ask, planner, chat and rollout sessions to their member, not the ended ones', () => {
    const cards = [
      testArea('keeper', {
        runs: [{ id: 1, area: 'keeper', kind: 'deep', started: now, output: { result: '', report: '' }, outcome: {} }],
      }),
    ]
    const runs = runsByMember(
      [
        session('item:405:coder:1'),
        session('item:391:coder:1'),
        session('item:405:coder:2', { state: 'ended' }),
        session('area:keeper:3'),
        session('ask:sage:1'),
        session('DEMO-1', { kind: 'planner', task: 'DEMO-1' }),
        session('chat-DEMO-1', { kind: 'chat' }),
        session('chat-agent-designer', { kind: 'chat' }),
        session('rollout:svc:prod:v1', { kind: 'rollout' }),
      ],
      cards,
    )
    expect(runs.get('coder')?.map(r => r.text)).toEqual(['#405', '#391'])
    expect(runs.get('keeper')?.map(r => r.text)).toEqual(['interval'])
    expect(runs.get('sage')?.map(r => r.text)).toEqual(['answering'])
    expect(runs.get('planner')?.map(r => r.text)).toEqual(['DEMO-1'])
    expect(runs.get('chat')?.map(r => r.session.name)).toEqual(['chat-DEMO-1'])
    expect(runs.get('designer')?.map(r => r.text)).toEqual(['chat'])
    expect(runs.get('rollout')?.map(r => r.text)).toEqual(['svc:prod:v1'])
  })
})

describe('inboxCounts', () => {
  it('counts the open deliveries of each member', () => {
    const counts = inboxCounts([
      delivery('area:keeper:1', { member: 'keeper' }),
      delivery('keeper'),
      delivery('ask:sage:1', { member: 'sage' }),
    ])
    expect(counts.get('keeper')).toBe(2)
    expect(counts.get('sage')).toBe(1)
  })

  it('counts task keys for planner and chat-KEY for chat by member', () => {
    const counts = inboxCounts([
      delivery('DEMO-1', { member: 'planner' }),
      delivery('NOTASK-a', { member: 'planner' }),
      delivery('chat-DEMO-1', { member: 'chat' }),
    ])
    expect(counts.get('planner')).toBe(2)
    expect(counts.get('chat')).toBe(1)
    expect(counts.get('DEMO-1')).toBeUndefined()
  })
})

describe('garageCount', () => {
  const disk: DiskClass[] = [
    { name: 'lanes', owner: 'steward', bytes: 6, files: 1, budget: 5 },
    { name: 'make', owner: 'patrol', bytes: 1, files: 1, budget: 5 },
    { name: 'transcripts', owner: 'claude', bytes: 9, files: 1, budget: 5, report_only: true },
  ]
  const card = testArea('keeper', {
    jobs: [
      { id: 1, job: 'keeper/a', owner: 'keeper', started: now, ended: now, exit: 2 },
      { id: 2, job: 'keeper/b', owner: 'keeper', started: now, ended: now, exit: 0 },
      { id: 3, job: 'keeper/c', owner: 'keeper', started: now, ended: 0, exit: 0 },
    ],
  })

  it('counts failed jobs and stuck deliveries', () => {
    const rows = [
      delivery('area:keeper:1', { stuck: true, member: 'keeper' }),
      delivery('keeper'),
      delivery('guard', { stuck: true }),
    ]
    expect(garageCount(m('keeper', ['area']), card, rows, disk, [])).toBe(2)
  })

  it('counts a stuck planner delivery for planner only', () => {
    const rows = [delivery('DEMO-1', { stuck: true, member: 'planner' })]
    expect(garageCount(m('planner', ['planner']), undefined, rows, [], [])).toBe(1)
    expect(garageCount(m('keeper', ['area']), undefined, rows, [], [])).toBe(0)
  })

  it('counts the classes past budget for the expert of the feature holding the disk page', () => {
    const store: FeatureRow = { name: 'store', live: true, ready: true, expert: 'keeper', pages: ['disk'] }
    expect(garageCount(m('keeper', ['area']), undefined, [], disk, [store])).toBe(1)
    expect(garageCount(m('guard', ['area']), undefined, [], disk, [store])).toBe(0)
    expect(garageCount(m('keeper', ['area']), undefined, [], disk, [])).toBe(0)
  })
})

describe('reaching', () => {
  const w = (id: number, target: string, state = 'on'): InstructionRow => ({
    id,
    text: 't' + id,
    target,
    source: 'user',
    state,
  })

  const target = (id: string, ...readers: string[]) => ({ id, title: id, does: id, repos: 'none', readers, reads: [] })

  it('keeps what the agent reads by its target and is in force', () => {
    const rows = [
      w(1, 'store.one'),
      w(2, 'store.other'),
      w(3, ''),
      w(4, 'store.one', 'proposed'),
      w(5, 'store.one', 'off-asked'),
      w(6, 'store.one', 'off'),
      w(7, 'store.both'),
      w(8, 'store.gone'),
    ]
    const targets = [
      target('store.one', 'keeper'),
      target('store.other', 'guard'),
      target('store.both', 'guard', 'keeper'),
    ]
    expect(reaching(rows, targets, 'keeper').map(r => r.id)).toEqual([1, 5, 7])
  })
})

describe('Team', () => {
  beforeEach(() => {
    setTeam([
      {
        id: 'areas',
        title: 'Area agents',
        what: '',
        members: [
          m('designer', ['area'], { panels: ['kit'], nick: 'Pixnick' }),
          m('guard', ['area'], { panels: ['security'], nick: 'Guardnick' }),
          m('keeper', ['area'], { nick: 'Keepnick' }),
        ],
      },
    ])
    hold.areas = [testArea('designer'), testArea('guard'), testArea('keeper')]
  })

  const at = (props: Parameters<typeof Team>[0]) => render(<Team {...props} />)

  const heading = async () => (await screen.findByRole('heading', { level: 1 })).textContent

  it('opens a member on its page', async () => {
    at({ role: 'keeper' })
    expect(await heading()).toBe('Keepnick')
  })

  it('says so for an unknown member', async () => {
    at({ role: 'nope' })
    expect(await screen.findByText('No such member')).toBeTruthy()
  })

  it('shows the security checks under the member holding the security panel', () => {
    at({ role: 'guard', part: 'security' })
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Security')
  })

  it('no longer draws the UI kit under the member holding the kit panel: the route leaves for the kit', async () => {
    at({ role: 'designer', part: 'kit' })
    expect(await heading()).toBe('Pixnick')
    expect(screen.queryByRole('navigation', { name: 'UI kit' })).toBeNull()
    expect(teamRoute(['team', 'designer', 'kit'])).toEqual(KIT_ROUTE)
  })

  it('gives a member without the panel its own page', async () => {
    const first = at({ role: 'keeper', part: 'kit' })
    expect(await heading()).toBe('Keepnick')
    first.unmount()
    at({ role: 'keeper', part: 'security' })
    expect(await heading()).toBe('Keepnick')
  })
})
