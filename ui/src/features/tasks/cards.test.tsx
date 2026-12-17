import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, PairContext } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { Foreman } from './foreman'
import { ChatsCard, GroupCard, InProgressCard, JiraCard, LooseCard, ResearchCard, TaskLists } from './tasks'

import type { TaskRow } from '../../sdk'

const task = (n: number): TaskRow => ({
  key: 'K-' + n,
  summary: 'Task ' + n,
  status: 'To Do',
  line: '',
  tone: 'idle',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
})

const many = <T,>(n: number, make: (i: number) => T) => Array.from({ length: n }, (_, i) => make(i))

const board = testBoard({
  groups: [
    { name: 'In Progress', open: true, tasks: many(7, task) },
    { name: 'Backlog', open: true, tasks: many(7, i => task(100 + i)) },
  ],
  chats: many(7, i => ({ name: 'chat-' + i, title: 'Chat ' + i })),
  research: many(7, i => ({ slug: 'r-' + i, title: 'Report ' + i, at: 1, files: [] })),
})

// The real FeatureSurface, which the SDK does not export.
const store = vi.hoisted((): { surface?: import('react').Context<string | undefined> } => ({}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  store.surface = real.FeatureSurface
  return {
    ...real,
    useBoard: () => board,
    useLoadedBoard: () => board,
    useBoardKey: <T,>(select: (b: typeof board) => T) => select(board),
  }
})

// Plain functions, not spies: a spy tracks the promise it returns, and a rejection then counts as unhandled.
const cards = vi.hoisted((): { asked: string[] } => ({ asked: [] }))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getCard: (name: string) => {
    cards.asked.push(name)
    return Promise.resolve({})
  },
  getJournal: () => Promise.resolve([{ seq: 1, at: 1, kind: 'mr.changed', task: 'K-1', text: 'MR merged' }]),
}))

beforeEach(() => {
  cards.asked = []
  history.replaceState(null, '', '/?wide')
})
afterEach(() => history.replaceState(null, '', '/'))

const href = (label: string) => screen.getByLabelText('Open ' + label).getAttribute('href')

describe('tasks cards in the grid', () => {
  it('each carries the open icon to its own page and folds past five rows', () => {
    render(
      <>
        <ChatsCard />
        <InProgressCard />
        <ResearchCard />
        <GroupCard name="Backlog" />
        <LooseCard />
      </>,
    )
    expect(href('Chats')).toBe('#/tasks/chats')
    expect(href('In progress')).toBe('#/tasks/progress')
    expect(href('Research reports')).toBe('#/tasks/research')
    expect(href('Backlog')).toBe('#/tasks/group/Backlog')
    expect(href('Not linked to a task')).toBe('#/tasks/loose')
    expect(screen.getAllByText('+2 · All')).toHaveLength(4)
  })

  it('puts In progress and every Jira group in one Jira card, each name opening its page', () => {
    const { container } = render(<JiraCard />)
    const card = container.querySelector('#tasks-jira')
    const links = [...(card?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
    expect(links).toContain('#/tasks/progress')
    expect(links).toContain('#/tasks/group/Backlog')
    expect(card?.textContent).toContain('Task 1')
    expect(card?.textContent).toContain('Task 101')
  })

  it('draws no Chats card without a chat', () => {
    const { container } = render(<ChatsCard q="nothing matches this" />)
    expect(container.innerHTML).toBe('')
  })
})

describe('the foreman hero row', () => {
  it('keeps New chat, and Repos chat opens from ⋯', async () => {
    history.replaceState(null, '', '/')
    render(<Foreman q="" setQ={() => {}} />)
    expect(screen.queryByRole('button', { name: 'Repos chat' })).toBeNull()
    expect(screen.getByRole('button', { name: 'New chat' })).toBeTruthy()
    fireEvent.pointerDown(screen.getAllByRole('button', { name: 'More' })[0], { button: 0, ctrlKey: false })
    fireEvent.click(within(await screen.findByRole('menu')).getByText('Repos chat'))
    expect(await screen.findByLabelText('Repos chat launch')).toBeTruthy()
  })
})

describe('the foreman hero beside a wide tab', () => {
  it('draws one row per ask and no question block, the row opening its task', () => {
    history.replaceState(null, '', '/')
    const t = board.groups[0].tasks[0]
    t.asks = true
    board.moves?.push({ id: 9, at: 5, kind: 'question', sender: 'K-0', task: 'K-0', text: 'Tag?', options: [] })
    const show = (paired: boolean) =>
      render(
        <PairContext.Provider value={{ paired, wideRoute: 'tasks' }}>
          <Foreman q="" setQ={() => {}} />
        </PairContext.Provider>,
      ).container
    try {
      expect(show(false).querySelector('[id^="task-move"]')).not.toBeNull()
      cleanup()
      const container = show(true)
      const rows = container.querySelectorAll('[data-ask]')
      expect([...rows].map(r => r.getAttribute('title'))).toEqual(['K-0 · Tag?'])
      expect(container.querySelector('[id^="task-move"]')).toBeNull()
      fireEvent.click(rows[0])
      expect(location.hash).toBe('#/task/K-0')
    } finally {
      delete t.asks
      if (board.moves) board.moves.length = 0
    }
  })
})

describe('the foreman hero on a surface that is not live', () => {
  it('opens no New chat box and disables the Repos chat row', async () => {
    history.replaceState(null, '', '/')
    const down = testBoard({ features: [{ name: 'tasks', live: false, ready: false, off_by: 'page' }] })
    const Surface = store.surface
    if (!Surface) throw new Error('store not mocked')
    render(
      <BoardFixture.Provider value={down}>
        <Surface.Provider value="tasks">
          <Foreman q="" setQ={() => {}} />
        </Surface.Provider>
      </BoardFixture.Provider>,
    )
    const toggle = screen.getByRole('button', { name: 'New chat' })
    expect(toggle.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-pressed')).toBe('false')
    fireEvent.pointerDown(screen.getAllByRole('button', { name: 'More' })[0], { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getByText('Repos chat').getAttribute('aria-disabled')).toBe('true')
  })
})

describe('the card pages', () => {
  it('opens a group page with its PageHead, a Skeleton, then every row of the card', async () => {
    const { container } = render(<Foreman view="group" sub="Backlog" q="" setQ={() => {}} />)
    expect(screen.getByRole('heading', { level: 1, name: 'Backlog' })).toBeTruthy()
    expect(container.querySelector('.shimmer')).toBeTruthy()
    expect(await screen.findByText('Task 106')).toBeTruthy()
    expect(screen.queryByText(/· All/)).toBeNull()
  })
})

describe('the tasks Banter page', () => {
  it('opens the tasks Banter page with its MR events', async () => {
    render(<Foreman view="banter" q="" setQ={() => {}} />)
    expect(screen.getByRole('heading', { level: 1, name: 'Banter' })).toBeTruthy()
    expect(screen.getByLabelText(/^Write to /)).toBeTruthy()
    expect(await screen.findByText('MR merged')).toBeTruthy()
  })
})

describe('the Jira block in the panel', () => {
  it('holds In progress and every Jira group, and a group anchor unfolds it and the group', async () => {
    history.replaceState(null, '', '/#/tasks#tasks-g-Backlog')
    const { container } = render(<TaskLists q="" setQ={() => {}} />)
    const jira = container.querySelector('#tasks-jira')
    expect(await screen.findByText('Task 103')).toBeTruthy()
    expect(jira?.querySelector('#tasks-progress')).toBeTruthy()
    expect(jira?.querySelector('#tasks-g-Backlog')).toBeTruthy()
  })
})

describe('tasks cards in full mode', () => {
  it('list every row, with no fold and no open icon', () => {
    render(
      <>
        <ChatsCard mode="full" />
        <InProgressCard mode="full" />
        <ResearchCard mode="full" />
        <GroupCard name="Backlog" mode="full" />
      </>,
    )
    for (const row of ['Chat 6', 'Task 6', 'Report 6', 'Task 106']) expect(screen.getByText(row)).toBeTruthy()
    expect(screen.queryByText(/· All/)).toBeNull()
    expect(screen.queryByLabelText(/^Open /)).toBeNull()
  })

  it('draws the Chats card even with no chat', () => {
    render(<ChatsCard q="nothing matches this" mode="full" />)
    expect(screen.getByText('No chat.')).toBeTruthy()
  })
})
