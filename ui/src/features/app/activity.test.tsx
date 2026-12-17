import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { director } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { Activity, ActivityNav, ActivityView, ActivityWidget } from './activity'

import type { DeliveryRow, SubscriptionRow } from '../../sdk'

const getDeliveries = vi.hoisted(() => vi.fn())
const getSubscriptions = vi.hoisted(() => vi.fn())
const getJournal = vi.hoisted(() => vi.fn())

const folds = vi.hoisted(() => ({ open: true }))
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(folds.open) }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getDeliveries,
  getSubscriptions,
  getJournal,
}))

const delivery = (id: number, stuck = false, transport = 'queued'): DeliveryRow => ({
  id,
  source: 'delivery',
  recipient: 'KEY-' + id,
  member: 'planner',
  channel: 'session',
  transport,
  kind: 'message',
  state: transport,
  sender: 'patrol',
  body: 'body ' + id,
  at: 1_700_000_000,
  attempts: 0,
  limit: 3,
  stuck,
  history: [],
})

const subscription = (id: number, state: string): SubscriptionRow => ({
  id,
  subscriber: 'steward',
  filter: 'job.failed',
  state,
  standing: true,
  fixed: false,
  created: 1_700_000_000,
  fired_count: 0,
  failures: 0,
})

beforeEach(() => {
  folds.open = true
  localStorage.clear()
  getDeliveries.mockReset()
  getSubscriptions.mockReset()
  getJournal.mockReset()
  getDeliveries.mockResolvedValue([])
  getSubscriptions.mockResolvedValue([])
  getJournal.mockResolvedValue([])
})
afterEach(() => {
  cleanup()
  director.reset()
})

describe('Activity', () => {
  it('draws the three link lines and no tabs or journal', async () => {
    render(<Activity />)

    expect(screen.getAllByRole('link').map(a => a.textContent)).toEqual(['Deliveries', 'Subscriptions', 'Events'])
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(screen.queryByRole('tab')).toBeNull()
    await waitFor(() => expect(getDeliveries).toHaveBeenCalled())
    expect(getJournal).not.toHaveBeenCalled()
  })

  it('leads to the Deliveries, Subscriptions and Events pages with the counts above zero', async () => {
    getDeliveries.mockResolvedValue([
      delivery(1, true),
      delivery(2, false, 'delivered'),
      delivery(3, false, 'delivered'),
      delivery(4),
    ])
    getSubscriptions.mockResolvedValue([subscription(1, 'failed'), subscription(2, 'open'), subscription(3, 'fired')])
    render(<Activity />)

    const deliveries = screen.getByRole('link', { name: /^Deliveries/ })
    const subscriptions = screen.getByRole('link', { name: /^Subscriptions/ })
    await waitFor(() => expect(deliveries.textContent).toContain('1 stuck'))
    expect(deliveries.textContent).toBe('Deliveries·1 stuck·4 open·2 in work')
    expect(deliveries.getAttribute('href')).toBe('#/patrol/feature/bus/deliveries')
    expect(subscriptions.textContent).toBe('Subscriptions·1 failed·1 open')
    expect(subscriptions.getAttribute('href')).toBe('#/patrol/feature/bus/subscriptions')
    const events = screen.getByRole('link', { name: /^Events/ })
    expect(events.textContent).toBe('Events')
    expect(events.getAttribute('href')).toBe('#/patrol/feature/events/events')
  })

  it('leaves a zero count out of a link line', async () => {
    getDeliveries.mockResolvedValue([delivery(1)])
    render(<Activity />)

    const line = screen.getByRole('link', { name: /^Deliveries/ })
    await waitFor(() => expect(line.textContent).toContain('1 open'))
    expect(line.textContent).not.toContain('stuck')
    expect(line.textContent).not.toContain('in work')
  })

  it('counts a stuck delivery handed to a session as stuck, not in work', async () => {
    getDeliveries.mockResolvedValue([delivery(1, true, 'delivered')])
    render(<Activity />)

    const line = screen.getByRole('link', { name: /^Deliveries/ })
    await waitFor(() => expect(line.textContent).toContain('1 stuck'))
    expect(line.textContent).not.toContain('in work')
  })

  it('shows the head while the section is folded', async () => {
    folds.open = false
    getDeliveries.mockResolvedValue([delivery(1, false, 'delivered')])
    render(<Activity />)

    const head = screen.getByRole('heading', { name: /Activity/ })
    await waitFor(() => expect(head.textContent).toContain('1 in work'))
    expect(screen.queryByRole('link', { name: /^Deliveries/ })).toBeNull()
  })
})

describe('ActivityView', () => {
  it('draws the link lines on the counts it is given and polls nothing', () => {
    render(
      <ActivityView
        deliveries={[delivery(1, true), delivery(2, false, 'delivered')]}
        subscriptions={[subscription(1, 'open')]}
        id="kit-a"
        fixed
      />,
    )

    expect(screen.getByRole('link', { name: /^Deliveries/ }).textContent).toBe('Deliveries·1 stuck·2 open·1 in work')
    expect(screen.getByRole('link', { name: /^Subscriptions/ }).textContent).toBe('Subscriptions·1 open')
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(getDeliveries).not.toHaveBeenCalled()
    expect(getSubscriptions).not.toHaveBeenCalled()
    expect(localStorage.getItem('patrol:fold:patrol-activity')).toBeNull()
    expect(document.getElementById('kit-a')).not.toBeNull()
  })
})

describe('Activity polling', () => {
  it('asks for the open deliveries only and for the subscriptions', async () => {
    getDeliveries.mockResolvedValue([delivery(7, true)])
    render(<Activity />)

    await waitFor(() => expect(screen.getByRole('link', { name: /^Deliveries/ }).textContent).toContain('1 stuck'))
    expect(getDeliveries.mock.calls[0][0]).toEqual({})
    expect(getSubscriptions).toHaveBeenCalled()
  })
})

describe('the count', () => {
  it('reads N in work and K stuck in the Activity head and in the ActivityNav head', async () => {
    getDeliveries.mockResolvedValue([
      delivery(1, true),
      delivery(2, true),
      delivery(3, false, 'delivered'),
      delivery(4),
    ])
    render(
      <>
        <Activity />
        <ActivityNav />
      </>,
    )

    const [head, nav] = screen.getAllByRole('heading', { name: /Activity/ })
    await waitFor(() => expect(head.textContent).toContain('1 in work · 2 stuck'))
    await waitFor(() => expect(nav.textContent).toContain('1 in work · 2 stuck'))
    expect(head.textContent).not.toContain('open')
    expect(head.querySelector('.t-fail')?.textContent).toBe('2 stuck')
  })

  it('drops the stuck part when none is stuck, and reads 0 in work with nothing handed over', async () => {
    getDeliveries.mockResolvedValue([delivery(1)])
    render(<ActivityNav />)

    const head = screen.getByRole('heading', { name: /Activity/ })
    await waitFor(() => expect(screen.getByRole('link', { name: /^Deliveries/ }).textContent).toContain('1 open'))
    expect(head.textContent).toContain('0 in work')
    expect(head.textContent).not.toContain('stuck')
  })
})

describe('ActivityNav', () => {
  it('has a head that neither links nor folds over a row per page with its counts', async () => {
    getDeliveries.mockResolvedValue([delivery(1, true), delivery(2, false, 'delivered')])
    getSubscriptions.mockResolvedValue([subscription(1, 'failed'), subscription(2, 'open')])
    render(<ActivityNav />)

    const row = (name: RegExp) => screen.getByRole('link', { name })
    await waitFor(() => expect(row(/^Deliveries/).textContent).toBe('Deliveries1 stuck · 2 open · 1 in work'))
    await waitFor(() => expect(row(/^Subscriptions/).textContent).toBe('Subscriptions1 failed · 1 open'))
    expect(row(/^Events/).textContent).toBe('Events')
    expect(screen.getAllByRole('link')).toHaveLength(3)
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByRole('heading', { name: /Activity/ }).closest('a')).toBeNull()
    expect(getDeliveries.mock.calls[0][0]).toEqual({})
  })
})

describe('ActivityWidget', () => {
  it('has the five link lines, no tabs and no open icon', () => {
    render(<ActivityWidget b={testBoard()} />)
    expect(screen.getByRole('link', { name: /^Instructions/ })).toBeTruthy()
    expect(screen.getByRole('link', { name: /^Critters/ })).toBeTruthy()
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(screen.getByRole('link', { name: /^Deliveries/ })).toBeTruthy()
    expect(screen.getByRole('link', { name: /^Subscriptions/ })).toBeTruthy()
    expect(screen.getByRole('link', { name: /^Events/ })).toBeTruthy()
    expect(screen.queryByLabelText('Open Activity')).toBeNull()
  })
})
