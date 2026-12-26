import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, dropLocks, PanelContext, useBoard } from '../../sdk'
import { cardBanter, newest, partNow, testBoard } from '../../sdk/testing'
import { PartCard } from './part-card'

import type { BanterEntry, DocVersion, FeedComment, ItemView, ReadWindow, SessionRow, TaskDetail } from '../../sdk'

// `surface` is the real FeatureSurface, which the SDK does not export.
const hold = vi.hoisted((): { sessions: SessionRow[]; surface?: import('react').Context<string | undefined> } => ({
  sessions: [],
}))

const setFold = vi.hoisted(() => vi.fn())

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true), setFold }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let base: ReturnType<typeof testBoard> | undefined
  const live = () => {
    const b = (base ??= testBoard())
    return hold.sessions.length ? { ...b, sessions: hold.sessions } : b
  }
  hold.surface = real.FeatureSurface
  return { ...real, useBoard: live, useLoadedBoard: live }
})

const api = vi.hoisted(() => ({
  run: vi.fn((_cmd: string, _arg?: string, _extra?: object) => Promise.resolve(true)),
  commentIssue: vi.fn((_id: number, _text: string, _files?: File[]) => Promise.resolve(true)),
  answerAsk: vi.fn((_ask: number, _key: string, _text: string, _files?: File[]) => Promise.resolve(true)),
  postReplies: vi.fn(
    (_id: number, _rows: { thread: string; body: string; open: boolean; skip: boolean }[], _answer: string) =>
      Promise.resolve(true),
  ),
  shipPart: vi.fn((..._args: [number, string[], string, number[], number[], File[]?, object?]) =>
    Promise.resolve(true),
  ),
  getItemDocs: vi.fn((_id: number, _kind: string, _signal?: AbortSignal) => Promise.resolve<DocVersion[]>([])),
}))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const detail = { key: 'K-1', card: '', files: [], journal: [], trees: [] } as unknown as TaskDetail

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

const renderPart = (part: ItemView, parts: ItemView[] = [part], read: ReadWindow = cardBanter(part)) =>
  render(<PartCard taskKey="K-1" id="5" part={part} parts={parts} detail={detail} read={read} />)

const entry = (kind: string, id: number, ts: number): BanterEntry => ({ key: `${kind}:${id}`, ts, kind, id })

const said = (id: number, ts: number, text: string, over: Partial<FeedComment> = {}): FeedComment => ({
  id,
  ts,
  who: 'user',
  kind: 'comment',
  text,
  ...over,
})

// The banter route answering the entries in one window, newest first.
const readOf =
  (...entries: BanterEntry[]): ReadWindow =>
  () =>
    Promise.resolve({ entries: [...entries].sort(newest), total: entries.length, window: 20 })

// n comments at 100.. and the banter route that pages them, newest first, 20 to a page.
function commentsServer(n: number) {
  const comments = Array.from({ length: n }, (_, i) => ({
    id: i + 1,
    item: 5,
    at: 100 + i,
    author: 'user',
    body: 'note ' + (i + 1),
  }))
  const sorted = [...comments].sort((a, b) => b.at - a.at)
  const cursor = (c: (typeof comments)[number]) => `${c.at}:comment:${c.id}`
  const read = vi.fn<ReadWindow>((before: string) => {
    const from = before ? sorted.findIndex(c => cursor(c) === before) + 1 : 0
    const page = sorted.slice(from, from + 20)
    const entries = page.map((c): BanterEntry => ({
      ...entry('comment', c.id, c.at),
      comment: c,
      row: said(c.id, c.at, c.body),
    }))
    return Promise.resolve({ entries, total: n, before: from + 20 < n ? cursor(page[19]) : undefined, window: 20 })
  })
  return { comments, read }
}

// The head's first line: the crumbs and lead, the buttons and `⋯`.
const line1 = () => {
  const el = document.querySelector('h1')?.previousElementSibling
  if (!(el instanceof HTMLElement)) throw new Error('no head line')
  return el
}

const notes = () => new File(['# notes'], 'notes.md', { type: 'text/markdown' })

const drop = (box: HTMLElement, file: File) =>
  fireEvent.drop(box, { dataTransfer: { types: ['Files'], files: [file] } })

beforeEach(() => {
  localStorage.clear()
  hold.sessions = []
  api.run.mockClear()
  api.commentIssue.mockClear()
  api.answerAsk.mockClear()
  api.postReplies.mockClear()
  api.shipPart.mockClear()
  api.getItemDocs.mockReset()
  api.getItemDocs.mockRejectedValue(new Error('offline'))
})
afterEach(cleanup)
afterEach(() => dropLocks(''))

describe('the part card ask', () => {
  it('draws in the panel', () => {
    const part = partOf({ state: 'asking', asks: [{ id: 9, question: 'Which way?', options: [] }] })
    render(<PartCard taskKey="K-1" id="5" part={part} parts={[part]} detail={detail} read={cardBanter(part)} />)
    expect(screen.getByText('Which way?')).toBeTruthy()
  })
})

describe('the part card Banter', () => {
  it('has no Write to box on a working part and keeps its comments and events', async () => {
    const comments = [{ id: 1, item: 5, at: 10, author: 'user', body: 'see the log' }]
    const events = [{ seq: 1, at: 12, actor: 'patrol', kind: 'item.retried', payload: { step: 'checks' } }]
    const read = readOf(
      { ...entry('comment', 1, 10), row: said(1, 10, 'see the log') },
      { ...entry('event', 1, 12), line: { ts: 12, who: 'patrol', what: 'reran', text: 'checks' } },
    )
    renderPart(partOf({ comments, events }), undefined, read)
    expect(await screen.findByText('see the log')).toBeTruthy()
    expect(screen.queryByLabelText(/^Write to/)).toBeNull()
    expect(screen.getByText('reran')).toBeTruthy()
    expect(screen.getByText('checks')).toBeTruthy()
  })

  it('draws the issue rows: a comment’s kind label and an event’s note', async () => {
    const comments = [{ id: 1, item: 5, at: 10, author: 'patrol', body: 'new card', kind: 'rewrote' }]
    const events = [{ seq: 2, at: 12, actor: 'patrol', kind: 'item.state', payload: { from: 'asking', to: 'working' } }]
    const read = readOf(
      { ...entry('comment', 1, 10), row: said(1, 10, 'new card', { who: 'patrol', kind: 'rewrote' }) },
      { ...entry('event', 2, 12), line: { ts: 12, who: 'patrol', what: 'back to work', note: 'asking → working' } },
    )
    renderPart(partOf({ comments, events }), undefined, read)
    expect(await screen.findByText('rewrote the card')).toBeTruthy()
    expect(screen.getByText('(asking → working)')).toBeTruthy()
  })

  it('windows the part banter and reads the next page on Show more', async () => {
    const { comments, read } = commentsServer(25)
    renderPart(partOf({ comments }), undefined, read)
    expect(await screen.findByText('note 25')).toBeTruthy()
    expect(screen.queryByText('note 5')).toBeNull()
    expect(screen.getByRole('button', { name: 'Show more 5' })).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Show more 5' }))
    expect(await screen.findByText('note 1')).toBeTruthy()
    expect(read).toHaveBeenLastCalledWith('105:comment:6', expect.any(AbortSignal))
    expect(screen.queryByRole('button', { name: /Show more/ })).toBeNull()
  })

  it('shows the files of a comment and of an answer under them', async () => {
    const asks = [
      {
        id: 9,
        item: 5,
        at: 5,
        question: 'Ship?',
        options: [{ key: 'Rework', label: 'rework', action: 'rework' }],
        answered: 20,
        answer_key: 'Rework',
        answer_text: 'fix it',
      },
    ]
    const comments = [{ id: 1, item: 5, at: 10, author: 'user', body: 'see the log' }]
    const artifacts = [
      { id: 3, item: 5, comment: 1, kind: 'doc', path: '/w/log.txt', label: 'log.txt', at: 10 },
      { id: 4, item: 5, ask: 9, kind: 'shot', path: '/w/1-s.png', label: 's.png', at: 20 },
    ]
    const read = readOf(
      { ...entry('ask', 9, 5), row: said(4_000_009, 5, 'Ship?\nrework', { who: 'foreman', kind: 'asked' }) },
      {
        ...entry('comment', 1, 10),
        row: said(1, 10, 'see the log', {
          files: [{ kind: 'doc', url: '/patrol/api/issue/5/file/3', name: 'log.txt' }],
        }),
      },
      {
        ...entry('ask-reply', 9, 20),
        row: said(2_000_009, 20, 'Rework — rework · waited 15s\nfix it', {
          kind: 'answered',
          files: [{ kind: 'image', url: '/patrol/api/issue/5/file/4', name: 'You · Screenshot 1' }],
        }),
      },
    )
    renderPart(partOf({ asks, comments, artifacts }), undefined, read)
    expect(await screen.findByTitle('log.txt')).toBeTruthy()
    const shot = screen.getByTitle('You · Screenshot 1')
    expect(shot.querySelector('img')?.getAttribute('src')).toBe('/patrol/api/issue/5/file/4')
    fireEvent.click(shot)
    expect(screen.getByRole('dialog', { name: 'You · Screenshot 1' })).toBeTruthy()
  })
})

describe('the part card Spec', () => {
  const spec = { items: ['Retry the poster'], done_when: ['It settles once'] }

  it('is a text block of the Banter with its items and done-when lines, no box', async () => {
    renderPart(partOf({ docs: { spec } }))
    expect(await screen.findByText('Retry the poster')).toBeTruthy()
    expect(screen.getByText('It settles once')).toBeTruthy()
    expect(document.getElementById('text-spec')?.closest('#part-talk')).not.toBeNull()
    expect(screen.queryByText('Scope')).toBeNull()
    expect(screen.queryByRole('button', { name: /done when/i })).toBeNull()
  })

  it('a Spec link reads pages until the Spec is held', async () => {
    api.getItemDocs.mockImplementation((_id, kind) =>
      Promise.resolve<DocVersion[]>(kind === 'spec' ? [{ version: 1, at: 5, actor: 'planner', body: spec }] : []),
    )
    const { comments, read } = commentsServer(25)
    renderPart(partOf({ comments, docs: { spec } }), undefined, read)
    expect(await screen.findByText('note 25')).toBeTruthy()
    expect(document.getElementById('text-spec')).toBeNull()
    cleanup()
    read.mockClear()

    location.hash = '#/tasks/K-1/part/5#text-spec'
    renderPart(partOf({ comments, docs: { spec } }), undefined, read)
    await waitFor(() => expect(document.getElementById('text-spec')).not.toBeNull())
    expect(read).toHaveBeenCalledTimes(2)
    expect(screen.getByText('note 1')).toBeTruthy()
    location.hash = ''
  })

  it('a Spec link unfolds the Banter', async () => {
    setFold.mockClear()
    location.hash = '#/tasks/K-1/part/5#text-spec'
    renderPart(partOf({ docs: { spec } }))
    await waitFor(() => expect(setFold).toHaveBeenCalledWith('part-talk', true))
    location.hash = ''
  })

  it('in the panel a tap on the chain’s worktree line opens Changes in Bridge', () => {
    detail.trees.push({ dir: '/r/core', branch: 'K-1', adds: 1, dels: 0 })
    try {
      renderPart(partOf({ docs: {} }))
      const chain = within(document.getElementById('t-chains') ?? document.body)
      fireEvent.click(chain.getByTitle('Diff (opens in Bridge)'))
      expect(api.run).toHaveBeenCalledWith('bridge', { route: 'task/K-1/part/5%23part-diff' })
    } finally {
      detail.trees.length = 0
    }
  })

  it('on a full phone the chain’s worktree line has no Diff button', () => {
    detail.trees.push({ dir: '/r/core', branch: 'K-1', adds: 1, dels: 0 })
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-transport', 'serve'],
      ['patrol-token', 'tok'],
    ].map(([name, content]) => Object.assign(document.createElement('meta'), { name, content }))
    document.head.append(...metas)
    try {
      renderPart(partOf({ docs: {} }))
      const chain = within(document.getElementById('t-chains') ?? document.body)
      expect(chain.queryByRole('button', { name: /^Diff/ })).toBeNull()
    } finally {
      metas.forEach(m => m.remove())
      detail.trees.length = 0
    }
  })

  it('in the wide tab a tap on the chain’s worktree line unfolds and flashes Changes', async () => {
    setFold.mockClear()
    location.hash = '#/tasks/K-1/part/5'
    detail.trees.push({ dir: '/r/core', branch: 'K-1', adds: 1, dels: 0 })
    try {
      const part = partOf({ docs: {} })
      render(
        <PanelContext.Provider value={false}>
          <PartCard taskKey="K-1" id="5" part={part} parts={[part]} detail={detail} read={cardBanter(part)} />
        </PanelContext.Provider>,
      )
      const tap = () => fireEvent.click(within(document.getElementById('t-chains') ?? document.body).getByTitle('Diff'))
      const diff = () => document.getElementById('part-diff')
      tap()
      expect(location.hash).toBe('#/tasks/K-1/part/5')
      expect(setFold).toHaveBeenCalledWith('part-diff', true)
      await waitFor(() => expect(diff()?.hasAttribute('data-flash')).toBe(true))
      diff()?.removeAttribute('data-flash')
      setFold.mockClear()
      history.replaceState(history.state, '', '#/tasks/K-1/part/5#part-diff')
      tap()
      expect(setFold).toHaveBeenCalledWith('part-diff', true)
      await waitFor(() => expect(diff()?.hasAttribute('data-flash')).toBe(true))
    } finally {
      detail.trees.length = 0
      location.hash = ''
    }
  })

  it('has no block and no link on a part without a spec', () => {
    renderPart(partOf({ docs: {} }))
    expect(document.getElementById('text-spec')).toBeNull()
    expect(screen.queryByRole('navigation', { name: 'Texts' })).toBeNull()
  })
})

describe('the part card test checks', () => {
  const spec = { items: ['Add the column'], done_when: ['It migrates'] }

  it('lists the test checks of the spec only when it sets them', async () => {
    renderPart(partOf({ docs: { spec: { ...spec, test: ['POST /apps answers 201', 'the migration ran'] } } }))
    expect(await screen.findByText('Test')).toBeTruthy()
    expect(screen.getByText('POST /apps answers 201')).toBeTruthy()
    expect(screen.getByText('the migration ran')).toBeTruthy()
    cleanup()
    renderPart(partOf({ docs: { spec } }))
    expect(await screen.findByText('Add the column')).toBeTruthy()
    expect(screen.queryByText('Test')).toBeNull()
  })

  it('lists the checks of a spec stored with dev_env', async () => {
    renderPart(partOf({ docs: { spec: { ...spec, dev_env: ['POST /apps answers 201', 'the migration ran'] } } }))
    expect(await screen.findByText('Test')).toBeTruthy()
    expect(screen.getByText('POST /apps answers 201')).toBeTruthy()
    expect(screen.getByText('the migration ran')).toBeTruthy()
  })

  it('shows what each check sent and got, and the files put back', () => {
    const step = {
      id: 7,
      item: 5,
      attempt: 1,
      step: 'test',
      round: 1,
      role: 'tester',
      started: 3,
      ended: 9,
      result: 'failed',
      output: {
        checks: [
          { check: 'POST /apps answers 201', sent: 'POST /apps {}', got: '500 secret_id is null', verdict: 'failed' },
          { check: 'the migration ran', sent: 'devkube deploy', got: 'rolled out', verdict: 'passed' },
        ],
        reverted: ['values.yaml'],
      },
    }
    renderPart(partOf({ steps: [step] }))
    expect(screen.getByText('Test')).toBeTruthy()
    expect(screen.getByText('POST /apps answers 201')).toBeTruthy()
    expect(screen.getByText(/500 secret_id is null/)).toBeTruthy()
    expect(screen.getByText(/rolled out/)).toBeTruthy()
    expect(screen.getByText('values.yaml')).toBeTruthy()
  })

  it('has no box for a part that never ran the step', () => {
    renderPart(partOf({}))
    expect(screen.queryByText('Test')).toBeNull()
  })
})

describe('the part card devkube wait', () => {
  it('names who holds the namespace as patrol’s own wait', () => {
    const part = partOf({
      state: 'waiting',
      waiting: { reason: 'devkube', ref: 'K-2 holds core · queue 1' },
      name: 'poster',
    })
    renderPart(part)
    expect(screen.queryByText('Resume')).toBeNull()
    expect(partNow(part)).toBe('poster waits · K-2 holds core · queue 1')
  })
})

describe('the part card feature wait', () => {
  it('shows the feature as patrol’s own wait, with no Resume', () => {
    renderPart(partOf({ state: 'waiting', waiting: { reason: 'feature', ref: 'kind' }, name: 'poster' }))
    expect(screen.getAllByText('waits · kind').length).toBeGreaterThan(0)
    expect(screen.queryByText('Resume')).toBeNull()
    expect(partNow(partOf({ state: 'waiting', waiting: { reason: 'feature', ref: 'docker' }, name: 'poster' }))).toBe(
      'poster waits · docker',
    )
  })
})

describe('the part card stored decision', () => {
  const reason = 'the code step waits for docker to be ready'
  const at = Math.floor(Date.now() / 1000) - 600
  const ended = [
    { id: 1, item: 5, attempt: 1, step: 'plan', round: 1, role: 'architect', started: 2, ended: 3, output: {} },
  ]

  const waiting = () => partOf({ state: 'waiting', steps: ended, decided: { step: 'code', reason, at } })

  it('says in the hero act line why a waiting part waits and since when', () => {
    renderPart(waiting())
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    expect(screen.getAllByText(reason)).toHaveLength(1)
  })

  it('says it once in the hero act line in Bridge too', () => {
    render(
      <PanelContext.Provider value={false}>
        <PartCard taskKey="K-1" id="5" part={waiting()} parts={[]} detail={detail} />
      </PanelContext.Provider>,
    )
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    expect(screen.getAllByText(reason)).toHaveLength(1)
  })

  const usersMove: [string, Partial<ItemView>][] = [
    ['an asking part', { state: 'asking', steps: ended }],
    [
      'a part waiting for the user',
      { state: 'waiting', steps: ended, waiting: { reason: 'user_action', ref: 'apply' } },
    ],
  ]

  it.each(usersMove)('keeps the act line of %s and shows no reason', (_, over) => {
    const act = () => document.querySelector('[data-hero] [data-act]')?.textContent
    const { unmount } = renderPart(partOf(over))
    const before = act()
    unmount()
    renderPart(partOf({ ...over, decided: { step: 'ship', reason, at } }))
    expect(act()).toBe(before)
    expect(screen.queryByText(reason, { exact: false })).toBeNull()
    cleanup()
    render(
      <PanelContext.Provider value={false}>
        <PartCard
          taskKey="K-1"
          id="5"
          part={partOf({ ...over, decided: { step: 'ship', reason, at } })}
          parts={[]}
          detail={detail}
        />
      </PanelContext.Provider>,
    )
    expect(screen.queryByText(reason, { exact: false })).toBeNull()
  })

  it('hides it while a step runs', () => {
    renderPart(partOf({ decided: { step: 'code', reason, at } }))
    expect(screen.queryByText(reason, { exact: false })).toBeNull()
  })
})

describe('the part card ask', () => {
  const asking = () =>
    partOf({
      state: 'asking',
      asks: [
        {
          id: 9,
          item: 5,
          at: 5,
          question: 'Ship it?',
          options: [
            { key: 'Rework', label: 'rework', action: 'rework' },
            { key: 'Reply', label: 'reply', action: 'reply' },
          ],
        },
      ],
    })

  it('answers with an option, its text and a dropped file', async () => {
    renderPart(asking())
    const box = screen.getByLabelText('What to change')
    const file = notes()
    drop(box, file)
    await screen.findByText('notes.md')
    fireEvent.change(box, { target: { value: ' fix it ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Rework' }))
    await waitFor(() => expect(api.answerAsk).toHaveBeenCalledWith(9, 'Rework', 'fix it', [file]))
    await waitFor(() => expect(box).toHaveProperty('readOnly', true))
    expect(box).toHaveProperty('value', ' fix it ')
  })

  it('holds the reply option until there is text', () => {
    renderPart(asking())
    expect(screen.getByRole('button', { name: /^Reply/ }).getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(screen.getByLabelText('What to change'), { target: { value: 'why' } })
    expect(screen.getByRole('button', { name: 'Reply' }).getAttribute('aria-disabled')).toBeNull()
  })

  it('offers no Ship, Done or Land while a pending design amends the part', () => {
    const shipping = partOf({
      state: 'asking',
      asks: [
        {
          id: 9,
          item: 5,
          at: 5,
          question: 'Ship it?',
          options: [
            { key: 'Ship', label: 'ship', action: 'ship' },
            { key: 'Done', label: 'done', action: 'done' },
            { key: 'Land', label: 'land', action: 'land' },
            { key: 'Rework', label: 'rework', action: 'rework' },
          ],
        },
      ],
    })
    const part = (design?: { amend: number[] }) =>
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      ({ ...detail, design }) as unknown as TaskDetail
    const { unmount } = render(<PartCard taskKey="K-1" id="5" part={shipping} parts={[shipping]} detail={part()} />)
    expect(screen.getByRole('button', { name: /Ship/ })).toBeTruthy()
    unmount()

    render(<PartCard taskKey="K-1" id="5" part={shipping} parts={[shipping]} detail={part({ amend: [5] })} />)
    expect(screen.queryByRole('button', { name: /Ship/ })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Land' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Rework' })).toBeTruthy()
    expect(
      screen.getByText(
        'Ship, Done and Land are hidden while the pending design amends this part; they return if the design is dropped, and approving it reruns the part.',
      ),
    ).toBeTruthy()
  })

  it('names no held button when the amended ask holds none', () => {
    const part = asking()
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const amended = { ...detail, design: { amend: [5] } } as unknown as TaskDetail
    render(<PartCard taskKey="K-1" id="5" part={part} parts={[part]} detail={amended} />)
    expect(screen.getByText('The pending design amends this part; approving it reruns the part.')).toBeTruthy()
    expect(screen.queryByText(/hidden/)).toBeNull()
  })
})

describe('the part card Ship form', () => {
  const findings = [
    { severity: 'should', path: 'a.go', line: 4, text: 'The budget is read twice.' },
    { severity: 'nit', path: 'b.go', line: 9, text: 'The helper name hides its wait.' },
  ]
  const shipping = () =>
    partOf({
      state: 'asking',
      steps: [
        { id: 1, item: 5, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 2, output: { findings } },
      ],
      asks: [
        {
          id: 9,
          item: 5,
          at: 5,
          question: 'Ship the MR?',
          findings,
          options: [
            { key: 'Ship', label: 'ship', action: 'ship' },
            { key: 'Rework', label: 'rework', action: 'reply' },
            { key: 'Drop', label: 'drop', action: 'drop' },
          ],
        },
      ],
    })

  it('lists the findings above the question, each with severity and place, under no Findings heading', () => {
    renderPart(shipping())
    const text = document.body.textContent ?? ''
    expect(text.indexOf('a.go:4')).toBeGreaterThan(-1)
    expect(text.indexOf('b.go:9')).toBeGreaterThan(-1)
    expect(text.indexOf('should')).toBeLessThan(text.indexOf('Ship the MR?'))
    expect(text.indexOf('a.go:4')).toBeLessThan(text.indexOf('Ship the MR?'))
    expect(screen.getAllByText('should').length).toBeGreaterThan(0)
    expect(screen.getAllByText('nit').length).toBeGreaterThan(0)
    expect(screen.queryByText('Findings')).toBeNull()
  })

  it('is one form: no separate Rework box under the findings, one Rework or Ship button, one Drop', () => {
    renderPart(shipping())
    expect(screen.queryByLabelText('What to change')).toBeNull()
    expect(screen.getAllByLabelText('Comment to the coder')).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: /^(Ship|Rework)/ })).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: 'Drop' })).toHaveLength(1)
  })

  it('ships with nothing picked, the findings accepted', async () => {
    renderPart(shipping())
    const ship = screen.getByRole('button', { name: /^Ship/ })
    expect(ship.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(ship)
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], '', [], [], []))
  })

  it('keeps the MR a draft by the switch, set as the last ship left it and gone once ready', async () => {
    const part = shipping()
    renderPart({ ...part, extra: { ...part.extra, keep_draft: true } })
    const keep = screen.getByRole('switch', { name: 'Keep draft' })
    expect(keep.getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: /^Ship/ }))
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], '', [], [], [], {}, true))

    cleanup()
    api.shipPart.mockClear()
    renderPart({ ...part, asks: part.asks?.map(a => ({ ...a, id: a.id + 1 })) })
    expect(screen.getByRole('switch', { name: 'Keep draft' }).getAttribute('aria-checked')).toBe('false')
    fireEvent.click(screen.getByRole('switch', { name: 'Keep draft' }))
    fireEvent.click(screen.getByRole('button', { name: /^Ship/ }))
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], '', [], [], [], {}, true))

    cleanup()
    renderPart({ ...part, extra: { ...part.extra, ready: true } })
    expect(screen.queryByRole('switch', { name: 'Keep draft' })).toBeNull()
  })

  it('turns into Rework as soon as one finding is picked fix', async () => {
    renderPart(shipping())
    fireEvent.click(screen.getByRole('button', { name: 'Fix finding 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Accept finding 2' }))
    expect(screen.queryByRole('button', { name: /^Ship/ })).toBeNull()
    expect(screen.getByText('1 to fix · 1 accepted')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /^Rework/ }))
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], '', [0], [1], []))
  })

  it('turns into Rework when a comment is written, and sends it with the fix findings', async () => {
    renderPart(shipping())
    fireEvent.click(screen.getByRole('button', { name: 'Fix finding 1' }))
    fireEvent.change(screen.getByLabelText('Comment to the coder'), { target: { value: ' also a test ' } })
    fireEvent.click(screen.getByRole('button', { name: /^Rework/ }))
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], 'also a test', [0], [], []))
  })

  it('reworks on the comment alone', async () => {
    renderPart(shipping())
    fireEvent.change(screen.getByLabelText('Comment to the coder'), { target: { value: 'rename it' } })
    expect(screen.queryByRole('button', { name: /^Ship/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /^Rework/ }))
    await waitFor(() => expect(api.shipPart).toHaveBeenCalledWith(5, [], 'rename it', [], [], []))
  })

  it('sends only the edited MR texts and holds Ship on a blank or overlong title', async () => {
    const draft = {
      id: 2,
      item: 5,
      attempt: 1,
      step: 'draft',
      round: 1,
      role: 'editor',
      started: 3,
      ended: 4,
      result: 'done',
      output: { subject: 'Add api', description: '- adds it' },
    }
    renderPart({ ...shipping(), steps: [draft] })
    fireEvent.click(screen.getByRole('button', { name: 'MR title and description' }))
    const title = screen.getByLabelText('MR title')
    for (const [value, why] of [
      [' ', 'The title is empty'],
      ['x'.repeat(73), 'The title is over 72 characters'],
    ]) {
      fireEvent.change(title, { target: { value } })
      expect(screen.getByText(why, { selector: 'p' })).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: /^Ship/ }))
    }
    expect(api.shipPart).not.toHaveBeenCalled()

    fireEvent.change(title, { target: { value: 'My title' } })
    fireEvent.change(screen.getByLabelText('MR description'), { target: { value: '' } })
    expect(screen.queryByText(/is empty/, { selector: 'p' })).toBeNull()
    // A new ask on the same draft, as after Later and Resume, keeps the edits.
    cleanup()
    const part = shipping()
    renderPart({ ...part, asks: part.asks?.map(a => ({ ...a, id: a.id + 1 })), steps: [draft] })
    expect(screen.getByLabelText<HTMLInputElement>('MR title').value).toBe('My title')
    fireEvent.click(screen.getByRole('button', { name: /^Ship/ }))
    await waitFor(() =>
      expect(api.shipPart).toHaveBeenCalledWith(5, [], '', [], [], [], { subject: 'My title', description: '' }),
    )
  })

  it('shows no older description once the newest MR texts have none', () => {
    const draft = {
      id: 2,
      item: 5,
      attempt: 1,
      step: 'draft',
      round: 1,
      role: 'editor',
      started: 3,
      ended: 4,
      result: 'done',
      output: { subject: 'Add api', description: '- adds it' },
    }
    renderPart({ ...shipping(), steps: [draft, { ...draft, id: 3, output: { subject: 'Add api' } }] })
    expect(document.getElementById('text-draft')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'MR title and description' }))
    expect(screen.getByLabelText<HTMLTextAreaElement>('MR description').value).toBe('')
  })

  it('drops the part from the Ship form after a confirm', async () => {
    renderPart(shipping())
    const drop = screen.getByRole('button', { name: 'Drop' })
    fireEvent.click(drop)
    fireEvent.click(await screen.findByRole('button', { name: /^Confirm: / }))
    await waitFor(() => expect(api.answerAsk).toHaveBeenCalledWith(9, 'Drop', ''))
  })
})

describe('the part card Ship tap', () => {
  afterEach(() => {
    const b = useBoard()
    if (b) b.commands = []
  })

  it('shows the reason of a failed ship beside the Ship tap', () => {
    const b = useBoard()
    if (b)
      b.commands = [{ cmd: 'ship', target: '5', state: 'failed', error: 'asks to fix or accept each finding', ts: 1 }]
    renderPart(
      partOf({
        state: 'asking',
        asks: [
          {
            id: 9,
            item: 5,
            at: 5,
            question: 'Ship the MR?',
            options: [{ key: 'Ship', label: 'ship', action: 'ship' }],
          },
        ],
      }),
    )
    expect(screen.getByRole('alert').textContent).toContain('ship failed: asks to fix or accept each finding')
    expect(screen.getByRole('button', { name: /^Ship/ })).toBeTruthy()
  })
})

describe('the part card Post form', () => {
  const posting = () =>
    partOf({
      state: 'asking',
      asks: [
        {
          id: 9,
          item: 5,
          at: 5,
          question: 'Post the answers to the review threads of !7?',
          options: [{ key: 'Post', label: 'post', action: 'post' }],
        },
      ],
      steps: [
        {
          id: 2,
          item: 5,
          attempt: 1,
          step: 'draft',
          round: 1,
          role: 'editor',
          started: 3,
          ended: 4,
          output: {
            replies: [
              { thread: 'd1', body: 'Capped at 5 attempts.' },
              { thread: 'd2', body: 'Renamed.' },
              { thread: 'd3', body: 'Only the last one.', open: true, skip: true },
            ],
          },
        },
      ],
      docs: {
        threads: {
          threads: [
            { id: 'd1', fix: true, note: 'Why retry forever?', path: 'lesson/retry.go', line: 42, author: 'anna' },
            { id: 'd2', note: 'rename sum to total', author: 'otto' },
            {
              id: 'd3',
              question: true,
              note: 'Keep failed attempts?',
              path: 'lesson/lesson.go',
              line: 7,
              author: 'anna',
            },
          ],
        },
      },
    })

  it('has one row per thread, a question off by default', () => {
    renderPart(posting())
    expect(screen.getByLabelText('Reply to #1')).toHaveProperty('value', 'Capped at 5 attempts.')
    expect(screen.getByLabelText('Reply to #2')).toHaveProperty('value', 'Renamed.')
    expect(screen.getByLabelText('Reply to #3')).toHaveProperty('value', 'Only the last one.')
    expect(screen.queryByLabelText('Resolve #3')).toBeNull()
    expect(screen.getByRole('button', { name: 'Reply #3' })).toBeTruthy()
    expect(screen.getByLabelText('Resolve #1')).toHaveProperty('checked', true)
    expect(screen.getByLabelText('Resolve #2')).toHaveProperty('checked', true)
    expect(screen.getByText('Why retry forever?')).toBeTruthy()
    expect(screen.getByText('rename sum to total')).toBeTruthy()
    expect(screen.getByText('Keep failed attempts?')).toBeTruthy()
    expect(screen.getByLabelText(/questions$/)).toBeTruthy()
    expect(screen.getByRole('button', { name: /Post 2/ })).toBeTruthy()
  })

  it('names each thread by its place and author, never its discussion id', () => {
    renderPart(posting())
    const place = screen.getByText('lesson/retry.go:42')
    expect(place.getAttribute('title')).toBe('lesson/retry.go:42')
    expect(place.parentElement?.textContent).toBe('#1lesson/retry.go:42@anna')
    expect(screen.getByText('lesson/lesson.go:7').parentElement?.textContent).toBe('#3lesson/lesson.go:7@anna')
    expect(screen.getByText('@otto').parentElement?.textContent).toBe('#2@otto')
    expect(screen.queryByTitle(/^d\d$/)).toBeNull()
    expect(screen.queryByText(/^d\d$/)).toBeNull()
  })

  it('sends edits, unchecks and skips with the answer', async () => {
    renderPart(posting())
    fireEvent.change(screen.getByLabelText('Reply to #1'), { target: { value: 'Capped at 5.' } })
    fireEvent.click(screen.getByLabelText('Resolve #1'))
    fireEvent.click(screen.getByRole('button', { name: 'Skip #2' }))
    expect(screen.queryByLabelText('Reply to #2')).toBeNull()
    fireEvent.change(screen.getByLabelText(/questions$/), { target: { value: ' only the last ' } })
    const kept = () => localStorage.getItem('patrol:draft:part:5:replies:2')
    expect(kept()).toContain('Capped at 5.')
    fireEvent.click(screen.getByRole('button', { name: /Post 1/ }))
    await waitFor(() =>
      expect(api.postReplies).toHaveBeenCalledWith(
        5,
        [
          { thread: 'd1', body: 'Capped at 5.', open: true, skip: false },
          { thread: 'd2', body: 'Renamed.', open: false, skip: true },
          { thread: 'd3', body: 'Only the last one.', open: true, skip: true },
        ],
        'only the last',
      ),
    )
    await waitFor(() => expect(kept()).toBeNull())
  })

  it('turns a question reply on by typing', async () => {
    renderPart(posting())
    fireEvent.change(screen.getByLabelText('Reply to #3'), { target: { value: 'Yes.' } })
    expect(screen.getByLabelText('Resolve #3')).toHaveProperty('checked', false)
    fireEvent.click(screen.getByRole('button', { name: /Post 3/ }))
    await waitFor(() =>
      expect(api.postReplies).toHaveBeenCalledWith(
        5,
        expect.arrayContaining([{ thread: 'd3', body: 'Yes.', open: true, skip: false }]),
        '',
      ),
    )
  })

  it('says why a row is skipped and leaves a posted thread alone', async () => {
    const part = posting()
    const [draft] = part.steps ?? []
    if (!draft) throw new Error('no draft step')
    const replies = [
      { thread: 'd1', body: 'Capped at 5 attempts.' },
      { thread: 'd2', body: '', skip: true },
    ]
    const post = { ...draft, id: 3, step: 'post', output: { replies: replies.slice(0, 1) } }
    renderPart({ ...part, steps: [{ ...draft, output: { replies } }, post] })
    expect(screen.getByText('reply posted')).toBeTruthy()
    expect(screen.queryByText(/Waits for you:/)).toBeTruthy()
    expect(screen.queryByLabelText('Reply to #1')).toBeNull()
    expect(screen.getByText('already answered or resolved on the MR')).toBeTruthy()
    expect(screen.getByText('no reply · stays open')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /Post 0/ }))
    await waitFor(() =>
      expect(api.postReplies).toHaveBeenCalledWith(5, [{ thread: 'd2', body: '', open: false, skip: true }], ''),
    )
  })

  it('tells a posted or settled question from one that waits', () => {
    const part = posting()
    const [draft] = part.steps ?? []
    if (!draft) throw new Error('no draft step')
    const replies = [{ thread: 'd3', body: '', skip: true }]
    renderPart({ ...part, steps: [{ ...draft, output: { replies } }] })
    expect(screen.getByText('already answered or resolved on the MR')).toBeTruthy()
    expect(screen.queryByText(/Waits for you:/)).toBeNull()
    expect(screen.queryByText('not posted')).toBeNull()
    cleanup()
    const sent = [{ thread: 'd3', body: 'Yes.' }]
    renderPart({ ...part, steps: [{ ...draft, id: 3, step: 'post', output: { replies: sent } }] })
    expect(screen.getByText('reply posted')).toBeTruthy()
    expect(screen.queryByText(/Waits for you:/)).toBeNull()
  })
})

describe('the part card Retry', () => {
  const stepOf = (id: number, name: string, result?: string) => ({
    id,
    item: 5,
    attempt: 1,
    step: name,
    round: 1,
    role: 'patrol',
    started: id,
    ended: result ? id + 1 : undefined,
    result,
    output: {},
  })
  const failed = (extra?: object) => partOf({ steps: [stepOf(1, 'code', 'done'), stepOf(2, 'ship', 'failed')], extra })

  const send = (name: string) =>
    fireEvent.click(within(screen.getByRole('group', { name })).getByRole('button', { name }))

  it('opens no note from Retry, Stop or a menu row under a surface whose feature is not live', async () => {
    const board = testBoard({ features: [{ name: 'tasks', live: false, ready: false, off_by: 'page' }] })
    const route = [
      { step: 'code', status: 'done' },
      { step: 'ship', status: 'current' },
    ]
    const Surface = hold.surface
    if (!Surface) throw new Error('store not mocked')
    const held = (part: ItemView) =>
      render(
        <BoardFixture.Provider value={board}>
          <Surface.Provider value="tasks">
            <PartCard taskKey="K-1" id="5" part={part} parts={[part]} detail={detail} read={cardBanter(part)} />
          </Surface.Provider>
        </BoardFixture.Provider>,
      )
    const press = (name: string | RegExp) => {
      const button = within(line1()).getByRole('button', { name })
      expect(button.getAttribute('aria-disabled')).toBe('true')
      fireEvent.click(button)
    }
    held(failed())
    press('Retry ship')
    expect(screen.queryByRole('group', { name: 'Retry ship' })).toBeNull()
    cleanup()
    held(partOf({ route, steps: [{ ...stepOf(2, 'review'), role: 'reviewer' }] }))
    press('Stop')
    fireEvent.pointerDown(within(line1()).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const row = within(await screen.findByRole('menu')).getByText('Reset to plan')
    expect(row.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(row)
    expect(screen.queryByRole('group', { name: /^(Stop|Reset to plan)$/ })).toBeNull()
  })

  it('sends part-retry for a failed step with no confirm and no comment', async () => {
    renderPart(partOf({ steps: [stepOf(1, 'code', 'done'), stepOf(2, 'team-review', 'lost')] }))
    fireEvent.click(screen.getByRole('button', { name: 'Retry team review' }))
    expect(api.run).not.toHaveBeenCalled()
    send('Retry team review')
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-retry', { id: 5, step: 'team-review' }))
  })

  it('sends the typed comment with part-retry, on Enter too', async () => {
    renderPart(partOf({ steps: [stepOf(1, 'code', 'done'), stepOf(2, 'team-review', 'lost')] }))
    fireEvent.click(screen.getByRole('button', { name: 'Retry team review' }))
    const field = screen.getByLabelText('Comment to retry team review')
    fireEvent.change(field, { target: { value: ' threads fixed ' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() =>
      expect(api.run).toHaveBeenCalledWith('part-retry', { id: 5, step: 'team-review', note: 'threads fixed' }),
    )
  })

  it('shows Retry for a last step that ended blocked', () => {
    renderPart(partOf({ steps: [stepOf(1, 'code', 'done'), stepOf(2, 'test', 'blocked')] }))
    expect(screen.getByRole('button', { name: 'Retry test' })).toBeTruthy()
  })

  it('confirms a ship retry, naming the stored reviewer', async () => {
    renderPart(failed({ reviewer: 'bob' }))
    fireEvent.click(screen.getByRole('button', { name: 'Retry ship' }))
    send('Retry ship')
    expect(api.run).not.toHaveBeenCalled()
    const confirm = screen.getByRole('button', { name: /^Confirm: / })
    expect(confirm.getAttribute('aria-label')).toContain('pushes to the MR')
    expect(confirm.getAttribute('aria-label')).toContain('bob')
    fireEvent.click(confirm)
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-retry', { id: 5, step: 'ship' }))
  })

  it('keeps Retry of another step in the head, and Accept and Retry rollout in the part’s chain', () => {
    const head = () => line1()
    const block = () => document.getElementById('t-chains') ?? document.body
    const { unmount } = renderPart(failed())
    expect(within(head()).getByRole('button', { name: 'Retry ship' })).toBeTruthy()
    expect(document.getElementById('t-chains')).toBeNull()
    unmount()
    renderPart(partOf({ steps: [stepOf(1, 'code', 'done'), stepOf(2, 'rollout', 'failed')] }))
    expect(within(head()).queryByRole('button', { name: /^(Accept|Retry)/ })).toBeNull()
    expect(within(block()).getByRole('button', { name: 'Accept' })).toBeTruthy()
    expect(within(block()).getByRole('button', { name: 'Retry rollout' })).toBeTruthy()
  })

  it('is hidden while a step runs, for a clean step and for a settled part', () => {
    const running = partOf({ steps: [stepOf(2, 'ship', 'failed'), stepOf(3, 'ci')] })
    const { unmount } = renderPart(running)
    expect(screen.queryByRole('button', { name: /^Retry/ })).toBeNull()
    unmount()
    const clean = renderPart(partOf({ steps: [stepOf(2, 'ship', 'pushed')] }))
    expect(screen.queryByRole('button', { name: /^Retry/ })).toBeNull()
    clean.unmount()
    renderPart(partOf({ state: 'wontfix', steps: [stepOf(2, 'ship', 'failed')] }))
    expect(screen.queryByRole('button', { name: /^Retry/ })).toBeNull()
  })
})

describe('the part card plan', () => {
  afterEach(() => {
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollHeight')
  })

  it('holds the whole plan in one fold', async () => {
    localStorage.clear()
    Object.defineProperty(HTMLElement.prototype, 'scrollHeight', { configurable: true, get: () => 500 })
    const plan = {
      cause: 'Why it breaks',
      files: [{ path: 'a.go', change: 'fix it' }],
      tests: [{ name: 'TestA', covers: 'the fix' }],
      not_doing: ['the rest'],
    }
    renderPart(partOf({ docs: { plan } }))
    const fold = (await screen.findByText('TestA', { exact: false })).closest('[data-fold]')
    expect(fold?.textContent).toContain('Why it breaks')
    expect(fold?.textContent).toContain('the rest')
    expect(fold?.getAttribute('data-fold')).toBe('clipped')
    expect(screen.queryByText(/whole plan/)).toBeNull()
    const block = fold?.closest('li')
    if (!block) throw new Error('no plan block')
    fireEvent.click(within(block).getByRole('button', { name: 'Show all' }))
    expect(fold?.getAttribute('data-fold')).toBe('whole')
  })
})

describe('the part card texts', () => {
  const MR = 'https://git.example/g/-/merge_requests/7'
  const v1 = {
    cause: 'The loop never stops',
    files: [{ path: 'retry.go', op: 'change', change: 'loop on the budget' }],
    tests: [{ name: 'TestRetry', covers: 'the budget' }],
  }
  const v2 = { ...v1, cause: 'The budget is read twice' }
  const draft = {
    id: 8,
    item: 5,
    attempt: 1,
    step: 'draft',
    round: 1,
    role: 'editor',
    started: 30,
    ended: 31,
    result: 'done',
    output: { description: 'Retry a poster up to the budget' },
  }
  const docs = (kind: string): DocVersion[] => {
    if (kind === 'spec') {
      const body = { items: ['Retry the poster'], done_when: ['It settles once'] }
      return [{ version: 1, at: 5, actor: 'planner', body }]
    }
    return [
      { version: 1, at: 10, actor: 'architect', body: v1 },
      {
        version: 2,
        at: 20,
        actor: 'architect',
        body: v2,
        changes: [{ field: 'cause', op: 'changed', from: v1.cause, to: v2.cause }],
      },
    ]
  }
  const full = () => {
    api.getItemDocs.mockImplementation((_id, kind) => Promise.resolve(docs(kind)))
    const ship = { ...draft, id: 9, step: 'ship', role: 'patrol', started: 40, ended: 41, result: 'pushed', output: {} }
    return partOf({ docs: { spec: docs('spec')[0].body, plan: v2 }, steps: [draft, ship], mr: MR })
  }
  const block = (anchor: string) => {
    const el = document.getElementById(anchor)
    if (!el) throw new Error('no block ' + anchor)
    return el
  }

  it('lays Spec, each Plan version, Draft and MR out as Banter rows, the old plan folded', async () => {
    localStorage.clear()
    renderPart(full())
    await screen.findByText('Retry a poster up to the budget')
    const talk = block('part-talk')
    for (const a of ['text-spec', 'text-plan-v1', 'text-plan-v2', 'text-draft', 'text-mr'])
      expect(talk.contains(block(a))).toBe(true)
    expect(screen.queryByText('Scope')).toBeNull()
    const old = block('text-plan-v1')
    expect(within(old).getByRole('button', { name: 'Show Plan v1' })).toBeTruthy()
    expect(old.textContent).not.toContain('loop on the budget')
    expect(block('text-plan-v2').textContent).toContain('loop on the budget')
    expect(within(block('text-mr')).getByRole('link', { name: '!7' })).toBeTruthy()
  })

  it('lists what Plan v2 changed since v1 and nothing on v1', async () => {
    localStorage.clear()
    renderPart(full())
    await screen.findByText('Retry a poster up to the budget')
    const v = block('text-plan-v2')
    expect(within(v).getByText('Changed since v1')).toBeTruthy()
    const changed = within(v)
      .getAllByRole('listitem')
      .map(li => li.textContent)
      .filter(t => t?.startsWith('~'))
    expect(changed).toEqual(['~Cause: The loop never stops The budget is read twice'])
    fireEvent.click(within(block('text-plan-v1')).getByRole('button', { name: 'Show Plan v1' }))
    expect(within(block('text-plan-v1')).queryByText(/Changed since/)).toBeNull()
  })

  it('orders the rows newest first by their time', async () => {
    localStorage.clear()
    renderPart(full())
    await screen.findByText('Retry a poster up to the budget')
    const ids = [...block('part-talk').querySelectorAll('li[id^="text-"]')].map(li => li.id)
    expect(ids).toEqual(['text-mr', 'text-draft', 'text-plan-v2', 'text-plan-v1', 'text-spec'])
  })

  it('links the latest of each text under the head and drops the link of a missing one', async () => {
    renderPart(full())
    await screen.findByText('Retry a poster up to the budget')
    const links = [...within(screen.getByRole('navigation', { name: 'Texts' })).getAllByRole('link')]
    expect(links.map(a => a.textContent)).toEqual(['Spec', 'Plan v2', 'Draft', 'MR !7'])
    expect(links.map(a => a.getAttribute('href')?.split('#').at(-1))).toEqual([
      'text-spec',
      'text-plan-v2',
      'text-draft',
      'text-mr',
    ])
    cleanup()
    api.getItemDocs.mockImplementation((_id, kind) => Promise.resolve(kind === 'plan' ? docs(kind) : []))
    renderPart(partOf({ docs: { plan: v2 } }))
    await screen.findByText('Plan v2', { selector: 'a' })
    const some = within(screen.getByRole('navigation', { name: 'Texts' })).getAllByRole('link')
    expect(some.map(a => a.textContent)).toEqual(['Plan v2'])
  })

  it('shows the card’s plan as v1 when the versions do not load', async () => {
    renderPart(partOf({ docs: { plan: v1 } }))
    expect(await screen.findByText(/loop on the budget/)).toBeTruthy()
    expect(block('text-plan-v1').textContent).toContain('Plan v1')
    expect(within(block('text-plan-v1')).queryByRole('button')).toBeNull()
  })
})

describe('the part card header state', () => {
  const deps = [partOf({ id: 1, name: 'k8s-supplement' }), partOf({ id: 3, name: 'api' })]
  const waiting = (ref: string, over: object = {}) =>
    partOf({ state: 'waiting', waiting: { reason: 'dep', ref }, ...over })
  const header = (part: ItemView) => {
    renderPart(part, [...deps, part])
    return document.body.textContent ?? ''
  }

  it('names the one part it waits for', () => {
    const text = header(waiting('#1'))
    expect(text).toContain('waits for k8s-supplement to merge')
    expect(text).not.toContain('#1')
  })

  it('names several parts it waits for', () => {
    const text = header(waiting('#1 #3'))
    expect(text).toContain('waits for k8s-supplement and api to merge')
    expect(text).not.toContain('#3')
  })

  it('names a Next item it waits for, beside a part or alone', () => {
    expect(header(waiting('#1 next:4'))).toContain('waits for k8s-supplement to merge and Next #4 to close')
    expect(header(waiting('next:4 next:5'))).toContain('waits for Next #4 and #5 to close')
  })

  it('says a part when the ref matches none', () => {
    const text = header(waiting('#9'))
    expect(text).toContain('waits for a part to merge')
    expect(text).not.toContain('#9')
  })

  it('keeps stuck for a held waiting part', () => {
    const text = header(waiting('#1', { held: 'build failed: tests' }))
    expect(text).toContain('stuck · build failed')
    expect(text).not.toContain('waits for')
  })
})

describe('the part card head', () => {
  const title = 'A long part title that the flat head would cut to one line and must read whole in the stacked one'

  const route = [
    { step: 'code', status: 'done' },
    { step: 'review', status: 'current' },
  ]

  it('has four lines: the label, the whole title, the chips, the route stepper', () => {
    const { container } = renderPart(partOf({ title, route }))
    const h1 = container.querySelector('h1')
    expect(h1?.textContent).toBe(title)
    expect(h1?.className).not.toMatch(/truncate|line-clamp/)
    expect(line1().textContent).toContain('core')
    expect(line1().textContent).not.toContain('K-1')
    const chips = [...(h1?.nextElementSibling?.querySelectorAll('[data-keep], [data-item]') ?? [])]
    expect(chips.map(c => c.textContent)).toEqual(expect.arrayContaining(['working', 'part', 'core', 'K-1']))
    expect(chips.every(c => c.className.includes('rounded-md'))).toBe(true)
    const below = container.querySelector('[data-testid="head-stepper"]')
    expect(h1?.nextElementSibling?.compareDocumentPosition(below ?? document.body)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
    expect(below?.querySelector('[data-track]')).not.toBeNull()
  })

  it('keeps the state as a chip that stays and the cost in the info popover, not the line', () => {
    const stats = { tokens: 5000, minutes: 12, rounds: 2, asked: 0, wait: 0, asks: [], experts: {} }
    const { container } = renderPart(partOf({ stats }))
    const keep = [...container.querySelectorAll('[data-keep]')].map(c => c.textContent)
    expect(keep).toEqual(['working'])
    expect(container.querySelector('[data-info]')).not.toBeNull()
  })

  it('puts Retry, Stop, Open MR and ⋯ on line 1, with Skip and Close in the menu', async () => {
    const MR = 'https://git.example/g/-/merge_requests/7'
    const steps = [{ id: 1, item: 5, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 2, output: {} }]
    renderPart(partOf({ route, mr: MR, steps }))
    const buttons = within(line1())
    expect(buttons.getByRole('button', { name: 'Stop' })).toBeTruthy()
    expect(buttons.getByRole('link', { name: 'Open the MR' }).getAttribute('href')).toBe(MR)
    fireEvent.pointerDown(buttons.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getByText('Skip review')).toBeTruthy()
    expect(menu.queryByText('Close')).toBeNull()
  })
})

describe('the part card hero', () => {
  const hero = () => {
    const h = document.querySelector<HTMLElement>('[data-hero]')
    if (!h) throw new Error('no hero')
    return h
  }
  const critters = (box: HTMLElement) =>
    [...box.querySelectorAll('svg[aria-label]')].map(n => n.getAttribute('aria-label') ?? '')
  const step = (name: string, over: object = {}) => ({
    id: 9,
    item: 5,
    attempt: 1,
    step: name,
    round: 1,
    role: 'patrol',
    started: 9,
    output: {},
    ...over,
  })
  const coding = (): SessionRow => ({
    name: 'item:5:coder:1',
    kind: 'step',
    item: 'part',
    state: 'running',
    busy: true,
    agents: [{ id: 'a1', desc: 'writing the retry', model: 'sonnet', type: 'explore' }],
  })

  it('draws the running step’s agent, the head holds the route stepper', () => {
    hold.sessions = [coding()]
    const route = [
      { step: 'code', status: 'current' },
      { step: 'review', status: 'todo' },
    ]
    renderPart(partOf({ route }))
    expect(critters(hero()).some(l => l.includes('busy'))).toBe(true)
    expect(hero().querySelector('[title="writing the retry"]')).not.toBeNull()
    expect(hero().querySelector('[data-track]')).toBeNull()
    const track = document.querySelector('[data-testid="head-stepper"] [data-track]')
    expect(track?.querySelector('[aria-label="review"]')).not.toBeNull()
  })

  it('has no title line, buttons or ⋯: the head holds them', () => {
    renderPart(partOf({ steps: [step('review', { role: 'reviewer' })] }))
    expect(within(hero()).queryByTestId('title-buttons')).toBeNull()
    expect(within(hero()).queryByRole('button', { name: 'Stop' })).toBeNull()
    expect(within(hero()).queryByRole('button', { name: 'More' })).toBeNull()
    expect(hero().querySelector('h1')).toBeNull()
  })

  it('draws the foreman when no step runs', () => {
    renderPart(partOf({ state: 'waiting', waiting: { reason: 'devkube', ref: 'busy ns' }, steps: [] }))
    const got = critters(hero())
    expect(got.some(l => l.includes('busy'))).toBe(false)
    expect(got.length).toBeGreaterThan(0)
    expect(within(hero()).getByText('busy ns')).toBeTruthy()
  })

  it('holds Stop in the head and Skip, Reset and Close in its menu', async () => {
    const route = [
      { step: 'code', status: 'done' },
      { step: 'review', status: 'current' },
    ]
    renderPart(partOf({ route, steps: [step('review', { role: 'reviewer' })] }))
    const buttons = within(line1())
    expect(buttons.getByRole('button', { name: 'Stop' })).toBeTruthy()
    fireEvent.pointerDown(buttons.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getByText('Skip review')).toBeTruthy()
    expect(menu.getByText('Reset to plan')).toBeTruthy()
    expect(menu.getByText('Close')).toBeTruthy()
  })

  it('offers no Reset once the part’s MR merged', async () => {
    renderPart(partOf({ sha: 'abc123', route: [{ step: 'rollout', status: 'current' }] }))
    fireEvent.pointerDown(within(line1()).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.queryByText('Reset to plan')).toBeNull()
  })

  it('lists one Skip row, for the current step, when later steps are todo', async () => {
    const route = [
      { step: 'code', status: 'done' },
      { step: 'test', status: 'current' },
      { step: 'make', status: 'todo' },
      { step: 'team-review', status: 'todo' },
      { step: 'rollout', status: 'todo' },
    ]
    const steps = [step('test', { id: 2, ended: 10, result: 'failed' })]
    renderPart(partOf({ route, steps }))
    fireEvent.pointerDown(within(line1()).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getAllByText(/^Skip /).map(m => m.textContent)).toEqual(['Skip test'])
    expect(menu.getByText('Close')).toBeTruthy()
  })

  it('lists no Skip row when the current step is not skippable', async () => {
    const route = [
      { step: 'code', status: 'current' },
      { step: 'review', status: 'todo' },
    ]
    renderPart(partOf({ route }))
    fireEvent.pointerDown(within(line1()).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const menu = within(await screen.findByRole('menu'))
    expect(menu.queryByText('Skip review')).toBeNull()
    expect(menu.getByText('Close')).toBeTruthy()
  })

  it('puts focus in the reason field after Skip is picked in the hero menu', async () => {
    const route = [
      { step: 'code', status: 'done' },
      { step: 'review', status: 'current' },
    ]
    renderPart(partOf({ route }))
    fireEvent.pointerDown(within(line1()).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Skip review'))
    const field = await screen.findByLabelText('Reason to skip review')
    await waitFor(() => expect(document.activeElement).toBe(field))
  })

  it('lists the part’s step sessions in the hero crew', () => {
    hold.sessions = [coding()]
    renderPart(partOf({}))
    expect(hero().querySelector(`[data-crew-agent="${coding().name}"]`)).not.toBeNull()
    expect(within(hero()).queryByTitle('Nobody is working here.')).toBeNull()
  })
})

describe('the part page order', () => {
  const MR = 'https://git.example/g/-/merge_requests/7'

  it('puts the ask under the hero, above the MR, and Banter last', () => {
    const b = useBoard()
    b?.mrs.push({
      name: '!7',
      url: MR,
      title: 'MR 7',
      key: 'K-1',
      badge: 'review',
      tone: 'work',
      sha: 'abc',
      approvals: 0,
      threads: 0,
      behind: 0,
      draft: false,
      can: {},
    })
    const ask = {
      id: 9,
      item: 5,
      at: 5,
      question: 'Ship it?',
      options: [{ key: 'Reply', label: 'reply', action: 'reply' }],
    }
    const { container } = renderPart(partOf({ state: 'asking', mr: MR, asks: [ask] }))
    if (b) b.mrs.length = 0
    const blocks = ['h1', '[data-hero]', '#part-move', '#t-chains', '#part-diff', '#part-talk'].map(sel =>
      container.querySelector(sel),
    )
    blocks.slice(1).forEach((el, k) => {
      const prev = blocks[k]
      if (!prev || !el) throw new Error('a block is missing')
      expect(prev.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    })
  })
})

describe('the unanswered threads of a part', () => {
  const MR = 'https://git.example/g/-/merge_requests/7'
  const step = (id: number, name: string, result?: string) => ({
    id,
    item: 5,
    attempt: 1,
    step: name,
    round: 1,
    role: 'patrol',
    started: 2,
    ...(result && { ended: 3, result }),
    output: {},
  })
  const onReview = { mr: MR, shape: { team_review: true } }

  let b: ReturnType<typeof testBoard>
  beforeEach(() => {
    b = useBoard() ?? testBoard()
  })
  afterEach(() => {
    b.mrs = []
    b.leaders = []
    b.groups = []
  })

  const renderThreads = (over: object, { threads = 2, intake = true, run = '' } = {}) => {
    const row = { name: '!7', url: MR, title: 'MR 7', badge: '2 threads', tone: 'work' as const, sha: 'abc' }
    b.mrs = [{ ...row, approvals: 0, threads, behind: 0, draft: false, can: {} }]
    b.leaders = [{ role: 'foreman', name: 'f', intake, slots: 1, used: 0, busy: 0, cards: [] }]
    const task = { key: 'K-1', summary: '', status: '', line: '', tone: 'idle' as const, planner: false, run }
    const tasks = [{ ...task, workers: 0, repos: [], worktrees: [], news: [], can: {} }]
    b.groups = [{ name: 'Back', open: true, tasks }]
    return renderPart(partOf(over))
  }
  const start = () => screen.queryByRole('button', { name: 'Handle threads' })

  it.each([
    ['the team review is off', { mr: MR, steps: [step(1, 'merged')] }, {}, /team review is off/],
    ['the event was missed', { ...onReview, steps: [step(1, 'team-review')] }, {}, /not picked them up/],
    ['CI runs', { ...onReview, steps: [step(1, 'ci')] }, {}, /once CI passes/],
    [
      'the off intake holds the round',
      { ...onReview, frozen: 'code', steps: [step(1, 'team-review', 'threads')] },
      { intake: false },
      /intake is off/,
    ],
    [
      'a stop holds the round',
      { ...onReview, frozen: 'code', steps: [step(1, 'team-review', 'threads')] },
      { run: 'stop' },
      /You stopped the task/,
    ],
  ])('shows the count, the reason and the start when %s', (_, over, board, why) => {
    renderThreads(over, board)
    expect(document.querySelector('#part-threads')?.textContent).toContain('2')
    expect(screen.getByText(why)).toBeTruthy()
    expect(start()).toBeTruthy()
  })

  it('sends part-threads with the typed comment', async () => {
    renderThreads({ mr: MR, steps: [step(1, 'merged')] })
    fireEvent.click(screen.getByRole('button', { name: 'Handle threads' }))
    const field = screen.getByLabelText('Comment to handle threads')
    fireEvent.change(field, { target: { value: 'only the naming' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-threads', { id: 5, note: 'only the naming' }))
  })

  it('drops the typed comment when the page moves to another part', () => {
    const over = { mr: MR, steps: [step(1, 'merged')] }
    const { rerender } = renderThreads(over)
    fireEvent.click(screen.getByRole('button', { name: 'Handle threads' }))
    fireEvent.change(screen.getByLabelText('Comment to handle threads'), { target: { value: 'only the naming' } })
    const other = partOf({ ...over, id: 6 })
    rerender(<PartCard taskKey="K-1" id="6" part={other} parts={[other]} detail={detail} read={cardBanter(other)} />)
    expect(start()).toBeTruthy()
    expect(screen.queryByLabelText('Comment to handle threads')).toBeNull()
  })

  it.each([
    ['a code step runs', { ...onReview, steps: [step(1, 'code')] }, /after the code step/],
    ['the part asks', { ...onReview, state: 'asking', steps: [step(1, 'ci', 'passed')] }, /open question first/],
  ])('has no start while %s', (_, over, why) => {
    renderThreads(over)
    expect(screen.getByText(why)).toBeTruthy()
    expect(start()).toBeNull()
  })

  it.each([
    ['a round is being handled', { ...onReview, steps: [step(1, 'team-review', 'threads'), step(2, 'code')] }, 2],
    ['the MR has no threads', { mr: MR, steps: [step(1, 'merged')] }, 0],
    [
      'a post has just answered them',
      {
        ...onReview,
        steps: [
          step(1, 'team-review', 'threads'),
          { ...step(2, 'post', 'posted'), ended: Math.floor(Date.now() / 1000) },
          step(3, 'team-review'),
        ],
      },
      2,
    ],
  ])('has no block when %s', (_, over, threads) => {
    renderThreads(over, { threads })
    expect(document.querySelector('#part-threads')).toBeNull()
  })
})

describe('a part frozen by the foreman intake', () => {
  it('shows the step it waits to start and no Continue, Start or Stop', () => {
    renderPart(partOf({ frozen: 'checks' }))
    expect(screen.getByText('Frozen: waits to start checks')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Continue|^Start/ })).toBeNull()
    expect(screen.queryByRole('switch')).toBeNull()
  })

  it('shows no frozen note on a part that is not frozen', () => {
    renderPart(partOf({}))
    expect(screen.queryByText(/Frozen:/)).toBeNull()
  })
})
