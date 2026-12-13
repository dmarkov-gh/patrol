import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { Engine, EngineNav, EngineWidget } from './engine'

import type { Job } from '../../sdk'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard()
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const job = (j: Partial<Job> & { name: string }): Job => ({
  label: j.name,
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '5m',
  ...j,
})

const board = testBoard({
  features: [
    { name: 'store', live: true, ready: true },
    { name: 'tasks', live: true, ready: false, holder: 'work-net' },
    { name: 'reviews', live: false, ready: false, holder: 'work-net' },
  ],
  checks: [
    { name: 'internet', type: 'tcp', state: 'up' },
    { name: 'work-net', type: 'tcp', state: 'down', every: 60, features: ['reviews', 'tasks'] },
    { name: 'docker', type: 'cmd', state: 'up', every: 300 },
  ],
  jobs: [
    job({ name: 'items', label: 'Items' }),
    job({ name: 'backup', label: 'Backup', state: 'error', error: 'boom', feature: 'tasks' }),
  ],
  other_jobs: [
    job({ name: 'publish', label: 'Publish', every: '', state: 'running', no_refresh: true }),
    job({ name: 'guard/security', label: 'security', owner: 'guard', state: 'error', no_refresh: true }),
  ],
})

beforeEach(() => localStorage.clear())
afterEach(cleanup)

const lines = (container: HTMLElement) => [...container.querySelectorAll('[data-status] > div')]
const problems = (container: HTMLElement) => lines(container).map(d => d.textContent)
const seeAll = () => screen.getByRole('link', { name: /^See all/ }).getAttribute('href')

describe('Engine', () => {
  it('draws the status block and the picks, no scheme', () => {
    const { container } = render(<Engine b={board} />)
    expect(container.querySelector('[data-node]')).toBeNull()
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Feature cards' })).toBeNull()
    expect(screen.getByRole('textbox', { name: 'Search features' })).toBeTruthy()
    expect(problems(container)).toContain('1 down: work-net')
    expect(seeAll()).toBe('#/patrol/engine')
    expect(container.textContent).not.toContain('Run now')
  })

  it('names what each count counts and links every name, failing counting other_jobs', () => {
    const { container } = render(<Engine b={board} />)
    expect(problems(container)).toEqual(['2 off: tasks, reviews', '1 down: work-net', '2 failing: Backup, security'])
    const hrefs = [...container.querySelectorAll('.t-fail a')].map(a => a.getAttribute('href'))
    expect(hrefs).toEqual([
      '#/patrol/feature/tasks',
      '#/patrol/feature/reviews',
      '#/patrol/feature/reviews#check-work-net',
      '#/patrol/feature/tasks',
      '#/patrol/feature/app',
    ])
  })

  it('draws the asleep line first, above off and down', () => {
    const mixed = testBoard({
      features: [
        { name: 'tasks', live: true, ready: false },
        { name: 'docker', live: false, ready: false, asleep: true },
      ],
      checks: [{ name: 'work-net', type: 'tcp', state: 'down', features: ['tasks'] }],
    })
    const { container } = render(<Engine b={mixed} />)
    expect(problems(container)).toEqual(['1 asleep: docker', '1 off: tasks', '1 down: work-net'])
  })

  it('sends a check or job without a feature to app', () => {
    const lone = testBoard({
      features: [],
      checks: [{ name: 'lonely net', type: 'tcp', state: 'down' }],
      jobs: [job({ name: 'orphan', label: 'Orphan', state: 'error', error: 'x' })],
    })
    const { container } = render(<Engine b={lone} />)
    expect(problems(container)).toEqual(['1 down: lonely net', '1 failing: Orphan'])
    expect([...container.querySelectorAll('.t-fail a')].map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/app#check-lonely-net',
      '#/patrol/feature/app',
    ])
  })

  it('leaves out a part that is zero and draws one all-ready line without a problem', () => {
    const only = render(
      <Engine b={testBoard({ jobs: [job({ name: 'items', label: 'Items', state: 'error', error: 'x' })] })} />,
    )
    expect(problems(only.container)).toEqual(['1 failing: Items'])
    cleanup()
    const calm = render(<Engine b={testBoard({ jobs: [job({ name: 'items' })] })} />)
    expect(problems(calm.container)).toEqual(['All features ready'])
  })

  it('counts features in the header with red not-live/not-ready', () => {
    const { container } = render(<Engine b={board} />)
    expect(container.querySelector('h2')?.textContent).toBe('Engine3 · 1/1')
    const red = container.querySelector('h2 .t-fail')
    expect(red?.textContent).toBe('1/1')
    expect(red?.getAttribute('title')).toBe('1 not live / 1 not ready')
  })

  it('shows the feature count alone on a calm board', () => {
    const calm = testBoard({ features: [{ name: 'store', live: true, ready: true }] })
    const { container } = render(<Engine b={calm} />)
    expect(container.querySelector('h2')?.textContent).toBe('Engine1')
    expect(container.querySelector('h2 .t-fail')).toBeNull()
  })

  it('keeps the header count while folded', () => {
    const { container } = render(<Engine b={board} />)
    fireEvent.click(screen.getByRole('button', { name: /Engine/ }))
    expect(container.querySelector('a[href^="#/patrol/feature/"]')).toBeNull()
    expect(container.querySelector('h2')?.textContent).toBe('Engine3 · 1/1')
  })

  it('leaves asleep features out of the red counts', () => {
    const sleepy = testBoard({
      features: [
        { name: 'store', live: true, ready: true },
        { name: 'docker', live: true, ready: false, asleep: true },
        { name: 'kind', live: false, ready: false, asleep: true },
      ],
    })
    const { container } = render(<Engine b={sleepy} />)
    expect(container.querySelector('h2')?.textContent).toBe('Engine3')
    expect(container.querySelector('h2 .t-fail')).toBeNull()
  })

  it('keeps asleep features and resting checks out of off and down', () => {
    const sleepy = testBoard({
      features: [{ name: 'kind', live: false, ready: false, asleep: true }],
      checks: [{ name: 'kind', type: 'cmd', state: 'down', resting: 5, every: 60, features: ['kind'] }],
    })
    const { container } = render(<Engine b={sleepy} />)
    expect(problems(container)).toEqual(['1 asleep: kind'])
  })

  it('lists asleep features on a neutral line with the power reason', () => {
    const now = Math.floor(Date.now() / 1000)
    const sleepy = testBoard({
      features: [
        { name: 'kind', live: false, ready: false, asleep: true },
        { name: 'docker', live: false, ready: false, asleep: true },
      ],
      power: { units: [{ name: 'kind', on: false, managed: true, by: 'patrol', at: now - 300 }] },
    })
    const { container } = render(<Engine b={sleepy} />)
    const line = lines(container)[0]
    expect(line.textContent).toBe('2 asleep: kind, docker')
    expect(line.classList.contains('t-fail')).toBe(false)
    const a = [...line.querySelectorAll('a')]
    expect(a[0].getAttribute('href')).toBe('#/patrol/feature/kind')
    expect(a[0].getAttribute('title')).toBe('power stopped by patrol · 5m')
    expect(a[1].getAttribute('title')).toBe('asleep · wakes on need')
  })

  it('keeps broken features and down checks red', () => {
    const { container } = render(<Engine b={board} />)
    const red = lines(container).filter(l => l.classList.contains('t-fail'))
    expect(red.map(l => l.textContent)).toEqual([
      '2 off: tasks, reviews',
      '1 down: work-net',
      '2 failing: Backup, security',
    ])
  })

  it('has an open icon to the expanded Engine in a folded head', () => {
    render(<Engine b={board} />)
    fireEvent.click(screen.getByRole('button', { name: /Engine/ }))
    expect(screen.getByLabelText('Open Engine').getAttribute('href')).toBe('#/patrol/engine')
  })

  it('draws no scheme whatever mode was stored, and writes no key', () => {
    localStorage.setItem('patrol:features:mode', JSON.stringify('scheme'))
    const { container } = render(<Engine b={board} id="kit-engine" fixed />)
    expect(container.querySelector('[data-node]')).toBeNull()
    expect(container.querySelector('#kit-engine')).not.toBeNull()
    expect(localStorage.getItem('patrol:features:mode')).toBe('"scheme"')
    expect(localStorage.getItem('patrol:fold:kit-engine')).toBeNull()
    expect(localStorage.getItem('patrol:engine:tab')).toBeNull()
    expect(localStorage.getItem('patrol:jobs:mode')).toBeNull()
  })
})

describe('EngineWidget', () => {
  it('draws the status block and the picks under the engine anchor, no scheme and no Checks rows', () => {
    const { container } = render(<EngineWidget b={board} />)
    const card = container.querySelector('section#patrol-engine')
    expect(card?.querySelector('[data-node]')).toBeNull()
    expect(problems(container)).toContain('1 down: work-net')
    expect(seeAll()).toBe('#/patrol/engine')
    expect(card?.textContent).not.toContain('Checks')
    expect(card?.textContent).not.toContain('internet')
    expect(screen.getByLabelText('Open Engine').getAttribute('href')).toBe('#/patrol/engine')
  })

  it('draws every feature, no Checks or Run all and no open icon in full mode', () => {
    const { container } = render(<EngineWidget b={board} mode="full" />)
    const card = container.querySelector('section#patrol-engine')
    expect(card?.querySelectorAll('a[href^="#/patrol/feature/"]')).toHaveLength(3)
    expect(card?.textContent).not.toContain('internet')
    expect(screen.queryByRole('button', { name: /^Run all/ })).toBeNull()
    expect(screen.queryByLabelText('Open Engine')).toBeNull()
  })
})

describe('EngineNav', () => {
  it('is a row to the wide Engine with the feature count', () => {
    render(<EngineNav b={board} />)
    const row = screen.getByRole('link')
    expect(row.getAttribute('href')).toBe('#/patrol/engine')
    expect(row.textContent).toContain('Engine')
    expect(row.textContent).toContain('3 · 1/1')
  })
})
