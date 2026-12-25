import type { ReactNode } from 'react'

import { fireEvent, render, renderHook, screen, within } from '@testing-library/react'
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { Before, ISSUE_CATEGORIES, Lanes, setRegistry } from '../../sdk'
import { summed, testBoard } from '../../sdk/testing'
import { placeCrew } from './hero'
import { activity, Board, closedLines, issueHead, issueTrack, queuedLines, useStewardGroups, waitWord } from './board'
import { StepPeek } from './peek'

import type { IssueCategory, IssueRow, Step, StewardView } from '../../sdk'

let issues: IssueRow[] = []
let width = 1200

vi.mock('../../lib/route', async orig => ({
  ...(await orig<typeof import('../../lib/route')>()),
  useWidth: () => width,
}))

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({ steward: { issues, busy: 0, slots: 1, in_work: 4 } })
  return {
    ...real,
    useBoard: b,
    useLoadedBoard: b,
    useBoardKey: (f: Parameters<typeof real.useBoardKey>[0]) => f(b()),
    useSteward: () => b().steward,
  }
})

const step = (over: Partial<Step>): Step => ({
  id: 1,
  item: 1,
  attempt: 1,
  step: 'code',
  round: 1,
  role: 'coder',
  started: 1,
  output: {},
  ...over,
})

const flowOf = (id: number, over: Partial<NonNullable<IssueRow['flow']>> = {}): NonNullable<IssueRow['flow']> =>
  summed({
    id,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'working',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    ...over,
  })

const issue = (id: number, state: IssueRow['state'], over: Partial<IssueRow> = {}): IssueRow => ({
  id,
  category: 'bug',
  text: 'T' + id,
  source: 'user',
  age: '1h',
  at: id,
  state,
  ...over,
})

const working = (id: number, steps: Step[], flow: Partial<NonNullable<IssueRow['flow']>> = {}): IssueRow =>
  issue(id, 'working', { stage: 'code', flow: flowOf(id, { steps, ...flow }) })

// The old look the UI kit's Compare shows: the cases below it hold against it, the new look has its own at the end.
const compare = {
  wrapper: ({ children }: { children: ReactNode }) => <Before.Provider value>{children}</Before.Provider>,
}
const fresh = {}

const groups = (kinds?: IssueCategory[], look: object = compare) =>
  renderHook(() => useStewardGroups(kinds), look).result.current
const group = (id: string, kinds?: IssueCategory[], look: object = compare) =>
  groups(kinds, look).find(g => g.id === id)
const draw = (id: string, kinds?: IssueCategory[], look: object = compare) =>
  render(<>{group(id, kinds, look)?.body}</>, look)

describe('the steward groups in the Compare look', () => {
  beforeAll(() =>
    setRegistry({
      roles: [],
      steps: [
        { key: 'plan', stage: 'plan', role: 'architect' },
        { key: 'code', stage: 'code', role: 'coder' },
        { key: 'checks', stage: 'code', role: 'checker' },
      ],
      stages: ['plan', 'code', 'review'],
      routes: [],
      moved: {},
    }),
  )

  beforeEach(() => localStorage.clear())

  afterAll(() => {
    issues = []
    width = 1200
  })

  it('orders Your move, In work, Queued, Landed and Closed, the closed ones out of the others', () => {
    issues = [
      issue(1, 'asking', { stage: 'plan' }),
      working(2, []),
      issue(3, 'new'),
      issue(4, 'done', { closed_at: 10 }),
      issue(5, 'landed', { closed_at: 20 }),
    ]
    expect(groups().map(g => [g.id, g.title, g.n])).toEqual([
      ['yours', 'Your move', 1],
      ['work', 'In work', 1],
      ['queued', 'Queued', 1],
      ['landed', 'Landed', 1],
      ['closed', 'Closed', 1],
    ])
    expect(group('closed')?.tone).toBe('done')
  })

  it('lists a landed issue with who checks it and when, a check handed to the user first', () => {
    const check = (over: object) => ({ id: 1, at: 1, text: 'see it', state: 'open', bind: 'after:land', ...over })
    const landed = (id: number, over: object) =>
      issue(id, 'landed', { flow: flowOf(id, { state: 'landed', actions: [check(over)] }) })
    issues = [landed(5, {}), landed(6, { agent: 'guard', due: Date.now() / 1000 + 2 * 86400 })]
    const rows = [...draw('landed', undefined, fresh).container.querySelectorAll('li')].map(li => li.textContent)
    expect(rows[0]).toContain('#5')
    expect(rows[0]).toContain('asks you')
    expect(rows[1]).toMatch(/guard checks in [12]d/)
    expect(group('closed')?.n).toBe(0)
  })

  it('puts a landed row s changed note under the title, marked while it awaits a reload', () => {
    issues = [issue(5, 'landed', { changed_note: 'it reconnects', awaits_build: true }), issue(6, 'landed', { at: 1 })]
    for (const look of [compare, fresh]) {
      const drawn = draw('landed', undefined, look)
      const rows = [...drawn.container.querySelectorAll('li')]
      const noted = rows.find(li => li.textContent.includes('#5'))
      expect(noted?.textContent).toContain('it reconnects · needs reload')
      expect(rows.find(li => li.textContent.includes('#6'))?.textContent).not.toContain('needs reload')
      drawn.unmount()
    }
  })

  it('lists Closed newest first', () => {
    issues = [
      issue(4, 'done', { closed_at: 10 }),
      issue(5, 'done', { closed_at: 20 }),
      issue(6, 'wontfix', { closed_at: 5 }),
      issue(7, 'new'),
    ]
    const { container } = draw('closed')
    const ids = [...container.querySelectorAll('span.font-mono')].map(s => s.textContent)
    expect(ids).toEqual(['#5', '#4', '#6'])
  })

  it('draws a closed issue as one line of #ID and title with a Delete menu, and no dot', async () => {
    issues = [issue(4, 'done', { closed_at: 10 }), issue(5, 'done', { closed_at: 20 }), issue(7, 'new')]
    const closed = draw('closed')
    const lines = closed.container.querySelectorAll('button[title^="#"]')
    expect(lines).toHaveLength(2)
    expect(lines[0].textContent).toBe('#5T5')
    expect(closed.container.querySelector('[role="img"]')).toBeNull()
    fireEvent.pointerDown(closed.getAllByTitle('More')[0], { button: 0, ctrlKey: false })
    expect(await closed.findByText('Delete')).toBeTruthy()
  })

  it('narrows every group to the picked kinds', () => {
    issues = [
      issue(1, 'asking', { category: 'bug', stage: 'plan' }),
      issue(2, 'asking', { category: 'friction', stage: 'plan' }),
      working(3, [], { category: 'bug' }),
      issue(4, 'new', { category: 'friction' }),
      issue(5, 'new', { category: 'bug' }),
      issue(6, 'done', { category: 'friction', closed_at: 1 }),
      issue(7, 'done', { category: 'bug', closed_at: 2 }),
    ]
    expect(groups().map(g => g.n)).toEqual([2, 1, 2, 0, 2])
    expect(groups(['bug']).map(g => g.n)).toEqual([1, 1, 1, 0, 1])
    expect(groups(['friction']).map(g => g.n)).toEqual([1, 0, 1, 0, 1])
  })

  it('counts In work by its issues, with no limit and no slots note', () => {
    issues = [1, 2, 3].map(id => working(id, [step({ ended: 5 })]))
    expect(group('work')?.n).toBe(3)
    expect(group('work')?.count).toBeUndefined()
  })

  it('reads the wait on a queued row, and the stage when it has no wait', () => {
    issues = [
      issue(1, 'new', { flow: flowOf(1, { state: 'new', wait: 'waits for #9' }) }),
      issue(2, 'new', { stage: 'plan' }),
      issue(3, 'new'),
    ]
    const { container } = draw('queued')
    const rows = [...container.querySelectorAll('li a')].map(a => a.textContent)
    expect(rows).toEqual(['#3T3', '#2T2plan', '#1T1waits for #9'])
  })

  it('puts the wait of a queued row on a note line and draws no end block', () => {
    issues = [issue(1, 'new', { size: 'S', flow: flowOf(1, { state: 'new', slot_wait: true, wait: 'waits for #9' }) })]
    const { container } = draw('queued')
    const a = container.querySelector('li a')
    const line = a?.firstElementChild
    const note = line?.nextElementSibling
    expect(note?.textContent).toBe('waits for #9')
    expect(line?.textContent).toBe('#1T1')
    expect(line?.querySelector('.flex-none:not(.font-mono)')).toBeNull()
  })

  it('draws the running step under the current stage', () => {
    issues = [working(1, [step({ step: 'checks', role: 'checker' })])]
    const { container } = draw('work')
    expect(container.querySelector('span[title="checks"]')?.textContent).toBe('checks')
  })

  it('leaves the caption empty when the running step has the name of its stage', () => {
    issues = [working(1, [step({})])]
    const { container } = draw('work')
    expect(container.querySelector('span[title="code"]')).toBeNull()
    expect(container.querySelector('span.text-center')?.textContent).toBe('')
  })

  it('keeps line 1 of a full lane out of the track widths and the run control off it', () => {
    issues = [working(1, [step({})])]
    const { container } = draw('work')
    const head = container.querySelector('div.col-span-full')?.firstElementChild
    expect(head?.classList.contains('w-0')).toBe(true)
    expect(head?.classList.contains('min-w-full')).toBe(true)
    expect(head?.querySelector('[role="switch"]')).toBeNull()
  })

  it('drops line 1 of a full bare lane and keeps its stage labels and caption', () => {
    const g = working(1, [step({ step: 'checks', role: 'checker' })])
    const lane = (bare: boolean) => (
      <Lanes
        issues={[g]}
        list={['plan', 'code', 'review']}
        at={new Map()}
        full
        bare={bare}
        act={() => <span role="switch" aria-checked />}
      />
    )
    const bare = render(lane(true))
    expect(bare.queryByText('#1')).toBeNull()
    expect(bare.queryByRole('switch')).toBeNull()
    expect(bare.getByText('review')).toBeTruthy()
    expect(bare.container.querySelector('span[title="checks"]')?.textContent).toBe('checks')
    bare.unmount()
    const plain = render(lane(false))
    expect(plain.getByText('#1')).toBeTruthy()
    expect(plain.getByRole('switch')).toBeTruthy()
  })

  it('starts the stage track at the left edge: a column per stage, then one for the run control', () => {
    issues = [working(1, [step({})])]
    const { container } = draw('work')
    const grid = container.querySelector<HTMLElement>('div.grid')
    expect(grid?.style.gridTemplateColumns).toBe('max-content max-content minmax(0, 1fr)')
    const lane = grid?.querySelector('div.col-span-full')
    expect(lane?.querySelectorAll('span.invisible')).toHaveLength(0)
  })

  it('draws waits for a slot under the stage of a slot_wait issue only', () => {
    issues = [working(1, [step({ ended: 5 })], { slot_wait: true }), working(2, [step({ ended: 5 })])]
    const { container } = draw('work')
    expect(container.querySelectorAll('span[title="waits for a slot"]')).toHaveLength(1)
  })

  it('draws the work tone on a running step, and idle or fail when stopped or held', () => {
    const track = (i: IssueRow) => issueTrack(i, ['plan', 'code', 'checks'], [])
    expect(track(working(2, [step({ step: 'checks' })])).tone).toBe('work')
    expect(track(working(4, [step({ step: 'checks' })], { run: 'stop' })).tone).toBe('idle')
    expect(track(working(5, [step({ step: 'checks' })], { held: 'failed' })).tone).toBe('fail')
    expect(track(issue(6, 'asking')).asks).toBe(true)
    expect(track(working(7, [step({ step: 'checks' })])).asks).toBe(false)
  })

  it('puts each approval mark before its step, after the plan cell for after groom', () => {
    const approvals = ['after:groom', 'before:plan', 'before:code', 'before:review', 'before:design'].map(bind => ({
      bind,
      by: 'guard',
    }))
    // The track leaves the code stage out, and the registry has no design stage.
    const marks = issueTrack(working(1, [], { approvals }), ['plan', 'review'], []).marks
    expect(marks?.map(m => [m.bind, m.at])).toEqual([
      ['after:groom', 1],
      ['before:plan', 0],
      ['before:code', 1],
      ['before:review', 1],
      ['before:design', 2],
    ])
    expect(issueTrack(working(2, []), ['plan', 'code'], []).marks).toBeUndefined()
  })

  it('gives each issue in work and each queued one a run control, the queued one outside its link', () => {
    issues = [working(1, [step({})]), working(2, [], { run: 'stop' }), issue(3, 'new')]
    const work = draw('work')
    expect(work.getAllByRole('switch')).toHaveLength(2)
    expect(work.getAllByRole('button', { name: /^Stop/ })).toHaveLength(1)
    expect(work.getAllByRole('button', { name: /^Start/ })).toHaveLength(1)
    work.unmount()
    const queued = draw('queued')
    const toggle = queued.getByRole('switch')
    expect(toggle.closest('a')).toBeNull()
    expect(queued.container.querySelector('li a')).toBeTruthy()
  })

  it('gives each issue in work a step menu with Stop and Reset, and a queued one none', () => {
    issues = [working(1, [step({})]), working(2, [], { run: 'stop' }), issue(3, 'new')]
    const work = draw('work')
    const menus = work.getAllByRole('button', { name: 'Step actions' })
    expect(menus).toHaveLength(2)
    fireEvent.click(menus[0])
    const listed = within(menus[0].parentElement ?? document.body)
    expect(listed.getByRole('button', { name: 'Stop' })).toBeTruthy()
    expect(listed.getByRole('button', { name: 'Reset to groom' })).toBeTruthy()
    work.unmount()
    expect(draw('queued').queryAllByRole('button', { name: 'Step actions' })).toHaveLength(0)
  })

  it('draws each issue in work as a line of id and title over its stepper, the run control after the stepper', () => {
    issues = [working(1, [step({})])]
    const { container } = draw('work')
    const lane = container.querySelector('div.col-span-full')
    const head = lane?.firstElementChild
    expect(head?.classList.contains('col-span-full')).toBe(true)
    expect(head?.textContent).toContain('#1')
    expect(head?.querySelector('span[title="T1"]')?.textContent).toBe('T1')
    expect(head?.nextElementSibling?.textContent).toContain('plan')
    expect(lane?.lastElementChild?.querySelector('[role="switch"]')).toBeTruthy()
  })

  it('shows author, kind, size and the stuck mark on line 1 of an issue in work', () => {
    issues = [{ ...working(1, [step({})], { held: 'checks: why' }), size: 'M', category: 'friction' }]
    const head = draw('work').container.querySelector('div.col-span-full')?.firstElementChild
    expect(head?.textContent).toContain('You')
    expect(head?.textContent).toContain('friction')
    expect(head?.textContent).toContain('M')
    expect(head?.querySelector('[aria-label="stuck"]')).toBeTruthy()
  })

  it('shows the comment count and age on line 1, and on the track row at 430px', () => {
    const w = working(1, [step({})])
    issues = [{ ...w, flow: w.flow && { ...w.flow, banter: 3 } }]
    const wide = draw('work')
    const first = (c: HTMLElement) => c.querySelector('div.col-span-full')?.firstElementChild
    const last = (c: HTMLElement) => c.querySelector('div.col-span-full')?.lastElementChild
    expect(first(wide.container)?.querySelector('[title="3 comments"]')).toBeTruthy()
    wide.unmount()
    width = 430
    const narrow = draw('work')
    expect(first(narrow.container)?.querySelector('[title="3 comments"]')).toBeNull()
    expect(last(narrow.container)?.querySelector('[title="3 comments"]')).toBeTruthy()
    width = 1200
  })

  it('gives issues with and without a doer a doer row of one height', () => {
    issues = [working(1, [step({})]), working(2, [step({ ended: 5 })])]
    const { container } = draw('work')
    const heights = [...container.querySelectorAll('div.col-span-full')].map(
      row => row.querySelector<HTMLElement>('div.items-end.justify-center')?.style.height,
    )
    expect(heights).toHaveLength(2)
    expect(heights[0]).toBeTruthy()
    expect(heights[1]).toBe(heights[0])
  })

  it('marks a held issue stuck at its ref and its stage, and no other', () => {
    issues = [working(1, [], { held: 'code: why' })]
    const held = draw('work')
    expect(held.getAllByLabelText('stuck')).toHaveLength(2)
    held.unmount()
    issues = [working(2, [])]
    expect(draw('work').queryAllByLabelText('stuck')).toHaveLength(0)
  })

  it('folds Closed to the 10 newest, Show all opens the rest, and a query by #ID or title narrows it', () => {
    issues = Array.from({ length: 30 }, (_, n) => issue(n + 1, 'done', { closed_at: n + 1 }))
    const closed = draw('closed')
    const ids = () => [...closed.container.querySelectorAll('li span.font-mono')].map(s => s.textContent)
    expect(ids()).toHaveLength(10)
    expect(ids()[0]).toBe('#30')
    fireEvent.click(closed.getByRole('button', { name: 'Show all 30' }))
    expect(ids()).toHaveLength(30)
    fireEvent.click(closed.getByRole('button', { name: 'Fewer' }))
    expect(ids()).toHaveLength(10)
    const search = closed.getByRole('searchbox', { name: 'Search by #ID or title' })
    fireEvent.change(search, { target: { value: '#2' } })
    expect(ids()).toHaveLength(10)
    fireEvent.change(search, { target: { value: 't3' } })
    expect(ids()).toEqual(['#30', '#3'])
    fireEvent.change(search, { target: { value: 'nothing' } })
    expect(closed.getByText('No match')).toBeTruthy()
  })

  it('folds Closed again when the Board is drawn anew', () => {
    issues = Array.from({ length: 30 }, (_, n) => issue(n + 1, 'done', { closed_at: n + 1 }))
    const first = draw('closed')
    fireEvent.click(first.getByRole('button', { name: 'Show all 30' }))
    expect(first.container.querySelectorAll('li')).toHaveLength(30)
    first.unmount()
    const again = draw('closed')
    expect(again.container.querySelectorAll('li')).toHaveLength(10)
    expect(again.getByRole('button', { name: 'Show all 30' })).toBeTruthy()
  })

  it('folds Queued to the first 10 in queue order, and a short group has no search and no footer', () => {
    issues = Array.from({ length: 100 }, (_, n) => issue(n + 1, 'new'))
    const queued = draw('queued')
    expect(queued.container.querySelectorAll('li')).toHaveLength(10)
    expect(queued.getByRole('button', { name: 'Show all 100' })).toBeTruthy()
    queued.unmount()
    issues = Array.from({ length: 10 }, (_, n) => issue(n + 1, 'new'))
    const short = draw('queued')
    expect(short.container.querySelectorAll('li')).toHaveLength(10)
    expect(short.queryByRole('searchbox')).toBeNull()
    expect(short.queryByRole('button', { name: /Show all/ })).toBeNull()
  })

  it('puts the Kind menu in the Board head, its items without a count', async () => {
    issues = [issue(1, 'new', { category: 'bug' }), issue(2, 'new', { category: 'friction' })]
    const { container } = render(<Board />, compare)
    const kind = screen.getByRole('button', { name: /Kind/ })
    expect(container.querySelector('h1')?.parentElement?.parentElement?.contains(kind)).toBe(true)
    fireEvent.pointerDown(kind, { button: 0, ctrlKey: false })
    const items = await screen.findAllByRole('menuitemcheckbox')
    expect(items.map(x => x.textContent)).toEqual(ISSUE_CATEGORIES)
  })
})

describe('the steward Board in the new look', () => {
  beforeEach(() => localStorage.clear())

  afterAll(() => {
    issues = []
  })

  it('draws a lane as ref, title and the author on line 1, then the run control, the track and the wait', () => {
    issues = [working(1, [step({})], { after: [4, 5] })]
    const { container } = draw('work', undefined, fresh)
    const row = container.firstElementChild?.firstElementChild
    expect(row?.id).toBe('st-board-row-1')
    const [ref, title, end, second] = [...(row?.firstElementChild?.children ?? [])]
    expect(ref.textContent).toBe('#1')
    expect(title.textContent).toBe('T1')
    expect(end.querySelector('[title]')).toBeTruthy()
    expect(second.querySelector('button[aria-label^="Run"]')).toBeTruthy()
    expect(second.querySelector('[data-track]')?.textContent).toBe('code')
    expect(second.textContent).toContain('after #4, #5')
  })

  it('shows the breakage chip on line 1 of a lane and on the wait line of a Queued row', () => {
    issues = [working(1, [step({})], { breakage: true }), working(2, [step({})])]
    const lanes = draw('work', undefined, fresh).container.firstElementChild?.children ?? []
    const ends = [...lanes].map(l => l.firstElementChild?.children[2])
    expect(ends[0]?.querySelector('.t-fail')?.textContent).toBe('breakage')
    expect(ends[1]?.textContent).not.toContain('breakage')
    issues = [issue(3, 'open', { flow: flowOf(3, { state: 'groomed', breakage: true }) }), issue(4, 'open')]
    const rows = [...draw('queued', undefined, fresh).container.querySelectorAll('li')]
    expect(rows.find(r => r.textContent.includes('#3'))?.querySelector('.t-fail')?.textContent).toBe('breakage')
    expect(rows.find(r => r.textContent.includes('#4'))?.textContent).not.toContain('breakage')
  })

  it('shows the breakage chip in the card of a Queued row', async () => {
    issues = [issue(3, 'open', { flow: flowOf(3, { state: 'groomed', breakage: true }) })]
    fireEvent.focus(draw('queued', undefined, fresh).getByRole('link', { name: /#3/ }))
    expect((await screen.findByRole('tooltip')).querySelector('.t-fail')?.textContent).toBe('breakage')
  })

  it('shows a lane held for a breakage as held for #ID and sends no item-start', async () => {
    runMock.mockClear()
    issues = [
      working(1, [step({ ended: 2, result: 'done' })], { frozen: 'checks', held_for: [104] }),
      working(2, [], { run: 'stop' }),
    ]
    const { container, getByRole, findByTitle } = draw('work', undefined, fresh)
    const lanes = [...(container.firstElementChild?.children ?? [])]
    expect(lanes[0].textContent).toContain('held for #104')
    expect(lanes[0].textContent).not.toContain('stopped')
    expect(lanes[1].textContent).toContain('stopped')
    fireEvent.click(getByRole('button', { name: /^Run · .* · Held: waits for breakage #104 to land/ }))
    const start = await findByTitle('Held: waits for breakage #104 to land')
    expect(start.hasAttribute('disabled')).toBe(true)
    fireEvent.click(start)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('shows a stopped issue as stopped, with the toggle at ▶', () => {
    issues = [working(1, [], { run: 'stop' })]
    const { container } = draw('work', undefined, fresh)
    expect(container.textContent).toContain('stopped')
    expect(container.querySelector('button[aria-label="Run · stopped"]')).toBeTruthy()
  })

  it('gives a queued issue a run control and folds Queued and Closed to 5', () => {
    issues = [
      ...Array.from({ length: 30 }, (_, n) => issue(n + 1, 'new')),
      ...Array.from({ length: 30 }, (_, n) => issue(n + 100, 'done', { closed_at: n + 1 })),
    ]
    const queued = draw('queued', undefined, fresh)
    expect(queued.container.querySelectorAll('li')).toHaveLength(5)
    expect(queued.container.querySelector('li')?.id).toMatch(/^st-board-row-\d+$/)
    expect(queued.getAllByRole('button', { name: /^Run/ })).toHaveLength(5)
    expect(queued.getByRole('button', { name: 'Show all 30' })).toBeTruthy()
    queued.unmount()
    const closed = draw('closed', undefined, fresh)
    expect(closed.container.querySelectorAll('li')).toHaveLength(5)
    expect(closed.getByRole('button', { name: 'Show all 30' })).toBeTruthy()
  })

  it('opens the card of a Queued row and of a Closed #id on focus', async () => {
    issues = [issue(1, 'new'), issue(4, 'done', { closed_at: 10 })]
    const queued = draw('queued', undefined, fresh)
    fireEvent.focus(queued.getByRole('link', { name: /#1/ }))
    expect(await screen.findByRole('tooltip')).toBeTruthy()
    queued.unmount()
    const closed = draw('closed', undefined, fresh)
    fireEvent.focus(closed.getByRole('link', { name: '#4' }))
    expect(await screen.findByRole('tooltip')).toBeTruthy()
  })

  it('puts the search in the head of Queued and Closed, with the fold ids the body keeps its query under', () => {
    issues = Array.from({ length: 10 }, (_, n) => issue(n + 1, 'new'))
    const g = groups(undefined, fresh)
    expect(g.find(x => x.id === 'queued')?.fold).toBe('steward:board:queued')
    expect(g.find(x => x.id === 'closed')?.fold).toBe('steward:board:closed')
    expect(g.find(x => x.id === 'queued')?.refs).toContain('#10')
  })

  it('has no Kind filter, and a stored kind selection hides nothing', () => {
    localStorage.setItem('patrol:steward:board:kinds', JSON.stringify(['bug']))
    issues = [
      issue(1, 'new', { category: 'bug' }),
      issue(2, 'new', { category: 'friction' }),
      issue(3, 'done', { category: 'friction', closed_at: 1 }),
    ]
    render(<Board />)
    expect(screen.queryByRole('button', { name: /Kind/ })).toBeNull()
    expect(groups(['bug'], fresh).map(g => g.n)).toEqual(groups(undefined, fresh).map(g => g.n))
    expect(groups(undefined, fresh).map(g => g.n)).toEqual([0, 0, 2, 0, 1])
  })

  it('keeps the Kind filter and its narrowing in the Compare look with the same storage', () => {
    localStorage.setItem('patrol:steward:board:kinds', JSON.stringify(['bug']))
    issues = [issue(1, 'new', { category: 'bug' }), issue(2, 'new', { category: 'friction' })]
    render(<Board />, compare)
    expect(screen.getByRole('button', { name: /Kind/ })).toBeTruthy()
    expect(groups(['bug']).map(g => g.n)).toEqual([0, 0, 1, 0, 0])
  })
})

describe('what a lane says', () => {
  it('names what the issue does now: ask, stuck, the running step, wait, else its stage', () => {
    expect(activity(issue(1, 'asking'), 'plan')).toBe('ask')
    expect(activity(working(1, [], { held: 'checks failed' }), 'checks')).toBe('stuck')
    expect(activity(working(1, [step({ step: 'checks' })]), 'code')).toBe('checks')
    expect(activity(working(1, [step({ ended: 5 })], { slot_wait: true }), 'code')).toBe('wait')
    expect(activity(working(1, [step({ ended: 5 })], { ask_wait: 'waits for the user' }), 'code')).toBe('wait')
    expect(activity(working(1, [], { state: 'waiting' }), 'code')).toBe('wait')
    expect(activity(working(1, [], { state: 'groomed' }), 'plan')).toBe('wait')
    expect(activity(working(1, [step({ ended: 5 })]), 'code')).toBe('code')
    expect(activity(working(1, [step({ ended: 5 })], { preparing: 'design' }), 'design')).toBe('preview')
  })

  it('says what a waiting issue waits for: the issues before it, a slot, else the flow wait', () => {
    expect(waitWord(working(1, [], { after: [3, 4] }))).toBe('after #3, #4')
    expect(waitWord(working(1, [], { ask_wait: 'waits for your ask' }))).toBe('waits for your ask')
    expect(waitWord(working(1, [], { slot_wait: true }))).toBe('waits for a slot')
    expect(waitWord(working(1, [], { slot_wait: true, limit_wait: true, next_step: 'checks' }))).toBe(
      'waits for a free checks run',
    )
    expect(waitWord(working(1, [], { wait: 'waits for the pipeline' }))).toBe('waits for the pipeline')
    expect(waitWord(working(1, []))).toBe('')
    expect(waitWord(issue(1, 'new'))).toBe('')
  })
})

describe('the patrol doer and the current stage card', () => {
  beforeAll(() =>
    setRegistry({
      roles: [],
      steps: [
        { key: 'code', stage: 'code', role: 'coder' },
        { key: 'checks', stage: 'code', role: 'patrol' },
        { key: 'land', stage: 'land', role: 'patrol' },
      ],
      stages: ['code', 'land'],
      routes: [],
      moved: {},
    }),
  )

  it('places patrol over a running checks step with no session, and the issue head draws it', () => {
    const g = working(1, [step({ step: 'checks', role: 'patrol' })])
    const here = placeCrew(undefined, [g], []).get('1') ?? []
    expect(here).toMatchObject([{ kind: 'patrol', stage: 'code', tip: '#1 · patrol · checks' }])
    render(<>{issueHead(g, here)}</>)
    expect(screen.getByTitle('#1 · patrol · checks')).toBeTruthy()
  })

  it('does not place patrol twice at land', () => {
    const g = working(1, [step({ step: 'land', role: 'patrol' })])
    g.stage = 'land'
    expect(placeCrew(undefined, [g], []).get('1')).toHaveLength(1)
    const idle = working(2, [step({ step: 'land', role: 'patrol', ended: 5 })])
    idle.stage = 'land'
    expect(placeCrew(undefined, [idle], []).get('2')).toHaveLength(1)
  })

  it('holds the issue facts and the elapsed time on the current stage card', () => {
    const g = working(1, [step({ step: 'checks', role: 'patrol' })], {
      docs: { groom: { cause: 'the stepper hides it' } },
      after: [4],
    })
    g.text = 'Whole title\nand a request'
    const { container } = render(<StepPeek i={g} st="code" n={0} at={0} skipped={false} />)
    const text = container.textContent ?? ''
    expect(text).toContain('Whole title')
    expect(text).toContain('Cause the stepper hides it')
    expect(text).toContain('after #4')
    expect(text).toContain('started')
    expect(text).not.toContain('code · running')
  })

  it('says why a dep-waiting issue waits once on its current stage card', () => {
    const wait = 'waits for #7 to be done, #4 to land'
    const g = working(1, [step({ step: 'code' })], { state: 'waiting', waiting: { reason: 'dep', ref: '#4 #7' }, wait })
    const { container } = render(<StepPeek i={g} st="code" n={0} at={0} skipped={false} />)
    const text = container.textContent ?? ''
    expect(text.split(wait)).toHaveLength(2)
    expect(text).not.toContain('waits ·')
    expect(text).not.toContain('(verified')
  })

  it('draws a landed issue with every stage done, no critter on land and the commit in the land peek', () => {
    const g = issue(1, 'landed', {
      stage: 'land',
      note: 'abcdef1234',
      flow: flowOf(1, { state: 'landed', move: 'fast-forwarding main' }),
    })
    expect(placeCrew(undefined, [g], []).get('1') ?? []).toHaveLength(0)
    const list = ['code', 'land']
    expect(issueTrack(g, list, []).at).toBe(list.length)
    const { container } = render(<StepPeek i={g} st="land" n={1} at={list.length} skipped={false} />)
    const text = container.textContent ?? ''
    expect(text).toContain('landed')
    expect(text).toContain('abcdef12')
    expect(text).not.toContain('not started')
  })

  it('leaves the card of a past stage as it was', () => {
    const g = working(1, [step({ step: 'code', ended: 5, result: 'done' })])
    const { container } = render(<StepPeek i={g} st="code" n={0} at={1} skipped={false} />)
    expect(container.textContent).toContain('code · done')
    expect(container.textContent).not.toContain('T1')
    expect(container.textContent).not.toContain('started')
  })
})

describe('the tickers', () => {
  const c: StewardView = testBoard({ steward: { slots: 2, busy: 1 } }).steward

  it('says the intake is off, whatever is queued', () => {
    expect(queuedLines(c, [issue(1, 'new')], false)).toEqual(['Intake off: nothing new starts until you turn it on'])
  })

  it('says all is done on an empty queue', () => {
    expect(queuedLines(c, [], true)).toEqual(['All done: the queue is empty'])
  })

  it('lists the steward s own lines, busy slots and the next in queue order', () => {
    const lines = queuedLines(
      { ...c, busy: 2, says: { queued: ['Two wait for #9'] } },
      [issue(7, 'new'), issue(8, 'new')],
      true,
    )
    expect(lines).toEqual(['Two wait for #9', 'Every slot is busy: 2 of 2', 'Next by queue order: #7'])
  })

  it('totals what closed in the last 3 hours, the cost of the last one and the last title', () => {
    const now = 100_000
    const stats = {
      tokens: 1,
      minutes: 12,
      rounds: 1,
      attempts: 1,
      stages: {},
      findings: {},
      changes: 0,
      states: {},
      asked: 0,
      wait: 0,
      roles: {},
      models: {},
      experts: {},
    }
    const last = issue(9, 'done', { closed_at: now - 60, flow: flowOf(9, { stats }) })
    const old = issue(8, 'done', { closed_at: now - 4 * 3600 })
    const lines = closedLines(c, [last, old], now)
    expect(lines).toEqual([
      'Closed 1 issue in the last 3 hours',
      'Spent 12 minutes on the last one, #9',
      'Last closed: #9 T9',
    ])
    expect(closedLines(c, [old], now)[0]).toBe('Nothing closed in the last 3 hours')
    expect(closedLines({ ...c, says: { closed: ['Quiet day'] } }, [], now)).toEqual([
      'Quiet day',
      'Nothing closed in the last 3 hours',
    ])
  })
})
