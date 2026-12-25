import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { BODIES, CAST, HEADS, NARROW_AT, SPOT_KINDS, spotSet } from '../../sdk'
import { ROWS, at, hero, names, registerKitPageHooks, spotSets, testBoard } from '../../sdk/testing'
import { HERO_PAGES, ROW_ITEMS, itemId } from './catalog'
import { castKinds } from './heroes'
import { Kit } from './kit'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return {
    ...real,
    useBoard: board,
    useLoadedBoard: board,
    useBoardKey: <T,>(f: (b: ReturnType<typeof board>) => T) => f(board()),
    useSteward: () => board().steward,
  }
})

registerKitPageHooks()

describe('Kit Hero pages', () => {
  const item = (c: HTMLElement, name: string) => c.querySelector<HTMLElement>(`[data-kit-item="${name}"]`)

  it.each(HERO_PAGES)('draws the %s page, every item named', (slug, _title, pageNames) => {
    const { container } = render(<Kit {...hero(slug)} />)
    const shown = names(container)
    for (const n of pageNames) expect(shown).toContain(n)
  })

  it('draws the Cast overview, the picked kind table, moods and head crops', () => {
    const { container } = render(<Kit {...hero('critter')} />)
    const cast = item(container, 'Cast')
    if (!cast) throw new Error('no Cast item')
    const kinds = castKinds()
    for (const k of Object.keys(CAST)) expect(kinds).toContain(k)
    for (const k of ['patrol', 'shell', 'user', 'kitten', 'scout']) expect(kinds).toContain(k)
    const tiles = () => [...cast.querySelectorAll<HTMLElement>('[data-tile]')]
    expect(tiles().map(t => t.dataset.tile)).toEqual(kinds)
    const label = (e: Element) => e.lastElementChild?.textContent
    for (const t of tiles()) expect(label(t)).toBe(t.dataset.tile)
    const pressed = () => tiles().find(t => t.getAttribute('aria-pressed') === 'true')?.dataset.tile
    expect(pressed()).toBe('patrol')

    const shape = () => {
      expect([...cast.querySelectorAll('th[scope=col]')].map(e => e.textContent)).toEqual([...HEADS])
      expect([...cast.querySelectorAll('th[scope=row]')].map(e => e.textContent)).toEqual([...BODIES])
      const pairs = [...cast.querySelectorAll<HTMLElement>('[data-pair]')]
      expect(pairs.map(e => e.dataset.pair)).toEqual(BODIES.flatMap(b => HEADS.map(h => b + '/' + h)))
      for (const p of pairs) expect(p.querySelector('svg')).not.toBeNull()
      const moods = [...cast.querySelectorAll<HTMLElement>('[data-mood]')]
      expect(moods).toHaveLength(6)
      for (const m of moods) expect(label(m)).toBe(m.dataset.mood)
      const heads = [...cast.querySelectorAll<HTMLElement>('[data-head-kind]')]
      expect(heads.map(h => h.dataset.headKind)).toEqual(kinds)
      for (const h of heads) expect(h.querySelector('svg')?.getAttribute('viewBox')).toBe('10 -4 44 44')
    }
    shape()
    fireEvent.click(tiles()[1])
    expect(pressed()).toBe(kinds[1])
    shape()
    fireEvent.change(within(cast).getByRole('combobox', { name: 'Kind' }), { target: { value: kinds[2] } })
    expect(pressed()).toBe(kinds[2])
    shape()
  })

  it('draws every state on States', () => {
    const { container } = render(<Kit {...hero('states')} />)
    expect(names(container)).toEqual(HERO_PAGES[0][2])
  })

  it('draws Off as the lamp, unlit with Lights out. and lit with Still nobody.', () => {
    const { container } = render(<Kit {...hero('states')} />)
    const off = item(container, 'Off')
    if (!off) throw new Error('no Off item')
    const switches = within(off).getAllByRole('button', { name: 'Light switch' })
    expect(switches.map(s => s.getAttribute('aria-pressed'))).toEqual(['false', 'true'])
    expect(off.textContent).toContain('Lights out.')
    expect(off.textContent).toContain('Still nobody.')
    expect(off.querySelector('[data-testid="hero-glow"]')).toBeNull()
  })

  it('draws Away as the garage, the board and the mug, each away with its say', () => {
    const { container } = render(<Kit {...hero('states')} />)
    const away = item(container, 'Away')
    if (!away) throw new Error('no Away item')
    for (const name of ['empty garage', 'empty board', 'empty mug']) expect(within(away).getByRole('img', { name }))
    expect(within(away).getAllByText('away')).toHaveLength(3)
    for (const say of ['Tinkering in the garage', 'Pinning notes', 'Gone for coffee'])
      expect(away.textContent).toContain(say)
    expect(away.querySelector('[data-testid="hero-glow"]')).toBeNull()
  })

  it('lights the other states in their tone', () => {
    const { container } = render(<Kit {...hero('states')} />)
    const tone = (name: string) =>
      [...(item(container, name)?.querySelectorAll<HTMLElement>('[data-testid="hero-glow"]') ?? [])].map(
        g => g.dataset.tone,
      )
    expect(tone('Working')).toEqual(['work'])
    expect(tone('Asks you')).toEqual(['you'])
    expect(tone('Not responding')).toEqual(['fail'])
    expect(tone('Idle')).toEqual(['idle'])
  })

  it('shows the five tones of the light on Light', () => {
    const { container } = render(<Kit {...hero('states')} />)
    const glows = [...(item(container, 'Light')?.querySelectorAll<HTMLElement>('[data-testid="hero-glow"]') ?? [])]
    expect(glows.map(g => g.dataset.tone)).toEqual(['work', 'you', 'fail', 'done', 'idle'])
    expect(glows.every(g => g.tagName === 'CANVAS')).toBe(true)
  })

  it('keeps a lone Patrol spot at its max size on Layout', () => {
    const { container } = render(<Kit {...hero('layout')} />)
    const lone = within(item(container, 'Patrol grid') ?? container).getByText('a lone one').parentElement
    const cell = lone?.querySelector<HTMLElement>('[style*="grid-column"]')
    expect([cell?.style.gridColumn, cell?.style.gridRow]).toEqual(['1 / span 2', '1 / span 2'])
  })

  it('draws every registry kind of each set at its alone size first, then down to its min, then its chip', () => {
    const { container } = render(<Kit {...hero('spots')} />)
    const spots = item(container, 'Spot kinds')
    const text = spots?.textContent ?? ''
    expect(text).toContain('alone · 4×4')
    for (const set of spotSets) {
      expect(text).toContain(set + ' set')
      const drawn = [...(spots?.querySelectorAll(`[data-set="${set}"] [data-kind]`) ?? [])].map(e =>
        e.getAttribute('data-kind'),
      )
      expect(drawn).toEqual(spotSet(set))
    }
    const chips = spots?.querySelectorAll('[data-testid="mini-chip"]').length ?? 0
    expect(chips).toBeGreaterThanOrEqual(Object.keys(SPOT_KINDS).length)
  })

  it('draws Deliveries and MR events at each size and as a chip', () => {
    const { container } = render(<Kit {...hero('spots')} />)
    const spots = item(container, 'Spot kinds')
    for (const kind of ['deliveries', 'mrevents'] as const) {
      const k = spots?.querySelector(`[data-set="patrol"] [data-kind="${kind}"]`)
      expect(k?.textContent).toMatch(/alone · 4×\d/)
      expect(k?.textContent).toContain('2×2')
      expect(k?.textContent).toContain('2×1')
      expect(k?.querySelectorAll('[data-testid="mini-chip"]').length).toBe(1)
    }
  })
})

describe('Kit Compare', () => {
  it('draws the Current and Updated sidebars side by side, only Updated owning the anchors', () => {
    at('?compare', '#/ui-kit/components/rows')
    const { container } = render(<Kit {...ROWS} />)
    const cols = [...container.querySelectorAll<HTMLElement>('[data-kit-column]')]
    expect(cols.map(c => c.dataset.kitColumn)).toEqual(['sidebar', 'sidebar'])
    expect(cols.map(c => c.previousElementSibling?.textContent)).toEqual([
      expect.stringMatching(/^Current/),
      expect.stringMatching(/^Updated/),
    ])
    expect(cols.map(c => c.parentElement?.style.flex)).toEqual([`0 0 ${NARROW_AT}px`, `0 0 ${NARROW_AT}px`])
    expect(cols[0].querySelector('[data-kit-item][id]')).toBeNull()
    expect([...cols[1].querySelectorAll('[data-kit-item][id]')].map(e => e.id)).toEqual(
      ROW_ITEMS.map(i => itemId('rows', i.name)),
    )
    expect(screen.getByText('Mode:').parentElement?.textContent).toContain('Compare')
  })

  it('turns on and off from its switch and stays on the kit route', () => {
    at('', '#/ui-kit/components/rows')
    const { container } = render(<Kit {...ROWS} />)
    fireEvent.click(screen.getByRole('switch', { name: /^Compare/ }))
    expect(location.search).toBe('?compare')
    expect(location.hash).toBe('#/ui-kit/components/rows')
    expect(container.querySelectorAll('[data-kit-column="sidebar"]')).toHaveLength(2)
    fireEvent.click(screen.getByRole('switch', { name: /^Compare/ }))
    expect(location.search).toBe('')
    expect(container.querySelectorAll('[data-kit-column]')).toHaveLength(1)
  })

  it('is inert on the front page', () => {
    at('?compare')
    const page = render(<Kit />)
    expect(screen.getByRole('switch', { name: /^Compare/ }).hasAttribute('disabled')).toBe(true)
    expect(page.container.querySelectorAll('[data-kit-column]')).toHaveLength(0)
  })
})
