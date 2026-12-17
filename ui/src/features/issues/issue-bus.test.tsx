import { cleanup, fireEvent, render, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { IssueBus } from './issue-bus'

import type { DeliveryRow, SubscriptionRow } from '../../sdk'

const served = vi.hoisted((): { deliveries: DeliveryRow[]; subs: SubscriptionRow[] } => ({ deliveries: [], subs: [] }))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getDeliveries: () => Promise.resolve(served.deliveries),
  getSubscriptions: () => Promise.resolve(served.subs),
}))

const delivery = (id: number, state: string, at: number): DeliveryRow => ({
  id,
  recipient: 'coder',
  member: 'coder',
  channel: 'run',
  transport: state,
  sender: 'steward',
  body: '',
  at,
  attempts: 0,
  limit: 3,
  stuck: false,
  kind: 'message',
  state,
  history: [],
})

const sub = (id: number, state: string, created: number): SubscriptionRow => ({
  id,
  subscriber: 'steward',
  filter: 'item.settled item 7',
  state,
  standing: false,
  fixed: false,
  created,
  fired_count: 0,
  failures: 0,
})

afterEach(() => {
  cleanup()
  served.deliveries = []
  served.subs = []
})

describe('IssueBus', () => {
  it('lists open rows with record links first and settled ones behind Show more', async () => {
    served.deliveries = [delivery(4, 'read', 300), delivery(5, 'queued', 100)]
    served.subs = [sub(8, 'open', 200), sub(9, 'fired', 400)]
    const { container, findByText, getByText, queryByText } = render(<IssueBus id={7} />)
    await findByText('Show more 2')
    const ids = [...container.querySelectorAll('a')].map(a => a.textContent)
    expect(ids).toEqual(['S8', 'D5'])
    expect(queryByText('D4')).toBeNull()
    fireEvent.click(getByText('Show more 2'))
    await waitFor(() => expect(getByText('D4')).toBeTruthy())
    expect(getByText('S9').closest('a')?.getAttribute('href')).toContain('subscription')
  })

  it('draws a lone settled row without Show more', async () => {
    served.deliveries = [delivery(4, 'read', 300), delivery(5, 'queued', 100)]
    const { container, findByText, queryByText } = render(<IssueBus id={7} />)
    await findByText('D4')
    expect(container.querySelectorAll('#issue-bus li')).toHaveLength(2)
    expect(queryByText(/Show more/)).toBeNull()
  })

  it('draws rows as list items under a section with no fold button', async () => {
    served.subs = [sub(8, 'open', 200)]
    const { container, findByText } = render(<IssueBus id={7} />)
    await findByText('S8')
    expect(container.querySelectorAll('#issue-bus li')).toHaveLength(1)
    expect(container.querySelector('#issue-bus button[aria-expanded]')).toBeNull()
  })

  it('wraps a long what whole instead of truncating it', async () => {
    served.subs = [{ ...sub(8, 'open', 200), filter: 'item.state item 41 to=' + 'x'.repeat(120) }]
    const { container, findByText } = render(<IssueBus id={7} />)
    await findByText('S8')
    const [what] = [...container.querySelectorAll('#issue-bus li div')].filter(
      d => !d.querySelector('div') && d.textContent?.includes('to=xxx'),
    )
    expect(what?.textContent).toContain('x'.repeat(120))
    expect(what?.className).not.toContain('truncate')
  })

  it('renders nothing without rows', async () => {
    const { container } = render(<IssueBus id={7} />)
    await Promise.resolve()
    expect(container.textContent).toBe('')
  })
})
