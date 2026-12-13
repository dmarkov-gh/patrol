import { cleanup, fireEvent, render } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, expect, it, vi, type MockInstance } from 'vitest'

import { FIXTURES, GROUPS, Kit, preloadKit } from '../../features/page'
import { testBoard } from '../../fixtures/test-board'
import { director } from '../../live/director'
import { BoardFixture } from '../../lib/store'
import { shard } from './kit-page-test-kit'

export const items = (c: HTMLElement) => [...c.querySelectorAll<HTMLElement>('[data-kit-item]')]
export const item = (c: HTMLElement, name: string) => c.querySelector<HTMLElement>(`[data-kit-item="${name}"]`)

export function kitMocks(): { readonly fetched: MockInstance<typeof fetch> } {
  let fetched: MockInstance<typeof fetch>
  beforeAll(() => preloadKit())
  beforeEach(() => {
    localStorage.clear()
    fetched = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('no network in the kit'))
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: () => Promise.resolve() },
      configurable: true,
    })
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    cleanup()
    director.reset()
    vi.restoreAllMocks()
  })
  return {
    get fetched() {
      return fetched
    },
  }
}

export const slugsOf = (parent: string) => GROUPS.filter(g => g.parent === parent).map(g => g.slug)

// The Patrol blocks pages and the team page.
export const patrolTeamSlugs = () => [...slugsOf('Patrol blocks'), 'team']

export function openKit(slug: string, query: string) {
  history.replaceState(null, '', '/?' + query + '#/ui-kit/components/' + slug)

  return render(<Kit section="components" slug={slug} />).container
}

// The items of one of `count` slices of the pages of `slugs` in every fixture: each is drawn alone with a dry demo, and
// clicking its dry controls fetches nothing and keeps the hash.
export function dryKitRows(
  mocks: { readonly fetched: MockInstance<typeof fetch> },
  slugs: string[],
  index: number,
  count: number,
) {
  const pages = slugs.flatMap(slug => FIXTURES.map(f => [slug, f]))
  const cases = shard(pages, index, count).flatMap(([slug, fixture]) => {
    const listed = GROUPS.find(g => g.slug === slug)?.names() ?? []
    // A page that lists nothing keeps one case, which fails.
    return (listed.length ? listed.map(i => i.name) : ['']).map(name => [slug, name, fixture])
  })

  it.each(cases)('draws the %s item %s in the %s fixture, nothing going out', (slug, name, fixture) => {
    expect(name, slug + ' lists no item').not.toBe('')
    const hash = '#/ui-kit/components/' + slug
    const container = openKit(slug, new URLSearchParams({ fixture, item: name }).toString())
    expect(items(container).map(e => e.dataset.kitItem)).toEqual([name])
    expect(items(container)[0].querySelector('[data-kit-dry]')).not.toBeNull()
    expect(container.querySelector('[data-kit-dry] div[inert]')).toBeNull()
    container.querySelectorAll('[data-kit-dry] button, [data-kit-dry] a[href]').forEach(x => fireEvent.click(x))
    expect(mocks.fetched).not.toHaveBeenCalled()
    expect(location.hash).toBe(hash)
  })
}

// One of `count` slices of the Patrol blocks and team pages in the sidebar modes.
export function modeKitRows(index: number, count: number) {
  const cases = patrolTeamSlugs().flatMap(slug => ['sidebar', 'wide+sidebar'].map(mode => [slug, mode]))

  it.each(shard(cases, index, count))('draws the %s page in the %s mode', (slug, mode) => {
    const container = openKit(slug, new URLSearchParams({ mode, fixture: 'long' }).toString())
    const listed = GROUPS.find(g => g.slug === slug)?.names() ?? []
    expect(items(container).length).toBeGreaterThanOrEqual(listed.length)
    expect(container.querySelector('[data-kit-column="sidebar"]')).not.toBeNull()
  })
}

// One of `count` slices of the kit groups that list items: every hero in them has a non-empty act line.
export function heroActRows(index: number, count: number) {
  const slugs = GROUPS.filter(g => g.names().length > 0).map(g => g.slug)

  it.each(shard(slugs, index, count))('every hero in the kit group %s has a non-empty act line', slug => {
    history.replaceState(null, '', '/?fixture=default#/ui-kit/components/' + slug)

    const { container } = render(
      <BoardFixture value={testBoard()}>
        <Kit section="components" slug={slug} />
      </BoardFixture>,
    )
    const empty = [...container.querySelectorAll('[data-act]')]
      .filter(a => !a.textContent?.trim())
      .map(a => a.closest('[data-kit-item]')?.getAttribute('data-kit-item'))
    expect(empty).toEqual([])
  })
}
