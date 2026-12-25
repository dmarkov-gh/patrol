import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { decisionText, Deputy, DEPUTY_ID, deputyLook, DeputyTile, type DeputyBoard } from './deputy'
import { BoardFixture } from '../../sdk'
import { testBoard } from '../../sdk/testing'

const sent = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('{"ok":true}')))
const writes = () =>
  sent.mock.calls
    .filter(([, init]) => init?.method === 'POST')
    .map(([url, init]): [string, unknown] => [
      url.replace('/patrol/', ''),
      init?.body instanceof URLSearchParams && JSON.parse(init.body.get('args') ?? ''),
    ])

beforeEach(() => {
  Reflect.set(globalThis, 'innerWidth', 390)
  vi.stubGlobal('fetch', sent)
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vi.unstubAllGlobals()
})

const NOW = Math.floor(Date.now() / 1000)

type Decision = NonNullable<DeputyBoard['decisions']>[number]

const decided: Decision = {
  ask: 5,
  item: 7,
  title: 'Seven',
  step: 'groom',
  act: 'answer',
  outcome: 'did',
  pick: 'Go',
  at: NOW - 900,
}

const FULL: DeputyBoard = {
  level: '1',
  levels: [
    { level: 'off', does: 'every ask is yours' },
    { level: '1', does: 'small grooms', tokens: 38000, measured: true },
    { level: '2', does: 'also large grooms', tokens: 96000, measured: true },
    { level: '3', does: 'also mockups' },
  ],
  today_tokens: 14000,
  decisions: [decided],
  left: [{ id: 42, ask: 6, item: 8, title: 'Eight', act: 'answer', why: 'the mockup is above level 1', at: NOW }],
  standing: [{ id: 21, decision: 'Ask me about a new dependency', at: NOW }],
  history: [{ ask: 5, item: 7, title: 'Seven', outcome: 'reworked' }],
}

const show = (deputy: DeputyBoard) =>
  render(
    <BoardFixture.Provider value={testBoard({ deputy })}>
      <Deputy />
    </BoardFixture.Provider>,
  )
const part = (name: string) => {
  const el = document.getElementById(`${DEPUTY_ID}-${name}`)
  if (!el) throw new Error('no part ' + name)
  return el
}
// A fold outlives its page, so an unfolded one stays.
const unfold = (head: HTMLElement) => head.getAttribute('aria-expanded') === 'false' && fireEvent.click(head)
const open = (...parts: string[]) => {
  unfold(screen.getAllByRole('button')[0])
  for (const p of parts) unfold(within(part(p)).getAllByRole('button')[0])
}
const level = (name: string) => within(screen.getByRole('group', { name: 'Deputy level' })).getByLabelText(name)

describe('the level', () => {
  it('goes down or off on one press and up on the second', async () => {
    show({ ...FULL, level: '2' })
    open()
    fireEvent.click(level('off'))
    await waitFor(() => expect(writes()).toEqual([['deputy', { level: 'off' }]]))
    fireEvent.click(level('level 1'))
    await waitFor(() => expect(writes()).toHaveLength(2))
    fireEvent.click(level('level 3'))
    expect(writes()).toHaveLength(2)
    expect(level('level 2, on now').tagName).toBe('SPAN')
    fireEvent.click(level('Confirm: Turn on level 3?'))
    await waitFor(() => expect(writes().at(2)).toEqual(['deputy', { level: '3' }]))
  })

  it('is a trial while none is chosen, every level a button', () => {
    show({ ...FULL, level: '', trial: true })
    open()
    expect(within(screen.getByRole('group', { name: 'Deputy level' })).getAllByRole('button')).toHaveLength(4)
    expect(screen.getByRole('button', { name: /· trial/ })).toBeTruthy()
  })
})

describe('the lists', () => {
  it('list the decisions in the board’s order behind Show more, each with how its ask ended', () => {
    const records = Array.from({ length: 30 }, (_, n): Decision => {
      const idle = { item: 100 + n, title: 'T', act: 'idle', outcome: 'left', at: NOW - 1000 - n }
      return { ...idle, id: n + 1 }
    })
    show({ ...FULL, decisions: [decided, ...records] })
    open()
    const rows = () => [...part('decisions').querySelectorAll('a[data-list-row]')]
    const first = rows().length
    expect(rows()[0].textContent).toContain('reworked · by rule')
    expect(rows()[1].getAttribute('href')).toMatch(/issues\/issue\/100$/)
    expect(rows()[1].textContent).not.toContain('reworked')
    fireEvent.click(within(part('decisions')).getByRole('button', { name: /Show more/ }))
    expect(rows().length).toBeGreaterThan(first)
  })

  it('keep the rules in a folded line that deletes on the second press and adds on Enter', async () => {
    show(FULL)
    open()
    const head = within(part('standing')).getByRole('button', { name: /^Your rules for the / })
    if (head.getAttribute('aria-expanded') === 'true') fireEvent.click(head)
    expect(within(part('standing')).queryByRole('textbox')).toBeNull()
    unfold(head)
    fireEvent.click(within(part('standing')).getByRole('button', { name: 'Delete the rule' }))
    expect(writes()).toEqual([])
    fireEvent.click(within(part('standing')).getByRole('button', { name: 'Confirm: Delete?' }))
    await waitFor(() => expect(writes()).toEqual([['deputy-standing-drop', { id: 21 }]]))
    const box = within(part('standing')).getByRole('textbox')
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(writes()).toHaveLength(1)
    fireEvent.change(box, { target: { value: 'No land\non Friday ' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(writes().at(1)).toEqual(['deputy-standing-add', { text: 'No land on Friday' }]))
  })

  it('unfold a reason the two lines cut', () => {
    Object.defineProperty(HTMLElement.prototype, 'scrollHeight', { configurable: true, get: () => 500 })
    try {
      show({ ...FULL, left: undefined, decisions: [{ ...decided, why: 'a long reason' }] })
      open()
      const more = within(part('decisions')).getByRole('button', { name: 'Show the whole reason' })
      fireEvent.click(more)
      expect(more.getAttribute('aria-expanded')).toBe('true')
      expect(screen.getByText('a long reason').className).not.toContain('line-clamp-2')
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, 'scrollHeight')
    }
  })
})

describe('the words', () => {
  const decision = { item: 7, title: 'Seven', act: 'answer', outcome: 'judged', at: NOW }
  it.each<[string, Partial<Decision>, string]>([
    ['hidden', { hidden: true }, 'verdict hidden until you answer'],
    ['unsure', { result: 'unsure', why: 'no log' }, 'verdict unsure'],
    ['passed', { pick: 'Go' }, 'verdict Go'],
    ['not given yet', {}, 'judging now'],
    ['of an idle issue on trial', { act: 'idle', outcome: 'would' }, 'would leave to you'],
    ['of an idle issue', { act: 'idle', outcome: 'left' }, 'left to you'],
    ['answered', { outcome: 'did', pick: 'Go' }, 'Go'],
    ['it would give', { outcome: 'would', pick: 'Go' }, 'would answer Go'],
    ['left with a verdict', { outcome: 'left', pick: 'Go' }, 'left to you, verdict Go'],
    ['held with a verdict', { outcome: 'held', pick: 'Go' }, 'held for you, verdict Go'],
  ])('of a decision %s', (_, over, want) => expect(decisionText({ ...decision, ...over })).toBe(want))
})

describe('the critter', () => {
  const quiet: DeputyBoard = { ...FULL, left: undefined, history: undefined }
  const fresh = { ask: 5, item: 7, title: 'S', act: 'answer', outcome: 'did', at: NOW - 5 }
  it.each<[string, DeputyBoard, ReturnType<typeof deputyLook>]>([
    ['sleeps at off', { ...FULL, level: 'off' }, { name: 'off', mood: 'idle', tone: 'idle' }],
    [
      'judges',
      { ...FULL, judging: [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }] },
      { name: '1 judging', mood: 'busy', tone: 'work' },
    ],
    ['rests with asks left to the user', FULL, { name: '1', mood: 'waits' }],
    ['waits on trial', { ...quiet, level: '', trial: true }, { name: 'trial', mood: 'waits' }],
    ['seals a new answer', { ...quiet, decisions: [fresh] }, { name: '1 verdict', mood: 'waits', tone: 'done' }],
    [
      'takes back a new answer sent back',
      { ...quiet, decisions: [fresh], history: FULL.history },
      { name: '1 rework', mood: 'busy', tone: 'work' },
    ],
  ])('%s', (_, d, want) => expect(deputyLook(d, NOW)).toEqual(want))

  it('says the level in words and what it judges, no wait, and leads to the deputy', () => {
    const judging = [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }]
    render(<DeputyTile d={{ ...FULL, judging }} />)
    const link = screen.getByRole('link', { name: /level 1 · judges #2/ })
    expect(link.getAttribute('aria-label')).not.toContain('for you')
    expect(link.getAttribute('href')).toMatch(/#steward-deputy$/)
  })
})
