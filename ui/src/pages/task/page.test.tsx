import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PairContext } from '../../app/wide-link'
import { CREW_OFF } from '../../crew/crew-section'
import { setTeam } from '../../lib/roster'
import { useBoard } from '../../lib/store'
import { PartCard } from '../../features/tasks'
import { TaskPage } from './page'
import { TaskMove } from './task-move'
import { TaskWide } from './wide'

import type { ItemView } from '../../lib/cards'
import type { TaskDetail } from '../../lib/types'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
const route = vi.hoisted(() => ({ openWide: vi.fn() }))
vi.mock('../../lib/route', async orig => ({ ...(await orig<typeof import('../../lib/route')>()), ...route }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const tree = (repo: string) => ({ repo, dir: repo, branch: 'K-1', path: '/r/' + repo })
  const b = testBoard({
    groups: [
      {
        name: 'Work',
        open: true,
        tasks: [
          {
            key: 'K-1',
            summary: 'Task',
            status: 'working',
            stage: 'parts',
            line: 'code',
            tone: 'work',
            planner: true,
            workers: 0,
            repos: ['core', 'pay'],
            worktrees: [tree('core'), tree('pay')],
            news: [],
            can: {},
            runs: [],
          },
        ],
      },
    ],
    devkubes: [
      {
        context: 'kind-dev',
        namespace: 'core',
        holder: 'K-1',
        worktree: '/r/core/.claude/worktrees/K-1',
        repo: 'core',
        since: 1,
        waiting: [{ task: 'K-2', since: 2 }],
      },
      {
        context: 'kind-dev',
        namespace: 'pay',
        holder: 'K-9',
        worktree: '/r/pay/.claude/worktrees/K-9',
        repo: 'pay',
        since: 1,
        waiting: [{ task: 'K-1', since: 2 }],
      },
      {
        context: 'kind-dev',
        namespace: 'free',
        holder: '',
        worktree: '',
        since: 1,
        waiting: [{ task: 'K-1', since: 2 }],
      },
    ],
  })
  return { ...real, useBoard: () => b, useLoadedBoard: () => b }
})

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const detail = { key: 'K-1', card: '', files: [], journal: [], trees: [] } as unknown as TaskDetail

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getTask: () => Promise.resolve(detail),
  getIssueBanter: () => Promise.resolve({ entries: [], total: 0, window: 20 }),
  run: runMock,
}))

beforeEach(() => {
  localStorage.clear()
  route.openWide.mockClear()
  runMock.mockClear()
})
afterEach(() => {
  cleanup()
  const b = useBoard()
  if (b) {
    b.mrs.length = 0
    b.releases.length = 0
    b.sessions.length = 0
    b.rollouts.length = 0
  }
  detail.trees.length = 0
})

const block = () => {
  const el = document.getElementById('t-chains')
  if (!el) throw new Error('no chains block')
  return el
}

describe('the question of a waiting rollout', () => {
  const waiting = (key: string) => ({
    id: 5,
    service: 'core',
    env: 'prod',
    ref: 'v1.2.4',
    status: 'choosing',
    tone: 'you' as const,
    key,
    at: '1m',
    checks: [],
    can: { run: true, skip: true },
    offer: ['0m', '30m', '1h'],
    pick: ['0m', '30m'],
  })

  it('shows in the chains block of the task page', () => {
    useBoard()?.rollouts.push(waiting('K-1'))
    render(<TaskPage taskKey="K-1" />)
    expect(within(block()).getByText('Run rollout checks?')).toBeTruthy()
  })

  it('paired, stays out of the panel with the your-move block', () => {
    useBoard()?.rollouts.push(waiting('K-1'))
    useBoard()?.moves.push({ id: 9, at: 5, kind: 'question', sender: 'K-1', task: 'K-1', text: 'Tag?', options: [] })
    try {
      const { container } = render(
        <PairContext.Provider value={{ paired: true, wideRoute: 'task/K-1' }}>
          <TaskPage taskKey="K-1" />
        </PairContext.Provider>,
      )
      expect(container.querySelector('#task-move')).toBeNull()
      expect(screen.queryByText('Run rollout checks?')).toBeNull()
    } finally {
      const b = useBoard()
      if (b) b.moves.length = 0
    }
  })

  it('is drawn once on the wide Changes view, in the gates', () => {
    useBoard()?.rollouts.push(waiting('K-1'))
    const t = useBoard()?.groups[0]?.tasks[0]
    render(
      <TaskWide
        gates={<TaskMove t={t} taskKey="K-1" detail={detail} />}
        t={t}
        taskKey="K-1"
        detail={detail}
        sessions={[]}
        tab="changes"
        total={0}
      />,
    )
    expect(screen.getAllByText('Run rollout checks?')).toHaveLength(1)
  })

  it('is no question of another task', () => {
    useBoard()?.rollouts.push(waiting('K-2'))
    render(<TaskPage taskKey="K-1" />)
    expect(screen.queryByText('Run rollout checks?')).toBeNull()
  })
})

describe('the epic on the task page', () => {
  const board = useBoard()
  const row = () => {
    const t = board?.groups[0]?.tasks[0]
    if (!t) throw new Error('no task')
    return t
  }
  afterEach(() => {
    delete row().in_epic
    delete row().epic
  })

  it('links the task epic in the head', () => {
    row().in_epic = { key: 'E-1', title: 'Posters', led: true }
    render(<TaskPage taskKey="K-1" />)
    expect(screen.getByRole('link', { name: 'E-1' }).getAttribute('href')).toBe('#/task/E-1')
  })

  it('lists the tasks of an epic', () => {
    const child = { key: 'K-7', url: '', summary: 'Child task', status: 'To Do', assignee: '', blocked_by: [] }
    row().epic = {
      done: 0,
      total: 1,
      children: [{ ...child, mine: false, working: false, done: false, card: true }],
    }
    render(<TaskPage taskKey="K-1" />)
    expect(within(screen.getByRole('region', { name: 'Tasks' })).getByText('Child task')).toBeTruthy()
  })
})

describe('the task hero crew', () => {
  it('shows the task sessions and none of another task', () => {
    const base = { state: 'running', since: '1m' } as const
    useBoard()?.sessions.push(
      { ...base, name: 'K-1', kind: 'planner', task: 'K-1' },
      { ...base, name: 'item:5:coder:1', kind: 'step', item: 'part', task: 'K-1' },
      { ...base, name: 'item:6:coder:1', kind: 'step', item: 'part', task: 'K-2' },
    )
    render(<TaskPage taskKey="K-1" />)
    const stops = screen.getAllByRole('button', { name: /^Stop / }).map(b => b.getAttribute('aria-label'))
    expect(stops).toEqual(['Stop K-1', 'Stop item:5:coder:1'])
  })

  it('keeps the block with its empty text when nobody works', () => {
    render(<TaskPage taskKey="K-1" />)
    expect(screen.getByText(CREW_OFF)).toBeTruthy()
  })
})

describe('the task hero', () => {
  const planner = { name: 'K-1', kind: 'planner', task: 'K-1', state: 'running', since: '1m' } as const

  beforeEach(() => {
    setTeam([
      {
        id: 'all',
        title: 'All',
        what: '',
        members: [
          { role: 'planner', kind: 'planner', title: 'Planner', what: 'planner job' },
          { role: 'foreman', kind: 'foreman', nick: 'Foreman nick', title: 'Foreman', what: 'foreman job' },
        ],
      },
    ])
  })

  it('draws planner, not the foreman, with the state word cut of its prefix', () => {
    useBoard()?.sessions.push(planner)
    const { container } = render(<TaskPage taskKey="K-1" />)
    const tip = container.querySelector('span.block[title]')
    expect(tip?.querySelector('svg')?.getAttribute('aria-label')).toMatch(/^(cat|dog) /)
    expect(tip?.getAttribute('title')).toBe('Planner\n\nplanner job')
    expect(container.querySelector('[data-testid="title-buttons"]')?.parentElement?.textContent).toBe('Plannerrunning')
    expect(screen.getByText('running')).toBeTruthy()
    expect(screen.queryByText(/^Planner /)).toBeNull()
    expect(container.textContent).not.toContain('Foreman nick')
    expect(container.innerHTML).not.toContain('pelican')
  })

  it('reads the asking word without the prefix', () => {
    const t = useBoard()?.groups[0]?.tasks[0]
    if (t) t.asks = true
    useBoard()?.sessions.push(planner)
    try {
      render(<TaskPage taskKey="K-1" />)
      expect(screen.getByText('waits for your answer')).toBeTruthy()
      expect(screen.queryByText('Planner waits for your answer')).toBeNull()
    } finally {
      if (t) delete t.asks
    }
  })

  it('keeps the critter while the task waits on an answer with no planner session', () => {
    const t = useBoard()?.groups[0]?.tasks[0]
    if (t) t.asks = true
    try {
      const { container } = render(<TaskPage taskKey="K-1" />)
      expect(container.querySelector('[aria-label^="empty "]')).toBeNull()
    } finally {
      if (t) delete t.asks
    }
  })

  it('lists Start planner and the open chat actions in the ⋯ menu', async () => {
    const t = useBoard()?.groups[0]?.tasks[0]
    if (t) {
      t.planner = false
      t.can = { start: true }
    }
    try {
      render(<TaskPage taskKey="K-1" />)
      fireEvent.pointerDown(within(screen.getByTestId('title-buttons')).getByRole('button', { name: 'More' }), {
        button: 0,
        ctrlKey: false,
      })
      await waitFor(() => expect(screen.getAllByText('Start planner')).toHaveLength(1))
      const start = within(screen.getByTestId('title-buttons')).getByRole('button', { name: 'Start planner' })
      expect(start.textContent).toBe('')
      expect(start.getAttribute('title')).toBe('Start planner')
      cleanup()
      if (t) t.chat = 'chat-K-1'
      render(<TaskPage taskKey="K-1" />)
      fireEvent.pointerDown(within(screen.getByTestId('title-buttons')).getByRole('button', { name: 'More' }), {
        button: 0,
        ctrlKey: false,
      })
      expect(await screen.findByText('Focus research chat')).toBeTruthy()
      expect(screen.getByText('Close research chat')).toBeTruthy()
    } finally {
      if (t) {
        t.planner = true
        t.can = {}
        delete t.chat
      }
    }
  })

  it('leaves an empty mug after 15 idle minutes, not before', () => {
    const t = useBoard()?.groups[0]?.tasks[0]
    const at = Math.floor(Date.now() / 1000)
    if (t) t.events = [{ text: 'planned', ts: at - 60 }]
    try {
      const fresh = render(<TaskPage taskKey="K-1" />)
      expect(fresh.container.querySelector('[aria-label="empty mug"]')).toBeNull()
      fresh.unmount()
      if (t) t.events = [{ text: 'planned', ts: at - 20 * 60 }]
      const stale = render(<TaskPage taskKey="K-1" />)
      expect(stale.container.querySelector('[aria-label="empty mug"]')).not.toBeNull()
    } finally {
      if (t) delete t.events
    }
  })

  it('draws no hero or title line at wide', () => {
    useBoard()?.sessions.push(planner)
    const t = useBoard()?.groups[0]?.tasks[0]
    const { container } = render(<TaskWide t={t} taskKey="K-1" detail={detail} sessions={[]} tab="changes" total={0} />)
    expect(screen.queryByText('Planner running')).toBeNull()
    expect(container.querySelector('[data-testid="scene"]')).toBeNull()
    expect(container.querySelector('h1')).toBeNull()
  })
})

describe('TaskPage in the panel', () => {
  it('heads the page with the key on line 1, the whole summary and the status as a chip', () => {
    const summary = 'A long summary that the flat head would cut to two lines and must read whole in the stacked one'
    const task = useBoard()?.groups[0].tasks[0]
    if (!task) throw new Error('no task')
    const was = task.summary
    task.summary = summary
    try {
      const { container } = render(<TaskPage taskKey="K-1" />)
      const h1 = container.querySelector('h1')
      expect(h1?.textContent).toBe(summary)
      expect(h1?.className).not.toMatch(/truncate|line-clamp/)
      expect(h1?.previousElementSibling?.textContent).toContain('K-1')
      const chips = [...(h1?.nextElementSibling?.querySelectorAll('.bg-hover') ?? [])]
      expect(chips.map(c => c.textContent)).toContain('working')
    } finally {
      task.summary = was
    }
  })

  describe('with parts', () => {
    const withParts = (...parts: ItemView[]) => Object.assign(detail, { parts })
    const lane = (id: number, state = 'working') =>
      partOf({
        id,
        name: 'p' + id,
        state,
        route: [
          { step: 'code', status: 'current' },
          { step: 'review', status: 'todo' },
        ],
      })
    afterEach(() => Object.assign(detail, { parts: undefined }))

    it('puts the task track under the head and above the hero, the mini lanes in the hero', async () => {
      withParts(lane(1))
      const { container } = render(<TaskPage taskKey="K-1" />)
      const mini = await waitFor(() => {
        const a = container.querySelector('a[href="#/task/K-1/part/1"]')
        if (!a) throw new Error('no lane yet')
        return a
      })
      const head = container.querySelector('h1')
      const track = container.querySelector('[data-track]')
      expect(track?.querySelector('[title="research"]')).not.toBeNull()
      if (!head || !track) throw new Error('no head or track')
      expect(head.compareDocumentPosition(track)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      expect(track?.compareDocumentPosition(mini)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      expect(track?.contains(mini)).toBe(false)
    })

    it('has no parts section', async () => {
      withParts(lane(1))
      const { container } = render(<TaskPage taskKey="K-1" />)
      await screen.findByRole('link', { name: 'Open the Board' })
      expect(container.querySelector('#t-parts')).toBeNull()
    })

    it('opens every part, closed ones too, with the Parts head on the parts route', async () => {
      withParts(lane(1), lane(2, 'merged'))
      const { container } = render(<TaskPage taskKey="K-1" tab="parts" />)
      expect(container.querySelector('h1')?.textContent).toBe('Parts')
      expect(container.querySelector('#t-parts')).not.toBeNull()
      await waitFor(() => expect(container.querySelector('a[href="#/task/K-1/part/2"]')).not.toBeNull())
      expect(container.querySelector('a[href="#/task/K-1/part/1"]')).not.toBeNull()
    })
  })

  // The wide marks outside the chains, whose Diff buttons carry their own.
  const tabMarks = () =>
    screen.queryAllByRole('img', { name: 'opens in the wide tab' }).filter(m => !m.closest('#t-chains'))

  it('paired, opens a tab in the wide tab and shows none below the strip', () => {
    render(
      <PairContext.Provider value={{ paired: true, wideRoute: 'task/K-1/files' }}>
        <TaskPage taskKey="K-1" />
      </PairContext.Provider>,
    )
    expect(tabMarks()).toHaveLength(2)
    expect(document.getElementById('t-activity')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Changes' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Files' }))
    expect(route.openWide).toHaveBeenCalledWith('task', 'K-1', 'files')
  })

  it('paired on a bare task route, underlines the picked tab', () => {
    render(
      <PairContext.Provider value={{ paired: true, wideRoute: 'task/K-1' }}>
        <TaskPage taskKey="K-1" />
      </PairContext.Provider>,
    )
    const underlined = (name: string) => !!screen.getByRole('button', { name }).querySelector('.bg-accent')
    expect(underlined('Activity')).toBe(true)
    expect(underlined('Files')).toBe(false)
  })

  it('shows the devkubes the task holds and waits for in the chains', () => {
    render(<TaskPage taskKey="K-1" />)
    const lines = within(block())
      .getAllByRole('link')
      .filter(a => a.textContent?.includes('devkube'))
    expect(lines.map(a => a.textContent)).toEqual([
      expect.stringMatching(/^held by K-1 · devkube core · /),
      expect.stringMatching(/^waiting · next in queue · devkube free · /),
      expect.stringMatching(/^waiting for K-9 · next in queue · devkube pay · /),
    ])
    expect(lines.map(a => a.getAttribute('href'))).toEqual([
      '#/patrol#devkube-core',
      '#/patrol#devkube-free',
      '#/patrol#devkube-pay',
    ])
  })

  it('shows a worktree, its MR and open release once, in one chain', async () => {
    const b = useBoard()
    const base = { key: 'K-1', tone: 'work', pipeline_url: '', sha: 'abc', can: {} } as const
    b?.mrs.push(
      {
        ...base,
        name: '!7 pay',
        url: 'https://git/pay/7',
        title: 'Pay change',
        badge: 'review',
        approvals: 0,
        threads: 0,
        behind: 0,
        draft: false,
        can: { stage: true, merge: true, tags: true },
      },
      {
        ...base,
        name: '!8 solo',
        url: 'https://git/solo/8',
        title: 'Solo change',
        badge: 'review',
        approvals: 0,
        threads: 0,
        behind: 0,
        draft: false,
      },
    )
    b?.releases.push({
      ...base,
      name: '!7 pay',
      url: 'https://git/pay/7',
      title: 'Pay release',
      tag: 'v1.2.0',
      pipeline: 'success',
      stage: 'success',
      prod: 'manual',
      can: { prod: true },
    })
    detail.trees.push({ dir: 'pay', branch: 'K-1', adds: 3, dels: 1 })
    render(<TaskPage taskKey="K-1" />)
    await screen.findByText('+3')
    const pay = block().querySelector('[data-chain="pay"]')?.textContent ?? ''
    expect(pay).toMatch(/pay.*K-1.*\+3.*−1.*waits for review.*Stage.*Merge & tag.*ready for prod/)
    expect(pay).not.toContain('solo')
    for (const once of ['Pay change', 'Pay release', 'Solo change'])
      expect(within(block()).getAllByText(once)).toHaveLength(1)
    expect(document.getElementById('t-mrs')).toBeNull()
    expect(document.getElementById('t-repos')).toBeNull()
  })

  it('opens the old changes and diff routes on Activity under the chains, and wide on Chains beside Diff', async () => {
    for (const tab of ['changes', 'diff']) {
      render(<TaskPage taskKey="K-1" tab={tab} sub="core:K-1" />)
      expect(block()).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Activity' }).querySelector('.bg-accent')).not.toBeNull()
      expect(document.getElementById('t-activity')).not.toBeNull()
      await waitFor(() => expect(block().hasAttribute('data-flash')).toBe(true))
      expect(block().querySelector('[data-chain="core"] .bg-hover')).not.toBeNull()
      cleanup()
    }
    const t = useBoard()?.groups[0]?.tasks[0]
    render(<TaskWide t={t} taskKey="K-1" detail={detail} sessions={[]} tab="changes" total={0} />)
    const titles = screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)
    expect(titles[0]).toMatch(/^Chains/)
    expect(titles.at(-1)).toBe('Diff')
  })

  it('unpaired, shows the picked tab in the panel', () => {
    render(<TaskPage taskKey="K-1" />)
    expect(document.getElementById('t-activity')).not.toBeNull()
    expect(tabMarks()).toHaveLength(0)
  })
})

describe('the task page order', () => {
  it('puts the head, hero, your-move box, chains and the tabs in that order, with no Scope block', async () => {
    const b = useBoard()
    const was = detail.card
    detail.card = '# K-1\n\n## Scope\n\nDo it.\n'
    b?.moves.push({ id: 9, at: 5, kind: 'question', sender: 'K-1', task: 'K-1', text: 'Tag now?', options: [] })
    try {
      const { container } = render(<TaskPage taskKey="K-1" />)
      await waitFor(() => expect(container.querySelector('#task-move')).not.toBeNull())
      expect(container.querySelector('#t-scope')).toBeNull()
      const blocks = [
        container.querySelector('h1'),
        container.querySelector('[data-hero]'),
        container.querySelector('#task-move'),
        container.querySelector('#t-chains'),
        screen.getByRole('button', { name: 'Activity' }),
      ]
      blocks.slice(1).forEach((el, k) => {
        const prev = blocks[k]
        if (!prev || !el) throw new Error('a block is missing')
        expect(prev.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      })
    } finally {
      detail.card = was
      if (b) b.moves.length = 0
    }
  })
})

const partOf = (over: object) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    id: 5,
    created: 1,
    updated: 1,
    kind: 'part',
    category: '',
    origin: 'user',
    task: 'K-1',
    repo: 'core',
    branch: 'K-1',
    title: 'Part',
    state: 'working',
    waiting: {},
    attempt: 1,
    steps: [{ id: 1, item: 5, attempt: 1, step: 'code', round: 1, role: 'coder', started: 2, output: {} }],
    ...over,
  }) as unknown as ItemView

const renderPart = (part: ItemView) =>
  render(<PartCard taskKey="K-1" id="5" part={part} parts={[part]} detail={detail} />)

describe('the part card head', () => {
  it('stops the running agent step, with the typed comment', async () => {
    renderPart(partOf({}))
    fireEvent.click(screen.getByRole('button', { name: /Stop/ }))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Comment to stop'), { target: { value: ' it hangs ' } })
    fireEvent.click(within(screen.getByRole('group', { name: 'Stop' })).getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-stop', { id: 5, note: 'it hangs' }))
  })

  it('stops with no comment when none is typed', async () => {
    renderPart(partOf({}))
    fireEvent.click(screen.getByRole('button', { name: /Stop/ }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Stop' })).getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-stop', { id: 5 }))
  })

  it('resets to plan from the menu with the typed comment, and Esc closes the form', async () => {
    renderPart(partOf({}))
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Reset to plan'))
    const field = await screen.findByLabelText('Comment to reset to plan')
    fireEvent.keyDown(field, { key: 'Escape' })
    expect(screen.queryByLabelText('Comment to reset to plan')).toBeNull()
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Reset to plan'))
    fireEvent.change(await screen.findByLabelText('Comment to reset to plan'), { target: { value: 'new scope' } })
    fireEvent.keyDown(screen.getByLabelText('Comment to reset to plan'), { key: 'Enter' })
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-reset', { id: 5, note: 'new scope' }))
  })

  it('closes a part with no MR from the more-menu after a confirm that says edits are lost', async () => {
    renderPart(partOf({}))
    expect(screen.queryByRole('button', { name: 'Close' })).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Close'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(await screen.findByLabelText(/^Close: .*uncommitted edits/))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-close', { id: 5 }))
  })

  describe('Accept', () => {
    const step = (id: number, name: string, over: object) => ({
      id,
      item: 5,
      attempt: 1,
      step: name,
      round: 1,
      role: 'patrol',
      started: id,
      output: {},
      ...over,
    })
    const code = step(1, 'code', { role: 'coder', ended: 2, result: 'done' })
    const failed = step(2, 'rollout', { ended: 3, result: 'failed' })
    it.each([
      ['a step is open', { steps: [code, failed, step(3, 'rollout', {})] }],
      ['the rollout passed', { steps: [code, step(2, 'rollout', { ended: 3, result: 'passed' })] }],
      ['the last step failed but is no rollout', { steps: [failed, step(3, 'ci', { ended: 4, result: 'failed' })] }],
      ['the part is settled', { state: 'done', steps: [code, failed] }],
    ])('offers no Accept when %s', (_, over) => {
      renderPart(partOf(over))
      expect(screen.queryByRole('button', { name: 'Accept' })).toBeNull()
    })
  })

  describe('Skip', () => {
    const route = (...cells: [string, string][]) => cells.map(([step, status]) => ({ step, status }))
    const ahead = route(
      ['code', 'done'],
      ['review', 'current'],
      ['make', 'skipped'],
      ['ci', 'todo'],
      ['rollout', 'todo'],
    )
    const atRollout = route(
      ['code', 'done'],
      ['review', 'done'],
      ['make', 'skipped'],
      ['ci', 'done'],
      ['rollout', 'current'],
    )
    const openMenu = async () => {
      fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
      return within(await screen.findByRole('menu'))
    }
    const listed = async () => {
      const menu = await openMenu()
      return ['review', 'make', 'ci', 'team-review', 'rollout', 'code'].filter(
        s => !!menu.queryByText(`Skip ${s.replace('-', ' ')}`),
      )
    }

    it('lists one Skip row, for the current step, beside Close, with no separate trigger', async () => {
      renderPart(partOf({ route: ahead }))
      expect(screen.queryByRole('button', { name: 'Skip a step' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull()
      expect(await listed()).toEqual(['review'])
      expect(screen.getByText('Close')).toBeTruthy()
    })

    it('keeps the confirm inert until a reason is typed, then sends part-skip', async () => {
      renderPart(partOf({ route: atRollout }))
      fireEvent.click((await openMenu()).getByText('Skip rollout'))
      const confirm = await screen.findByRole('button', { name: /^Skip/ })
      expect(confirm.getAttribute('aria-disabled')).toBe('true')
      expect(confirm.getAttribute('title')).toBe('Type a reason first')
      fireEvent.click(confirm)
      expect(runMock).not.toHaveBeenCalled()
      fireEvent.change(screen.getByLabelText('Reason to skip rollout'), { target: { value: '  never settles ' } })
      const ready = screen.getByRole('button', { name: /^Skip/ })
      expect(ready.getAttribute('aria-disabled')).toBeNull()
      fireEvent.click(ready)
      await waitFor(() =>
        expect(runMock).toHaveBeenCalledWith('part-skip', { id: 5, step: 'rollout', text: 'never settles' }),
      )
    })

    it('reads team review in the row, the field and the confirm, and sends the step id', async () => {
      const cells = route(['code', 'done'], ['team-review', 'current'])
      renderPart(partOf({ route: cells }))
      expect(await listed()).toEqual(['team-review'])
      fireEvent.click(screen.getByText('Skip team review'))
      const field = await screen.findByPlaceholderText('Why skip team review?')
      expect(field.getAttribute('aria-label')).toBe('Reason to skip team review')
      fireEvent.change(field, { target: { value: 'ours' } })
      fireEvent.click(screen.getByRole('button', { name: /^Skip team review$/ }))
      await waitFor(() =>
        expect(runMock).toHaveBeenCalledWith('part-skip', { id: 5, step: 'team-review', text: 'ours' }),
      )
    })

    it('puts focus in the reason field after a row is picked', async () => {
      renderPart(partOf({ route: ahead }))
      fireEvent.click((await openMenu()).getByText('Skip review'))
      const field = await screen.findByLabelText('Reason to skip review')
      await waitFor(() => expect(document.activeElement).toBe(field))
    })

    it('sends on Enter only with a reason', async () => {
      renderPart(partOf({ route: atRollout }))
      fireEvent.click((await openMenu()).getByText('Skip rollout'))
      const field = await screen.findByLabelText('Reason to skip rollout')
      fireEvent.keyDown(field, { key: 'Enter' })
      fireEvent.change(field, { target: { value: '   ' } })
      fireEvent.keyDown(field, { key: 'Enter' })
      expect(runMock).not.toHaveBeenCalled()
      fireEvent.change(field, { target: { value: ' no prod ' } })
      fireEvent.keyDown(field, { key: 'Enter' })
      await waitFor(() =>
        expect(runMock).toHaveBeenCalledWith('part-skip', { id: 5, step: 'rollout', text: 'no prod' }),
      )
      expect(runMock).toHaveBeenCalledTimes(1)
    })

    it('closes the reason form on Escape and sends nothing', async () => {
      renderPart(partOf({ route: ahead }))
      fireEvent.click((await openMenu()).getByText('Skip review'))
      const field = await screen.findByLabelText('Reason to skip review')
      fireEvent.change(field, { target: { value: 'covered' } })
      fireEvent.keyDown(field, { key: 'Escape' })
      expect(screen.queryByLabelText('Reason to skip review')).toBeNull()
      expect(runMock).not.toHaveBeenCalled()
    })

    it('closes the reason form on cancel and sends nothing', async () => {
      renderPart(partOf({ route: ahead }))
      fireEvent.click((await openMenu()).getByText('Skip review'))
      fireEvent.click(await screen.findByRole('button', { name: 'Cancel skip' }))
      expect(screen.queryByLabelText('Reason to skip review')).toBeNull()
      expect(runMock).not.toHaveBeenCalled()
    })

    it('offers ci only while its wait is open', async () => {
      const wait = { id: 3, item: 5, attempt: 1, step: 'ci', round: 1, role: 'patrol', started: 3, output: {} }
      const cells = route(['ship', 'done'], ['ci', 'current'], ['rollout', 'todo'])
      const { unmount } = renderPart(partOf({ route: cells, steps: [wait] }))
      expect(await listed()).toEqual(['ci'])
      unmount()
      renderPart(partOf({ route: cells, steps: [{ ...wait, ended: 4, result: 'failed' }] }))
      expect(await listed()).toEqual([])
    })

    it('has no menu on a settled part, and only Reset on an open one with an MR and nothing skippable', async () => {
      const { unmount } = renderPart(partOf({ state: 'done', route: ahead }))
      expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
      unmount()
      renderPart(partOf({ mr: 'https://git/pay/7', route: route(['code', 'current'], ['review', 'skipped']) }))
      expect(await listed()).toEqual([])
      expect(screen.getByText('Reset to plan')).toBeTruthy()
      expect(screen.queryByText('Close')).toBeNull()
    })

    it('shows Close alone on a part with no MR and nothing skippable', async () => {
      renderPart(partOf({ route: route(['code', 'current'], ['review', 'skipped']) }))
      expect(await listed()).toEqual([])
      expect(screen.getByText('Close')).toBeTruthy()
    })

    // A step's peek card: the tip its focus opens.
    const peek = async (step: string) => {
      const cell = screen.getByRole('button', { name: step })
      fireEvent.focus(cell)
      const text = (await screen.findByRole('tooltip')).textContent
      fireEvent.blur(cell)
      await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
      return text
    }

    it('tips a skipped cell with the reason and keeps the plain line for a step the spec left out', async () => {
      const cells = route(['review', 'skipped'], ['make', 'skipped'])
      renderPart(partOf({ route: cells, extra: { skips: { review: 'covered by CI' } } }))
      expect(await peek('review')).toBe('skipped by you: covered by CI')
      expect(await peek('make')).toBe('no make step for this part')
    })

    it('tips a ci by its newest run: the skip while that run is the skipped one, the normal line after a real run', async () => {
      const ci = (id: number, result: string) => ({
        id,
        item: 5,
        attempt: 1,
        step: 'ci',
        round: 1,
        role: 'patrol',
        started: id,
        ended: id + 1,
        result,
        output: {},
      })
      const extra = { skips: { ci: 'flaky pipeline' } }
      const cells = route(['ci', 'done'])
      const { unmount } = renderPart(partOf({ route: cells, extra, steps: [ci(3, 'skipped')] }))
      expect(await peek('ci')).toBe('skipped by you: flaky pipeline')
      unmount()
      renderPart(partOf({ route: cells, extra, steps: [ci(3, 'skipped'), ci(5, 'passed')] }))
      expect(await peek('ci')).not.toMatch(/skipped by you/)
    })
  })

  it('has no Stop while a step patrol runs itself is open, and no step at all', () => {
    const steps = [{ id: 1, item: 5, attempt: 1, step: 'ship', round: 1, role: 'patrol', started: 2, output: {} }]
    const { unmount } = renderPart(partOf({ steps }))
    expect(screen.queryByRole('button', { name: /Stop/ })).toBeNull()
    expect(screen.queryByRole('button', { name: 'More' })).not.toBeNull()
    unmount()
    renderPart(partOf({ steps: [] }))
    expect(screen.queryByRole('button', { name: /Stop/ })).toBeNull()
  })

  describe('MR', () => {
    const url = 'https://git/pay/-/merge_requests/7'
    const row = {
      key: 'K-1',
      tone: 'work',
      pipeline_url: '',
      sha: 'abc',
      can: {},
      name: '!7 pay',
      url,
      title: 'Pay change',
      badge: 'review',
      approvals: 0,
      threads: 0,
      behind: 0,
      draft: false,
    } as const

    it('links !N to GitLab in a new tab, with the row status beside it', async () => {
      useBoard()?.mrs.push(row)
      renderPart(partOf({ mr: url }))
      await screen.findByRole('link', { name: '!7' })
      const block = document.getElementById('text-mr') ?? document.body
      const link = within(block).getByRole('link', { name: '!7' })
      expect(link.getAttribute('href')).toBe(url)
      expect(link.getAttribute('target')).toBe('_blank')
      expect(link.getAttribute('rel')).toBe('noopener noreferrer')
      expect(within(block).getByText('waits for review')).toBeTruthy()
    })

    it('shows the link alone when the board has no row for the MR', async () => {
      renderPart(partOf({ mr: url }))
      expect(await screen.findByRole('link', { name: '!7' })).toBeTruthy()
      expect(screen.queryByText('waits for review')).toBeNull()
    })

    it('shows no MR link on a part without an MR', () => {
      useBoard()?.mrs.push(row)
      renderPart(partOf({}))
      expect(screen.queryByRole('link', { name: /^!/ })).toBeNull()
      expect(screen.queryByText('waits for review')).toBeNull()
    })
  })
})

describe('the wide chains’ worktree lines', () => {
  it('carry the more-menu with Terminal and a confirmed Remove worktree', async () => {
    detail.trees.push({ dir: 'pay', branch: 'K-1', adds: 3, dels: 1 })
    const t = useBoard()?.groups[0]?.tasks[0]
    render(<TaskWide t={t} taskKey="K-1" detail={detail} sessions={[]} tab="changes" total={0} />)
    const row = document.querySelector<HTMLElement>('[data-chain="pay"]') ?? document.body
    fireEvent.pointerDown(within(row).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(await screen.findByText('Terminal in this worktree')).toBeTruthy()
    fireEvent.click(await screen.findByText('Remove worktree'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(await screen.findByLabelText(/^Remove worktree: .*Uncommitted edits are lost/))
    expect(runMock).toHaveBeenCalledWith('worktree-remove', { task: 'K-1', repo: 'pay', branch: 'K-1' })
  })
})
