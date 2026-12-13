import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { updateTrail } from '../../lib/update-trail'
import { InfoChip } from '../../ui/cost-chip'
import { ChipLine, type Crumb, PageMenuContext } from '../../ui/page-head'
import { ItemHead } from './item-head'

import type { Totals } from '../../lib/cards'

const CRUMBS: Crumb[] = [{ label: 'Issues', to: ['issues'] }]

const stats: Totals = { tokens: 5000, minutes: 12, rounds: 2, asked: 0, wait: 0, asks: [], experts: {} }

const room = vi.hoisted(() => ({ width: 1000 }))

// Every chip is as wide as its text times ten; the info trigger is at least 24 wide.
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
    const chip = this.hasAttribute('data-keep') || this.hasAttribute('data-item')
    if (this.hasAttribute('data-info')) return Math.max(24, (this.textContent ?? '').length * 10)
    return chip ? (this.textContent ?? '').length * 10 : 0
  })
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
    return this.getAttribute('data-testid') === 'chip-line' ? room.width : 0
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  room.width = 1000
})

const line = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-testid="chip-line"]')
const hidden = (c: HTMLElement) => [...c.querySelectorAll('[data-item][aria-hidden]')].map(n => n.textContent)
const shown = (c: HTMLElement) => [...c.querySelectorAll('[data-item]:not([aria-hidden])')].map(n => n.textContent)

describe('ItemHead', () => {
  it('lists a page item in the one ⋯ of its actions', () => {
    render(
      <PageMenuContext.Provider value={[{ label: 'Issues feature' }]}>
        <ItemHead title="T" actions={[{ label: 'Stop', button: <button>Stop</button> }]} chips={[]} now={0} />
      </PageMenuContext.Provider>,
    )
    const triggers = screen.getAllByRole('button', { name: 'More' })
    expect(triggers).toHaveLength(1)
    fireEvent.keyDown(triggers[0], { key: 'Enter' })
    expect(Array.from(screen.getByRole('menu').children).map(n => n.textContent)).toEqual(['Stop', 'Issues feature'])
  })

  it('draws crumbs and buttons, the whole title, the chips, then the stepper with its facts', () => {
    const { container } = render(
      <ItemHead
        crumbs={CRUMBS}
        lead={<span>#7</span>}
        title="A very long title that is never cut"
        actions={[{ label: 'Stop', button: <button>Stop</button> }, { label: 'Act' }]}
        keep={['working']}
        chips={['friction']}
        now={0}
        stepper={<div data-testid="stepper" />}
        status={['i7', false, 'code for 1m']}
      />,
    )
    const title = container.querySelector('h1')
    const [first, h1, chips] = [...(title?.parentElement?.children ?? [])]
    expect(first.textContent).toContain('Issues')
    expect(first.textContent).toContain('#7')
    expect(h1).toBe(title)
    expect(title?.textContent).toBe('A very long title that is never cut')
    expect(title?.className).not.toMatch(/truncate|line-clamp/)
    expect(chips.textContent).toContain('working')
    expect(chips.textContent).toContain('friction')
    const stop = screen.getByRole('button', { name: 'Stop' })
    const more = screen.getByRole('button', { name: 'More' })
    expect(first.contains(stop)).toBe(true)
    expect(first.contains(more)).toBe(true)
    expect(stop.compareDocumentPosition(more)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    const below = container.querySelector('[data-testid="head-stepper"]')
    if (!below) throw new Error('no stepper block')
    expect(below.firstElementChild).toBe(screen.getByTestId('stepper'))
    expect(below.lastElementChild?.textContent).toBe('i7 · code for 1m')
    expect(chips.compareDocumentPosition(below)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('lists a button act in ⋯ before the other actions', () => {
    render(
      <ItemHead
        title="T"
        actions={[{ label: 'Act' }, { label: 'Stop', button: <button>Stop</button> }]}
        chips={[]}
        now={0}
      />,
    )
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect([...screen.getByRole('menu').children].map(i => i.textContent)).toEqual(['Stop', 'Act'])
  })

  it('draws no ⋯ for a head whose actions are all buttons', () => {
    render(<ItemHead title="T" actions={[{ label: 'Stop', button: <button>Stop</button> }]} chips={[]} now={0} />)
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('draws no ⋯ without actions and no stepper block without a stepper or facts', () => {
    const { container } = render(<ItemHead title="T" actions={[]} chips={[]} now={0} />)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(container.querySelector('[data-testid="head-stepper"]')).toBeNull()
  })

  it('draws the texts slot under the stepper and its facts, and none without it', () => {
    const { container, rerender } = render(
      <ItemHead
        title="T"
        actions={[]}
        chips={[]}
        now={0}
        stepper={<div data-testid="stepper" />}
        status={['i7']}
        texts={<nav data-testid="texts" />}
      />,
    )
    const below = container.querySelector('[data-testid="head-stepper"]')
    expect(below?.lastElementChild).toBe(screen.getByTestId('texts'))
    expect(below?.firstElementChild).toBe(screen.getByTestId('stepper'))
    rerender(<ItemHead title="T" actions={[]} chips={[]} now={0} stepper={<div data-testid="stepper" />} />)
    expect(screen.queryByTestId('texts')).toBeNull()
  })

  it('draws the texts alone when there is no stepper or fact', () => {
    const { container } = render(
      <ItemHead title="T" actions={[]} chips={[]} now={0} texts={<nav data-testid="texts" />} />,
    )
    expect(container.querySelector('[data-testid="head-stepper"]')?.contains(screen.getByTestId('texts'))).toBe(true)
  })

  it('keeps line 1 from wrapping so the crumbs give way', () => {
    const { container } = render(
      <ItemHead
        crumbs={CRUMBS}
        title="T"
        actions={[{ label: 'Stop', button: <button>Stop</button> }]}
        chips={[]}
        now={0}
      />,
    )
    const first = container.querySelector('h1')?.parentElement?.firstElementChild
    expect(first?.className).toContain('flex-nowrap')
    expect(first?.querySelector('nav a span')?.className).toContain('truncate')
  })
})

describe('InfoChip', () => {
  it('lists the totals and nothing per step', () => {
    render(<InfoChip stats={stats} now={0} />)
    fireEvent.click(screen.getByRole('button', { name: /^Usage:/ }))
    const panel = screen.getByRole('menu')
    for (const label of ['Tokens', 'Active time', 'Rounds']) expect(within(panel).getByText(label)).toBeTruthy()
    expect(panel.textContent).not.toMatch(/tokens so far|round \d of/)
  })

  it('draws an info icon without totals and nothing without totals or a rest', () => {
    const { unmount } = render(<InfoChip now={0} rest={['x']} />)
    expect(screen.getByRole('button', { name: 'Details' })).toBeTruthy()
    unmount()
    expect(render(<InfoChip now={0} />).container.firstChild).toBeNull()
  })
})

describe('ChipLine', () => {
  const items = ['aaaa', 'bbbb', 'cccc', 'dddd']

  it('moves the chips that do not fit into the popover, before the totals', () => {
    room.width = 330
    const { container } = render(<ChipLine keep={['KK']} items={items} stats={stats} now={0} />)
    expect(shown(container)).toEqual(['aaaa', 'bbbb'])
    expect(hidden(container)).toEqual(['cccc', 'dddd'])
    expect(container.querySelector('[data-keep]:not([aria-hidden])')?.textContent).toBe('KK')
    fireEvent.click(screen.getByRole('button', { name: /^Usage:/ }))
    const panel = screen.getByRole('menu')
    expect(panel.textContent).toContain('cccc')
    expect(panel.textContent).toContain('dddd')
    expect(panel.textContent).not.toContain('aaaa')
    const rest = within(panel).getByText('cccc')
    expect(rest.compareDocumentPosition(screen.getByText('Tokens'))).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(line(container)?.className).toContain('flex-nowrap')
  })

  it('ends the line with the trigger, also when everything fits', () => {
    const { container } = render(<ChipLine items={items} stats={stats} now={0} />)
    expect(shown(container)).toEqual(items)
    expect(line(container)?.lastElementChild?.querySelector('button')?.textContent).toContain('12 min')
  })

  it('never moves the kept chips, whatever the width', () => {
    room.width = 130
    const { container } = render(<ChipLine keep={['KEEP1', 'KEEP2']} items={items} now={0} />)
    expect([...container.querySelectorAll('[data-keep]:not([aria-hidden])')].map(n => n.textContent)).toEqual([
      'KEEP1',
      'KEEP2',
    ])
    expect(shown(container)).toEqual([])
    expect(hidden(container)).toEqual(items)
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(screen.getByRole('menu').textContent).not.toContain('KEEP')
  })

  it('notes only a changed count', () => {
    // Past the trail's window, so the notes of earlier cases are gone.
    vi.useFakeTimers({ now: Date.now() + 10_000 })
    const { rerender } = render(<ChipLine items={items} now={0} />)
    expect(updateTrail()).toBe('')
    room.width = 130
    rerender(<ChipLine items={items} now={1} />)
    expect(updateTrail()).toBe('ChipLine×1')
    rerender(<ChipLine items={items} now={2} />)
    expect(updateTrail()).toBe('ChipLine×1')
    vi.useRealTimers()
  })

  it('draws no trigger when everything fits and there are no totals', () => {
    const { container } = render(<ChipLine keep={['KK']} items={items} now={0} />)
    expect(shown(container)).toEqual(items)
    expect(container.querySelector('[data-info]')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })
})
