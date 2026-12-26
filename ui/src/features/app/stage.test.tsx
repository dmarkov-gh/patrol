import { act, render, renderHook, screen, within } from '@testing-library/react'
import { Bot } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  aloneFit,
  deploySpot,
  FullSpot,
  gridLayout,
  GridSpots,
  MiniStrip,
  Query,
  setRegistry,
  Spot,
  SPOT_KINDS,
  SpotCell,
  Spots,
  TalkSpot,
  type GridSpot,
  type SceneJob,
  type SpotFit,
} from '../../sdk'
import { usePeak } from '../../sdk/patrol'
import { testBoard } from '../../sdk/testing'
import { PatrolHero } from './patrol'
import { needFit, patrolLine, patrolMood, patrolSay, patrolStatus, usePatrolStage } from './stage'

import type {
  Board,
  ChangeRow,
  CommandRow,
  DeliveryRow,
  IssueRow,
  MREventRow,
  PowerUnit,
  SessionRow,
  TalkRow,
} from '../../sdk'

const FIT = {
  checks: SPOT_KINDS.checks.fit,
  update: SPOT_KINDS.update.fit,
  cmds: SPOT_KINDS.cmds.fit,
  talk: SPOT_KINDS.talk.fit,
  auto: SPOT_KINDS.auto.fit,
}

const shownBoard = vi.hoisted<{ b: Board | null }>(() => ({ b: null }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  return {
    ...real,
    useHealth: () => {
      const h = real.useHealth()
      const b = shownBoard.b
      return b ? { ...h, b, connected: true, stale: false, update: null } : h
    },
  }
})

afterEach(() => {
  shownBoard.b = null
})

const issue = (id: number, text: string): IssueRow => ({
  id,
  category: 'bug',
  text,
  source: 'user',
  age: '1h',
  at: 1,
  state: 'done',
  closed_at: 600,
})

function Stage({ b }: { b: Board }) {
  return usePatrolStage(b).node
}

// Each spot of the stage at its full size, as its hover card draws it.
function Full({ b }: { b: Board }) {
  return usePatrolStage(b).spots.map(s => <FullSpot key={s.key} spot={s} />)
}

describe('Update spot', () => {
  it('counts the pending issues and the ahead commits, the pending first', () => {
    const issues = [issue(7, 'Pending change'), issue(8, 'Installed change')]
    const b = testBoard({
      stale: true,
      built_at: 100,
      ahead: [{ sha: 'abcdef1234', subject: 'Tweak the loop' }],
      steward: { issues, pending: [7] },
    })
    render(<Full b={b} />)
    expect(screen.getByText(/2 behind main/)).toBeTruthy()
    const lines = [screen.getByText('#7 Pending change'), screen.getByText('Tweak the loop')]
    expect(lines.map(l => l.getAttribute('title'))).toEqual(['#7 Pending change', 'Tweak the loop'])
    expect(lines[0].compareDocumentPosition(lines[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.queryByText(/Installed change/)).toBeNull()
  })

  it('lists the pending issues and ahead commits per line when Update is alone', () => {
    const ahead = (n: number) => Array.from({ length: n }, (_, i) => ({ sha: 'abc' + i, subject: 'Commit ' + i }))
    const many = render(<Full b={testBoard({ stale: true, ahead: ahead(4) })} />)
    expect(screen.getAllByText(/^Commit \d$/).map(l => l.getAttribute('title'))).toEqual([
      'Commit 0',
      'Commit 1',
      'Commit 2',
      'Commit 3',
    ])
    many.unmount()
    render(<Full b={testBoard({ stale: true, ahead: ahead(1) })} />)
    expect(screen.getAllByText(/^Commit \d$/)).toHaveLength(1)
    expect(screen.getByText('Commit 0').getAttribute('title')).toBe('Commit 0')
  })
})

describe('Power spot', () => {
  const at = () => Math.floor(Date.now() / 1000)
  const unit = (over: Partial<PowerUnit>): PowerUnit => ({ name: 'docker', on: false, managed: true, ...over })
  const stage = (...units: PowerUnit[]) => render(<Stage b={testBoard({ power: { units } })} />)

  it('is absent while no unit moves, waits to retry on auto or stops on idle', () => {
    stage(unit({}), unit({ name: 'kind', error: 'timeout', verb: 'start', retry_at: at() + 300, on: false }))
    expect(screen.queryByText('Power')).toBeNull()
  })

  it('draws a starting docker with a link to its feature page', () => {
    stage(unit({ moving: 'starting', moved_at: at() }))
    expect(screen.getByText('Power')).toBeTruthy()
    const link = screen.getByRole('link', { name: /docker/ })
    expect(link.textContent).toContain('waking')
    expect(link.getAttribute('href')).toContain('docker')
  })

  it('draws a failed kind waiting to retry', () => {
    stage(unit({ name: 'kind', on: true, verb: 'start', error: 'timeout', retry_at: at() + 300 }))
    const link = screen.getByRole('link', { name: /kind/ })
    expect(link.textContent).toContain('start failed')
    expect(link.textContent).toContain('retry in')
  })

  it('draws a unit patrol stops on idle', () => {
    stage(unit({ on: true, stop_at: at() + 600 }))
    expect(screen.getByRole('link', { name: /docker/ }).textContent).toContain('stops in')
  })
})

describe('Spots at full size', () => {
  const now = () => Math.floor(Date.now() / 1000)
  const cmds = (n: number): CommandRow[] =>
    Array.from({ length: n }, (_, i) => ['cmd' + i, i] as const).map(([cmd, i]) => ({
      cmd,
      target: 'DEMO-' + i,
      state: 'queued',
      at: '1m',
    }))
  const change = (text: string): ChangeRow => ({ at: now(), text, tone: 'done' })

  it('shows more commands at the alone size than at max', () => {
    const full = render(<Full b={testBoard({ commands: cmds(6) })} />)
    expect(screen.getAllByText(/^cmd\d$/).length).toBeGreaterThan(3)
    full.unmount()
    render(<Stage b={testBoard({ commands: cmds(6) })} />)
    expect(screen.getAllByText(/^cmd\d$/)).toHaveLength(3)
  })

  it('shows older talk rows beneath the current one at full size', () => {
    const talk: TalkRow[] = ['c', 'b', 'a'].map((text, i) => ({ at: now() - i, session: 'DEMO-1', text }))
    const { container, unmount } = render(<Full b={testBoard({ talk })} />)
    const text = container.textContent ?? ''
    expect(text).toContain('› patrol c')
    expect(text.indexOf('› patrol c')).toBeLessThan(text.indexOf('› b'))
    expect(text.indexOf('› b')).toBeLessThan(text.indexOf('› a'))
    unmount()
    render(<TalkSpot rows={talk} />)
    expect(screen.getByText('› patrol c')).toBeTruthy()
    expect(screen.queryByText('› b')).toBeNull()
  })

  it('shows every winding session when Stopping is alone', () => {
    const sessions: SessionRow[] = Array.from({ length: 6 }, (_, i) => ({
      name: 'DEMO-' + i,
      kind: 'planner',
      state: 'running',
      since: '1m',
      wind: 'saving',
    }))
    const { container } = render(<Stage b={testBoard({ state: 'stopping', sessions })} />)
    expect(container.querySelectorAll('svg.critter')).toHaveLength(6)
  })

  it('shows more changes of its own at full size', () => {
    render(<Full b={testBoard({ changes: [1, 2, 3, 4].map(i => change('change ' + i)) })} />)
    expect(screen.getAllByText(/^change \d$/)).toHaveLength(4)
  })

  it('shrinks the alone size to what a spot has to show', () => {
    expect(aloneFit(FIT.cmds, 1, 20, 3).alone).toEqual([4, 2])
    expect(aloneFit(FIT.cmds, 2, 20, 3).alone).toEqual([4, 2])
    expect(aloneFit(FIT.update, 1, 16, 1).alone).toEqual([2, 2])
    expect(aloneFit(FIT.cmds, 4, 20, 3).alone).toEqual([4, 4])
  })

  it('sizes the lone Deploy spot by its lines', () => {
    const ro = (n: number): Board['rollouts'] =>
      Array.from({ length: n }, (_, id) => ({
        id,
        service: 'lesson',
        env: 'stage',
        ref: 'v1.2.0',
        status: 'deploying',
        tone: 'work',
        checks: [],
        can: {},
      }))
    const alone = (n: number) => deploySpot([], ro(n)).fit.alone
    expect([alone(1), alone(3), alone(9)]).toEqual([
      [2, 2],
      [4, 3],
      [4, 4],
    ])
  })
})

describe('Checks alone on the stage', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(314)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  const jobs = (n: number): SceneJob[] =>
    Array.from({ length: n }, (_, i) => ({ key: 'j' + i, label: 'job' + i, icon: Bot, state: 'running' }))
  const cell = (n: number) => (
    <SpotCell.Provider value={{ rows: 4, cols: 4 }}>
      <Query jobs={jobs(n)} />
    </SpotCell.Provider>
  )

  it('shows every running job in Checks when alone', () => {
    const fits = render(cell(8))
    expect(screen.getAllByText(/^job\d$/)).toHaveLength(8)
    expect(screen.queryByText(/^\+\d/)).toBeNull()
    fits.unmount()
    render(cell(9))
    expect(screen.getAllByText(/^job\d$/)).toHaveLength(7)
    expect(screen.getByText('+2')).toBeTruthy()
  })
})

describe('Talk spot', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const row = (over: Partial<TalkRow>): TalkRow => ({
    at: Math.floor(Date.now() / 1000),
    session: 'DEMO-1',
    text: 'issue list',
    ...over,
  })
  const board = (...talk: TalkRow[]) => <Stage b={testBoard({ talk })} />

  it('shows the question, then its answer', () => {
    const q = row({})
    const { rerender } = render(board(q))
    expect(screen.getByText('› patrol issue list')).toBeTruthy()
    expect(screen.getByText(/Planner DEMO-1 · asks/)).toBeTruthy()
    rerender(board({ ...q, answer: '14 open · 2 working' }))
    expect(screen.getByText('‹ 14 open · 2 working')).toBeTruthy()
    expect(screen.getByText(/Planner DEMO-1 · answered/)).toBeTruthy()
  })

  it('holds the answer for six seconds when a newer call arrives', async () => {
    const a = row({ answer: '14 open' })
    const { rerender } = render(board(a))
    rerender(board(row({ at: a.at + 1, text: 'task show X' }), a))
    expect(screen.getByText('‹ 14 open')).toBeTruthy()
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(screen.getByText('‹ 14 open')).toBeTruthy()
    await act(() => vi.advanceTimersByTimeAsync(2000))
    expect(screen.getByText(/Planner DEMO-1 · asks/)).toBeTruthy()
    expect(screen.getByText('› patrol task show X')).toBeTruthy()
  })

  it('draws a denial as the answer', () => {
    render(board(row({ text: 'ship merge 3', answer: 'only the user merges', denied: true })))
    expect(screen.getByText('✕ only the user merges')).toBeTruthy()
    expect(screen.getByText(/denied/)).toBeTruthy()
  })

  it('shows a refused shell command without the patrol prefix', () => {
    render(board(row({ text: 'git push origin i82', answer: 'git writes run in patrol', denied: true, shell: true })))
    expect(screen.getByText('› git push origin i82')).toBeTruthy()
  })

  it('shows a message with its sender', () => {
    render(board(row({ in: true, from: 'DEMO-1:api', text: 'plan step 2 is done' })))
    expect(screen.getByText('DEMO-1:api')).toBeTruthy()
    expect(screen.getByText('plan step 2 is done')).toBeTruthy()
    expect(screen.getByText(/says/)).toBeTruthy()
  })
})

describe('Deploy and Devkube spots', () => {
  const rollout = (id: number, status: string): Board['rollouts'][number] => ({
    id,
    service: 'lesson',
    env: 'stage',
    ref: 'v1.2.0',
    status,
    tone: 'work',
    checks: [],
    can: {},
  })
  const lease = (ns: string, holder: string): NonNullable<Board['devkubes']>[number] => ({
    context: 'kind',
    namespace: ns,
    holder,
    worktree: '/tmp/' + ns,
    since: 1,
    waiting: [{ task: 'K-9', since: 2 }],
  })

  it('shows no spot while nothing deploys and no devkube is held', () => {
    render(<Stage b={testBoard({ rollouts: [rollout(1, 'done')] })} />)
    expect(screen.queryByText('Deploy')).toBeNull()
    expect(screen.queryByText('Devkube')).toBeNull()
  })

  it('draws a rollout in flight as a Deploy spot', () => {
    render(<Stage b={testBoard({ rollouts: [rollout(1, 'deploying')] })} />)
    expect(screen.getByText('Deploy')).toBeTruthy()
    expect(screen.getByText('lesson stage')).toBeTruthy()
  })

  it('draws a held devkube with its holder and the tasks waiting for it', () => {
    render(<Stage b={testBoard({ devkubes: [lease('dev-lesson', 'K-1')] })} />)
    expect(screen.getByText('Devkube')).toBeTruthy()
    expect(screen.getByText('dev-lesson · K-1')).toBeTruthy()
    expect(screen.getByText(/1 waiting/)).toBeTruthy()
  })
})

describe('Deliveries and MR events spots', () => {
  const now = () => Math.floor(Date.now() / 1000)
  const delivery = (id: number, recipient: string, stuck = false): DeliveryRow => ({
    id,
    source: 'delivery',
    recipient,
    member: recipient,
    channel: 'run',
    transport: 'queued',
    kind: 'message',
    state: 'queued',
    sender: 'patrol',
    body: 'b',
    at: now() - 120,
    attempts: stuck ? 3 : 0,
    limit: 3,
    stuck,
    history: [],
  })
  const mrEvent = (at: number, text: string): MREventRow => ({ at, task: 'K-1', kind: 'autopilot', text })

  it('draws no spot without deliveries or MR events', () => {
    render(<Stage b={testBoard()} />)
    expect(screen.queryByText('Deliveries')).toBeNull()
    expect(screen.queryByText('MR events')).toBeNull()
  })

  it('draws the open deliveries, a stuck one in the fail tone', () => {
    render(<Full b={testBoard({ deliveries: [delivery(1, 'steward', true), delivery(2, 'K-2')] })} />)
    expect(screen.getByText('Deliveries')).toBeTruthy()
    expect(screen.getByText(/1 stuck/)).toBeTruthy()
    expect(screen.getByText('steward · queued · 2m').className).toContain('text-fail')
    expect(screen.getByText('K-2 · queued · 2m').className).not.toContain('text-fail')
  })

  it('draws a held delivery as waiting for the limit, not by its transport', () => {
    const held = { ...delivery(1, 'steward'), held: 'work rejected, resets 15:04' }
    render(<Full b={testBoard({ deliveries: [held] })} />)
    expect(screen.getByText('steward · waits for limit · 2m')).toBeTruthy()
  })

  it('draws no Deliveries spot when every delivery ended long ago', () => {
    const old = { ...delivery(1, 'steward'), transport: 'read', state: 'read', ended: now() - 60 }
    render(<Stage b={testBoard({ deliveries: [old] })} />)
    expect(screen.queryByText('Deliveries')).toBeNull()
  })

  it('shows a read delivery with its result, then drops it', () => {
    vi.useFakeTimers()
    const read = { ...delivery(1, 'steward'), transport: 'read', state: 'read', ended: now() }
    render(<Full b={testBoard({ deliveries: [read] })} />)
    expect(screen.getByText('steward · read')).toBeTruthy()
    act(() => {
      vi.advanceTimersByTime(15000)
    })
    expect(screen.queryByText('Deliveries')).toBeNull()
    vi.useRealTimers()
  })

  it('draws recent MR events newest first and drops old ones', () => {
    const rows = [mrEvent(now(), 'svc!2 merged'), mrEvent(now() - 10, 'svc!1 linked'), mrEvent(now() - 999, 'old')]
    const { container } = render(<Full b={testBoard({ mrevents: rows })} />)
    expect(screen.getByText('MR events')).toBeTruthy()
    const text = container.textContent ?? ''
    expect(text.indexOf('K-1 svc!2 merged')).toBeLessThan(text.indexOf('K-1 svc!1 linked'))
    expect(text).not.toContain('old')
  })

  it('draws no MR events spot when every row is old', () => {
    render(<Stage b={testBoard({ mrevents: [mrEvent(now() - 999, 'old')] })} />)
    expect(screen.queryByText('MR events')).toBeNull()
  })
})

describe('Stage session faces', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setRegistry({
      roles: [{ key: 'reviewer', label: 'Reviewer', name: 'Revnick', critter: 'reviewer', verb: 'reviewing' }],
      steps: [],
      stages: ['review'],
      routes: [],
      moved: {},
    })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const now = () => Math.floor(Date.now() / 1000)
  const NAME = 'item:7:reviewer:1'
  const sess = (over: Partial<SessionRow> = {}): SessionRow => ({
    name: NAME,
    kind: 'step',
    state: 'running',
    item: 'review',
    ...over,
  })
  const talk = (): TalkRow => ({ at: now(), session: NAME, text: 'review show 7' })
  const face = (label: string) => {
    const spot = screen.getByText(label).parentElement?.parentElement
    return spot?.querySelector('svg.critter')?.getAttribute('aria-label') ?? ''
  }
  const CAT_OR_DOG = /^(cat|dog) /

  it('draws a review item reviewer in Stopping as a cat or dog', () => {
    render(<Stage b={testBoard({ state: 'stopping', sessions: [sess({ wind: 'saving' })] })} />)
    expect(face('Stopping')).toMatch(CAT_OR_DOG)
  })

  it('draws a running and an ended reviewer in talk as a cat or dog', () => {
    const running = render(<Stage b={testBoard({ talk: [talk()], sessions: [sess()] })} />)
    expect(face('Talk')).toMatch(CAT_OR_DOG)
    running.unmount()
    const ended = [{ name: NAME, kind: 'step', item: 'review', at: now() }]
    render(<Stage b={testBoard({ talk: [talk()], ended })} />)
    expect(face('Talk')).toMatch(CAT_OR_DOG)
  })

  it('draws no Sessions spot', () => {
    const ended = [{ name: 'item:8:reviewer:1', kind: 'step', item: 'review', at: now() }]
    render(<Stage b={testBoard({ sessions: [sess({ epoch: now() })], ended })} />)
    expect(screen.queryByText('Sessions')).toBeNull()
  })

  it.each(['issue', 'part'])('keeps a reviewer on a %s a meerkat', item => {
    render(<Stage b={testBoard({ state: 'stopping', sessions: [sess({ item, wind: 'saving' })] })} />)
    expect(face('Stopping')).toMatch(/^meerkat /)
  })
})

describe('Spots', () => {
  it('keeps the given order with a wide spot, which outlasts the fourth', () => {
    const s = (k: string, wide = false) => (
      <Spot key={k} icon={Bot} label={k} wide={wide}>
        x
      </Spot>
    )
    render(<Spots spots={[s('inbox'), s('duty'), s('patrol', true), s('desk')]} />)
    const shown = screen.getAllByText(/^(inbox|duty|patrol|desk)$/).map(n => n.textContent)
    expect(shown).toEqual(['inbox', 'duty', 'patrol'])
  })

  it('gives the unpaired narrow spot its whole row, wherever the wide one stands', () => {
    const s = (k: string, wide = false) => (
      <Spot key={k} icon={Bot} label={k} wide={wide}>
        x
      </Spot>
    )
    const full = (label: string) => screen.getByText(label).closest('.col-span-full') !== null
    const { unmount } = render(<Spots spots={[s('stop'), s('checks', true)]} />)
    expect([full('stop'), full('checks')]).toEqual([true, true])
    unmount()
    render(<Spots spots={[s('a'), s('b'), s('c')]} />)
    expect([full('a'), full('b'), full('c')]).toEqual([false, false, true])
  })
})

const fit = (min: [number, number], max: [number, number], weight: number): SpotFit => ({ min, max, weight })
const size = (p: { cols: number; rows: number }) => [p.cols, p.rows]

describe('gridLayout', () => {
  it('places heavier spots first at max size', () => {
    const { placed, mini } = gridLayout([
      { key: 'light', fit: fit([2, 2], [4, 2], 3) },
      { key: 'heavy', fit: fit([2, 2], [4, 2], 5) },
    ])
    expect(placed.map(p => [p.key, p.col, p.row, ...size(p)])).toEqual([
      ['heavy', 0, 0, 4, 2],
      ['light', 0, 2, 4, 2],
    ])
    expect(mini).toEqual([])
  })

  it('keeps the input order of equal weights', () => {
    const one = fit([1, 1], [2, 1], 1)
    const { placed } = gridLayout([
      { key: 'a', fit: one },
      { key: 'b', fit: one },
      { key: 'c', fit: one },
    ])
    expect(placed.map(p => p.key)).toEqual(['a', 'b', 'c'])
  })

  it('shrinks the lightest to min when crowded', () => {
    const { placed, mini } = gridLayout([
      { key: 'a', fit: fit([4, 2], [4, 2], 4) },
      { key: 'b', fit: fit([2, 1], [4, 1], 3) },
      { key: 'c', fit: fit([2, 1], [4, 1], 2) },
      { key: 'd', fit: fit([2, 1], [4, 1], 1) },
    ])
    expect(placed.map(p => [p.key, ...size(p)])).toEqual([
      ['a', 4, 2],
      ['b', 4, 1],
      ['c', 2, 1],
      ['d', 2, 1],
    ])
    expect(mini).toEqual([])
  })

  it('sends what still does not fit to the mini strip, heaviest first', () => {
    const keys = ['a', 'b', 'c', 'd', 'e', 'f']
    const { placed, mini } = gridLayout(keys.map((key, i) => ({ key, fit: fit([2, 2], [2, 2], 6 - i) })))
    expect(placed.map(p => p.key)).toEqual(['a', 'b', 'c', 'd'])
    expect(mini).toEqual(['e', 'f'])
    expect([...placed.map(p => p.key), ...mini].sort()).toEqual(keys)
  })

  it('sends a light spot to mini before shrinking the heaviest', () => {
    const { placed, mini } = gridLayout([
      { key: 'heavy', fit: fit([2, 2], [4, 3], 7) },
      { key: 'a', fit: fit([2, 1], [2, 2], 3) },
      { key: 'b', fit: fit([2, 1], [2, 2], 2) },
      { key: 'c', fit: fit([2, 1], [2, 2], 1) },
    ])
    expect(placed.map(p => [p.key, p.row, ...size(p)])).toEqual([
      ['heavy', 0, 4, 3],
      ['a', 3, 2, 1],
      ['b', 3, 2, 1],
    ])
    expect(mini).toEqual(['c'])
  })

  it('pushes lighter spots to min and the mini strip for a grown Checks', () => {
    const { placed, mini } = gridLayout([
      { key: 'checks', fit: needFit(FIT.checks, 3, 20, 3) },
      { key: 'update', fit: FIT.update },
      { key: 'talk', fit: FIT.talk },
      { key: 'auto', fit: FIT.auto },
    ])
    expect(placed.map(p => [p.key, p.row, ...size(p)])).toEqual([
      ['checks', 0, 4, 3],
      ['update', 3, 2, 1],
    ])
    expect(mini).toEqual(['talk', 'auto'])
  })
})

describe('needFit', () => {
  it('grows Checks rows to hold the chip rows, at most four', () => {
    expect(needFit(FIT.checks, 3, 20, 3)).toMatchObject({ min: [4, 3], max: [4, 3] })
    expect(needFit(FIT.checks, 2, 20, 3)).toMatchObject({ min: [4, 3], max: [4, 3] })
    expect(needFit(FIT.checks, 1, 20, 3)).toBe(FIT.checks)
    expect(needFit(FIT.checks, 9, 20, 3)).toMatchObject({ min: [4, 4], max: [4, 4] })
  })
})

describe('usePeak', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('holds the highest count for the hold time and rises at once', () => {
    const { result, rerender } = renderHook(({ n }) => usePeak(n, 1800), { initialProps: { n: 3 } })
    rerender({ n: 1 })
    expect(result.current).toBe(3)
    act(() => {
      vi.advanceTimersByTime(1800)
    })
    expect(result.current).toBe(1)
    rerender({ n: 4 })
    expect(result.current).toBe(4)
  })
})

describe('Query in a Checks cell', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(314)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows one chip row and +N in a two-row cell', () => {
    const jobs: SceneJob[] = Array.from({ length: 5 }, (_, i) => ({
      key: 'j' + i,
      label: 'job' + i,
      icon: Bot,
      state: 'running',
    }))
    render(
      <SpotCell.Provider value={{ rows: 2, cols: 4 }}>
        <Query jobs={jobs} />
      </SpotCell.Provider>,
    )
    expect(screen.getAllByText(/^job\d$/)).toHaveLength(1)
    expect(screen.getByText('+4')).toBeTruthy()
  })
})

const gridSpot = (key: string, f: SpotFit): GridSpot => ({
  key,
  fit: f,
  icon: Bot,
  label: 'Label ' + key,
  node: (
    <Spot key={key} icon={Bot} label={'Label ' + key}>
      <span>body {key}</span>
    </Spot>
  ),
})

describe('MiniStrip', () => {
  const chips = (n: number) => Array.from({ length: n }, (_, i) => gridSpot('s' + (i + 1), fit([1, 1], [1, 1], 1)))

  it('caps at eight chips, the eighth turning into +N with the rest in its tip', () => {
    render(<MiniStrip chips={chips(10)} />)
    const all = screen.getAllByTestId('mini-chip')
    expect(all).toHaveLength(8)
    expect(all.map(c => c.textContent)).toEqual(['', '', '', '', '', '', '', '+3'])
    expect(all[7].getAttribute('aria-label')).toBe('Label s8\nLabel s9\nLabel s10')
    expect(all[0].getAttribute('aria-label')).toBe('Label s1')
  })

  it('shows every chip while there are eight or fewer', () => {
    render(<MiniStrip chips={chips(3)} />)
    expect(screen.getAllByTestId('mini-chip')).toHaveLength(3)
    expect(screen.queryByText(/^\+/)).toBeNull()
  })
})

describe('GridSpots', () => {
  it('gives a lone narrow spot its own size', () => {
    const { container } = render(<GridSpots spots={[gridSpot('solo', fit([1, 2], [2, 2], 1))]} />)
    const root = container.firstElementChild
    expect(root?.className).toContain('items-center')
    expect(root?.firstElementChild?.getAttribute('style')).toContain('repeat(4, minmax(0, 1fr))')
    expect(screen.getByText('body solo').closest<HTMLElement>('[style*="grid-column"]')?.style.gridColumn).toBe(
      '1 / span 2',
    )
    expect(screen.getByText('body solo')).toBeTruthy()
  })

  it('shows the say line with no spot', () => {
    render(<GridSpots spots={[false, undefined]} say={{ text: 'Watching', tone: 'done' }} />)
    expect(screen.getByText('Watching')).toBeTruthy()
  })

  it('shows only the head line of a one-row spot', () => {
    render(<GridSpots spots={[gridSpot('thin', fit([2, 1], [2, 1], 1))]} />)
    expect(screen.getByText('Label thin')).toBeTruthy()
    expect(screen.queryByText('body thin')).toBeNull()
  })

  it('puts the spots that do not fit in chips', () => {
    const spots = Array.from({ length: 5 }, (_, i) => gridSpot('s' + i, fit([2, 2], [2, 2], 5 - i)))
    render(<GridSpots spots={spots} />)
    expect(screen.getAllByTestId('mini-chip').map(c => c.getAttribute('aria-label'))).toEqual(['Label s4'])
    expect(screen.queryByText('body s4')).toBeNull()
    expect(screen.getByText('body s3')).toBeTruthy()
  })
})

describe('Patrol on an unreachable site', () => {
  const down = () =>
    testBoard({
      checks: [{ name: 'work-net', type: 'ping', state: 'down' }],
      features: [{ name: 'tasks', live: false, ready: false, holder: 'work-net' }],
    })
  const health: Parameters<typeof patrolSay>[1] = {
    b: null,
    connected: true,
    at: 0,
    stale: false,
    update: null,
    lostAt: 0,
    gone: false,
  }

  it('says Watching as usual', () => {
    const said = patrolSay(down(), health)
    expect(said.text).toBe('Watching')
    expect(said.sub).toBe('all jobs refreshed')
    expect(patrolSay({ ...down(), next: '5m' }, health).sub).toBe('next refresh 5m')
  })

  it('says Watching on a locked Mac, never Away', () => {
    const locked = testBoard({
      checks: [{ name: 'unlocked', type: 'cmd', state: 'down', every: 60, features: ['os'], output: 'locked' }],
      features: [{ name: 'os', live: false, ready: false, holder: 'unlocked' }],
    })
    expect(patrolSay(locked, health).text).toBe('Watching')
    expect(patrolMood(locked, false)).toBe('waits')
  })

  it('poses waits, not rest', () => {
    expect(patrolMood(down(), false)).toBe('waits')
    expect(patrolMood(down(), true)).toBe('busy')
  })

  it('poses stale on a stale board, busy still winning', () => {
    const stale = { ...down(), stale: true }
    expect(patrolMood(stale, false)).toBe('stale')
    expect(patrolMood(stale, true)).toBe('busy')
  })

  it('never reads offline on the hero', () => {
    const { container } = render(<PatrolHero b={down()} />)
    expect(container.textContent?.toLowerCase()).not.toContain('offline')
  })

  it('reads idle on a held board, with no held features', () => {
    const b = { ...down(), state: 'held · work-net, tasks' }
    shownBoard.b = b
    const { container } = render(<PatrolHero b={b} />)
    expect(screen.getByText('idle')).toBeTruthy()
    expect(container.textContent?.toLowerCase()).not.toContain('offline')
    expect(container.textContent).not.toContain('work-net')
  })
})

describe('patrolStatus', () => {
  const none = { checks: false, busy: false }

  it('drops held when nothing runs', () => {
    expect(patrolStatus('held · work-net, tasks', none)).toBe('idle')
  })

  it('reads checking on a held board with running checks', () => {
    expect(patrolStatus('held · work-net', { checks: true, busy: true })).toBe('checking')
  })

  it('reads working while another spot is live', () => {
    expect(patrolStatus('idle', { checks: false, busy: true })).toBe('working')
  })

  it('passes stopping, an update phase and a lost link through', () => {
    const live = { checks: true, busy: true }
    for (const s of ['stopping', 'building', 'disconnected']) expect(patrolStatus(s, live)).toBe(s)
  })

  it('shows checking on the first line without the job names, which stay on the second', () => {
    const job = (name: string) => ({
      name,
      label: name,
      owner: 'patrol',
      does: [],
      state: 'running' as const,
      every: '1m',
    })
    const b = testBoard({ state: 'idle', step: 'Disk, lalala', jobs: [job('Disk'), job('lalala')] })
    shownBoard.b = b
    render(<PatrolHero b={b} />)
    expect(screen.getByText('checking')).toBeTruthy()
    expect(screen.queryByText('Disk, lalala')).toBeNull()
    expect(screen.getAllByText('checking Disk, lalala')).toHaveLength(1)
  })

  it('reads working during a recent talk row on the hero', () => {
    const b = testBoard({ state: 'idle', talk: [{ at: Math.floor(Date.now() / 1000), session: 'DEMO-1', text: 'hi' }] })
    shownBoard.b = b
    render(<PatrolHero b={b} />)
    expect(screen.getByText('working')).toBeTruthy()
    expect(screen.queryByText('idle')).toBeNull()
  })
})

describe('patrolLine', () => {
  const quiet = { status: 'idle', winding: 0, cmds: [], now: 100000 }

  it('joins what happens now', () => {
    expect(patrolLine({ ...quiet, checking: 'a, b', reload: 'building', winding: 2, cmds: ['ship'] })).toBe(
      'a, b · reloading: building · saving 2 sessions · running ship',
    )
  })

  it('skips the reload phase shown as status', () => {
    expect(patrolLine({ ...quiet, reload: 'building', status: 'building', last: { text: 'merged', at: 99990 } })).toBe(
      'merged · now',
    )
  })

  it('shows the last action with its age', () => {
    const line = patrolLine({ ...quiet, last: { text: 'DEMO-1 merged a change', at: quiet.now - 180 } })
    expect(line).toBe('DEMO-1 merged a change · 3m')
  })

  it('falls back to a fun line that holds still within a slot', () => {
    const old = { text: 'old', at: quiet.now - 3600 }
    const a = patrolLine({ ...quiet, last: old })
    expect(a).not.toBe('')
    expect(a).not.toContain('old')
    expect(patrolLine({ ...quiet, now: quiet.now + 60, last: old })).toBe(a)
    expect(patrolLine({ ...quiet, last: undefined })).toBe(a)
  })
})

describe('Patrol stage on the grid', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const now = () => Math.floor(Date.now() / 1000)
  const crowded = () =>
    testBoard({
      stale: true,
      state: 'stopping',
      jobs: [{ name: 'mrs', label: 'MRs', owner: 'patrol', does: [], state: 'running', every: '5m' }],
      sessions: [{ name: 'DEMO-1', kind: 'planner', state: 'running', epoch: now(), wind: 'saving' }],
      commands: [{ cmd: 'ship', target: 'DEMO-1', state: 'running', ts: now() - 60 }],
      talk: [{ at: now(), session: 'DEMO-1', text: 'issue list' }],
      changes: [{ at: now(), text: 'merged a change', tone: 'done' }],
    })
  it('keeps every spot on the grid or in a chip', () => {
    render(<PatrolHero b={crowded()} />)
    const scene = within(screen.getByTestId('scene'))
    for (const label of ['Update', 'Stopping', 'Commands', 'Talk', 'On its own'])
      expect(scene.queryAllByText(label).length + scene.queryAllByLabelText(label).length, label).toBeGreaterThan(0)
  })
})
