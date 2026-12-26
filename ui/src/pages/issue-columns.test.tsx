import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { RefusedRead } from '../lib/api'
import { toIssueRow } from '../lib/cards'
import { forgetPicks, picksOf } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { disarmDrawn, KeyOutward } from '../ui/cmd'
import { IssueColumns } from './issue-columns'

import type { ItemView, Step } from '../api/tracker'

const run = vi.hoisted(() => vi.fn(async () => true))
const getIssue = vi.hoisted(() => vi.fn<(id: number) => Promise<ItemView>>())
const getIssueDiff = vi.hoisted(() => vi.fn())
const getIssueBanter = vi.hoisted(() => vi.fn())
const getCalls = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run,
  getCalls,
  getIssue,
  getIssueDiff,
  getIssueBanter,
  getItemDocs: () => Promise.resolve([]),
  getDeliveries: () => Promise.resolve([]),
  getSubscriptions: () => Promise.resolve([]),
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const BASE = '#/issues/issue/7'
const DESK = 'desk:issues:'
const PATCH = ['diff --git a/a.ts b/a.ts', '--- a/a.ts', '+++ b/a.ts', '@@ -1 +1 @@', '-one', '+two', ''].join('\n')

const stepOf = (id: number, step: string, round: number, ended?: number): Step => ({
  id,
  item: 7,
  attempt: 1,
  step,
  round,
  role: 'coder',
  started: id,
  ended,
  result: ended ? 'done' : undefined,
  output: { report: 'Report ' + id },
})
const STEPS = [stepOf(11, 'plan', 1, 12), stepOf(12, 'code', 1, 13), stepOf(13, 'code', 2)]

const viewOf = (over: Partial<ItemView> = {}): ItemView => ({
  id: 7,
  created: 1,
  updated: 1,
  kind: 'issue',
  category: 'bug',
  origin: 'user',
  title: 'Issue seven',
  body: 'The body',
  state: 'working',
  waiting: {},
  shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
  files: [],
  attempt: 1,
  comments: [],
  steps: STEPS,
  trail: STEPS,
  ...over,
})

const boardOf = (...views: ItemView[]) => testBoard({ steward: { issues: views.map(v => toIssueRow(v)) } })

function Page() {
  return <IssueColumns route={useRoute().slice(2)} />
}

const go = (path: string) => history.replaceState(null, '', '/' + path)
const open = (path: string, b = boardOf(viewOf())) => {
  go(path)
  return render(
    <PanelContext.Provider value={false}>
      <KeyOutward.Provider value>
        <BoardFixture.Provider value={b}>
          <Page />
        </BoardFixture.Provider>
      </KeyOutward.Provider>
    </PanelContext.Provider>,
  )
}

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  run.mockClear()
  getIssue.mockReset()
  getIssue.mockImplementation(() => Promise.resolve(viewOf()))
  getIssueDiff.mockReset()
  getIssueDiff.mockResolvedValue({ patch: PATCH })
  getCalls.mockReset()
  getCalls.mockResolvedValue({ entries: [], total: 0, window: 20, kinds: [], statuses: [] })
  getIssueBanter.mockReset()
  getIssueBanter.mockResolvedValue({
    entries: STEPS.toReversed().map(s => ({
      key: 'step:' + s.id,
      ts: s.started,
      kind: 'step',
      id: s.id,
      row: { id: s.id, ts: s.started, who: s.role, kind: s.step, text: s.output.report, anchor: 'step-' + s.id },
    })),
    total: STEPS.length,
    window: 20,
    filed: { id: -7, ts: 1, who: 'user', kind: 'filed', text: 'The body' },
  })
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
const pane = () => document.querySelector<HTMLElement>('[data-desk-detail]') ?? document.body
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

describe('IssueColumns', () => {
  it('walks to the diff, a run and back by the keys, the focus on the row it left', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    expect(picksOf(DESK)?.open.key).toBe('issue:7')
    walkTo('diff')
    expect(location.hash).toBe(BASE)
    press('Enter')
    expect(location.hash).toBe(BASE + '/diff')
    await waitFor(() => expect(names()).toEqual(['diff']))
    expect(spines()).toEqual(['Issues', '#7'])
    await waitFor(() => expect(document.activeElement?.hasAttribute('data-diff-head')).toBe(true))
    await waitFor(() => expect(footer()).toMatch(/, \. ?file.*esc ?#7/))
    press('Escape')
    expect(location.hash).toBe(BASE)
    await waitFor(() => expect(focused()).toBe('diff'))

    walkTo('step:code')
    press('Enter')
    expect(location.hash).toBe(BASE + '/step/code')
    await waitFor(() => expect(focused()).toBe('run:13'))
    walkTo('run:12')
    press('Enter')
    expect(location.hash).toBe(BASE + '/step/code/12')
    expect(await screen.findByText('Report 12')).toBeTruthy()
    press('Escape')
    await waitFor(() => expect(focused()).toBe('run:12'))
    press('Escape')
    await waitFor(() => expect(focused()).toBe('step:code'))
    press('Escape')
    expect(location.hash).toBe('#/issues')
  })

  it.each([
    ['', ['#7', 'now'], ['now']],
    ['/now', ['#7', 'now'], ['now']],
    ['/activity', ['#7', 'activity'], ['activity']],
    ['/diff', ['diff'], []],
    ['/text/filed', ['#7', 'Filed'], ['text:filed']],
    ['/step/code', ['code', 'run'], ['run:13']],
    ['/step/code/12', ['code', 'run'], ['run:12']],
  ])('opens the column %s names', async (path, columns, rows) => {
    open(BASE + path)
    await waitFor(() => expect(names().slice(0, columns.length)).toEqual(columns))
    expect(picked()).toEqual(rows)
    expect(location.hash).toBe(BASE + path)
  })

  it.each([
    ['#issue-diff', '/diff'],
    ['#issue-bus', '/bus'],
    ['#issue-approvals', '/approvals'],
    ['#steward-timeline', '/activity'],
    ['#text-filed', '/text/filed'],
    ['#step-12', '/step/code/12'],
    ['#comment-5', '/activity#comment-5'],
    ['#steward-related', '/now#steward-related'],
    ['/view/1', '/activity/view/1'],
    ['#message-5', '/now#message-5'],
    ['#message-6', '/activity#message-6'],
  ])('leads the old address %s to its column', async (from, to) => {
    const message = { id: 5, at: 1, kind: 'note', sender: 'steward', text: 'Look here', item: 7, item_kind: 'issue' }
    open(BASE + from, { ...boardOf(viewOf()), moves: [message] })
    await waitFor(() => expect(location.hash).toBe(BASE + to))
    await waitFor(() => expect(names().length).toBeGreaterThan(0))
  })

  it('draws an issue the board does not list, a closed one too', async () => {
    getIssue.mockResolvedValue(viewOf({ state: 'landed', closed: 20, sha: 'abcdef1234' }))
    open(BASE, boardOf())
    expect(await screen.findByRole('heading', { name: 'Issue seven' })).toBeTruthy()
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('step:code')
  })

  it('draws the steps of a closed issue the board lists without them and leaves the desk on its row', async () => {
    const shut = viewOf({ state: 'done', closed: Math.floor(Date.now() / 1000) })
    const lean = boardOf({ ...shut, steps: undefined, trail: undefined })
    getIssue.mockResolvedValue(shut)
    open(BASE, lean)
    await waitFor(() => expect(focused()).toBe('now'))
    expect(picksOf(DESK)?.closed.key).toBe('issue:7')
    expect(localStorage.getItem('patrol:' + DESK + 'closed')).toBe('true')
    await waitFor(() => expect(document.querySelector('[data-column-row="step:code"]')).toBeTruthy())
    cleanup()
    open(BASE + '#step-12', lean)
    await waitFor(() => expect(location.hash).toBe(BASE + '/step/code/12'))
    expect(await screen.findByText('Report 12')).toBeTruthy()
  })

  it('says when there is no such issue and offers Retry on another error', async () => {
    getIssue.mockRejectedValue(new RefusedRead('no issue', 404))
    open(BASE, boardOf())
    expect(await screen.findByText('No issue #7.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
    cleanup()
    getIssue.mockRejectedValueOnce(new RefusedRead('disk is full', 500)).mockResolvedValue(viewOf())
    open(BASE, boardOf())
    expect(await screen.findByText(/disk is full/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('heading', { name: 'Issue seven' })).toBeTruthy()
  })

  it('reaches every link and button of now, and the head’s in the Space menu', async () => {
    onTestFinished(stubLayout())
    const ask = {
      id: 4,
      item: 7,
      at: 1,
      question: 'Land it?',
      options: [
        { key: 'Land', label: 'Land', action: 'land' },
        { key: 'Wait', label: 'Wait' },
      ],
    }
    const asking = viewOf({ state: 'asking', ask, asks: [ask] })
    getIssue.mockResolvedValue(asking)
    open(BASE + '/now', boardOf(asking))
    await waitFor(() => expect(document.activeElement?.textContent).toMatch(/Land/))
    await act(async () => {})
    const seen = new Set<Element | null>([document.activeElement])
    for (const code of ['ArrowUp', 'ArrowDown'])
      for (let n = 0; n < 100; n++) {
        const from = document.activeElement
        press(code)
        if (document.activeElement === from) break
        seen.add(document.activeElement)
      }
    const targets = [...pane().querySelectorAll('a[href], button:not(:disabled), summary')]
    expect(targets.length).toBeGreaterThan(1)
    expect(targets.filter(el => !seen.has(el)).map(el => el.outerHTML.slice(0, 120))).toEqual([])
    press('Space', ' ')
    const menu = within(await screen.findByRole('menu'))
    for (const label of ['Stop', 'Stop step', 'Reset to groom', 'Close as wontfix'])
      expect(menu.getByText(label)).toBeTruthy()
  })

  it('stops the issue on the second x, a wait shown until Esc or a press elsewhere', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh')
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    const armed = () => [
      document.querySelector('[data-waits]')?.tagName,
      footer().includes('Press x again'),
      /esc ?cancel/.test(footer()),
    ]
    const calm = [undefined, false, false]
    press('KeyX', 'x')
    expect(armed()).toEqual(['BUTTON', true, true])
    press('Escape')
    expect([armed(), location.hash]).toEqual([calm, BASE])
    press('KeyX', 'x')
    act(() => void disarmDrawn())
    expect(armed()).toEqual(calm)
    press('KeyX', 'x')
    fireEvent.pointerDown(document.body)
    expect(armed()).toEqual(calm)
    press('KeyD', 'd')
    await waitFor(() => expect(names()).toEqual(['diff']))
    press('KeyX', 'x')
    expect(armed()).toEqual(['A', true, true])
    expect(run).not.toHaveBeenCalled()
    press('KeyX', 'x')
    expect(run).toHaveBeenCalledExactlyOnceWith('item-stop', { item: 7 })
    expect(armed()).toEqual(calm)
  })

  it('takes the question on i from any column, and opens now on its answer', async () => {
    const ask = { id: 9, item: 7, at: 1, question: 'Go?', options: [{ key: 'Go', label: 'Go on', action: 'approve' }] }
    const asks = viewOf({ state: 'asking', ask, asks: [ask], judge_wait: 'waits for a test' })
    getIssue.mockResolvedValue(asks)
    open(BASE + '/now', boardOf(asks))
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Go'))
    press('KeyV', 'v')
    await waitFor(() => expect(names()).toEqual(['#7', 'activity']))
    press('KeyI', 'i')
    press('KeyI', 'i')
    expect(run).toHaveBeenCalledExactlyOnceWith('deputy-mine', { id: 9 })
  })

  it('opens the running step from now and comes back, a question keeping Enter', async () => {
    const session = { name: 'item:7:coder:1', kind: 'step', state: 'running', item: 'issue' } as const
    const link = () => document.querySelector<HTMLElement>('[data-live-run] a')
    const calls = Array.from({ length: 7 }, (_, n) => ({
      id: 7 - n,
      at: 7 - n,
      tool: 'Bash',
      kind: 'git',
      target: '',
      command: 'git log -' + (7 - n),
      status: 'ok',
    }))
    getCalls.mockResolvedValue({ entries: calls, total: 30, window: 7, kinds: [], statuses: [] })
    open(BASE + '/now', { ...boardOf(viewOf()), sessions: [session] })
    await waitFor(() => expect(document.activeElement).toBe(link()))
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/now/run/13'))
    await waitFor(() => expect(names()).toEqual(['now', 'run']))
    const long = () => within(document.querySelector<HTMLElement>('[data-column="run"]') ?? document.body)
    await waitFor(() =>
      expect(
        long()
          .getAllByRole('listitem')
          .filter(x => x.closest('[data-live-run]')),
      ).toHaveLength(7),
    )
    expect(long().getByRole('button', { name: 'Show more 23' })).toBeTruthy()
    press('Escape')
    expect(location.hash).toBe(BASE + '/now')
    await waitFor(() => expect(document.activeElement).toBe(link()))

    // Opened from the desk, Esc goes back to it.
    cleanup()
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    const entry = (index: number, hash: string) => ({ index, url: location.origin + location.pathname + hash })
    vi.stubGlobal('NavigateEvent', Event)
    vi.stubGlobal('navigation', {
      canGoBack: true,
      currentEntry: entry(1, BASE + '/now/run/13'),
      entries: () => [entry(0, '#/issues'), entry(1, BASE + '/now/run/13')],
    })
    open(BASE + '/now/run/13', { ...boardOf(viewOf()), sessions: [session] })
    await waitFor(() => expect(names()).toEqual(['now', 'run']))
    press('Escape')
    expect(back).toHaveBeenCalledOnce()
    vi.unstubAllGlobals()
    vi.stubGlobal('ResizeObserver', observer)

    cleanup()
    const ask = { id: 9, item: 7, at: 1, question: 'Go?', options: [{ key: 'Go', label: 'Go on', action: 'approve' }] }
    const asks = viewOf({ state: 'asking', ask, asks: [ask] })
    getIssue.mockResolvedValue(asks)
    open(BASE + '/now', { ...boardOf(asks), sessions: [session] })
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Go'))
  })

  it('stops nothing on a landed issue', async () => {
    const landed = viewOf({ state: 'landed', sha: 'abcdef1234' })
    getIssue.mockResolvedValue(landed)
    open(BASE, boardOf(landed))
    await waitFor(() => expect(focused()).toBe('now'))
    press('KeyX', 'x')
    press('KeyX', 'x')
    expect(run).not.toHaveBeenCalled()
  })
})
