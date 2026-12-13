import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { useBoard } from '../lib/store'
import { CommandBlock, copyText } from './command-block'

vi.mock('../lib/store', async load => ({ ...(await load<typeof import('../lib/store')>()), useBoard: vi.fn() }))

afterEach(() => {
  cleanup()
  vi.mocked(useBoard).mockReset()
})

function clipboard() {
  const write = vi.fn((_: string) => Promise.resolve())
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: write } })
  return write
}

describe('CommandBlock', () => {
  it.each([
    [undefined, 'cd /repo && make check'],
    ['nushell', 'cd /repo; make check'],
  ])('shows in one block the text Copy writes, board shell %s', (shell, text) => {
    vi.mocked(useBoard).mockReturnValue(shell ? testBoard({ shell }) : null)
    const write = clipboard()
    const { container } = render(<CommandBlock command="make check" dir="/repo" />)
    expect(container.firstElementChild?.children).toHaveLength(1)
    expect(container.querySelector('pre')?.textContent).toBe(text)
    fireEvent.click(screen.getByRole('button', { name: 'Copy command' }))
    expect(write).toHaveBeenCalledWith(text)
  })

  it('shows Copied for a moment', async () => {
    clipboard()
    render(<CommandBlock command="make check" />)
    fireEvent.click(screen.getByRole('button', { name: 'Copy command' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy())
  })

  it('shows a long dir whole, wrapping', () => {
    const dir = '/Users/someone/projects/repos/some-service-worktrees/DEMO-1234-a-long-branch-name/app/internal'
    const { container } = render(<CommandBlock command="make check" dir={dir} />)
    const block = container.querySelector('pre')
    expect(block?.textContent).toContain(dir)
    expect(block?.className).toContain('break-all')
    expect(block?.className).not.toContain('truncate')
  })

  it('copies the command alone without a dir', () => {
    expect(copyText('make check')).toBe('make check')
    expect(copyText('make check', '')).toBe('make check')
    expect(copyText('make check', '', 'nushell')).toBe('make check')
  })

  it('quotes the dir and groups a compound or multi-line command', () => {
    expect(copyText('make check', '/a b/c')).toBe("cd '/a b/c' && make check")
    expect(copyText('ls', "/it's")).toBe("cd '/it'\\''s' && ls")
    expect(copyText('a && b', '/r')).toBe('cd /r && {\na && b\n}')
    expect(copyText('a;b', '/r', 'zsh')).toBe('cd /r && {\na;b\n}')
    expect(copyText('a | b', '/r')).toBe('cd /r && {\na | b\n}')
    expect(copyText('echo 1\necho 2', '/r')).toBe('cd /r && {\necho 1\necho 2\n}')
  })

  it('writes the cd in nushell syntax', () => {
    const nu = (command: string, dir: string) => copyText(command, dir, 'nushell')
    expect(nu('nu x.nu', '/repo')).toBe('cd /repo; nu x.nu')
    expect(nu('ls', '/a b/c')).toBe("cd '/a b/c'; ls")
    expect(nu('ls', '/it\'s "a" \\b')).toBe('cd "/it\'s \\"a\\" \\\\b"; ls')
    for (const command of ['a && b', 'a;b', 'a | b']) expect(nu(command, '/r')).toBe('cd /r; ' + command)
    expect(nu('echo 1\necho 2', '/r')).toBe('cd /r\necho 1\necho 2')
  })
})
