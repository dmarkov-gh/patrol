import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { href, PanelContext } from '../../sdk'
import { SubscriptionList, subscriptionOrder, SubscriptionsPage } from './subscriptions'

import type { SubscriptionPage, SubscriptionRow } from '../../sdk'

const fetched = vi.hoisted(() => vi.fn())
const recordMock = vi.hoisted(() => vi.fn())
const runMock = vi.hoisted(() => vi.fn())

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getSubscriptionWindow: fetched,
  getRecord: recordMock,
  run: runMock,
}))

const NOW = 1_700_000_000

const sub = (s: Partial<SubscriptionRow> & { id: number }): SubscriptionRow => ({
  subscriber: 'steward',
  filter: 'job.failed match job=bus',
  state: 'open',
  standing: true,
  fixed: false,
  created: NOW - 3600,
  fired_count: 4,
  last_fired_at: NOW - 120,
  failures: 0,
  ...s,
})

const open = sub({ id: 1 })
const fixed = sub({ id: 2, fixed: true })
const failedRow = sub({ id: 3, state: 'failed', reason: 'boom', failures: 5, closed_at: NOW - 300 })
const closed = sub({ id: 4, state: 'cancelled', reason: 'cancelled', closed_at: NOW - 600, standing: false })

const line = (id: number): HTMLElement => {
  const el = document.getElementById('subscription-' + id)
  if (!el) throw new Error('no row ' + id)
  return el
}
const labels = (id: number) =>
  within(line(id))
    .queryAllByRole('button')
    .map(b => b.textContent)
    .filter(t => t && t !== 'Details')

const many = (n: number) => Array.from({ length: n }, (_, i) => sub({ id: 100 + i }))

const WINDOW = 30

// The server's window of `rows`: the newest WINDOW by id below the cursor, with the total and the counts of all of them.
const serve = (rows: () => SubscriptionRow[]) => (before: string) => {
  const all = rows()
  const sorted = [...all].sort(subscriptionOrder.newest)
  const from = before ? sorted.findIndex(r => subscriptionOrder.cursor(r) === before) + 1 : 0
  const entries = sorted.slice(from, from + WINDOW)
  const next = from + WINDOW < sorted.length ? subscriptionOrder.cursor(entries[entries.length - 1]) : undefined
  const failed = all.filter(s => s.state === 'failed').length
  const opened = all.filter(s => s.state === 'open').length
  const page: SubscriptionPage = {
    entries,
    total: all.length,
    before: next,
    window: WINDOW,
    counts: { failed, open: opened, closed: all.length - failed - opened },
  }
  return Promise.resolve(page)
}

beforeEach(() => {
  localStorage.clear()
  fetched.mockReset()
  runMock.mockReset()
  runMock.mockResolvedValue(true)
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('SubscriptionList', () => {
  it('reads the owner, the filter in mono, the deliveries and the failures of each row', () => {
    render(<SubscriptionList rows={[open, failedRow]} />)

    expect(line(1).textContent).toContain('steward')
    expect(line(1).textContent).toContain('standing')
    expect(screen.getAllByText('job.failed match job=bus')[0].className).toContain('font-mono')
    expect(line(1).textContent).toContain('fired 4')
    expect(line(1).textContent).not.toContain('failures')
    expect(line(3).textContent).toContain('5 failures')
  })

  it('gives Cancel only to an open row that is not fixed, and Retry to a failed one', () => {
    render(<SubscriptionList rows={[open, fixed, failedRow, closed]} />)

    expect(labels(1)).toEqual(['Cancel'])
    expect(labels(2)).toEqual([])
    expect(labels(3)).toEqual(['Retry'])
    expect(labels(4)).toEqual([])
  })

  it('lists Retry first in the ⋯ menu of a failed row, then Cancel', async () => {
    render(<SubscriptionList rows={[failedRow]} />)

    fireEvent.pointerDown(within(line(3)).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect([...(await screen.findByRole('menu')).children].map(i => i.textContent)).toEqual(['Retry', 'Cancel'])
  })

  it('gives an open row with only Cancel no ⋯', () => {
    render(<SubscriptionList rows={[open]} />)

    expect(within(line(1)).queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('runs Cancel and Retry on the row', async () => {
    render(<SubscriptionList rows={[open, failedRow]} />)

    fireEvent.click(within(line(1)).getByRole('button', { name: /Cancel/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('subscription-cancel', { id: 1 }))
    fireEvent.click(within(line(3)).getByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('subscription-retry', { id: 3 }))
  })

  it('shows the reason a closed or failed row ended with, and none on an open one', () => {
    render(<SubscriptionList rows={[open, failedRow, closed]} />)

    expect(line(3).textContent).toContain('boom')
    expect(line(4).textContent).toContain('cancelled')
    expect(line(1).textContent).not.toContain('boom')
  })

  it('stacks the end column right-aligned: the state over the button and ⋯', () => {
    render(<SubscriptionList rows={[open, failedRow]} />)

    const column = (id: number) => line(id).querySelector('.z-10 > .whitespace-nowrap')
    expect(column(1)?.className).toContain('flex-col')
    expect(column(1)?.className).toContain('items-end')

    const parts = (id: number) => [...(column(id)?.children ?? [])]
    expect(parts(1).map(c => c.textContent)).toEqual(['open', 'Cancel'])
    expect(parts(3).map(c => c.textContent)).toEqual(['failed', 'Retry'])
  })

  it('draws the rows it is given and the control under them', () => {
    render(<SubscriptionList rows={many(3)} more={<button type="button">Show more 2</button>} />)

    expect(document.querySelectorAll('[id^="subscription-"]')).toHaveLength(3)
    expect(screen.getByText('Show more 2')).toBeTruthy()
  })

  it('shows text and detail: the row shows its text, Details lists every field and each firing with links', () => {
    const text = 'Issue #1354 settled; update its plan items.'
    const firings: SubscriptionRow['firings'] = [
      {
        delivery: 8151,
        at: NOW - 60,
        state: 'delivered',
        event: { kind: 'event', id: 274919, label: 'item.state', item: 1354, item_kind: 'issue' },
      },
      { delivery: 8100, at: NOW - 900, state: 'cancelled' },
    ]
    const full = sub({
      id: 9,
      kind: 'item.state',
      item: 1354,
      task: 'KEY-1',
      match: { state: ['done', 'wontfix'] },
      delay: '30s',
      expires_at: NOW + 3600,
      text,
      fired_count: 25,
      firings,
    })
    const all = sub({ id: 10, fired_count: 2, firings })
    render(<SubscriptionList rows={[full, all, open]} />)

    expect(screen.getByText(text).getAttribute('title')).toBe(text)
    expect(screen.getByText(text).className).toContain('line-clamp-2')
    expect(line(9).textContent).not.toContain('D8151')

    fireEvent.click(within(line(9)).getByRole('button', { name: 'Details' }))
    fireEvent.click(within(line(9)).getByRole('button', { name: /Fields/ }))

    const keys = () =>
      within(line(9))
        .getAllByRole('term')
        .map(d => d.textContent)
    expect(keys()).toEqual([
      'subscriber',
      'kind',
      'item',
      'task',
      'match',
      'delay',
      'expires_at',
      'standing',
      'fixed',
      'state',
      'created',
      'fired_count',
      'last_fired_at',
      'failures',
      'text',
    ])
    fireEvent.click(within(line(9)).getByRole('button', { name: 'Show empty 4' }))
    expect(keys()).toHaveLength(19)
    expect(keys().slice(-4)).toEqual(['at', 'due', 'reason', 'closed_at'])

    const delivery = within(line(9)).getByRole('link', { name: 'D8151' })
    expect(delivery.getAttribute('href')).toBe(href('patrol', 'record', 'delivery', '8151'))
    const event = within(line(9)).getByRole('link', { name: 'E274919' })
    expect(event.getAttribute('href')).toBe(href('patrol', 'record', 'event', '274919'))
    expect(within(line(9)).getByRole('link', { name: 'D8100' })).toBeTruthy()
    const head = within(line(9)).getByRole('link', { name: 'Firings, newest 2 of 25' })
    expect(head.getAttribute('href')).toBe(href('patrol', 'record', 'subscription', '9'))
    expect(within(line(9)).getAllByRole('link')).toHaveLength(4)

    fireEvent.click(within(line(9)).getByRole('button', { name: 'Hide' }))
    expect(line(9).querySelector('dt')).toBeNull()

    fireEvent.click(within(line(10)).getByRole('button', { name: 'Details' }))
    expect(line(10).textContent).toContain('Firings, 2')
    expect(line(10).textContent).not.toContain('newest')
    expect(within(line(10)).queryByRole('link', { name: 'Firings, 2' })).toBeNull()
  })

  it('shows No firings and no link in the detail of a subscription that never fired', () => {
    render(<SubscriptionList rows={[sub({ id: 1, fired_count: 0 })]} />)

    fireEvent.click(within(line(1)).getByRole('button', { name: 'Details' }))
    expect(line(1).textContent).toContain('No firings')
    expect(within(line(1)).queryAllByRole('link')).toHaveLength(0)
  })

  it('says so when there is no subscription', () => {
    render(<SubscriptionList rows={[]} />)

    expect(screen.getByText('No subscriptions.')).toBeTruthy()
  })
})

describe('SubscriptionsPage', () => {
  it('reads the subscription window and lands a subscription-N anchor', async () => {
    const rows = many(35)
    fetched.mockImplementation(serve(() => rows))
    const first = render(<SubscriptionsPage />)

    expect(await screen.findByText('Show more 5')).toBeTruthy()
    expect(first.container.querySelectorAll('[id^="subscription-"]')).toHaveLength(30)
    expect(fetched.mock.calls[0][0]).toBe('')

    fireEvent.click(screen.getByText('Show more 5'))
    await waitFor(() => expect(first.container.querySelectorAll('[id^="subscription-"]')).toHaveLength(35))
    expect(fetched.mock.calls[1][0]).toBe('105:subscription:105')
    first.unmount()

    location.hash = '#/patrol/feature/bus/subscriptions#subscription-102'
    fetched.mockClear()
    render(<SubscriptionsPage />)
    await waitFor(() => expect(document.getElementById('subscription-102')).not.toBeNull())
    expect(fetched).toHaveBeenCalledTimes(2)
    cleanup()

    location.hash = '#/patrol/feature/bus/subscriptions#subscription-9999'
    render(<SubscriptionsPage />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/record/subscription/9999'))
    location.hash = ''
  })

  it('in a desk draws the record of an anchor outside the window beside the list, the address unchanged', async () => {
    fetched.mockImplementation(serve(() => many(3)))
    recordMock.mockResolvedValue({ table: 'subscription', id: '9999', owner: 'bus', fields: [], in: [] })
    const address = '#/patrol/feature/bus/subscriptions#subscription-9999'
    location.hash = address
    render(
      <PanelContext.Provider value={false}>
        <SubscriptionsPage desk={{ wide: false, end: <span>end</span> }} />
      </PanelContext.Provider>,
    )
    await waitFor(() => expect(document.getElementById('subscription-100')).not.toBeNull())
    await waitFor(() => expect(recordMock.mock.calls[0]?.slice(0, 2)).toEqual(['subscription', '9999']))
    expect(screen.getByText('end')).toBeTruthy()
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(location.hash).toBe(address)
    location.hash = ''
  })

  it('opens the first line with the title alone, the counts as chips under it', async () => {
    fetched.mockImplementation(serve(() => [open, fixed, failedRow, closed]))

    render(<SubscriptionsPage />)

    const title = await screen.findByRole('heading', { level: 1 })
    expect(title.textContent).toBe('Subscriptions')
    expect(title.parentElement?.textContent).toBe('Subscriptions')
    const meta = title.parentElement?.parentElement?.nextElementSibling
    expect([...(meta?.children ?? [])].map(c => c.textContent)).toEqual(['1 failed', '2 open', '1 closed in 1d'])
    expect(meta?.textContent).not.toContain('·')
  })

  it('shows a Skeleton and no rows until the first answer', () => {
    fetched.mockReturnValue(new Promise(() => {}))

    const { container } = render(<SubscriptionsPage />)

    expect(container.querySelector('.shimmer')).not.toBeNull()
    expect(container.querySelector('[id^="subscription-"]')).toBeNull()
    expect(screen.queryByText('No subscriptions.')).toBeNull()
  })

  it('shows a source error like the neighbouring rows', async () => {
    fetched.mockRejectedValue(new Error('boom'))

    render(<SubscriptionsPage />)

    const reason = await screen.findByText('boom', { exact: false })
    expect(reason.parentElement?.classList.contains('px-3')).toBe(true)
  })
})
