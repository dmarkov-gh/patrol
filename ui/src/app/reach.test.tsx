import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { pageRoute } from '../pages/patrol/feature-pages'
import { KIT_CONFIG } from '../pages/kit/fixtures'
import { PAGE_META } from '../sdk/registry'
import { App } from './app-shell'

const rows = vi.hoisted(() => {
  const feature = (name: string) => ({ name, what: 'does ' + name, live: true, ready: true })
  const fact = (repo: string) => ({
    repo,
    path: '/r/' + repo,
    default: 'main',
    branch: 'main',
    dirty: false,
    off_default: false,
    behind: 0,
    registered: true,
    kind: 'work',
    tags: [],
    description: '',
    limits: [],
    depends: [],
    worktrees: [],
    at: 1,
  })
  const task = {
    key: 'K-1',
    summary: 'Task one',
    status: 'To Do',
    line: '',
    tone: 'idle',
    planner: false,
    workers: 0,
    repos: [],
    worktrees: [],
    news: [],
    url: 'https://jira.example.com/K-1',
    can: { stop: true, card: true },
  }
  const mr = 'https://git.example/g/app/-/merge_requests/7'
  const flow = {
    id: 5,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'Issue five',
    state: 'working',
    created: 1,
    updated: 1,
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    steps: [],
  }
  const issue = { id: 5, category: 'bug', text: 'Issue five', source: 'user', age: '1h', at: 5, state: 'working', flow }
  const card = { ...flow, id: 7, kind: 'review', origin: 'mr', repo: 'g/app', mr, title: 'MR 7', column: 'pick' }
  const delivery = {
    id: 3,
    source: 'delivery',
    recipient: 'K-1',
    member: 'planner',
    channel: 'session',
    transport: 'failed',
    kind: 'message',
    state: 'failed',
    sender: 'patrol',
    body: 'pipeline passed',
    at: 1,
    attempts: 3,
    limit: 3,
    stuck: false,
    history: [],
  }
  const subscription = {
    id: 1,
    subscriber: 'steward',
    filter: 'job.failed',
    state: 'open',
    standing: true,
    fixed: false,
    created: 1,
    fired_count: 1,
    failures: 0,
  }
  return {
    // Whether the board says the Mac is in Low Power Mode.
    lowPower: false,
    answers: {
      issue: flow,
      deliveries: { entries: [delivery], total: 1, window: 20 },
      subscriptions: { entries: [subscription], total: 1, window: 20 },
      journal: [{ seq: 1, at: 1, kind: 'item.problem', actor: 'patrol', item: 5, task: 'K-1', text: 'broke' }],
      task: { key: 'K-1', card: '# K-1', files: [{ name: 'a.md', size: 1, at: 1 }], journal: [], trees: [] },
      diff: {
        repo: 'g/app',
        branch: 'b',
        base: 'main',
        scope: '',
        commits: [],
        dirty: false,
        untracked: [],
        patch: 'diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n',
      },
    },
    board: {
      features: [feature('app'), feature('store'), feature('repositories')],
      repo_facts: [fact('g/app'), fact('g/lib')],
      groups: [{ name: 'In Progress', open: true, tasks: [task] }],
      steward: { issues: [issue] },
      leaders: [{ role: 'inspector', cards: [card] }],
      jobs: [{ name: 'sync', label: 'sync', owner: 'patrol', does: [], state: 'error', every: '5m', error: 'no' }],
      checks: [{ name: 'net', type: 'tcp', state: 'down', features: ['store'] }],
      causes: [{ id: 'c1', kind: 'problem', what: 'a cause', why: 'a sample', fix: { kind: 'none' } }],
      instructions: [{ id: 1, text: 'Do it', target: 'repo', source: 'user', state: 'on' }],
      sessions: [{ name: 'chat-1', kind: 'chat', state: 'running' }],
      mrs: [{ name: '!7', url: mr, title: 'MR 7', badge: 'open', tone: 'idle', repo: 'g/app', sha: 'a1' }],
      power: { units: [{ name: 'docker', on: false, managed: true }] },
      pins: {
        place: 'top',
        fold: 'open',
        items: [
          { id: 1, route: 'patrol', kind: 'page', label: 'A pin', widget: '', name: '', cols: 1, rows: 1, sizes: [] },
        ],
      },
    },
  }
})

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- rows hold only the fields the pages read
  const b = testBoard(rows.board as unknown as Parameters<typeof testBoard>[0])
  const lowPower = { ...b, mac: { low_power: true } }
  const health = { b, connected: true, stale: false, at: 0, update: null, lostAt: 0, gone: false }
  return {
    ...real,
    useBoardSlice: <T,>(f: (x: typeof b) => T) => f(rows.lowPower ? lowPower : b),
    useHealth: () => health,
    useBoard: () => b,
    useLoadedBoard: () => b,
    useBoardKey: <T,>(f: (x: typeof b) => T) => f(b),
    useSteward: () => b.steward,
  }
})

const finding = { n: 1, severity: 'major', path: 'a.go', line: 3, text: 't', comment: 'c', status: '', posted: false }
// The first path pattern that matches answers.
const ANSWERS: [RegExp, unknown][] = [
  [/\/api\/config/, KIT_CONFIG],
  [/\/api\/deliveries/, rows.answers.deliveries],
  [/\/api\/subscriptions/, rows.answers.subscriptions],
  [/\/api\/journal/, rows.answers.journal],
  [/\/api\/(issue|review)\/\d+\/diff/, rows.answers.diff],
  [/\/api\/issue\/5$/, rows.answers.issue],
  [/\/api\/task\/K-1$/, rows.answers.task],
  [/\/api\/(profiles|tables)/, []],
  [
    /\/api\/record\//,
    {
      table: 'db_query',
      id: '1',
      owner: '',
      fields: [{ name: 'item', type: 'INTEGER', value: 5, ref: { table: 'item', column: 'id', id: '5' } }],
      in: [],
    },
  ],
  [
    /\/api\/review\/7$/,
    {
      id: '7',
      url: 'https://git.example/g/app/-/merge_requests/7',
      repo: 'g/app',
      worktree: '',
      state: 'done',
      sha: 'a1',
      head: 'a1',
      reviewed_sha: 'a1',
      verdict: 'approve',
      summary: 'fine',
      findings: [finding],
    },
  ],
]

const answerOf = (path: string) => {
  if (path.endsWith('/api/runtime')) return new Response('', { status: 503 })
  const found = ANSWERS.find(([re]) => re.test(path))
  return new Response(JSON.stringify(found ? found[1] : { ok: true, flash: '' }))
}

beforeEach(() => {
  stubLayout()
  vi.stubGlobal('innerWidth', 1280)
  vi.stubGlobal('innerHeight', 800)
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  vi.stubGlobal('NavigateEvent', class extends Event {})
  vi.stubGlobal('navigation', new EventTarget())
  Element.prototype.scrollTo = () => {}
  vi.spyOn(globalThis, 'fetch').mockImplementation(path => Promise.resolve(answerOf(String(path))))
})
afterEach(() => {
  cleanup()
  localStorage.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const focused = () => (document.activeElement instanceof HTMLElement ? document.activeElement : document.body)
const press = (code: string, key = code) => act(async () => void fireEvent.keyDown(focused(), { code, key }))

// The page drawn, its first block framed and its lazy parts loaded.
async function open(route: string) {
  history.replaceState(null, '', '/?in=cmux&bridge#/' + route)
  render(<App />)
  await waitFor(
    async () => {
      await act(() => vi.dynamicImportSettled())
      expect(document.querySelector('[data-framed]')).toBeTruthy()
      expect(document.querySelector('main .shimmer')).toBeNull()
    },
    { timeout: 60000 },
  )
  return screen.getByRole('main')
}

async function toTop() {
  for (let n = 0; n < 50; n++) {
    const from = focused()
    await press('ArrowUp')
    if (focused() === from) break
  }
}

// Every element the arrows give the focus to from the focused block down, a walked tab strip's tabs with them.
async function walk(): Promise<Set<Element>> {
  const seen = new Set<Element>()
  const mark = () => {
    seen.add(focused())
    for (const tab of focused().closest('[role="tablist"]')?.querySelectorAll('button') ?? []) seen.add(tab)
  }
  // Presses `code` while it moves the focus within `block`.
  const run = async (code: string, block: HTMLElement) => {
    for (let n = 0; n < 200; n++) {
      const from = focused()
      await press(code)
      if (focused() === from || !block.contains(focused())) return
      mark()
    }
  }
  for (let n = 0; n < 100; n++) {
    const block = focused()
    mark()
    await press('Enter')
    if (focused() !== block && block.contains(focused())) {
      mark()
      await run('ArrowDown', block)
      await run('ArrowUp', block)
      // The layout stub puts a row's own controls on its left half.
      for (const row of [...seen].filter(el => el !== block && block.contains(el) && el.querySelector(TARGETS))) {
        if (row instanceof HTMLElement) act(() => row.focus())
        await run('ArrowLeft', block)
      }
      await press('Escape', 'Escape')
    }
    const from = focused()
    await press('ArrowDown')
    if (focused() === from) break
  }
  return seen
}

// Walks up, by keys only, to the block of `strip`, ends on its open tab and returns the block.
async function reach(strip: Element) {
  for (let n = 0; n < 100; n++) {
    const block = focused()
    await press('Enter')
    if (strip.contains(focused())) return block
    if (focused() !== block && block.contains(focused())) await press('Escape', 'Escape')
    const from = focused()
    await press('ArrowUp')
    if (focused() === from) break
  }
  throw new Error('no arrows to the tabs: ' + strip.outerHTML.slice(0, 160))
}

const TARGETS = 'a[href], button:not(:disabled), summary, [data-list-row]'
const missed = (main: HTMLElement, seen: Set<Element>) =>
  [...main.querySelectorAll(TARGETS)]
    .filter(el => !el.closest('[data-page-bar]') && !seen.has(el))
    .map(el => el.outerHTML.slice(0, 160))

// Instructions, Settings, Config and the lists of the activity view are Patrol's desk in Bridge, the repo list columns.
const NOT_SUB = [
  'ui-kit',
  'instructions',
  'settings',
  'config',
  'deliveries',
  'subscriptions',
  'events',
  'calls',
  'list',
]
const ROUTES = [
  ...Object.keys(PAGE_META)
    .filter(id => !NOT_SUB.includes(id))
    .map(id => pageRoute(id).join('/')),
  'patrol/record/db_query/1',
]

describe('the Mac spot on every hero', () => {
  beforeEach(() => void (rows.lowPower = true))
  afterEach(() => void (rows.lowPower = false))

  it.each([
    'patrol',
    'issues',
    'tasks',
    'reviews',
    'task/K-1',
    'issues/issue/5',
    'reviews/7',
    'patrol/critters/steward',
  ])('stands on #/%s', async route => {
    history.replaceState(null, '', '/?in=cmux&bridge#/' + route)
    render(<App />)
    const line = await screen.findByText('Low Power: slower', undefined, { timeout: 60000 })
    expect(line.closest('[data-hero]')).toBeTruthy()
  })
})

describe('a sub-page', () => {
  it.each(ROUTES)('gives the arrows every link, row and button of #/%s', async route => {
    const main = await open(route)
    await toTop()
    const seen = await walk()
    // A page that broke on the fixture has nothing of its own to reach.
    expect(main.textContent).not.toContain('The page broke')
    expect(missed(main, seen)).toEqual([])
    // Every other tab of each strip, picked by → and opened by Enter.
    for (const strip of main.querySelectorAll('[role="tablist"]')) {
      for (let n = 1; n < strip.querySelectorAll('button').length; n++) {
        const block = await reach(strip)
        const from = focused()
        await press('ArrowRight')
        expect(focused()).not.toBe(from)
        expect(strip.contains(focused())).toBe(true)
        await press('Enter', 'Enter')
        await press('Escape', 'Escape')
        for (let up = 0; up < 5 && focused() !== block && block.contains(focused()); up++) {
          await press('Escape', 'Escape')
        }
        expect(focused()).toBe(block)
        // What the first walk met above the strip does not change with the tab.
        const above = [...seen].filter(el => strip.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_PRECEDING)
        expect(missed(main, new Set([...above, ...(await walk())]))).toEqual([])
      }
    }
  })
})
