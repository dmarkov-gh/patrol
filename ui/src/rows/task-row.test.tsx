import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { PanelContext } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { dropLocks } from '../ui/held'
import { TaskLine } from './task-row'

import type { Board, TaskRow } from '../lib/types'

const answerMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), answerTaskAsk: answerMock }))

afterEach(() => {
  cleanup()
  answerMock.mockClear()
  dropLocks('')
})

const TASK: TaskRow = {
  key: 'DEMO-102',
  summary: 'Ask the user before a prod tag',
  status: 'In Progress',
  line: 'asks you',
  tone: 'you',
  stage: 'design',
  asks: true,
  planner: true,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
}

const MOVES: Board['moves'] = [
  {
    id: 7,
    at: 1,
    kind: 'question',
    sender: 'DEMO-102',
    task: 'DEMO-102',
    text: 'Tag now, or wait for the lesson?',
    options: [{ key: 'tag', label: 'Tag now', action: '' }],
  },
]

const line = (moves: Board['moves'], panel: boolean) => (
  <BoardFixture.Provider value={testBoard({ moves })}>
    <PanelContext.Provider value={panel}>
      <TaskLine t={TASK} />
    </PanelContext.Provider>
  </BoardFixture.Provider>
)

const openSheet = async () => {
  vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
  render(line(MOVES, true))
  fireEvent.click(screen.getByRole('button', { name: /^asks you/ }))
  return await screen.findByRole('dialog')
}

describe('the state word of a task that asks', () => {
  afterEach(() => {
    vi.useRealTimers()
    localStorage.clear()
  })

  it('opens the planner question from the state word in Lookout and closes after the answer', async () => {
    const at = location.hash
    const sheet = await openSheet()
    expect(sheet.textContent).toContain('Tag now, or wait for the lesson?')
    expect(document.activeElement).toBe(sheet)
    expect(location.hash).toBe(at)
    const question = within(sheet).getByText('Tag now, or wait for the lesson?').closest('[data-fade-box]')
    const option = within(sheet).getByRole('button', { name: /^Tag now/ })
    expect(question).toBeTruthy()
    expect(question?.contains(option)).toBe(false)
    expect(within(sheet).getByRole('button', { name: 'Close' }).closest('[data-fade-box]')).toBeNull()
    vi.advanceTimersByTime(600)
    fireEvent.click(option)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(answerMock.mock.calls).toEqual([['DEMO-102', 7, 'tag', '', []]])
  })

  it.each([
    ['an option', /^Tag now/, '', 'tag'],
    ['Send', /^Send/, 'after the lesson', ''],
  ])('sends nothing on a tap on %s in the sheet’s first half second', async (_, name, text, key) => {
    const sheet = await openSheet()
    if (text) fireEvent.change(within(sheet).getByRole('textbox'), { target: { value: text } })
    const tap = () => fireEvent.click(within(sheet).getByRole('button', { name }))
    tap()
    vi.advanceTimersByTime(300)
    tap()
    vi.advanceTimersByTime(450)
    tap()
    expect(answerMock).not.toHaveBeenCalled()
    expect(screen.getByRole('dialog')).toBe(sheet)
    vi.advanceTimersByTime(510)
    tap()
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(answerMock.mock.calls).toEqual([['DEMO-102', 7, key, text, []]])
  })

  it.each([
    ['without a question', [], true],
    ['in Bridge', MOVES, false],
  ] as const)('is no button %s', (_, moves, panel) => {
    render(line([...(moves ?? [])], panel))
    expect(screen.getByText('asks you')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^asks you/ })).toBeNull()
  })
})
