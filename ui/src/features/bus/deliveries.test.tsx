import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../../sdk'
import { DeliveriesPage, deliveryOrder, DeliveryList } from './deliveries'

import type { DeliveryCounts, DeliveryPage, DeliveryRow } from '../../sdk'

const fetched = vi.hoisted(() => vi.fn())
const runMock = vi.hoisted(() => vi.fn())
const recordMock = vi.hoisted(() => vi.fn())

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getDeliveryWindow: fetched,
  getRecord: recordMock,
  run: runMock,
}))

const NOW = 1_700_000_000

const row = (d: Partial<DeliveryRow> & { id: number }): DeliveryRow => ({
  source: 'delivery',
  recipient: 'KEY-1',
  member: 'planner',
  channel: 'session',
  transport: 'delivered',
  kind: 'message',
  state: 'delivered',
  sender: 'patrol',
  body: 'pipeline passed',
  at: NOW - 120,
  attempts: 1,
  limit: 3,
  stuck: false,
  history: [
    { at: NOW - 120, state: 'queued', attempts: 0 },
    { at: NOW - 100, state: 'delivered', attempts: 0 },
    { at: NOW - 60, state: 'delivered', attempts: 1 },
  ],
  ...d,
})

const failed = row({ id: 3, transport: 'failed', state: 'failed', attempts: 3 })
const queued = row({
  id: 2,
  recipient: 'steward',
  transport: 'queued',
  state: 'queued',
  attempts: 0,
  at: NOW - 3600,
  history: [{ at: NOW - 3600, state: 'queued', attempts: 0 }],
})
const settled = row({ id: 5, transport: 'read', state: 'read' })
const cancelled = row({ id: 6, transport: 'read', state: 'cancelled', reason: 'cancelled', closed_by: 'user' })

const withRefs = row({
  id: 8,
  body: 'see the item\n\nitem 41',
  blocks: { text: { markdown: 'see the item' }, refs: [{ kind: 'item', id: '41' }] },
})

const many = (n: number) => Array.from({ length: n }, (_, i) => row({ id: 100 + i }))

// The head counts the server sends over a whole list.
function countsOf(rows: DeliveryRow[]): DeliveryCounts {
  const open = (d: DeliveryRow) => ['queued', 'delivered', 'running'].includes(d.state)
  const live = (d: DeliveryRow) => ['queued', 'delivered'].includes(d.state)
  const n = rows.filter(open).length
  return {
    stuck: rows.filter(d => d.stuck).length,
    failed: rows.filter(d => d.source === 'delivery' && d.state === 'failed').length,
    retrying: rows.filter(d => !d.stuck && live(d) && d.attempts > 0).length,
    open: n,
    settled: rows.length - n,
  }
}

const WINDOW = 30

// The server's windows of `rows`: the newest `size` below the cursor, with the total and the counts of all of them.
const serve =
  (rows: () => DeliveryRow[], size = WINDOW) =>
  (_f: unknown, before: string) => {
    const all = rows()
    const sorted = [...all].sort(deliveryOrder.newest)
    const from = before ? sorted.findIndex(r => deliveryOrder.cursor(r) === before) + 1 : 0
    const entries = sorted.slice(from, from + size)
    const next = from + size < sorted.length ? deliveryOrder.cursor(entries[entries.length - 1]) : undefined
    const page: DeliveryPage = { entries, total: all.length, before: next, window: size, counts: countsOf(all) }
    return Promise.resolve(page)
  }
const pageOf = (rows: DeliveryRow[]) => serve(() => rows)('', '')

const step = (d: Partial<DeliveryRow> & { id: number }) =>
  row({
    source: 'step',
    kind: 'step',
    channel: '',
    transport: '',
    recipient: 'item:7:coder:' + d.id,
    member: 'coder',
    body: 'code round 1 · item #7',
    state: 'running',
    session: 'item:7:coder:' + d.id,
    log: '/work/_items/7/steps/1-code-1.jsonl',
    attempts: 0,
    history: [{ at: NOW - 600, state: 'started', attempts: 0 }],
    ...d,
  })
const openStep = step({ id: 9 })
const endedStep = step({
  id: 8,
  state: 'clean',
  session: undefined,
  history: [
    { at: NOW - 900, state: 'started', attempts: 0 },
    { at: NOW - 300, state: 'ended', attempts: 0 },
  ],
})
const openRun = row({
  id: 4,
  source: 'run',
  kind: 'run',
  channel: '',
  transport: '',
  recipient: 'renovator',
  member: 'renovator',
  body: 'deep · interval',
  state: 'running',
  session: 'area:renovator:4',
  attempts: 0,
  history: [{ at: NOW - 180, state: 'started', attempts: 0 }],
})

const open = (id: number, source = 'delivery'): HTMLElement => {
  const el = document.getElementById(source + '-' + id)
  if (!el) throw new Error('no row ' + id)
  return el
}
const more = (id: number) => within(open(id)).getByRole('button', { name: 'More' })

beforeEach(() => {
  localStorage.clear()
  fetched.mockReset()
  recordMock.mockReset()
  runMock.mockReset()
  runMock.mockResolvedValue(true)
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  location.hash = ''
})

describe('DeliveryList', () => {
  it('reads from → to, the channel, kind, state, text and age of each delivery', () => {
    render(<DeliveryList rows={[row({ id: 1 }), queued]} />)

    expect(open(1).textContent).toContain('patrol → KEY-1')
    expect(open(1).textContent).toContain('session')
    expect(open(1).textContent).toContain('message')
    expect(open(1).textContent).toContain('delivered')
    expect(open(1).textContent).toContain('pipeline passed')
    expect(open(1).textContent).toContain('1/3')
    expect(open(2).textContent).toContain('patrol → steward')
    expect(open(2).textContent).toContain('0/3')
    expect(open(2).textContent).toContain('1h')
  })

  it('draws the body through its blocks: the text and the refs as links', () => {
    render(<DeliveryList rows={[withRefs]} />)

    expect(open(8).textContent).toContain('see the item')
    expect(within(open(8)).getByRole('link', { name: '#41' })).toBeTruthy()
  })

  it('shows every transition time, the attempt on the redelivery, as an age', () => {
    render(<DeliveryList rows={[row({ id: 1 })]} />)

    expect(screen.getByText('queued')).toBeTruthy()
    expect(screen.getAllByText('delivered', { exact: false }).length).toBeGreaterThan(1)
    expect(screen.getByText('delivered · attempt 1')).toBeTruthy()
    const times = [...open(1).querySelectorAll('time')].map(t => t.textContent)
    expect(times).toEqual(['2m', '1m', '1m'])
    expect(open(1).textContent).not.toMatch(/\d:\d|[AP]M|ago/)
  })

  it('shows the state in its tone and a stuck row’s attempts in fail', () => {
    const stuck = row({ id: 4, stuck: true, attempts: 3, transport: 'queued', state: 'queued' })
    render(<DeliveryList rows={[row({ id: 1 }), stuck, settled]} />)

    const toned = (id: number, tone: string) =>
      [...open(id).querySelectorAll('.t-' + tone)].map(e => e.textContent).filter(Boolean)
    expect(toned(1, 'work')).toEqual(['delivered'])
    expect(toned(4, 'fail')).toEqual(['3/3', 'queued'])
    expect(toned(5, 'done')).toEqual(['read'])
  })

  it('shows its due time on a queued row and the conversation beside the transport', () => {
    const due = row({ ...queued, id: 20, not_before: NOW + 15 * 3600 })
    const over = row({ ...queued, id: 21, not_before: NOW - 60 })
    const reply = row({ id: 22, kind: 'reply', conversation: 'open' })
    const unbound = row({ ...queued, id: 23, not_before: 2 ** 63 })
    render(<DeliveryList rows={[due, over, queued, reply, unbound]} />)

    expect(open(20).textContent).toContain('due in 15h')
    expect(open(21).textContent).not.toContain('due in')
    expect(open(2).textContent).not.toContain('due in')
    expect(open(23).textContent).not.toContain('due in')
    expect(within(open(22)).getByTitle(/waits for an answer/)).toBeTruthy()
    expect(open(22).textContent).toContain('reply · delivered · open')
  })

  it('folds a body instead of clipping it', () => {
    render(<DeliveryList rows={[row({ id: 30, body: 'scripts/patrol checks tasks' })]} />)

    const fold = open(30).querySelector('[data-fold]')
    expect(fold).not.toBeNull()
    expect(open(30).querySelector('.max-h-24')).toBeNull()
    expect(open(30).querySelector('.overflow-hidden')).toBeNull()
  })

  it('carries the full body in the title of the clamped text', () => {
    render(<DeliveryList rows={[row({ id: 1 })]} />)

    expect(screen.getByTitle('pipeline passed')).toBeTruthy()
  })

  it('gives each row one button by state: Retry on failed, Cancel on open, none on settled', () => {
    render(<DeliveryList rows={[failed, queued, row({ id: 1 }), settled, cancelled]} />)

    const buttons = (id: number) =>
      within(open(id))
        .getAllByRole('button')
        .map(b => b.textContent)
        .filter(Boolean)
    expect(buttons(3)).toEqual(['Retry'])
    expect(buttons(2)).toEqual(['Cancel'])
    expect(buttons(1)).toEqual(['Cancel'])
    expect(buttons(5)).toEqual([])
    expect(buttons(6)).toEqual([])
  })

  it('runs Retry and Cancel on the row', async () => {
    render(<DeliveryList rows={[failed, queued]} />)

    fireEvent.click(within(open(3)).getByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-retry', { id: 3 }))
    fireEvent.click(within(open(2)).getByRole('button', { name: /Cancel/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-cancel', { id: 2 }))
  })

  it('gives a user message Read, a user question no button and no user row Cancel', async () => {
    const message = row({ id: 11, recipient: 'user', channel: 'note' })
    const question = row({ id: 12, recipient: 'user', channel: 'note', kind: 'question', conversation: 'open' })
    const failedMessage = row({ id: 13, recipient: 'user', channel: 'note', transport: 'failed', state: 'failed' })
    render(<DeliveryList rows={[message, question, failedMessage, queued]} />)

    const buttons = (id: number) =>
      within(open(id))
        .queryAllByRole('button')
        .map(b => b.textContent)
        .filter(Boolean)
    expect(buttons(11)).toEqual(['Read'])
    expect(buttons(12)).toEqual([])
    expect(buttons(13)).toEqual(['Retry'])
    expect(buttons(2)).toEqual(['Cancel'])

    fireEvent.click(within(open(11)).getByRole('button', { name: /Read/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [11] }))

    fireEvent.pointerDown(more(13), { button: 0, ctrlKey: false })
    expect([...(await screen.findByRole('menu')).children].map(i => i.textContent)).toEqual(['Retry', 'Delete'])
  })

  it('lists Retry first in the ⋯ menu of a failed row, then Cancel and Delete', async () => {
    render(<DeliveryList rows={[failed]} />)

    fireEvent.pointerDown(more(3), { button: 0, ctrlKey: false })
    expect([...(await screen.findByRole('menu')).children].map(i => i.textContent)).toEqual([
      'Retry',
      'Cancel',
      'Delete',
    ])
  })

  it('keeps Delete of a settled row in the ⋯ menu and gives an open row no menu', async () => {
    render(<DeliveryList rows={[settled, queued]} />)

    fireEvent.pointerDown(more(5), { button: 0, ctrlKey: false })
    expect([...(await screen.findByRole('menu')).children].map(i => i.textContent)).toEqual(['Delete'])
    expect(within(open(2)).queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('asks twice before Delete runs', async () => {
    render(<DeliveryList rows={[settled]} />)

    fireEvent.pointerDown(more(5), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Delete'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(await screen.findByText('Delete'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-delete', { id: 5 }))
  })

  it('gives a proposal or instruction row no action', () => {
    render(
      <DeliveryList
        rows={[
          row({ id: 1, kind: 'proposal' }),
          row({ id: 3, kind: 'instruction', transport: 'failed', state: 'failed' }),
        ]}
      />,
    )

    expect(within(open(1)).queryByRole('button', { name: /Cancel/ })).toBeNull()
    expect(within(open(3)).queryByRole('button', { name: /Cancel/ })).toBeNull()
    expect(within(open(3)).queryByRole('button', { name: /Retry/ })).not.toBeNull()
  })

  it('links the cause to its event, its subscription or its command', () => {
    render(
      <DeliveryList
        rows={[
          row({ id: 1, cause: { kind: 'event', id: 90, label: 'job.failed', task: 'KEY-1' } }),
          row({ id: 2, cause: { kind: 'event', id: 91, label: 'item.state', item: 7, item_kind: 'issue' } }),
          row({ id: 3, cause: { kind: 'event', id: 92, label: 'say' } }),
          row({ id: 4, cause: { kind: 'subscription', id: 12 } }),
          row({ id: 5, cause: { kind: 'command', id: 9 } }),
          row({ id: 7, cause: { kind: 'event', id: 93, label: 'review.posted', item: 12, item_kind: 'review' } }),
          row({
            id: 8,
            cause: { kind: 'event', id: 94, label: 'step.done', item: 31, item_kind: 'part', task: 'KEY-1' },
          }),
        ]}
      />,
    )

    const link = (id: number) => {
      const [cause] = within(open(id))
        .getAllByRole('link')
        .filter(l => !l.getAttribute('href')?.includes('/record/'))
      return cause
    }
    expect(link(1).getAttribute('href')).toBe('#/patrol/feature/events/events#event-90')
    expect(link(1).textContent).toBe('E90')
    expect(link(1).closest('.z-10')?.textContent).toBe('event E90 · job.failed')
    expect(link(2).getAttribute('href')).toBe('#/patrol/feature/events/events#event-91')
    expect(link(7).getAttribute('href')).toBe('#/patrol/feature/events/events#event-93')
    expect(link(8).getAttribute('href')).toBe('#/patrol/feature/events/events#event-94')
    expect(link(3).getAttribute('href')).toBe('#/patrol/feature/events/events#event-92')
    expect(link(4).getAttribute('href')).toBe('#/patrol/feature/bus/subscriptions#subscription-12')
    expect(link(4).closest('.z-10')?.textContent).toBe('subscription S12')
    expect(link(5).getAttribute('href')).toBe('#/patrol/feature/bus/deliveries#delivery-9')
    expect(link(5).closest('.z-10')?.textContent).toBe('delivery D9')
    expect(link(5).closest('.z-10')?.className).toContain('relative')
  })

  it('links the cause of a step note to the step record', () => {
    render(<DeliveryList rows={[row({ id: 6, cause: { kind: 'step', id: 33, item: 7 } })]} />)
    const step = within(open(6))
      .getAllByRole('link')
      .find(l => l.getAttribute('href')?.includes('item_step'))
    expect(step?.getAttribute('href')).toContain('item_step/33')
  })

  it('links back to subscription: an event cause of a subscription also links to it', () => {
    render(
      <DeliveryList
        rows={[row({ id: 1, cause: { kind: 'event', id: 90, label: 'job.failed', task: 'KEY-1', subscription: 12 } })]}
      />,
    )

    const links = within(open(1))
      .getAllByRole('link')
      .filter(l => !l.getAttribute('href')?.includes('/record/'))
    expect(links.map(l => l.closest('.z-10')?.textContent)).toEqual(['event E90 · job.failed', 'subscription S12'])
    expect(links[0].getAttribute('href')).toBe('#/patrol/feature/events/events#event-90')
    expect(links[1].getAttribute('href')).toBe('#/patrol/feature/bus/subscriptions#subscription-12')
  })

  it('names who closed a settled row and why', () => {
    render(<DeliveryList rows={[cancelled]} />)

    expect(open(6).textContent).toContain('cancelled · user')
    expect(open(6).textContent).toContain('cancelled')
  })

  it('stacks the end column right-aligned: kind · state over the state button and ⋯', () => {
    render(<DeliveryList rows={[failed, queued]} />)

    const column = (id: number) => open(id).querySelector('.z-10 > .whitespace-nowrap')
    expect(column(3)?.className).toContain('flex-col')
    expect(column(3)?.className).toContain('items-end')

    const parts = (id: number) => [...(column(id)?.children ?? [])]
    expect(parts(3).map(c => c.textContent)).toEqual(['message · failed', 'Retry'])
    expect([...(parts(3)[1]?.children ?? [])].map(c => c.getAttribute('aria-label'))).toEqual([null, 'More'])
    expect(parts(2).map(c => c.textContent)).toEqual(['message · queued', 'Cancel'])
  })

  it('draws the rows it is given and the control under them', () => {
    render(<DeliveryList rows={many(3)} more={<button type="button">Show more 2</button>} />)

    expect(document.querySelectorAll('[id^="delivery-"]')).toHaveLength(3)
    expect(screen.getByText('Show more 2')).toBeTruthy()
  })

  it('draws every row it is given', () => {
    render(<DeliveryList rows={many(35)} />)

    expect(document.querySelectorAll('[id^="delivery-"]')).toHaveLength(35)
  })

  it('draws a step and a run as patrol to the session, with their kind, state, times and a short body', () => {
    render(<DeliveryList rows={[openStep, endedStep, openRun]} />)

    expect(open(9, 'step').textContent).toContain('patrol → item:7:coder:9')
    expect(open(9, 'step').textContent).toContain('step · running')
    expect(open(9, 'step').textContent).toContain('code round 1 · item #7')
    expect(open(8, 'step').textContent).toContain('step · clean')
    expect([...open(8, 'step').querySelectorAll('time')].map(t => t.textContent)).toEqual(['15m', '5m'])
    expect(open(8, 'step').textContent).toMatch(/started.*ended/)
    expect(open(4, 'run').textContent).toContain('patrol → renovator')
    expect(open(4, 'run').textContent).toContain('run · running')
    expect(open(4, 'run').textContent).toContain('deep · interval')
  })

  it('links a delivery row to its record with a lazy Peek and never expands it', async () => {
    recordMock.mockResolvedValue({
      table: 'delivery',
      id: '1',
      owner: 'bus',
      fields: [
        { name: 'kind', type: 'TEXT', value: 'message' },
        { name: 'last_error', type: 'TEXT', value: 'no session' },
      ],
      in: [],
    })
    render(<DeliveryList rows={[row({ id: 1 })]} />)

    expect(within(open(1)).queryByRole('button', { name: 'Fields' })).toBeNull()
    const link = within(open(1)).getByRole('link', { name: 'D1' })
    expect(link.getAttribute('href')).toBe('#/patrol/record/delivery/1')
    expect(recordMock).not.toHaveBeenCalled()
    fireEvent.focus(link)
    await waitFor(() => expect(recordMock).toHaveBeenCalledWith('delivery', '1', expect.any(AbortSignal)))
    expect(await screen.findByText('no session')).toBeTruthy()
  })

  it('links a step row to its item_step record and a run row to its area_run record', async () => {
    recordMock.mockImplementation((table: string, id: string) =>
      Promise.resolve({ table, id, owner: '', fields: [], in: [] }),
    )
    render(<DeliveryList rows={[openStep, openRun]} />)

    expect(within(open(9, 'step')).queryByRole('button', { name: 'Fields' })).toBeNull()
    expect(within(open(4, 'run')).queryByRole('button', { name: 'Fields' })).toBeNull()
    const step = within(open(9, 'step')).getByRole('link', { name: 'step 9' })
    expect(step.getAttribute('href')).toBe('#/patrol/record/item_step/9')
    const run = within(open(4, 'run')).getByRole('link', { name: 'run 4' })
    expect(run.getAttribute('href')).toBe('#/patrol/record/area_run/4')
    expect(recordMock).not.toHaveBeenCalled()
    fireEvent.focus(step)
    await waitFor(() => expect(recordMock).toHaveBeenCalledWith('item_step', '9', expect.any(AbortSignal)))
    fireEvent.focus(run)
    await waitFor(() => expect(recordMock).toHaveBeenCalledWith('area_run', '4', expect.any(AbortSignal)))
  })

  it('shows the log path of a step, copies it, and leaves a run without one', () => {
    const write = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    render(<DeliveryList rows={[openStep, openRun]} />)

    expect(within(open(9, 'step')).getByText('steps/1-code-1.jsonl').getAttribute('title')).toBe(
      '/work/_items/7/steps/1-code-1.jsonl',
    )
    const copy = within(open(9, 'step')).getByRole('button', { name: 'Copy log path' })
    expect(copy.classList.contains('size-6')).toBe(true)
    expect(copy.querySelector('svg')?.classList.contains('size-3')).toBe(true)
    fireEvent.click(copy)
    expect(write).toHaveBeenCalledWith('/work/_items/7/steps/1-code-1.jsonl')
    expect(within(open(4, 'run')).queryByRole('button', { name: /Copy/ })).toBeNull()
  })

  it('gives a step or run Stop only while its session is set, and no delivery action', async () => {
    render(<DeliveryList rows={[openStep, endedStep, openRun]} />)

    const buttons = (id: number, source: string) =>
      within(open(id, source))
        .getAllByRole('button')
        .map(b => b.getAttribute('title') ?? b.getAttribute('aria-label') ?? b.textContent)
    expect(buttons(9, 'step')).toEqual(['Copy the log path', 'Stop item:7:coder:9'])
    expect(buttons(8, 'step')).toEqual(['Copy the log path'])
    expect(buttons(4, 'run')).toEqual(['Stop area:renovator:4'])
    for (const [id, source] of [
      [9, 'step'],
      [8, 'step'],
      [4, 'run'],
    ] as const)
      for (const name of [/Cancel/, /Retry/, /Delete/, /More/])
        expect(within(open(id, source)).queryByRole('button', { name })).toBeNull()

    fireEvent.click(within(open(9, 'step')).getByTitle('Stop item:7:coder:9'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(within(open(9, 'step')).getByTitle('Stop the session? Its item waits for your Resume.'))
    await waitFor(() =>
      expect(runMock.mock.calls.at(-1)?.slice(0, 2)).toEqual(['session-stop', { name: 'item:7:coder:9' }]),
    )
  })

  it('keeps a step, a run and a delivery with the same id apart', () => {
    render(<DeliveryList rows={[row({ id: 9 }), openStep, step({ id: 9, source: 'run', kind: 'run' })]} />)

    expect(open(9).id).toBe('delivery-9')
    expect(open(9, 'step').id).toBe('step-9')
    expect(open(9, 'run').id).toBe('run-9')
  })

  it('says so when no delivery is open', () => {
    render(<DeliveryList rows={[]} />)

    expect(screen.getByText('No open deliveries.')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })
})

describe('DeliveriesPage', () => {
  it('asks for the open ones of every member, the settled of the last day only once Settled is on', async () => {
    fetched.mockResolvedValue(await pageOf([row({ id: 1 })]))

    render(<DeliveriesPage />)

    expect(await screen.findByText('pipeline passed')).toBeTruthy()
    expect(fetched.mock.calls[0][0]).toEqual({ member: '', kind: '', state: '', settled: false, runs: true })
    expect(screen.getByRole('button', { name: 'Settled' }).getAttribute('aria-pressed')).toBe('false')
  })

  it('offers step, run and running in its Kind and State menus and counts a running row as open', async () => {
    fetched.mockResolvedValue(await pageOf([openStep, endedStep, row({ id: 1 })]))
    render(<DeliveriesPage />)
    await screen.findAllByText('code round 1 · item #7')

    const meta = screen.getByRole('heading', { level: 1 }).parentElement?.parentElement?.nextElementSibling
    const chips = [...(meta?.children ?? [])].map(c => c.textContent)
    expect(chips).toContain('2 open')
    expect(chips).not.toContain('1 settled in 1d')
    fireEvent.click(screen.getByRole('button', { name: 'Settled' }))
    expect(await screen.findByText('1 settled in 1d')).toBeTruthy()

    fireEvent.pointerDown(screen.getByRole('button', { name: /^Kind/ }), { button: 0, ctrlKey: false })
    const kinds = (await screen.findAllByRole('menuitemradio')).map(i => i.textContent)
    expect(kinds).toEqual(expect.arrayContaining(['step', 'run']))
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'step' }))
    await waitFor(() => expect(fetched.mock.calls.at(-1)?.[0].kind).toBe('step'))

    fireEvent.pointerDown(screen.getByRole('button', { name: /^State/ }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'running' }))
    await waitFor(() =>
      expect(fetched.mock.calls.at(-1)?.[0]).toMatchObject({ kind: 'step', state: 'running', runs: true }),
    )
  })

  it('opens narrowed to the member of its route', async () => {
    fetched.mockResolvedValue(await pageOf([]))

    render(<DeliveriesPage member="keeper" />)

    expect(await screen.findByText('No delivery matches.')).toBeTruthy()
    expect(fetched.mock.calls[0][0].member).toBe('keeper')
    expect(screen.getByRole('button', { name: /^Member/ }).textContent).toContain('keeper')
  })

  it('opens the first line with the title alone, the counts as chips under it', async () => {
    fetched.mockResolvedValue(
      await pageOf([
        row({ id: 1, stuck: true, attempts: 3, transport: 'queued', state: 'queued' }),
        row({ id: 7, transport: 'queued', state: 'queued', attempts: 1 }),
        queued,
        failed,
        settled,
      ]),
    )

    const { container } = render(<DeliveriesPage />)

    const title = await screen.findByRole('heading', { level: 1 })
    expect(title.textContent).toBe('Deliveries')
    expect(title.parentElement?.textContent).toBe('Deliveries')
    const chipsOf = () => [...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)
    expect(chipsOf()).toEqual(['1 stuck', '1 failed', '1 retrying', '3 open'])
    fireEvent.click(screen.getByRole('button', { name: 'Settled' }))
    await waitFor(() => expect(chipsOf()).toEqual(['1 stuck', '1 failed', '1 retrying', '3 open', '2 settled in 1d']))
    expect(container.textContent).not.toContain('·1 stuck')
  })

  it('refetches with the picked kind and state, and without the settled ones once the toggle is off', async () => {
    fetched.mockResolvedValue(await pageOf([]))
    render(<DeliveriesPage />)
    await screen.findByText('No delivery matches.')

    fireEvent.pointerDown(screen.getByRole('button', { name: /^Kind/ }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'action' }))
    await waitFor(() => expect(fetched.mock.calls.at(-1)?.[0].kind).toBe('action'))

    fireEvent.pointerDown(screen.getByRole('button', { name: /^State/ }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'failed' }))
    await waitFor(() =>
      expect(fetched.mock.calls.at(-1)?.[0]).toEqual({
        member: '',
        kind: 'action',
        state: 'failed',
        settled: false,
        runs: true,
      }),
    )

    const toggle = screen.getByRole('button', { name: 'Settled' })
    expect(toggle.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(fetched.mock.calls.at(-1)?.[0].settled).toBe(true))
  })

  it('shows a source error like the neighbouring rows, without a Skeleton', async () => {
    fetched.mockRejectedValue(new Error('boom'))

    const { container } = render(<DeliveriesPage />)

    const reason = await screen.findByText('boom', { exact: false })
    expect(reason.parentElement?.classList.contains('px-3')).toBe(true)
    expect(container.querySelector('.shimmer')).toBeNull()
  })

  it('shows a Skeleton and no rows until the first answer', async () => {
    fetched.mockReturnValue(new Promise(() => {}))

    const { container } = render(<DeliveriesPage />)

    expect(container.querySelector('.shimmer')).not.toBeNull()
    expect(container.querySelector('[id^="delivery-"]')).toBeNull()
    expect(screen.queryByText('No delivery matches.')).toBeNull()
  })

  it('reads the delivery window, Show more reads the next page, chips count the whole list', async () => {
    const rows = [...many(35), failed]
    fetched.mockImplementation(serve(() => rows))

    const first = render(<DeliveriesPage />)

    expect(await screen.findByText('Show more 6')).toBeTruthy()
    expect(first.container.querySelectorAll('[id^="delivery-"]')).toHaveLength(30)
    expect(fetched).toHaveBeenCalledTimes(1)
    expect(fetched.mock.calls[0][1]).toBe('')
    const meta = screen.getByRole('heading', { level: 1 }).parentElement?.parentElement?.nextElementSibling
    const chips = [...(meta?.children ?? [])].map(c => c.textContent)
    expect(chips).toEqual(['1 failed', '35 retrying', '35 open'])

    fireEvent.click(screen.getByText('Show more 6'))
    await waitFor(() => expect(first.container.querySelectorAll('[id^="delivery-"]')).toHaveLength(36))
    expect(fetched.mock.calls[1][1]).toBe(deliveryOrder.cursor([...rows].sort(deliveryOrder.newest)[29]))
    expect(screen.queryByText(/^Show more/)).toBeNull()
    first.unmount()

    const again = render(<DeliveriesPage />)
    expect(await screen.findByText('Show more 6')).toBeTruthy()
    expect(again.container.querySelectorAll('[id^="delivery-"]')).toHaveLength(30)
  })

  it('a new delivery on top pushes the oldest out until Show more', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime(NOW * 1000)
    const rows = many(35)
    fetched.mockImplementation(serve(() => rows))
    const { container } = render(<DeliveriesPage />)
    const ids = () => [...container.querySelectorAll('[id^="delivery-"]')].map(e => Number(e.id.slice(9)))
    await screen.findByText('Show more 5')
    expect(ids()).toHaveLength(30)

    rows.push(row({ id: 200, at: NOW }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(ids()).toHaveLength(30)
    expect(ids()[0]).toBe(200)
    expect(ids()).not.toContain(105)
    expect(screen.getByText('Show more 6')).toBeTruthy()

    fireEvent.click(screen.getByText('Show more 6'))
    await waitFor(() => expect(ids()).toHaveLength(36))
    rows.push(row({ id: 201, at: NOW + 1 }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(ids()).toHaveLength(37)
    expect(ids()[0]).toBe(201)
  })

  it('a delivery anchor outside the window reads pages up to it, else opens its record', async () => {
    location.hash = '#/patrol/feature/bus/deliveries#delivery-102'
    fetched.mockImplementation(serve(() => many(35)))
    const first = render(<DeliveriesPage />)
    await waitFor(() => expect(document.getElementById('delivery-102')).not.toBeNull())
    expect(fetched).toHaveBeenCalledTimes(2)
    first.unmount()

    fetched.mockClear()
    location.hash = '#/patrol/feature/bus/deliveries#delivery-40'
    const mixed = [
      ...Array.from({ length: 5 }, (_, i) => row({ id: 1 + i, at: NOW - 10 })),
      ...many(35),
      row({ id: 40, at: NOW - 5000 }),
    ]
    fetched.mockImplementation(serve(() => mixed))
    const oldest = render(<DeliveriesPage />)
    await waitFor(() => expect(document.getElementById('delivery-40')).not.toBeNull())
    expect(location.hash).toBe('#/patrol/feature/bus/deliveries#delivery-40')
    oldest.unmount()

    fetched.mockClear()
    fetched.mockImplementation(serve(() => many(35)))
    location.hash = '#/patrol/feature/bus/deliveries#delivery-9999'
    render(<DeliveriesPage />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/record/delivery/9999'))
  })

  describe('at wide', () => {
    const rec = (table: string, id: number) => ({
      table,
      id: String(id),
      owner: 'bus',
      fields: [{ name: 'kind', type: 'TEXT', value: 'message' }],
      in: [],
    })
    const wide = () =>
      render(
        <PanelContext.Provider value={false}>
          <DeliveriesPage />
        </PanelContext.Provider>,
      )

    beforeEach(() => {
      location.hash = '#/patrol/feature/bus/deliveries'
    })
    afterEach(() => {
      location.hash = ''
    })

    it('picks a delivery row and shows its record on the right, the anchor in the hash', async () => {
      fetched.mockImplementation(serve(() => [failed, queued]))
      recordMock.mockImplementation((table: string, id: string) => Promise.resolve(rec(table, Number(id))))
      wide()
      await screen.findAllByText('pipeline passed')
      expect(screen.queryByText('delivery 3')).toBeNull()
      fireEvent.click(within(open(3)).getByText('pipeline passed'))
      expect(location.hash).toBe('#/patrol/feature/bus/deliveries#delivery-3')
      expect(await screen.findByText('delivery 3')).toBeTruthy()
      expect(recordMock).toHaveBeenCalledWith('delivery', '3', expect.anything())
      expect(screen.getByText('↑↓ move · Esc clears')).toBeTruthy()
      expect(open(3).parentElement?.className).toContain('shadow-')
      expect(open(2).parentElement?.className).not.toContain('shadow-')
    })

    it('below 64rem opens the record route for an anchor outside the loaded list', async () => {
      const original = globalThis.ResizeObserver
      class Narrow {
        constructor(private cb: (entries: { contentRect: { width: number } }[]) => void) {}
        observe() {
          this.cb([{ contentRect: { width: 800 } }])
        }
        unobserve() {}
        disconnect() {}
      }
      vi.stubGlobal('ResizeObserver', Narrow)
      try {
        fetched.mockImplementation(serve(() => many(3), 2))
        recordMock.mockRejectedValue(new Error('no such record'))
        location.hash = '#/patrol/feature/bus/deliveries#delivery-9999'
        wide()
        await waitFor(() => expect(fetched.mock.calls.some(c => c[1] !== '')).toBe(true))
        await waitFor(() => expect(location.hash).toBe('#/patrol/record/delivery/9999'))
      } finally {
        vi.stubGlobal('ResizeObserver', original)
      }
    })

    it('keeps an anchor outside the loaded list as the pick in a split tab', async () => {
      fetched.mockImplementation(serve(() => many(35)))
      recordMock.mockRejectedValue(new Error('no such record'))
      location.hash = '#/patrol/feature/bus/deliveries#delivery-9999'
      wide()
      await screen.findByText('Show more 5')
      expect(location.hash).toBe('#/patrol/feature/bus/deliveries#delivery-9999')
    })

    it('shows the item_step record of a step row', async () => {
      fetched.mockImplementation(serve(() => [openStep]))
      recordMock.mockImplementation((table: string, id: string) => Promise.resolve(rec(table, Number(id))))
      location.hash = '#/patrol/feature/bus/deliveries#step-9'
      wide()
      expect(await screen.findByText('item_step 9')).toBeTruthy()
      expect(recordMock).toHaveBeenCalledWith('item_step', '9', expect.anything())
      expect(location.hash).toBe('#/patrol/feature/bus/deliveries#step-9')
    })

    it('keeps a click on a row button from picking', async () => {
      fetched.mockImplementation(serve(() => [failed]))
      wide()
      await screen.findByText('pipeline passed')
      fireEvent.click(within(open(3)).getByRole('button', { name: /Retry/ }))
      expect(location.hash).toBe('#/patrol/feature/bus/deliveries')
    })
  })
})
