import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { RecordPane, RecordRoute } from './record'

import type { RecordField, RecordIn, RecordRef, RecordView } from '../../api/web'

const getRecord = vi.hoisted(() => vi.fn())
const getRecordIn = vi.hoisted(() => vi.fn())
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getRecord,
  getRecordIn,
}))

const replaceRoute = vi.hoisted(() => vi.fn())
vi.mock('../../lib/route', async orig => ({ ...(await orig<typeof import('../../lib/route')>()), replaceRoute }))

const NOW = Math.floor(Date.now() / 1000)
const ref = (table: string, column: string, id: string): RecordRef => ({ table, column, id })
const field = (name: string, type: string, value: unknown, r?: RecordRef): RecordField => ({
  name,
  type,
  value,
  ref: r,
})
const record = (r: Partial<RecordView> & { table: string; id: string }): RecordView => ({
  owner: 'bus',
  fields: [],
  in: [],
  ...r,
})

const DELIVERY = record({
  table: 'delivery',
  id: '12',
  fields: [
    field('id', 'INTEGER', 12),
    field('at', 'INTEGER', NOW - 600),
    field('kind', 'TEXT', 'message'),
    field('sender', 'TEXT', 'foreman'),
    field('body', 'TEXT', 'needs a look'),
    field('cause_event', 'INTEGER', 4021, ref('event', 'seq', '4021')),
    field('task', 'TEXT', 'DEMO-101', ref('task', 'key', 'DEMO-101')),
    field('last_error', 'TEXT', ''),
    field('payload', 'json', { job: 'ci-watch', exit: 1 }),
  ],
})

const chain = (n: number): RecordRef[] =>
  Array.from({ length: n }, (_, i) => ref('delivery', 'reply_to', String(100 - i)))

afterEach(() => {
  cleanup()
  localStorage.clear()
  getRecord.mockReset()
  getRecordIn.mockReset()
  replaceRoute.mockReset()
})

beforeEach(() => localStorage.clear())

function show(rec: RecordView, owner?: string) {
  getRecord.mockResolvedValue(rec)
  render(<RecordRoute table={rec.table} id={rec.id} owner={owner} />)
}

function sectionOf(title: string): HTMLElement {
  const section = screen.getByText(title).closest('section')
  if (!section) throw new Error('no section ' + title)
  return section
}

async function open(rec: RecordView, owner?: string) {
  show(rec, owner)
  await screen.findByRole('heading', { level: 1 })
}

describe('RecordPane', () => {
  const ITEM = record({
    table: 'item',
    id: '7',
    fields: [field('kind', 'TEXT', 'issue'), field('task', 'TEXT', 'DEMO-101', ref('task', 'key', 'DEMO-101'))],
  })

  it('draws an item record in place, with no redirect and no page head', async () => {
    getRecord.mockResolvedValue(ITEM)
    render(<RecordPane table="item" id="7" aside={<span>hint</span>} />)
    await screen.findByText('item 7')
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(screen.getByText('· issue')).toBeTruthy()
    expect(screen.getByText('hint')).toBeTruthy()
    expect(screen.getAllByRole('link', { name: 'task DEMO-101' })).toHaveLength(2)
    expect(replaceRoute).not.toHaveBeenCalled()
  })

  it('reads again when gone turns true and draws the deleted look over the last record', async () => {
    getRecord.mockResolvedValue(ITEM)
    const { rerender } = render(<RecordPane table="item" id="7" />)
    await screen.findByText('item 7')
    getRecord.mockRejectedValue(new Error('no such record'))
    rerender(<RecordPane table="item" id="7" gone />)
    await screen.findByText('deleted')
    expect(screen.getByText('item 7')).toBeTruthy()
    expect(screen.getAllByRole('link', { name: 'task DEMO-101' })).toHaveLength(2)
  })

  it('says no such record when it was never read', async () => {
    getRecord.mockRejectedValue(new Error('no such record'))
    render(<RecordPane table="item" id="9" />)
    await screen.findByText('No such record.')
    expect(screen.queryByText('deleted')).toBeNull()
  })
})

describe('RecordRoute', () => {
  it('shows a delivery in full: head, links, every column and the times', async () => {
    await open(DELIVERY, 'bus')
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('delivery 12')
    expect(screen.getAllByText('delivery').length).toBeGreaterThan(0)
    const hrefs = (name: string) => screen.getAllByRole('link', { name }).map(a => a.getAttribute('href'))
    expect(hrefs('E4021')).toEqual(['#/patrol/record/event/4021'])
    expect(within(sectionOf('Links')).getByRole('link', { name: 'task DEMO-101' }).parentElement?.textContent).toBe(
      'task DEMO-101',
    )
    expect(within(sectionOf('Links')).queryByRole('button')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Raw' }))
    const fields = sectionOf('Fields')
    const names = Array.from(fields.querySelectorAll('dt')).map(dt => dt.textContent)
    expect(names).toEqual(['id', 'at', 'kind', 'sender', 'body', 'cause_event', 'task', 'payload'])
    expect(within(fields).getByText('needs a look')).toBeTruthy()
    expect(within(sectionOf('History')).getByText('created')).toBeTruthy()
    expect(replaceRoute).not.toHaveBeenCalled()
  })

  it('draws a delivery view: sender and recipient as critters, chips, body and highlighted payload', async () => {
    await open(
      record({
        table: 'delivery',
        id: '5',
        fields: [
          field('at', 'INTEGER', NOW - 600),
          field('kind', 'TEXT', 'question'),
          field('channel', 'TEXT', 'run'),
          field('transport', 'TEXT', 'queued'),
          field('conversation', 'TEXT', 'open'),
          field('attempts', 'INTEGER', 0),
          field('sender', 'TEXT', 'foreman'),
          field('recipient', 'TEXT', 'area:steward:11'),
          field('body', 'TEXT', 'is **this** fine?'),
          field('payload', 'json', '{"job":"ci","exit":1}'),
        ],
      }),
      'bus',
    )
    expect(screen.getByText('sender')).toBeTruthy()
    expect(screen.getByText('recipient')).toBeTruthy()
    expect(screen.getByText('steward')).toBeTruthy()
    expect(screen.getByRole('link', { name: /11/ }).getAttribute('href')).toBe('#/patrol/record/area_run/11')
    const view = screen.getByRole('tablist').closest('.card')
    if (!(view instanceof HTMLElement)) throw new Error('no view')
    for (const chip of ['question', 'run', 'queued', 'open']) expect(within(view).getByText(chip)).toBeTruthy()
    expect(screen.getByText('this').tagName).toBe('STRONG')
    expect(screen.getByText('"job"').className).toContain('text-accent')
    expect(screen.getByText('"ci"').className).toContain('text-done')
    expect(screen.queryByText('Fields')).toBeNull()
  })

  it('draws a table other than delivery and subscription as Fields', async () => {
    await open(record({ table: 'call', id: '7', owner: 'store', fields: [field('verdict', 'TEXT', 'allow')] }), 'store')
    expect(sectionOf('Fields')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Raw' })).toBeNull()
  })

  it('reads the timeline: passed, current and waiting stages', async () => {
    const base = (more: RecordField[]) =>
      record({
        table: 'delivery',
        id: '6',
        fields: [field('at', 'INTEGER', NOW - 7200), field('kind', 'TEXT', 'message'), ...more],
      })
    await open(
      base([
        field('delivered_at', 'INTEGER', NOW - 3600),
        field('read_at', 'INTEGER', 0),
        field('conversation', 'TEXT', 'open'),
        field('answered_at', 'INTEGER', 0),
      ]),
      'bus',
    )
    let steps = Array.from(sectionOf('History').querySelectorAll('li'))
    expect(steps.map(li => li.querySelector('span.font-mono')?.textContent)).toEqual([
      'created',
      'delivered',
      'read',
      'answered',
    ])
    expect(steps[2].getAttribute('aria-current')).toBe('step')
    expect(steps[2].textContent).toContain('waits')
    expect(steps[3].getAttribute('aria-current')).toBeNull()
    cleanup()
    await open(base([field('not_before', 'INTEGER', NOW + 3600), field('delivered_at', 'INTEGER', 0)]), 'bus')
    steps = Array.from(sectionOf('History').querySelectorAll('li'))
    expect(steps.map(li => li.querySelector('span.font-mono')?.textContent)).toEqual([
      'created',
      'due',
      'delivered',
      'read',
    ])
    expect(steps[1].getAttribute('aria-current')).toBe('step')
    expect(steps[1].textContent).toMatch(/in (1h|59m)/)
    expect(steps[2].textContent).toContain('waits')
  })

  it('gives a subscription its own stages', async () => {
    await open(
      record({
        table: 'subscription',
        id: '3',
        fields: [
          field('subscriber', 'TEXT', 'steward'),
          field('kind', 'TEXT', 'job.failed'),
          field('state', 'TEXT', 'open'),
          field('created', 'INTEGER', NOW - 600),
          field('last_fired_at', 'INTEGER', 0),
          field('expires_at', 'INTEGER', NOW + 3600),
        ],
      }),
      'bus',
    )
    const steps = Array.from(sectionOf('History').querySelectorAll('li'))
    expect(steps.map(li => li.querySelector('span.font-mono')?.textContent)).toEqual(['created', 'fired', 'expires'])
    expect(steps[1].getAttribute('aria-current')).toBe('step')
  })

  it('waits for nothing on a subscription that left open or a conversation closed unanswered', async () => {
    await open(
      record({
        table: 'subscription',
        id: '4',
        fields: [
          field('subscriber', 'TEXT', 'steward'),
          field('state', 'TEXT', 'cancelled'),
          field('created', 'INTEGER', NOW - 600),
          field('last_fired_at', 'INTEGER', 0),
          field('closed_at', 'INTEGER', NOW - 60),
        ],
      }),
      'bus',
    )
    let steps = Array.from(sectionOf('History').querySelectorAll('li'))
    expect(steps.map(li => li.querySelector('span.font-mono')?.textContent)).toEqual(['created', 'closed'])
    expect(sectionOf('History').querySelector('[aria-current]')).toBeNull()
    cleanup()
    await open(
      record({
        table: 'delivery',
        id: '8',
        fields: [
          field('at', 'INTEGER', NOW - 600),
          field('kind', 'TEXT', 'question'),
          field('conversation', 'TEXT', 'closed'),
          field('delivered_at', 'INTEGER', NOW - 500),
          field('read_at', 'INTEGER', NOW - 400),
          field('answered_at', 'INTEGER', 0),
          field('closed_at', 'INTEGER', NOW - 60),
        ],
      }),
      'bus',
    )
    steps = Array.from(sectionOf('History').querySelectorAll('li'))
    expect(steps.map(li => li.querySelector('span.font-mono')?.textContent)).toEqual([
      'created',
      'delivered',
      'read',
      'closed',
    ])
    expect(sectionOf('History').querySelector('[aria-current]')).toBeNull()
  })

  it('ends the timeline of a failed or cancelled delivery with its error stage', async () => {
    const dead = (transport: string, more: RecordField[]) =>
      record({
        table: 'delivery',
        id: '9',
        fields: [
          field('at', 'INTEGER', NOW - 600),
          field('transport', 'TEXT', transport),
          field('delivered_at', 'INTEGER', 0),
          ...more,
        ],
      })
    await open(dead('failed', [field('failed_at', 'INTEGER', NOW - 120)]), 'bus')
    let history = sectionOf('History')
    expect(Array.from(history.querySelectorAll('li span.font-mono')).map(s => s.textContent)).toContain('failed')
    const names = () =>
      Array.from(history.querySelectorAll('li')).map(li => li.querySelector('span.font-mono')?.textContent)
    expect(names()).toEqual(['created', 'failed'])
    expect(history.querySelector('[aria-current]')).toBeNull()
    expect(history.querySelectorAll('li')[1].className).toContain('text-fail')
    cleanup()
    await open(dead('cancelled', [field('closed_at', 'INTEGER', NOW - 60)]), 'bus')
    history = sectionOf('History')
    expect(names()).toEqual(['created', 'cancelled'])
    expect(history.querySelector('[aria-current]')).toBeNull()
  })

  it('draws large JSON as a folded block with Copy', async () => {
    const card = { plan: Array.from({ length: 80 }, (_, i) => ({ step: i, text: 'x'.repeat(40) })) }
    await open(record({ table: 'item', id: '5', owner: 'store', fields: [field('card', 'json', card)] }), 'store')
    const pre = screen.getByText(/"plan"/)
    expect(pre.closest('[data-fold]')).not.toBeNull()
    expect(screen.getByRole('button', { name: 'Copy' })).toBeTruthy()
  })

  it('pages an in group through Show more until its total', async () => {
    const group: RecordIn = { table: 'delivery', column: 'reply_to', total: 5, refs: chain(2) }
    await open(record({ table: 'event', id: '4021', owner: 'events', in: [group] }), 'events')
    expect(screen.getByText('· 5').parentElement?.textContent).toBe('delivery.reply_to · 5')
    expect(screen.queryByRole('link', { name: 'D97' })).toBeNull()
    getRecordIn.mockResolvedValueOnce({ refs: chain(5).slice(2), total: 5 })
    fireEvent.click(screen.getByRole('button', { name: 'Show more 3' }))
    await screen.findByRole('link', { name: 'D96' })
    expect(getRecordIn).toHaveBeenCalledWith('event', '4021', 'delivery', 'reply_to', '99')
    expect(screen.queryByRole('button', { name: /Show more/ })).toBeNull()
    expect(screen.getByRole('link', { name: 'D98' }).getAttribute('href')).toBe('#/patrol/record/delivery/98')
  })

  it('goes from the short route to the owner route, and stays when the owner is empty', async () => {
    show(record({ table: 'event', id: '4021', owner: 'events', fields: [field('seq', 'INTEGER', 4021)] }))
    await waitFor(() =>
      expect(replaceRoute).toHaveBeenCalledWith('patrol', 'feature', 'events', 'record', 'event', '4021'),
    )
    cleanup()
    replaceRoute.mockReset()
    show(record({ table: 'mr', id: 'g/p/-/merge_requests/7', owner: 'tasks' }))
    await waitFor(() =>
      expect(replaceRoute).toHaveBeenCalledWith('patrol', 'feature', 'tasks', 'record', 'mr', 'g/p/-/merge_requests/7'),
    )
    cleanup()
    replaceRoute.mockReset()
    await open(record({ table: 'event', id: '4021', owner: '', fields: [field('seq', 'INTEGER', 4021)] }))
    expect(replaceRoute).not.toHaveBeenCalled()
  })

  it('opens an item on the page of its kind', async () => {
    const item = (kind: string, task: string) =>
      record({
        table: 'item',
        id: '63',
        owner: 'issues',
        fields: [field('id', 'INTEGER', 63), field('kind', 'TEXT', kind), field('task', 'TEXT', task)],
      })
    for (const [kind, task, to] of [
      ['issue', '', ['issues', 'issue', '63']],
      ['part', 'DEMO-101', ['task', 'DEMO-101', 'part', '63']],
      ['review', '', ['reviews', '63']],
    ] as const) {
      show(item(kind, task))
      await waitFor(() => expect(replaceRoute).toHaveBeenCalledWith(...to))
      cleanup()
      replaceRoute.mockReset()
    }
  })

  it('has no History without a time column', async () => {
    await open(record({ table: 'call', id: '7', owner: 'store', fields: [field('verdict', 'TEXT', 'allow')] }), 'store')
    expect(screen.queryByText('History')).toBeNull()
  })

  it('says so for an unknown record', async () => {
    getRecord.mockRejectedValue(new Error('no such record: delivery/9'))
    render(<RecordRoute table="delivery" id="9" owner="bus" />)
    expect(await screen.findByText('No such record.')).toBeTruthy()
  })
})
