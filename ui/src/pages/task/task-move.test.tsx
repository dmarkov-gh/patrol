import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { releaseAnchor } from '../../lib/board'
import { BoardFixture } from '../../lib/store'
import { ReleaseLine } from '../../rows/release-row'
import { LoadedTaskMove, TaskMove } from './task-move'

import type { ItemView } from '../../api/tracker'
import type { Board, ReleaseRow, RolloutRow, TaskDetail, TaskRow } from '../../lib/types'

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
const taskMock = vi.hoisted(() => vi.fn((_key: string, _signal?: AbortSignal) => new Promise<TaskDetail>(() => {})))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getTask: taskMock,
  run: runMock,
}))

afterEach(cleanup)

const asking = (id: number, question: string, actions: string[]): ItemView => ({
  id,
  created: 1,
  updated: 1,
  kind: 'part',
  category: 'bug',
  origin: 'task',
  repo: 'x/api',
  name: 'api' + id,
  title: 'Part ' + id,
  state: 'asking',
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
  asks: [
    {
      id: id * 10,
      item: id,
      at: 1,
      question,
      options: actions.map(a => ({ key: a[0].toUpperCase() + a.slice(1), label: a, action: a })),
    },
  ],
})

const row = (key: string, over: Partial<TaskRow> = {}): TaskRow => ({
  key,
  summary: 'Summary of ' + key,
  status: 'In Progress',
  line: '',
  tone: 'idle',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  ...over,
})

const detail = (key: string, parts: ItemView[]): TaskDetail => ({
  key,
  card: '',
  files: [],
  journal: [],
  trees: [],
  parts,
})

const release: ReleaseRow = {
  name: 'svc!1',
  url: 'https://git.example/g/svc/-/merge_requests/1',
  title: 'Retry the poster',
  key: 'K-1',
  tag: 'v1.2.0',
  pipeline: 'success',
  stage: 'success',
  prod: 'manual',
  tone: 'you',
  can: { prod: true },
}

const choosing: RolloutRow = {
  id: 4,
  key: 'K-1',
  status: 'choosing',
  tone: 'you',
  service: 'core',
  env: 'stage',
  ref: 'v1',
  offer: ['0m'],
  checks: [],
  can: {},
}

const on = (b: Board, node: ReactNode) => <BoardFixture.Provider value={b}>{node}</BoardFixture.Provider>

describe('the tasks page questions block', () => {
  it('names each waiting task and leaves no duplicate id with two tasks on one page', async () => {
    const parts: Record<string, ItemView[]> = {
      'K-1': [asking(1, 'Ship?', ['ship', 'drop'])],
      'K-2': [asking(2, 'Which repo?', ['rework'])],
    }
    taskMock.mockImplementation(key => Promise.resolve(detail(key, parts[key] ?? [])))
    const b = testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [row('K-1'), row('K-2')] }],
    })
    const { container } = render(
      on(
        b,
        <>
          <LoadedTaskMove taskKey="K-1" />
          <LoadedTaskMove taskKey="K-2" />
        </>,
      ),
    )
    await screen.findByText('Which repo?')
    for (const key of ['K-1', 'K-2']) {
      expect(container.querySelector('#task-move-' + key)?.textContent).toContain('Summary of ' + key)
    }
    const ids = [...container.querySelectorAll('[id]')].map(el => el.id)
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('leaves the design and release anchors to the lists below with two designs and a prod deploy', () => {
    const design = (key: string): TaskDetail => ({
      ...detail(key, []),
      stage: 'design',
      design: {
        parts: [
          {
            name: 'api',
            repo: 'svc/api',
            branch: key + '-api',
            title: 'API',
            items: ['x'],
            done_when: ['y'],
            size: 'M',
          },
        ],
      },
    })
    const b = testBoard({ releases: [release] })
    const { container } = render(
      on(
        b,
        <>
          <TaskMove t={row('K-1')} taskKey="K-1" detail={design('K-1')} named />
          <TaskMove t={row('K-2')} taskKey="K-2" detail={design('K-2')} named />
          <ReleaseLine r={release} />
        </>,
      ),
    )
    expect(screen.getAllByRole('button', { name: /Prod v1\.2\.0/ })).toHaveLength(2)
    expect(screen.getAllByRole('button', { name: /Approve design/ })).toHaveLength(2)
    expect(container.querySelectorAll('#' + releaseAnchor(release))).toHaveLength(1)
    const ids = [...container.querySelectorAll('[id]')].map(el => el.id)
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('draws a part Ship ask whole: the question, Ship, the comment box and Drop', () => {
    const part = asking(1, 'Ship the MR?\n\nThe pipeline is green.', ['ship', 'drop'])
    render(on(testBoard(), <TaskMove t={row('K-1')} taskKey="K-1" detail={detail('K-1', [part])} named />))
    expect(screen.getByText('The pipeline is green.')).toBeTruthy()
    expect(screen.getByRole('button', { name: /^Ship/ })).toBeTruthy()
    expect(screen.getByLabelText('Comment to the coder')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Drop' })).toBeTruthy()
  })
})

describe('the release waits', () => {
  const b = testBoard({ releases: [release], rollouts: [choosing] })
  const done = row('K-1', { stage: 'done', can: { release: true } })

  it('shows Release sending release, the prod deploy and the rollout checks', async () => {
    render(on(b, <TaskMove t={done} taskKey="K-1" detail={null} named />))
    expect(screen.getByRole('button', { name: /Prod v1\.2\.0/ })).toBeTruthy()
    expect(screen.getByRole('group', { name: 'Checks to run' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /Release/ }))
    fireEvent.click(screen.getByRole('button', { name: /Move to Released/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('release', { task: 'K-1' }))
  })

  it('leaves them to the hero and the chains when chained', () => {
    const { container } = render(on(b, <TaskMove t={done} taskKey="K-1" detail={null} chained />))
    expect(container.firstChild).toBeNull()
  })

  it("keeps a finished epic's Release when chained", () => {
    const epic = row('K-1', { can: { release: true }, epic: { done: 1, total: 1, children: [] } })
    render(on(b, <TaskMove t={epic} taskKey="K-1" detail={null} chained />))
    expect(screen.getByRole('button', { name: /Release/ })).toBeTruthy()
  })
})
