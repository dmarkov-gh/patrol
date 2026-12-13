import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { isNoteCopy } from '../../lib/events'
import { director } from '../../live/director'
import { Timeline } from '../../live/timeline'
import { Activity, callLine, folded, fromCard, items, useActivityCount } from './activity'

import type { Event } from '../../api/journal'
import type { TaskDetail, TaskRow } from '../../lib/types'

const getJournal = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), getJournal }))

beforeEach(() => getJournal.mockResolvedValue([]))
afterEach(() => {
  cleanup()
  director.reset()
})

const row = (events: NonNullable<TaskRow['events']>) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ key: 'K-1', events, can: {} }) as unknown as TaskRow

const detail = (news: { at: number; text: string }[]) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ news, journal: [], shared: [] }) as unknown as TaskDetail

const events = [
  { text: 'a: seen-not', at: '1m', ts: 300, fresh: true },
  { text: 'b: pending', ts: 200, for_foreman: true },
]

describe('Activity unseen mark', () => {
  it('marks only the events the user has not seen', () => {
    const news = [
      { at: 300, text: 'a: seen-not' },
      { at: 200, text: 'b: pending' },
      { at: 100, text: 'c: old' },
    ]
    for (const d of [null, detail(news)]) {
      const fresh = items(row(events), d).flatMap(it => (it.kind === 'event' && it.fresh ? [it.text] : []))
      expect(fresh).toEqual(['a: seen-not'])
    }
  })

  it('keeps a fresh event that History lacks', () => {
    const news = [{ at: 100, text: 'c: old' }]
    const fresh = items(row(events), detail(news)).flatMap(it => (it.kind === 'event' && it.fresh ? [it.text] : []))
    expect(fresh).toEqual(['a: seen-not'])
  })

  it('keeps for foreman on a pending-only row', () => {
    const news = [
      { at: 300, text: 'a: seen-not' },
      { at: 200, text: 'b: pending' },
    ]
    for (const d of [null, detail(news)]) {
      const foreman = items(row(events), d).flatMap(it => (it.kind === 'event' && it.forForeman ? [it.text] : []))
      expect(foreman).toEqual(['b: pending'])
    }
  })

  it('tags a pending event for foreman, not planner', () => {
    render(<Activity t={row(events)} taskKey="K-1" detail={null} />)
    expect(screen.getByText('for foreman')).toBeTruthy()
    expect(screen.queryByText('for planner')).toBeNull()
  })

  it('keeps every fresh row out of the fold', () => {
    const news = Array.from({ length: 8 }, (_, i) => ({ at: 100 + i, text: `r${i}` }))
    const t = row([{ text: 'r0', ts: 100, fresh: true }])
    const list = items(t, detail(news))
    expect(folded(list, new Set()).some(it => it.kind === 'more')).toBe(false)
    expect(folded(items(row([]), detail(news)), new Set()).some(it => it.kind === 'more')).toBe(true)
  })

  it('shows one new tag per unseen row and none after Seen', () => {
    const news = [
      { at: 300, text: 'a: seen-not' },
      { at: 200, text: 'b: pending' },
    ]
    const { container, rerender } = render(<Activity t={row(events)} taskKey="K-1" detail={detail(news)} />)
    expect(screen.getAllByText('new')).toHaveLength(1)
    expect(container.querySelector('.bg-accent.rounded-full')).toBeNull()

    const seen = row([{ text: 'b: pending', ts: 200, for_foreman: true }])
    rerender(<Activity t={seen} taskKey="K-1" detail={detail(news)} />)
    expect(screen.queryByText('new')).toBeNull()
  })
})

describe('Activity heads', () => {
  it('draws the actor of a Talk row and of an event row as a head', () => {
    const d = withJournal([{ at: 1001, kind: 'comment', text: 'a note' }])
    const { container } = render(<Activity t={row(events)} taskKey="K-1" detail={d} />)
    const boxes = [...container.querySelectorAll('svg.critter')].map(s => s.getAttribute('viewBox'))
    expect(boxes.length).toBeGreaterThanOrEqual(2)
    for (const box of boxes) expect(box).toMatch(/^\d+ -?\d+ /)
    expect(boxes).not.toContain('0 0 64 58')
  })
})

describe('Activity rows', () => {
  beforeEach(() => localStorage.clear())

  it('counts card rows in the window of 10', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const d = {
      news: [],
      journal: Array.from({ length: 35 }, (_, i) => ({ at: 100 + i, kind: 'comment', text: `msg ${i}` })),
      shared: [],
    } as unknown as TaskDetail
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    expect(screen.getAllByText(/^msg \d+$/)).toHaveLength(10)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 25' }))
    expect(screen.getAllByText(/^msg \d+$/)).toHaveLength(20)
  })
})

const ev = (seq: number, over: Partial<Event> = {}): Event => ({
  seq,
  at: 1000 + seq,
  kind: 'say',
  actor: 'user',
  task: 'K-1',
  session: 'K-1',
  ...over,
})

// The journal rows of one note: the card's `comment` and the `say` its message left.
const note = (text: string) => [ev(1, { kind: 'comment', text }), ev(2, { text })]

const withJournal = (
  journal: { at: number; kind: string; text: string; message?: number; files?: { kind: string; name: string }[] }[],
  over: Partial<TaskDetail> = {},
) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ news: [], journal, shared: [], ...over }) as unknown as TaskDetail

function Count({ detail, taskKey = 'K-1' }: { detail: TaskDetail; taskKey?: string }) {
  return <span data-testid="count">{useActivityCount(undefined, taskKey, detail).total}</span>
}

describe('Activity notes', () => {
  beforeEach(() => localStorage.clear())

  it('shows a note from the form as one row and counts it once', async () => {
    getJournal.mockResolvedValue(note('how is it going?'))
    const d = withJournal([{ at: 1001, kind: 'comment', text: 'how is it going?' }])
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    render(<Count detail={d} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getAllByText('how is it going?')).toHaveLength(1)
    expect(screen.queryByText(/→ K-1/)).toBeNull()
    expect(screen.getByText('to planner', { exact: false })).toBeTruthy()
    await waitFor(() => expect(screen.getByTestId('count').textContent).toBe('1'))
  })

  it('shows the files of a note from its delivery, images inline and the rest as links', () => {
    const files = [
      { kind: 'image', name: 'shot.png' },
      { kind: 'doc', name: 'run.log' },
    ]
    const d = withJournal([{ at: 1001, kind: 'comment', text: 'see these', message: 9, files }])
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    expect(screen.getByRole<HTMLImageElement>('img', { name: 'shot.png' }).getAttribute('src')).toBe(
      '/patrol/api/delivery/9/file/1',
    )
    expect(screen.getByRole('link', { name: 'run.log' }).getAttribute('href')).toBe('/patrol/api/delivery/9/file/2')
  })

  it('shows the files of an answer from its delivery', () => {
    const d = withJournal([
      { at: 1001, kind: 'ask.answered', text: 'the log', message: 4, files: [{ kind: 'doc', name: 'a.log' }] },
    ])
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    expect(screen.getByRole('link', { name: 'a.log' }).getAttribute('href')).toBe('/patrol/api/delivery/4/file/1')
  })

  it('hides only the user’s say to the task’s own planner', () => {
    expect(fromCard(ev(1))).toBe(true)
    expect(fromCard(ev(2, { actor: 'chat', payload: { sender: 'chat-a' } }))).toBe(false)
    expect(fromCard(ev(3, { actor: 'patrol' }))).toBe(false)
    expect(fromCard(ev(4, { session: 'K-1:sh' }))).toBe(false)
    expect(fromCard(ev(5, { actor: 'chat', payload: { sender: 'chat-K-1' } }))).toBe(true)
    expect(fromCard(ev(6, { actor: 'chat' }))).toBe(false)
  })

  it('still shows a say from a session to planner', async () => {
    getJournal.mockResolvedValue([ev(1, { actor: 'chat', payload: { sender: 'chat-a' }, text: 'hello planner' })])
    render(<Activity t={row([])} taskKey="K-1" detail={withJournal([])} />)
    await waitFor(() => expect(screen.getByText('→ K-1 · hello planner')).toBeTruthy())
  })

  it("shows the planner's reply to a note once", async () => {
    const text = 'Done: the design is up.\nSecond line.'
    // A task of its own: the journal store of a key outlives a test.
    const reply = { actor: 'planner', task: 'K-2', session: 'user', payload: { sender: 'K-2' } }
    getJournal.mockResolvedValue([
      ev(1, { kind: 'planner.answered', actor: 'planner', task: 'K-2', session: 'K-2', text }),
      ev(2, { ...reply, text }),
      ev(3, { ...reply, text: 'One more thing' }),
    ])
    const d = withJournal([{ at: 1001, kind: 'planner.answered', text }])
    render(<Activity t={row([])} taskKey="K-2" detail={d} />)
    render(<Count detail={d} taskKey="K-2" />)
    await waitFor(() => expect(screen.getByText(/One more thing/)).toBeTruthy())
    expect(screen.getAllByText(/Second line\./)).toHaveLength(1)
    expect(screen.getByText('to you', { exact: false })).toBeTruthy()
    expect(screen.getAllByText('Planner').length).toBeGreaterThan(0)
    await waitFor(() => expect(screen.getByTestId('count').textContent).toBe('2'))
  })

  it('shows planner.asked with its options, the chosen one marked', async () => {
    const kind = 'planner.asked'
    const ask = {
      id: 5,
      at: 1001,
      question: 'Tag now?\nthe lesson part is open',
      options: [
        { key: 'now', label: 'Tag now', action: '' },
        { key: 'wait', label: 'Wait', action: '' },
      ],
      answered: 1100,
      answer_key: 'wait',
    }
    const d = withJournal([{ at: 1001, kind, text: 'Tag now?' }], { asks: [ask] })
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getAllByText(/the lesson part is open/)).toHaveLength(1)
    expect(screen.getByText('asked you', { exact: false })).toBeTruthy()
    expect(screen.getByText('Wait').className).toContain('t-done')
    expect(screen.getByText('Tag now').className).not.toContain('t-done')
    expect(screen.getByText('Wait').querySelector('svg')).toBeTruthy()
  })

  it('hides an open planner.asked question until it is answered', async () => {
    const kind = 'planner.asked'
    // A task of its own: the journal store of a key outlives a test.
    const ask = {
      id: 5,
      at: 1001,
      question: 'Tag now?\nthe lesson part is open',
      options: [{ key: 'now', label: 'Tag now', action: '' }],
      answered: 0,
    }
    const d = withJournal([{ at: 1001, kind, text: 'Tag now?' }], { asks: [ask] })
    expect(items(undefined, d)).toEqual([])
    render(<Activity t={row([])} taskKey="K-3" detail={d} />)
    render(<Count detail={d} taskKey="K-3" />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.queryByText('asked you', { exact: false })).toBeNull()
    expect(screen.queryByText(/the lesson part is open/)).toBeNull()
    expect(screen.queryByText('Tag now')).toBeNull()
    await waitFor(() => expect(screen.getByTestId('count').textContent).toBe('0'))
  })

  it('shows the answer to a planner question as the user’s own row, not a note', async () => {
    const d = withJournal([{ at: 1100, kind: 'ask.answered', text: 'Wait' }])
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getByText('answered planner', { exact: false })).toBeTruthy()
    expect(screen.queryByText('to planner', { exact: false })).toBeNull()
    expect(screen.getAllByText('Wait')).toHaveLength(1)
  })

  it('keeps one line for a note on the Patrol page', async () => {
    getJournal.mockResolvedValue(note('one line'))
    render(<Timeline filter={{}} hide={isNoteCopy} />)
    await waitFor(() => expect(screen.getByText('→ K-1 · one line')).toBeTruthy())
    expect(screen.queryByText('one line')).toBeNull()
  })
})

describe('Activity call line', () => {
  const placeholder = () => screen.getByLabelText<HTMLTextAreaElement>('Write to planner').placeholder

  it.each([
    ['ready', 3, 'Planner starts on 3 notes'],
    ['ready', 1, 'Planner starts on 1 note'],
    ['', 2, "2 notes waiting for the planner's next start"],
    ['running', 2, 'Planner is running'],
    ['waiting', 1, 'Planner waits for your answer'],
    ['locked', 2, 'The research chat holds the task'],
    ['ready', 0, ''],
    ['', 0, ''],
  ])('words call %j with %j waiting', (call, waiting, want) => {
    const d = withJournal([], { call, waiting })
    expect(callLine(d)).toBe(want)
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    if (want) expect(screen.getByText(want)).toBeTruthy()
    expect(placeholder().includes('Planner starts on it')).toBe(call === 'ready')
  })

  it('locks the composer with the reason while the research chat is open', () => {
    const reason = 'The research chat holds this task · close it first'
    for (const [t, d] of [
      [row([]), withJournal([], { call: 'locked' })],
      [Object.assign(row([]), { chat: 'chat-K-1' }), withJournal([])],
    ] as const) {
      render(<Activity t={t} taskKey="K-1" detail={d} />)
      const box = screen.getByLabelText<HTMLTextAreaElement>('Write to planner')
      expect(box.disabled).toBe(true)
      expect(box.placeholder).toBe(reason)
      const send = screen.getByRole('button', { name: /^Send/ })
      expect(send.getAttribute('aria-disabled')).toBe('true')
      expect(send.getAttribute('title')).toBe(reason)
      cleanup()
    }

    render(<Activity t={row([])} taskKey="K-1" detail={withJournal([], { call: 'ready' })} />)
    expect(screen.getByLabelText<HTMLTextAreaElement>('Write to planner').disabled).toBe(false)
  })

  it('shows what the research chat handed in as its own row, once', async () => {
    const text = 'Plan agreed: two parts.\nDesign stored.'
    getJournal.mockResolvedValue([
      ev(1, { kind: 'chat.result', actor: 'chat', session: 'chat-K-1', text }),
      ev(2, { kind: 'say', actor: 'chat', payload: { sender: 'chat-K-1' }, text }),
    ])
    const d = withJournal([{ at: 1001, kind: 'chat.result', text }])
    expect(fromCard(ev(1, { kind: 'chat.result' }))).toBe(true)
    render(<Activity t={row([])} taskKey="K-1" detail={d} />)
    render(<Count detail={d} />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getAllByText(/Design stored\./)).toHaveLength(1)
    expect(screen.getByText('Research chat')).toBeTruthy()
    expect(screen.getByText('closed with this result', { exact: false })).toBeTruthy()
    await waitFor(() => expect(screen.getByTestId('count').textContent).toBe('1'))
  })

  it('tells before the first run that planner reads the post when it starts', () => {
    const first = Object.assign(row([]), { can: { start: true } })
    const d = withJournal([], { call: '', waiting: 2 })
    expect(callLine(d, true)).toBe("2 notes waiting for the planner's start")
    render(<Activity t={first} taskKey="K-1" detail={d} />)
    expect(screen.getByText("2 notes waiting for the planner's start")).toBeTruthy()
    expect(placeholder()).toContain('Planner reads it when it starts')
  })
})
