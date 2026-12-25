import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { forgetPicks } from '../lib/desk-picks'
import { devkubeAnchor } from '../lib/devkube'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { FeatureColumns } from './feature-columns'
import { featureTabs } from './patrol/feature'

import type { Page as RunPage, Run } from '../api/jobrun'
import type { CheckRow, FeatureRow } from '../api/web'
import type { Job } from '../lib/types'

const getJobRuns = vi.hoisted(() => vi.fn())
const run = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run,
  getJobRuns,
  getJournal: () => Promise.resolve([]),
  getFeatureSessions: () => Promise.resolve([]),
  getTables: () => Promise.resolve([]),
}))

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
    ['', ['pond', 'Feed'], ['home'], 'job:pond/feed'],
    ['/tab/access', ['pond', 'access'], ['home'], 'tab:access'],
    ['/job/pond%2Ffeed', ['Feed', 'run'], ['home', 'pond'], '130'],
    ['/job/pond%2Ffeed/125', ['Feed', 'run'], ['home', 'pond'], '125'],
    ['/job/pond%2Fidle', ['pond', 'Idle'], ['home'], 'job:pond/idle'],
  ])('opens the depth %s names', async (path, columns, passed, row) => {
    open(BASE + path)
    await waitFor(() => expect(picked()).toContain(row))
    await waitFor(() => expect(names()).toEqual(columns))
    expect(spines()).toEqual(passed)
  })

  it('goes from the feature to a run and back by the keys, naming both at each step', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('job:pond/feed'))
    expect(footer()).toMatch(/^[^→]*⏎ ?Feed.*esc ?home/)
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
    await waitFor(() => expect(focused()).toBe('tab:overview'))
    press('KeyP')
    expect(run).toHaveBeenLastCalledWith('plugins', undefined)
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

  it('holds every tab of the page and what stands above them', async () => {
    open(BASE + '/tab/overview')
    const tabs = featureTabs(pond, board, []).map(t => 'tab:' + t.id)
    await waitFor(() => expect(rowKeys()).toEqual(['job:pond/feed', 'job:pond/idle', 'tab:overview', ...tabs]))
    expect(screen.getByRole('region', { name: 'Cascade' })).toBeTruthy()
  })

  it('refreshes the job on r, turns the feature off on the second x and opens the record on o', async () => {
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
    press('KeyO')
    expect(location.hash).toBe('#/patrol/record/job_run/130')
  })
})
