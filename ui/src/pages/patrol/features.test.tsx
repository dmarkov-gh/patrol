import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { FeaturePicks } from './feature-map'
import { FeaturesBody, FeaturesView, featureTree, useFeaturesMode } from './features'

import type { CheckRow, FeatureRow } from '../../api/web'
import type { Board, Job } from '../../lib/types'

const NOW = 1_700_000_000
const feature = (f: Partial<FeatureRow> & { name: string }): FeatureRow => ({ live: true, ready: true, ...f })
const check = (c: Partial<CheckRow> & { name: string }): CheckRow => ({ type: 'tcp', state: 'up', ...c })
const job = (j: Partial<Job> & { name: string }): Job => ({
  label: j.name,
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '5m',
  ...j,
})

const FEATURES: FeatureRow[] = [
  feature({ name: 'store', since: NOW - 86400, team: ['keeper', 'guard'] }),
  feature({ name: 'os', needs: ['store'], live_checks: ['unlocked'], since: NOW - 7200 }),
  feature({
    name: 'tasks',
    ready: false,
    holder: 'work-net',
    needs: ['store', 'os'],
    jobs: ['mrs', 'sessions', ...Array.from({ length: 8 }, (_, i) => 'j' + i)],
    live_checks: ['internet', 'work-net', 'ghost'],
    ready_checks: ['internet'],
    since: NOW - 300,
    lead: 'foreman',
    team: ['architect', 'coder', 'checker', 'reviewer', 'tester'],
  }),
  feature({ name: 'reviews', live: false, ready: false, holder: 'internet', needs: ['store'], since: NOW - 60 }),
]
const CHECKS: CheckRow[] = [
  check({ name: 'internet', target: 'api.example:443', since: NOW - 7200 }),
  check({ name: 'work-net', target: 'git.example:443', state: 'down', since: NOW - 300 }),
  check({ name: 'unlocked', type: 'cmd', target: 'scripts/unlocked', since: NOW - 60 }),
]

const board = (over: Partial<Board> = {}) => testBoard({ features: FEATURES, checks: CHECKS, ...over })

beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('featureTree', () => {
  it('puts children under their first need and a feature with an absent need at the root', () => {
    const tree = featureTree([
      feature({ name: 'kind', needs: ['docker'] }),
      feature({ name: 'docker' }),
      feature({ name: 'tasks', needs: ['store', 'os'] }),
      feature({ name: 'store' }),
      feature({ name: 'os', needs: ['store'] }),
      feature({ name: 'lost', needs: ['gone'] }),
    ])
    expect(tree.map(t => [t.f.name, t.depth])).toEqual([
      ['docker', 0],
      ['kind', 1],
      ['store', 0],
      ['tasks', 1],
      ['os', 1],
      ['lost', 0],
    ])
  })

  it('lists a cycle once instead of looping', () => {
    const tree = featureTree([feature({ name: 'a', needs: ['b'] }), feature({ name: 'b', needs: ['a'] })])
    expect(tree.map(t => t.f.name).sort()).toEqual(['a', 'b'])
  })
})

const cardsOf = (c: HTMLElement) => [...c.querySelectorAll<HTMLAnchorElement>('a[href^="#/patrol/feature/"]')]

describe('FeaturesBody cards', () => {
  it('puts the features that are off first, each linking its own page', () => {
    const { container } = render(<FeaturesBody b={board()} />)
    expect(cardsOf(container).map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/tasks',
      '#/patrol/feature/reviews',
      '#/patrol/feature/store',
      '#/patrol/feature/os',
    ])
  })

  it('carries what as the card title', () => {
    const features = [feature({ name: 'store', what: 'The database and the disk' }), feature({ name: 'os' })]
    const { container } = render(<FeaturesBody b={board({ features })} />)
    expect(cardsOf(container).map(a => a.getAttribute('title'))).toEqual(['The database and the disk', null])
  })

  it('shows the word with its age and the check holding the feature', () => {
    const { container } = render(<FeaturesBody b={board()} />)
    const [tasks, reviews, store] = cardsOf(container)
    expect(tasks.textContent).toContain('not ready · 5m')
    expect(tasks.textContent).toContain('work-net down')
    expect(reviews.textContent).toContain('not live · 1m')
    expect(store.textContent).toContain('live · 1d')
  })

  it('says locked in the word and the live mark of a locked os card', () => {
    const features = [feature({ name: 'os', live: false, ready: false, holder: 'unlocked' })]
    const checks = [check({ name: 'unlocked', type: 'cmd', state: 'down', output: 'locked' })]
    const { container } = render(<FeaturesBody b={board({ features, checks })} />)
    const [os] = cardsOf(container)
    expect(screen.getByTitle('locked: its jobs stop').textContent).toBe('locked')
    expect(os.textContent).not.toContain('not live')
  })

  it('marks live, ready and power, and dots each check and job', () => {
    const b = board({
      jobs: [job({ name: 'mrs', feature: 'tasks' }), job({ name: 'sessions', feature: 'tasks', state: 'error' })],
      power: { units: [{ name: 'tasks', on: true, managed: false }] },
    })
    const { container } = render(<FeaturesBody b={b} />)
    const tasks = cardsOf(container)[0]
    expect(tasks.textContent).toContain('live')
    expect(tasks.textContent).toContain('not ready')
    expect(tasks.textContent).toContain('by hand')
    const pips = (label: string) =>
      [...tasks.querySelectorAll('span')].find(
        s => s.firstChild?.nodeType === Node.TEXT_NODE && s.firstChild.textContent === label,
      )
    expect(pips('checks')?.querySelectorAll('.rounded-full')).toHaveLength(2)
    expect(pips('jobs')?.querySelectorAll('.rounded-full.t-fail')).toHaveLength(1)
    expect(pips('jobs')?.querySelectorAll('.rounded-full')).toHaveLength(2)
  })

  it('caps the pips of a row and counts the rest, a failing one kept', () => {
    const jobs = Array.from({ length: 8 }, (_, i) =>
      job({ name: 'j' + i, feature: 'tasks', state: i === 6 ? 'error' : 'ok' }),
    )
    const { container } = render(<FeaturesBody b={board({ jobs })} />)
    const tasks = cardsOf(container)[0]
    const row = [...tasks.querySelectorAll('span')].find(
      s => s.firstChild?.nodeType === Node.TEXT_NODE && s.firstChild.textContent === 'jobs',
    )
    expect(row?.querySelectorAll('.rounded-full')).toHaveLength(5)
    expect(row?.querySelectorAll('.rounded-full.t-fail')).toHaveLength(1)
    expect(row?.textContent).toContain('+3')
  })

  it('lets the bottom row wrap inside the card', () => {
    const { container } = render(<FeaturesBody b={board()} />)
    const tasks = cardsOf(container)[0]
    const checks = [...tasks.querySelectorAll('span')].find(
      s => s.firstChild?.nodeType === Node.TEXT_NODE && s.firstChild.textContent === 'checks',
    )
    const row = checks?.parentElement
    expect(row?.className).toContain('flex-wrap')
    expect(row?.querySelector('span.-space-x-1\\.5')).not.toBeNull()
  })

  it('draws the lead and three faces of the team, then how many more', () => {
    const { container } = render(<FeaturesBody b={board()} />)
    const [tasks, reviews, store] = cardsOf(container)
    const faces = tasks.querySelectorAll('span.-space-x-1\\.5')
    expect([...faces].map(f => f.children.length)).toEqual([1, 3])
    expect(tasks.textContent).toContain('+2')
    expect(store.textContent).not.toContain('+')
    expect(reviews.textContent).not.toContain('+')
  })
})

const MAIN = [
  feature({ name: 'app', since: NOW - 86400 }),
  feature({ name: 'page', needs: ['app'], since: NOW - 86400 }),
]
// page is listed after the rest on purpose.
const MAIN_LISTED = [MAIN[0], FEATURES[0], FEATURES[2], FEATURES[1], FEATURES[3], MAIN[1]]
const withMain = () => board({ features: MAIN_LISTED })

describe('FeaturePicks', () => {
  it('caps the picks at 4, narrows them by name and counts the rest', () => {
    const { container } = render(<FeaturePicks b={withMain()} />)
    const picks = () => cardsOf(container).map(a => a.getAttribute('href')?.replace('#/patrol/feature/', ''))
    const seeAll = () => screen.getByRole('link', { name: /^See all/ })
    const find = (q: string) =>
      fireEvent.change(screen.getByRole('textbox', { name: 'Search features' }), { target: { value: q } })
    expect(picks()).toEqual(['app', 'page', 'tasks', 'reviews'])
    expect(cardsOf(container)[2].textContent).toBe('tasksnot ready')
    expect(cardsOf(container)[2].classList.contains('t-fail')).toBe(true)
    expect(seeAll().textContent).toBe('See all +2 →')
    expect(seeAll().getAttribute('href')).toBe('#/patrol/engine')
    find('not ready')
    expect(picks()).toEqual([])
    find('foreman')
    expect(picks()).toEqual([])
    find('stor')
    expect(picks()).toEqual(['store'])
    expect(seeAll().textContent).toBe('See all →')
    find('zzz')
    expect(picks()).toEqual([])
    expect(container.textContent).toContain('Nothing matches.')
  })
})

describe('FeaturesBody main features', () => {
  it('puts app and page first, then the off features, then the rest', () => {
    const { container } = render(<FeaturesBody b={withMain()} />)
    expect(cardsOf(container).map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/app',
      '#/patrol/feature/page',
      '#/patrol/feature/tasks',
      '#/patrol/feature/reviews',
      '#/patrol/feature/store',
      '#/patrol/feature/os',
    ])
  })

  it('marks app and page as the main ones without widening them', () => {
    const { container } = render(<FeaturesBody b={withMain()} />)
    const cards = cardsOf(container)
    expect(cards.filter(a => a.hasAttribute('data-main')).map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/app',
      '#/patrol/feature/page',
    ])
    expect(cards.some(a => a.className.includes('col-span'))).toBe(false)
  })

  it('fits the grid to the width', () => {
    const { container } = render(<FeaturesBody b={withMain()} />)
    const grid = cardsOf(container)[0].parentElement
    expect(grid?.className).toContain('auto-fill')
    expect(grid?.className).not.toContain('grid-cols-2')
  })

  it('draws the name only on a node, off or ready', () => {
    const { container } = render(<FeaturesBody b={withMain()} mode="scheme" icons={false} />)
    const node = (name: string) => container.querySelector<HTMLElement>(`[data-node="${name}"]`)
    expect(node('reviews')?.textContent).toBe('reviews')
    expect(node('store')?.textContent).toBe('store')
  })

  it('draws only the icon in a panel, the name kept in aria-label', () => {
    const { container } = render(<FeaturesBody b={withMain()} mode="scheme" />)
    const node = container.querySelector<HTMLElement>('[data-node="reviews"]')
    expect(node?.textContent).toBe('')
    expect(node?.getAttribute('aria-label')).toBe('reviews')
    expect(node?.querySelector('svg')).not.toBeNull()
    expect(node?.querySelector('[data-dot]')).not.toBeNull()
  })

  it('draws one corner mark on every chip, a state dot toned by its feature but for a root failure', () => {
    const { container } = render(<FeaturesBody b={withMain()} mode="scheme" />)
    const dot = (name: string) => container.querySelector(`[data-node="${name}"] [data-dot]`)
    expect(container.querySelectorAll('[data-node]')).toHaveLength(
      container.querySelectorAll('[data-dot], [data-root-mark]').length,
    )
    expect(dot('store')?.parentElement?.className).toMatch(/\bt-/)
    expect(dot('reviews')?.className).toContain('bg-[var(--t)]')
    expect(dot('tasks')).toBeNull()
  })

  it('marks the app and page nodes', () => {
    const features = [...MAIN_LISTED, feature({ name: 'docker', needs: ['app'] })]
    const { container } = render(<FeaturesBody b={board({ features })} mode="scheme" />)
    const nodes = [...container.querySelectorAll<HTMLElement>('[data-node]')]
    expect(nodes.filter(n => n.hasAttribute('data-main')).map(n => n.dataset.node)).toEqual(['app', 'page'])
  })
})

describe('FeaturesBody class marks', () => {
  const MARKED = [
    feature({ name: 'app' }),
    feature({ name: 'kernel', class: 'core', needs: ['app'] }),
    feature({ name: 'dotfiles', class: 'custom', needs: ['app'] }),
    feature({ name: 'offcustom', class: 'custom', ready: false, holder: 'internet', needs: ['app'] }),
    feature({ name: 'gitlab', class: 'provider', role: 'vcs host', needs: ['app'] }),
    feature({ name: 'plain', needs: ['app'] }),
  ]
  const scheme = () => {
    const { container } = render(<FeaturesBody b={board({ features: MARKED })} mode="scheme" icons={false} />)
    const node = (name: string) => container.querySelector<HTMLElement>(`[data-node="${name}"]`)
    return { container, node }
  }

  it('marks core, provider and custom nodes by data-class, app keeping data-main', () => {
    const { node } = scheme()
    expect(node('kernel')?.dataset.class).toBe('core')
    expect(node('gitlab')?.dataset.class).toBe('provider')
    expect(node('dotfiles')?.dataset.class).toBe('custom')
    expect(node('plain')?.hasAttribute('data-class')).toBe(false)
    expect(node('app')?.hasAttribute('data-main')).toBe(true)
    const box = (name: string) => node(name)?.firstElementChild?.className ?? ''
    expect(box('app')).toContain('text-gold')
    expect(box('kernel')).toContain('text-fg')
    expect(box('plain')).toContain('text-mute')
    for (const name of ['app', 'kernel', 'dotfiles', 'plain']) expect(box(name)).not.toMatch(/\bring-(1|2|gold)/)
  })

  it('marks a custom feature node by data-class and an italic name, no node has legs', () => {
    const { container, node } = scheme()
    for (const name of ['dotfiles', 'offcustom']) {
      const label = node(name)?.querySelector('.truncate')
      expect(label?.className).toContain('italic')
      expect(label?.className).not.toContain('decoration-dotted')
      expect(node(name)?.dataset.class).toBe('custom')
    }
    expect(container.querySelector('[data-legs]')).toBeNull()
    expect(node('dotfiles')?.firstElementChild?.className).not.toContain('border-dashed')
    expect(node('offcustom')?.firstElementChild?.className).toContain('border-[var(--t)]')
    expect(node('plain')?.querySelector('.truncate')?.className).not.toContain('italic')
  })

  it('draws no legend under the scheme', () => {
    const { container } = scheme()
    expect(container.querySelector('[data-legend]')).toBeNull()
  })

  it('marks the cards like the nodes', () => {
    render(<FeaturesBody b={board({ features: MARKED })} mode="cards" />)
    const card = (name: string) => screen.getByRole('link', { name: new RegExp('^' + name) })
    expect(card('kernel').dataset.class).toBe('core')
    expect(card('kernel').className).not.toContain('ring-')
    expect(card('dotfiles').className).not.toContain('border-dashed')
    expect(card('gitlab').textContent).toContain('vcs host')
    expect(card('plain').textContent).not.toContain('vcs host')
  })

  it('gives a custom card an italic name, no legs and no dotted underline', () => {
    const { container } = render(<FeaturesBody b={board({ features: MARKED })} mode="cards" />)
    const card = (name: string) => screen.getByRole('link', { name: new RegExp('^' + name) })
    expect(card('dotfiles').innerHTML).not.toContain('decoration-dotted')
    expect(card('dotfiles').querySelector('.italic')).not.toBeNull()
    expect(card('plain').querySelector('.italic')).toBeNull()
    expect(container.querySelector('[data-legs]')).toBeNull()
  })
})

describe('FeaturesBody scheme', () => {
  it('draws a node per feature, each linking its page', () => {
    const { container } = render(<FeaturesBody b={board()} mode="scheme" />)
    const nodes = [...container.querySelectorAll<HTMLAnchorElement>('[data-node]')]
    expect(nodes.map(n => n.dataset.node).sort()).toEqual(['os', 'reviews', 'store', 'tasks'])
    expect(nodes.find(n => n.dataset.node === 'tasks')?.getAttribute('href')).toBe('#/patrol/feature/tasks')
  })

  it.each([
    ['Lookout', 430, undefined],
    ['Bridge', 1280, undefined],
    ['icons', 1280, true],
    ['named', 430, false],
  ])('draws no links at rest: %s view', (_view, width, icons) => {
    Reflect.set(globalThis, 'innerWidth', width)
    const { container } = render(<FeaturesBody b={board()} mode="scheme" icons={icons} />)
    expect(container.querySelectorAll('svg.pointer-events-none :is(path, circle)')).toHaveLength(0)
  })

  const renderScheme = (features: FeatureRow[]) => {
    const { container } = render(<FeaturesBody b={board({ features })} mode="scheme" />)
    const node = (name: string) => {
      const el = container.querySelector<HTMLElement>(`[data-node="${name}"]`)
      if (!el) throw new Error('no node ' + name)
      return el
    }
    const paths = () => [...container.querySelectorAll('svg.pointer-events-none path[data-link]')]
    const drawn = () =>
      Object.fromEntries(
        paths().map(p => [
          p.getAttribute('data-link'),
          [p.getAttribute('data-chain'), p.getAttribute('class'), p.getAttribute('stroke-dasharray')],
        ]),
      )
    return { node, paths, drawn }
  }

  describe('hover and focus', () => {
    const CHAINS = [
      feature({ name: 'os' }),
      feature({ name: 'net', needs: ['os'], ready: false, holder: 'os' }),
      feature({ name: 'power', ready: false, asleep: true }),
      feature({ name: 'tasks', needs: ['net', 'power'], ready: false, holder: 'net' }),
      feature({ name: 'ships', needs: ['tasks'], ready: false, holder: 'tasks' }),
      feature({ name: 'other', needs: ['os'] }),
    ]
    const WANT = {
      'os>net': ['up', 'fill-none t-done stroke-[var(--t)]', null],
      'net>tasks': ['up', 'fill-none t-fail stroke-[var(--t)]', null],
      'power>tasks': ['up', 'fill-none t-idle stroke-[var(--t)]', '1 3'],
      'tasks>ships': ['down', 'fill-none stroke-accent', null],
    }

    it.each([
      ['hover', fireEvent.mouseEnter, fireEvent.mouseLeave],
      ['focus', fireEvent.focus, fireEvent.blur],
    ])('draws both chains in their colours on %s and dims the rest', (_how, on, off) => {
      const { node, paths, drawn } = renderScheme(CHAINS)
      on(node('tasks'))
      expect(node('tasks').hasAttribute('data-lit')).toBe(true)
      expect(drawn()).toEqual(WANT)
      expect(paths().at(0)?.getAttribute('data-chain')).toBe('down')
      expect(paths().at(-1)?.getAttribute('data-link')).toBe('net>tasks')
      for (const name of ['os', 'net', 'power', 'ships']) expect(node(name).className).not.toContain('opacity-40')
      expect(node('other').className).toContain('opacity-40')
      off(node('tasks'))
      expect(node('tasks').hasAttribute('data-lit')).toBe(false)
      expect(paths()).toHaveLength(0)
      expect(node('other').className).not.toContain('opacity-40')
    })

    it('lights the frame of a hovered or focused parent or sub-feature', () => {
      const features = [
        feature({ name: 'claude' }),
        feature({ name: 'claude/a' }),
        feature({ name: 'claude/b' }),
        feature({ name: 'other' }),
      ]
      const { node } = renderScheme(features)
      const frame = () => document.querySelector('[data-frame="claude"]')
      expect(frame()).not.toBeNull()
      expect(frame()?.hasAttribute('data-lit')).toBe(false)
      for (const [name, on, off] of [
        ['claude', fireEvent.mouseEnter, fireEvent.mouseLeave],
        ['claude/b', fireEvent.mouseEnter, fireEvent.mouseLeave],
        ['claude/a', fireEvent.focus, fireEvent.blur],
      ] as const) {
        on(node(name))
        expect(frame()?.hasAttribute('data-lit')).toBe(true)
        off(node(name))
        expect(frame()?.hasAttribute('data-lit')).toBe(false)
      }
      fireEvent.mouseEnter(node('other'))
      expect(frame()?.hasAttribute('data-lit')).toBe(false)
    })

    it('frames each pair of the parent field, the page frame inside the app frame', () => {
      const features = [
        feature({ name: 'app' }),
        feature({ name: 'page', parent: 'app' }),
        feature({ name: 'pins', parent: 'page' }),
        feature({ name: 'work-net' }),
        feature({ name: 'jira', parent: 'work-net' }),
      ]
      renderScheme(features)
      for (const p of ['app', 'page', 'work-net']) expect(document.querySelector(`[data-frame="${p}"]`)).not.toBeNull()
    })

    it('animates the lit node only under motion-safe', () => {
      const { node } = renderScheme(FEATURES)
      fireEvent.mouseEnter(node('store'))
      const body = node('store').querySelector('span')?.className ?? ''
      expect(body).toContain('motion-safe:animate-[chip-pulse')
      expect(body).toContain('shadow-[0_0_12px_var(--accent)]')
      expect(body).not.toContain('ring-accent')
      expect(body.replace(/motion-safe:animate-\S+/, '')).not.toContain('animate-')
    })
  })

  it('marks root and cascaded failures, ready and asleep nodes unchanged', () => {
    const features = [
      feature({ name: 'down', live: false, ready: false, holder: 'work-net', live_checks: ['work-net'] }),
      feature({ name: 'held', ready: false, holder: 'unlocked', ready_checks: ['unlocked'] }),
      feature({ name: 'cascade', needs: ['down'], ready: false, holder: 'down', live_checks: ['internet'] }),
      feature({ name: 'asleep', ready: false, asleep: true }),
      feature({ name: 'fine', live_checks: ['internet'] }),
    ]
    const { node } = renderScheme(features)
    const box = (name: string) => node(name).firstElementChild?.className ?? ''
    const icon = (name: string) => node(name).querySelector('svg')?.getAttribute('class') ?? ''
    for (const name of ['down', 'held']) {
      expect(node(name).dataset.failure).toBe('root')
      expect(box(name)).toContain('t-fail')
      expect(box(name)).toContain('border-[var(--t)]')
      expect(box(name)).not.toContain('border-dashed')
      expect(node(name).querySelector('[data-root-mark]')?.textContent).toBe('!')
      expect(node(name).querySelector('[data-dot]')).toBeNull()
      expect(icon(name)).not.toContain('opacity-45')
    }
    expect(node('cascade').dataset.failure).toBe('cascade')
    expect(box('cascade')).toContain('t-fail')
    expect(box('cascade')).toContain('border-dashed')
    expect(icon('cascade')).toContain('opacity-45')
    expect(node('cascade').querySelector('[data-dot]')).not.toBeNull()
    expect(node('cascade').querySelector('[data-root-mark]')).toBeNull()
    for (const name of ['asleep', 'fine']) {
      expect(node(name).hasAttribute('data-failure')).toBe(false)
      expect(box(name)).not.toContain('border-dashed')
      expect(icon(name)).not.toContain('opacity-45')
      expect(node(name).querySelector('[data-root-mark]')).toBeNull()
    }
    expect(box('asleep')).toContain('t-idle')
    expect(node('asleep').querySelector('[data-asleep]')).not.toBeNull()
    expect(box('fine')).toContain('border-line')
  })

  describe('feature data on the scheme', () => {
    const features = [
      feature({ name: 'os' }),
      feature({ name: 'net', needs: ['os'] }),
      feature({ name: 'git', needs: ['os', 'net'], need_roles: { os: 'vcs' }, needs_added: ['os'] }),
      feature({ name: 'held', ready: false, holder: 'unlocked', hand: true, now: ['sync'] }),
      feature({ name: 'down', live: false, ready: false, holder: 'work-net' }),
      feature({ name: 'fine', hand: true }),
    ]
    const scheme = () => {
      const { container } = render(<FeaturesBody b={board({ features })} mode="scheme" />)
      const node = (name: string) => {
        const el = container.querySelector<HTMLElement>(`[data-node="${name}"]`)
        if (!el) throw new Error('no node ' + name)
        return el
      }
      return { container, node }
    }

    it('marks a role need on its link and draws an added need in its own dash', () => {
      const { container, node } = scheme()
      fireEvent.mouseEnter(node('git'))
      expect(container.querySelector('[data-role-mark="vcs"]')?.textContent).toBe('vcs')
      const added = container.querySelector('path[data-link="os>git"]')
      expect(added?.getAttribute('stroke-dasharray')).toBe('6 3')
      expect(added?.getAttribute('stroke-dasharray')).not.toBe('1 3')
      expect(container.querySelector('path[data-link="net>git"]')?.getAttribute('stroke-dasharray')).toBeNull()
    })

    it('tells held from down by shape', () => {
      const { node } = scheme()
      expect(node('held').querySelector('[data-held]')).not.toBeNull()
      expect(node('held').querySelector('[data-down]')).toBeNull()
      expect(node('down').querySelector('[data-down]')).not.toBeNull()
      expect(node('down').querySelector('[data-held]')).toBeNull()
      expect(node('fine').querySelector('[data-held], [data-down]')).toBeNull()
    })

    it('pulses a running node under motion-safe and no other', () => {
      const { node } = scheme()
      expect(node('held').querySelector('[data-now]')?.getAttribute('class')).toContain('motion-safe:animate-pulse')
      expect(node('fine').querySelector('[data-now]')).toBeNull()
    })

    it('marks the hand only on a feature that is not ready', () => {
      const { node } = scheme()
      expect(node('held').querySelector('[data-hand]')).not.toBeNull()
      expect(node('fine').querySelector('[data-hand]')).toBeNull()
    })
  })

  describe('readout above the board', () => {
    const features = [
      feature({ name: 'store', what: 'The database and the disk', class: 'core', role: 'storage', lead: 'foreman' }),
      feature({ name: 'tasks', ready: false, holder: 'work-net', needs: ['store'], expert: 'steward' }),
    ]
    const setup = () => {
      const { container } = render(<FeaturesBody b={board({ features, checks: CHECKS })} mode="scheme" />)
      const node = (name: string) => {
        const el = container.querySelector<HTMLElement>(`[data-node="${name}"]`)
        if (!el) throw new Error('no node ' + name)
        return el
      }
      const line = () => {
        const el = container.querySelector<HTMLElement>('[data-readout]')
        if (!el) throw new Error('no readout')
        return el
      }
      return { container, node, line }
    }

    it.each([
      ['hover', fireEvent.mouseEnter, fireEvent.mouseLeave],
      ['focus', fireEvent.focus, fireEvent.blur],
    ])('shows the lit chip in the line on %s, with no popup, and the summary after', (_how, on, off) => {
      const { container, node, line } = setup()
      expect(node('store').hasAttribute('title')).toBe(false)
      on(node('store'))
      expect(screen.queryByRole('tooltip')).toBeNull()
      expect(container.querySelector('[data-peek]')).toBeNull()
      expect(line().dataset.readout).toBe('store')
      for (const w of ['store', 'core · storage', 'live', 'The database and the disk', 'lead ·']) {
        expect(line().textContent).toContain(w)
      }
      off(node('store'))
      expect(line().dataset.readout).toBe('summary')
    })

    it('shows the problems summary at rest and says so when all are ready', () => {
      const { line } = setup()
      expect(line().textContent).toContain('1 not ready')
      expect(line().textContent).toContain('tasks')
      cleanup()
      render(
        <FeaturesBody
          b={board({ features: [feature({ name: 'kind', ready: false, asleep: true })], checks: CHECKS })}
          mode="scheme"
        />,
      )
      expect(document.querySelector('[data-readout]')?.textContent).toBe('All features ready')
      cleanup()
      render(<FeaturesBody b={board({ features: [feature({ name: 'a' })], checks: CHECKS })} mode="scheme" />)
      expect(document.querySelector('[data-readout]')?.textContent).toBe('All features ready')
    })
  })

  it('puts a feature one row below the features it needs', () => {
    const { container } = render(<FeaturesBody b={board()} mode="scheme" />)
    const rows: string[][] = []
    container.querySelectorAll<HTMLElement>('[data-node]').forEach(n => {
      const r = Number(n.dataset.row)
      rows[r] = [...(rows[r] ?? []), n.dataset.node ?? '']
    })
    expect(rows.map(r => [...r].sort())).toEqual([['store'], ['os', 'reviews'], ['tasks']])
  })
})

function Expanded({ b }: { b: Board }) {
  const { view, toggle } = useFeaturesMode()
  return (
    <>
      {toggle}
      <FeaturesView b={b} view={view} />
    </>
  )
}

const expanded = (b = board()) => render(<Expanded b={b} />)

const search = () => screen.getByRole('textbox', { name: 'Search features' })

const type = (q: string) => fireEvent.change(search(), { target: { value: q } })

describe('FeaturesView', () => {
  it('starts in cards mode, counting only under a query', () => {
    const { container } = expanded()
    expect(screen.getByRole('button', { name: 'Cards' }).getAttribute('aria-pressed')).toBe('true')
    expect(container.textContent).not.toContain('4/4')
    expect(cardsOf(container)).toHaveLength(4)
  })

  it('narrows the cards by name, what, state word and a lead, and says when nothing matches', () => {
    const features = [feature({ name: 'store', what: 'The database and the disk' }), ...FEATURES.slice(1)]
    const { container } = expanded(board({ features }))
    const hrefs = () => cardsOf(container).map(a => a.getAttribute('href'))
    type('review')
    expect(hrefs()).toEqual(['#/patrol/feature/reviews'])
    expect(container.textContent).toContain('1/4')
    type('DISK')
    expect(hrefs()).toEqual(['#/patrol/feature/store'])
    type('not live')
    expect(hrefs()).toEqual(['#/patrol/feature/reviews'])
    type('foreman')
    expect(hrefs()).toEqual(['#/patrol/feature/tasks'])
    type('zzz')
    expect(hrefs()).toEqual([])
    expect(container.textContent).toContain('Nothing matches.')
    expect(container.textContent).toContain('0/4')
    type('')
    expect(hrefs()).toHaveLength(4)
  })

  it('draws the scheme on the pick and keeps it', () => {
    const { container } = expanded()
    fireEvent.click(screen.getByRole('button', { name: 'Scheme' }))
    expect(localStorage.getItem('patrol:features:mode')).toBe('"scheme"')
    expect(container.querySelectorAll('[data-node]')).toHaveLength(4)
    expect(cardsOf(container).every(a => a.hasAttribute('data-node'))).toBe(true)
    cleanup()
    const again = expanded()
    expect(screen.getByRole('button', { name: 'Scheme' }).getAttribute('aria-pressed')).toBe('true')
    expect(again.container.querySelectorAll('[data-node]')).toHaveLength(4)
  })

  it('dims the scheme nodes a query does not match and keeps all of them drawn', () => {
    const { container } = expanded()
    fireEvent.click(screen.getByRole('button', { name: 'Scheme' }))
    const dimmed = () =>
      [...container.querySelectorAll<HTMLElement>('[data-node].opacity-40')].map(n => n.dataset.node).sort()
    expect(dimmed()).toEqual([])
    type('review')
    expect(container.querySelectorAll('[data-node]')).toHaveLength(4)
    expect(dimmed()).toEqual(['os', 'store', 'tasks'])
    expect(container.textContent).toContain('1/4')
  })
})
