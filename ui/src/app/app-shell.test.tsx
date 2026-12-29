import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { KIT_ROUTE } from '../features/page'
import { setRegistry } from '../lib/registry'
import { setTeam } from '../lib/roster'
import { KIT_CONFIG } from '../pages/kit/setting-fixtures'
import { Cmd } from '../ui/cmd'
import { bridgeFlush, canonicalRoute, deskAt, isFlush, viewTitle } from './app-shell'
import { COLUMN_ID } from './changes'
import { useShortcuts } from './hooks'

import type { Dept, Member } from '../api/roster'
import type { Board } from '../lib/types'

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getDeliveries: () => Promise.resolve([]),
  getPlans: () =>
    Promise.resolve([
      {
        agent: 'guard',
        slug: 'pond',
        state: 'open',
        closed: 0,
        total: 1,
        at: 1,
        items: [{ n: '1', title: 'Fill it' }],
      },
    ]),
  getRecord: (table: string, id: string) =>
    Promise.resolve({
      table,
      id,
      owner: '',
      fields: [
        { name: 'id', type: 'INTEGER', value: 1 },
        { name: 'payload', type: 'TEXT', value: 'full' },
      ],
      in: [{ table: 'delivery', column: 'run', total: 1, refs: [{ table: 'delivery', column: 'run', id: '3' }] }],
    }),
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
    expect(to('patrol/config')).toEqual(['patrol', 'feature', 'app', 'settings'])
    expect(to('patrol/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('issues/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('steward/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('patrol/repos')).toEqual(['patrol', 'feature', 'repositories', 'list'])
    expect(to('patrol/repos/a/b')).toEqual(['patrol', 'feature', 'repositories', 'list', 'a', 'b'])
    expect(to('patrol/repos/a/b/c/d/e')).toEqual(['patrol', 'feature', 'repositories', 'list', 'a', 'b', 'c', 'd', 'e'])
  })

  it.each([
    ['patrol/record/delivery/3', 'bus/deliveries', 'delivery-3'],
    ['patrol/feature/bus/record/subscription/4', 'bus/subscriptions', 'subscription-4'],
    ['patrol/record/event/5', 'events/events', 'event-5'],
    ['patrol/feature/events/record/call/6', 'events/calls', 'call-6'],
    ['patrol/record/mr/https://git.example/g/p/7', 'events/events', 'mr-https%3A%2F%2Fgit.example%2Fg%2Fp%2F7'],
    ['patrol/feature/bus/record/mr/https://git.example/7', 'events/events', 'mr-https%3A%2F%2Fgit.example%2F7'],
  ])('sends the record %s to the list %s in Bridge and leaves it alone in Lookout', (record, list, anchor) => {
    // An MR's id is its URL, one part of the route.
    const [path, url] = record.split(/\/(?=https:)/)
    const route = url ? [...path.split('/'), url] : path.split('/')
    expect(canonicalRoute(route, true)).toEqual({ to: ['patrol', 'feature', ...list.split('/')], anchor })
    expect(canonicalRoute(route)).toEqual({ to: route })
  })

  it.each([
    ['tasks/chats', 'tasks-chats'],
    ['tasks/loose', 'tasks-loose'],
    ['tasks/research', 'tasks-research'],
    ['tasks/progress', 'tasks-progress'],
    ['tasks/group/To Do', 'tasks-g-To%20Do'],
  ])('sends the list %s to the desk at %s in Bridge and leaves it alone in Lookout', (list, anchor) => {
    const route = list.split('/')
    expect(canonicalRoute(route, true)).toEqual({ to: ['tasks'], anchor })
    expect(canonicalRoute(route)).toEqual({ to: route })
  })

  it('leaves a record of no list alone in Bridge too', () => {
    const route = ['patrol', 'record', 'db_query', '7']
    expect(canonicalRoute(route, true)).toEqual({ to: route })
  })

  const page = ['patrol', 'feature', 'app', 'settings']
  it.each([
    ['patrol/settings', undefined],
    ['patrol/settings/kube', 'kube'],
    ['patrol/settings/theme', 'page'],
    ['patrol/settings/intake', 'issues'],
    ['patrol/settings/features', undefined],
    ['patrol/config', undefined],
    ['patrol/config/kube', 'kube'],
    ['patrol/config/profiles', 'claude'],
  ])('sends %s to the columns in Bridge and to the page in Lookout', (at, feature) => {
    const route = at.split('/')
    const columns = ['patrol', 'settings', ...(feature ? [feature] : [])]
    expect(canonicalRoute(route, true)).toEqual({ to: columns })
    expect(canonicalRoute(route)).toEqual({ to: page, anchor: feature && `config-${feature}-` })
  })

  it.each(['settings', 'config'])('sends the %s page to its columns only in Bridge and with an anchor', id => {
    const route = ['patrol', 'feature', 'app', id]
    const anchor = 'config-kube-timeout'
    expect(canonicalRoute(route, true, '', anchor)).toEqual({ to: ['patrol', 'settings'] })
    expect(canonicalRoute(route, true)).toEqual({ to: page })
    expect(canonicalRoute(route, false, '', anchor)).toMatchObject({ to: page })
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
    expect(to('patrol/feature/team')).toEqual(['patrol', 'feature', 'team'])
    expect(to('patrol/feature/team/keeper')).toEqual(['patrol', 'critters', 'keeper'])
    expect(to('patrol/feature/team/keeper/2')).toEqual(['patrol', 'critters', 'keeper', '2'])
    expect(to('patrol/feature/team/gallery')).toEqual(['patrol', 'critters'])
    expect(to('patrol/feature/store')).toEqual(['patrol', 'feature', 'store'])
  })
})

describe('the Board addresses', () => {
  it.each([
    ['issues/board', 'issues', 'st-board'],
    ['tasks/board', 'tasks', 'sh-board'],
    ['reviews/board', 'reviews', 'sq-board'],
    ['reviews/auto', 'reviews', 'sq-board'],
  ])('open %s as the desk with its anchor in Bridge alone', (path, desk, anchor) => {
    const route = path.split('/')
    expect(canonicalRoute(route, true)).toEqual({ to: [desk], anchor })
    expect(canonicalRoute(route)).toEqual({ to: route })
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
    expect(isFlush(true, ['patrol', 'feature', 'app', 'settings'])).toBe(true)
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
      expect(deskAt([page, 'banter'])).toBe(page)
      expect(bridgeFlush([page, 'banter'])).toBe(true)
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
    expect(title('patrol/feature/app/settings')).toBe('App · Settings')
    expect(title('patrol/feature/prompts/instructions')).toBe('Prompts · Instructions')
    expect(title('patrol/feature/repositories/list')).toBe('Repositories · List')
    expect(title('patrol/feature/repositories/list/g/pictures')).toBe('g/pictures')
    expect(title('patrol/critters')).toBe('Critters')
    expect(title('patrol/critters/keeper')).toBe('Keepnick')
    expect(title('patrol/critters/nobody')).toBe('Critters')
    expect(title('patrol/settings/kube')).toBe('Settings')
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
const issueColumns = () => import('../pages/issue-columns')
const reviewColumns = () => import('../pages/review-columns')
const pondBoard = () =>
  testBoard({
    features: [{ name: 'pond', live: true, ready: true, jobs: ['feed'] }],
    jobs: [{ name: 'feed', label: 'Feed', owner: 'patrol', does: [], state: 'ok', every: '5m' }],
  })
/* eslint-disable import-x/no-restricted-paths -- a preload names the module React.lazy imports, which no index loads */
const appDesk = () => import('../features/app/desk')
const issueDesk = () => import('../features/issues/desk')
const steward = () => import('../features/issues/page')
const reviewDesk = () => import('../features/reviews/desk')
const taskDesk = () => import('../features/tasks/desk')
const launcher = () => import('../features/tasks/launcher')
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
    if (path.includes('/diff')) return new Response('{"patch":""}')
    return new Response(/\/api\/(deliveries|subscriptions|profiles)/.test(path) ? '[]' : '{"ok":true,"flash":""}')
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

// A board whose issue #7 asks to land.
const askingBoard = () => {
  const ask = { id: 4, at: 1, question: 'Land it?', options: [{ key: 'Land', label: 'Land', action: 'land' }] }
  const issue = { id: 7, category: 'bug', text: 'T7', source: 'user', age: '1h', at: 7, state: 'asking', ask }
  const b = testBoard()
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return { ...b, steward: { ...b.steward, issues: [issue] } } as unknown as typeof b
}

const reviewBoard = () => {
  const card = {
    id: 7,
    kind: 'review',
    category: '',
    origin: 'mr',
    title: 'Review seven',
    mr: 'https://git.example/g/core/-/merge_requests/7',
    column: 'reviewing',
    state: 'working',
    created: 1,
    updated: 1,
    waiting: {},
    shape: {},
    files: [],
  }
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return testBoard({ leaders: [{ role: 'inspector', cards: [card] }] as unknown as Board['leaders'] })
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

  it.each([
    ['', ''],
    ['/activity', ''],
    ['/diff', '#issue-diff'],
    ['/bus', '#issue-bus'],
    ['/approvals', '#issue-approvals'],
    ['/text/groom', '#text-groom'],
    ['/step/code/12', '#step-12'],
    ['/now/run/12', '#step-12'],
  ])('renders App on an issue’s %s, columns in Bridge and its page in Lookout', async (level, anchor) => {
    const drawn = () => document.querySelectorAll('[data-column]').length > 0
    const at = '#/issues/issue/7'
    const b = askingBoard()
    await onRoute(
      'issues/issue/7' + level,
      async () => {
        await waitFor(() => expect(drawn()).toBe(true))
        expect(document.querySelector('[data-hero] header')).toBeTruthy()
        return location.hash === at + level
      },
      [issueColumns, blockLayer],
      undefined,
      b,
    )
    await onRoute(
      'issues/issue/7' + level,
      async () => {
        await screen.findByRole('button', { name: 'Land' })
        await waitFor(() => expect(location.hash).toBe(at + anchor))
        return !drawn()
      },
      [steward],
      lookout,
      b,
    )
  })

  it.each([
    ['issues', 'issues', () => screen.findByRole('group', { name: 'Views' }), [steward, issueDesk]],
    [
      'reviews',
      'reviews',
      () => screen.findByRole('group', { name: 'Views' }),
      [() => import('../features/reviews'), reviewDesk],
    ],
  ])('renders App on %s', (_name, route, wait, lazy) => onRoute(route, wait, lazy))

  it.each([
    ['', ''],
    ['/now', ''],
    ['/findings', '#review-findings'],
    ['/activity', '#review-talk'],
    ['/diff', '#review-diff'],
    ['/events', '#review-activity'],
    ['/text/summary', '#text-summary'],
    ['/step/review/12', '#step-12'],
  ])('renders App on a review’s %s, columns in Bridge and its page in Lookout', async (level, anchor) => {
    const drawn = () => document.querySelectorAll('[data-column]').length > 0
    const at = '#/reviews/7'
    await onRoute(
      'reviews/7' + level,
      async () => {
        await waitFor(() => expect(drawn()).toBe(true))
        expect(document.querySelector('[data-hero] header')).toBeTruthy()
        return location.hash === at + level
      },
      [reviewColumns, blockLayer],
      undefined,
      reviewBoard(),
    )
    await onRoute(
      'reviews/7' + level,
      async () => {
        await screen.findByRole('heading', { level: 1, name: 'Review seven' })
        await waitFor(() => expect(location.hash).toBe(at + anchor))
        return !drawn()
      },
      [() => import('../features/reviews')],
      lookout,
      reviewBoard(),
    )
  })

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
    steward,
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
      escape(document.activeElement ?? document.body)
      const framed = document.activeElement
      if (framed) escape(framed)
      const button = document.querySelector<HTMLElement>('main button:not(:disabled)')
      button?.focus()
      if (button) escape(button)
      expect(back).not.toHaveBeenCalled()
      return framed instanceof HTMLElement && framed.dataset.pageBlock === 'list'
    }),
  )

  it('goes to the desk from the top of a review', () =>
    withPast(
      'reviews/7',
      async () => {
        await waitFor(() => expect(document.querySelector('[data-column]')).toBeTruthy())
        escape(document.body)
        await screen.findByRole('group', { name: 'Views' })
        expect(back).not.toHaveBeenCalled()
        return location.hash === '#/reviews'
      },
      false,
      [...pages, reviewColumns],
    ))

  it('goes back to the desk pin a sub-page was opened from', async ({ onTestFinished }) => {
    // The stubbed navigation has one entry key for every test.
    onTestFinished(() => sessionStorage.clear())
    await onRoute(
      'tasks',
      async () => {
        const { openFromPin } = await import('./pin-return')
        openFromPin({ route: '#/task/K-1', id: 3, at: 0, wide: false })
        await waitFor(() => expect(document.querySelector('[data-column="K-1"]')).toBeTruthy())
        // A page without columns: its Esc is the shell's own.
        openFromPin({ route: '#/settings', id: 4, at: 1, wide: true })
        await waitFor(() => expect(document.querySelector('[data-column]')).toBeNull())
        // Widened Pins are an address only the pin's return takes.
        escape(document.body)
        return location.hash === '#/patrol/pins'
      },
      [...pages, taskColumns],
      undefined,
      testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [{ ...task, key: 'K-1' }] }] }),
    )
  })

  it('returns from a task to the view and the row the desk was left at', async () => {
    const tasks = ['K-1', 'K-2', 'K-3'].map(key => ({ ...task, key, summary: 'Task ' + key }))
    const row = (key: string) => screen.findByRole('button', { name: new RegExp(`^${key}\\s*Task ${key}`) })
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

  it('stays on the page on a digit and a palette destination while a field holds unsent text', () =>
    onRoute(
      'tasks',
      async () => {
        await hero()
        const field = document.body.appendChild(document.createElement('input'))
        field.toggleAttribute('data-unsent', true)
        fireEvent.keyDown(document.body, { key: '1', code: 'Digit1' })
        fireEvent.keyDown(document.body, { key: 'k', metaKey: true })
        fireEvent.click(await screen.findByRole('option', { name: /issues/i }))
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
        field.remove()
        return location.hash === '#/tasks'
      },
      pages,
    ))

  it('picks the first row on the open desk’s own digit, keeping the address, and focuses it on return', async () => {
    const tasks = ['K-1', 'K-2'].map(key => ({ ...task, key, summary: 'Task ' + key }))
    const digit = () =>
      fireEvent.keyDown(document.activeElement ?? document.body, { key: '3', code: 'Digit3', cancelable: true })
    const frame = () => act(() => new Promise(r => requestAnimationFrame(r)))
    await onRoute(
      '',
      async () => {
        fireEvent.click(await screen.findByRole('button', { name: /^jira/ }))
        const first = await screen.findByRole('button', { name: /^K-1\s*Task K-1/ })
        fireEvent.click(await screen.findByRole('button', { name: /^K-2\s*Task K-2/ }))
        await frame()
        for (let n = 0; n < 2; n++) {
          digit()
          await waitFor(() => expect(document.activeElement).toBe(first))
          await frame()
        }
        expect(document.querySelector('[data-echo]')?.textContent ?? '').not.toContain('no action here')
        expect(location.hash).toBe('#/')
        act(() => screen.getByRole('link', { name: /^Patrol/ }).focus())
        fireEvent.click(document.activeElement ?? document.body, { detail: 1 })
        await waitFor(() => expect(document.activeElement?.closest('[data-desk-row]')).toBeTruthy())
        digit()
        await waitFor(() => expect(document.activeElement?.textContent).toMatch(/^K-1/))
        return location.hash === '#/tasks'
      },
      pages,
      undefined,
      testBoard({ groups: [{ name: 'In Progress', open: true, tasks }] }),
    )
  })

  it('draws patrol/engine as the desk in Bridge, the Engine page in a panel', async () => {
    const b = testBoard({ features: [{ name: 'store', live: true, ready: true }] })
    await onRoute(
      'patrol/runtime',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        await waitFor(() => expect(location.hash).toBe('#/patrol'))
        return document.querySelector('[data-desk-row="runtime:overview"][aria-current]')
      },
      pages,
      undefined,
      b,
    )
    await onRoute(
      'patrol/runtime',
      async () => {
        await screen.findByRole('link', { name: 'Collapse Runtime' })
        expect(document.querySelector('[data-desk]')).toBeNull()
        return location.hash === '#/patrol/runtime'
      },
      pages,
      { search: '', width: 500 },
      b,
    )
    await onRoute(
      'patrol/engine',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        await waitFor(() => expect(location.hash).toBe('#/patrol'))
        return document.querySelector('[data-desk-row="feature:store"][aria-current]')
      },
      pages,
      undefined,
      b,
    )
    await onRoute(
      'patrol/engine',
      async () => {
        await screen.findByRole('link', { name: /store/ })
        expect(document.querySelector('[data-desk]')).toBeNull()
        return location.hash === '#/patrol/engine'
      },
      pages,
      { search: '', width: 500 },
      b,
    )
  })

  it.each([
    ['patrol/pins', /pins/i],
    ['patrol/garage', /a cause/],
    ['patrol/feature/prompts/instructions', /Be brief/],
  ])('keeps the desk drawn between #/patrol and #/%s, a page of its own in Lookout', async (route, text) => {
    const face = { kind: 'page', label: 'A pin', widget: '', name: '' }
    const item = { id: 1, route: 'patrol', ...face, cols: 1, rows: 1, sizes: [], size: 's' }
    const b = testBoard({
      pins: { place: 'top', fold: 'folds', items: [item] },
      causes: [{ id: 'c1', kind: 'problem', what: 'a cause', why: 'a sample', fix: { kind: 'none' } }],
      instructions: [{ id: 7, text: 'Be brief', target: '', source: 'user', state: 'on' }],
    })
    const desk = () => document.querySelector('[data-desk]')
    await onRoute(
      'patrol',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const was = desk()
        for (const [hash, wide] of [
          ['#/' + route, true],
          ['#/patrol', false],
        ] as const) {
          location.hash = hash
          await waitFor(() => expect(!!document.querySelector('[data-spine]')).toBe(wide))
          expect(desk()).toBe(was)
        }
        location.hash = '#/' + route
        await waitFor(() => expect(document.querySelector('[data-spine]')).toBeTruthy())
        fireEvent.keyDown(document.body, { key: 'Escape', code: 'Escape', shiftKey: true })
        await waitFor(() => expect(location.hash).toBe('#/patrol'))
        await act(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))))
        expect(document.querySelector('[data-framed]')?.getAttribute('data-page-block')).toBe('list')
        return was
      },
      pages,
      undefined,
      b,
    )
    await onRoute(
      route,
      async () => {
        await screen.findByRole('main')
        await waitFor(() => expect(document.querySelector('main')?.textContent).toMatch(text))
        return !desk()
      },
      pages,
      { search: '', width: 500 },
      b,
    )
  })

  it.each([
    ['bus/deliveries', 'deliveries'],
    ['bus/subscriptions', 'subscriptions'],
    ['events/events', 'events'],
    ['events/calls/status=failed', 'calls'],
  ])('picks a row of the same desk at #/patrol/feature/%s, a page of its own in Lookout', async (page, row) => {
    onTestFinished(() => localStorage.clear())
    const desk = () => document.querySelector('[data-desk]')
    const route = 'patrol/feature/' + page
    await onRoute(
      'patrol',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const was = desk()
        location.hash = '#/' + route
        await waitFor(() =>
          expect(document.querySelector(`[data-desk-row="link:${row}"][aria-current]`)).not.toBeNull(),
        )
        expect(location.hash).toBe('#/' + route)
        expect(desk()).toBe(was)
        return was
      },
      pages,
    )
    await onRoute(
      route,
      async () => {
        await waitFor(() => expect(document.querySelector('main')?.textContent).toMatch(new RegExp(row, 'i')))
        return !desk()
      },
      pages,
      { search: '', width: 500 },
    )
  })

  it('keeps the desk mounted and on its first tab when a Board address is followed from it', () => {
    const desk = () => document.querySelector('[data-desk]')
    const view = (name: string) =>
      within(screen.getByRole('group', { name: 'Views' }))
        .getByText(name)
        .closest('button')
    return onRoute(
      'reviews',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const was = desk()
        fireEvent.click(view('closed') ?? document.body)
        expect(view('closed')?.getAttribute('aria-pressed')).toBe('true')
        location.hash = '#/reviews/board'
        await waitFor(() => expect(view('open')?.getAttribute('aria-pressed')).toBe('true'))
        expect(location.hash).toMatch(/^#\/reviews(#|$)/)
        return desk() === was
      },
      pages,
    )
  })

  // A record with no desk list, so its page stays a sub-page.
  const RECORD = 'patrol/record/area_run/1'
  const recordDrawn = () => waitFor(() => expect(document.querySelector('main')?.textContent).toMatch(/Fields/))

  it('walks the blocks of a sub-page and names a way to each of its actions', () => {
    onTestFinished(stubLayout())
    return onRoute(
      RECORD,
      async () => {
        await recordDrawn()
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
      pages,
      undefined,
      testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task] }] }),
    )
  })

  it.each([
    ['critters', ['critters', 'critters/steward', 'critters/steward/pins']],
    ['settings', ['settings', 'settings/claude']],
    ['plans', ['plans', 'plans/guard/pond']],
  ])('leads by Enter from the %s row through the columns under the same hero and by Esc back to it', (of, deeper) =>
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
        fireEvent.click(document.querySelector(`[data-desk-row="section:${of}"]`) ?? document.body)
        const path = ['#/patrol', ...deeper.map(x => '#/patrol/' + x)]
        for (const hash of path.slice(1)) {
          enter()
          await at(hash)
          await waitFor(() => expect(document.querySelector('[data-column-row]')).toBeTruthy())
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
        return document.querySelector(`[data-desk-row="section:${of}"][aria-current]`)
      },
      [...pages, columns, () => import('../pages/plans-columns'), () => import('../pages/settings-columns')],
    ),
  )

  it('opens the anchor of a key of the old Config on its row, in Bridge and in Lookout', async () => {
    const load = [...pages, () => import('../pages/patrol/settings'), () => import('../pages/settings-columns')]
    for (const at of [undefined, { search: '', width: 500 }])
      await onRoute(
        'patrol/feature/app/config#config-kube-timeout',
        async () => {
          await waitFor(() => expect(document.getElementById('config-kube-timeout')?.textContent).toContain('30s'))
          return location.hash.endsWith('#config-kube-timeout') && !location.hash.includes('app/config')
        },
        load,
        at,
      )
  })

  it('opens the page address of settings on its row of the desk, a page of its own in Lookout', async () => {
    const page = 'settings'
    const route = 'patrol/feature/app/' + page
    const load = [...pages, () => import('../pages/patrol/settings'), () => import('../pages/settings-columns')]
    const row = (key: string) => document.querySelector(`[data-desk-row="section:${key}"][aria-current]`)
    await onRoute(
      route,
      async () => {
        await waitFor(() => expect(row(page)).not.toBeNull())
        expect(location.hash).toBe('#/patrol')
        fireEvent.click(document.querySelector('[data-desk-row="section:critters"]') ?? document.body)
        await waitFor(() => expect(row('critters')).not.toBeNull())
        location.hash = '#/' + route
        await waitFor(() => expect(row(page)).not.toBeNull())
        return location.hash === '#/patrol'
      },
      load,
    )
    await onRoute(
      route,
      async () => {
        await screen.findByRole('heading', { name: 'Settings' })
        return !document.querySelector('[data-desk], [data-column]')
      },
      load,
      { search: '', width: 500 },
    )
  })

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
      RECORD,
      async () => {
        await recordDrawn()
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
      RECORD + anchor,
      async () => {
        await recordDrawn()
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

  it.each(['patrol', 'issues', 'tasks', 'reviews', RECORD])(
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

  it('covers an older page on a paired phone with the update screen, not the bar', async () => {
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-token', 'tail-tok'],
    ].map(([name, content]) =>
      document.head.appendChild(Object.assign(document.createElement('meta'), { name, content })),
    )
    try {
      await onRoute(
        'tasks',
        async () => {
          await screen.findByRole('button', { name: 'Update' })
          expect(screen.queryByText(/The page is older/)).toBeNull()
          return document.getElementById(COLUMN_ID)?.hasAttribute('inert')
        },
        pages,
        undefined,
        { ...testBoard(), ui: 'new' },
        { OWN_UI: 'old' },
      )
    } finally {
      for (const m of metas) m.remove()
    }
  })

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
        location.hash = '#/' + RECORD
        await recordDrawn()
        await waitFor(() => expect(row()).toBeNull())
        return true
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
        await screen.findByRole('group', { name: 'Views' })
        expect(row()).toBeTruthy()
        expect(screen.queryByRole('button', { name: /^(Fold|Unfold) the hero$/ })).toBeNull()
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
        fireEvent.click(screen.getByRole('button', { name: 'Fold the hero' }))
        key('z')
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
      RECORD,
      async () => {
        await recordDrawn()
        const [header] = screen.getAllByRole('banner')
        const main = screen.getByRole('main')
        return !main.contains(header) && header.compareDocumentPosition(main) === Node.DOCUMENT_POSITION_FOLLOWING
      },
      pages,
    )
  })
})

describe('width sets the layout', () => {
  const areas = () => import('../pages/areas/page')
  const pageBox = () => document.querySelector('main > div > div')

  it('draws Bridge with its header and no switch in a 1280 window outside cmux', () =>
    onRoute(
      'issues',
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const [header] = screen.getAllByRole('banner')
        expect(within(header).getByRole('link', { name: /^Issues/ })).toBeTruthy()
        expect(within(header).queryByRole('button', { name: /^Switch to/ })).toBeNull()
        fireEvent.click(within(screen.getByRole('contentinfo')).getByRole('button', { name: /commands/ }))
        return !!(await screen.findByRole('dialog', { name: 'Command palette' })) && !!pageBox()?.matches('.max-w-page')
      },
      [steward, issueDesk],
      { search: '', width: 1280 },
    ))

  it.each([
    ['issues', 'New issue', 'new issue', [steward, issueDesk]],
    ['tasks', 'New chat', 'New chat', [taskDesk, launcher]],
  ])('opens the form dialog in Bridge from the hero’s menu and the desk’s button on %s', (route, name, button, lazy) =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const hero = within(document.querySelector<HTMLElement>('[data-hero]') ?? document.body)
        const more = hero.getByRole('button', { name: 'More' })
        fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
        fireEvent.click(await screen.findByRole('menuitem', { name: new RegExp(name) }))
        // The hero's open form is persisted, so each dialog is closed for the next test.
        const closed = async () => {
          const dialog = await screen.findByRole('dialog', { name })
          // Radix gives the focus back on a timer of its own.
          await act(() => new Promise(done => setTimeout(done)))
          expect(document.activeElement).toBe(within(dialog).getByRole('textbox'))
          fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
          await waitFor(() => expect(screen.queryByRole('dialog', { name })).toBeNull())
        }
        await closed()
        expect(document.activeElement).toBe(more)
        fireEvent.click(screen.getByTitle(button))
        await closed()
        return true
      },
      lazy,
      { search: '', width: 1280 },
    ),
  )

  it.each([
    ['issues', ['On the issues tab: open or closed', 'On the issues tab: new issue'], [steward, issueDesk]],
    ['patrol', ['On the engine tab: engine or runtime'], [areas, appDesk]],
  ])('lists the keys of the %s desk under ? and names it in one footer', (route, own, lazy) =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        expect(screen.getAllByRole('contentinfo')).toHaveLength(1)
        fireEvent.keyDown(document.body, { key: '?', code: 'Slash', shiftKey: true })
        const desk = (await screen.findByRole('heading', { name: 'Desk' })).closest('section') ?? document.body
        for (const text of own) expect(within(desk).getByText(text)).toBeTruthy()
        expect(within(desk).queryByText('The deputy')).toBeNull()
        return within(desk).queryByText('On the jira tab: group tasks by epic') === null
      },
      lazy,
      { search: '', width: 1280 },
    ),
  )

  it.each([
    ['patrol/feature/bus/deliveries', false],
    ['patrol/record/delivery/5', true],
  ])('draws on %s in Lookout the walk bar of a waiting message: %s', (route, drawn) =>
    onRoute(
      route,
      async () => {
        await waitFor(() => expect(document.querySelector('#patrol-deliveries, [data-walk-bar]')).toBeTruthy())
        return !!document.querySelector('[data-walk-bar]') === drawn
      },
      [areas, () => import('../features/bus')],
      { search: '', width: 500 },
      testBoard({
        areas: [testArea('guard')],
        moves: [{ id: 5, at: 1, kind: 'message', sender: 'guard', text: 'done' }],
      }),
    ),
  )

  // Issue #8 is held with the steward's question, #7 asks; reviews 7 and 8 wait for a pick.
  const waiting = () => {
    const b = askingBoard()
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
    ['issues', ['#7', '#8'], [steward, issueDesk]],
    ['reviews', ['!8'], [() => import('../features/reviews'), reviewDesk]],
  ])('keeps the waiting items of %s in the desk, not the Bridge hero', (route, refs, lazy) =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        await waitFor(() => {
          expect(document.querySelector('[data-hero] header')).toBeTruthy()
          const rows = [...document.querySelectorAll('[data-desk-row]')].map(r => r.textContent)
          for (const ref of refs) expect(rows.some(t => t.includes(ref))).toBe(true)
        })
        return !document.querySelector('[data-hero] button[data-ask]')
      },
      lazy,
      { search: '', width: 1280 },
      waiting(),
    ),
  )

  const press = (code: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key: code, code })
  const field = () => screen.queryByRole('heading', { name: 'Banter' })

  it.each(['tasks', ''])('keeps the desk mounted as b opens Banter and Esc closes it, from #/%s', route =>
    onRoute(
      route,
      async () => {
        await screen.findByRole('group', { name: 'Views' })
        const desk = document.querySelector('[data-desk]')
        const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
        const was = picked()
        press('KeyB')
        await waitFor(() => expect(field()).toBeTruthy())
        expect(location.hash).toBe('#/tasks/banter')
        press('Escape')
        await waitFor(() => expect(field()).toBeNull())
        expect(location.hash).toBe('#/tasks')
        expect(picked()).toBe(was)
        return document.querySelector('[data-desk]') === desk
      },
      [steward, areas, appDesk, issueDesk, blockLayer, taskDesk],
      { search: '', width: 1280 },
    ),
  )

  it('walks from the Banter column to a row of its desk', () =>
    onRoute(
      'issues/banter',
      async () => {
        await waitFor(() => expect(field()).toBeTruthy())
        press('KeyY')
        expect((await screen.findByRole('menu')).textContent).toContain('Land it?')
        await waitFor(() => expect(field()).toBeNull())
        return location.hash === '#/issues'
      },
      [steward, issueDesk, blockLayer],
      { search: '', width: 1280 },
      askingBoard(),
    ))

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
      askingBoard(),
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
        expect(land.hasAttribute('data-armed')).toBe(false)
        fireEvent.click(land, { detail: 0 })
        const answers = () => posted().filter(p => p.includes('ask'))
        await waitFor(() => expect(answers()).toHaveLength(sent))
        expect(land.hasAttribute('data-armed')).toBe(!sent)
        if (!sent) fireEvent.click(land, { detail: 0 })
        await waitFor(() => expect(answers()).toHaveLength(1))
        return true
      },
      [steward, blockLayer, issueColumns],
      { search: '', width },
      askingBoard(),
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
