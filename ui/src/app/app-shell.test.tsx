import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeAll, describe, expect, it, vi } from 'vitest'

import { BOARD_SECTIONS } from '../api/manifest'
import { testBoard } from '../fixtures/test-board'
import { KIT_ROUTE } from '../features/page'
import { setRegistry } from '../lib/registry'
import { setTeam } from '../lib/roster'
import { KIT_CONFIG } from '../pages/kit/fixtures'
import { canonicalRoute, isFlush, viewTitle } from './app-shell'

import type { Dept, Member } from '../api/roster'

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getDeliveries: () => Promise.resolve([]),
  getConfig: () => Promise.resolve(KIT_CONFIG),
  getReview: () => Promise.reject(new Error('review gone')),
}))

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = testBoard({ wide_mode: true })
  const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
  return {
    ...real,
    useHealth: () => health,
    useBoard: () => b,
    useLoadedBoard: () => b,
    useBoardKey: <T,>(f: (x: typeof b) => T) => f(b),
    useSteward: () => b.steward,
  }
})

const kit = (...rest: string[]) => [...KIT_ROUTE, ...rest]
const to = (path: string, search?: string) => canonicalRoute(path.split('/'), undefined, search).to

describe('canonicalRoute of the UI kit', () => {
  beforeAll(() => setRegistry({ ...testBoard().registry, stages: ['plan'] }))

  it('keeps the kit and a group where they are, with no anchor of its own', () => {
    expect(canonicalRoute(kit())).toEqual({ to: kit() })
    expect(canonicalRoute(kit('components', 'rows'))).toEqual({ to: kit('components', 'rows') })
    expect(canonicalRoute(kit('components', 'hero-states')).to).toEqual(kit('components', 'hero-states'))
  })

  it('sends an old one-part group, a section alone and the old hero groups to their pages', () => {
    expect(canonicalRoute(kit('rows')).to).toEqual(kit('components', 'rows'))
    expect(canonicalRoute(kit('heroes')).to).toEqual(kit('components', 'hero-states'))
    expect(canonicalRoute(kit('foundations')).to).toEqual(kit('foundations', 'colours'))
    expect(canonicalRoute(kit('components', 'hero')).to).toEqual(kit('components', 'hero-states'))
  })

  it('resolves the old controls, blocks and patrol routes to their subpage', () => {
    const at = (route: string[], search?: string) => canonicalRoute(route, undefined, search).to
    expect(at(kit('components', 'controls'))).toEqual(kit('components', 'controls-actions'))
    expect(at(kit('components', 'blocks'))).toEqual(kit('components', 'blocks-containers'))
    expect(at(kit('components', 'patrol'))).toEqual(kit('components', 'patrol-widgets'))
    expect(at(kit('controls'))).toEqual(kit('components', 'controls-actions'))
    expect(at(kit('components', 'controls'), '?item=Composer')).toEqual(kit('components', 'controls-hints'))
    expect(at(kit('controls'), '?item=Composer')).toEqual(kit('components', 'controls-hints'))
    expect(at(kit('components', 'blocks'), '?item=Viewer')).toEqual(kit('components', 'blocks-documents'))
    expect(at(kit('components', 'patrol'), '?item=Instructions')).toEqual(kit('components', 'patrol-widgets'))
    expect(at(kit('components', 'controls-hints'), '?item=Tip')).toEqual(kit('components', 'controls-hints'))
  })

  it('sends an unknown group to the front page', () => {
    expect(canonicalRoute(kit('nope')).to).toEqual(kit())
    expect(canonicalRoute(kit('components', 'nope')).to).toEqual(kit())
    expect(canonicalRoute(kit('foundations', 'rows')).to).toEqual(kit())
    for (const gone of [kit('pages'), kit('pages', 'patrol'), kit('components', 'header'), kit('components', 'broken')])
      expect(canonicalRoute(gone).to).toEqual(kit())
  })

  it('sends the old kit URLs, the member and area kit links included, to the kit, a group included', () => {
    expect(to('ui-kit')).toEqual(kit())
    expect(to('ui-kit/components/rows')).toEqual(kit('components', 'rows'))
    expect(to('ui-kit/rows')).toEqual(kit('components', 'rows'))
    expect(to('ui-kit/components/controls', '?item=Composer')).toEqual(kit('components', 'controls-hints'))
    expect(to('team/designer/kit')).toEqual(kit())
    expect(to('team/designer/kit/rows')).toEqual(kit('components', 'rows'))
    expect(to('patrol/area/designer/kit')).toEqual(kit())
    expect(to('patrol/area/designer/kit/rows')).toEqual(kit('components', 'rows'))
  })
})

describe('canonicalRoute of the pages moved into their features', () => {
  beforeAll(() => setRegistry({ ...testBoard().registry, stages: ['plan'] }))

  it('sends the old Config, Instructions and Repos URLs to their feature pages', () => {
    expect(to('patrol/config')).toEqual(['patrol', 'feature', 'app', 'config'])
    expect(to('patrol/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('issues/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('steward/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('patrol/repos')).toEqual(['patrol', 'feature', 'repositories', 'list'])
    expect(to('patrol/repos/a/b')).toEqual(['patrol', 'feature', 'repositories', 'list', 'a', 'b'])
    expect(to('patrol/repos/a/b/c/d/e')).toEqual(['patrol', 'feature', 'repositories', 'list', 'a', 'b', 'c', 'd', 'e'])
  })

  it('sends the old repositories repos routes to the list page', () => {
    expect(to('patrol/feature/repositories/repos')).toEqual(['patrol', 'feature', 'repositories', 'list'])
    const card = ['patrol', 'feature', 'repositories', 'list', 'g', 'x']
    expect(to('patrol/feature/repositories/repos/g/x')).toEqual(card)
    expect(to('patrol/repos/g/x')).toEqual(card)
    expect(to('patrol/feature/repositories/list/g/x')).toEqual(card)
  })

  it('sends the old Team URLs to Critters inside Patrol and the member under it', () => {
    expect(to('team')).toEqual(['patrol', 'critters'])
    expect(to('team/keeper')).toEqual(['patrol', 'critters', 'keeper'])
    expect(to('team/keeper/2')).toEqual(['patrol', 'critters', 'keeper', '2'])
    expect(to('team/guard/security')).toEqual(['patrol', 'critters', 'guard', 'security'])
    expect(to('steward/security')).toEqual(['patrol', 'critters', 'guard', 'security'])
    expect(to('steward/areas')).toEqual(['patrol', 'critters'])
    expect(to('steward/area/guard')).toEqual(['patrol', 'critters', 'guard'])
    expect(to('patrol/area/keeper')).toEqual(['patrol', 'critters', 'keeper'])
  })

  it('sends the old Gallery URL to Critters', () => {
    expect(to('gallery')).toEqual(['patrol', 'critters'])
  })

  it('sends the old top-level Critters URLs inside Patrol, cutting a deeper route', () => {
    expect(to('critters')).toEqual(['patrol', 'critters'])
    expect(to('critters/designer')).toEqual(['patrol', 'critters', 'designer'])
    expect(to('critters/keeper/2/x')).toEqual(['patrol', 'critters', 'keeper', '2'])
  })

  it('keeps Critters and a member where they are, and cuts a deeper route', () => {
    expect(to('patrol/critters')).toEqual(['patrol', 'critters'])
    expect(to('patrol/critters/keeper')).toEqual(['patrol', 'critters', 'keeper'])
    expect(to('patrol/critters/keeper/2/x')).toEqual(['patrol', 'critters', 'keeper', '2'])
  })

  it('sends the old Features page to the expanded Engine', () => {
    expect(to('patrol/features')).toEqual(['patrol', 'engine'])
    expect(to('patrol/features/x')).toEqual(['patrol', 'engine'])
  })

  it('keeps the Patrol block routes, and cuts a deeper one', () => {
    for (const block of ['garage', 'engine', 'runtime']) {
      expect(to('patrol/' + block)).toEqual(['patrol', block])
      expect(to('patrol/' + block + '/x')).toEqual(['patrol', block])
    }
    expect(to('patrol/activity')).toEqual(['patrol'])
  })

  it('sends the old team feature’s members and gallery to Critters, keeping the feature page', () => {
    expect(to('patrol/feature/app/config')).toEqual(['patrol', 'feature', 'app', 'config'])
    expect(to('patrol/feature/team')).toEqual(['patrol', 'feature', 'team'])
    expect(to('patrol/feature/team/keeper')).toEqual(['patrol', 'critters', 'keeper'])
    expect(to('patrol/feature/team/keeper/2')).toEqual(['patrol', 'critters', 'keeper', '2'])
    expect(to('patrol/feature/team/gallery')).toEqual(['patrol', 'critters'])
    expect(to('patrol/feature/store')).toEqual(['patrol', 'feature', 'store'])
  })
})

describe('the card pages of the tasks route', () => {
  beforeAll(() => setRegistry({ ...testBoard().registry, stages: ['plan'] }))

  it('keeps each card page and a group by its name, and sends any other view to the main page', () => {
    for (const view of ['board', 'chats', 'progress', 'research', 'loose'])
      expect(to('tasks/' + view)).toEqual(['tasks', view])
    expect(to('tasks/group/Backlog')).toEqual(['tasks', 'group', 'Backlog'])
    expect(to('tasks/group/Backlog/x')).toEqual(['tasks', 'group', 'Backlog'])
    expect(to('tasks/group')).toEqual(['tasks'])
    expect(to('tasks/nope')).toEqual(['tasks'])
  })

  it('titles each page by its card and a group by its name', () => {
    const title = (path: string) => viewTitle(path.split('/'), null)
    expect(title('tasks/chats')).toBe('Chats')
    expect(title('tasks/loose')).toBe('Not linked to a task')
    expect(title('tasks/group/Backlog')).toBe('Backlog')
    expect(title('tasks/nope')).toBe('Tasks')
  })

  it('shows a card page inside the panel margin, unlike the list', () => {
    expect(isFlush(true, ['tasks'])).toBe(true)
    expect(isFlush(true, ['tasks', 'chats'])).toBe(false)
  })
})

describe('isFlush on Critters and the feature pages', () => {
  it('keeps Critters, a member and the repos pages flush in a panel, the other feature pages and a security page not', () => {
    expect(isFlush(true, ['patrol', 'feature', 'repositories', 'list'])).toBe(true)
    expect(isFlush(true, ['patrol', 'feature', 'repositories', 'list', 'g', 'pictures'])).toBe(true)
    expect(isFlush(true, ['patrol', 'critters'])).toBe(true)
    expect(isFlush(true, ['patrol', 'critters', 'keeper'])).toBe(true)
    expect(isFlush(true, ['patrol', 'engine'])).toBe(true)
    expect(isFlush(false, ['patrol', 'engine'])).toBe(false)
    expect(isFlush(true, ['patrol', 'critters', 'guard', 'security'])).toBe(false)
    expect(isFlush(true, ['patrol', 'feature', 'team'])).toBe(false)
    expect(isFlush(true, ['patrol', 'feature', 'app', 'config'])).toBe(false)
    expect(isFlush(true, ['patrol', 'feature', 'prompts', 'instructions'])).toBe(false)
  })
})

describe('viewTitle on the reviews routes', () => {
  it('reads the old settled link as the Board, a review id as a review', () => {
    const title = (path: string) => viewTitle(path.split('/'), null)
    expect(title('reviews/auto')).toBe(title('reviews/board'))
    expect(title('reviews/auto')).not.toBe('Review auto')
    expect(title('reviews/12')).toBe('Review 12')
  })
})

describe('the banter routes of the leader pages', () => {
  beforeAll(() => setRegistry({ ...testBoard().registry, stages: ['plan'] }))

  it('keeps each route, titles it by its section and runs it flush in a panel', () => {
    for (const [page, label] of [
      ['issues', 'Issues'],
      ['tasks', 'Tasks'],
      ['reviews', 'Reviews'],
    ]) {
      expect(to(page + '/banter')).toEqual([page, 'banter'])
      expect(viewTitle([page, 'banter'], null)).toBe(label)
      expect(isFlush(true, [page, 'banter'])).toBe(true)
    }
  })
})

describe('viewTitle on Critters and the feature pages', () => {
  it('names the page, the repo path, Critters and a member by its nick', () => {
    setTeam([
      {
        id: 'ops',
        title: 'Ops',
        what: '',
        members: [{ role: 'keeper', kind: 'squirrel', nick: 'Keepnick', title: 'Keeper', what: '' }],
      },
    ])
    const title = (path: string) => viewTitle(path.split('/'), null)
    expect(title('patrol/feature/app/config')).toBe('App · Config')
    expect(title('patrol/feature/prompts/instructions')).toBe('Prompts · Instructions')
    expect(title('patrol/feature/repositories/list')).toBe('Repositories · List')
    expect(title('patrol/feature/repositories/list/g/pictures')).toBe('g/pictures')
    expect(title('patrol/critters')).toBe('Critters')
    expect(title('patrol/critters/keeper')).toBe('Keepnick')
    expect(title('patrol/critters/nobody')).toBe('Critters')
    expect(title('patrol/garage')).toBe('Garage')
    expect(title('patrol/engine')).toBe('Engine')
    expect(title('patrol/runtime')).toBe('Runtime')
    expect(title('patrol/feature/team')).toBe('Patrol')
    expect(title(KIT_ROUTE.join('/'))).toBe('UI kit')
    expect(title('patrol/feature/store')).toBe('Patrol')
  })

  it('names the leader pages by feature, loaded board or not', () => {
    const b = testBoard()
    for (const [page, label] of [
      ['issues', 'Issues'],
      ['tasks', 'Tasks'],
      ['reviews', 'Reviews'],
    ]) {
      expect(viewTitle([page], b)).toBe(label)
      expect(viewTitle([page], null)).toBe(label)
    }
  })
})

describe('the UI kit tab', () => {
  it.each([`/?in=cmux&wide#/${KIT_ROUTE.join('/')}`, `/?in=cmux#/${KIT_ROUTE.join('/')}`])(
    'reports no wide or page route and sends no wide command from %s, wide mode on',
    async url => {
      history.replaceState(null, '', url)
      vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
      const fetched = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true,"flash":""}'))
      vi.resetModules()
      const { App } = await import('./app-shell')
      await import('../features/page')
      const { unmount } = render(<App />)
      const heading = await screen.findByRole('heading', { level: 1, name: 'UI kit' })
      expect(screen.getByRole('main').contains(heading)).toBe(true)
      const posted = fetched.mock.calls.map(([path]) => String(path))
      expect(posted.filter(p => /\/patrol\/(api\/wide|page|wide)$/.test(p))).toEqual([])
      unmount()
      fetched.mockRestore()
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    },
  )
})

describe('the tailnet fixture', () => {
  it('draws the pocket page on any route at 390px with its own actions and Forget alone, and no NarrowScreen', async () => {
    // The core keys the server fills itself and names pocket (CoreSections), then the modules' ones.
    const pocketKeys = ['registry', 'team', 'routes', 'window', 'steward']
    for (const [k, s] of Object.entries(BOARD_SECTIONS))
      if (s.routes.some((r: string) => r === 'pocket')) pocketKeys.push(k)
    const ask = { id: 2, at: 1, kind: 'action', sender: 'keeper', text: 'Prune the worktrees' }
    const full = testBoard({ moves: [{ ...ask, command: 'make prune', dir: '/r' }] })
    const b = Object.fromEntries(
      Object.entries({ ...full, routes: ['pocket'] }).filter(([k]) => pocketKeys.includes(k)),
    )
    vi.doMock('../lib/store', async orig => {
      const real = await orig<typeof import('../lib/store')>()
      const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
      return { ...real, useHealth: () => health, useBoard: () => b, useLoadedBoard: () => b }
    })
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.append(meta)
    history.replaceState(null, '', '/?in=cmux&state=tailnet#/issues/board')
    vi.stubGlobal('innerWidth', 390)
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        disconnect() {}
      },
    )
    const beacon = vi.fn(() => true)
    vi.stubGlobal('navigator', { ...navigator, sendBeacon: beacon })
    const fetched = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true,"flash":""}'))
    vi.resetModules()
    const { App } = await import('./app-shell')
    let unmount = () => {}
    try {
      const view = render(<App />)
      unmount = view.unmount
      const { container } = view
      const row = await screen.findByRole('button', { name: /Prune the worktrees/ })
      fireEvent.click(row)
      expect(screen.getByText('cd /r && make prune')).toBeTruthy()
      expect(screen.queryByText('Widen the window')).toBeNull()
      const controls = container.querySelectorAll('button, a, input, textarea, select')
      expect([...controls].map(c => c.getAttribute('aria-label') ?? c.textContent?.replace(/ \(.*/, ''))).toEqual([
        'Your move',
        'Issues',
        'Tasks',
        'Reviews',
        'Refuse',
        'Reply',
        'Reply to the agent',
        'Reload',
        'Forget this device',
      ])
      expect(screen.getByText('alice@example.com')).toBeTruthy()
      const posts = () => fetched.mock.calls.filter(([, init]) => init?.method === 'POST')
      expect(posts()).toEqual([])
      fireEvent.click(screen.getByRole('button', { name: 'Refuse' }))
      expect(posts()).toEqual([])
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(posts().map(([url]) => url)).toEqual(['/patrol/area-ask']))
      const body = new URLSearchParams(String(posts()[0][1]?.body))
      expect([body.get('t'), body.get('args')]).toEqual(['fixture', '{"id":2,"answer":"refused"}'])
      const forget = screen.getByRole('button', { name: 'Forget this device' })
      fireEvent.click(forget)
      fireEvent.click(forget)
      await waitFor(() => expect(posts()).toHaveLength(2))
      expect(posts()[1][0]).toBe('/patrol/api/remote/forget')
      expect(String(posts()[1][1]?.body)).toBe('t=fixture')
      expect(beacon).not.toHaveBeenCalled()
    } finally {
      unmount()
      fetched.mockRestore()
      meta.remove()
      vi.doUnmock('../lib/store')
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    }
  })
})

describe('the pocket page without patrol', () => {
  it('says patrol does not answer beside a Reload', async () => {
    const b = { ...testBoard(), routes: ['pocket'] }
    vi.doMock('../lib/store', async orig => {
      const real = await orig<typeof import('../lib/store')>()
      const health = { b, connected: false, stale: false, at: 0, update: null, lostAt: 0, gone: false }
      return { ...real, useHealth: () => health, useBoard: () => b, useLoadedBoard: () => b }
    })
    const metas = ['patrol-entry', 'patrol-token'].map(name => {
      const m = document.createElement('meta')
      m.name = name
      m.content = 'tailnet'
      document.head.append(m)
      return m
    })
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
    vi.resetModules()
    const { App } = await import('./app-shell')
    try {
      const { unmount } = render(<App />)
      const banner = screen.getByText('patrol is not answering').closest<HTMLElement>('[data-lost]')
      expect(banner && within(banner).getByRole('button', { name: 'Reload' })).toBeTruthy()
      unmount()
    } finally {
      for (const m of metas) m.remove()
      vi.doUnmock('../lib/store')
      vi.unstubAllGlobals()
    }
  })
})

describe('the pair fixture', () => {
  it('draws the pair page with its code and no pocket page', async () => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.append(meta)
    history.replaceState(null, '', '/?state=pair')
    const fetched = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true,"flash":""}'))
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.resetModules()
    const { App } = await import('./app-shell')
    try {
      const { container, unmount } = render(<App />)
      expect(container.querySelector('[data-pair-code]')?.textContent).toMatch(/^\d{6}$/)
      expect(fetched.mock.calls.filter(([, init]) => init?.method === 'POST')).toEqual([])
      unmount()
    } finally {
      fetched.mockRestore()
      meta.remove()
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    }
  })
})

describe('leaving the pocket page on the desktop', () => {
  it('shows the loading screen, not a crash, while the board is still the pocket stream', async () => {
    const b = { registry: testBoard().registry, routes: ['pocket'] }
    vi.doMock('../lib/store', async orig => {
      const real = await orig<typeof import('../lib/store')>()
      const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
      return { ...real, useHealth: () => health, useBoard: () => b, useLoadedBoard: () => b }
    })
    history.replaceState(null, '', '/#/tasks')
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.resetModules()
    const { App } = await import('./app-shell')
    try {
      const { unmount } = render(<App />)
      expect(await screen.findByText('Loading the board…')).toBeTruthy()
      unmount()
    } finally {
      vi.doUnmock('../lib/store')
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    }
  })
})

describe('a section without a page of its own', () => {
  it('shows the loading screen, not the tasks lists, on a patrol-only board without research', async () => {
    const b = { ...testBoard(), routes: ['patrol'] }
    Reflect.deleteProperty(b, 'research')
    vi.doMock('../lib/store', async orig => {
      const real = await orig<typeof import('../lib/store')>()
      const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
      return { ...real, useHealth: () => health, useBoard: () => b, useLoadedBoard: () => b }
    })
    // A section no page owns; `team` now redirects to Patrol before the first frame is read.
    history.replaceState(null, '', '/#/nowhere/member')
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
    vi.stubGlobal('NavigateEvent', class extends Event {})
    vi.stubGlobal('navigation', new EventTarget())
    Element.prototype.scrollTo = () => {}
    vi.resetModules()
    const { App } = await import('./app-shell')
    const { unmount } = render(<App />)
    expect(await screen.findByText('Loading the board…')).toBeTruthy()
    expect(screen.queryByText('Research reports')).toBeNull()
    unmount()
    vi.doUnmock('../lib/store')
    vi.unstubAllGlobals()
    history.replaceState(null, '', '/')
  })
})

const member: Member = {
  role: 'steward',
  kind: 'kitten',
  nick: 'Steward',
  title: 'steward',
  what: 'does it',
  roles: [],
}
const dept: Dept = { id: 'leaders', title: 'Leaders', what: 'lead', members: [member] }

// Renders App on `route` in the wide tab; `lazy` loads its lazy modules first, so findBy never waits on an import.
async function onRoute(route: string, await_: () => Promise<unknown>, lazy: (() => Promise<unknown>)[]) {
  history.replaceState(null, '', '/?wide#/' + route)
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  vi.stubGlobal('NavigateEvent', class extends Event {})
  vi.stubGlobal('navigation', new EventTarget())
  Element.prototype.scrollTo = () => {}
  const fetched = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementation(() => Promise.resolve(new Response('{"ok":true,"flash":""}')))
  vi.doMock('../lib/store', async orig => {
    const real = await orig<typeof import('../lib/store')>()
    const b = testBoard({ wide_mode: true })
    const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
    return {
      ...real,
      useHealth: () => health,
      useBoard: () => b,
      useLoadedBoard: () => b,
      useBoardKey: <T,>(f: (x: typeof b) => T) => f(b),
      useSteward: () => b.steward,
    }
  })
  vi.resetModules()
  const roster = await import('../lib/roster')
  roster.setTeam([dept])
  const { App } = await import('./app-shell')
  for (const load of lazy) await load()
  const { unmount } = render(<App />)
  try {
    expect(await await_()).toBeTruthy()
  } finally {
    unmount()
    fetched.mockRestore()
    vi.doUnmock('../lib/store')
    vi.unstubAllGlobals()
    history.replaceState(null, '', '/')
  }
}

describe('the tasks surface', () => {
  const task = {
    key: 'K-1',
    summary: 'Task one',
    status: 'To Do',
    line: '',
    tone: 'idle' as const,
    planner: false,
    workers: 0,
    repos: [],
    worktrees: [],
    news: [],
    url: 'https://jira.example.com/K-1',
    can: { stop: true, card: true },
  }
  const featureOff = (name: string, live: boolean) => [{ name, live, ready: live, off_by: live ? undefined : 'page' }]
  const board = (live: boolean) =>
    testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [task] }],
      features: featureOff('tasks', live),
    })

  // Renders App on `route` over a BoardFixture board, which useAvailable reads.
  async function onFixture(route: string, of: (live: boolean) => ReturnType<typeof testBoard>) {
    history.replaceState(null, '', '/#/' + route)
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
    vi.stubGlobal('NavigateEvent', class extends Event {})
    vi.stubGlobal('navigation', new EventTarget())
    Element.prototype.scrollTo = () => {}
    const fetched = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(() => Promise.resolve(new Response('{"ok":true,"flash":""}')))
    const health = { b: of(false), connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
    vi.doMock('../lib/store', async orig => ({
      ...(await orig<typeof import('../lib/store')>()),
      useHealth: () => health,
    }))
    vi.resetModules()
    const { BoardFixture } = await import('../lib/store')
    const { App } = await import('./app-shell')
    const shown = (live: boolean) => (
      <BoardFixture.Provider value={of(live)}>
        <App />
      </BoardFixture.Provider>
    )
    const { rerender, unmount } = render(shown(false))
    const done = () => {
      unmount()
      fetched.mockRestore()
      vi.doUnmock('../lib/store')
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    }
    return { live: () => rerender(shown(true)), done }
  }

  it('holds the buttons and menu commands of a tasks route while the tasks feature is not live', async () => {
    const page = await onFixture('tasks', board)
    fireEvent.click(await screen.findByRole('button', { name: /^Jira/ }))
    fireEvent.click(await screen.findByRole('button', { name: /^In progress/ }))
    const stop = await screen.findByRole('button', { name: /^Stop/ })
    expect(stop.getAttribute('aria-disabled')).toBe('true')
    const row = within(stop.closest<HTMLElement>('.border-t') ?? document.body)
    fireEvent.pointerDown(row.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    const card = () => menu.getByText('Open card in cmux').getAttribute('aria-disabled')
    expect(card()).toBe('true')
    expect(menu.getByRole('menuitem', { name: /Open in Jira/ }).getAttribute('href')).toBe(task.url)
    page.live()
    expect(card()).toBeNull()
    expect(screen.getByRole('button', { name: /^Stop/, hidden: true }).getAttribute('aria-disabled')).toBeNull()
    page.done()
  })

  it('holds the commands of a reviews route while the reviews feature is not live', async () => {
    const page = await onFixture('reviews', live => testBoard({ features: featureOff('reviews', live) }))
    const held = await screen.findAllByTitle(/reviews turned off by you/)
    expect(held[0].getAttribute('aria-disabled')).toBe('true')
    page.live()
    expect(screen.queryAllByTitle(/reviews turned off by you/)).toEqual([])
    page.done()
  })
})

describe('the lazy sections', () => {
  const heading = (name: string | RegExp) => () => screen.findAllByRole('heading', { name })

  const taskPage = () => import('../pages/task/page')
  const section = () => import('../pages/areas/page')
  const team = () => import('../pages/team')

  it.each([
    ['a task', 'task/K-1', heading('Activity')],
    ['its changes tab', 'task/K-1/changes', heading(/^Chains/)],
    ['its files tab', 'task/K-1/files', heading('Card')],
    ['its parts tab', 'task/K-1/parts', heading('Parts')],
  ])('renders App on %s', (_name, route, wait) => onRoute(route, wait, [taskPage]))

  const steward = () => import('../pages/steward/page')

  it.each([
    ['issues', 'issues', heading('Board'), [steward]],
    ['one issue', 'issues/issue/5', () => screen.findByText('No issue #5; it may be closed and gone.'), [steward]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    ['reviews', 'reviews', heading('Board'), [() => import('../features/reviews')]],
    ['one review', 'reviews/7', () => screen.findByText('review gone'), [() => import('../features/reviews')]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    [
      'a feature page',
      'patrol/feature/app',
      () => screen.findByText('No such feature.'),
      [section, () => import('../pages/patrol/feature')],
    ],
    ['the config page', 'patrol/feature/app/config', heading('Config'), [section, () => import('../features/app')]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    ['critters', 'patrol/critters', heading('Critters'), [section, team]],
    [
      'a member page',
      'patrol/critters/steward',
      heading('Steward'),
      [section, team, () => import('../pages/team-member')],
    ],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))
})
