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
    const { container } = render(<Mac view={{}} waits={[]} />)
    expect(container.querySelector('[data-state]')?.textContent).toBe('Unlocked · screen on')
    expect(container.querySelector('[data-mode]')?.textContent).toBe('Mac sleeps as usual')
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
