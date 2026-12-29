import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { forgetPicks } from '../lib/desk-picks'
import { devkubeAnchor } from '../lib/devkube'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { dropLocks } from '../ui/held'
import { recordHref } from '../ui/record-link'
import { FeatureColumns, FeaturePreview } from './feature-columns'
import { kitKey } from './kit/setting-fixtures'
import { featureTabs } from './patrol/feature'

import type { Page as RunPage, Run } from '../api/jobrun'
import type { CheckRow, ConfigView, FeatureRow, InstructionRow, RepoFact } from '../api/web'
import type { Job, MRRow } from '../lib/types'

const getJobRuns = vi.hoisted(() => vi.fn())
const getJournal = vi.hoisted(() => vi.fn())
const getFeatureSessions = vi.hoisted(() => vi.fn())
const run = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run,
  getJobRuns,
  getConfig: () => Promise.resolve(CONFIG),
  getJournal,
  getFeatureSessions,
  getTables: () => Promise.resolve([]),
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const CONFIG: ConfigView = {
  file: '',
  hash: 'h1',
  routes: [],
  sections: [
    {
      name: 'pond',
      rows: [kitKey('depth', '3', { edit: 'int', live: true, set: true, builtin: '2' }), kitKey('needs', '[]')],
    },
  ],
}
const config = { view: CONFIG, err: '', reload: () => Promise.resolve(CONFIG) }

const NOW = Math.floor(Date.now() / 1000)
const PAGE = 20
const FIRST = 101
const NEWEST = 130

const runOf = (id: number): Run => ({
  id,
  job: 'pond/feed',
  owner: 'patrol',
  started: NOW - 1000 + id,
  ended: NOW - 990 + id,
  exit: 0,
  ...(id === NEWEST && { error: 'timed out' }),
})

// The runs FIRST to NEWEST as patrol pages them.
function pageOf(before: number): RunPage {
  const all = Array.from({ length: NEWEST - FIRST + 1 }, (_, n) => runOf(NEWEST - n))
  return { runs: all.filter(r => !before || r.id < before).slice(0, PAGE), total: all.length }
}

const job = (name: string, over: Partial<Job> = {}): Job => ({
  name,
  label: name,
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '5m',
  ran: NOW,
  ...over,
})

const pond: FeatureRow = {
  name: 'pond',
  live: true,
  ready: true,
  switch: true,
  needs: ['net'],
  jobs: ['pond/feed', 'pond/idle'],
  live_checks: ['water'],
  grants: [{ verb: 'pond feed', to: ['patrol'] }],
  seats: [{ agent: 'keeper' }],
  pages: ['tables'],
}
const store: FeatureRow = { name: 'store', live: true, ready: true, pages: ['tables', 'disk'] }
const net: FeatureRow = { name: 'net', live: true, ready: true }
const reeds: FeatureRow = { name: 'reeds', live: true, ready: true, needs: ['pond'] }
const water: CheckRow = { name: 'water', type: 'tcp', state: 'up' }
const board = testBoard({
  features: [pond, store, net, reeds],
  checks: [water],
  jobs: [job('pond/feed', { label: 'Feed' }), job('pond/idle', { label: 'Idle' })],
})

function Page({ b = board }) {
  return (
    <PanelContext.Provider value={false}>
      <BoardFixture.Provider value={b}>
        <FeatureColumns route={useRoute().slice(2)} />
      </BoardFixture.Provider>
    </PanelContext.Provider>
  )
}

const BASE = '#/patrol/feature/pond'
const FEED = BASE + '/job/pond%2Ffeed'
const open = (path: string) => {
  history.replaceState(null, '', '/' + path)
  return render(<Page />)
}

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  run.mockClear()
  getJournal.mockReset().mockResolvedValue([])
  getFeatureSessions.mockReset().mockResolvedValue([])
  getJobRuns.mockReset()
  getJobRuns.mockImplementation(async (name: string, before: number) =>
    name === 'pond/feed' ? pageOf(before) : { runs: [], total: 0 },
  )
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const names = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column'))
const spines = () => [...document.querySelectorAll('[data-spine]')].map(x => x.getAttribute('data-spine'))
const picked = () =>
  [...document.querySelectorAll('[data-column-row][aria-current]')].map(x => x.getAttribute('data-column-row'))
const focused = () => document.activeElement?.getAttribute('data-column-row')
const rowKeys = () =>
  [...document.querySelectorAll('[data-page-block="list"] [data-column-row]')].map(x =>
    x.getAttribute('data-column-row'),
  )
function press(code: string) {
  const el = document.activeElement ?? document.body
  // The browser clicks a link on an Enter the page leaves to it.
  if (fireEvent.keyDown(el, { code, key: code }) && code === 'Enter') fireEvent.click(el)
}
const footer = () => screen.getByRole('contentinfo').textContent ?? ''

describe('FeatureColumns', () => {
  it.each([
    ['', ['pond', 'Feed'], ['Engine'], 'job:pond/feed'],
    ['/tab/access', ['pond', 'access'], ['Engine'], 'tab:access'],
    ['/job/pond%2Ffeed', ['Feed', 'run'], ['Engine', 'pond'], '130'],
    ['/job/pond%2Ffeed/125', ['Feed', 'run'], ['Engine', 'pond'], '125'],
    ['/job/pond%2Fidle', ['pond', 'Idle'], ['Engine'], 'job:pond/idle'],
  ])('opens the depth %s names', async (path, columns, passed, row) => {
    open(BASE + path)
    await waitFor(() => expect(picked()).toContain(row))
    await waitFor(() => expect(names()).toEqual(columns))
    expect(spines()).toEqual(passed)
  })

  it('goes from the feature to a run and back by the keys, naming both at each step', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('job:pond/feed'))
    expect(footer()).toMatch(/^[^→]*⏎ ?Feed.*esc ?Engine/)
    press('Enter')
    expect(location.hash).toBe(FEED)
    await waitFor(() => expect(focused()).toBe('130'))
    expect(footer()).toMatch(/⏎ ?run 130.*esc ?pond/)
    press('ArrowDown')
    press('Enter')
    expect(location.hash).toBe(FEED + '/129')
    await waitFor(() => expect(footer()).toMatch(/esc ?Feed/))
    press('ArrowRight')
    expect(location.hash).toBe(FEED + '/129')
    press('Escape')
    expect(location.hash).toBe(FEED)
    await waitFor(() => expect(focused()).toBe('129'))
    press('Escape')
    expect(location.hash).toBe(BASE)
    await waitFor(() => expect(focused()).toBe('job:pond/feed'))
  })

  it('opens the row of a run after a reload, one past the first page once', async () => {
    open(FEED)
    await waitFor(() => expect(focused()).toBe('130'))
    press('ArrowDown')
    cleanup()
    forgetPicks()
    render(<Page />)
    await waitFor(() => expect(focused()).toBe('129'))
    cleanup()
    open(FEED + '/103')
    expect(await screen.findByRole('link', { name: 'job_run 103' })).toBeTruthy()
    expect(getJobRuns).toHaveBeenLastCalledWith('pond/feed', 104, expect.anything())
    expect(rowKeys().filter(k => k === '103')).toHaveLength(1)
    expect(picked()).toEqual(['103'])
    cleanup()
    open(FEED)
    await waitFor(() => expect(picked()).toEqual(['103']))
  })

  it('keeps the selected job and run when the list re-sorts', async () => {
    const view = open(BASE)
    await waitFor(() => expect(focused()).toBe('job:pond/feed'))
    const failing = testBoard({
      ...board,
      jobs: [job('pond/feed', { label: 'Feed' }), job('pond/idle', { label: 'Idle', state: 'error' })],
    })
    view.rerender(<Page b={failing} />)
    expect(rowKeys().slice(0, 2)).toEqual(['job:pond/idle', 'job:pond/feed'])
    expect(picked()).toContain('job:pond/feed')
    press('Enter')
    expect(location.hash).toBe(FEED)
    await waitFor(() => expect(focused()).toBe('130'))
    getJobRuns.mockResolvedValue({ runs: [runOf(NEWEST + 1), ...pageOf(0).runs], total: 31 })
    view.rerender(<Page b={testBoard({ ...failing, jobs: [job('pond/feed', { label: 'Feed', ran: NOW + 60 })] })} />)
    await waitFor(() => expect(rowKeys()[0]).toBe('131'))
    expect(picked()).toContain('130')
  })

  it('disarms Turn off on Esc and stays', async () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
    open(FEED)
    await waitFor(() => expect(focused()).toBe('130'))
    press('KeyX')
    expect(await screen.findByRole('button', { name: /^Confirm: Turn off pond/ })).toBeTruthy()
    act(() => press('Escape'))
    expect(screen.queryByRole('button', { name: /^Confirm:/ })).toBeNull()
    expect(location.hash).toBe(FEED)
    press('Escape')
    expect(location.hash).toBe(BASE)
  })

  it('updates the marketplaces on p', async () => {
    const stale = testBoard({
      features: [{ name: 'plugins', live: true, ready: true }],
      plugins: [{ plugin: 'a', marketplace: 'm', profile: 'p', version: '1', latest: '2' }],
    })
    history.replaceState(null, '', '/#/patrol/feature/plugins')
    render(<Page b={stale} />)
    await waitFor(() => expect(focused()).toBe('tab:plugins'))
    press('KeyP')
    expect(run).toHaveBeenLastCalledWith('plugins', undefined)
  })

  it('presses only the focused row on s and w, and names the query s arms', async () => {
    Reflect.set(globalThis, 'innerWidth', 1280)
    const query = { at: NOW, target: 'orders', who: 'planner', wait: 0, run: 0, rows: 0 }
    const queried = testBoard({
      features: [{ name: 'db', live: true, ready: true }],
      db_queries: {
        targets: [],
        open: [
          { id: 4, target: 'stage/orders', who: 'user', until: NOW + 1650 },
          { id: 3, target: 'orders', who: 'user', until: NOW + 270 },
        ],
        running: [{ ...query, id: 22, status: 'running' }],
        last: [{ ...query, id: 21, status: 'ok' }],
      },
    })
    history.replaceState(null, '', '/#/patrol/feature/db')
    render(<Page b={queried} />)
    await waitFor(() => expect(focused()).toBe('tab:overview'))
    const row = (id: number) => {
      const link = document.querySelector<HTMLElement>(`[data-act-row] a[href="${recordHref('db_query', id)}"]`)
      expect(link).toBeTruthy()
      act(() => link?.focus())
    }
    press('Enter')
    await waitFor(() => expect(footer()).toMatch(/s ?stop/))
    run.mockClear()
    expect(document.activeElement?.closest('[data-act-row]')).toBeNull()
    press('KeyW')
    await waitFor(() => expect(footer()).toMatch(/Select a row of Kept open first/))
    expect(run).not.toHaveBeenCalled()
    row(21)
    press('KeyS')
    await waitFor(() => expect(footer()).toMatch(/This query is not running/))
    expect(screen.queryByRole('button', { name: /^Confirm:/ })).toBeNull()
    row(22)
    press('Space')
    const items = (await screen.findAllByRole('menuitem')).map(x => x.textContent)
    expect(items).toContainEqual(expect.stringMatching(/^sStop/))
    press('Escape')
    row(22)
    press('KeyS')
    await waitFor(() => expect(footer()).toMatch(/Stop query 22: s again/))
    run.mockClear()
    row(21)
    press('KeyW')
    await waitFor(() => expect(footer()).toMatch(/This row is not kept open/))
    expect(run).not.toHaveBeenCalled()
    act(() => screen.getAllByRole('button', { name: /^Close/ })[1].focus())
    press('KeyW')
    expect(run).toHaveBeenLastCalledWith('db-close', { id: 3 })
  })

  it('reaches every link and button of a store tab column', async () => {
    let reached = 0
    for (const t of featureTabs(store, board, [])) {
      open(`#/patrol/feature/store/tab/${t.id}`)
      const pane = () => document.querySelector<HTMLElement>('[data-desk-detail]')
      await waitFor(() => expect(pane()?.contains(document.activeElement)).toBe(true))
      await act(async () => {})
      const seen = new Set<Element | null>()
      for (let n = 0; n < 100; n++) {
        const from = document.activeElement
        press('ArrowDown')
        if (document.activeElement === from) break
        seen.add(document.activeElement)
      }
      const targets = [...(pane()?.querySelectorAll('a[href], button:not(:disabled), summary') ?? [])]
      expect(targets.filter(el => !seen.has(el)).map(el => el.outerHTML)).toEqual([])
      reached += targets.length
      cleanup()
    }
    expect(reached).toBeGreaterThan(0)
  })

  it.each([
    ['#/patrol/feature/nowhere', 'No such feature.'],
    [BASE + '/job/gone', 'No such job.'],
    [FEED + '/9', 'No such run.'],
    [BASE + '/tab/gone', 'Nothing here now.'],
  ])('says so of what %s misses', async (path, text) => {
    open(path)
    expect(await screen.findByText(text)).toBeTruthy()
  })

  const retry = async () => {
    expect((await screen.findByRole('alert')).textContent).toContain('503 down')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  }

  const reading = () => screen.getByRole('button', { name: 'Retry' }).getAttribute('aria-busy')

  const held = <T,>() => {
    let answer = (_: T) => {}
    const read = new Promise<T>(resolve => (answer = resolve))
    return { read, answer: (v: T) => act(async () => answer(v)) }
  }

  it('offers Retry after a failed read of the job runs', async () => {
    const again = held<RunPage>()
    getJobRuns.mockRejectedValueOnce(new Error('503 down')).mockReturnValueOnce(again.read)
    open(FEED)
    await retry()
    expect(reading()).toBe('true')
    expect(screen.queryByRole('alert')).toBeNull()
    await again.answer(pageOf(0))
    await waitFor(() => expect(rowKeys()).toContain('130'))
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('reaches Retry with ↓ from Refresh after a failed read of the job runs', async () => {
    getJobRuns.mockRejectedValue(new Error('503 down'))
    open(FEED)
    await screen.findByRole('alert')
    const refresh = screen.getByRole('button', { name: /Refresh/ })
    const again = screen.getByRole('button', { name: 'Retry' })
    refresh.getBoundingClientRect = () => new DOMRect(0, 0, 80, 20)
    again.getBoundingClientRect = () => new DOMRect(600, 100, 60, 20)
    act(() => refresh.focus())
    press('ArrowDown')
    expect(document.activeElement).toBe(again)
  })

  it('offers Retry after a failed read of one run', async () => {
    getJobRuns.mockImplementation(async (_: string, before: number) => {
      if (before === 104 && getJobRuns.mock.calls.filter(c => c[1] === 104).length === 1) throw new Error('503 down')
      return pageOf(before)
    })
    open(FEED + '/103')
    await retry()
    expect(await screen.findByRole('link', { name: 'job_run 103' })).toBeTruthy()
  })

  it.each([
    [
      'history',
      getJournal,
      [{ seq: 1, at: NOW, kind: 'feature.state', text: '', payload: { check: 'drought' } }],
      'drought',
    ],
    ['crew', getFeatureSessions, [{ name: 'keeper-7', at: NOW }], 'keeper-7'],
  ])('offers Retry after a failed read of the %s tab', async (tab, read, rows, shown) => {
    const again = held<typeof rows>()
    read.mockRejectedValueOnce(new Error('503 down')).mockReturnValue(again.read)
    open(BASE + '/tab/' + tab)
    await retry()
    expect(reading()).toBe('true')
    expect(rowKeys()).toContain('tab:' + tab)
    await again.answer(rows)
    expect(await screen.findByText(shown)).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('reads the next runs on Enter in Show more and stands on the first of them', async () => {
    open(FEED)
    await waitFor(() => expect(focused()).toBe('130'))
    for (let n = 0; n < PAGE; n++) press('ArrowDown')
    expect(focused()).toBe('more')
    press('Enter')
    expect(rowKeys()).toHaveLength(PAGE + 1)
    press('Enter')
    await waitFor(() => expect(focused()).toBe('110'))
    expect(rowKeys()).toEqual(Array.from({ length: 30 }, (_, n) => String(NEWEST - n)))
    expect(location.hash).toBe(FEED)
  })

  it.each([
    [BASE, 'job-pond-feed', FEED],
    [BASE, 'job-gone', BASE],
    [BASE, 'check-water', BASE + '/tab/checks#check-water'],
    [BASE, 'seat-keeper', BASE + '/tab/access#seat-keeper'],
    ['#/patrol/feature/store', 'page-disk', '#/patrol/feature/store/tab/page-disk#page-disk'],
    [BASE, 'page-disk', BASE],
    [BASE, devkubeAnchor('pond'), `${BASE}/tab/overview#${devkubeAnchor('pond')}`],
  ])('leads the anchor %s#%s to its column', async (page, anchor, to) => {
    open(`${page}#${anchor}`)
    await waitFor(() => expect(location.hash).toBe(to))
  })

  it('has no Overview for a feature with nothing above its tabs', async () => {
    const bare = testBoard({ features: [{ name: 'net', live: true, ready: true }] })
    history.replaceState(null, '', '/#/patrol/feature/net/tab/overview')
    render(<Page b={bare} />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/feature/net'))
    expect(rowKeys()).not.toContain('tab:overview')
    expect(names()).toEqual(['net', featureTabs(net, bare, [])[0].id])
  })

  it('holds every tab of the page and what stands above them', async () => {
    open(BASE + '/tab/overview')
    const tabs = featureTabs(pond, board, [], { config }).map(t => 'tab:' + t.id)
    await waitFor(() => expect(rowKeys()).toEqual(['job:pond/feed', 'job:pond/idle', 'tab:overview', ...tabs]))
    expect(screen.getByRole('region', { name: 'Cascade' })).toBeTruthy()
  })

  it('widens a run by o and marks the desk’s path row', async () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
    open(FEED + '/130')
    await screen.findByRole('link', { name: 'job_run 130' })
    expect(sessionStorage.getItem('path-row:desk:patrol:')).toBe('feature:pond')
    press('KeyO')
    await waitFor(() => expect(names()).toEqual(['run']))
    expect(location.hash).toBe(FEED + '/130')
    expect(footer()).toMatch(/o ?fold back/)
    press('KeyO')
    await waitFor(() => expect(names().length).toBeGreaterThan(1))
  })

  it('opens a devkube anchor in the kind Overview', async () => {
    const devkubes = testBoard({ features: [{ name: 'kind', live: true, ready: true }] })
    Reflect.set(devkubes, 'devkubes', [{ context: 'kind', namespace: 'ns-1', holder: '', since: NOW, queue: [] }])
    Reflect.set(devkubes, 'power', { units: [{ name: 'kind', on: true, state: 'up' }] })
    history.replaceState(null, '', `/#/patrol/feature/kind#${devkubeAnchor('ns-1')}`)
    render(<Page b={devkubes} />)
    await waitFor(() => expect(document.getElementById(devkubeAnchor('ns-1'))?.dataset.flash).toBe(''))
    expect(location.hash).toBe('#/patrol/feature/kind/tab/overview')
  })

  it('previews the first column', async () => {
    render(
      <BoardFixture.Provider value={board}>
        <FeaturePreview name="pond" wide={false} />
      </BoardFixture.Provider>,
    )
    const tabs = featureTabs(pond, board, [], { config }).map(t => `${BASE}/tab/${t.id}`)
    const jobs = [FEED, BASE + '/job/pond%2Fidle', BASE + '/tab/overview']
    await waitFor(() => {
      const links = screen.getAllByRole('link').map(a => a.getAttribute('href'))
      expect(links.filter(h => h?.startsWith(BASE + '/'))).toEqual([...jobs, ...tabs])
    })
    expect(document.querySelector('[data-press="x"] button')).toBeTruthy()
    expect(document.querySelector('a kbd')).toBeNull()
  })

  it('refreshes the job on r and turns the feature off on the second x', async () => {
    // Wide enough for the feature to stay whole beside its job.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
    open(FEED + '/130')
    await screen.findByRole('link', { name: 'job_run 130' })
    press('KeyR')
    expect(run).toHaveBeenLastCalledWith('refresh', { jobs: ['pond/feed'] })
    press('KeyX')
    expect(run).toHaveBeenCalledTimes(1)
    expect(await screen.findByRole('button', { name: 'Confirm: Turn off pond and hold reeds' })).toBeTruthy()
    press('KeyX')
    expect(run).toHaveBeenLastCalledWith('feature', { state: 'off', name: 'pond' })
  })

  it('edits a live key in the Settings tab, where x is its default and never the feature’s switch', async () => {
    onTestFinished(stubLayout())
    open(BASE + '/tab/settings')
    const on = () => document.activeElement?.getAttribute('data-act-name')
    await waitFor(() => expect(on()).toBe('depth'))
    await waitFor(() => expect(footer()).toMatch(/⏎\s*change.*e\s*edit.*x\s*default/))
    expect(footer()).not.toContain('turn off')
    const off = screen.getByRole('button', { name: 'Turn off' })
    expect(off.querySelector('kbd')).toBeNull()
    expect(document.querySelector('[data-press="x"]')).toBeNull()
    press('ArrowDown')
    expect(on()).toBe('needs')
    press('KeyX')
    press('KeyX')
    expect(run).not.toHaveBeenCalled()
    press('ArrowUp')
    expect(on()).toBe('depth')
    press('KeyE')
    const field = await screen.findByLabelText('New value of pond.depth')
    fireEvent.change(field, { target: { value: '6' } })
    await act(async () => void fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' }))
    expect(run.mock.calls).toEqual([['config-set', { key: 'pond.depth', sha256: 'h1', value: '6' }]])
    act(() => dropLocks('config:'))
    fireEvent.keyDown(field, { key: 'Escape', code: 'Escape' })
    await waitFor(() => expect(on()).toBe('depth'))
    press('KeyX')
    await waitFor(() => expect(document.querySelector('[data-config-default] [data-armed]')).not.toBeNull())
    await act(async () => press('KeyX'))
    expect(run.mock.calls.slice(1)).toEqual([['config-set', { key: 'pond.depth', sha256: 'h1' }]])
    act(() => dropLocks('config:'))
  })
})

describe('the repositories columns', () => {
  const fact = (repo: string, over: Partial<RepoFact> = {}): RepoFact => ({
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
    worktrees: [],
    depends: [],
    at: 0,
    ...over,
  })
  const tree = { path: '/w/1', branch: 'topic', owner: 'issue', ref: '7', task: '', devkube: '' }
  const mr: MRRow = {
    name: '!7',
    url: 'https://gl/x/-/merge_requests/7',
    title: 't',
    badge: 'ready',
    tone: 'done',
    sha: '',
    approvals: 0,
    threads: 0,
    behind: 0,
    draft: false,
    can: {},
    repo: 'g/app',
  }
  const rule: InstructionRow = {
    id: 3,
    text: 'Do it',
    target: 'repo',
    source: 'user',
    state: 'on',
    marks: [{ repo: 'g/app' }],
  }
  const repos = testBoard({
    features: [{ name: 'repositories', live: true, ready: true }],
    repo_facts: [
      fact('g/app', { depends: ['g/lib'], worktrees: [tree] }),
      fact('g/lib', { tags: ['payments'] }),
      fact('g/sub/deep', { dirty: true }),
      fact('g/broken', { error: 'fatal: nope', kind: 'tool' }),
    ],
    mrs: [mr],
    instructions: [rule],
  })
  const ROOT = '#/patrol/feature/repositories'
  const LIST = ROOT + '/list'
  const show = (path: string) => {
    history.replaceState(null, '', '/' + path)
    render(<Page b={repos} />)
  }
  const search = () => screen.getByRole('textbox', { name: 'Search repo or tag' })
  const link = (href: string) => document.querySelector(`[data-column="repo"] a[href="${href}"]`)

  it('opens a card address and goes back by Esc', async () => {
    // The store adds its own `patrol:` to the key.
    localStorage.setItem('patrol:patrol:repos:kind', JSON.stringify('tool'))
    show(LIST + '/g/sub/deep')
    await waitFor(() => expect(picked()).toContain('g/sub/deep'))
    expect(names()).toEqual(['repos', 'repo'])
    expect(rowKeys()).toEqual(['g/sub/deep', 'g/broken'])
    press('Escape')
    expect(location.hash).toBe(LIST)
    await waitFor(() => expect(focused()).toBe('g/sub/deep'))
    expect(rowKeys()).toEqual(['g/sub/deep', 'g/broken'])
    press('Escape')
    expect(location.hash).toBe(ROOT)
    await waitFor(() => expect(focused()).toBe('page:list'))
  })

  it('searches and filters the repo list by keys', async () => {
    show(LIST)
    await waitFor(() => expect(focused()).toBe('g/app'))
    press('Slash')
    fireEvent.change(search(), { target: { value: 'paym' } })
    press('ArrowDown')
    press('Enter')
    expect(rowKeys()).toEqual(['g/lib'])
    press('Enter')
    expect(location.hash).toBe(LIST + '/g/lib')
    await waitFor(() => expect(names()).toContain('repo'))
    press('Slash')
    await waitFor(() => expect(document.activeElement).toBe(search()))
    fireEvent.change(search(), { target: { value: '' } })
    press('Escape')
    for (const [key, item] of [
      ['KeyS', /^dirty /],
      ['KeyG', /^tool /],
    ] as const) {
      await waitFor(() => expect(focused()).toBeTruthy())
      press(key)
      fireEvent.click(await screen.findByRole('menuitem', { name: item }))
    }
    // The two picks leave no repo.
    expect(await screen.findByText('No repo matches.')).toBeTruthy()
    expect(names()).toEqual(['repos', 'repo'])
    press('Slash')
    expect(document.activeElement).toBe(search())
  })

  it('reaches all of a repo card by keys', async () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
    onTestFinished(stubLayout())
    show(LIST + '/g/app')
    const sync = await screen.findByRole('button', { name: 'Sync' })
    await waitFor(() => expect(document.activeElement).toBe(sync))
    await waitFor(() => expect(footer()).toMatch(/⏎ ?Sync/))
    press('KeyR')
    expect(run).toHaveBeenLastCalledWith('repo-sync', { path: '/r/g/app' })
    const seen = new Set<Element | null>()
    for (let n = 0; n < 8; n++) {
      press('ArrowDown')
      seen.add(document.activeElement)
    }
    const instructions = document.querySelector('[data-column="repo"] a[href*="#instruction-3"]')
    for (const el of [link(LIST + '/g/lib'), link('#/issues/issue/7'), link('https://gl/x/-/merge_requests/7')])
      expect(seen).toContain(el)
    expect(seen).toContain(instructions)
    press('KeyO')
    await waitFor(() => expect(names()).toEqual(['repo']))
    press('KeyO')
    await waitFor(() => expect(names()).toContain('repos'))
    cleanup()
    run.mockClear()
    show(LIST + '/g/broken')
    const copy = await screen.findByRole('button', { name: 'Copy' })
    press('KeyR')
    expect(run).not.toHaveBeenCalled()
    for (let n = 0; n < 4 && document.activeElement !== copy; n++) press('ArrowDown')
    expect(document.activeElement).toBe(copy)
  })
})
