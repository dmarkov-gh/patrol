import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { NARROW_AT, BRIDGE_AT, setSearch } from '../../sdk'
import {
  BLOCKS,
  COLOURS,
  CONTROLS_HINTS,
  ROWS,
  at,
  hero,
  names,
  registerKitPageHooks,
  testBoard,
} from '../../sdk/testing'
import { GROUPS, ROW_ITEMS, itemId, itemNames, kitState } from './catalog'
import { Kit } from './kit'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return { ...real, useBoard: board, useLoadedBoard: board, useSteward: () => board().steward }
})

registerKitPageHooks()

describe('Kit state in the URL', () => {
  it('reads and writes every field without a reload', () => {
    const { container } = render(<Kit {...ROWS} />)
    expect(container.querySelector('[data-kit-column]')?.getAttribute('data-kit-column')).toBe('wide')
    act(() => setSearch({ item: 'MRLine', mode: 'sidebar', fixture: 'failing', theme: 'dark', motion: 'off' }))
    expect(location.search).toBe('?item=MRLine&mode=sidebar&fixture=failing&theme=dark&motion=off')
    expect(names(container)).toEqual(['MRLine'])
    expect(container.querySelector('[data-kit-column="sidebar"]')).not.toBeNull()
    expect(container.querySelector('[data-motion="off"]')).not.toBeNull()
    expect(container.textContent).toContain('CI failed')
    act(() => setSearch({ item: null, mode: null }))
    expect(names(container)).toEqual(ROW_ITEMS.map(i => i.name))
    expect(container.querySelector('[data-kit-column="wide"]')).not.toBeNull()
  })

  it('keeps `?wide` bare and the route when it writes', () => {
    at('?wide', '#/ui-kit/components/rows')
    render(<Kit {...ROWS} />)
    act(() => setSearch({ mode: 'wide+sidebar' }))
    expect(location.search).toBe('?wide&mode=wide%2Bsidebar')
    expect(location.hash).toBe('#/ui-kit/components/rows')
  })

  it('writes a menu pick to the URL', async () => {
    render(<Kit {...ROWS} />)
    fireEvent.pointerDown(screen.getByTitle('Mode'), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'Sidebar' }))
    expect(location.search).toBe('?mode=sidebar')
  })

  it('writes the theme and the motion switch, a default leaving the URL', () => {
    render(<Kit {...ROWS} />)
    fireEvent.click(screen.getByRole('radio', { name: 'Light' }))
    fireEvent.click(screen.getByRole('switch', { name: /^Motion/ }))
    expect(location.search).toBe('?theme=light&motion=off')
    fireEvent.click(screen.getByRole('radio', { name: 'Dark' }))
    fireEvent.click(screen.getByRole('switch', { name: /^Motion/ }))
    expect(location.search).toBe('')
  })

  it('falls back on an unknown value', () => {
    const q = new URLSearchParams('item=Nope&mode=tall&fixture=odd&theme=red&motion=slow')
    expect(kitState(q, 'rows')).toEqual({
      item: undefined,
      mode: 'wide',
      fixture: 'default',
      theme: 'dark',
      motion: 'on',
    })
    expect(kitState(new URLSearchParams('item=TaskLine'), 'rows').item).toBe('TaskLine')
    expect(kitState(new URLSearchParams('item=TaskLine'), 'colours').item).toBeUndefined()
  })

  it('reads a decoded plus in the mode as wide+sidebar', () => {
    expect(kitState(new URLSearchParams('mode=wide+sidebar'), 'rows').mode).toBe('wide+sidebar')
    expect(kitState(new URLSearchParams('mode=wide%2Bsidebar'), 'rows').mode).toBe('wide+sidebar')
  })
})

describe('Kit modes', () => {
  const column = (c: HTMLElement, name: string): HTMLElement => {
    const col = c.querySelector<HTMLElement>(`[data-kit-column="${name}"]`)
    if (!col) throw new Error('no ' + name + ' column')
    return col
  }
  const padded = (c: HTMLElement) => c.querySelector('[data-kit-item]')?.className ?? ''

  it('puts the control panel before the demo', () => {
    const { container } = render(<Kit {...ROWS} />)
    const bar = container.querySelector('[data-kit-toolbar]')
    expect(bar?.compareDocumentPosition(column(container, 'wide'))).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it.each(['wide+sidebar', 'wide sidebar'])('draws the wide column left of a 430 column for mode %s', mode => {
    at('?' + new URLSearchParams({ mode }).toString())
    const { container } = render(<Kit {...ROWS} />)
    const cols = [...container.querySelectorAll<HTMLElement>('[data-kit-column]')]
    expect(cols.map(c => c.dataset.kitColumn)).toEqual(['wide', 'sidebar'])
    expect(cols[0].parentElement?.style.flex).toBe(`1 1 ${BRIDGE_AT}px`)
    expect(cols[1].parentElement?.style.flex).toBe(`0 0 ${NARROW_AT}px`)
    expect(cols[0].parentElement?.parentElement?.className).toContain('flex-wrap')
    expect(padded(cols[0])).toContain('px-4')
    expect(padded(cols[1])).toContain('px-3')
  })

  it('draws one 430 column in the sidebar mode', () => {
    at('?mode=sidebar')
    const { container } = render(<Kit {...ROWS} />)
    expect(container.querySelectorAll('[data-kit-column]').length).toBe(1)
    expect(column(container, 'sidebar').parentElement?.style.width).toBe(`${NARROW_AT}px`)
    expect(padded(container)).toContain('px-3')
  })

  it('draws a sidebar-only group in the sidebar whatever the mode', () => {
    at('?mode=wide')
    const { container } = render(<Kit {...hero('states')} />)
    expect([...container.querySelectorAll<HTMLElement>('[data-kit-column]')].map(c => c.dataset.kitColumn)).toEqual([
      'sidebar',
    ])
    expect(screen.getByText('Mode:').parentElement?.textContent).toContain('Sidebar only')
  })

  it('draws one wide column in the wide mode, as the page is', () => {
    at('?wide')
    const { container } = render(<Kit {...ROWS} />)
    expect(container.querySelectorAll('[data-kit-column]').length).toBe(1)
    expect(padded(container)).toContain('px-4')
  })

  it('shows only the picked item in both columns', () => {
    at('?mode=wide%2Bsidebar&item=TaskLine')
    const { container } = render(<Kit {...ROWS} />)
    for (const name of ['wide', 'sidebar']) expect(names(column(container, name))).toEqual(['TaskLine'])
  })

  it('skips the control sections that hold no picked item', () => {
    at('?item=Tip')
    const { container } = render(<Kit {...CONTROLS_HINTS} />)
    expect(names(container)).toEqual(['Tip'])
    expect([...container.querySelectorAll('h2')].filter(h => !h.closest('[data-kit-item]')).length).toBe(1)
  })

  it('gives each item one anchor, in the column that owns them', () => {
    at('?mode=wide%2Bsidebar')
    const { container } = render(<Kit {...ROWS} />)
    const ids = [...container.querySelectorAll('[data-kit-item][id]')].map(e => e.id)
    expect(ids).toEqual(ROW_ITEMS.map(i => itemId('rows', i.name)))
    expect(column(container, 'sidebar').querySelector('[data-kit-item][id]')).toBeNull()
  })

  it('names every item of every group by a distinct id', () => {
    for (const { id } of GROUPS) {
      const ids = itemNames(id).map(n => itemId(id, n))
      expect(new Set(ids).size, id).toBe(ids.length)
    }
    expect(itemId('rows', 'Stage waits for the head pipeline')).toBe('kit-rows-stage-waits-for-the-head-pipeline')
  })

  it('scrolls to the anchored item and flashes it', async () => {
    at('', '#/ui-kit/components/rows#' + itemId('rows', 'MRLine'))
    const { container } = render(<Kit {...ROWS} />)
    await waitFor(() => expect(container.querySelector('#kit-rows-mrline')?.hasAttribute('data-flash')).toBe(true))
    expect(location.hash).toBe('#/ui-kit/components/rows')
  })
})

describe('Kit empty and loading fixtures', () => {
  it('draws the config block’s loading and empty states', () => {
    at('?fixture=loading')
    const first = render(<Kit {...ROWS} />)
    expect(first.container.querySelector('[data-kit-item="ConfigGroup"]')?.textContent).toContain('Loading…')
    first.unmount()
    at('?fixture=empty')
    const { container } = render(<Kit {...ROWS} />)
    expect(container.querySelector('[data-kit-item="ConfigGroup"]')?.textContent).toContain(
      'Nothing is set in the file.',
    )
  })

  it('draws the timeline’s spinner and empty state', () => {
    at('?fixture=loading&item=Timeline')
    const first = render(<Kit {...BLOCKS} />)
    expect(first.container.querySelector('svg[aria-label="Loading"]')).not.toBeNull()
    first.unmount()
    at('?fixture=empty&item=Timeline')
    const { container } = render(<Kit {...BLOCKS} />)
    expect(container.textContent).toContain('Nothing happened here yet.')
  })

  it('shows every crumb of PageHead in Mode: Wide', () => {
    at('?mode=wide&item=PageHead')
    const { container } = render(<Kit {...BLOCKS} />)
    const navs = [...container.querySelectorAll<HTMLElement>('nav[aria-label="Breadcrumbs"]')]
    for (const label of ['Patrol', 'Critters', 'Designer', 'Notes']) expect(navs[0].textContent).toContain(label)
    for (const nav of navs) {
      expect(nav.textContent).not.toContain('…')
      expect(nav.parentElement?.querySelector('h1')).not.toBeNull()
    }
    expect(container.querySelector('a[aria-label="Back"]')).toBeNull()
  })

  it('folds the long PageHead chain in Mode: Sidebar and leaves the three-level one whole', () => {
    at('?mode=sidebar&item=PageHead')
    const { container } = render(<Kit {...BLOCKS} />)
    const [long, short] = [...container.querySelectorAll<HTMLElement>('nav[aria-label="Breadcrumbs"]')]
    expect(long.textContent).toContain('…')
    expect(long.textContent).not.toContain('Critters')
    expect(long.parentElement?.querySelector('h1')).not.toBeNull()
    expect(container.querySelector('a[aria-label="Back"]')).not.toBeNull()
    expect(short.textContent).not.toContain('…')
    for (const label of ['Patrol', 'Tasks', 'DEMO-101']) expect(short.textContent).toContain(label)
  })

  it('offers the fixtures only for the groups that draw them', () => {
    at('?fixture=empty')
    const { container } = render(<Kit {...COLOURS} />)
    const fixture = screen.getByText('Fixture:').closest('[aria-disabled]')
    expect(fixture?.textContent).toContain('—')
    expect(container.textContent).not.toContain('Fixture:Empty')
  })
})
