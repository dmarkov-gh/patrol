import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Mac } from './mac'

import type { AwakeView } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async (..._: unknown[]) => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

afterEach(() => {
  cleanup()
  runMock.mockClear()
  document.head.querySelectorAll('meta[name="patrol-entry"]').forEach(m => m.remove())
})

const UNTIL = new Date(2026, 11, 19, 18, 40).getTime() / 1000

const NOW = Math.floor(Date.now() / 1000)
const cmux = {
  pid: 700,
  process: 'cmux',
  name: 'cmux Keep Mac Awake',
  kinds: ['PreventUserIdleSystemSleep'],
  since: NOW - 2152,
  cause: 'cmux',
}
const shown = { pid: 5, process: 'player', kinds: ['PreventUserIdleDisplaySleep'], since: NOW - 90 }

const button = (name: string) =>
  screen.getByRole('button', { name: new RegExp('^' + name.replace('+', '\\+') + '\\s*(selected)?$') })

const isPicked = (name: string) => button(name).textContent.endsWith('selected')

describe('Mac', () => {
  it('shows the lock, the screen and the mode with its end', () => {
    const view: AwakeView = { locked: true, display_off: true, mode: 'system', until: UNTIL }
    const { container } = render(<Mac view={view} waits={['jira', 'tasks']} />)
    expect(container.querySelector('[data-state]')?.textContent).toBe('Locked · screen off')
    expect(container.querySelector('[data-mode]')?.textContent).toBe(
      'Mac stays awake, screen may turn off · until 18:40',
    )
    expect(container.textContent).toContain('jira, tasks')
  })

  it('reads an unlocked Mac with its screen on and no mode', () => {
    const { container } = render(<Mac view={{ at: NOW }} waits={[]} />)
    expect(container.querySelector('[data-state]')?.textContent).toBe('Unlocked · screen on')
    expect(container.querySelector('[data-mode]')?.textContent).toBe('Mac sleeps as usual')
    expect(screen.queryByRole('list')).toBeNull()
  })

  it.each<[string, AwakeView | undefined, string]>([
    ['a system holder', { at: NOW, holders: [cmux] }, 'Mac is kept awake'],
    ['a display holder', { at: NOW, holders: [shown] }, 'Screen is kept on'],
    ['a failed read', { at: NOW, error: 'pmset: not found' }, 'Awake mode off'],
    ['no reading', undefined, 'Awake mode off'],
  ])('does not say the Mac sleeps with %s', (_, view, line) => {
    const { container } = render(<Mac view={view} waits={[]} />)
    expect(container.querySelector('[data-mode]')?.textContent).toBe(line)
    expect(container.textContent).toContain(view?.error ?? line)
    expect(container.textContent.includes('no reading yet')).toBe(!view)
  })

  it('gives each cause one row with its age', () => {
    const holders = [
      cmux,
      { ...cmux, pid: 7, process: 'caffeinate', name: 'tool', cause: undefined, for: 'rsync' },
      { ...cmux, pid: 8, process: 'caffeinate', name: 'tool', cause: undefined },
      { ...cmux, pid: 9, process: 'sharingd', name: 'Handoff', cause: undefined },
      { ...shown, cause: 'mode' },
    ]
    render(<Mac view={{ at: NOW, holders }} waits={[]} />)
    const rows = screen.getAllByRole('button', { expanded: false }).map(b => b.textContent)
    expect(rows).toEqual([
      'cmux Keep Mac Awake button · idle sleep35m',
      'caffeinate for rsync · idle sleep35m',
      'caffeinate, unrecognised · idle sleep35m',
      'sharingd · Handoff · idle sleep35m',
      'Your Awake mode · display sleep1m',
    ])
  })

  it("folds patrol's holders into one row that opens to each process", () => {
    const patrol = { ...cmux, process: 'caffeinate', name: 'tool', cause: 'patrol' }
    const holders = [
      { ...patrol, pid: 11 },
      { ...patrol, pid: 12, kinds: ['PreventUserIdleDisplaySleep'], since: NOW - 7200 },
    ]
    const { container } = render(<Mac view={{ at: NOW, holders }} waits={[]} />)
    const row = screen.getByRole('button', { expanded: false })
    expect(row.textContent).toBe("patrol's work · 2 · idle sleep · display sleep2h")
    fireEvent.click(row)
    const list = container.querySelector('ul ul')?.textContent ?? ''
    expect(list).toContain('pid 11 · caffeinate · idle sleep')
    expect(list).toContain('pid 12 · caffeinate · display sleep')
  })

  it('shows the first ten processes of a cause, then the rest', () => {
    const holders = Array.from({ length: 12 }, (_, i) => ({ ...cmux, pid: 100 + i, cause: 'patrol' }))
    const { container } = render(<Mac view={{ at: NOW, holders }} waits={[]} />)
    fireEvent.click(screen.getByRole('button', { expanded: false }))
    const list = () => container.querySelector('ul ul')?.textContent ?? ''
    expect(list()).toContain('pid 109')
    expect(list()).not.toContain('pid 110')
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    expect(list()).toContain('pid 111')
  })

  it('sends the picked mode with the picked hours', async () => {
    render(<Mac view={{}} waits={[]} />)
    fireEvent.click(button('4h'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(button('Mac + screen'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('awake-mode', { mode: 'display', hours: '4' }))
  })

  it('keeps the running end when the mode changes', async () => {
    const until = Math.floor(Date.now() / 1000) + 5 * 3600
    render(<Mac view={{ mode: 'display', until }} waits={[]} />)
    expect([isPicked('Mac + screen'), isPicked('4h'), isPicked('8h')]).toEqual([true, false, true])
    fireEvent.click(button('Mac'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('awake-mode', { mode: 'system', hours: '8' }))
  })

  it('sends a new end for the mode on', async () => {
    render(<Mac view={{ mode: 'display' }} waits={[]} />)
    fireEvent.click(button('8h'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('awake-mode', { mode: 'display', hours: '8' }))
  })

  it('disables every control on a phone without a passkey', () => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-entry'
    meta.content = 'tailnet'
    document.head.append(meta)
    render(<Mac view={{ mode: 'system' }} waits={[]} />)
    const buttons = screen.getAllByRole('button')
    for (const b of buttons) {
      expect(b.getAttribute('aria-disabled')).toBe('true')
      fireEvent.click(b)
    }
    expect(runMock).not.toHaveBeenCalled()
    const picked = buttons.filter(b => b.textContent.startsWith('Mac') || b.textContent.startsWith('No limit'))
    expect(picked.filter(b => b.textContent.includes('selected')).map(b => b.className.includes('bg-hover!'))).toEqual([
      true,
      true,
    ])
  })
})
