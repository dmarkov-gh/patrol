import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { recordHref } from './record-link'
import { PEEK_FIELDS, RecordLinks, RecordPeek, RecordPeekCard } from './record-links'

import type { RecordField, RecordRef, RecordView } from '../api/web'

const getRecord = vi.hoisted(() => vi.fn())
const getRecordIn = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), getRecord, getRecordIn }))

const ref = (table: string, column: string, id: string): RecordRef => ({ table, column, id })
const field = (name: string, type: string, value: unknown, r?: RecordRef): RecordField => ({
  name,
  type,
  value,
  ref: r,
})

const RUN: RecordView = {
  table: 'area_run',
  id: '4',
  owner: 'agents',
  fields: [
    field('id', 'INTEGER', 4),
    field('area', 'TEXT', 'renovator'),
    field('kind', 'TEXT', 'deep'),
    field('result', 'TEXT', ''),
    field('output', 'TEXT', 'the output text'),
    field('started', 'INTEGER', Math.floor(Date.now() / 1000) - 7200),
    field('session', 'TEXT', 'area:renovator:4', ref('session', 'name', 'area:renovator:4')),
  ],
  in: [
    { table: 'delivery', column: 'taken_by_run', total: 3, refs: [ref('delivery', 'taken_by_run', '12')] },
    { table: 'event', column: 'step', total: 0, refs: [] },
  ],
}

beforeEach(() => localStorage.clear())
afterEach(() => {
  cleanup()
  getRecord.mockReset()
  getRecordIn.mockReset()
})

describe('RecordLinks', () => {
  it('has no fold toggle', () => {
    const rec: RecordView = {
      table: 'delivery',
      id: '1',
      owner: 'bus',
      fields: [],
      in: [{ table: 'delivery', column: 'reply_to', total: 1, refs: [ref('delivery', 'reply_to', '2')] }],
    }
    render(<RecordLinks id="links" rec={rec} />)
    expect(screen.queryByRole('button', { expanded: true })).toBeNull()
    expect(screen.getByText('Links')).toBeTruthy()
  })

  it("links a call's session, item and task", () => {
    const rec: RecordView = {
      table: 'call',
      id: '7',
      owner: 'store',
      fields: [field('session', 'TEXT', 'item:5:coder:1', ref('session', 'name', 'item:5:coder:1'))],
      in: [],
      links: [ref('item', 'id', '5'), ref('task', 'key', 'DEMO-1')],
    }
    const { container } = render(<RecordLinks id="links" rec={rec} />)
    expect([...container.querySelectorAll('a')].map(a => a.getAttribute('href'))).toEqual([
      recordHref('session', 'item:5:coder:1'),
      recordHref('item', '5'),
      '#/task/DEMO-1',
    ])
  })

  it("draws a group's first page and reads the next on Show more M", async () => {
    const refs = Array.from({ length: 10 }, (_, i) => ref('delivery', 'reply_to', String(100 - i)))
    const rec: RecordView = {
      table: 'delivery',
      id: '1',
      owner: 'bus',
      fields: [],
      in: [{ table: 'delivery', column: 'reply_to', total: 25, refs }],
    }
    getRecordIn.mockResolvedValue({
      table: 'delivery',
      column: 'reply_to',
      total: 25,
      refs: [ref('delivery', 'reply_to', '90')],
    })
    const { container } = render(<RecordLinks id="links" rec={rec} />)
    expect(container.querySelectorAll('a')).toHaveLength(10)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 15' }))
    await waitFor(() => expect(container.querySelectorAll('a')).toHaveLength(11))
    expect(getRecordIn).toHaveBeenCalledWith('delivery', '1', 'delivery', 'reply_to', '91')
  })
})

describe('RecordPeekCard', () => {
  it('draws the picked fields, skips empty ones and counts the links', () => {
    render(<RecordPeekCard rec={RUN} />)
    expect(PEEK_FIELDS.area_run).toEqual(['area', 'kind', 'result', 'started', 'tokens', 'session'])
    expect(screen.getByText('area_run 4')).toBeTruthy()
    expect(screen.getByText('renovator')).toBeTruthy()
    expect(screen.getByText('deep')).toBeTruthy()
    expect(screen.queryByText('result')).toBeNull()
    expect(screen.queryByText('the output text')).toBeNull()
    expect(screen.getByText('2h')).toBeTruthy()
    expect(screen.getByText('1 link out')).toBeTruthy()
    expect(screen.getByText('delivery.taken_by_run · 3')).toBeTruthy()
    expect(screen.queryByText(/event\.step/)).toBeNull()
  })

  it('draws a job_run in the order of PEEK_FIELDS and skips an empty error', () => {
    const at = Math.floor(Date.now() / 1000) - 60
    const fields = [
      field('id', 'INTEGER', 9),
      field('output', 'TEXT', 'the output text'),
      field('error', 'TEXT', ''),
      field('took', 'INTEGER', 12000),
      field('ended', 'INTEGER', at + 12),
      field('started', 'INTEGER', at),
      field('exit', 'INTEGER', 3),
      field('status', 'TEXT', 'failed'),
    ]
    const rec: RecordView = { table: 'job_run', id: '9', owner: 'jobs', fields, in: [] }
    expect(PEEK_FIELDS.job_run).toEqual(['status', 'exit', 'started', 'ended', 'took', 'error'])
    const { container, rerender } = render(<RecordPeekCard rec={rec} />)
    const labels = () => [...container.querySelectorAll('span.w-24')].map(e => e.textContent)
    expect(labels()).toEqual(['status', 'exit', 'started', 'ended', 'took'])
    expect(screen.queryByText('the output text')).toBeNull()
    rerender(
      <RecordPeekCard
        rec={{ ...rec, fields: fields.map(f => (f.name === 'error' ? { ...f, value: 'script failed' } : f)) }}
      />,
    )
    expect(labels()).toEqual(['status', 'exit', 'started', 'ended', 'took', 'error'])
  })
})

const DELIVERY = (notBefore: number): RecordView => ({
  table: 'delivery',
  id: '8',
  owner: 'bus',
  fields: [
    field('kind', 'TEXT', 'question'),
    field('transport', 'TEXT', 'queued'),
    field('blocks', 'json', { text: { markdown: 'a long question text' }, question: { text: 'which one?' } }),
    field('cause_event', 'INTEGER', 4021, ref('event', 'seq', '4021')),
    field('about_run', 'INTEGER', 11, ref('area_run', 'id', '11')),
    field('reply_to', 'INTEGER', 0),
    field('last_error', 'TEXT', 'no session'),
    field('not_before', 'INTEGER', notBefore),
    field('cause_command', 'INTEGER', 0),
  ],
  in: [{ table: 'delivery', column: 'reply_to', total: 2, refs: [] }],
})

describe('RecordPeekCard of a delivery', () => {
  it('links refs to their records, clamps blocks to one line and skips zero and empty fields', () => {
    render(<RecordPeekCard rec={DELIVERY(0)} />)
    expect(screen.getByRole('link', { name: 'E4021' }).getAttribute('href')).toBe('#/patrol/record/event/4021')
    expect(screen.getByRole('link', { name: 'area_run 11' }).getAttribute('href')).toBe('#/patrol/record/area_run/11')
    expect(screen.getByText(/which one\?/).className).toContain('line-clamp-1')
    expect(screen.getByText('no session')).toBeTruthy()
    expect(screen.queryByText('reply_to')).toBeNull()
    expect(screen.queryByText('cause_command')).toBeNull()
    expect(screen.queryByText('not_before')).toBeNull()
    expect(screen.getByText('delivery.reply_to · 2')).toBeTruthy()
  })

  it('reads a not_before bound to nothing as unbound', () => {
    render(<RecordPeekCard rec={DELIVERY(Number.MAX_SAFE_INTEGER)} />)
    expect(screen.getByText('unbound')).toBeTruthy()
  })
})

describe('RecordPeek', () => {
  it('reads the record on mount and draws its card', async () => {
    getRecord.mockResolvedValue(RUN)
    render(<RecordPeek table="area_run" id="4" />)
    expect(await screen.findByText('renovator')).toBeTruthy()
    expect(getRecord).toHaveBeenCalledWith('area_run', '4', expect.any(AbortSignal))
  })

  it('shows a Skeleton while the record loads and the error text when it fails', async () => {
    let fail: (e: Error) => void = () => {}
    getRecord.mockReturnValue(new Promise((_, rej) => (fail = rej)))
    const { container } = render(<RecordPeek table="area_run" id="4" />)
    expect(container.querySelector('.shimmer')).not.toBeNull()
    fail(new Error('no such record'))
    expect(await screen.findByText('no such record')).toBeTruthy()
  })

  it('aborts the read on unmount', () => {
    getRecord.mockReturnValue(new Promise(() => {}))
    const { unmount } = render(<RecordPeek table="area_run" id="4" />)
    const signal: unknown = getRecord.mock.calls[0]?.[2]
    unmount()
    expect(signal instanceof AbortSignal && signal.aborted).toBe(true)
  })
})
