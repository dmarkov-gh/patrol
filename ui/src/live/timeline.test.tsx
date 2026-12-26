import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { director } from './director'
import { matches, merge, oldestSeq } from './journal'
import { Timeline } from './timeline'
import { PanelContext } from '../lib/route'
import { ListDetail } from '../ui/list-detail'

import type { Event } from '../api/journal'

const getJournal = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), getJournal }))

const ev = (seq: number, over: Partial<Event> = {}): Event => ({
  seq,
  at: 1000 + seq,
  kind: 'mr.changed',
  actor: 'patrol',
  task: 'K-1',
  ...over,
})

beforeEach(() => {
  localStorage.clear()
  location.hash = ''
  getJournal.mockReset()
  Element.prototype.scrollIntoView = vi.fn()
})
afterEach(() => {
  cleanup()
  director.reset()
})

describe('Timeline', () => {
  it('lists the loaded page newest first and adds an event as the director plays it', async () => {
    getJournal.mockResolvedValue([ev(1, { text: 'first' }), ev(2, { text: 'second', kind: 'future.kind' })])
    render(<Timeline filter={{ task: 'K-1' }} />)
    await waitFor(() => expect(screen.getByText('second')).toBeTruthy())
    const order = () => screen.getAllByText(/^(first|second|third)$/).map(e => e.textContent?.slice(7))
    expect(order()).toEqual(['second', 'first'])

    act(() => director.push(ev(3, { text: 'third', task: 'K-1' })))
    expect(order()).toEqual(['third', 'second', 'first'])
    act(() => director.push(ev(4, { text: 'other', task: 'K-2' })))
    expect(screen.queryByText('other')).toBeNull()
  })

  it('mounts fresh rows when the filter names another subject', () => {
    getJournal.mockResolvedValue([])
    const row = (key: string, ts: number) => ({ key, ts, seq: 0, run: '', family: 'all', node: <div>{key}</div> })
    const { rerender } = render(<Timeline filter={{ task: 'K-1' }} fixed={[]} extra={[row('c0', 1)]} />)
    const before = screen.getByText('c0')
    rerender(<Timeline filter={{ task: 'K-2' }} fixed={[]} extra={[row('c0', 1), row('c1', 2)]} />)
    expect(screen.getByText('c0')).not.toBe(before)
  })

  it('draws the actor of a row as a head', async () => {
    getJournal.mockResolvedValue([ev(1, { text: 'first' })])
    const { container } = render(<Timeline filter={{ task: 'K-1' }} />)
    await waitFor(() => expect(screen.getByText('first')).toBeTruthy())
    expect(container.querySelector('svg.critter')?.getAttribute('viewBox')).toBe('10 -4 44 44')
  })

  it('hides chatter until asked', async () => {
    getJournal.mockResolvedValue([])
    render(<Timeline filter={{ task: 'K-1' }} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    act(() => director.push(ev(5, { kind: 'session.busy', text: 'busy-line' })))
    expect(screen.queryByText('busy-line')).toBeNull()
    expect(getJournal.mock.calls[0][0].get('chatter')).toBe('0')
    fireEvent.click(screen.getByRole('button', { name: 'Chatter' }))
    expect(getJournal.mock.calls.at(-1)?.[0].get('chatter')).toBeNull()
  })

  it('loads older pages by the oldest seq it holds', async () => {
    const page = Array.from({ length: 10 }, (_, i) =>
      ev(100 + i, { task: 'K-9', text: 'row' + i, actor: i % 2 ? 'patrol' : 'steward' }),
    )
    getJournal.mockResolvedValueOnce(page).mockResolvedValue([])
    render(<Timeline filter={{ task: 'K-9' }} />)
    await waitFor(() => expect(screen.getAllByText(/^row\d+$/)).toHaveLength(10))
    expect(getJournal.mock.calls[0][0].get('limit')).toBe('10')
    fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
    await waitFor(() => expect(getJournal).toHaveBeenCalledTimes(2))
    expect(getJournal.mock.calls[1][0].get('before')).toBe('100')
  })

  it('windows journal and extra rows to 10 together, Show more opens loaded rows, then reads the next page', async () => {
    const page = Array.from({ length: 6 }, (_, i) =>
      ev(100 + i, { task: 'K-6', text: 'row' + i, actor: i % 2 ? 'patrol' : 'steward' }),
    )
    const extra = Array.from({ length: 8 }, (_, i) => ({
      key: 'x' + i,
      ts: 1200 + i,
      seq: 0,
      run: '',
      family: 'all',
      node: <div>card{i}</div>,
    }))
    getJournal.mockResolvedValueOnce(page).mockResolvedValue([])
    const { unmount } = render(<Timeline filter={{ task: 'K-6' }} extra={extra} />)
    await waitFor(() => expect(screen.getAllByText(/^row\d$/).length).toBeGreaterThan(0))
    expect(screen.getAllByText(/^(row|card)\d$/)).toHaveLength(10)
    expect(screen.getByRole('button', { name: 'Show more 4' }).hasAttribute('data-select-row')).toBe(true)
    unmount()
  })

  it('opens loaded rows first, then reads the next page, and holds back card rows older than the loaded events', async () => {
    const page = Array.from({ length: 10 }, (_, i) =>
      ev(100 + i, { task: 'K-3', text: 'row' + i, actor: i % 2 ? 'patrol' : 'steward' }),
    )
    const card = (i: number, ts: number) => ({
      key: 'x' + i,
      ts,
      seq: 0,
      run: '',
      family: 'all',
      node: <div>card{i}</div>,
    })
    const extra = [...Array.from({ length: 5 }, (_, i) => card(i, 1200 + i)), card(9, 500)]
    getJournal.mockResolvedValueOnce(page).mockResolvedValue([])
    render(<Timeline filter={{ task: 'K-3' }} extra={extra} />)
    await waitFor(() => expect(screen.getAllByText(/^(row|card)\d$/)).toHaveLength(10))
    fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
    expect(screen.getAllByText(/^(row|card)\d$/)).toHaveLength(15)
    expect(screen.queryByText('card9')).toBeNull()
    expect(getJournal).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
    await waitFor(() => expect(getJournal).toHaveBeenCalledTimes(2))
    expect(getJournal.mock.calls[1][0].get('before')).toBe('100')
    await waitFor(() => expect(screen.getByText('card9')).toBeTruthy())
  })

  it('keeps Show more while the journal has pages, though hide leaves fewer than 10 rows', async () => {
    const page = Array.from({ length: 10 }, (_, i) => ev(100 + i, { task: 'K-4', text: 'row' + i }))
    getJournal.mockResolvedValueOnce(page).mockResolvedValue([])
    render(<Timeline filter={{ task: 'K-4' }} hide={e => e.seq >= 103} />)
    await waitFor(() => expect(screen.getAllByText(/^row\d$/)).toHaveLength(3))
    fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
    await waitFor(() => expect(getJournal).toHaveBeenCalledTimes(2))
    expect(getJournal.mock.calls[1][0].get('before')).toBe('100')
  })

  it('queries by agent and plays only the live events of that agent', async () => {
    getJournal.mockResolvedValue([])
    render(<Timeline filter={{ agent: 'steward' }} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls[0][0].get('agent')).toBe('steward')

    act(() => director.push(ev(7, { text: 'mine', actor: 'steward', session: 'ask:steward:3' })))
    act(() => director.push(ev(8, { text: 'foreign', actor: 'foreman' })))
    expect(screen.getByText('mine')).toBeTruthy()
    expect(screen.queryByText('foreign')).toBeNull()
  })

  it('draws the recipients of an event', async () => {
    const withDeliveries = ev(1, {
      text: 'sent',
      deliveries: [
        { id: 11, recipient: 'KEY-1', channel: 'session', transport: 'delivered', attempts: 2 },
        { id: 12, recipient: 'steward', channel: 'run', transport: 'queued', attempts: 0 },
      ],
    })
    getJournal.mockResolvedValue([withDeliveries, ev(2, { text: 'plain', actor: 'steward' })])
    render(<Timeline filter={{}} />)
    await waitFor(() => expect(screen.getByText('sent')).toBeTruthy())
    expect(screen.getByText(/^→\s+KEY-1 · delivered · 2 attempts$/)).toBeTruthy()
    expect(screen.getByText(/^→\s+steward · queued$/)).toBeTruthy()
    expect(screen.getAllByText(/^→/)).toHaveLength(2)
    expect(screen.getByRole('link', { name: 'D11' }).getAttribute('href')).toBe(
      '#/patrol/feature/bus/deliveries#delivery-11',
    )
  })

  it('shows an event in a peek card on focus and links the line to its record page', async () => {
    getJournal.mockResolvedValue([
      ev(1, {
        text: 'sent',
        item: 7,
        payload: { why: 'because' },
        deliveries: [{ id: 11, recipient: 'KEY-1', channel: 'session', transport: 'delivered', attempts: 0 }],
      }),
    ])
    render(<Timeline filter={{ session: 's-peek' }} />)
    const line = await screen.findByRole('link', { name: /sent$/ })
    expect(line.getAttribute('href')).toBe('#/patrol/record/event/1')
    expect(document.querySelector('[aria-expanded]')).toBeNull()
    expect(screen.queryByRole('tooltip')).toBeNull()

    act(() => line.focus())
    const card = await screen.findByRole('tooltip')
    expect(card.textContent).toContain('"why": "because"')
    expect(within(card).getByRole('link', { name: 'item 7' }).getAttribute('href')).toBe('#/patrol/record/item/7')
    expect(within(card).getByRole('link', { name: 'task K-1' }).getAttribute('href')).toBe('#/task/K-1')
    expect(within(card).getByRole('link', { name: 'D11' }).getAttribute('href')).toBe(
      '#/patrol/feature/bus/deliveries#delivery-11',
    )
  })

  it('shows an event-SEQ anchor row, behind a fold, scrolled to', async () => {
    const same = Array.from({ length: 8 }, (_, i) => ev(i + 1, { text: 'same' + (i + 1) }))
    getJournal.mockResolvedValue(same)
    location.hash = '#/patrol/feature/events/events#event-2'
    const folded = render(<Timeline filter={{ session: 's-fold' }} />)
    await waitFor(() => expect(document.getElementById('event-2')).not.toBeNull())
    expect(screen.getByRole('link', { name: /same2$/ }).closest('#event-2')).toBeTruthy()
    expect(document.getElementById('event-8')).not.toBeNull()
    await waitFor(() => expect(Element.prototype.scrollIntoView).toHaveBeenCalled())
    folded.unmount()

    localStorage.clear()
    const many = Array.from({ length: 10 }, (_, i) =>
      ev(i + 1, { text: 'many' + (i + 1), actor: i % 2 ? 'patrol' : 'steward' }),
    )
    getJournal.mockResolvedValue(many)
    location.hash = '#/patrol/feature/events/events#event-3'
    render(<Timeline filter={{ session: 's-cap' }} />)
    await waitFor(() => expect(document.getElementById('event-3')).not.toBeNull())
    expect(screen.getByRole('link', { name: /many3$/ }).closest('#event-3')).toBeTruthy()
    expect(document.querySelector('[aria-expanded="true"]')).toBeNull()
  })

  it('an event-SEQ anchor older than the window is reached and flashed, else opens its record', async () => {
    const page = Array.from({ length: 10 }, (_, i) => ev(100 + i, { task: 'K-8', text: 'new' + i }))
    const older = Array.from({ length: 40 }, (_, i) => ev(60 + i, { task: 'K-8', text: 'old' + i }))
    getJournal.mockResolvedValueOnce(page).mockResolvedValueOnce(older)
    location.hash = '#/patrol/feature/events/events#event-65'
    const first = render(<Timeline filter={{ task: 'K-8' }} />)
    await waitFor(() => expect(document.getElementById('event-65')).not.toBeNull())
    const reach = getJournal.mock.calls[1][0]
    expect([reach.get('after'), reach.get('before'), reach.get('limit')]).toEqual(['64', '100', '500'])
    first.unmount()

    getJournal.mockReset()
    getJournal
      .mockResolvedValueOnce(Array.from({ length: 10 }, (_, i) => ev(300 + i, { task: 'K-7' })))
      .mockResolvedValue([])
    location.hash = '#/patrol/feature/events/events#event-210'
    render(<Timeline filter={{ task: 'K-7' }} />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/record/event/210'))
  })

  it('sends an event-SEQ anchor outside the loaded page to the record route', async () => {
    getJournal.mockResolvedValue([ev(1, { text: 'here' })])
    location.hash = '#/patrol/feature/events/events#event-999'
    render(<Timeline filter={{ session: 's-gone' }} />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/record/event/999'))
  })

  it('in a desk cuts only the text of an event and keeps the address of a missed anchor', async () => {
    getJournal.mockResolvedValue([ev(1, { text: 'long text', item: 7, task: undefined })])
    const address = '#/patrol/feature/events/events#event-999'
    location.hash = address
    render(
      <PanelContext.Provider value={false}>
        <Timeline
          filter={{ session: 's-desk' }}
          frame={list => (
            <ListDetail detail={a => <p>record {a}</p>} desk={{ wide: false }}>
              {list}
            </ListDetail>
          )}
        />
      </PanelContext.Provider>,
    )
    const line = await screen.findByRole('link', { name: /long text$/ })
    const clamped = line.closest('.line-clamp-2')
    expect(clamped).toBeTruthy()
    const ref = screen.getByText('#7')
    const age = document.querySelector('#event-1 time')
    expect(clamped?.contains(ref)).toBe(false)
    expect(clamped?.querySelector('time')).toBeNull()
    expect([ref.className, age?.className]).toEqual([
      expect.stringContaining('truncate'),
      expect.stringContaining('whitespace-nowrap'),
    ])
    expect(ref.parentElement).toBe(age?.parentElement)
    expect(ref.parentElement?.className).toContain('flex-wrap')
    expect(screen.getByText('record event-999')).toBeTruthy()
    await act(async () => {})
    expect(location.hash).toBe(address)
  })

  it('leaves an anchor that names no event alone', async () => {
    getJournal.mockResolvedValue([ev(1, { text: 'here' })])
    location.hash = '#/tasks#mr-7'
    render(<Timeline filter={{ session: 's-other' }} />)
    await screen.findByText('here')
    expect(location.hash).toBe('#/tasks#mr-7')
    expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled()
  })

  it('draws an event on one line', () => {
    const events = [ev(1, { text: 'sent', actor: 'steward', task: undefined })]
    render(<Timeline filter={{}} fixed={events} />)
    const block = screen.getByText('sent').closest('div')
    expect(block?.className).toContain('text-12')
    expect(block?.textContent).toContain('steward')
    expect(block?.textContent).not.toContain('mr.changed')
    expect(block?.querySelector('time, [data-age], span.text-faint')).toBeTruthy()
    expect(screen.getByTitle('mr.changed')).toBeTruthy()
  })

  it('draws Chatter as an icon-only toggle', async () => {
    getJournal.mockResolvedValue([])
    render(<Timeline filter={{}} />)
    const icon = screen.getByRole('button', { name: 'Chatter' })
    expect(icon.textContent).toBe('')
    expect(icon.getAttribute('aria-pressed')).toBe('false')
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls.at(-1)?.[0].get('chatter')).toBe('0')
    fireEvent.click(icon)
    expect(icon.getAttribute('aria-pressed')).toBe('true')
    expect(getJournal.mock.calls.at(-1)?.[0].get('chatter')).toBeNull()
  })

  it('bar stays one line: no wrap, every control in one nowrap container', () => {
    getJournal.mockResolvedValue([])
    render(<Timeline filter={{}} families="t:fam" filters={<button type="button">Agent</button>} />)
    const bar = screen.getByRole('button', { name: 'Chatter' }).closest('div')
    expect(bar?.className).not.toContain('flex-wrap')
    expect(bar?.className).toContain('flex-nowrap')
    for (const name of ['All', 'Agent', 'Chatter']) {
      expect(bar?.contains(screen.getByRole('button', { name: new RegExp(name) }))).toBe(true)
    }
  })

  it('reloads the newest page on the refresh interval without the loading state', async () => {
    const page = (transport: string) =>
      Array.from({ length: 10 }, (_, i) =>
        ev(300 + i, {
          task: 'K-5',
          text: 'row' + i,
          actor: i % 2 ? 'patrol' : 'steward',
          deliveries: i === 9 ? [{ id: 9, recipient: 'KEY-1', channel: 'session', transport, attempts: 0 }] : undefined,
        }),
      )
    getJournal.mockResolvedValueOnce(page('queued')).mockResolvedValue(page('delivered'))
    render(<Timeline filter={{ task: 'K-5' }} refresh={20} />)
    await waitFor(() => expect(screen.getAllByText(/^row\d+$/)).toHaveLength(10))
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Show more' }).disabled).toBe(false)

    await waitFor(() => expect(screen.getByText(/^→\s+KEY-1 · delivered$/)).toBeTruthy())
    expect(getJournal.mock.calls.length).toBeGreaterThan(1)
    expect(getJournal.mock.calls.every(c => !c[0].get('before'))).toBe(true)
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Show more' }).disabled).toBe(false)
  })
})

describe('matches by agent', () => {
  it('keeps the agent actor whatever its session and drops other actors', () => {
    expect(matches({ agent: 'steward' }, ev(1, { actor: 'steward', session: 'ask:steward:1' }), true)).toBe(true)
    expect(matches({ agent: 'steward' }, ev(2, { actor: 'steward', session: 'item:12:steward:1' }), true)).toBe(true)
    expect(matches({ agent: 'steward' }, ev(3, { actor: 'patrol' }), true)).toBe(false)
    expect(matches({ agent: 'steward' }, ev(4, { actor: 'stewardess' }), true)).toBe(false)
  })
})

describe('merge', () => {
  const delivered = [{ id: 1, recipient: 'KEY-1', channel: 'session', transport: 'delivered', attempts: 1 }]

  it('keeps the deliveries a copy without them lacks', () => {
    const out = merge([ev(1, { deliveries: delivered })], [ev(1, { text: 'live' })])
    expect(out).toHaveLength(1)
    expect(out[0].text).toBe('live')
    expect(out[0].deliveries).toEqual(delivered)
  })

  it('replaces them with a newer list', () => {
    const newer = [{ id: 1, recipient: 'KEY-1', channel: 'session', transport: 'failed', attempts: 3 }]
    expect(merge([ev(1, { deliveries: delivered })], [ev(1, { deliveries: newer })])[0].deliveries).toEqual(newer)
  })

  it('orders a call row, whose seq is negative, by time between journal rows', () => {
    const call = ev(-5, { at: 1002, kind: 'call.allowed' })
    expect(merge([ev(1), ev(3)], [call]).map(e => e.seq)).toEqual([3, -5, 1])
  })
})

describe('oldestSeq', () => {
  it('is the lowest journal seq, never a call row, 0 for none', () => {
    expect(oldestSeq([ev(7), ev(-9), ev(4), ev(-3)])).toBe(4)
    expect(oldestSeq([ev(-9)])).toBe(0)
    expect(oldestSeq([])).toBe(0)
  })
})
