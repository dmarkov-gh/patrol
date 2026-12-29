import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
import { run } from '../lib/api'
import { forgetPicks } from '../lib/desk-picks'
import { routeOf } from '../lib/hash'
import { PanelContext, useRoute } from '../lib/route'
import { setTeam } from '../lib/roster'
import { BoardFixture } from '../lib/store'
import { CrittersColumns } from './critters-columns'
import { PlansColumns } from './plans-columns'
import { tabsOf, type MemberData } from './team-member'

import type { Member } from '../api/roster'
import type { Plan } from '../lib/plans'
import type { AreaCard, Board } from '../lib/types'

const FILES = ['notes.md', 'plans/pond.md']
const PLANS: Plan[] = [
  {
    agent: 'keeper',
    slug: 'pond',
    goal: 'The pond stays clean.',
    state: 'open',
    closed: 1,
    total: 3,
    at: 1,
    items: [
      { n: '1', title: 'Drain it', issue: 40, state: 'done', done: true },
      { n: '2', title: 'Count the fish', issue: 41, state: 'asking', wait: { kind: 'user', ask: 7 } },
      { n: '3', title: 'Fill it', wait: { kind: 'unfiled', text: 'after 2' } },
    ],
  },
]

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: vi.fn(() => Promise.resolve(true)),
  getDeliveries: () => Promise.resolve([]),
  getPlans: () => Promise.resolve(PLANS),
  getAreaBanter: () => new Promise(() => {}),
  getMemory: (role: string) => Promise.resolve(role === 'keeper' ? FILES : []),
  getMemoryFile: (_agent: string, path: string) => Promise.resolve('text of ' + path),
  getDeliveryWindow: () =>
    Promise.resolve({
      entries: [],
      total: 0,
      window: 30,
      counts: { stuck: 0, failed: 0, retrying: 0, open: 0, settled: 0 },
    }),
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const m = (role: string, over: Partial<Member> = {}): Member => ({
  role,
  kind: 'kitten',
  nick: role[0].toUpperCase() + role.slice(1),
  title: role,
  what: 'does ' + role,
  roles: ['area'],
  ...over,
})

const MEMBERS = [
  m('guard', { panels: ['security'] }),
  m('keeper', { prompts: ['agents/keeper.md', 'skills/tidy.md'] }),
  m('user', { roles: [] }),
]
const AREAS: AreaCard[] = [testArea('guard'), testArea('keeper')]
const board = testBoard({ areas: AREAS })

const AGENT_FILE = '.claude/agents/designer.md'

function Page({ b = board }: { b?: Board }) {
  return (
    <PanelContext.Provider value={false}>
      <BoardFixture.Provider value={b}>
        <CrittersColumns route={useRoute().slice(2)} />
      </BoardFixture.Provider>
    </PanelContext.Provider>
  )
}

const BASE = '#/patrol/critters'
const open = (path: string, b?: Board) => {
  history.replaceState(null, '', '/' + BASE + path)
  return render(<Page b={b} />)
}

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  setTeam([{ id: 'ops', title: 'Ops', what: '', members: MEMBERS }])
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const names = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column'))
const spines = () => [...document.querySelectorAll('[data-spine]')].map(x => x.getAttribute('data-spine'))
const picked = () =>
  [...document.querySelectorAll('[data-column-row][aria-current]')].map(x => x.getAttribute('data-column-row'))
function press(code: string) {
  const el = document.activeElement ?? document.body
  // The browser clicks a link on an Enter the page leaves to it.
  if (fireEvent.keyDown(el, { code, key: code }) && code === 'Enter') fireEvent.click(el)
}

describe('CrittersColumns', () => {
  it.each([
    ['', ['critters', 'guard'], ['home'], 'guard'],
    ['/keeper', ['keeper', 'banter'], ['home', 'Critters'], 'banter'],
    ['/keeper/pins', ['keeper', 'pins'], ['home', 'Critters'], 'pins'],
    ['/keeper/1', ['keeper', 'prompt', 'tidy.md'], ['home', 'Critters'], '1'],
    ['/keeper/memory/plans%2Fpond.md', ['keeper', 'memory', 'pond.md'], ['home', 'Critters'], 'plans/pond.md'],
    ['/guard/security', ['guard', 'security'], ['home', 'Critters'], 'security'],
  ])('opens the depth %s names', async (path, columns, passed, row) => {
    open(path)
    await waitFor(() => expect(names()).toEqual(columns))
    expect(spines()).toEqual(passed)
    expect(picked()).toContain(row)
  })

  it('reads a file the address names and says so of a missing agent', async () => {
    const first = open('/keeper/memory/notes.md')
    expect(await screen.findByText('text of notes.md')).toBeTruthy()
    first.unmount()
    const gone = open('/keeper/memory/gone.md')
    expect(await screen.findByText('No such file')).toBeTruthy()
    expect(screen.queryByText('text of gone.md')).toBeNull()
    gone.unmount()
    open('/nobody')
    expect(await screen.findByText('No such member')).toBeTruthy()
    // An agent opened from another page leaves the desk as it was.
    expect(sessionStorage.getItem('path-row:desk:patrol:')).toBeNull()
  })

  // An open plan is a level deeper, where the agent's column is a spine.
  it.each(['Escape', 'Cancel'])('goes back to the plan a launch was opened from on %s', async how => {
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('designer', { prompts: [AGENT_FILE] })] }])
    PLANS.push({ ...PLANS[0], agent: 'designer' })
    onTestFinished(() => void PLANS.pop())
    open('/designer/plans/pond', testBoard({ areas: [testArea('designer')] }))
    await waitFor(() => expect(names()).toContain('pond'))
    expect(names()).not.toContain('designer')
    press('KeyT')
    const start = await screen.findByRole('button', { name: 'Start' })
    expect(location.hash).toBe(BASE + '/designer')
    if (how === 'Escape') fireEvent.keyDown(start, { key: 'Escape', code: 'Escape' })
    else fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(location.hash).toBe(BASE + '/designer/plans/pond'))
  })

  it('puts the tab of an anchor into the address', async () => {
    open('/keeper#message-4')
    await waitFor(() => expect(location.hash).toBe(BASE + '/keeper/banter#message-4'))
  })

  it('opens Banter on the link of an ask over the row kept for the agent', async () => {
    open('/keeper')
    while (picked().at(-1) !== 'pins') press('ArrowDown')
    cleanup()
    open('/keeper#st-area-asks')
    await waitFor(() => expect(location.hash).toBe(BASE + '/keeper/banter#st-area-asks'))
    await waitFor(() => expect(names()).toEqual(['keeper', 'banter']))
  })

  it('goes to the parent when the previous entry is another page, else back to it', async () => {
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    vi.stubGlobal('NavigateEvent', class extends Event {})
    const past = (hash: string) =>
      vi.stubGlobal(
        'navigation',
        Object.assign(new EventTarget(), {
          canGoBack: true,
          currentEntry: { index: 1, key: 'now' },
          entries: () => [{ url: location.origin + '/' + hash }],
        }),
      )
    past('#/issues')
    open('/keeper/pins')
    press('Escape')
    expect(back).not.toHaveBeenCalled()
    expect(location.hash).toBe(BASE + '/keeper')
    await waitFor(() => expect(picked()).toEqual(['pins']))
    await waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe('pins'))
    past(BASE)
    press('Escape')
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('keeps the picked member and its focus across the gallery and the list', () => {
    open('')
    press('ArrowDown')
    for (const gallery of [true, false]) {
      press('KeyG')
      expect(!!document.querySelector('[data-column="critters"] .grid')).toBe(gallery)
      expect(picked()).toEqual(['keeper'])
      expect(document.activeElement?.getAttribute('data-column-row')).toBe('keeper')
    }
  })

  it('widens the Critters column in gallery', () => {
    // 1728px
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1704)
    open('')
    const width = () => document.querySelector<HTMLElement>('[data-column="critters"]')?.style.width
    expect(width()).toBe('26rem')
    press('KeyG')
    expect(width()).toBe('63.75rem')
    press('KeyG')
    expect(width()).toBe('26rem')
  })

  it('holds the columns gallery’s coats while a critter is picked', async () => {
    const many = m('keeper', { many: ['opus', 'sonnet'] })
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('guard'), many] }])
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    const front = () =>
      document.querySelector('[data-column-row="keeper"] [data-variant]')?.getAttribute('data-variant')
    open('')
    press('KeyG')
    expect(front()).toBe('opus')
    random.mockReturnValue(0.9)
    const row = document.querySelector('[data-column-row="keeper"]')
    if (!row) throw new Error('no keeper row')
    fireEvent.click(row)
    await waitFor(() => expect(spines()).toContain('Critters'))
    press('Escape')
    await waitFor(() => expect(front()).toBe('opus'))
    const box = screen.getByLabelText('Search members')
    fireEvent.change(box, { target: { value: 'keeper' } })
    fireEvent.change(box, { target: { value: '' } })
    expect(front()).toBe('opus')
  })

  it('returns to the row each column was left at', async () => {
    open('')
    press('ArrowDown')
    press('Enter')
    await waitFor(() => expect(document.querySelector('[data-column-row="memory"]')).toBeTruthy())
    press('ArrowDown')
    // The agent's row is the first marked one: the list it opens marks its own.
    const row = picked()[0]
    press('Escape')
    await waitFor(() => expect(picked()).toEqual(['keeper']))
    press('Enter')
    await waitFor(() => expect(picked()[0]).toBe(row))
    press('ArrowDown')
    const next = picked()[0]
    expect(next).not.toBe(row)
    // What a reload leaves: the page's memory is gone, the tab's storage and history stay.
    cleanup()
    forgetPicks()
    render(<Page />)
    await waitFor(() => expect(picked()[0]).toBe(next))
  })

  it('waits for a kept row whose tab is drawn late', async () => {
    open('/keeper')
    await waitFor(() => expect(document.querySelector('[data-column-row="memory"]')).toBeTruthy())
    while (picked().at(-1) !== 'memory') press('ArrowDown')
    cleanup()
    forgetPicks()
    render(<Page />)
    expect(picked()).toEqual(['banter'])
    await waitFor(() => expect(picked()).toEqual(['memory']))
    expect(document.activeElement?.getAttribute('data-column-row')).toBe('memory')
  })

  it('returns the focus from the plans list to the agent’s Plans row on Escape', async () => {
    // 1280px, where the agent stays whole beside the plans and their items.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1256)
    const focused = () => document.activeElement?.getAttribute('data-column-row')
    open('/keeper/plans')
    await waitFor(() => expect(focused()).toBe('keeper/pond'))
    press('Escape')
    await waitFor(() => expect(location.hash).toBe(BASE + '/keeper'))
    await waitFor(() => expect(focused()).toBe('plans'))
    expect(names()).toContain('keeper')
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/keeper/plans'))
  })

  it.each([1100, 1728])('folds the same columns on Plans as on Banter at %i px', async px => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(px - 24)
    open('/keeper/banter')
    await waitFor(() => expect(names()).toContain('banter'))
    const banter = spines()
    cleanup()
    open('/keeper/plans')
    await waitFor(() => expect(names()).toContain('pond'))
    expect(spines()).toEqual(banter)
  })

  it('focuses the message field on i from any column of an agent with a chat', async () => {
    open('/keeper')
    press('KeyI')
    await waitFor(() => expect(document.activeElement?.matches('textarea')).toBe(true))
    expect(routeOf(location.hash).slice(2)).toEqual(['keeper', 'banter'])
  })

  it('focuses the message field from the menu over an open Banter', async () => {
    open('/keeper/banter')
    await waitFor(() => expect(document.querySelector('[data-tab="banter"] textarea')).toBeTruthy())
    press('Space')
    fireEvent.click(screen.getByRole('menuitem', { name: /Message/ }))
    await waitFor(() => expect(document.activeElement?.matches('textarea')).toBe(true))
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('draws every action of a working agent as a button with its key, on a file too', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh')
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('designer', { prompts: [AGENT_FILE] })] }])
    const busy = testBoard({
      areas: [testArea('designer')],
      sessions: [{ name: 'area:designer:9', kind: 'step', state: 'running' }],
    })
    const caps = () => [...document.querySelectorAll('[data-column="designer"] [data-cap]')]
    open('/designer/0', busy)
    await waitFor(() => expect(names()).toEqual(['designer', 'prompt', 'designer.md']))
    expect(screen.getByRole('button', { name: /^Stop/ })).toBeTruthy()
    expect(caps().map(x => x.textContent)).toEqual(['x', 'i', 't', 'd'])
  })

  const step = 'area:designer:9'
  const chat = 'chat-agent-designer'
  const chatArea = testArea('designer', {
    runs: [{ id: 9, area: 'designer', kind: 'chat', started: 1, output: { result: '', report: '' }, outcome: {} }],
  })
  it.each([
    ['the list', '', testArea('designer'), step],
    ['the agent’s column', '/designer', testArea('designer'), step],
    ['a file', '/designer/0', testArea('designer'), step],
    ['the list, its own chat the one run', '', chatArea, chat],
  ])('stops the one live run on the second x from %s', (_, path, area, name) => {
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('designer', { prompts: [AGENT_FILE] })] }])
    const idle = open(path, testBoard({ areas: [testArea('designer')] }))
    press('KeyX')
    press('KeyX')
    expect(run).not.toHaveBeenCalled()
    idle.unmount()
    const kind = name === chat ? ('chat' as const) : ('step' as const)
    const session = { name, kind, state: 'running' as const }
    open(path, testBoard({ areas: [area], sessions: [session] }))
    press('KeyX')
    expect(run).not.toHaveBeenCalled()
    press('KeyX')
    expect(run).toHaveBeenCalledExactlyOnceWith('session-stop', { name })
  })

  it('titles the menu of the agent’s column with the agent', () => {
    open('/keeper')
    press('Space')
    expect(screen.getByRole('menu').textContent).toMatch(/^Keeper/)
  })

  it.each(['keeper', 'guard', 'user'])('holds every tab the page of %s has', async role => {
    open('/' + role)
    const card = AREAS.find(c => c.area.agent === role)
    const member = MEMBERS.find(x => x.role === role) ?? m(role)
    const d: MemberData = {
      m: member,
      card,
      runs: [],
      deliveries: [],
      instructions: board.instructions,
      targets: board.instruction_targets ?? [],
      asks: [],
      security: board.security,
      rollouts: [],
      memory: role === 'keeper' ? FILES : [],
      plans: role === 'keeper' ? PLANS : [],
      features: board.features ?? [],
      messages: role === 'user' ? [] : undefined,
    }
    const rows = () =>
      [...document.querySelectorAll('[data-page-block="list"] [data-column-row]')].map(x =>
        x.getAttribute('data-column-row'),
      )
    const tabs = tabsOf(d, { file: 0, showFile: false }).map(t => t.id)
    await waitFor(() => expect(rows()).toEqual(tabs))
  })
})

function AllPlans() {
  return (
    <PanelContext.Provider value={false}>
      <BoardFixture.Provider value={board}>
        <PlansColumns route={useRoute().slice(2)} />
      </BoardFixture.Provider>
    </PanelContext.Provider>
  )
}

describe('the columns of plans', () => {
  it.each([
    ['of an agent', BASE + '/keeper/plans', BASE + '/keeper/plans/pond', () => <Page />],
    ['of every agent', '#/patrol/plans', '#/patrol/plans/keeper/pond', () => <AllPlans />],
  ])('lead by Enter from the list %s to an item’s ask and by Esc back', async (_, list, plan, page) => {
    history.replaceState(null, '', '/' + list)
    const { unmount } = render(page())
    await waitFor(() => expect(picked()).toContain('keeper/pond'))
    await waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe('keeper/pond'))
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(plan))
    // The item that waits for the user is the one the plan opens on.
    await waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe('2'))
    press('Escape')
    await waitFor(() => expect(location.hash).toBe(list))
    press('Enter')
    await waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe('2'))
    press('ArrowDown')
    press('Enter')
    expect(location.hash).toBe(plan)
    press('ArrowUp')
    press('Enter')
    expect(location.hash).toBe('#/issues/issue/41#steward-move')
    unmount()
  })

  it('open the picked item’s issue from its menu, under no o', async () => {
    history.replaceState(null, '', '/#/patrol/plans/keeper/pond')
    render(<AllPlans />)
    await waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe('2'))
    press('ArrowUp')
    press('Space')
    const item = screen.getByRole('menuitem', { name: /Open issue/ })
    expect(item.querySelector('kbd')?.textContent).not.toBe('o')
    expect(item.getAttribute('href')).toBe('#/issues/issue/40')
  })
})
