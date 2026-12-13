import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { setShownRows, shownRows } from '../lib/rows'
import {
  banterOrder,
  ShowMore,
  useShown,
  useWindow,
  type Order,
  type ReadWindow,
  type WindowPage,
} from './windowed-list'

import type { BanterEntry } from '../api/web'

afterEach(cleanup)

const WINDOW = 3

const entry = (id: number): BanterEntry => ({ key: 'comment:' + id, ts: id, kind: 'comment', id })

// A server of entries 1..n by id, newest first, WINDOW of them a page below the cursor.
function server(ids: number[]) {
  const read = vi.fn<ReadWindow>((before: string) => {
    const sorted = [...ids].sort((a, b) => b - a)
    const from = before ? sorted.findIndex(id => before === `${id}:comment:${id}`) + 1 : 0
    return Promise.resolve({
      entries: sorted.slice(from, from + WINDOW).map(entry),
      total: sorted.length,
      window: WINDOW,
    })
  })
  return { ids, read }
}

function List({
  stamp,
  read,
  want,
  beyond,
}: {
  stamp: string
  read: ReadWindow
  want?: (e: BanterEntry) => boolean
  beyond?: (e: BanterEntry) => boolean
}) {
  const w = useWindow({ scope: 'list', stamp, read, order: banterOrder, want, beyond })
  return (
    <div>
      <ol>
        {w.entries.map(e => (
          <li key={e.key}>{e.id}</li>
        ))}
      </ol>
      <span data-testid="ready">{String(w.ready)}</span>
      <span data-testid="missed">{String(w.missed)}</span>
      <ShowMore hidden={w.hidden} busy={w.busy} onShow={w.more} />
    </div>
  )
}

const shown = () => [...document.querySelectorAll('li')].map(li => Number(li.textContent))

describe('useWindow', () => {
  it('shows the newest window with Show more for the rest', async () => {
    const s = server([1, 2, 3, 4, 5])
    render(<List stamp="a" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([5, 4, 3]))
    expect(screen.getByRole('button', { name: 'Show more 2' })).toBeTruthy()
    expect(s.read).toHaveBeenCalledTimes(1)
  })

  it('pushes the oldest out when a new entry comes while the window is full', async () => {
    const s = server([1, 2, 3, 4, 5])
    const { rerender } = render(<List stamp="a" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([5, 4, 3]))
    s.ids.push(6)
    rerender(<List stamp="b" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([6, 5, 4]))
    expect(screen.getByRole('button', { name: 'Show more 3' })).toBeTruthy()
  })

  it('drops nothing after Show more until the page is left', async () => {
    const s = server([1, 2, 3, 4, 5])
    const { rerender, unmount } = render(<List stamp="a" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([5, 4, 3]))
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    await waitFor(() => expect(shown()).toEqual([5, 4, 3, 2, 1]))
    expect(s.read).toHaveBeenLastCalledWith('3:comment:3', expect.any(AbortSignal))
    expect(screen.queryByRole('button', { name: /Show more/ })).toBeNull()

    s.ids.push(6)
    rerender(<List stamp="b" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([6, 5, 4, 3, 2, 1]))

    unmount()
    render(<List stamp="b" read={s.read} />)
    await waitFor(() => expect(shown()).toEqual([6, 5, 4]))
  })

  it('reads pages down to the entry a link names', async () => {
    const s = server([1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
    render(<List stamp="a" read={s.read} want={e => e.id === 5} />)
    await waitFor(() => expect(shown()).toEqual([10, 9, 8, 7, 6, 5]))
    expect(s.read).toHaveBeenCalledTimes(2)
    expect(screen.getByTestId('ready').textContent).toBe('true')
  })

  it('stops at the end when the entry a link names never comes', async () => {
    const s = server([1, 2, 3, 4, 5])
    render(<List stamp="a" read={s.read} want={e => e.id === 99} />)
    await waitFor(() => expect(shown()).toEqual([5, 4, 3, 2, 1]))
    await waitFor(() => expect(screen.getByTestId('ready').textContent).toBe('true'))
    expect(s.read).toHaveBeenCalledTimes(2)
  })

  it('stops at an older entry than the one a link names and reports it missed', async () => {
    const s = server([1, 2, 3, 4, 6, 7, 8, 9, 10, 11])
    render(<List stamp="a" read={s.read} want={e => e.id === 5} beyond={e => e.id < 5} />)
    await waitFor(() => expect(screen.getByTestId('missed').textContent).toBe('true'))
    expect(shown()).toEqual([11, 10, 9, 8, 7, 6, 4, 3, 2])
    expect(s.read).toHaveBeenCalledTimes(3)
    expect(screen.getByTestId('ready').textContent).toBe('true')
  })

  it('reports a link missed at the end of the pages and not while it is found', async () => {
    const s = server([1, 2, 3, 4, 5])
    const { unmount } = render(<List stamp="a" read={s.read} want={e => e.id === 99} />)
    await waitFor(() => expect(screen.getByTestId('missed').textContent).toBe('true'))
    unmount()
    render(<List stamp="a" read={s.read} want={e => e.id === 2} />)
    await waitFor(() => expect(screen.getByTestId('ready').textContent).toBe('true'))
    expect(screen.getByTestId('missed').textContent).toBe('false')
  })

  it('a first-page re-read drops a held entry the page no longer has', async () => {
    type Row = { id: number; at: number }
    const order: Order<Row> = {
      key: r => String(r.id),
      cursor: r => `${r.at}:${r.id}`,
      newest: (a, b) => b.at - a.at,
    }
    let rows: Row[] = [1, 2, 3, 4, 5].map(id => ({ id, at: id }))
    const read: ReadWindow<Row> = before => {
      const sorted = [...rows].sort(order.newest)
      const from = before ? sorted.findIndex(r => order.cursor(r) === before) + 1 : 0
      const page: WindowPage<Row> = { entries: sorted.slice(from, from + WINDOW), total: sorted.length, window: WINDOW }
      return Promise.resolve(page)
    }
    function Rows({ stamp }: { stamp: string }) {
      const w = useWindow({ scope: 'rows', stamp, read, order })
      return (
        <div>
          <ol>
            {w.entries.map(r => (
              <li key={r.id}>{r.id}</li>
            ))}
          </ol>
          <ShowMore hidden={w.hidden} busy={w.busy} onShow={w.more} />
        </div>
      )
    }
    const { rerender } = render(<Rows stamp="a" />)
    await waitFor(() => expect(shown()).toEqual([5, 4, 3]))
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    await waitFor(() => expect(shown()).toEqual([5, 4, 3, 2, 1]))

    rows = rows.filter(r => r.id !== 4)
    rerender(<Rows stamp="b" />)
    await waitFor(() => expect(shown()).toEqual([5, 3, 2, 1]))
  })

  it('says ready only once the first page is in', async () => {
    const s = server([1, 2])
    render(<List stamp="a" read={s.read} />)
    expect(screen.getByTestId('ready').textContent).toBe('false')
    await waitFor(() => expect(screen.getByTestId('ready').textContent).toBe('true'))
  })
})

describe('useShown', () => {
  const SHOWN_ROWS = shownRows()
  const ROWS = Array.from({ length: 2 * SHOWN_ROWS + 1 }, (_, i) => i + 1)

  function Shown({ rows = ROWS }: { rows?: number[] }) {
    const { shown, hidden, more } = useShown(rows, (r, a) => a === 'row-' + r)
    return (
      <div>
        <ol>
          {shown.map(r => (
            <li key={r}>{r}</li>
          ))}
        </ol>
        <ShowMore hidden={hidden} onShow={more} />
      </div>
    )
  }

  afterEach(() => {
    location.hash = ''
  })

  it('draws a window of ten and adds ten on each Show more', () => {
    render(<Shown />)
    expect(screen.getAllByRole('listitem')).toHaveLength(SHOWN_ROWS)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 11' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(2 * SHOWN_ROWS)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(ROWS.length)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('draws as many rows as the window of the board', () => {
    setShownRows(3)
    try {
      render(<Shown rows={[1, 2, 3, 4, 5, 6, 7]} />)
      expect(screen.getAllByRole('listitem')).toHaveLength(3)
      fireEvent.click(screen.getByRole('button', { name: 'Show more 4' }))
      expect(screen.getAllByRole('listitem')).toHaveLength(6)
    } finally {
      setShownRows(SHOWN_ROWS)
    }
  })

  it('opens the window to a row an anchor names past it', () => {
    location.hash = '#/page#row-15'
    render(<Shown />)
    expect(screen.getAllByRole('listitem')).toHaveLength(15)
    expect(screen.getByRole('button', { name: 'Show more 6' })).toBeTruthy()
  })

  it('starts at the first window again on a new mount', () => {
    const first = render(<Shown />)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 11' }))
    first.unmount()
    render(<Shown />)
    expect(screen.getAllByRole('listitem')).toHaveLength(SHOWN_ROWS)
  })
})

describe('ShowMore', () => {
  it('says Show more with no count for a list of unknown size and draws nothing for none hidden', () => {
    const { rerender } = render(<ShowMore hidden onShow={() => {}} />)
    expect(screen.getByRole('button', { name: 'Show more' })).toBeTruthy()
    rerender(<ShowMore hidden={0} onShow={() => {}} />)
    expect(screen.queryByRole('button')).toBeNull()
  })
})
