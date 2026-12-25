import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { Disk, growthText, size } from './disk'

import type { DiskClass } from '../../sdk'

const MB = 1024 ** 2
const GB = 1024 ** 3

// One class under its budget, one past it, one without a day-old sample and a report-only one past its budget.
const ROWS: DiskClass[] = [
  { name: 'item-logs', owner: 'step runner', bytes: 2 * GB, files: 5400, budget: 3 * GB, growth: 220 * MB },
  { name: 'lanes', owner: 'steward', bytes: 6 * GB, files: 210000, budget: 5 * GB, growth: -GB },
  { name: 'make', owner: 'patrol make', bytes: 300 * MB, files: 9000, budget: 2 * GB, retention: '6h' },
  {
    name: 'transcripts',
    owner: 'claude',
    bytes: 18 * GB,
    files: 41000,
    budget: 15 * GB,
    growth: 300 * MB,
    report_only: true,
  },
]

beforeEach(() => {
  localStorage.clear()
  Reflect.set(globalThis, 'innerWidth', 1280)
})

afterEach(() => {
  cleanup()
  history.replaceState(null, '', '/')
})

const lines = (c: HTMLElement) => [...c.querySelectorAll('.tabular-nums')].map(e => e.textContent)

describe('byte text', () => {
  it('reads sizes and growth with a sign, a dash for none', () => {
    expect(size(512)).toBe('512 B')
    expect(size(300 * MB)).toBe('300 MB')
    expect(size(2.5 * GB)).toBe('2.5 GB')
    expect(growthText(220 * MB)).toBe('+220 MB')
    expect(growthText(-GB)).toBe('−1.0 GB')
    expect(growthText(undefined)).toBe('—')
  })
})

describe('Disk', () => {
  it('counts the classes past budget and the total in the head', () => {
    const { container } = render(<Disk rows={ROWS} />)
    expect(container.querySelector('h2')?.textContent).toContain('1 past budget · 26.3 GB')
  })

  it('draws ten classes and the rest on Show more 1', () => {
    const rows = Array.from({ length: 11 }, (_, i) => ({ ...ROWS[0], name: 'class-' + i }))
    const { container } = render(<Disk rows={rows} />)
    expect(container.textContent).not.toContain('class-10')
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(container.textContent).toContain('class-10')
  })

  it('says ok when none is past its budget', () => {
    const { container } = render(<Disk rows={ROWS.filter(c => c.name !== 'lanes')} />)
    expect(container.querySelector('h2')?.textContent).toContain('3 ok')
    expect(container.querySelector('.t-fail')).toBeNull()
  })

  it('lists the class past budget first, marked, then by size', () => {
    const { container } = render(<Disk rows={ROWS} />)
    const names = [...container.querySelectorAll('.font-mono')].map(e => e.textContent)
    expect(names).toEqual(['lanes', 'transcripts', 'item-logs', 'make'])
    expect(container.textContent?.match(/past budget/g)).toHaveLength(2) // the head and the lanes row
  })

  it('marks the count and only the lanes row in the fail tone, though transcripts is past budget too', () => {
    const { container } = render(<Disk rows={ROWS} />)
    const fails = [...container.querySelectorAll('.t-fail')].map(e => e.textContent)
    expect(fails).toEqual(['1 past budget', 'past budget', '6.0 GB'])
    expect(container.querySelectorAll('svg circle.stroke-fail')).toHaveLength(1)
  })

  it('heads the columns above the rows', () => {
    const { container } = render(<Disk rows={ROWS} />)
    const head = [...container.querySelectorAll('.uppercase')].find(e => e.textContent === 'Class24 hSize / budget')
    expect(head).toBeDefined()
    expect(head?.nextElementSibling?.textContent).toContain('lanes')
    expect(head?.className).not.toContain('border-b')
  })

  it('reads growth and size over budget per row, a dash without a sample', () => {
    const { container } = render(<Disk rows={ROWS} />)
    expect(lines(container)).toEqual([
      '−1.0 GB',
      '6.0 GB / 5.0 GB',
      '+300 MB',
      '18.0 GB / 15.0 GB',
      '+220 MB',
      '2.0 GB / 3.0 GB',
      '—',
      '300 MB / 2.0 GB',
    ])
  })

  it('labels a report-only class and never marks it past budget', () => {
    const { container } = render(<Disk rows={[ROWS[3]]} />)
    expect(container.textContent).toContain('report only')
    expect(container.textContent).not.toMatch(/past budget/)
    expect(container.querySelector('.t-fail')).toBeNull()
    expect(container.querySelector('svg circle.stroke-faint')).not.toBeNull()
  })

  it('shows the retention of a class that has one', () => {
    const { container } = render(<Disk rows={[ROWS[2]]} />)
    expect(container.textContent).toContain('keeps 6h')
  })

  it('keeps its place before the first sample, with a count-free head', () => {
    const { container } = render(<Disk rows={[]} />)
    expect(container.querySelector('h2')?.textContent).toBe('Disk')
    expect(container.textContent).toContain('No samples yet. The first comes with the Disk job.')
  })
})
