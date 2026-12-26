import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { PanelContext } from '../../lib/route'
import { NextBlock } from './next'

import type { CommandRow, TaskItem, TaskRow } from '../../api/web'
import type { ItemView } from '../../lib/cards'

const runMock = vi.hoisted(() => vi.fn(async () => true))
const shown = vi.hoisted((): { commands: CommandRow[] } => ({ commands: [] }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  useBoard: () => testBoard({ commands: shown.commands }),
}))

const item = (over: Partial<TaskItem>): TaskItem => ({
  id: 1,
  kind: 'plain',
  text: 'check the logs',
  state: 'open',
  ...over,
})

const rollout = item({ id: 2, kind: 'rollout', env: 'prod', service: 'pictures', part: 'api', text: 'logs on' })

beforeEach(() => {
  localStorage.clear()
  runMock.mockClear()
  shown.commands = []
})
afterEach(cleanup)

const click = async (name: string) => {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }))
  })
}

describe('the Next block', () => {
  it('renders nothing without items', () => {
    const { container } = render(<NextBlock taskKey="K-1" items={[]} canEdit />)
    expect(container.textContent).toBe('')
  })

  it('hides closed items by default and shows the toggle', async () => {
    const items = [
      item({}),
      item({ id: 3, text: 'dev-env check', state: 'done', closed_by: 'planner' }),
      item({ id: 4, text: 'stale', state: 'dropped', closed_by: 'user' }),
    ]
    const view = render(<NextBlock taskKey="K-1" items={items} canEdit />)
    expect(screen.getByText('1 open')).toBeTruthy()
    expect(screen.getByText('check the logs')).toBeTruthy()
    expect(screen.queryByText('dev-env check')).toBeNull()
    expect(screen.getByRole('button', { name: 'Show closed' }).getAttribute('aria-pressed')).toBe('false')
    view.rerender(<NextBlock taskKey="K-1" items={[item({})]} canEdit />)
    expect(screen.queryByRole('button', { name: 'Show closed' })).toBeNull()
  })

  it('shows closed items among open ones in id order', async () => {
    const items = [
      item({ id: 1, text: 'first' }),
      item({ id: 3, text: 'dev-env check', state: 'done', closed_by: 'planner' }),
      item({ id: 4, text: 'stale', state: 'dropped', closed_by: 'user' }),
      item({ id: 5, text: 'last' }),
    ]
    const { container } = render(<NextBlock taskKey="K-1" items={items} canEdit />)
    await click('Show closed')
    expect(screen.getByText('done · by planner')).toBeTruthy()
    expect(screen.getByText('dropped · by you')).toBeTruthy()
    const order = [...container.querySelectorAll('li span.flex-1')].map(s => s.textContent)
    expect(order).toEqual(['first', 'dev-env check', 'stale', 'last'])
    await click('Hide closed')
    expect(screen.queryByText('dev-env check')).toBeNull()
    expect(screen.getByText('first')).toBeTruthy()
  })

  it('shows a hidden-count line when all items are closed', async () => {
    const items = [
      item({ text: 'a', state: 'done', closed_by: 'user' }),
      item({ id: 3, text: 'b', state: 'dropped', closed_by: 'user' }),
    ]
    render(<NextBlock taskKey="K-1" items={items} canEdit />)
    expect(screen.getByText('2 closed hidden')).toBeTruthy()
    expect(screen.queryByText('a')).toBeNull()
    await click('Show closed')
    expect(screen.getByText('a')).toBeTruthy()
    expect(screen.queryByText('2 closed hidden')).toBeNull()
  })

  it('sends a tick and a drop for the item', async () => {
    render(<NextBlock taskKey="K-1" items={[item({}), item({ id: 6, text: 'other' })]} canEdit />)
    await click('Done: check the logs')
    expect(runMock).toHaveBeenCalledWith('task-item-done', { task: 'K-1', id: 1 })
    await click('Drop: other')
    expect(runMock).toHaveBeenCalledWith('task-item-drop', { task: 'K-1', id: 6 })
  })

  it('keeps the controls inert while planner holds the task', async () => {
    render(<NextBlock taskKey="K-1" items={[item({})]} canEdit={false} />)
    expect(screen.getByText(/Planner is working/)).toBeTruthy()
    for (const name of ['Done: check the logs', 'Drop: check the logs']) {
      expect(screen.getByRole('button', { name }).getAttribute('aria-disabled')).toBe('true')
      await click(name)
    }
    expect(runMock).not.toHaveBeenCalled()
  })

  it('names what an item waits for and keeps its tick inert while drop stays live', async () => {
    const waiting = item({ id: 9, waits_parts: [5], waits_items: [3] })
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const api = { id: 5, name: 'api' } as ItemView
    render(<NextBlock taskKey="K-1" items={[waiting]} parts={[api]} canEdit />)
    expect(screen.getByText('waits for api, Next #3')).toBeTruthy()
    const done = screen.getByRole('button', { name: 'Done: check the logs' })
    expect(done.getAttribute('aria-disabled')).toBe('true')
    expect(done.getAttribute('title')).toBe('Waits for api, Next #3')
    await click('Drop: check the logs')
    expect(runMock).toHaveBeenCalledTimes(1)
    expect(runMock).toHaveBeenCalledWith('task-item-drop', { task: 'K-1', id: 9 })
  })

  it('shows the id of open and closed items, the one a wait names', async () => {
    const items = [
      item({ id: 3, text: 'target' }),
      item({ id: 4, text: 'later', waits_items: [3] }),
      item({ id: 7, text: 'old', state: 'done', closed_by: 'user' }),
    ]
    render(<NextBlock taskKey="K-1" items={items} canEdit />)
    await click('Show closed')
    expect(screen.getByText('#3')).toBeTruthy()
    expect(screen.getByText('#4')).toBeTruthy()
    expect(screen.getByText('#7')).toBeTruthy()
    expect(screen.getByText('waits for Next #3')).toBeTruthy()
  })

  it('asks twice before a rollout item closes, and sends it confirmed', async () => {
    render(<NextBlock taskKey="K-1" items={[rollout]} canEdit />)
    expect(screen.getByText(/patrol checks it · prod pictures \(api\)/)).toBeTruthy()
    await click('Done: logs on')
    expect(runMock).not.toHaveBeenCalled()
    expect(screen.getByText(/press again to close it by hand/).classList.contains('t-done')).toBe(true)
    await click('Confirm: patrol checks this Next item itself. Close it by hand?')
    expect(runMock).toHaveBeenCalledWith('task-item-done', { task: 'K-1', id: 2, confirmed: true })
  })

  it('asks twice before dropping a rollout item', async () => {
    render(<NextBlock taskKey="K-1" items={[rollout]} canEdit />)
    await click('Drop: logs on')
    expect(runMock).not.toHaveBeenCalled()
    expect(screen.getByText(/press again to close it by hand/).classList.contains('t-fail')).toBe(true)
    await click('Confirm: patrol checks this Next item itself. Close it by hand?')
    expect(runMock).toHaveBeenCalledWith('task-item-drop', { task: 'K-1', id: 2, confirmed: true })
  })
})

const HELD_TASK: TaskRow = {
  key: 'K-1',
  summary: 'Retry the poster',
  status: 'In Progress',
  line: 'tick Next item',
  tone: 'you',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  hold: ['Next item #61, tick or drop it: a'],
}

describe('the keys of a Next item', () => {
  const button = (name: string) => screen.getByRole('button', { name })
  const press = (code: string, more?: { repeat?: boolean; metaKey?: boolean }) =>
    act(async () => {
      fireEvent.keyDown(document.activeElement ?? document.body, { code, ...more })
    })
  const block = (items: TaskItem[], panel = false, t?: TaskRow) => (
    <PanelContext value={panel}>
      <NextBlock t={t} taskKey="K-1" items={items} canEdit />
    </PanelContext>
  )

  it('keeps the focus on the block after the last item closes', async () => {
    const last = item({ id: 56, text: 'last' })
    const free = { ...HELD_TASK, hold: undefined }
    const view = render(block([last], false, HELD_TASK))
    button('Done: last').focus()
    await press('KeyG')
    const head = document.querySelector('#t-next [data-block-head]')
    expect(head).toBeTruthy()
    expect(document.activeElement).toBe(head)
    view.rerender(block([last], false, free))
    expect(document.activeElement).toBe(head)
    view.rerender(block([{ ...last, state: 'done', closed_by: 'user' }], false, free))
    expect(document.activeElement).toBe(head)
  })

  it('closes the focused item by g and h', async () => {
    const items = [51, 52, 53].map(id => item({ id, text: `item ${id}` }))
    const view = render(block(items))
    button('Done: item 52').focus()
    await press('KeyG', { metaKey: true })
    expect(runMock).not.toHaveBeenCalled()
    await press('KeyG')
    expect(runMock).toHaveBeenLastCalledWith('task-item-done', { task: 'K-1', id: 52 })
    expect(document.activeElement).toBe(button('Done: item 53'))
    await press('KeyH')
    expect(runMock).toHaveBeenLastCalledWith('task-item-drop', { task: 'K-1', id: 53 })
    expect(document.activeElement).toBe(button('Done: item 51'))
    await press('KeyG')
    expect(document.activeElement?.hasAttribute('data-block-head')).toBe(true)
    expect(runMock).toHaveBeenCalledTimes(3)

    view.rerender(block([item({ id: 54, text: 'item 54' })], true))
    button('Done: item 54').focus()
    await press('KeyG')
    expect(runMock).toHaveBeenCalledTimes(3)
  })

  it('takes a second key press for a rollout item', async () => {
    render(block([{ ...rollout, id: 55 }]))
    button('Done: logs on').focus()
    await press('KeyG')
    await press('KeyG', { repeat: true })
    expect(runMock).not.toHaveBeenCalled()
    await press('KeyG')
    expect(runMock).toHaveBeenCalledWith('task-item-done', { task: 'K-1', id: 55, confirmed: true })
  })
})

it('holds Release while Next items are open', () => {
  const t = HELD_TASK
  const items = [item({ id: 61, text: 'a' }), item({ id: 62, text: 'b' })]
  const release = () => screen.queryByRole('button', { name: /^Release/ })
  const view = render(<NextBlock t={t} taskKey="K-1" items={items} canEdit />)
  expect(release()?.getAttribute('aria-disabled')).toBe('true')
  expect(release()?.title).toContain('2 open Next items')
  expect(screen.queryByRole('button', { name: /^Next/ })).toBeNull()
  view.rerender(<NextBlock t={{ ...t, closed: true }} taskKey="K-1" items={items} canEdit />)
  expect(release()).toBeNull()
  expect(screen.getByText(/2 open Next items left/)).toBeTruthy()
  const closed = items.map(i => ({ ...i, state: 'done' as const, closed_by: 'user' }))
  view.rerender(<NextBlock t={t} taskKey="K-1" items={closed} canEdit />)
  expect(release()).toBeNull()
})

describe('a Next item being closed', () => {
  const entry = (state: CommandRow['state'], ts: number, cmd = 'task-item-done'): CommandRow => ({
    cmd,
    target: 'K-1',
    state,
    ts,
  })
  const disabled = (name: string) => screen.getByRole('button', { name }).getAttribute('aria-disabled')
  const settle = (ms: number) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms)
    })

  // Cmd's firing marks are global per command and arg, so each test closes its own id.
  let ID = 20
  const one = (id: number, over: Partial<TaskItem> = {}) => item({ id, ...over })
  beforeEach(() => {
    ID++
    vi.useFakeTimers()
  })
  afterEach(() => vi.useRealTimers())

  it('shows a ticked item as closing at once', async () => {
    const onChanged = vi.fn()
    render(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit onChanged={onChanged} />)
    await click('Done: check the logs')
    expect(onChanged).toHaveBeenCalledTimes(1)
    await settle(3500)
    expect(disabled('Done: check the logs')).toBe('true')
    expect(disabled('Drop: check the logs')).toBe('true')
    expect(screen.getByText('check the logs').className).toContain('line-through')
  })

  it('shows the item among the closed ones after reload', async () => {
    const onChanged = vi.fn()
    const view = render(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit onChanged={onChanged} />)
    await click('Done: check the logs')
    shown.commands = [entry('queued', 1)]
    view.rerender(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit onChanged={onChanged} />)
    expect(onChanged).toHaveBeenCalledTimes(1)
    shown.commands = []
    view.rerender(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit onChanged={onChanged} />)
    expect(onChanged).toHaveBeenCalledTimes(2)
    const closed = [one(ID, { state: 'done', closed_by: 'user' })]
    view.rerender(<NextBlock taskKey="K-1" items={closed} canEdit onChanged={onChanged} />)
    expect(screen.getByText('all closed')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Done: check the logs' })).toBeNull()
    await click('Show closed')
    expect(screen.getByText('done · by you')).toBeTruthy()
  })

  it('keeps reloading while the board never showed the command', async () => {
    const onChanged = vi.fn()
    render(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit onChanged={onChanged} />)
    await click('Done: check the logs')
    await settle(2500)
    expect(onChanged).toHaveBeenCalledTimes(3)
  })

  it('restores the row when its board entry fails', async () => {
    const view = render(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit />)
    await click('Drop: check the logs')
    await settle(3500)
    expect(disabled('Drop: check the logs')).toBe('true')
    shown.commands = [entry('failed', 1, 'task-item-drop')]
    view.rerender(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit />)
    await settle(0)
    expect(disabled('Drop: check the logs')).toBeNull()
    expect(disabled('Done: check the logs')).toBeNull()
  })

  it('restores the row when the item stays open past the wait', async () => {
    render(<NextBlock taskKey="K-1" items={[one(ID)]} canEdit />)
    await click('Done: check the logs')
    await settle(9000)
    expect(disabled('Done: check the logs')).toBe('true')
    await settle(1500)
    expect(disabled('Done: check the logs')).toBeNull()
    expect(disabled('Drop: check the logs')).toBeNull()
  })
})
