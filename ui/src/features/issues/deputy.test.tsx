import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  decisionText,
  DEPUTY,
  Deputy,
  deputyActs,
  deputyEntries,
  DEPUTY_ID,
  deputyLook,
  DeputyRecord,
  deputySpot,
  DeputyTile,
  useDeputyStandIn,
  type DeputyBoard,
} from './deputy'
import { BoardFixture, setTeam } from '../../sdk'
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
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  )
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
    expect(level('level 3').textContent).toBe('III')
    fireEvent.click(level('level 3'))
    expect(writes()).toHaveLength(2)
    expect(level('level 2, on now').tagName).toBe('SPAN')
    expect(level('level 2, on now').textContent).toBe('II')
    fireEvent.click(level('Confirm: Turn on level III?'))
    await waitFor(() => expect(writes().at(2)).toEqual(['deputy', { level: '3' }]))
  })

  it('raises in the desk’s menu as a safe act, so its second press is not red', () => {
    const d = { ...FULL, level: '2' }
    const up = deputyEntries(d).find(e => e.in === 'level' && e.row.level === '3')
    expect(up && deputyActs(d, up, () => {})[0]).toMatchObject({ confirm: 'Turn on level III?', safe: true })
  })

  it('is off while none is chosen, every level a button, and asks to choose', () => {
    show({ ...FULL, level: '' })
    open()
    expect(within(screen.getByRole('group', { name: 'Deputy level' })).getAllByRole('button')).toHaveLength(4)
    expect(screen.getByRole('button', { name: /· not set/ })).toBeTruthy()
    expect(screen.getByText(/Choose a level/)).toBeTruthy()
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

  it('lead to the rules on Instructions, filtered to their target', () => {
    const row = (id: number, state: string, target = 'issues.deputy') => ({
      id,
      state,
      target,
      text: 'R',
      source: 'user',
    })
    const instructions = [row(1, 'on'), row(2, 'off-asked'), row(3, 'proposed'), row(4, 'on', 'tasks.request')]
    const board = (rows: typeof instructions) => (
      <BoardFixture.Provider value={testBoard({ deputy: FULL, instructions: rows })}>
        <Deputy />
      </BoardFixture.Provider>
    )
    const { rerender } = render(board([]))
    open()
    const link = () => within(part('rules')).getByRole('link')
    expect(link().textContent).toBe('Rules→')
    rerender(board(instructions))
    expect(link().textContent).toBe('Rules2→')
    expect(link().getAttribute('href')).toMatch(/#\/patrol\/instructions$/)
    fireEvent.click(link())
    expect(localStorage.getItem('patrol:patrol:instructions:target-id')).toBe('"issues.deputy"')
  })

  it('unfold a reason the two lines cut', () => {
    Object.defineProperty(HTMLElement.prototype, 'scrollHeight', { configurable: true, get: () => 500 })
    try {
      show({ ...FULL, decisions: [{ ...decided, why: 'a long reason' }] })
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

describe('the recheck', () => {
  type Row = NonNullable<NonNullable<DeputyBoard['recheck']>['rows']>[number]
  const base = { counted: 3, of: 10 }
  const row = (item: number, over: Partial<Row> = {}): Row => ({ item, title: 'T' + item, answer: 'Land', ...over })
  const answered = { answered: NOW - 60, why: 'W' }

  it('says its results and links each issue and the filed one', () => {
    const rows = [row(7, { ...answered, filed: 12, widened: true }), row(8, { ...answered, right: true })]
    show({ ...FULL, recheck: { ...base, checked: 2, wrong: 1, widened: 1, sent: NOW - 90, rows } })
    open('checks')
    const text = part('checks').textContent
    expect(text).toContain('2 rechecked · 1 wrong · 1 widened rights')
    expect(text).toContain('Land · wrong, widened rights')
    expect(text).toContain('Land · right')
    expect(text).toContain('3 of 10 counted')
    const hrefs = within(part('checks'))
      .getAllByRole('link')
      .map(a => a.getAttribute('href')?.split('/').at(-1))
    expect(hrefs).toEqual(['7', '12', '8'])
    const filed = within(part('checks')).getByRole('link', { name: 'Filed #12' })
    expect(filed.closest('a[data-list-row]')).toBeNull()
    expect(part('checks').querySelector('a[data-list-row]')?.textContent).toContain('1m')
  })

  it.each<[string, DeputyBoard['recheck'], string[]]>([
    [
      'waits for guard',
      { ...base, waiting: 1, sent: NOW - 7200, rows: [row(7)] },
      ['1 waits for guard 2h', 'Land · waits for guard'],
    ],
    ['has two waiting', { ...base, waiting: 2, sent: NOW - 7200, rows: [row(7), row(8)] }, ['2 wait for guard 2h']],
    ['got no answer', { ...base, lost: 1, sent: NOW - 7200, rows: [row(7)] }, ['1 with no answer', 'Land · no answer']],
    ['only counts', base, ['3 of 10 counted', 'No recheck yet.']],
  ])('%s', (_, recheck, want) => {
    show({ ...FULL, recheck })
    open('checks')
    for (const w of want) expect(part('checks').textContent).toContain(w)
  })

  it('has no part before the first issue counts', () => {
    show(FULL)
    open()
    expect(document.getElementById(`${DEPUTY_ID}-checks`)).toBeNull()
  })
})

describe('the summary', () => {
  const summary: NonNullable<DeputyBoard['summaries']>[number] = {
    id: 3,
    since: NOW - 10 * 3600,
    until: NOW - 3600,
    cause: 'return',
    at: NOW - 3600,
    tokens: 6000,
    opening: 'All is done, yet #8 fell.',
    lines: [
      { section: 'mistakes', items: [8], at: NOW, text: 'Checks fell twice' },
      { section: 'landed', items: [7, 9], at: NOW, text: '#7 is mended', reload: true, plain: true },
      { section: 'stops', items: [8, 9], at: NOW, text: '2h stood for #8' },
    ],
  }
  const earlier = { ...summary, id: 2, read: true, opening: undefined, until: NOW - 6 * 3600 }
  const sheet = () => screen.getByRole('article')
  const refs = (el: HTMLElement) =>
    within(el)
      .getAllByRole('link')
      .map(a => a.getAttribute('href')?.split('/').at(-1))

  it('stands in the folded block until Read, each line a link to its issues', async () => {
    show({ ...FULL, summaries: [summary, earlier] })
    const head = screen.getAllByRole('button')[0]
    if (head.getAttribute('aria-expanded') === 'true') fireEvent.click(head)
    expect(document.getElementById(`${DEPUTY_ID}-decisions`)).toBeNull()
    expect(sheet().getAttribute('aria-label')).toBe('Since your last read · 9h')
    expect(refs(within(sheet()).getByRole('region', { name: 'Went wrong' }))).toEqual(['8'])
    const landed = within(sheet()).getByRole('region', { name: 'Landed' })
    expect(refs(landed)).toEqual(['7', '9'])
    expect(landed.textContent).toContain('Landed 2')
    expect(landed.textContent).toContain('reload · in patrol’s words')
    expect(refs(within(sheet()).getByRole('region', { name: 'Work stood' }))).toEqual(['8', '9'])
    fireEvent.click(within(sheet()).getByRole('button', { name: 'Read' }))
    await waitFor(() => expect(writes()).toEqual([['deputy-summary-read', { id: 3 }]]))
  })

  it('opens an earlier one from Summaries, its period in place of an opening', () => {
    show({ ...FULL, summaries: [earlier] })
    open('summaries')
    expect(screen.queryByRole('article')).toBeNull()
    fireEvent.click(
      within(part('summaries')).getByRole('button', { name: /^4h · on return · 2 landed, 1 went wrong, work stood/ }),
    )
    expect(within(sheet()).getByRole('heading', { name: 'Summary · 4h · on return · read' })).toBeTruthy()
    expect(within(sheet()).queryByRole('button', { name: 'Read' })).toBeNull()
    expect(within(part('summaries')).queryByRole('button', { name: /^Summarize/ })).toBeNull()
  })

  it('marks the tile and the spot until it is read, also while it judges', () => {
    const judging = [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }]
    const forms = (d: DeputyBoard) => (
      <>
        <DeputyTile d={d} />
        {deputySpot(d)?.node}
      </>
    )
    const { rerender } = render(forms({ ...FULL, judging, summaries: [summary] }))
    const links = screen.getAllByRole('link', { name: /unread summary/ })
    expect(links.map(a => a.querySelector('.badge-t')?.textContent)).toEqual(['1', '1'])
    rerender(forms({ ...FULL, judging, summaries: [earlier] }))
    expect(document.querySelector('.badge-t')).toBeNull()
  })
})

describe('the record', () => {
  it('shows a verdict’s approver by nick and the run’s model', () => {
    const member = { role: DEPUTY, kind: DEPUTY, nick: 'Depnick', title: 'Deputy', what: '' }
    setTeam([{ id: 'd', title: 'D', what: '', members: [member] }])
    const verdicts = [{ approver: DEPUTY, level: 3, started: NOW, ended: NOW, pick: 'Go', model: 'opus-x' }]
    const d: DeputyBoard = { ...FULL, history: [{ ask: 5, item: 7, title: 'Seven', outcome: 'open', verdicts }] }
    const row = { ...decided, by: [DEPUTY], tokens: 42000 }
    render(<DeputyRecord d={d} e={{ in: 'decision', key: 'k', row }} acts={[]} onIssue={vi.fn()} />)
    const head = screen.getByText('groom: Go', { selector: 'p' }).parentElement?.textContent ?? ''
    expect(head.split('Depnick')).toHaveLength(2)
    expect(head).toContain('42k')
    expect(head).not.toContain('by rule')
    expect(screen.getByText('Go · opus-x')).toBeTruthy()
    expect(screen.getByText('Depnick', { selector: 'dd' })).toBeTruthy()
  })
})

describe('the words', () => {
  const decision = { item: 7, title: 'Seven', act: 'answer', outcome: 'judged', at: NOW }
  it.each<[string, Partial<Decision>, string]>([
    ['hidden', { hidden: true }, 'verdict hidden until you answer'],
    ['unsure', { result: 'unsure', why: 'no log' }, 'verdict unsure'],
    ['passed', { pick: 'Go' }, 'verdict Go'],
    ['not given yet', {}, 'judging now'],
    ['of an idle issue it would leave', { act: 'idle', outcome: 'would' }, 'would leave to you'],
    ['of an idle issue', { act: 'idle', outcome: 'left' }, 'left to you'],
    ['answered', { outcome: 'did', pick: 'Go' }, 'Go'],
    ['it would give', { outcome: 'would', pick: 'Go' }, 'would answer Go'],
    ['left with a verdict', { outcome: 'left', pick: 'Go' }, 'left to you, verdict Go'],
    ['held with a verdict', { outcome: 'held', pick: 'Go' }, 'held for you, verdict Go'],
  ])('of a decision %s', (_, over, want) => expect(decisionText({ ...decision, ...over })).toBe(want))
})

describe('the critter', () => {
  const quiet: DeputyBoard = { ...FULL, history: undefined }
  const fresh = { ask: 5, item: 7, title: 'S', act: 'answer', outcome: 'did', at: NOW - 5 }
  it.each<[string, DeputyBoard, ReturnType<typeof deputyLook>]>([
    ['sleeps at off', { ...FULL, level: 'off' }, { name: 'off', mood: 'idle', tone: 'idle' }],
    [
      'judges',
      { ...FULL, judging: [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }] },
      { name: '1 judging', mood: 'busy', tone: 'work' },
    ],
    ['rests', FULL, { name: '1', mood: 'waits' }],
    ['sleeps with no level chosen', { ...quiet, level: '' }, { name: 'off', mood: 'idle', tone: 'idle' }],
    ['seals a new answer', { ...quiet, decisions: [fresh] }, { name: '1 verdict', mood: 'waits', tone: 'done' }],
    [
      'takes back a new answer sent back',
      { ...quiet, decisions: [fresh], history: FULL.history },
      { name: '1 rework', mood: 'busy', tone: 'work' },
    ],
  ])('%s', (_, d, want) => expect(deputyLook(d, NOW)).toEqual(want))
})

describe('the spot', () => {
  const asked = { ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }
  const unread = { id: 3, since: NOW - 60, until: NOW, cause: 'return', at: NOW, tokens: 1, lines: [] }
  it.each<[string, Partial<DeputyBoard>, boolean]>([
    ['judging', { judging: [asked] }, true],
    ['with no level chosen', { level: '', judging: [asked], summaries: [unread] }, false],
    ['with an unread summary', { summaries: [unread] }, true],
    ['idle, every summary read', { summaries: [{ ...unread, read: true }] }, false],
    ['at off', { level: 'off', judging: [asked], summaries: [unread] }, false],
  ])('%s', (_, over, there) => expect(!!deputySpot({ ...FULL, ...over })).toBe(there))

  it('is an issue’s only while judging that issue, without its chip', () => {
    const d: DeputyBoard = { ...FULL, judging: [asked], summaries: [unread] }
    expect(deputySpot(d, 9)).toBeUndefined()
    expect(deputySpot({ ...d, judging: [] }, 2)).toBeUndefined()
    // The folded hero's row drops a `noChip` spot.
    expect([deputySpot(d)?.noChip, deputySpot(d, 2)?.noChip]).toEqual([true, false])
    render(deputySpot(d, 2)?.node)
    const hrefs = screen.getAllByRole('link').map(a => a.getAttribute('href'))
    expect(hrefs.filter(h => h?.includes('issues/issue/'))).toEqual([])
  })

  it('links each judged issue once and the deputy from its head and critter', () => {
    const judging = [asked, { ...asked, ask: 4 }, { ...asked, ask: 5, item: 9 }]
    render(deputySpot({ ...FULL, judging })?.node)
    const hrefs = screen.getAllByRole('link').map(a => a.getAttribute('href')?.replace(/^.*#\//, ''))
    expect(hrefs).toEqual([
      expect.stringMatching(/steward-deputy$/),
      expect.stringMatching(/steward-deputy$/),
      'issues/issue/2',
      'issues/issue/9',
    ])
    expect(screen.getByRole('link', { name: /level 1 · judges #2, #9/ })).toBeTruthy()
  })
})

describe('the stand-in', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => vi.useRealTimers())

  const at = { ...decided, at: NOW }
  const Probe = ({ d }: { d: DeputyBoard }) => <span>{useDeputyStandIn(d)?.who ?? 'none'}</span>
  const who = () => document.body.textContent

  it('plays a new verdict, then its rework, each for a moment, none the first board holds', () => {
    vi.useFakeTimers()
    const board = { ...FULL, history: undefined }
    const decisions = [at, { ...at, ask: 11 }]
    const passed = () => act(() => void vi.advanceTimersByTime(6000))
    const { rerender } = render(<Probe d={{ ...board, decisions: [at] }} />)
    expect(who()).toBe('none')
    rerender(<Probe d={{ ...board, decisions }} />)
    expect(who()).toBe(DEPUTY)
    passed()
    expect(who()).toBe('none')
    const history = [{ ask: 11, item: 7, title: 'Seven', outcome: 'reworked' }]
    rerender(<Probe d={{ ...board, decisions, history }} />)
    expect(who()).toBe(DEPUTY)
    passed()
    expect(who()).toBe('none')
  })

  const board: DeputyBoard = { ...FULL, history: undefined, decisions: [] }
  const passed = () => act(() => void vi.advanceTimersByTime(6000))
  // The board before any verdict, so a later one is unplayed.
  const seeded = () => render(<Probe d={board} />).unmount()

  it('plays after a remount a verdict not yet shown, once', () => {
    vi.useFakeTimers()
    seeded()
    const late = { ...board, decisions: [{ ...at, at: NOW - 300 }] }
    const first = render(<Probe d={late} />)
    expect(who()).toBe(DEPUTY)
    passed()
    first.unmount()
    const again = render(<Probe d={late} />)
    expect(who()).toBe('none')
    again.unmount()
    render(<Probe d={{ ...board, decisions: [{ ...at, ask: 11, at: NOW - 700 }] }} />)
    expect(who()).toBe('none')
  })

  it('waits for a visible page', () => {
    vi.useFakeTimers()
    seeded()
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const turn = (to: DocumentVisibilityState) => {
      visibility.mockReturnValue(to)
      act(() => void document.dispatchEvent(new Event('visibilitychange')))
    }
    render(<Probe d={{ ...board, decisions: [at] }} />)
    expect(who()).toBe('none')
    passed()
    turn('visible')
    expect(who()).toBe(DEPUTY)
    turn('hidden')
    passed()
    turn('visible')
    expect(who()).toBe(DEPUTY)
    passed()
    expect(who()).toBe('none')
    visibility.mockRestore()
  })

  it('does not play while the deputy only judges', () => {
    const { rerender } = render(<Probe d={{ ...FULL, decisions: [] }} />)
    rerender(
      <Probe
        d={{ ...FULL, decisions: [], judging: [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: NOW }] }}
      />,
    )
    expect(who()).toBe('none')
  })
})
