import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { jobOf } from '../../scene/jobs'
import { fullDate, Until } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { JobLine, JobRefresh, jobTip } from './jobs'

import type { AreaCard, Job } from '../../lib/types'

const shown = vi.hoisted((): { jobs: Job[] } => ({ jobs: [] }))
const runMock = vi.hoisted(() => vi.fn(async () => true))

const jobRunsMock = vi.hoisted(() =>
  vi.fn(async (_job: string, _before: number, _signal?: AbortSignal) => ({ runs: [], total: 0 })),
)

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  getJobRuns: jobRunsMock,
}))
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({ jobs: shown.jobs })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const NOW = 1_700_000_000
const job = (j: Partial<Job> & { name: string }): Job => ({
  label: j.name,
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '5m',
  ...j,
})

const guard: AreaCard = {
  area: {
    agent: 'guard',
    name: 'Gizmo',
    title: 'Security',
    critter: { kind: 'squirrel', name: 'Gizmo' },
    topics: [],
    scope: 'patrol',
    paths: [],
    panels: [],
  },
}

beforeEach(() => {
  shown.jobs = []
  runMock.mockClear()
  jobRunsMock.mockClear()
  localStorage.clear()
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const BUSY = 'Items is running; refresh opens again when the run ends'

describe('JobLine', () => {
  const line = (j: Job, areas: AreaCard[] = []) => render(<JobLine j={j} areas={areas} />)

  const plugins = job({
    name: 'plugins',
    label: 'Plugins',
    net: true,
    feature: 'issues',
    every: '1h',
    ran: NOW - 840,
    state: 'error',
    error: 'marketplace unreachable',
  })
  const security = job({
    name: 'guard/govulncheck',
    label: 'govulncheck',
    owner: 'guard',
    feature: 'security',
    every: '6h',
  })
  const publish = job({
    name: 'publish',
    label: 'Publish',
    feature: 'events',
    every: '',
    state: 'running',
    no_refresh: true,
  })

  it("shows a row's owner, feature, period, last run and state", () => {
    const { container } = line(plugins)
    const text = container.textContent ?? ''
    expect(text).toContain('Plugins')
    expect(text).toContain('patrol · issues live · every 1h')
    expect(text).toContain('14m')
    expect(text).toContain('error')
    expect(text).toContain('marketplace unreachable')
    cleanup()
    const agent = line(security, [guard])
    expect(agent.container.textContent).toContain('Gizmo · security · every 6h')
    expect(agent.container.textContent).toContain('never')
  })

  it('reads a loop as loop', () => {
    const { container } = line(publish)
    const text = container.textContent ?? ''
    expect(text).toContain('patrol · events · loop')
    expect(text).not.toContain('patrol · patrol')
  })

  it('omits a feature equal to its owner and names a different one without a live word', () => {
    const { container } = line(job({ name: 'items', owner: 'team', feature: 'team' }))
    expect(container.textContent).toContain('team · every 5m')
    expect(container.textContent).not.toContain('team · team')
    cleanup()
    const other = line(job({ name: 'disk', feature: 'docker' }))
    expect(other.container.textContent).toContain('patrol · docker · every 5m')
    expect(other.container.textContent).not.toContain('docker live')
  })

  it('hides an error equal to the state word and shows any other', () => {
    const same = line({ ...job({ name: 'b', label: 'Beta', state: 'error' }), error: 'error' })
    expect(same.container.querySelectorAll('.t-fail.tone.leading-snug')).toHaveLength(0)
    cleanup()
    const other = line(plugins)
    expect(other.container.querySelectorAll('.t-fail.tone.leading-snug')).toHaveLength(1)
    expect(other.container.textContent).toContain('marketplace unreachable')
  })

  it('reads an overdue job as overdue and its age from its due epoch, which moves with the page clock', () => {
    vi.useFakeTimers()
    vi.setSystemTime(NOW * 1000)

    const { container } = line(job({ name: 'o', label: 'Late', state: 'overdue', due: NOW - 720 }))
    const reason = () => container.querySelector('.t-fail.tone.leading-snug')?.textContent
    expect(reason()).toBe('overdue 12m')
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(reason()).toBe('overdue 13m')
  })

  it("sets only an agent job's label in mono", () => {
    line(security, [guard])
    expect(screen.getByText('govulncheck').closest('.font-mono')).not.toBeNull()
    cleanup()
    line(plugins)
    expect(screen.getByText('Plugins').closest('.font-mono')).toBeNull()
    cleanup()
    line(publish)
    expect(screen.getByText('Publish').closest('.font-mono')).toBeNull()
  })

  it('gives a scheduled or an agent job a refresh button and a loop none', () => {
    line(plugins)
    expect(screen.getByLabelText('Refresh Plugins')).toBeTruthy()
    cleanup()
    line(security, [guard])
    expect(screen.getByLabelText('Refresh govulncheck')).toBeTruthy()
    cleanup()
    line(publish)
    expect(screen.queryByLabelText(/^Refresh /)).toBeNull()
  })

  it('sends refresh guard/govulncheck from an agent job row', async () => {
    line(security, [guard])
    await act(async () => {
      fireEvent.click(screen.getByLabelText('Refresh govulncheck'))
    })
    expect(runMock).toHaveBeenCalledWith('refresh', { jobs: ['guard/govulncheck'] })
  })

  it('names the paused refresh and gives the busy reason while the job runs', () => {
    line(job({ name: 'items', label: 'Items', state: 'running' }))
    expect(screen.getByLabelText(BUSY).getAttribute('aria-disabled')).toBe('true')
    cleanup()
    line(job({ name: 'rollouts', label: 'Rollouts', net: true, paused: true, state: 'held', feature: 'rollouts' }))
    expect(screen.getByLabelText('Refresh Rollouts once; rollouts not live')).toBeTruthy()
  })

  it('says why a held job waits when it names it', () => {
    const deep = job({
      name: 'steward/deep',
      label: 'deep',
      owner: 'steward',
      paused: true,
      held: 'intake off',
      every: '1d',
    })
    expect(line(deep).container.textContent).toContain('held · intake off')
    expect(jobTip(deep).split('\n')[0]).toBe('deep · every 1d · held · intake off')
  })

  it("folds a failed job's output", () => {
    const failed = { ...security, state: 'error' as const, error: 'exit 3', output: 'GO-2025-0001: vulnerable module' }
    const { container } = line(failed, [guard])
    expect(screen.getAllByText('Output')).toHaveLength(1)
    expect(container.querySelector('details pre')?.textContent).toBe('GO-2025-0001: vulnerable module')
    cleanup()
    line(plugins)
    expect(screen.queryByText('Output')).toBeNull()
  })

  it("folds the job's run history and reads it by the job's name", async () => {
    line(security, [guard])
    expect(jobRunsMock).not.toHaveBeenCalled()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'History' }))
    })
    expect(jobRunsMock).toHaveBeenCalledWith('guard/govulncheck', 0, expect.anything())
  })
})

describe('JobLine strip', () => {
  const recent = [
    { id: 9, status: 'fail', took: 300 },
    { id: 8, status: 'ok', took: 1200 },
    { id: 7, status: 'ok', took: 600 },
  ]
  const line = (j: Job) => render(<JobLine j={j} areas={[]} />)

  it('draws a bar per run, oldest first, each linking its job_run record, and the total', () => {
    line(job({ name: 'sessions', recent }))
    const bars = screen.getAllByRole('link')
    expect(bars.map(b => b.getAttribute('aria-label'))).toEqual([
      'run 7: ok, 600ms',
      'run 8: ok, 1.2s',
      'run 9: fail, 300ms',
    ])
    expect(bars[0]?.getAttribute('href')).toBe(recordHref('job_run', 7))
    expect(screen.getByText('2/3 ok')).toBeTruthy()
  })

  it('lists each run in the Peek', async () => {
    line(job({ name: 'sessions', recent }))
    fireEvent.focusIn(screen.getByText('2/3 ok'))
    const tip = await screen.findByRole('tooltip')
    expect(tip.textContent).toContain('run 9')
    expect(tip.textContent).toContain('fail')
    expect(tip.textContent).toContain('1.2s')
  })

  it('draws nothing for a job with no runs and keeps History', () => {
    line(job({ name: 'sessions' }))
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByText(/ ok$/)).toBeNull()
    expect(screen.getByRole('button', { name: 'History' })).toBeTruthy()
  })
})

describe('JobRefresh', () => {
  const reviews = job({ name: 'reviews', label: 'Reviews', every: '15m', ran: NOW - 300, due: NOW + 600 })
  const tap = async (btn: HTMLElement) => {
    await act(async () => {
      fireEvent.click(btn)
    })
  }

  it('names the job, its interval and the last and next run, and sends refresh reviews on a tap', async () => {
    shown.jobs = [reviews]
    render(<JobRefresh name="reviews" />)
    const btn = screen.getByRole('button')
    const title = btn.getAttribute('title') ?? ''
    expect(title).toContain('Reviews · every 15m')
    expect(title).toContain(`last ${fullDate(NOW - 300)}`)
    expect(title).toContain(`next ${fullDate(NOW + 600)}`)
    await tap(btn)
    expect(runMock).toHaveBeenCalledWith('refresh', { jobs: ['reviews'] })
  })

  it('spins, is disabled, sends nothing and says why while the job runs', async () => {
    shown.jobs = [{ ...reviews, state: 'running' }]
    const { container } = render(<JobRefresh name="reviews" />)
    const btn = screen.getByRole('button')
    expect(container.querySelector('svg.animate-spin')).not.toBeNull()
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    expect(btn.getAttribute('title')).toBe(BUSY.replace('Items', 'Reviews'))
    await tap(btn)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('renders nothing when the board has no such job', () => {
    shown.jobs = [job({ name: 'items' })]
    const { container } = render(<JobRefresh name="reviews" />)
    expect(container.innerHTML).toBe('')
  })
})

describe('jobTip', () => {
  const items = job({ name: 'items', label: 'Items', does: ['advances item steps', 'takes new items'], ran: NOW - 120 })

  it('ends without a refresh line, a state word, a date or a click hint when there is none to give', () => {
    const tip = jobTip(items)
    expect(tip).toBe(`Items · every 5m · 2m\n\nlast ${fullDate(NOW - 120)}\n\nadvances item steps\ntakes new items`)
    expect(tip).not.toMatch(/\bok\b|click to/)
  })

  it('shows the last and next run in full', () => {
    expect(jobTip(items)).toContain(`last ${fullDate(NOW - 120)}`)
  })

  it('has no third head part for a job that never ran, and running in place of the age', () => {
    expect(jobTip({ ...items, ran: undefined })).toBe('Items · every 5m\n\nadvances item steps\ntakes new items')
    expect(jobTip({ ...items, state: 'running' }).split('\n')[0]).toBe('Items · every 5m · running')
  })

  it('names the feature of a network job in the head, live or not, and of no other job', () => {
    const net = { net: true, every: '15m' }
    const plugins = job({ name: 'plugins', label: 'Plugins', ...net, every: '1h', feature: 'issues', ran: NOW - 120 })
    const reviews = job({ name: 'reviews', label: 'Reviews', ...net, feature: 'reviews', paused: true })
    expect(jobTip(plugins).split('\n')[0]).toBe('Plugins · issues live · every 1h · 2m')
    expect(jobTip(reviews).split('\n')[0]).toBe('Reviews · reviews not live · every 15m · held')
    expect(jobTip({ ...items, feature: 'team' }).split('\n')[0]).toBe('Items · every 5m · 2m')
  })
})

describe('jobOf', () => {
  it('reads service · label for a job that calls a service, the label alone otherwise', () => {
    expect(jobOf(job({ name: 'mrs', label: 'MRs', service: 'GitLab' }), 'ok').label).toBe('GitLab · MRs')
    expect(jobOf(job({ name: 'deployed', label: 'Deployed', service: 'Kubernetes' }), 'ok').label).toBe(
      'Kubernetes · Deployed',
    )
    expect(jobOf(job({ name: 'items', label: 'Items' }), 'ok').label).toBe('Items')
  })
})

describe('Until', () => {
  const text = (epoch: number) => render(<Until epoch={epoch} />).container.textContent

  it('reads minutes, hours and days ahead', () => {
    expect(text(NOW + 5 * 60 + 30)).toBe('5m')
    expect(text(NOW + 3 * 3600 + 60)).toBe('3h')
    expect(text(NOW + 2 * 86400 + 3600)).toBe('2d')
  })

  it('reads a past time as now and holds the full date in the title', () => {
    const { container } = render(<Until epoch={NOW - 600} />)
    expect(container.textContent).toBe('now')
    expect(container.querySelector('time')?.getAttribute('title')).toBe(fullDate(NOW - 600))
  })
})
