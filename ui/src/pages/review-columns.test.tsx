import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ColAuthor, ColPick, ColReviewing, ColVerdict } from '../api/tracker'
import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { RefusedRead } from '../lib/api'
import { forgetPicks, picksOf } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { KeyOutward } from '../ui/cmd'
import { ReviewColumns } from './review-columns'

import type { ItemView, Step } from '../api/tracker'
import type { Board, Finding, ReviewDetail } from '../lib/types'

const run = vi.hoisted(() => vi.fn(async () => true))
const getIssue = vi.hoisted(() => vi.fn<(id: number) => Promise<ItemView>>())
const getReview = vi.hoisted(() => vi.fn<(id: string) => Promise<Partial<ReviewDetail>>>())
const postFindings = vi.hoisted(() => vi.fn(async () => true))
const getIssueBanter = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run,
  getIssue,
  getReview,
  postFindings,
  getIssueBanter,
  getReviewDiff: () => Promise.resolve({ patch: PATCH }),
  getItemDocs: () => Promise.resolve([{ version: 1, at: 1, body: 'What the MR says' }]),
  getDeliveries: () => Promise.resolve([]),
  getSubscriptions: () => Promise.resolve([]),
  getEvents: () => Promise.resolve([]),
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const BASE = '#/reviews/7'
const DESK = 'desk:reviews:'
const PATCH = ['diff --git a/a.ts b/a.ts', '--- a/a.ts', '+++ b/a.ts', '@@ -1 +1 @@', '-one', '+two', ''].join('\n')

const stepOf = (id: number, step: string, round: number, ended?: number): Step => ({
  id,
  item: 7,
  attempt: 1,
  step,
  round,
  role: 'reviewer',
  started: id,
  ended,
  result: ended ? 'done' : undefined,
  output: { report: 'Report ' + id },
})
const STEPS = [stepOf(11, 'review', 1, 12), stepOf(12, 'review', 2, 13), stepOf(13, 'check', 1, 14)]

const reviewOf = (over: Partial<ItemView> = {}): ItemView => ({
  id: 7,
  created: 1,
  updated: 1,
  kind: 'review',
  category: 'bug',
  origin: 'mr',
  repo: 'group/svc',
  mr: 'https://git.example/group/svc/-/merge_requests/7',
  title: 'Review seven',
  state: 'working',
  column: ColReviewing,
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  docs: { description: { version: 1 } },
  attempt: 1,
  steps: STEPS,
  trail: STEPS,
  ...over,
})

// An answered ask stays held in its module, so each test asks under an `id` of its own.
const asking = (id: number) => {
  const ask = {
    id,
    item: 7,
    at: 1,
    question: 'It changes the clock.',
    options: [
      { key: 'Again', label: 'Review it again', action: 'reply' },
      { key: 'Done', label: 'Post nothing', action: 'drop' },
    ],
  }
  return reviewOf({ state: 'asking', column: ColPick, ask, asks: [ask] })
}

const finding = (n: number, over: Partial<Finding> = {}): Finding => ({
  n,
  severity: 'should',
  path: 'a.go',
  line: n,
  text: 'Finding ' + n,
  comment: '',
  status: 'open',
  posted: false,
  ...over,
})

const boardOf = (cards: ItemView[], over: Partial<Board> = {}): Board =>
  testBoard({
    ...over,
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [{ role: 'inspector', cards }] as unknown as Board['leaders'],
  })

function Page() {
  return <ReviewColumns route={useRoute().slice(1)} />
}

const go = (path: string) => history.replaceState(null, '', '/' + path)
const tree = (b: Board) => (
  <PanelContext.Provider value={false}>
    <KeyOutward.Provider value>
      <BoardFixture.Provider value={b}>
        <Page />
      </BoardFixture.Provider>
    </KeyOutward.Provider>
  </PanelContext.Provider>
)
const open = (path: string, b = boardOf([reviewOf()])) => {
  go(path)
  return render(tree(b))
}

const observer = globalThis.ResizeObserver
let findings: Finding[] = []

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  run.mockClear()
  postFindings.mockClear()
  findings = [finding(1, { severity: 'blocker' }), finding(2)]
  getIssue.mockReset()
  getIssue.mockImplementation(() => Promise.resolve(reviewOf()))
  getReview.mockReset()
  getReview.mockImplementation(id =>
    Promise.resolve({ id, url: reviewOf().mr, repo: 'group/svc', reviewed_sha: 'abcdef1234', findings }),
  )
  getIssueBanter.mockReset()
  getIssueBanter.mockResolvedValue({ entries: [], total: 0, window: 20 })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  go('')
})

const names = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column'))
const spines = () => [...document.querySelectorAll('[data-spine]')].map(x => x.getAttribute('data-spine'))
const picked = () =>
  [...document.querySelectorAll('[data-column-row][aria-current]')].map(x => x.getAttribute('data-column-row'))
const focused = () => document.activeElement?.getAttribute('data-column-row')
function press(code: string, key = code) {
  const el = document.activeElement ?? document.body
  // The browser clicks a link or a button on an Enter the page leaves to it.
  if (fireEvent.keyDown(el, { code, key }) && code === 'Enter') fireEvent.click(el, { detail: 0 })
}
function walkTo(key: string) {
  for (let n = 0; n < 20 && focused() !== key; n++) press('ArrowDown')
  expect(focused()).toBe(key)
}
const footer = () => screen.getByRole('contentinfo').textContent ?? ''
const onFinding = (n: number) => waitFor(() => expect(document.activeElement?.id).toBe('finding-' + n))
const sentOf = (cmd: string) => run.mock.calls.filter(([c]: unknown[]) => c === cmd).map(([, args]: unknown[]) => args)

describe('ReviewColumns', () => {
  it('walks to a finding, the diff, a run and back by the keys, the focus on the row it left', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    expect(picksOf(DESK)?.open.key).toBe('review:7')
    walkTo('findings')
    expect(location.hash).toBe(BASE)
    press('Enter')
    expect(location.hash).toBe(BASE + '/findings')
    await onFinding(1)
    const unstub = stubLayout()
    press('ArrowDown')
    unstub()
    expect(document.activeElement?.id).toBe('finding-2')
    press('Escape')
    expect(location.hash).toBe(BASE)
    await waitFor(() => expect(focused()).toBe('findings'))

    walkTo('diff')
    press('Enter')
    expect(location.hash).toBe(BASE + '/diff')
    await waitFor(() => expect([names(), spines()]).toEqual([['diff'], ['Reviews', '!7']]))
    await waitFor(() => expect(document.activeElement?.hasAttribute('data-diff-head')).toBe(true))
    await waitFor(() => expect(footer()).toMatch(/, \. ?file.*esc ?!7/))
    press('Escape')
    await waitFor(() => expect(focused()).toBe('diff'))

    walkTo('step:review')
    press('Enter')
    expect(location.hash).toBe(BASE + '/step/review')
    await waitFor(() => expect(focused()).toBe('run:12'))
    walkTo('run:11')
    press('Enter')
    expect(location.hash).toBe(BASE + '/step/review/11')
    expect(await screen.findByText('Report 11')).toBeTruthy()
    press('Escape')
    await waitFor(() => expect(focused()).toBe('run:11'))
    press('Escape')
    await waitFor(() => expect(focused()).toBe('step:review'))
    press('Escape')
    expect(location.hash).toBe('#/reviews')
  })

  it('opens the only run of a step at once', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('step:check')
    await waitFor(() => expect(names()).toEqual(['!7', 'run']))
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/step/check/13'))
    expect(await screen.findByText('Report 13')).toBeTruthy()
    press('Escape')
    await waitFor(() => expect(focused()).toBe('step:check'))
    expect(location.hash).toBe(BASE)
    cleanup()

    open(BASE + '/step/check')
    await waitFor(() => expect(location.hash).toBe(BASE + '/step/check/13'))
    cleanup()

    const view = open(BASE + '/step/check/13')
    const pane = () => document.querySelector<HTMLElement>('[data-desk-detail]')
    await waitFor(() => expect(document.activeElement).toBe(pane()))
    const held = pane()
    const steps = [...STEPS, stepOf(14, 'check', 2)]
    const more = reviewOf({ updated: 2, steps, trail: steps })
    getIssue.mockResolvedValue(more)
    view.rerender(tree(boardOf([more])))
    await waitFor(() => expect(names()).toEqual(['check', 'run']))
    expect([location.hash, document.activeElement === held, pane() === held]).toEqual([
      BASE + '/step/check/13',
      true,
      true,
    ])
    expect(screen.getByText('Report 13')).toBeTruthy()
  })

  it.each([
    ['', ['!7', 'now'], ['now']],
    ['/now', ['!7', 'now'], ['now']],
    ['/findings', ['!7', 'findings'], ['findings']],
    ['/activity', ['!7', 'activity'], ['activity']],
    ['/diff', ['diff'], []],
    ['/events', ['!7', 'events'], ['events']],
    ['/text/summary', ['!7', 'Summary'], ['text:summary']],
    ['/step/review', ['review', 'run'], ['run:12']],
    ['/step/review/11', ['review', 'run'], ['run:11']],
  ])('opens the column %s names', async (path, columns, rows) => {
    open(BASE + path)
    await waitFor(() => expect(names().slice(0, columns.length)).toEqual(columns))
    await waitFor(() => expect(picked()).toEqual(rows))
    expect(location.hash).toBe(BASE + path)
  })

  it.each([
    ['#review-findings', '/findings'],
    ['/now#review-findings', '/findings'],
    ['#finding-2', '/findings#finding-2'],
    ['#review-diff', '/diff'],
    ['#review-talk', '/activity'],
    ['#review-activity', '/events'],
    ['#review-steps', ''],
    ['#review-unread', '/now#review-unread'],
    ['#text-summary', '/text/summary'],
    ['#text-summary-v2', '/text/summary'],
    ['#text-summary-v1', '/activity#text-summary-v1'],
    ['#step-11', '/step/review/11'],
    ['#message-6', '/activity#message-6'],
  ])('leads the old address %s to its column', async (from, to) => {
    open(BASE + from)
    await waitFor(() => expect(location.hash).toBe(BASE + to))
    await waitFor(() => expect(names().length).toBeGreaterThan(0))
  })

  it('draws a review the board does not list, a closed one too', async () => {
    getIssue.mockResolvedValue(reviewOf({ state: 'done', closed: 20 }))
    open(BASE, boardOf([]))
    expect(await screen.findByRole('heading', { name: 'Review seven' })).toBeTruthy()
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('text:summary')
    cleanup()
    open(BASE + '#step-11', boardOf([]))
    await waitFor(() => expect(location.hash).toBe(BASE + '/step/review/11'))
    expect(await screen.findByText('Report 11')).toBeTruthy()
  })

  it('leaves the desk on the row of a closed review the board lists', async () => {
    const shut = reviewOf({ state: 'done', column: ColVerdict, closed: Math.floor(Date.now() / 1000) })
    open(BASE, boardOf([shut]))
    await waitFor(() => expect(focused()).toBe('now'))
    expect(picksOf(DESK)?.closed.key).toBe('review:7')
  })

  it('says when there is no such review and offers Retry on another error', async () => {
    getIssue.mockRejectedValue(new RefusedRead('no item', 404))
    open(BASE, boardOf([]))
    expect(await screen.findByText('No review #7.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
    cleanup()
    getIssue.mockResolvedValue(reviewOf({ kind: 'issue' }))
    open(BASE, boardOf([]))
    expect(await screen.findByText('No review #7.')).toBeTruthy()
    cleanup()
    getIssue.mockRejectedValueOnce(new RefusedRead('disk is full', 500)).mockResolvedValue(reviewOf())
    open(BASE, boardOf([]))
    expect(await screen.findByText(/disk is full/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('heading', { name: 'Review seven' })).toBeTruthy()
  })

  it('picks findings by Enter, keeps the pick over a move and posts it on the second press only', async () => {
    open(BASE + '/findings', boardOf([asking(41)]))
    await onFinding(1)
    await waitFor(() => expect(footer()).toMatch(/⏎ ?Pick/))
    press('Enter')
    await waitFor(() => expect(footer()).toMatch(/⏎ ?Unpick/))
    press('Escape')
    await waitFor(() => expect(focused()).toBe('findings'))
    walkTo('events')
    for (let n = 0; n < 9 && focused() !== 'now'; n++) press('ArrowUp')
    press('KeyF', 'f')
    await onFinding(1)
    expect(screen.getByLabelText('Pick finding 1')).toHaveProperty('checked', true)
    const post = () => screen.getByRole('button', { name: /^(Post 1|Confirm: Post 1 comment to !7\?)$/ })
    expect(post().closest('[data-desk-body]')).toBeNull()
    fireEvent.click(post())
    expect(screen.getByText('Post 1 comment to !7?')).toBeTruthy()
    expect(postFindings).not.toHaveBeenCalled()
    fireEvent.click(post())
    await waitFor(() => expect(postFindings).toHaveBeenCalledExactlyOnceWith('7', { 1: 'Finding 1' }, [1]))
  })

  it('enters the open pick at its findings and approves on the second press, naming the MR and its blockers', async () => {
    open(BASE + '/now', boardOf([asking(42)]))
    await screen.findByText('Pick findings · 2')
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Pick findings · 2'))
    const approve = () => {
      const move = document.querySelector<HTMLElement>('#review-move') ?? document.body
      return within(move).getByRole('button', { name: /^(Approve|Confirm: Approve)/ })
    }
    act(() => approve().focus())
    press('Enter')
    expect(screen.getByText('Approve !7 with 1 blocker open?')).toBeTruthy()
    expect(sentOf('review-verdict')).toEqual([])
    press('Enter')
    await waitFor(() => expect(sentOf('review-verdict')).toEqual([{ id: 7, verdict: 'approve' }]))
    cleanup()
    findings = []
    open(BASE + '/now', boardOf([asking(43)]))
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Post nothing'))
  })

  const chat: Board['sessions'] = [{ name: 'chat-review-7', kind: 'chat', state: 'running' }]
  const busy = [...STEPS, stepOf(14, 'review', 3)]
  it.each([
    ['the review', reviewOf(), [], 'item-stop', { item: 7 }],
    ['the chat of a settled review', reviewOf({ state: 'done' }), chat, 'session-stop', { name: 'chat-review-7' }],
  ])('stops %s on the second x', async (_, card, sessions, cmd, args) => {
    getIssue.mockResolvedValue(card)
    open(BASE, boardOf([card], { sessions }))
    await waitFor(() => expect(focused()).toBe('now'))
    press('KeyX', 'x')
    // The run's Stop is picked before it arms.
    if (cmd === 'item-stop') {
      expect(document.activeElement?.hasAttribute('data-run-stop')).toBe(true)
      press('KeyX', 'x')
    }
    expect(footer()).toContain('Press x again')
    expect(sentOf(cmd)).toEqual([])
    press('KeyX', 'x')
    expect(sentOf(cmd)).toEqual([args])
  })

  it('says under the buttons why Chat is off while a step runs', async () => {
    const why = 'Chat: A review step is running · chat once it ends'
    const sessions: Board['sessions'] = [{ name: 'item:7:reviewer:14', kind: 'step', state: 'running', busy: true }]
    const card = reviewOf({ steps: busy, trail: busy })
    open(BASE, boardOf([card], { sessions }))
    expect(await screen.findByText(why)).toBeTruthy()
    cleanup()
    open(BASE, boardOf([card]))
    await waitFor(() => expect(focused()).toBe('now'))
    expect(screen.queryByText(why)).toBeNull()
  })

  it('stops the running step of a held review by its note, and nothing on a settled one', async () => {
    const held = reviewOf({ run: 'stop', steps: busy, trail: busy })
    open(BASE, boardOf([held]))
    await waitFor(() => expect(focused()).toBe('now'))
    press('KeyX', 'x')
    press('KeyX', 'x')
    expect(await screen.findByLabelText(/^Comment to stop/)).toBeTruthy()
    cleanup()
    open(BASE, boardOf([reviewOf({ state: 'done' })]))
    await waitFor(() => expect(focused()).toBe('now'))
    press('KeyX', 'x')
    press('KeyX', 'x')
    expect(sentOf('item-stop')).toEqual([])
  })

  it('marks an unseen review seen once over a move between its columns', async () => {
    open(BASE, boardOf([reviewOf({ state: 'waiting', column: ColAuthor, extra: { unseen: true } })]))
    await waitFor(() => expect(sentOf('review-seen')).toEqual([{ ids: [7] }]))
    press('KeyF', 'f')
    await onFinding(1)
    press('KeyV', 'v')
    await waitFor(() => expect(location.hash).toBe(BASE + '/activity'))
    await act(async () => {})
    expect(sentOf('review-seen')).toEqual([{ ids: [7] }])
  })
})
