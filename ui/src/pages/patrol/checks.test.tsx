import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { CheckLine, checkCount, featureTone, featureWord } from './checks'

import type { CheckRow, CheckRunPage, FeatureRow } from '../../api/web'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard()
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const NOW = 1_700_000_000
const check = (c: Partial<CheckRow> & { name: string }): CheckRow => ({ type: 'tcp', state: 'up', ...c })

beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const sample = [
  check({ name: 'internet', target: 'api.example:443', since: NOW - 7200, every: 60, features: ['issues', 'tasks'] }),
  check({
    name: 'work-net',
    target: 'git.example:443',
    state: 'down',
    since: NOW - 3600,
    every: 90,
    features: ['reviews', 'tasks'],
    output: 'connection refused',
  }),
  check({ name: 'docker', type: 'cmd', target: 'docker info', state: 'down', since: NOW - 600, every: 300 }),
  check({
    name: 'claude',
    type: 'cmd',
    target: 'claude --version',
    state: 'unknown',
    every: 600,
    features: ['issues'],
  }),
  check({ name: 'failing', type: 'jobs', state: 'up', features: ['tasks'] }),
]

describe('Checks', () => {
  it('shows each check with its target, state and since when', () => {
    const { container } = render(
      <>
        {sample.map(c => (
          <CheckLine key={c.name} c={c} />
        ))}
      </>,
    )
    const text = container.textContent ?? ''
    expect(text).toContain('api.example:443')
    expect(text).toContain('up · 2h')
    expect(text).toContain('down · 1h')
    expect(text).toContain('down · 10m')
    expect(text).toContain('unknown')
    expect(text).toContain('connection refused')
    expect(text).not.toContain('override')
  })

  it('runs only a check patrol runs, with Run now in place of Mark down and Clear', () => {
    render(
      <>
        {sample.map(c => (
          <CheckLine key={c.name} c={c} />
        ))}
      </>,
    )
    expect(screen.getAllByText('Run now')).toHaveLength(4)
    expect(screen.queryByText('Mark down')).toBeNull()
    expect(screen.queryByText('Clear')).toBeNull()
  })

  it('labels Run now by default and keeps only its icon button with iconRun', () => {
    const { container, rerender } = render(<CheckLine c={sample[1]} />)
    expect(screen.getByText('Run now')).toBeTruthy()
    expect(container.textContent).toContain('needed by reviews, tasks')
    rerender(<CheckLine c={sample[1]} iconRun />)
    expect(screen.queryByText('Run now')).toBeNull()
    expect(screen.getByRole('button', { name: 'Run now' })).toBeTruthy()
    expect(container.textContent).not.toContain('needed by')
    expect(container.textContent).toContain('every 1m')
  })

  it("shows an up check's last attempt and output", () => {
    const { container } = render(
      <CheckLine
        c={check({ name: 'claude', type: 'cmd', every: 600, at: NOW - 300, output: '2.1.0 (Claude Code)' })}
        iconRun
      />,
    )
    const text = container.textContent ?? ''
    expect(text).toContain('every 10m')
    expect(text).toContain('tried 5m')
    expect(text).not.toContain('ago')
    expect(screen.getByText('2.1.0 (Claude Code)').className).not.toContain('t-fail')
  })

  it('opens the History of attempts from the chevron', async () => {
    const load = vi.fn().mockResolvedValue({
      runs: [{ id: 2, at: NOW - 30, state: 'down', ok: false, output: 'refused', changed: true }],
      total: 1,
    } satisfies CheckRunPage)
    render(<CheckLine c={sample[1]} load={load} />)
    const chevron = screen.getByRole('button', { name: 'History of work-net' })
    expect(load).not.toHaveBeenCalled()

    fireEvent.click(chevron)

    expect((await screen.findByRole('listitem')).textContent).toContain('refused')
    expect(chevron.getAttribute('aria-expanded')).toBe('true')
  })

  it('flags a labelled check no feature needs, the others with period and features', () => {
    const { container } = render(<CheckLine c={sample[2]} />)
    expect(container.textContent).toContain('no feature needs it')
    expect(screen.getByText('no feature needs it').className).toContain('t-claude')
    expect(container.textContent).toContain('every 5m')
    cleanup()
    const fed = render(<CheckLine c={sample[1]} />)
    expect(fed.container.textContent).not.toContain('no feature needs it')
    expect(fed.container.textContent).toContain('every 1m')
    expect(fed.container.textContent).toContain('reviews, tasks')
  })

  it('reads an asleep feature as asleep, not unreachable, and its check as resting with its age', () => {
    const asleep: FeatureRow = { name: 'kind', live: false, ready: false, asleep: true, holder: 'kind' }
    const down = check({ name: 'kind', type: 'cmd', state: 'down', every: 60, features: ['kind'], output: 'refused' })
    expect(featureWord(asleep, [])).toBe('asleep')
    expect(featureTone(asleep)).toBe('idle')

    const { container } = render(<CheckLine c={{ ...down, resting: NOW - 1800 }} />)
    const text = container.textContent ?? ''
    expect(text).toContain('resting · 30m')
    expect(text).not.toContain('down')
    expect(text).not.toContain('refused')
    expect(screen.getByText('Run now')).toBeTruthy()
  })

  it("names a down os by the unlocked check's output", () => {
    const os: FeatureRow = { name: 'os', live: false, ready: false, holder: 'unlocked' }
    const word = (output: string, state = 'down', f = os) =>
      featureWord(f, [check({ name: 'unlocked', type: 'cmd', state, output })])
    expect(['locked', 'lid', 'console'].map(o => word(o))).toEqual(['locked', 'lid closed', 'not on console'])
    expect(word('timed out')).toBe('not live')
    expect(word('locked', 'unknown')).toBe('not live')
    expect(word('locked', 'down', { ...os, name: 'jira' })).toBe('not live')
  })

  it('counts a resting check apart from the down ones', () => {
    const resting = check({ name: 'kind', state: 'down', resting: NOW - 60 })
    expect(checkCount([check({ name: 'internet' }), resting])).toBe('1 up · 1 resting')
  })
})
