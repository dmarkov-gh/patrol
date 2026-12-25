import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { KIT_ROUTE } from '../features/page'
import { setRegistry } from '../lib/registry'
import { setTeam } from '../lib/roster'
import { KIT_CONFIG } from '../pages/kit/fixtures'
import { Cmd } from '../ui/cmd'
import { canonicalRoute, isFlush, viewTitle } from './app-shell'
import { useShortcuts } from './hooks'

import type { Dept, Member } from '../api/roster'
import type { Board } from '../lib/types'

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getDeliveries: () => Promise.resolve([]),
  getConfig: () => Promise.resolve(KIT_CONFIG),
  getReview: () => Promise.reject(new Error('review gone')),
}))

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = testBoard()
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
    expect(to('patrol/critters/keeper/banter/x')).toEqual(['patrol', 'critters', 'keeper', 'banter'])
    expect(to('patrol/critters/keeper/memory/notes.md')).toEqual(['patrol', 'critters', 'keeper', 'memory', 'notes.md'])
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

  it.each([
    ['now', 'now', '', undefined],
    ['part/5/diff', 'part/5/diff', 'part/5', 'part-diff'],
    ['part/5/x', 'part/5', 'part/5', undefined],
    ['files/a.md/diff', 'files/a.md', 'files/a.md', undefined],
    ['changes/core:K-1', 'changes/core:K-1', 'changes/core:K-1', undefined],
    ['nope/5', '', '', undefined],
  ])('keeps task/K-1/%s in Bridge as %s, and in Lookout as %s', (path, bridge, lookout, anchor) => {
    const route = ['task', 'K-1', ...path.split('/')]
    const task = (rest: string) => ['task', 'K-1', ...rest.split('/').filter(Boolean)]
    expect(canonicalRoute(route, true)).toEqual({ to: task(bridge) })
    expect(canonicalRoute(route)).toEqual({ to: task(lookout), anchor })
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
  it.each([`/?in=cmux&bridge#/${KIT_ROUTE.join('/')}`, `/?in=cmux#/${KIT_ROUTE.join('/')}`])(
    'reports no page route and sends no bridge command from %s',
    async url => {
      history.replaceState(null, '', url)
      vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
      const fetched = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true,"flash":""}'))
      vi.resetModules()
      const { App } = await import('./app-shell')
      await import('../features/page')
      const { unmount } = await act(async () => render(<App />))
      const heading = await screen.findByRole('heading', { level: 1, name: 'UI kit' })
      expect(screen.getByRole('main').contains(heading)).toBe(true)
      const posted = fetched.mock.calls.map(([path]) => String(path))
      expect(posted.filter(p => /\/patrol\/(page|bridge)$/.test(p))).toEqual([])
      unmount()
      fetched.mockRestore()
      vi.unstubAllGlobals()
      history.replaceState(null, '', '/')
    },
  )
})

describe('the tailnet fixture', () => {
  it.each([
    ['tailnet', undefined],
    ['tailnet-lan', undefined],
    ['passkey-add', 'add'],
  ])('draws the full page for a %s phone at 390px: passkey block %s', async (state, block) => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.append(meta)
    history.replaceState(null, '', `/?state=${state}#/issues/board`)
    vi.stubGlobal('innerWidth', 390)
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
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
    const b = testBoard({ sessions: [{ name: 'chat-1', kind: 'chat', state: 'running', remote: true }] })
    vi.doMock('../lib/store', async orig => {
      const real = await orig<typeof import('../lib/store')>()
      const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
      return { ...real, useHealth: () => health, useBoard: () => b, useLoadedBoard: () => b }
    })
    vi.resetModules()
    const { App } = await import('./app-shell')
    const { container, unmount } = render(<App />)
    try {
      const main = await screen.findByRole('main')
      expect(screen.queryByRole('button', { name: 'Forget this device' })).toBeNull()
      const header = screen.getByRole('banner')
      expect(main.compareDocumentPosition(header)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      const chats = main.nextElementSibling
      expect(chats?.hasAttribute('data-remote-chats')).toBe(true)
      expect(chats?.nextElementSibling).toBe(header)
      expect(screen.queryByRole('button', { name: 'Wide mode' })).toBeNull()
      expect(container.querySelector('[data-confirm]')).toBeNull()
      expect(container.querySelector('[data-passkey]')?.getAttribute('data-passkey')).toBe(block)
      expect(screen.queryByText('Widen the window')).toBeNull()
      expect(fetched.mock.calls.filter(([, init]) => init?.method === 'POST')).toEqual([])
      fireEvent.click(within(header).getByRole('button', { name: /^(New|Installed|Available)/ }))
      expect((await screen.findByRole('menu')).getAttribute('data-side')).toBe('top')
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

describe('the pair fixture', () => {
  it('draws only the pair page with its code', async () => {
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
      expect(container.querySelector('header')).toBeNull()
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
    const below = screen.getByRole('banner').compareDocumentPosition(screen.getByRole('main'))
    expect(below).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(screen.queryByText('Research reports')).toBeNull()
    expect(document.querySelector('main .shimmer')).toBeNull()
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

const blockLayer = () => import('./block-layer')
const columns = () => import('../pages/critters-columns')
const featureColumns = () => import('../pages/feature-columns')
const taskColumns = () => import('../pages/task-columns')
const pondBoard = () =>
  testBoard({
    features: [{ name: 'pond', live: true, ready: true, jobs: ['feed'] }],
    jobs: [{ name: 'feed', label: 'Feed', owner: 'patrol', does: [], state: 'ok', every: '5m' }],
  })
/* eslint-disable import-x/no-restricted-paths -- a preload names the module React.lazy imports, which no index loads */
const appDesk = () => import('../features/app/desk')
const issueDesk = () => import('../features/issues/desk')
const reviewDesk = () => import('../features/reviews/desk')
const taskDesk = () => import('../features/tasks/desk')
/* eslint-enable import-x/no-restricted-paths */

// Renders App on `route` in a Bridge-wide Bridge tab unless `at` says otherwise; `lazy` loads its lazy modules first,
// so findBy never waits on an import. `await_` reads the posted paths.
async function onRoute(
  route: string,
  await_: (posted: () => string[]) => Promise<unknown>,
  lazy: (() => Promise<unknown>)[],
  at: { search: string; width: number; height?: number } = { search: '?in=cmux&bridge', width: 1280 },
  b = testBoard(),
  over: { connected?: boolean; stale?: boolean; gone?: boolean; OWN_UI?: string } = {},
) {
  history.replaceState(null, '', `/${at.search}#/` + route)
  vi.stubGlobal('innerWidth', at.width)
  vi.stubGlobal('innerHeight', at.height ?? 800)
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
  const answerOf = (path: string) => {
    if (path.endsWith('/api/runtime')) return new Response('', { status: 503 })
    if (path.includes('/api/job-runs'))
      return new Response('{"runs":[{"id":7,"job":"feed","owner":"patrol","started":1,"ended":2,"exit":0}],"total":1}')
    return new Response(/\/api\/(deliveries|subscriptions)/.test(path) ? '[]' : '{"ok":true,"flash":""}')
  }
  const fetched = vi.spyOn(globalThis, 'fetch').mockImplementation(path => Promise.resolve(answerOf(String(path))))
  vi.doMock('../lib/store', async orig => {
    const real = await orig<typeof import('../lib/store')>()
    const { OWN_UI = real.OWN_UI, ...state } = over
    const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false, ...state }
    return {
      ...real,
      OWN_UI,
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
  // Outside act React holds a retried lazy page back for up to 300 ms.
  const { unmount } = await act(async () => render(<App />))
  try {
    expect(await await_(() => fetched.mock.calls.map(([path]) => String(path)))).toBeTruthy()
  } finally {
    unmount()
    fetched.mockRestore()
    vi.doUnmock('../lib/store')
    vi.unstubAllGlobals()
    history.replaceState(null, '', '/')
  }
}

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

// The task with a part in work.
const partBoard = () => {
  const part = {
    id: 5,
    kind: 'part',
    category: '',
    origin: 'user',
    task: 'K-1',
    name: 'core',
    repo: 'g/core',
    branch: 'K-1-core',
    title: 'Part five',
    state: 'working',
    created: 1,
    updated: 1,
    waiting: {},
    shape: {},
    files: [],
    attempt: 1,
    steps: [],
    route: [{ step: 'code', status: 'current' }],
  }
  const tasks = [{ key: 'K-1', summary: task.summary, stage: 'parts', planner: false, parts: [part] }]
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task] }], tasks } as unknown as Board)
}

describe('the tasks surface', () => {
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
    const { rerender, unmount } = await act(async () => render(shown(false)))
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
  const lookout = { search: '', width: 500 }

  it.each([
    ['a task', 'task/K-1', 'K-1,now', 'Task one'],
    ['its files', 'task/K-1/files', 'K-1,files', 'Task one'],
    ['a part', 'task/K-1/part/5', 'K-1,core', 'Part five'],
    ['its diff', 'task/K-1/part/5/diff', 'diff', 'Part five'],
  ])('renders App on %s, columns in Bridge and its page in Lookout', async (_name, route, names, title) => {
    const drawn = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column')).join()
    await onRoute(
      route,
      () => waitFor(() => expect(drawn()).toBe(names)).then(() => !!document.querySelector('[data-hero] header')),
      [taskColumns],
      undefined,
      partBoard(),
    )
    await onRoute(
      route,
      async () => {
        await screen.findByRole('heading', { level: 1, name: title })
        return !drawn()
      },
      [taskPage],
      lookout,
      partBoard(),
    )
  })

  const steward = () => import('../pages/steward/page')

  it.each([
    ['issues', 'issues', () => screen.findByRole('group', { name: 'Views' }), [steward, issueDesk]],
    ['one issue', 'issues/issue/5', () => screen.findByText('No issue #5; it may be closed and gone.'), [steward]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    [
      'reviews',
      'reviews',
      () => screen.findByRole('group', { name: 'Views' }),
      [() => import('../features/reviews'), reviewDesk],
    ],
    ['one review', 'reviews/7', () => screen.findByText('review gone'), [() => import('../features/reviews')]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    ['the config page', 'patrol/feature/app/config', heading('Config'), [section, () => import('../features/app')]],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    ['a feature', 'patrol/feature/pond'],
    ['a job of it', 'patrol/feature/pond/job/feed'],
  ])('renders App on %s, columns in Bridge and its page in Lookout', async (_name, route) => {
    await onRoute(
      route,
      () => waitFor(() => expect(document.querySelector('[data-column="Feed"]')).toBeTruthy()).then(() => true),
      [section, featureColumns],
      undefined,
      pondBoard(),
    )
    await onRoute(
      route,
      async () => {
        await screen.findByRole('heading', { level: 1, name: 'pond' })
        return !document.querySelector('[data-column]')
      },
      [section, () => import('../pages/patrol/feature')],
      lookout,
      pondBoard(),
    )
  })

  it.each([
    ['critters', 'patrol/critters', () => screen.findByRole('region', { name: 'Critters' })],
    ['a member', 'patrol/critters/steward', heading('Steward')],
  ])('renders App on %s, a page of its own in Lookout', async (_name, route, wait) => {
    await onRoute(route, wait, [section, columns])
    await onRoute(
      route,
      async () => {
        await screen.findByRole('heading', { level: 1, name: /^(Critters|Steward)$/ })
        return !document.querySelector('[data-column]')
      },
      [section, () => import('../pages/team-member')],
      lookout,
    )
  })
})

it('disarms a button on a sub-page with Esc before it goes up', () => {
  const up = vi.fn()
  const nothing = () => {}
  function SubPage() {
    useShortcuts({
      up,
      back: nothing,
      togglePalette: nothing,
      clearFilter: () => false,
      focusFilter: nothing,
      openPage: nothing,
      toggleKeys: nothing,
      keysOpen: false,
      enabled: true,
    })
    return <Cmd cmd="" label="Wipe" confirm="Wipe it?" local onPress={nothing} />
  }
  render(<SubPage />)
  const button = screen.getByRole('button')
  fireEvent.click(button)
  const escape = () => fireEvent.keyDown(button, { key: 'Escape', code: 'Escape' })
  escape()
  expect([button.hasAttribute('data-armed'), up.mock.calls.length]).toEqual([false, 0])
  escape()
  expect(up).toHaveBeenCalledOnce()
})

describe('Escape and the header in Bridge', () => {
  const back = vi.fn()
  const pages = [
    () => import('../pages/areas/page'),
    () => import('../pages/steward/page'),
    () => import('../features/reviews'),
    blockLayer,
    appDesk,
    issueDesk,
    reviewDesk,
    taskDesk,
  ]
  const hero = () => waitFor(() => expect(document.querySelector('[data-hero] header')).toBeTruthy())
  // A page whose history has an entry of this tab before it, where goBack goes to history.back.
  const withPast = (
    route: string,
    check: () => Promise<unknown>,
    gone = false,
    lazy: (() => Promise<unknown>)[] = pages,
  ) =>
    onRoute(
      route,
      async () => {
        const entries = () => [{ url: location.origin + '/#/patrol' }]
        Object.assign(navigation, { canGoBack: true, currentEntry: { index: 1 }, entries })
        vi.spyOn(history, 'back').mockImplementation(back)
        return check()
      },
      lazy,
      undefined,
      undefined,
      { gone },
    ).finally(() => vi.restoreAllMocks())
  const escape = (from: Element) => fireEvent.keyDown(from, { key: 'Escape', code: 'Escape' })

  beforeEach(() => back.mockClear())

  it.each(['patrol', 'issues', 'tasks', 'reviews'])('goes up and never back on #/%s', route =>
    withPast(route, async () => {
      await hero()
      await waitFor(() => expect(document.querySelector('[data-page-block="list"]')).toBeTruthy())
      escape(document.body)
      const framed = document.activeElement
      if (framed) escape(framed)
      const button = document.querySelector<HTMLElement>('main button:not(:disabled)')
      button?.focus()
      if (button) escape(button)
      expect(back).not.toHaveBeenCalled()
      return framed instanceof HTMLElement && framed.dataset.pageBlock === 'list'
    }),
  )

  it('goes to the desk from the top of a review page', () =>
    withPast('reviews/7', async () => {
      await screen.findByText('review gone')
      escape(document.body)
      await screen.findByRole('group', { name: 'Views' })
      expect(back).not.toHaveBeenCalled()
      return location.hash === '#/reviews'
    }))

  it('returns from a task to the view and the row the desk was left at', async () => {
    const tasks = ['K-1', 'K-2', 'K-3'].map(key => ({ ...task, key, summary: 'Task ' + key }))
    const row = (key: string) => screen.findByTitle(new RegExp(`^${key} `))
    const current = async (key: string) => expect((await row(key)).getAttribute('aria-current')).toBe('true')
    await onRoute(
      'tasks',
      async () => {
        fireEvent.click(await screen.findByRole('button', { name: /^jira/ }))
        fireEvent.click(await row('K-2'))
        await waitFor(() => current('K-2'))
        const band = document.querySelector('[data-hero]')
        location.hash = '#/task/K-1'
        await waitFor(() => expect(document.querySelector('[data-column="K-1"]')).toBeTruthy())
        expect(document.querySelector('[data-hero]')).toBe(band)
        escape(document.body)
        await screen.findByRole('group', { name: 'Views' })
        await waitFor(() => current('K-2'))
        return location.hash === '#/tasks'
      },
      [...pages, taskColumns],
      undefined,
      testBoard({ groups: [{ name: 'In Progress', open: true, tasks }] }),
    )
  })

  it('walks the blocks of a sub-page and names a way to each of its actions', () => {
    onTestFinished(stubLayout())
    return onRoute(
      'patrol/feature/app/config',
      async () => {
        await screen.findAllByRole('heading', { name: 'Config' })
        const label = () => screen.getByRole('contentinfo').querySelector('span')?.textContent
        await waitFor(label)
        await waitFor(() => expect(document.querySelector('[data-framed]')).toBeTruthy())
        await act(() => new Promise(r => requestAnimationFrame(r)))
        const walked = new Set([label()])
        for (let n = 0; n < 12; n++) {
          fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowDown', code: 'ArrowDown' })
          walked.add(label())
        }
        expect(walked.size).toBeGreaterThan(1)
        fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })
        const list = (await screen.findByRole('heading', { name: 'Actions' })).closest('section')
        const texts = (tag: string) => [...(list?.querySelectorAll(tag) ?? [])].map(el => el.textContent)
        const keys = texts('dt')
        // The names of controls without one of their own.
        expect(texts('dd').filter(act => act === 'Button' || act === 'Field')).toEqual([])
        return keys.length > 0 && keys.every(k => /Space( \d)?$|^:$/.test(k))
      },
      [...pages, () => import('../features/app')],
      undefined,
      testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task] }] }),
    )
  })

  it('leads by Enter from the desk through the columns under the same hero and by Esc back to its row', () =>
    onRoute(
      'patrol',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const band = document.querySelector('[data-hero]')
        const on = (code: string) =>
          fireEvent.keyDown(document.activeElement ?? document.body, { key: code, code, cancelable: true })
        // The browser clicks a link on an Enter the page leaves to it.
        const enter = () => on('Enter') && fireEvent.click(document.activeElement ?? document.body)
        const at = (hash: string) => waitFor(() => expect(location.hash).toBe(hash))
        fireEvent.click(document.querySelector('[data-desk-row="section:critters"]') ?? document.body)
        const path = ['#/patrol', '#/patrol/critters', '#/patrol/critters/steward', '#/patrol/critters/steward/pins']
        for (const hash of path.slice(1)) {
          enter()
          await at(hash)
          await waitFor(() => expect(document.querySelector('[data-column]')).toBeTruthy())
          expect(document.querySelector('[data-hero]')).toBe(band)
          expect(screen.getAllByRole('contentinfo')).toHaveLength(1)
        }
        fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })
        await screen.findByRole('heading', { name: 'Columns' })
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
        for (const hash of path.slice(0, -1).reverse()) {
          on('Escape')
          await at(hash)
        }
        await screen.findByRole('group', { name: 'Views' })
        return document.querySelector('[data-desk-row="section:critters"][aria-current]')
      },
      [...pages, columns],
    ))

  it('leads by Enter from a feature to a run under the same hero and by Esc back to Patrol', () =>
    onRoute(
      'patrol/feature/pond',
      async () => {
        const row = (key: string) =>
          waitFor(() => expect(document.activeElement?.getAttribute('data-column-row')).toBe(key))
        const on = (code: string) =>
          fireEvent.keyDown(document.activeElement ?? document.body, { key: code, code, cancelable: true })
        // The browser clicks a link on an Enter the page leaves to it.
        const enter = () => on('Enter') && fireEvent.click(document.activeElement ?? document.body)
        await row('job:feed')
        const band = document.querySelector('[data-hero]')
        expect(band).toBeTruthy()
        const path = ['#/patrol/feature/pond', '#/patrol/feature/pond/job/feed', '#/patrol/feature/pond/job/feed/7']
        enter()
        await row('7')
        expect(location.hash).toBe(path[1])
        enter()
        await waitFor(() => expect(location.hash).toBe(path[2]))
        expect(document.querySelector('[data-hero]')).toBe(band)
        expect(screen.getAllByRole('contentinfo')).toHaveLength(1)
        fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })
        const list = (await screen.findByRole('heading', { name: 'Columns' })).closest('section')
        const keys = [...(list?.querySelectorAll('dt') ?? [])].map(x => x.textContent)
        expect(keys).toEqual(expect.arrayContaining(['r', 'x', 'o', 'z']))
        expect(keys).not.toContain('t')
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
        for (const hash of ['#/patrol', path[0], path[1]].reverse()) {
          on('Escape')
          await waitFor(() => expect(location.hash).toBe(hash))
        }
        return screen.findByRole('group', { name: 'Views' })
      },
      [...pages, featureColumns],
      undefined,
      pondBoard(),
    ))

  it('leaves the address to the columns’ keys while patrol is down', () =>
    withPast(
      'patrol/critters/steward',
      async () => {
        await waitFor(() => expect(document.querySelector('[data-column]')).toBeTruthy())
        for (const code of ['ArrowLeft', 'ArrowRight', 'ArrowDown', 'Enter', 'Escape', 'KeyI', 'KeyT'])
          fireEvent.keyDown(document.activeElement ?? document.body, { key: code, code })
        expect(location.hash).toBe('#/patrol/critters/steward')
        expect(back).not.toHaveBeenCalled()
        return true
      },
      true,
      [...pages, columns],
    ))

  it.each([
    [1280, 1],
    [500, 0],
  ])('draws at %i wide %i footers on a sub-page', (width, n) =>
    onRoute(
      'issues/issue/5',
      async () => {
        await screen.findByText('No issue #5; it may be closed and gone.')
        await waitFor(() => expect(screen.queryAllByRole('contentinfo')).toHaveLength(n))
        return true
      },
      pages,
      { search: '', width },
    ),
  )

  it.each([
    ['frames the first block and answers a key nothing takes', '', 1280, 1],
    ['frames nothing with an anchor in the URL', '#x', 1280, 0],
    ['frames and answers nothing on a narrow window', '', 300, 0],
    ['frames and answers nothing in Lookout', '', 500, 0],
  ])('on a sub-page %s', (_, anchor, width, framed) =>
    onRoute(
      'issues/issue/5' + anchor,
      async () => {
        await screen.findByText('No issue #5; it may be closed and gone.')
        if (width === 1280) await screen.findByRole('contentinfo')
        await act(() => new Promise(r => requestAnimationFrame(r)))
        expect(document.querySelectorAll('[data-framed]')).toHaveLength(framed)
        fireEvent.keyDown(document.activeElement ?? document.body, { code: 'KeyQ', key: 'q' })
        await act(() => new Promise(r => requestAnimationFrame(r)))
        const said = document.querySelector('[data-echo]')?.textContent
        expect(said).toBe(width === 1280 ? 'qno action here?keys' : undefined)
        return true
      },
      pages,
      { search: '', width },
    ),
  )

  it.each(['patrol', 'issues', 'tasks', 'reviews', 'reviews/7'])(
    'while patrol is down goes to the desk from #/%s, never back',
    route =>
      withPast(
        route,
        async () => {
          await screen.findAllByRole('banner')
          escape(document.body)
          await waitFor(() => expect(location.hash).toBe('#/' + route.split('/')[0]))
          expect(back).not.toHaveBeenCalled()
          return true
        },
        true,
      ),
  )

  it.each([
    ['offline', { connected: false }, /retrying/],
    ['stale', { stale: true }, /no update from patrol/],
    ['the older page', { OWN_UI: 'old' }, /older than patrol/],
  ])('keeps the bar of %s above the page', (_, over, text) =>
    onRoute(
      'tasks',
      async () => {
        await hero()
        return !screen.getByText(text).closest('main')
      },
      pages,
      undefined,
      { ...testBoard(), ui: 'new' },
      over,
    ),
  )

  const key = (letter: string) =>
    fireEvent.keyDown(document.activeElement ?? document.body, {
      code: 'Key' + letter.toUpperCase(),
      key: letter,
    })
  const row = () => document.querySelector('[data-hero] [data-testid="hero-row"]')
  const afterFold = () => localStorage.clear()

  it('folds the hero on every desk and on no sub-page', async () => {
    const b = { ...testBoard(), routes: ['tasks'] }
    await onRoute(
      'tasks',
      async () => {
        await hero()
        await screen.findByRole('group', { name: 'Views' })
        const header = document.querySelector('header')
        key('z')
        expect(row()?.contains(header)).toBe(true)
        location.hash = '#/issues'
        await screen.findByText('Loading the board…')
        expect(header?.closest('[data-testid="hero-stand-in"]')).toBeTruthy()
        b.routes = ['*']
        for (const page of ['reviews', 'patrol', 'issues']) {
          location.hash = '#/' + page
          await waitFor(() => expect(row()?.contains(header)).toBe(true))
        }
        location.hash = '#/issues/issue/5'
        await screen.findByText('No issue #5; it may be closed and gone.')
        return !row()
      },
      pages,
      undefined,
      b,
    ).finally(afterFold)
  })

  it('keeps the hero folded in a window under 800 high and the choice for a taller one', () =>
    onRoute(
      'issues',
      async () => {
        const fold = () => screen.queryByRole('button', { name: /^(Fold|Unfold)$/ })
        await screen.findByRole('group', { name: 'Views' })
        expect(row()).toBeTruthy()
        expect(fold()).toBeNull()
        key('z')
        expect(localStorage.getItem('patrol:hero:folded')).toBeNull()
        fireEvent.keyDown(document.body, { code: 'Slash', key: '?', shiftKey: true })
        const keys = within(await screen.findByRole('dialog', { name: 'Keyboard keys' }))
        const z = () => keys.queryByText('z', { selector: 'dt' })
        expect(z()).toBeNull()
        vi.stubGlobal('innerHeight', 800)
        act(() => void dispatchEvent(new Event('resize')))
        expect(z()).toBeTruthy()
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
        expect(fold()).toBeTruthy()
        return !row()
      },
      pages,
      { search: '', width: 1280, height: 700 },
    ).finally(afterFold))

  it.each(['patrol', 'patrol/critters/steward'])(
    'keeps the crew of #/%s framed when the hero folds and unfolds',
    route =>
      onRoute(
        route,
        async () => {
          const crew = () => document.querySelector('[data-page-block="crew"]')
          await waitFor(() => expect(crew()).toBeTruthy())
          await waitFor(() => expect(document.querySelector('[data-desk]')).toBeTruthy())
          key('c')
          for (const folded of [true, false, true]) {
            expect(document.activeElement).toBe(crew())
            key('z')
            expect([!!row(), row()?.contains(crew()) ?? false]).toEqual([folded, folded])
          }
          expect(document.activeElement).toBe(crew())
          if (route !== 'patrol') return true
          key('m')
          await screen.findByRole('menu')
          return !!row()
        },
        [...pages, columns],
        undefined,
        testBoard({ sessions: [{ name: 'chat-1', kind: 'chat', state: 'running' }] }),
      ).finally(afterFold),
  )

  it('keeps its place in the band while the next main page loads', async () => {
    const b = { ...testBoard(), routes: ['patrol'] }
    const inBand = (loading: boolean) => {
      const header = document.querySelector('main header')
      expect(!!header?.closest('[data-testid="hero-stand-in"]')).toBe(loading)
      expect(!!header?.closest('[data-hero]')).toBe(!loading)
      return header
    }
    await onRoute(
      'patrol',
      async () => {
        await hero()
        const header = inBand(false)
        location.hash = '#/issues'
        await screen.findByText('Loading the board…')
        expect(inBand(true)).toBe(header)
        expect(document.querySelector('main .shimmer')).toBeTruthy()
        b.routes = ['*']
        location.hash = '#/reviews'
        await hero()
        return inBand(false) === header
      },
      pages,
      undefined,
      b,
    )
  })

  it('keeps its place in the band while the columns load', async () => {
    let open = () => {}
    const gate = new Promise<void>(resolve => (open = resolve))
    const asked = vi.fn()
    vi.doMock('../pages/critters-columns', async orig => {
      asked()
      await gate
      return orig<object>()
    })
    const places = new Set<string>()
    const look = () => {
      const header = document.querySelector('header')
      if (header) places.add(header.closest('[data-testid="hero-stand-in"], [data-hero]') ? 'band' : 'above')
    }
    // It runs after each commit, so it sees no move within one.
    const watch = new MutationObserver(look)
    try {
      watch.observe(document.body, { childList: true, subtree: true })
      await onRoute(
        'patrol/critters/steward',
        async () => {
          look()
          await waitFor(() => {
            expect(asked).toHaveBeenCalled()
            expect(document.querySelector('main .shimmer')).toBeTruthy()
          })
          open()
          await screen.findByRole('heading', { name: 'Steward' })
          await hero()
          watch.disconnect()
          expect([...places]).toEqual(['band'])
          return true
        },
        pages,
      )
    } finally {
      watch.disconnect()
      vi.doUnmock('../pages/critters-columns')
    }
  })

  it('stands in the hero, or above a page without one', async () => {
    await onRoute(
      'issues',
      async () => {
        await hero()
        return screen.getAllByRole('banner').filter(h => h.hasAttribute('data-page-bar')).length === 1
      },
      pages,
    )
    await onRoute(
      'patrol/feature/app/config',
      async () => {
        await screen.findByRole('heading', { name: 'Config' })
        const [header] = screen.getAllByRole('banner')
        const main = screen.getByRole('main')
        return !main.contains(header) && header.compareDocumentPosition(main) === Node.DOCUMENT_POSITION_FOLLOWING
      },
      [...pages, () => import('../features/app')],
    )
  })
})

describe('width sets the layout', () => {
  const steward = () => import('../pages/steward/page')
  const areas = () => import('../pages/areas/page')
  // A board whose issue #7 asks to land.
  const asking = () => {
    const ask = { id: 4, at: 1, question: 'Land it?', options: [{ key: 'Land', label: 'Land', action: 'land' }] }
    const issue = { id: 7, category: 'bug', text: 'T7', source: 'user', age: '1h', at: 7, state: 'asking', ask }
    const b = testBoard()
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    return { ...b, steward: { ...b.steward, issues: [issue] } } as unknown as typeof b
  }
  const pageBox = () => document.querySelector('main > div > div')

  it('draws Bridge with its header and no switch in a 1280 window outside cmux', () =>
    onRoute(
      'issues',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const [header] = screen.getAllByRole('banner')
        expect(within(header).getByRole('link', { name: /^Issues/ })).toBeTruthy()
        expect(within(header).getByRole('button', { name: 'Command palette (⌘K)' })).toBeTruthy()
        expect(within(header).queryByRole('button', { name: /^Switch to/ })).toBeNull()
        return pageBox()?.classList.contains('max-w-page')
      },
      [steward, issueDesk],
      { search: '', width: 1280 },
    ))

  it.each([
    ['issues', 'New issue', [steward, issueDesk]],
    ['patrol', 'Move a pin', [areas, appDesk]],
  ])('lists the keys of the %s desk under ? and names it in one footer', (route, own, lazy) =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        expect(screen.getAllByRole('contentinfo')).toHaveLength(1)
        fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })
        const desk = (await screen.findByRole('heading', { name: 'Desk' })).closest('section') ?? document.body
        expect(within(desk).getByText(own)).toBeTruthy()
        return within(desk).queryByText('e') === null
      },
      lazy,
      { search: '', width: 1280 },
    ),
  )

  // Issue #8 is held with the steward's question, #7 asks; reviews 7 and 8 wait for a pick.
  const waiting = () => {
    const b = asking()
    const held = {
      ...b.steward.issues[0],
      id: 8,
      text: 'T8',
      ask: undefined,
      state: 'working',
      flow: {
        id: 8,
        held: 'x',
        state: 'working',
        origin: 'user',
        created: 1,
        shape: {},
        comments: [{ author: 'steward', text: 'Q' }],
      },
    }
    const cards = [7, 8].map(id => ({
      id,
      kind: 'review',
      category: 'bug',
      origin: 'mr',
      repo: 'group/svc',
      mr: `https://git.example/group/svc/-/merge_requests/${id}`,
      title: 'MR ' + id,
      state: 'working',
      column: 'pick',
      created: 1,
      updated: 1,
      waiting: {},
      shape: {},
      files: [],
      extra: {},
    }))
    const issues = [...b.steward.issues, held]
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    return { ...b, leaders: [{ role: 'inspector', cards }], steward: { ...b.steward, issues } } as unknown as typeof b
  }

  it.each([
    ['issues', '#7', [steward, issueDesk]],
    ['issues', '#8', [steward, issueDesk]],
    ['reviews', '!8', [() => import('../features/reviews'), reviewDesk]],
  ])('picks the desk row of a hero ask on %s for %s', (route, ref, lazy) =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const picked = () => document.querySelector('[data-desk-row][aria-current]')
        const ask = await waitFor(() => {
          const el = document.querySelector(`[data-hero] button[data-ask="${ref}"]`)
          expect(picked()).toBeTruthy()
          if (!el) throw new Error('no ask row')
          return el
        })
        const other = [...document.querySelectorAll<HTMLElement>('[data-desk-row]')].find(
          r => !r.textContent.includes(ref),
        )
        if (other) fireEvent.click(other)
        fireEvent.click(ask)
        await waitFor(() => {
          expect(picked()?.textContent).toContain(ref)
          expect(document.activeElement).toBe(picked())
        })
        return location.hash === '#/' + route
      },
      lazy,
      { search: '', width: 1280 },
      waiting(),
    ),
  )

  it('walks from Patrol to an issue’s question and back', () => {
    const y = () => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'y', code: 'KeyY' })
    const mark = (label: string) => screen.findByRole('button', { name: 'Next item that waits for you: ' + label })
    return onRoute(
      'patrol',
      async () => {
        await mark('1')
        const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
        fireEvent.keyDown(document.body, { key: '[', code: 'BracketLeft' })
        const first = picked()
        fireEvent.keyDown(document.body, { key: 'ArrowDown', code: 'ArrowDown' })
        const second = picked()
        expect(second).not.toBe(first)
        y()
        expect((await screen.findByRole('menu')).textContent).toContain('Land it?')
        expect(location.hash).toBe('#/issues')
        await mark('1 of 1')
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
        await mark('1')
        expect(screen.queryByRole('menu')).toBeNull()
        expect(picked()).toBe(second)
        return location.hash === '#/patrol'
      },
      [steward, areas, appDesk, issueDesk, blockLayer],
      { search: '', width: 1280 },
      asking(),
    )
  })

  it.each([
    [1280, 0],
    [500, 1],
  ])('arms an issue’s Land by key at %i wide', (width, sent) =>
    onRoute(
      'issues/issue/7',
      async posted => {
        const land = await screen.findByRole('button', { name: 'Land' })
        land.focus()
        const space = { key: ' ', code: 'Space' }
        expect([fireEvent.keyDown(land, space), fireEvent.keyUp(land, space)]).toEqual([!!sent, !!sent])
        if (sent) expect(screen.queryByRole('menu')).toBeNull()
        else fireEvent.keyDown(await screen.findByRole('menu'), { key: 'Escape', code: 'Escape' })
        fireEvent.click(land, { detail: 0 })
        const answers = () => posted().filter(p => p.includes('ask'))
        await waitFor(() => expect(answers()).toHaveLength(sent))
        return land.hasAttribute('data-armed') === !sent
      },
      [steward, blockLayer],
      { search: '', width },
      asking(),
    ),
  )

  it('draws Lookout in a 500 Bridge tab, which reports its route and switches back', () =>
    onRoute(
      'issues',
      async posted => {
        const [header] = await screen.findAllByRole('banner')
        expect(pageBox()?.classList.contains('max-w-page')).toBe(false)
        expect(within(header).getByRole('button', { name: 'Switch to Lookout' })).toBeTruthy()
        await vi.waitFor(() => expect(posted().filter(p => p.endsWith('/patrol/page'))).not.toEqual([]))
        expect(posted().filter(p => p.endsWith('/patrol/api/wide'))).toEqual([])
        return true
      },
      [steward],
      { search: '?in=cmux&bridge', width: 500 },
    ))

  it.each(['?in=cmux', '?in=cmux&bridge'])('reports the route from a hidden %s tab only once it shows', search => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    return onRoute(
      'issues',
      async posted => {
        const reports = () => posted().filter(p => p.endsWith('/patrol/page'))
        await screen.findAllByRole('banner')
        expect(reports()).toEqual([])
        visibility.mockReturnValue('visible')
        document.dispatchEvent(new Event('visibilitychange'))
        await vi.waitFor(() => expect(reports()).not.toEqual([]))
        return true
      },
      [steward],
      { search, width: 500 },
    ).finally(() => visibility.mockRestore())
  })
})
