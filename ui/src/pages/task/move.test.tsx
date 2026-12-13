import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { dropLocks } from '../../ui/held'
import { MoveBox } from './move'

import type { Move, PlannerAsk, TaskDetail, TaskRow } from '../../lib/types'

const answerMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  answerTaskAsk: answerMock,
  run: runMock,
}))

const ask = (id: number, question: string): PlannerAsk => ({
  id,
  at: Math.floor(Date.now() / 1000) - 60,
  question,
  options: [
    { key: 'now', label: 'Tag now', action: '' },
    { key: 'wait', label: 'Wait', action: '' },
  ],
})

const row: TaskRow = {
  key: 'K-1',
  summary: 'K-1 summary',
  status: 'working',
  line: 'design',
  tone: 'work',
  planner: true,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
}

// The box on a board that holds the planner's question, if one is given.
const box = (q: PlannerAsk | undefined, detail: TaskDetail | null) => (
  <BoardFixture.Provider
    value={testBoard({
      moves: q
        ? [{ id: q.id, at: q.at, kind: 'question', sender: 'K-1', task: 'K-1', text: q.question, options: q.options }]
        : [],
    })}
  >
    <MoveBox t={row} taskKey="K-1" detail={detail} />
  </BoardFixture.Provider>
)

const detail = (asks: PlannerAsk[]): TaskDetail => ({ key: 'K-1', card: '', files: [], journal: [], trees: [], asks })

afterEach(cleanup)
afterEach(() => dropLocks(''))

describe('the planner question in Your move', () => {
  it('leaves at once when the answer succeeds, while the board and the detail still hold it', async () => {
    answerMock.mockClear()
    const q = ask(9, 'Tag now?')
    render(box(q, detail([q])))
    expect(screen.getByText('Tag now?')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Wait' }))
    await waitFor(() => expect(screen.queryByText('Tag now?')).toBeNull())
    expect(answerMock).toHaveBeenCalledTimes(1)
    expect(answerMock).toHaveBeenCalledWith('K-1', 9, 'wait', '', [])
  })

  it('leaves when the board loses it, while the detail still holds it open', () => {
    const q = ask(9, 'Tag now?')
    const d = detail([q])
    const { rerender } = render(box(q, d))
    expect(screen.getByText('Tag now?')).toBeTruthy()
    rerender(box(undefined, d))
    expect(screen.queryByText('Tag now?')).toBeNull()
  })

  it('stays held after the answer in ?state=sent', async () => {
    const m = document.createElement('meta')
    m.name = 'patrol-fixture'
    document.head.append(m)
    history.replaceState(null, '', '/?state=sent')
    onTestFinished(() => {
      m.remove()
      history.replaceState(null, '', '/')
    })
    answerMock.mockClear()
    render(box(ask(9, 'Tag now?'), null))
    const wait = screen.getByRole('button', { name: 'Wait' })
    await act(async () => void fireEvent.click(wait))
    expect(screen.getByText('Tag now?')).toBeTruthy()
    fireEvent.click(wait)
    expect(answerMock).toHaveBeenCalledTimes(1)
  })

  it('shows a new question after an answered one', async () => {
    const q = ask(9, 'Tag now?')
    const { rerender } = render(box(q, null))
    fireEvent.click(screen.getByRole('button', { name: 'Wait' }))
    await waitFor(() => expect(screen.queryByText('Tag now?')).toBeNull())
    rerender(box(ask(10, 'Which repo?'), null))
    expect(screen.getByText('Which repo?')).toBeTruthy()
  })
})

describe('a message to the user in Your move', () => {
  const messageBox = (moves: Move[]) => (
    <BoardFixture.Provider value={testBoard({ moves })}>
      <MoveBox t={row} taskKey="K-1" detail={null} />
    </BoardFixture.Provider>
  )
  const message = (task: string): Move => ({
    id: 7,
    at: Math.floor(Date.now() / 1000) - 60,
    kind: 'message',
    sender: 'guard',
    task,
    text: 'build is green',
  })

  it('shows the task message with a Read that sends delivery-read', () => {
    runMock.mockClear()
    const { container } = render(messageBox([message('K-1')]))
    expect(screen.getByText('build is green')).toBeTruthy()
    expect(container.querySelector('#message-7')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /Read/ }))
    expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [7] })
  })

  it('named, takes the task id and heads with the task, its messages without message ids', () => {
    const { container } = render(
      <BoardFixture.Provider value={testBoard({ moves: [message('K-1')] })}>
        <MoveBox t={row} taskKey="K-1" detail={null} named />
      </BoardFixture.Provider>,
    )
    expect(container.querySelector('#task-move-K-1')).toBeTruthy()
    expect(container.querySelector('#task-move')).toBeNull()
    expect(container.querySelector('[id^="message-"]')).toBeNull()
    expect(container.querySelector('a[href="#/task/K-1"]')?.textContent).toContain('K-1 summary')
  })

  it('draws nothing for a message of another task', () => {
    const { container } = render(messageBox([message('K-2')]))
    expect(container.firstChild).toBeNull()
  })
})
