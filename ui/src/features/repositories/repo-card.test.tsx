import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { RepoCard } from './repo-card'

import type { Board, InstructionRow, ItemView, MRRow, RepoFact, WorktreeFact } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

let board: Board
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => board
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const fact = (repo: string, over: Partial<RepoFact> = {}): RepoFact => ({
  repo,
  path: '/r/' + repo,
  default: 'main',
  branch: 'main',
  dirty: false,
  off_default: false,
  behind: 0,
  registered: true,
  kind: 'work',
  tags: [],
  description: '',
  limits: [],
  worktrees: [],
  depends: [],
  at: 0,
  ...over,
})

const tree = (name: string, over: Partial<WorktreeFact> = {}): WorktreeFact => ({
  path: '/r/g/p/.claude/worktrees/' + name,
  branch: name,
  owner: '',
  ref: '',
  task: '',
  devkube: '',
  ...over,
})

const SETUP = {
  copy: ['.env', 'vendor'],
  copy_from: 'config',
  setup: ['make', 'env'],
  setup_from: 'repo',
  after: '',
  after_from: 'config',
}

const mr = (over: Partial<MRRow>): MRRow => ({
  name: '!9 p',
  url: 'https://gl/g/p/-/merge_requests/9',
  title: 'Retry budget',
  badge: 'CI failed',
  tone: 'fail',
  sha: '',
  approvals: 0,
  threads: 0,
  behind: 0,
  draft: false,
  can: {},
  ...over,
})

const review = (over: Partial<ItemView>): ItemView => ({
  id: 26,
  created: 0,
  updated: 0,
  kind: 'review',
  category: 'bug',
  origin: 'mr',
  title: 'Recolor',
  state: 'working',
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
  repo: 'g/p',
  mr: 'https://gl/g/p/-/merge_requests/26',
  column: 'pick',
  ...over,
})

const instruction = (over: Partial<InstructionRow>): InstructionRow => ({
  id: 11,
  text: 'Move the client',
  target: 'tasks.request',
  source: 'user',
  state: 'on',
  marks: [{ repo: 'g/p' }, { repo: 'g/other' }],
  ...over,
})

const boardOf = (facts: RepoFact[], over: Partial<Board> = {}, reviews: ItemView[] = []) =>
  testBoard({
    repo_facts: facts,
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [{ role: 'inspector', cards: reviews }] as unknown as Board['leaders'],
    ...over,
  })

beforeEach(() => {
  localStorage.clear()
  runMock.mockClear()
  board = boardOf([fact('g/p')])
})

afterEach(cleanup)

const block = (title: string) => {
  const section = screen.getByText(title, { selector: 'h2' }).closest('section')
  if (!section) throw new Error('no block ' + title)
  return within(section)
}

describe('the checkout', () => {
  it('shows the default and current branch, the sync state and the path', () => {
    board = boardOf([fact('g/p', { dirty: true, behind: 2, branch: 'topic' })])
    render(<RepoCard repo="g/p" />)
    const c = block('Checkout')
    expect(c.getByText('Default').nextElementSibling?.textContent).toBe('main')
    expect(c.getByText('Current').nextElementSibling?.textContent).toBe('topic')
    expect(c.getByText('Sync').nextElementSibling?.textContent).toBe('dirtybehind 2')
    expect(c.getByText('/r/g/p')).toBeTruthy()
  })

  it('shows the git text and Copy of an error, the branches as dashes', () => {
    const write = vi.fn(async () => undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    board = boardOf([fact('g/p', { error: 'fatal: dubious ownership', branch: '', default: '' })])
    render(<RepoCard repo="g/p" />)
    const c = block('Checkout')
    expect(c.getByText('Default').nextElementSibling?.textContent).toBe('—')
    expect(c.getByText('Current').nextElementSibling?.textContent).toBe('—')
    expect(c.getByRole('alert').textContent).toContain('fatal: dubious ownership')
    fireEvent.click(c.getByRole('button', { name: 'Copy' }))
    expect(write).toHaveBeenCalledWith('fatal: dubious ownership')
  })

  it('says a missing checkout is missing', () => {
    board = boardOf([fact('g/p', { no_checkout: true, branch: '', default: '' })])
    render(<RepoCard repo="g/p" />)
    expect(block('Checkout').getByText('missing')).toBeTruthy()
    expect(block('Checkout').getAllByText('no checkout').length).toBeGreaterThan(0)
  })

  it('says so for a repo the board does not know', () => {
    render(<RepoCard repo="x/y" />)
    expect(screen.getByText('No such repo.')).toBeTruthy()
  })
})

describe('the head chips', () => {
  const chips = (c: HTMLElement) => [...c.querySelectorAll('span.bg-hover')].map(e => e.textContent)

  it('draws the sync state and the age as two chips, no middle dot', () => {
    board = boardOf([fact('g/p', { dirty: true, at: Math.floor(Date.now() / 1000) - 300 })])
    const { container } = render(<RepoCard repo="g/p" />)
    expect(chips(container)).toHaveLength(2)
    expect(chips(container)[0]).toBe('dirty')
    expect(screen.getByRole('heading', { level: 1 }).parentElement?.textContent).not.toContain('·')
  })

  it('draws the sync state alone before the first read', () => {
    const { container } = render(<RepoCard repo="g/p" />)
    expect(chips(container)).toEqual(['synced'])
  })
})

describe('the head inset', () => {
  const headWrap = (container: HTMLElement) => container.firstElementChild?.firstElementChild

  it('gives the head px-3 pt-2 in the panel, the found repo and the missing one', () => {
    const { container, unmount } = render(<RepoCard repo="g/p" />)
    expect(headWrap(container)?.classList.contains('px-3')).toBe(true)
    expect(headWrap(container)?.classList.contains('pt-2')).toBe(true)
    unmount()
    const missing = render(<RepoCard repo="x/y" />)
    expect(headWrap(missing.container)?.classList.contains('px-3')).toBe(true)
    expect(headWrap(missing.container)?.classList.contains('pt-2')).toBe(true)
  })

  it('leaves the head to the shell in a wide tab', () => {
    const { container } = render(
      <PanelContext.Provider value={false}>
        <RepoCard repo="g/p" />
      </PanelContext.Provider>,
    )
    expect(headWrap(container)?.classList.contains('px-3')).toBe(false)
    expect(headWrap(container)?.classList.contains('pt-2')).toBe(false)
  })
})

describe('about', () => {
  it('shows kind, tags, description, depends with links, limits and notes', () => {
    board = boardOf([
      fact('g/p', {
        tags: ['go', 'pay'],
        description: 'Pictures',
        depends: ['g/lesson', 'infra/charts'],
        limits: ['No push rights'],
        notes: 'Run `make migrate`.',
      }),
    ])
    render(<RepoCard repo="g/p" />)
    const a = block('About')
    expect(a.getByText('Kind').nextElementSibling?.textContent).toBe('work')
    expect(a.getByText('Tags').nextElementSibling?.textContent).toBe('gopay')
    expect(a.getByText('Pictures')).toBeTruthy()
    expect(a.getByText('g/lesson').getAttribute('href')).toBe('#/patrol/feature/repositories/list/g/lesson')
    expect(a.getByText('infra/charts').getAttribute('href')).toBe('#/patrol/feature/repositories/list/infra/charts')
    expect(a.getByText('No push rights')).toBeTruthy()
    expect(a.getByText('make migrate')).toBeTruthy()
  })

  it('says none for no depends', () => {
    board = boardOf([fact('g/p', { description: 'x' })])
    render(<RepoCard repo="g/p" />)
    expect(block('About').getByText('Depends').nextElementSibling?.textContent).toBe('none')
  })

  it('says what an empty entry is', () => {
    board = boardOf([fact('g/p', { kind: '' })])
    render(<RepoCard repo="g/p" />)
    const a = block('About')
    expect(a.getByText('Kind').nextElementSibling?.textContent).toBe('—')
    expect(a.getByText('Tags').nextElementSibling?.textContent).toBe('none')
    expect(a.getByText(/: no description, kind or limits\./)).toBeTruthy()
    expect(a.queryByText('Depends')).toBeNull()
  })
})

describe('worktrees', () => {
  it('links each owner and shows the devkube lease', () => {
    board = boardOf(
      [
        fact('g/p', {
          worktrees: [
            tree('part-tree', { owner: 'part', ref: '41', task: 'AB-1', devkube: 'kube-2' }),
            tree('i202', { owner: 'issue', ref: '202' }),
            tree('review-26', { owner: 'review', ref: '26' }),
            tree('task-tree', { owner: 'task', ref: 'AB-3', task: 'AB-3' }),
            tree('spike'),
          ],
        }),
      ],
      {},
      [review({})],
    )
    render(<RepoCard repo="g/p" />)
    const w = block('Worktrees')
    expect(w.getByText('#41').getAttribute('href')).toBe('#/task/AB-1/part/41')
    expect(w.getByText('AB-1').getAttribute('href')).toBe('#/task/AB-1')
    expect(w.getByText('kube-2')).toBeTruthy()
    expect(w.getByText('#202').getAttribute('href')).toBe('#/issues/issue/202')
    expect(w.getByText('!26').getAttribute('href')).toBe('#/reviews/26')
    expect(w.getByText('AB-3').getAttribute('href')).toBe('#/task/AB-3')
    expect(w.getByText('no owner')).toBeTruthy()
  })

  it('says there are none', () => {
    render(<RepoCard repo="g/p" />)
    expect(block('Worktrees').getByText('No worktrees')).toBeTruthy()
  })
})

describe('MRs, reviews and instructions', () => {
  it('lists this repo’s open MRs and reviews only', () => {
    board = boardOf(
      [fact('g/p')],
      {
        mrs: [
          mr({ key: 'AB-1', repo: 'g/p' }),
          mr({ title: 'Elsewhere', url: 'https://gl/o/-/merge_requests/1', repo: 'g/o' }),
        ],
      },
      [
        review({}),
        review({ id: 27, title: 'Closed one', state: 'done' }),
        review({ id: 28, title: 'Other', repo: 'g/o' }),
      ],
    )
    render(<RepoCard repo="g/p" />)
    const m = block('MRs and reviews')
    expect(m.getByText('!9 Retry budget').closest('a')?.getAttribute('href')).toBe('#/task/AB-1')
    expect(m.getByText('CI failed')).toBeTruthy()
    expect(m.getByText('!26 Recolor').closest('a')?.getAttribute('href')).toBe('#/reviews/26')
    expect(m.queryByText(/Elsewhere|Closed one|Other/)).toBeNull()
  })

  it('says there are none', () => {
    render(<RepoCard repo="g/p" />)
    expect(block('MRs and reviews').getByText('No open MRs or reviews')).toBeTruthy()
  })

  it('lists the open instructions that name the repo', () => {
    board = boardOf([fact('g/p')], {
      instructions: [
        instruction({}),
        instruction({ id: 12, text: 'Off one', state: 'off' }),
        instruction({ id: 13, text: 'Done here', marks: [{ repo: 'g/p', done: true }] }),
        instruction({ id: 14, text: 'Elsewhere', marks: [{ repo: 'g/other' }] }),
        instruction({ id: 15, text: 'In every repo', target: 'tasks.texts', marks: undefined }),
      ],
    })
    render(<RepoCard repo="g/p" />)
    const i = block('Instructions')
    expect(i.getByText('Move the client', { exact: false }).closest('a')?.getAttribute('href')).toBe(
      '#/patrol/feature/prompts/instructions#instruction-11',
    )
    expect(i.getByText('g/other')).toBeTruthy()
    expect(i.queryByText(/Off one|Done here|Elsewhere|In every repo/)).toBeNull()
  })

  it('says there are none', () => {
    render(<RepoCard repo="g/p" />)
    expect(block('Instructions').getByText('No open repo instructions')).toBeTruthy()
  })
})

describe('worktree setup and Sync', () => {
  it('shows copy, setup and after with where each comes from', () => {
    board = boardOf([fact('g/p', { setup: SETUP })])
    render(<RepoCard repo="g/p" />)
    const s = block('Worktree setup')
    const row = (label: string) => s.getByText(label).nextElementSibling?.textContent
    expect(row('Copy')).toBe('.envvendorconfig')
    expect(row('Setup')).toBe('make envrepo')
    expect(row('After')).toBe('noneconfig')
  })

  it('hides the block for a repo with no setup', () => {
    render(<RepoCard repo="g/p" />)
    expect(screen.queryByText('Worktree setup')).toBeNull()
  })

  it('sends repo-sync with the checkout path', () => {
    render(<RepoCard repo="g/p" />)
    fireEvent.click(screen.getByRole('button', { name: /Sync/ }))
    expect(runMock).toHaveBeenCalledWith('repo-sync', { path: '/r/g/p' })
  })

  it.each([
    ['no checkout', 'g/p', { no_checkout: true }],
    ['an error', 'g/p', { error: 'fatal' }],
    ['patrol itself', 'patrol', {}],
  ])('does not sync %s', (_, repo, over) => {
    board = boardOf([fact(repo, over)])
    render(<RepoCard repo={repo} />)
    fireEvent.click(screen.getByRole('button', { name: /Sync/ }))
    expect(runMock).not.toHaveBeenCalled()
  })
})
