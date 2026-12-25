import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { focusRow } from './peek'
import { RecordLink, recordFields, recordHref, recordPrefix } from './record-link'

import type { RecordView } from '../api/web'

afterEach(cleanup)

describe('RecordLink', () => {
  it.each([
    ['delivery', 12, 'D12'],
    ['event', 340, 'E340'],
    ['subscription', 7, 'S7'],
    ['message', 5, 'Q5'],
  ])('shows %s %i as a muted kind and the id %s in mono, linked', (kind, id, text) => {
    expect(recordPrefix(kind, id)).toBe(text)
    render(<RecordLink kind={kind} id={id} href="#/x" />)
    const link = screen.getByRole('link', { name: text })
    expect(link.getAttribute('href')).toBe('#/x')
    expect(link.className).toContain('font-mono')
    expect(screen.getByText(kind).className).toContain('text-mute')
  })

  it.each([
    ['run', 9, 'run 9'],
    ['step', 5, 'step 5'],
    ['item', 63, 'item 63'],
    ['task', 'DEMO-101', 'task DEMO-101'],
  ])('says the kind of %s %s once, in the id %s', (kind, id, text) => {
    const { container } = render(<RecordLink kind={kind} id={id} href="#/x" />)
    expect(container.textContent).toBe(text)
    expect(screen.getByRole('link', { name: text }).className).toContain('font-mono')
  })

  it('drops the kind label inside prose and adds a note after the id', () => {
    const { container } = render(<RecordLink kind="message" id={5} href="#/x" bare />)
    expect(container.textContent).toBe('Q5')
    cleanup()
    const noted = render(<RecordLink kind="event" id={90} href="#/x" note="job.failed" />)
    expect(noted.container.textContent).toBe('event E90 · job.failed')
  })

  it('sits above a row target', () => {
    render(<RecordLink kind="delivery" id={12} href="#/x" />)
    expect(screen.getByRole('link').closest('.z-10')?.className).toContain('relative')
  })

  it('draws a deleted record struck, without a link, and says so in its Peek', async () => {
    render(<RecordLink kind="delivery" id={12} href="#/x" deleted />)
    const id = screen.getByText('D12')
    expect(id.tagName).toBe('SPAN')
    expect(id.getAttribute('href')).toBeNull()
    expect(id.getAttribute('aria-disabled')).toBe('true')
    expect(id.className).toContain('line-through')
    expect(id.tabIndex).toBe(0)
    act(() => id.focus())
    expect((await screen.findByRole('tooltip')).textContent).toContain('deleted')
  })

  it('opens a Peek with kind, state and age on focus', async () => {
    const at = Math.floor(Date.now() / 1000) - 9000
    render(<RecordLink kind="delivery" id={12} href="#/x" state="delivered" at={at} />)
    expect(screen.queryByRole('tooltip')).toBeNull()
    act(() => screen.getByRole('link').focus())
    const card = await screen.findByRole('tooltip')
    expect(card.textContent).toContain('delivery')
    expect(card.textContent).toContain('D12')
    expect(card.textContent).toContain('delivered')
    expect(card.textContent).toContain('2h')
  })

  it('opens no Peek when j/k focus its list row link', async () => {
    render(<RecordLink kind="run" id={4} href="#/x" card={<span>custom card</span>} row />)
    vi.useFakeTimers()
    act(() => focusRow(screen.getByRole('link')))
    await act(() => vi.runAllTimersAsync())
    vi.useRealTimers()
    expect(document.activeElement).toBe(screen.getByRole('link'))
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('shows a custom card on focus in place of the state and age card', async () => {
    render(<RecordLink kind="run" id={4} href="#/x" state="delivered" card={<span>custom card</span>} />)
    act(() => screen.getByRole('link').focus())
    const card = await screen.findByRole('tooltip')
    expect(card.textContent).toBe('custom card')
  })

  it('has no Peek without a state, an age or a deleted mark', () => {
    render(<RecordLink kind="delivery" id={12} href="#/x" />)
    act(() => screen.getByRole('link').focus())
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('writes a text id as `kind id`', () => {
    expect(recordPrefix('session', 'item:203:coder:1')).toBe('session item:203:coder:1')
    expect(recordPrefix('delivery', '12')).toBe('D12')
  })
})

describe('recordHref', () => {
  it('sends a task to its page and any other table to its record route', () => {
    expect(recordHref('task', 'DEMO-101')).toBe('#/task/DEMO-101')
    expect(recordHref('delivery', 12)).toBe('#/patrol/record/delivery/12')
    expect(recordHref('call', '77')).toBe('#/patrol/record/call/77')
  })

  it('encodes an id with a slash or a colon', () => {
    expect(recordHref('mr', 'https://git.example/g/p/-/merge_requests/7')).toBe(
      '#/patrol/record/mr/https%3A%2F%2Fgit.example%2Fg%2Fp%2F-%2Fmerge_requests%2F7',
    )
    expect(recordHref('session', 'item:203:coder:1')).toBe('#/patrol/record/session/item%3A203%3Acoder%3A1')
  })
})

describe('recordFields', () => {
  const rec: RecordView = {
    table: 'delivery',
    id: '1',
    owner: 'bus',
    in: [],
    fields: [
      { name: 'id', type: 'INTEGER', value: 1 },
      { name: 'at', type: 'INTEGER', value: 1_700_000_000 },
      { name: 'taken_at', type: 'INTEGER', value: 1_700_000_100 },
      { name: 'attempts', type: 'INTEGER', value: 3 },
      { name: 'cause_event', type: 'INTEGER', value: 4021, ref: { table: 'event', column: 'seq', id: '4021' } },
      { name: 'task', type: 'TEXT', value: 'DEMO-101', ref: { table: 'task', column: 'key', id: 'DEMO-101' } },
      { name: 'payload', type: 'json', value: { job: 'ci' } },
      { name: 'created', type: 'TEXT', value: 'x' },
    ],
  }
  const by = (name: string) => recordFields(rec).find(f => f.key === name)

  it('turns a reference into a RecordLink field with its route', () => {
    expect(by('cause_event')?.ref).toEqual({ kind: 'event', id: '4021', href: '#/patrol/record/event/4021' })
    expect(by('task')?.ref).toEqual({ kind: 'task', id: 'DEMO-101', href: '#/task/DEMO-101' })
    expect(by('id')?.ref).toBeUndefined()
  })

  it('flags the integer time columns only', () => {
    expect(by('at')?.time).toBe(true)
    expect(by('taken_at')?.time).toBe(true)
    expect(by('attempts')?.time).toBeUndefined()
    expect(by('created')?.time).toBeUndefined()
  })

  it('keeps a json column as its value', () => {
    expect(by('payload')?.value).toEqual({ job: 'ci' })
  })
})
