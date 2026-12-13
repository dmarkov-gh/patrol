import { beforeAll, beforeEach, vi } from 'vitest'

import { HERO_PAGES, preloadKit, SPLIT_PAGES } from '../../features/page'

import type { SpotSet } from '../../scene/spot-kinds'

export const items = (c: HTMLElement) => [...c.querySelectorAll<HTMLElement>('[data-kit-item]')]
export const names = (c: HTMLElement) => items(c).map(e => e.dataset.kitItem)

export const at = (search: string, hash = '') => history.replaceState(null, '', '/' + search + hash)

export const ROWS = { section: 'components', slug: 'rows' }
export const CONTROLS = { section: 'components', slug: 'controls-actions' }
export const CONTROLS_HINTS = { section: 'components', slug: 'controls-hints' }
export const BLOCKS = { section: 'components', slug: 'blocks-containers' }
export const SPLIT_IDS = SPLIT_PAGES.flatMap(s => s.pages.map(p => p.id))
export const MOTION = { section: 'foundations', slug: 'motion' }
export const COLOURS = { section: 'foundations', slug: 'colours' }
export const hero = (slug: string) => ({ section: 'components', slug: 'hero-' + slug })

export const spotSets: SpotSet[] = ['patrol', 'leader', 'item']

// The leaders, task, Patrol and team pages run dry in the pages/kit shards, in every fixture.
export const DRY_DEMOS = [
  ...SPLIT_IDS.filter(id => id.startsWith('controls-') || id.startsWith('blocks-')).map(slug => ({
    section: 'components',
    slug,
  })),
  { section: 'components', slug: 'marks' },
  ROWS,
  ...HERO_PAGES.map(([slug]) => hero(slug)),
]

export function shard<T>(cases: readonly T[], i: number, n: number): T[] {
  return cases.filter((_, k) => k % n === i)
}

// The demo's buttons and links, with one unpicked `[data-tile]` for all tiles: each pick re-renders the Cast table.
export function dryTargets(demo: Element): Element[] {
  const tile = demo.querySelector('button[data-tile][aria-pressed="false"]')
  return [...demo.querySelectorAll('button, a[href]')].filter(x => !x.matches('button[data-tile]') || x === tile)
}

export function registerKitPageHooks() {
  beforeAll(() => preloadKit())
  beforeEach(() => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    localStorage.clear()
    at('')
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: () => Promise.resolve() },
      configurable: true,
    })
  })
}
