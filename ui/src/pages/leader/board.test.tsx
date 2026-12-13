import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Before } from '../../lib/before'
import { shownRows } from '../../lib/rows'
import {
  ExpandedStepper,
  FoldRows,
  QueuedFold,
  QueuedRows,
  StepperCard,
  StepperPage,
  type QueuedRow,
  type StepperGroup,
} from './board'

const group = (id: StepperGroup['id'], title: string, n: number, over: Partial<StepperGroup> = {}): StepperGroup => ({
  id,
  title,
  n,
  body: <span>{title} body</span>,
  ...over,
})

const groups = [group('yours', 'Your move', 1), group('work', 'In work', 2), group('queued', 'Queued', 0)]

describe('ExpandedStepper', () => {
  it('lists Your move, In work and Queued in order with their counts and no action control', () => {
    const { container } = render(<ExpandedStepper prefix="t" groups={groups} />)
    expect(screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)).toEqual([
      'Your move·1',
      'In work·2',
      'Queued·0',
    ])
    expect(container.querySelectorAll('button')).toHaveLength(0)
    expect(container.querySelector('section#t-yours')).toBeTruthy()
  })

  it('draws a group with nothing in it as Nothing here, and a count that replaces n', () => {
    render(<ExpandedStepper prefix="t" groups={[group('work', 'In work', 0, { count: '0/2' })]} />)
    expect(screen.getByText('Nothing here')).toBeTruthy()
    expect(screen.getByText('0/2')).toBeTruthy()
  })

  it('puts a note in a tip', () => {
    render(<ExpandedStepper prefix="t" groups={[group('queued', 'Queued', 1, { note: 'Only docs now' })]} />)
    expect(screen.getByText('Only docs now').getAttribute('title')).toBe('Only docs now')
  })
})

describe('QueuedRows', () => {
  it('draws one line per item with its ref link, a truncated title in a tip and no track', () => {
    const { container } = render(
      <QueuedRows
        rows={[
          { key: 'a', refText: 'K-1', to: '#/task/K-1', title: 'Retry the poster', end: <span>idle</span> },
          { key: 'b', refText: 'K-2', to: '#/task/K-2', title: 'Gate', tip: 'K-2 Gate · waits' },
        ]}
      />,
    )
    const links = [...container.querySelectorAll('a')]
    expect(links.map(a => a.getAttribute('href'))).toEqual(['#/task/K-1', '#/task/K-2'])
    expect(links.map(a => a.getAttribute('title'))).toEqual(['Retry the poster', 'K-2 Gate · waits'])
    expect(screen.getByText('Retry the poster').classList.contains('truncate')).toBe(true)
    expect(container.querySelectorAll('[class*="grid-cols"]')).toHaveLength(0)
  })

  it('draws the run control beside the link, not inside it', () => {
    const { container } = render(
      <QueuedRows rows={[{ key: 'a', refText: '#1', to: '#/issues/1', title: 'T', run: <button>Start</button> }]} />,
    )
    const run = screen.getByRole('button', { name: 'Start' })
    expect(run.closest('a')).toBeNull()
    expect(container.querySelectorAll('a button')).toHaveLength(0)
    expect(container.querySelector('li')?.contains(run)).toBe(true)
  })

  it('draws a long note on a second, truncated line under the title', () => {
    const note = 'waits for #1467 to be done, #1468 to be done, #1469 to land, #1470 to land, #1471 to land'
    const { container } = render(
      <QueuedRows rows={[{ key: 'a', refText: '#1474', to: '#/issues/1474', title: 'A long title', note }]} />,
    )
    const a = container.querySelector('a')
    const line = a?.firstElementChild
    const second = line?.nextElementSibling
    expect(line?.textContent).toBe('#1474A long title')
    expect(second?.textContent).toBe(note)
    expect(second?.classList.contains('truncate')).toBe(true)
    expect(second?.classList.contains('text-mute')).toBe(true)
    expect(screen.getByText('A long title').classList.contains('truncate')).toBe(true)
  })
})

describe('the wide Board', () => {
  beforeEach(() => history.replaceState(null, '', '/?wide'))
  afterEach(() => history.replaceState(null, '', '/'))

  it('is one Board section that opens the Board page', () => {
    render(<StepperCard prefix="t" groups={groups} open={['issues', 'board']} />)
    expect(screen.getAllByRole('heading', { name: 'Board' })).toHaveLength(1)
    expect(screen.getByLabelText('Open Board').getAttribute('href')).toBe('#/issues/board')
  })

  it('is one card on its page', () => {
    const { container } = render(<StepperPage prefix="t" groups={groups} />)
    expect(screen.getByText('Your move')).toBeTruthy()
    expect(container.querySelectorAll('.card')).toHaveLength(1)
  })

  it('puts `right` in the page head and in the card head', () => {
    const page = render(<StepperPage prefix="t" groups={groups} right={<button>Kind</button>} />)
    const head = page.container.querySelector('h1')?.parentElement?.parentElement
    expect(head?.contains(screen.getByText('Kind'))).toBe(true)
    page.unmount()
    render(<StepperCard prefix="t" groups={groups} open={['issues', 'board']} right={<button>Kind</button>} />)
    const card = screen.getByRole('heading', { name: 'Board' }).parentElement
    expect(card?.contains(screen.getByText('Kind'))).toBe(true)
  })
})

const queued = (n: number): QueuedRow[] =>
  Array.from({ length: n }, (_, i) => ({ key: 'k' + i, refText: '#' + (i + 1), to: '#', title: 'Row ' + (i + 1) }))

const foldGroup = (n: number) =>
  group('queued', 'Queued', n, { fold: 'q', body: <QueuedFold id="q" rows={queued(n)} /> })

const items = (c: HTMLElement) => c.querySelectorAll('li')

describe('a folded group in the new look', () => {
  beforeEach(() => localStorage.clear())

  it('shows 5 rows and Show all N, which opens the rest and folds back', () => {
    const { container } = render(<ExpandedStepper prefix="t" groups={[foldGroup(25)]} />)
    expect(items(container)).toHaveLength(5)
    fireEvent.click(screen.getByRole('button', { name: 'Show all 25' }))
    expect(items(container)).toHaveLength(25)
    fireEvent.click(screen.getByRole('button', { name: 'Fewer' }))
    expect(items(container)).toHaveLength(5)
  })

  it('opens a search from ⌕ in the head: it filters by ref and title, and Esc clears and closes it', () => {
    const { container } = render(<ExpandedStepper prefix="t" groups={[foldGroup(25)]} />)
    expect(screen.queryByRole('searchbox')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Search by #ID or title' }))
    const box = screen.getByRole('searchbox')
    expect(screen.getByRole('heading', { level: 2 }).contains(box)).toBe(true)
    fireEvent.change(box, { target: { value: ' #24 ' } })
    expect([...items(container)].map(li => li.textContent)).toEqual(['#24Row 24'])
    fireEvent.change(box, { target: { value: 'row 2' } })
    expect(items(container)).toHaveLength(5)
    fireEvent.keyDown(box, { key: 'Escape' })
    expect(screen.queryByRole('searchbox')).toBeNull()
    expect(items(container)).toHaveLength(5)
    expect(screen.getByRole('button', { name: 'Show all 25' })).toBeTruthy()
  })

  it('keeps the query but folds Show all after the group is drawn again', () => {
    const first = render(<ExpandedStepper prefix="t" groups={[foldGroup(25)]} />)
    fireEvent.click(screen.getByRole('button', { name: 'Show all 25' }))
    fireEvent.click(screen.getByRole('button', { name: 'Search by #ID or title' }))
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'row' } })
    expect(items(first.container)).toHaveLength(25)
    first.unmount()
    const { container } = render(<ExpandedStepper prefix="t" groups={[foldGroup(25)]} />)
    expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('row')
    expect(items(container)).toHaveLength(5)
    expect(screen.getByRole('button', { name: 'Show all 25' })).toBeTruthy()
  })

  it('has no search or footer on a group of 5 rows or fewer', () => {
    const { container } = render(<ExpandedStepper prefix="t" groups={[foldGroup(5)]} />)
    expect(items(container)).toHaveLength(5)
    expect(screen.queryByRole('button')).toBeNull()
  })
})

describe('a row anchor on the Board page', () => {
  afterEach(() => history.replaceState(null, '', '/'))

  it('waits for the row, then opens the fold and flashes it', async () => {
    localStorage.clear()
    history.replaceState(null, '', '/#/issues/board#t-row-8')
    const page = (n: number) => {
      const rows = queued(n).map((r, i) => ({ ...r, id: 't-row-' + (i + 1) }))
      const body = <QueuedFold id="q" rows={rows} />
      return (
        <StepperPage prefix="t" groups={[group('queued', 'Queued', n, { refs: rows.map(r => r.refText), body })]} />
      )
    }
    const { container, rerender } = render(page(7))
    await act(() => new Promise(resolve => requestAnimationFrame(resolve)))
    expect(location.hash).toBe('#/issues/board#t-row-8')
    rerender(page(8))
    await waitFor(() => expect(container.querySelector('li#t-row-8')?.hasAttribute('data-flash')).toBe(true))
    expect(items(container)).toHaveLength(8)
  })
})

describe('the ticker under a head', () => {
  afterEach(() => vi.useRealTimers())

  const ticker = (lines: string[]) =>
    render(<ExpandedStepper prefix="t" groups={[group('queued', 'Queued', 1, { ticker: lines })]} />)

  it('shows the first line and rolls to the next every 30 seconds, round to the first', () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    ticker(['Intake off', 'All done'])
    expect(screen.getByText('Intake off')).toBeTruthy()
    act(() => void vi.advanceTimersByTime(29_000))
    expect(screen.getByText('Intake off')).toBeTruthy()
    act(() => void vi.advanceTimersByTime(1_000))
    expect(screen.getByText('All done')).toBeTruthy()
    act(() => void vi.advanceTimersByTime(30_000))
    expect(screen.getByText('Intake off')).toBeTruthy()
  })

  it('never rolls a single line', () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    ticker(['Only line'])
    act(() => void vi.advanceTimersByTime(90_000))
    expect(screen.getAllByText('Only line')).toHaveLength(1)
  })
})

describe('FoldRows in the Compare look', () => {
  const rows = Array.from({ length: 30 }, (_, n) => ({ id: n + 1, title: 'Row ' + (n + 1) }))
  beforeEach(() => localStorage.clear())
  const draw = (n = shownRows()) =>
    render(
      <Before.Provider value>
        <FoldRows
          id="t"
          rows={rows}
          n={n}
          match={(r, q) => `#${r.id} ${r.title}`.toLowerCase().includes(q)}
          render={r => <li key={r.id}>{r.title}</li>}
        />
      </Before.Provider>,
    )

  it('shows the first n rows and a Show all footer that opens the rest and folds back', () => {
    const { container } = draw()
    expect(container.querySelectorAll('li')).toHaveLength(10)
    fireEvent.click(screen.getByRole('button', { name: 'Show all 30' }))
    expect(container.querySelectorAll('li')).toHaveLength(30)
    fireEvent.click(screen.getByRole('button', { name: 'Fewer' }))
    expect(container.querySelectorAll('li')).toHaveLength(10)
  })

  it('searches every row, not only the shown ones, by the matcher and the lowercase query', () => {
    const { container } = draw()
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: ' ROW 29 ' } })
    expect([...container.querySelectorAll('li')].map(li => li.textContent)).toEqual(['Row 29'])
    expect(screen.queryByRole('button', { name: /Show all/ })).toBeNull()
  })

  it('keeps the query but folds Show all after the group is drawn again', () => {
    const first = draw()
    fireEvent.click(screen.getByRole('button', { name: 'Show all 30' }))
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'row' } })
    expect(first.container.querySelectorAll('li')).toHaveLength(30)
    first.unmount()
    const { container } = draw()
    expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('row')
    expect(container.querySelectorAll('li')).toHaveLength(10)
    expect(screen.getByRole('button', { name: 'Show all 30' })).toBeTruthy()
  })

  it('says so when nothing matches', () => {
    draw()
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'zzz' } })
    expect(screen.getByText('No match')).toBeTruthy()
  })

  it('draws a group of n rows or fewer with no search and no footer', () => {
    const { container } = draw(30)
    expect(container.querySelectorAll('li')).toHaveLength(30)
    expect(screen.queryByRole('searchbox')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })
})
