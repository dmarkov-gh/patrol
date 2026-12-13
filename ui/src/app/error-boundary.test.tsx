import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ErrorBoundary } from './error-boundary'

vi.mock('../lib/store', () => ({ OWN_UI: null }))

const reportPageError = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', () => ({ reportPageError }))

function Boom(): never {
  throw new Error('no jobs')
}

const writeText = vi.fn()

describe('ErrorBoundary', () => {
  beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    writeText.mockReset()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  })
  afterEach(() => vi.restoreAllMocks())

  const shown = () =>
    render(
      <ErrorBoundary>
        <Boom />
      </ErrorBoundary>,
    )

  it('shows the robot, the message and Reload, and reports the error once', () => {
    const { container } = shown()
    expect(container.querySelector('.robot-rock')).not.toBeNull()
    expect(screen.getByText('The page broke')).toBeTruthy()
    expect(container.querySelector('pre')?.textContent).toBe('no jobs')
    expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy()
    expect(reportPageError).toHaveBeenCalledWith('no jobs', expect.stringContaining('at Boom'))
  })

  it('clears the error when resetKey changes', () => {
    const at = (resetKey: string, child: ReactNode) => <ErrorBoundary resetKey={resetKey}>{child}</ErrorBoundary>
    const { rerender } = render(at('tasks', <Boom />))
    rerender(at('tasks', 'drawn'))
    expect(screen.getByText('The page broke')).toBeTruthy()
    rerender(at('issues', 'drawn'))
    expect(screen.queryByText('The page broke')).toBeNull()
    expect(screen.getByText('drawn')).toBeTruthy()
    rerender(at('reviews', <Boom />))
    expect(screen.getByText('The page broke')).toBeTruthy()
  })

  it('copies the stack, URL and build, and the button reads Copied', async () => {
    writeText.mockResolvedValue(undefined)
    shown()
    fireEvent.click(screen.getByRole('button', { name: 'Copy error' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy())
    const text = String(writeText.mock.calls[0]?.[0])
    expect(text).toContain('no jobs')
    expect(text).toContain('at Boom')
    expect(text).toContain('url: ' + location.href)
    expect(text).toContain('build: dev')
  })

  it('reads Copy failed when the clipboard refuses', async () => {
    writeText.mockRejectedValue(new Error('denied'))
    shown()
    fireEvent.click(screen.getByRole('button', { name: 'Copy error' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Copy failed' })).toBeTruthy())
  })
})
