import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Menu, PageMenuContext, PairContext, type MenuItem } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { PatrolPage, patrolActions } from './patrol'

import type { Board, PinBody, PinsView, PinView } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
const updateMock = vi.hoisted(() => vi.fn())
const reported = vi.hoisted(() => vi.fn())
const shown = vi.hoisted((): { pins?: PinsView; alerts?: Board['alerts'] } => ({}))

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  getCard: () => Promise.resolve({}),
}))
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/page-errors', () => ({ reportOnce: reported }))
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  startUpdate: updateMock,
  useBoard: () =>
    testBoard({
      causes: [{ kind: 'problem', what: 'thing', why: 'it broke', fix: { kind: 'none' } }],
      ...(shown.pins && { pins: shown.pins }),
      ...(shown.alerts && { alerts: shown.alerts }),
    }),
  useHealth: () => ({ b: null, connected: true, stale: false, update: undefined }),
}))
vi.mock('../../scene/critter', async orig => {
  const real = await orig<typeof import('../../scene/critter')>()
  return {
    ...real,
    Critter: (p: Parameters<typeof real.Critter>[0]) => {
      if (p.name === 'boom') throw new Error('critter broke')
      return <real.Critter {...p} />
    },
  }
})

afterEach(() => {
  cleanup()
  runMock.mockClear()
  updateMock.mockClear()
  reported.mockClear()
  shown.pins = undefined
  shown.alerts = undefined
})

const pin = (id: number, over: Partial<PinView> = {}): PinView => ({
  id,
  route: 'patrol/feature/bus',
  kind: 'feature',
  widget: 'feature',
  cols: 1,
  rows: 1,
  sizes: ['1x1', '2x1', '2x2'],
  size: 's',
  name: 'Feature',
  label: 'pin ' + id,
  body: { head: {}, parts: [{ kind: 'line', spans: [{ text: 'ready', tone: 'done' }] }] },
  ...over,
})

const pinsOf = (n: number, over: Partial<PinsView> = {}): PinsView => ({
  place: 'top',
  fold: 'folds',
  items: Array.from({ length: n }, (_, i) => pin(i + 1)),
  ...over,
})

const at = (c: HTMLElement, selector: string): Element => {
  const el = c.querySelector(selector)
  if (!el) throw new Error('no ' + selector)
  return el
}
const follows = (a: Element, b: Element) => a.compareDocumentPosition(b) === Node.DOCUMENT_POSITION_FOLLOWING
const block = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-place]')
const labels = (el: Element | null) =>
  [...(el?.querySelectorAll('a') ?? [])].map(
    a => a.getAttribute('aria-label') ?? a.querySelector('.truncate')?.textContent,
  )

const paired = (ui: React.ReactNode) => (
  <PairContext.Provider value={{ paired: true, wideRoute: 'patrol' }}>{ui}</PairContext.Provider>
)
const navRows = (c: HTMLElement) =>
  [...c.querySelectorAll('a')]
    .filter(a => a.classList.contains('border-t'))
    .map(a => a.querySelector('span')?.textContent)

const open = async () => {
  render(<Menu items={patrolActions(testBoard({ version: 'v1.2' }))} />)
  fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
  await screen.findByText('Restart')
}

describe('PatrolPage', () => {
  it('orders Garage, Engine, Activity at panel width', () => {
    const { container } = render(<PatrolPage />)
    const ids = [...container.querySelectorAll('section[id^="patrol-"]')].map(e => e.id)
    expect(ids.filter(id => ['patrol-garage', 'patrol-engine', 'patrol-activity'].includes(id))).toEqual([
      'patrol-garage',
      'patrol-engine',
      'patrol-activity',
    ])
  })

  it('draws the expanded block alone for a block view in an unpaired panel', () => {
    window.history.replaceState({}, '', '/')
    render(<PatrolPage view="runtime" />)
    expect(screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)).toEqual(['Runtime'])
    expect(screen.getByRole('link', { name: 'Collapse Runtime' })).toBeTruthy()
  })

  it('draws the whole Patrol page, without Pins, for the pins view in a wide tab', () => {
    window.history.replaceState({}, '', '/?wide')
    shown.pins = pinsOf(1)
    try {
      const { container } = render(<PatrolPage view="pins" />)
      expect(container.querySelector('section#patrol-garage')).toBeTruthy()
      expect(container.querySelector('section#patrol-pins')).toBeNull()
    } finally {
      window.history.replaceState({}, '', '/')
    }
  })

  it('flashes the anchored cause of the expanded Garage once its card has loaded', async () => {
    window.history.replaceState({}, '', '/#/patrol/garage#garage-problem:thing')
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    try {
      render(<PatrolPage view="garage" />)
      await vi.waitFor(() => expect(scroll).toHaveBeenCalled())
      expect(document.getElementById('garage-problem:thing')?.hasAttribute('data-flash')).toBe(true)
    } finally {
      window.history.replaceState({}, '', '/')
    }
  })

  it('links the Garage, Engine, Runtime and Pins heads to their blocks', () => {
    shown.pins = pinsOf(1)
    render(<PatrolPage />)
    for (const name of ['Garage', 'Engine', 'Runtime', 'Pins'])
      expect(screen.getByRole('link', { name: 'Open ' + name }).getAttribute('href')).toBe(
        '#/patrol/' + name.toLowerCase(),
      )
  })

  it('draws nav rows, not blocks, beside a wide tab', () => {
    const { container } = render(
      <PairContext.Provider value={{ paired: true, wideRoute: 'patrol' }}>
        <PatrolPage />
      </PairContext.Provider>,
    )
    for (const id of ['patrol-garage', 'patrol-engine', 'patrol-runtime', 'patrol-activity'])
      expect(container.querySelector('section#' + id)).toBeNull()
    const rows = [...container.querySelectorAll('a')].filter(a => a.classList.contains('border-t'))
    expect(rows.map(a => a.querySelector('span')?.textContent)).toEqual([
      'Garage',
      'Engine',
      'Runtime',
      'Deliveries',
      'Subscriptions',
      'Events',
      'Instructions',
      'Critters',
    ])
    expect(rows[0]?.textContent).toContain('1 new')
  })

  it('leads the Config and Instructions rows to their feature pages and Critters to its page', () => {
    const { container } = render(<PatrolPage />)
    const hrefs = [...container.querySelectorAll('a')].map(a => a.getAttribute('href'))
    for (const to of ['#/patrol/feature/app/config', '#/patrol/critters']) expect(hrefs).toContain(to)
    expect(hrefs.some(h => h?.startsWith('#/patrol/feature/prompts/instructions'))).toBe(true)
  })

  it('has no link to the repositories list', () => {
    const { container } = render(<PatrolPage />)
    const hrefs = [...container.querySelectorAll('a')].map(a => a.getAttribute('href'))
    expect(hrefs.some(h => h?.startsWith('#/patrol/feature/repositories/list'))).toBe(false)
  })
})

describe('PatrolHero page menu', () => {
  const OWN = { label: 'Copy link' }
  const rows = async (menu: MenuItem[]) => {
    render(
      <PageMenuContext.Provider value={menu}>
        <PatrolPage />
      </PageMenuContext.Provider>,
    )
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    await screen.findByText('Restart')
    return [...screen.getByRole('menu').children].map(e => e.textContent)
  }

  it('lists a page menu item before the build line', async () => {
    expect(await rows([OWN])).toEqual([
      'Restart',
      'Settings',
      'Config',
      'Open patrol.db',
      'Open log',
      'Board JSON',
      'Copy link',
      'Build test',
    ])
  })

  it('adds no item without a page menu', async () => {
    expect(await rows([])).not.toContain('Copy link')
  })
})

describe('PatrolPage notices', () => {
  it('draws no notice in the paired panel', () => {
    shown.alerts = [{ id: 'usage:work', text: 'work account: 91%', notice: true }]
    render(paired(<PatrolPage />))
    expect(screen.queryByText('work account: 91%')).toBeNull()
  })

  it('lists a notice alert with Dismiss in the unpaired panel', () => {
    shown.alerts = [
      { id: 'usage:work', text: 'work account: 91%', notice: true },
      { id: 'gitlab', text: 'gitlab: 502' },
    ]
    const { container } = render(<PatrolPage />)
    const text = screen.getByText('work account: 91%')
    expect(container.querySelector('#patrol-garage')?.contains(text) ?? false).toBe(false)
    expect(text.closest('[class*="line-clamp"]')).toBeNull()
    expect(screen.queryByText('gitlab: 502')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(runMock).toHaveBeenCalledWith('dismiss', { name: 'usage:work' })
  })

  it('lists an alert without notice and id, without Dismiss', () => {
    shown.alerts = [{ text: 'publish: push refused' }]
    render(<PatrolPage />)
    expect(screen.getByText('publish: push refused')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull()
  })
})

describe('PatrolPage pins', () => {
  it('draws Pins above Garage at top, the pins in board order', () => {
    shown.pins = pinsOf(3, { items: [pin(3), pin(1), pin(2)] })
    const { container } = render(<PatrolPage />)
    const pins = at(container, '[data-place]')
    expect(follows(pins, at(container, '#patrol-garage'))).toBe(true)
    expect(labels(pins)).toEqual(['Open Pins', 'pin 3', 'pin 1', 'pin 2'])
  })

  it('draws Pins after the Critters row at bottom', () => {
    shown.pins = pinsOf(2, { place: 'bottom' })
    const { container } = render(<PatrolPage />)
    const pins = at(container, '[data-place]')
    expect(follows(at(container, 'a[href="#/patrol/critters"]'), pins)).toBe(true)
    expect(follows(at(container, '#patrol-garage'), pins)).toBe(true)
  })

  it('puts small pins on one cell and gives a large pin two columns and a page the whole row', () => {
    shown.pins = pinsOf(0, {
      items: [
        pin(1),
        pin(2),
        pin(3, { size: 'l', cols: 2, rows: 2 }),
        pin(4, {
          kind: 'page',
          widget: 'page',
          route: 'patrol/deliveries',
          cols: 4,
          rows: 1,
          sizes: ['2x1', '4x1'],
          actions: [
            { cmd: 'refresh', args: { jobs: ['deliveries'] }, label: 'Refresh' },
            { cmd: 'plugins', label: 'Plugins' },
          ],
        }),
      ],
    })
    const { container } = render(<PatrolPage />)
    const spans = [...(block(container)?.querySelectorAll('.grid a') ?? [])].map(
      a => /col-span-\d/.exec(a.parentElement?.parentElement?.className ?? '')?.[0],
    )
    expect(spans).toEqual(['col-span-1', 'col-span-1', 'col-span-2', 'col-span-4'])
  })

  it('shows every pin, folds or static', () => {
    shown.pins = pinsOf(19)
    const { container, unmount } = render(<PatrolPage />)
    expect(labels(block(container))).toHaveLength(20)
    unmount()
    shown.pins = pinsOf(19, { fold: 'static' })
    const again = render(<PatrolPage />)
    expect(labels(block(again.container))).toHaveLength(20)
    expect(screen.queryByText(/· All/)).toBeNull()
  })

  it('draws the skeleton while the pins load', () => {
    const { container } = render(<PatrolPage />)
    expect(block(container)).toBeNull()
    expect(follows(at(container, '[aria-busy]'), at(container, '#patrol-garage'))).toBe(true)
  })

  it('draws Empty when nothing is pinned', () => {
    shown.pins = pinsOf(0)
    render(<PatrolPage />)
    expect(screen.getByText('Nothing pinned yet. Pin a widget from a feature or member page.')).toBeTruthy()
  })

  it('leaves a broken pin out of the block and its count', () => {
    shown.pins = pinsOf(0, { items: [pin(1), pin(2, { broken: 'gone' }), pin(3)] })
    const { container } = render(<PatrolPage />)
    expect(labels(block(container))).toEqual(['Open Pins', 'pin 1', 'pin 3'])
    expect(block(container)?.querySelector('header')?.textContent).toBe('Pins2')
  })

  it('drops a pin that fails to draw, keeps the rest and reports pin:ID', () => {
    const boom: PinBody = { head: {}, parts: [{ kind: 'critter', critter: { kind: 'agent', name: 'boom' } }] }
    shown.pins = pinsOf(0, {
      items: [pin(1), pin(9, { kind: 'member', route: 'patrol/critters/boom', label: 'Boom', body: boom }), pin(3)],
    })
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { container } = render(<PatrolPage />)
    quiet.mockRestore()
    expect(labels(block(container))).toEqual(['Open Pins', 'pin 1', 'pin 3'])
    for (const id of ['patrol-garage', 'patrol-engine', 'patrol-activity'])
      expect(container.querySelector('section#' + id)).toBeTruthy()
    expect(String(reported.mock.calls[0]?.[0])).toMatch(/^pin:9: /)
  })

  it('paired panel draws the pins block before Garage at top, a broken pin left out, no Pins row', () => {
    shown.pins = pinsOf(3, { items: [pin(1), pin(2, { broken: 'gone' }), pin(3)] })
    const { container } = render(paired(<PatrolPage />))
    expect(labels(block(container))).toEqual(['pin 1', 'pin 3'])
    expect(follows(at(container, '[data-place]'), at(container, 'a.border-t'))).toBe(true)
    expect(navRows(container)).toEqual([
      'Garage',
      'Engine',
      'Runtime',
      'Deliveries',
      'Subscriptions',
      'Events',
      'Instructions',
      'Critters',
    ])
  })

  it('paired panel draws the pins block after Critters at bottom, a skeleton while loading', () => {
    shown.pins = pinsOf(2, { place: 'bottom' })
    const { container, unmount } = render(paired(<PatrolPage />))
    expect(follows(at(container, 'a[href="#/patrol/critters"]'), at(container, '[data-place]'))).toBe(true)
    unmount()
    shown.pins = undefined
    const loading = render(paired(<PatrolPage />))
    expect(loading.container.querySelector('[aria-busy]')).toBeTruthy()
  })
})

describe('patrolActions', () => {
  it('lists the menu in order and no refresh, offline or plugins control', async () => {
    await open()
    const menu = screen.getByRole('menu')
    expect([...menu.children].map(e => e.textContent)).toEqual([
      'Restart',
      'Settings',
      'Config',
      'Open patrol.db',
      'Open log',
      'Board JSON',
      'Build v1.2',
    ])
    for (const name of [/^Update/, /Refresh now/, /Go offline/, /Go online/])
      expect(screen.queryByText(name)).toBeNull()
    expect(screen.getAllByRole('button')).toHaveLength(1)
  })

  it('sends log with an empty argument from Open log', async () => {
    await open()
    fireEvent.click(screen.getByText('Open log'))
    expect(runMock).toHaveBeenCalledWith('log', undefined)
  })

  it.each([
    ['Config', '#/patrol/feature/app/config'],
    ['Settings', '#/patrol/feature/app/settings'],
  ])('links %s to its page', async (label, to) => {
    await open()
    expect(screen.getByText(label).closest('a')?.getAttribute('href')).toBe(to)
  })

  it('restarts after the confirm', async () => {
    await open()
    const item = screen.getByText('Restart')
    fireEvent.click(item)
    expect(updateMock).not.toHaveBeenCalled()
    fireEvent.click(item)
    expect(updateMock).toHaveBeenCalledOnce()
  })
})
