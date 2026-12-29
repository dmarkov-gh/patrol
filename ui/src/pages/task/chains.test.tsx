import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { useBoard } from '../../lib/store'
import { chainsOf, TaskChains } from './chains'

import type { ItemView } from '../../lib/cards'
import type { MRRow, ReleaseRow, RolloutRow, TaskCard, TaskRow } from '../../lib/types'

const live = vi.hoisted(() => ({ rollouts: new Array<RolloutRow>() }))

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const b = testBoard()
  Object.defineProperty(b, 'rollouts', { get: () => live.rollouts })
  return { ...real, useBoard: () => b, useLoadedBoard: () => b }
})

const api = vi.hoisted(() => ({ run: vi.fn((_cmd: string, _arg?: string, _extra?: object) => Promise.resolve(true)) }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

const MR7 = 'https://git.example/g/-/merge_requests/7'
const MR8 = 'https://git.example/g/-/merge_requests/8'

const mrOf = (url: string, over: Partial<MRRow> = {}): MRRow => ({
  name: '!' + url.slice(-1) + ' core',
  url,
  title: 'MR ' + url.slice(-1),
  key: 'K-1',
  badge: 'review',
  tone: 'work',
  sha: 'abc',
  approvals: 0,
  threads: 0,
  behind: 0,
  draft: false,
  can: {},
  ...over,
})

const relOf = (url: string): ReleaseRow => ({
  name: 'core',
  url,
  title: 'Release ' + url.slice(-1),
  key: 'K-1',
  tag: 'v1.0.' + url.slice(-1),
  pipeline: 'success',
  stage: 'success',
  prod: 'manual',
  tone: 'work',
  can: {},
})

const rolloutOf = (id: number, over: Partial<RolloutRow> = {}): RolloutRow => ({
  id,
  service: 'svc' + id,
  env: 'prod',
  ref: 'v1.' + id,
  status: 'running',
  tone: 'work',
  key: 'K-1',
  mrs: [MR7],
  checks: [],
  can: {},
  ...over,
})

const step = (id: number, name: string, over: object = {}) => ({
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

const partOf = (over: object = {}) =>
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
    mr: MR7,
    steps: [
      step(1, 'code', { role: 'coder', ended: 2, result: 'done' }),
      step(2, 'rollout', { ended: 3, result: 'failed' }),
    ],
    ...over,
  }) as unknown as ItemView

const taskOf = (...trees: { repo: string; branch: string }[]) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ key: 'K-1', worktrees: trees.map(x => ({ ...x, dir: '/r/' + x.repo, path: '' })) }) as unknown as TaskRow

const failedRow = (id = 1, over: Partial<RolloutRow> = {}) =>
  rolloutOf(id, { status: 'done', tone: 'fail', verdict: 'a check failed', ...over })

const put = (...rows: RolloutRow[]) => live.rollouts.push(...rows)

const show = (p: Partial<ComponentProps<typeof TaskChains>> = {}) =>
  render(<TaskChains taskKey="K-1" detail={null} parts={[]} sessions={[]} onDiff={() => undefined} {...p} />)

const chains = () => document.getElementById('t-chains')

beforeEach(() => {
  api.run.mockClear()
  live.rollouts = []
})
afterEach(() => {
  cleanup()
  const b = useBoard()
  if (b) {
    b.mrs.length = 0
    b.releases.length = 0
    b.tasks.length = 0
  }
})

describe('chainsOf', () => {
  it('puts a part’s worktree, MR, release and rollouts in its chain, each record once', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR7))
    b?.releases.push(relOf(MR7))
    put(rolloutOf(1), rolloutOf(2, { mrs: undefined, mr_url: MR7 }))
    const t = taskOf({ repo: 'pay', branch: 'K-1' }, { repo: 'core', branch: 'K-1' })
    const [own, ...rest] = chainsOf(b, t, 'K-1', null, [partOf()])
    expect([own.part?.id, own.tree?.repo, own.mr?.url, own.rel?.url, own.ro.map(r => r.id)]).toEqual([
      5,
      'core',
      MR7,
      MR7,
      [1, 2],
    ])
    expect(rest.map(c => [c.part, c.tree?.repo, c.mr, c.rel, c.ro])).toEqual([
      [undefined, 'pay', undefined, undefined, []],
    ])
  })

  it('gives records with no part their own chains, marked no part', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR8, { repo: 'g/pay' }))
    put(rolloutOf(3, { mrs: [MR8] }), rolloutOf(4, { mrs: [] }))
    const t = taskOf({ repo: 'pay', branch: 'K-1-x' })
    const got = chainsOf(b, t, 'K-1', null, [])
    expect(got.map(c => [c.part, c.tree?.repo, c.mr?.url, c.ro.map(r => r.id)])).toEqual([
      [undefined, 'pay', MR8, [3]],
      [undefined, undefined, undefined, [4]],
    ])
    show({ t })
    expect(within(chains() ?? document.body).getAllByText('no part')).toHaveLength(2)
  })

  it('joins a loose rollout to the loose release it names, with no MR open', () => {
    const b = useBoard()
    b?.releases.push(relOf(MR8))
    put(rolloutOf(3, { mrs: [MR8] }), rolloutOf(4, { mrs: undefined, mr_url: MR8 }))
    const got = chainsOf(b, undefined, 'K-1', null, [])
    expect(got.map(c => [c.rel?.url, c.ro.map(r => r.id)])).toEqual([[MR8, [3, 4]]])
  })
})

describe('TaskChains', () => {
  it('shows a settled part’s lines with no toggle', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR7))
    b?.releases.push({ ...relOf(MR7), prod: 'success' })
    put(rolloutOf(1, { status: 'done', tone: 'done' }))
    show({ parts: [partOf({ state: 'done', steps: [] })] })
    for (const line of ['MR 7', 'Release 7', 'svc1']) expect(screen.getByText(line)).toBeTruthy()
    expect(chains()?.querySelector('h2 [aria-expanded], [data-chain] > [aria-expanded]')).toBeNull()
    expect(chains()?.querySelector('[data-chain="core"]')).not.toBeNull()
  })

  it('with a part draws its own Chain: only its records, never folded, no head line', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR7), mrOf(MR8))
    put(rolloutOf(2, { status: 'done', tone: 'done' }), rolloutOf(3, { mrs: [MR8] }), rolloutOf(4, { mrs: undefined }))
    const part = partOf({ state: 'done', steps: [] })
    show({ part, parts: [part], t: taskOf({ repo: 'core', branch: 'K-1' }, { repo: 'pay', branch: 'K-2' }) })
    const sec = within(chains() ?? document.body)
    expect(sec.getByRole('heading').textContent).toBe('Chain')
    expect(sec.getByText('MR 7')).toBeTruthy()
    expect(sec.getByText('svc2')).toBeTruthy()
    expect(sec.getByTitle('K-1')).toBeTruthy()
    expect(sec.getByTitle(/^Diff/)).toBeTruthy()
    expect(screen.queryByText('MR 8')).toBeNull()
    expect(screen.queryByText('svc3')).toBeNull()
    expect(screen.queryByText('svc4')).toBeNull()
    expect(screen.queryByTitle('K-2')).toBeNull()
    expect(document.querySelector('a[href="#/task/K-1/part/5"]')).toBeNull()
  })

  it('opens the worktree’s diff by its Diff button only, marked wide only where it opens wide', () => {
    const onDiff = vi.fn()
    const t = taskOf({ repo: 'core', branch: 'K-1' })
    const mark = () => screen.queryByRole('img', { name: 'opens in Bridge' })
    const view = (wide: boolean) => (
      <TaskChains t={t} taskKey="K-1" detail={null} parts={[]} sessions={[]} onDiff={onDiff} wide={wide} />
    )
    const { rerender } = render(view(false))
    expect(mark()).not.toBeNull()
    const diff = screen.getByRole('button', { name: /^Diff/ })
    const others = screen.getAllByRole('button').filter(x => x !== diff)
    for (const b of others) fireEvent.click(b)
    fireEvent.click(screen.getByTitle('K-1'))
    expect(onDiff).not.toHaveBeenCalled()
    fireEvent.click(diff)
    expect(onDiff).toHaveBeenCalledWith('/r/core:K-1')
    rerender(view(true))
    expect(mark()).toBeNull()
  })

  it('marks a running pipeline on the MR line, whatever the badge', () => {
    useBoard()?.mrs.push(mrOf(MR7, { badge: 'draft', draft: true, ci_running: true }))
    show()
    expect(screen.getByRole('img', { name: 'pipeline running' }).parentElement?.textContent).toBe('CI running')
  })

  it('lists every rollout of the task, in flight before done, and none of another task', () => {
    put(failedRow(1), rolloutOf(2), rolloutOf(3, { key: 'K-2', mrs: [] }))
    show({ parts: [partOf()] })
    expect(screen.getByText('svc1')).toBeTruthy()
    expect(screen.getByText('svc2')).toBeTruthy()
    expect(screen.queryByText('svc3')).toBeNull()
    const text = chains()?.textContent ?? ''
    expect(text.indexOf('svc2')).toBeLessThan(text.indexOf('svc1'))
  })

  it('reads a part waiting for the merge as awaits merge in its chain head', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR7))
    show({ parts: [partOf({ steps: [], route: [{ step: 'merged', status: 'current' }] })] })
    expect(chains()?.querySelector('[data-chain="core"] > div')?.textContent).toContain('coreawaits merge')
  })

  it('shows nothing with no worktree, MR, release, rollout or acceptable part', () => {
    show({ parts: [partOf({ state: 'done' })] })
    expect(chains()).toBeNull()
  })

  it('offers Accept on a failed rollout and runs part-accept after a confirm', async () => {
    put(failedRow())
    show({ parts: [partOf()] })
    fireEvent.click(screen.getByRole('button', { name: 'Accept' }))
    expect(api.run).not.toHaveBeenCalled()
    fireEvent.click(await screen.findByLabelText(/^Confirm: Accept the failed rollout/))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-accept', { id: 5 }))
  })

  it('offers Retry rollout, running part-retry, when the rollout step can be retried', async () => {
    put(failedRow())
    show({ parts: [partOf()] })
    fireEvent.click(screen.getByRole('button', { name: 'Retry rollout' }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-retry', { id: 5, step: 'rollout' }))
  })

  it('offers no Retry rollout when another step failed last', () => {
    put(failedRow())
    const steps = [step(1, 'rollout', { ended: 2, result: 'failed' }), step(3, 'ci', { ended: 4, result: 'failed' })]
    show({ parts: [partOf({ steps })] })
    expect(screen.queryByRole('button', { name: 'Retry rollout' })).toBeNull()
  })

  it('shows the check pick under its choosing rollout', () => {
    put(rolloutOf(2, { status: 'choosing', tone: 'you', offer: ['0m', '30m'], pick: ['0m'] }))
    show()
    const block = within(chains() ?? document.body)
    expect(block.getByText('Run rollout checks?')).toBeTruthy()
    expect(block.getByRole('button', { name: 'Run 1 check' })).toBeTruthy()
  })

  it('gated, omits the check pick and the manual release, keeping the MR and rollout lines', () => {
    const b = useBoard()
    b?.mrs.push(mrOf(MR7))
    b?.releases.push(relOf(MR7))
    put(rolloutOf(2, { status: 'choosing', tone: 'you', offer: ['0m'], pick: ['0m'] }))
    show({ parts: [partOf({ steps: [] })], gated: true })
    expect(screen.queryByText('Run rollout checks?')).toBeNull()
    expect(screen.queryByText('Release 7')).toBeNull()
    expect(screen.getByText('MR 7')).toBeTruthy()
    expect(screen.getByText('svc2')).toBeTruthy()
  })

  it('gives an acceptable part with no rollout row its own Accept', async () => {
    const part = partOf({ id: 6 })
    show({ part, parts: [part] })
    expect(chains()).not.toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Accept' }))
    fireEvent.click(await screen.findByLabelText(/^Confirm: Accept the failed rollout/))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('part-accept', { id: 6 }))
  })

  it('offers no rollout taps once the board shows the part done, though the passed copy still failed', () => {
    put(failedRow())
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    useBoard()?.tasks.push({ key: 'K-1', parts: [partOf({ state: 'done' })] } as unknown as TaskCard)
    show({ parts: [partOf()] })
    expect(screen.getByText('svc1')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Accept' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Retry rollout' })).toBeNull()
  })

  it('gives Accept once per part, though two of its rollouts failed', () => {
    put(failedRow(1), failedRow(2))
    show({ parts: [partOf()] })
    expect(screen.getAllByRole('button', { name: 'Accept' })).toHaveLength(1)
  })
})
