import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { dropLocks } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { DesignBox } from './design'

import type { Board, PendingDesign } from '../../sdk'

const watched = vi.hoisted((): { hear?: (b: Board) => void } => ({}))
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({})
  const watchBoard = (l: (b: Board) => void) => {
    watched.hear = l
  }
  return { ...real, useBoard: b, useLoadedBoard: b, watchBoard }
})
const taskMock = vi.hoisted(() => vi.fn((): Promise<{ waiting?: number; call?: string }> => Promise.resolve({})))

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
const commentMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  commentTask: commentMock,
  getTask: taskMock,
}))

const design = (title: string, items = ['x']): PendingDesign => ({
  parts: [{ name: 'api', repo: 'svc/api', branch: 'K-1-api', title, items, done_when: ['y'], size: 'M' }],
})

beforeEach(() => {
  runMock.mockClear()
  commentMock.mockReset()
  commentMock.mockResolvedValue(true)
})
afterEach(cleanup)
afterEach(() => dropLocks(''))

// A live board where the planner of K-1 runs or not.
const boardOf = (planner: boolean) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ commands: [], groups: [{ name: 'Tasks', tasks: [{ key: 'K-1', planner }] }] }) as unknown as Board

const btn = () => screen.getByRole('button', { name: /Approve design/ })
const changesBtn = () => screen.getByRole('button', { name: /^Request changes/ })
const sentLine = () => screen.queryByText('Sent to the planner · it reworks the design')

describe('DesignBox', () => {
  it('stays busy after approve until the design changes', async () => {
    runMock.mockResolvedValueOnce(true)
    const onApproved = vi.fn()
    const { rerender } = render(<DesignBox taskKey="K-1" design={design('A')} onApproved={onApproved} />)
    await act(async () => {
      fireEvent.click(btn())
    })
    await waitFor(() => expect(onApproved).toHaveBeenCalledTimes(1))
    expect(btn().getAttribute('aria-disabled')).toBe('true')
    expect(btn().getAttribute('title')).toBe('Approved: filing parts…')

    await act(async () => {
      await new Promise(r => setTimeout(r, 3800))
    })
    expect(btn().getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(btn())
    expect(runMock).toHaveBeenCalledTimes(1)

    rerender(<DesignBox taskKey="K-1" design={design('B')} onApproved={onApproved} />)
    expect(btn().getAttribute('aria-disabled')).toBeNull()
  }, 10000)

  it('lists the tasks of an epic design with their order', () => {
    const d: PendingDesign = {
      parts: [],
      tasks: [
        { name: 'rows', summary: 'Write the rows', description: 'x' },
        { name: 'report', summary: 'Report the rows', description: 'y', after: ['rows', 'K-7'] },
      ],
    }
    const { container } = render(<DesignBox taskKey="E-1" design={d} />)
    expect(container.textContent).toContain('2 tasks for your approval')
    expect(screen.getByText('Report the rows').closest('li')?.textContent).toContain('after rows, K-7')
    expect(btn()).toBeTruthy()
  })

  it('renders part items as markdown with inline code', () => {
    const long = 'x'.repeat(200)
    const d = design('A', [`run \`some_code\` on ${long}`])
    const { container } = render(<DesignBox taskKey="K-1" design={d} />)
    const code = container.querySelector('#task-design .md code')
    expect(code?.textContent).toBe('some_code')
    expect(container.textContent).not.toContain('`')
  })

  it('request changes sends a note to the planner', async () => {
    const onSent = vi.fn()
    render(<DesignBox taskKey="K-1" design={design('A')} onSent={onSent} />)
    fireEvent.click(changesBtn())
    fireEvent.change(screen.getByRole('textbox', { name: 'Request changes' }), { target: { value: 'split api' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    })
    await waitFor(() => expect(commentMock).toHaveBeenCalledWith('K-1', 'split api', []))
    await waitFor(() => expect(onSent).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(sentLine()).not.toBeNull()
    expect(btn().getAttribute('aria-disabled')).toBe('true')
    expect(changesBtn().getAttribute('aria-disabled')).toBe('true')
  })

  it('holds a sent note, closed or open, until the planner has taken it and stopped', async () => {
    const box = () => <DesignBox taskKey="K-1" design={design('A')} />
    const hear = (planner: boolean) =>
      act(async () => {
        watched.hear?.(boardOf(planner))
      })
    const first = render(box())
    fireEvent.click(changesBtn())
    fireEvent.change(screen.getByRole('textbox', { name: 'Request changes' }), { target: { value: 'split api' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    })
    first.unmount()
    // An earlier run ends while the note still waits.
    taskMock.mockResolvedValueOnce({ waiting: 1, call: 'ready' })
    await hear(false)
    await hear(true)
    const second = render(box())
    expect(btn().getAttribute('aria-disabled')).toBe('true')
    expect(changesBtn().getAttribute('aria-disabled')).toBe('true')
    second.unmount()
    await hear(false)
    render(box())
    expect(btn().getAttribute('aria-disabled')).toBeNull()
    expect(changesBtn().getAttribute('aria-disabled')).toBeNull()
    expect(sentLine()).toBeNull()
  })

  it('opens with the Request changes box when open is set', () => {
    render(<DesignBox taskKey="K-1" design={design('A')} open />)
    expect(screen.getByPlaceholderText(/⌘↵ sends/)).toBeTruthy()
    expect(
      screen.getByRole('textbox', { name: 'Request changes' }).getAttribute('placeholder')?.split('⌘↵ sends'),
    ).toHaveLength(2)
    fireEvent.click(changesBtn())
    expect(screen.queryByRole('textbox')).toBeNull()
  })

  it('request changes is inert while locked', () => {
    render(<DesignBox taskKey="K-1" design={design('A')} locked="Research chat is open" />)
    expect(changesBtn().getAttribute('aria-disabled')).toBe('true')
    expect(changesBtn().getAttribute('title')).toBe('Research chat is open')
    fireEvent.click(changesBtn())
    expect(screen.queryByRole('textbox')).toBeNull()
  })

  it('failed send keeps the draft', async () => {
    commentMock.mockResolvedValue(false)
    const onSent = vi.fn()
    render(<DesignBox taskKey="K-1" design={design('A')} onSent={onSent} />)
    fireEvent.click(changesBtn())
    fireEvent.change(screen.getByRole('textbox', { name: 'Request changes' }), { target: { value: 'split api' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    })
    await waitFor(() => expect(commentMock).toHaveBeenCalledTimes(1))
    expect(screen.getByRole('textbox', { name: 'Request changes' })).toHaveProperty('value', 'split api')
    expect(sentLine()).toBeNull()
    expect(onSent).not.toHaveBeenCalled()
  })

  it('frees the button after a failed approve', async () => {
    runMock.mockResolvedValueOnce(false)
    const onApproved = vi.fn()
    render(<DesignBox taskKey="K-1" design={design('A')} onApproved={onApproved} />)
    await act(async () => {
      fireEvent.click(btn())
    })
    expect(onApproved).not.toHaveBeenCalled()
    await waitFor(() => expect(btn().getAttribute('aria-disabled')).toBeNull(), { timeout: 4500 })
  }, 10000)
})
