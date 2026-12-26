import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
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
    ['/keeper/1', ['prompt', 'tidy.md'], ['home', 'Critters', 'Keeper'], '1'],
    ['/keeper/memory/plans%2Fpond.md', ['memory', 'pond.md'], ['home', 'Critters', 'Keeper'], 'plans/pond.md'],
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

  it.each(['Escape', 'Cancel'])('goes back to the file a launch was opened from on %s', async how => {
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('designer', { prompts: [AGENT_FILE] })] }])
    open('/designer/0', testBoard({ areas: [testArea('designer')] }))
    press('KeyT')
    const start = await screen.findByRole('button', { name: 'Start' })
    expect(location.hash).toBe(BASE + '/designer')
    if (how === 'Escape') fireEvent.keyDown(start, { key: 'Escape', code: 'Escape' })
    else fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(location.hash).toBe(BASE + '/designer/0'))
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
    const row = picked().at(-1)
    press('Escape')
    await waitFor(() => expect(picked()).toEqual(['keeper']))
    press('Enter')
    await waitFor(() => expect(picked()).toEqual([row]))
    press('ArrowDown')
    const next = picked().at(-1)
    expect(next).not.toBe(row)
    // What a reload leaves: the page's memory is gone, the tab's storage and history stay.
    cleanup()
    forgetPicks()
    render(<Page />)
    await waitFor(() => expect(picked()).toEqual([next]))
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
    // Wide enough for the agent to stay whole beside its files.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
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
    expect(caps().map(x => x.textContent)).toEqual(['i', 't', 'd'])
  })

  it('opens a launch from a file at its button in the agent’s column', async () => {
    setTeam([{ id: 'ops', title: 'Ops', what: '', members: [m('designer', { prompts: [AGENT_FILE] })] }])
    open('/designer/0', testBoard({ areas: [testArea('designer')] }))
    expect(names()).toEqual(['prompt', 'designer.md'])
    press('KeyT')
    expect(await screen.findByRole('button', { name: 'Start' })).toBeTruthy()
    expect(location.hash).toBe(BASE + '/designer')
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
