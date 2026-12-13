import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../../sdk'
import { pickMenu, testBoard } from '../../sdk/testing'
import { ReposList, syncOf, syncParts } from './repos'

import type { Board, MRRow, RepoFact } from '../../sdk'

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

const FACTS = [
  fact('patrol', {
    kind: 'personal',
    tags: ['tooling'],
    worktrees: [{ path: '/w/1', branch: 'a', owner: '', ref: '', task: '', devkube: '' }],
  }),
  fact('group/pictures', { dirty: true, tags: ['go', 'backend'] }),
  fact('group/lesson', { behind: 3 }),
  fact('group/gateway', { branch: 'feature/limits', off_default: true }),
  fact('infra/charts', { error: 'fatal: dubious ownership', branch: '', default: '' }),
  fact('group/docs', { kind: '' }),
  fact('gitlab/acme', { no_checkout: true, kind: '', branch: '', default: '' }),
]

const mr = (repo: string): MRRow => ({
  name: '!7 x',
  url: 'https://gl/x/-/merge_requests/7',
  title: 't',
  badge: 'ready',
  tone: 'done',
  sha: '',
  approvals: 0,
  threads: 0,
  behind: 0,
  draft: false,
  can: {},
  repo,
})

beforeEach(() => {
  localStorage.clear()
  board = testBoard({ repo_facts: FACTS, mrs: [mr('group/pictures'), mr('group/pictures'), mr('gitlab/acme')] })
})

afterEach(cleanup)

const rowOf = (repo: string) => {
  const a = screen.getByText(repo).closest('a')
  if (!a) throw new Error('no row of ' + repo)
  return a
}

describe('syncOf', () => {
  it('names the worst state first', () => {
    expect(syncOf(fact('a'))).toBe('synced')
    expect(syncOf(fact('a', { behind: 2 }))).toBe('behind 2')
    expect(syncOf(fact('a', { dirty: true, behind: 2 }))).toBe('dirty')
    expect(syncOf(fact('a', { off_default: true, behind: 1 }))).toBe('off default')
    expect(syncOf(fact('a', { dirty: true, error: 'x' }))).toBe('error')
    expect(syncOf(fact('a', { no_checkout: true }))).toBe('no checkout')
    expect(syncParts(fact('a', { dirty: true, behind: 2 }))).toEqual(['dirty', 'behind 2'])
  })
})

describe('the list', () => {
  it('lists every repo with its badge', () => {
    render(<ReposList />)
    const badges = {
      patrol: 'synced',
      'group/pictures': 'dirty',
      'group/lesson': 'behind 3',
      'group/gateway': 'off default',
      'infra/charts': 'error',
      'group/docs': 'synced',
    }
    for (const [repo, badge] of Object.entries(badges)) {
      expect(within(rowOf(repo)).getByText(badge)).toBeTruthy()
    }
    expect(within(rowOf('gitlab/acme')).getByText('no checkout', { selector: 'span.chip-t' })).toBeTruthy()
  })

  it('draws kind, branch and the counts of a row', () => {
    render(<ReposList />)
    expect(rowOf('patrol').textContent).toContain('personal · main · 1 worktree')
    expect(rowOf('group/pictures').textContent).toContain('work · main · no worktrees · 2 MRs')
    expect(rowOf('group/gateway').textContent).toContain('feature/limits (default main)')
    expect(rowOf('group/docs').textContent).toContain('— · main · no worktrees · no facts')
    expect(rowOf('infra/charts').textContent).toContain('no worktrees')
  })

  it('links a row to the card of its repo', () => {
    render(<ReposList />)
    expect(rowOf('group/pictures').getAttribute('href')).toBe('#/patrol/feature/repositories/list/group/pictures')
  })

  it('counts errors and repos to check in the head', () => {
    const { container } = render(<ReposList />)
    const chips = [...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)
    expect(chips).toEqual(['1 error', '3 to check', '7 repos'])
  })

  it('folds past eight rows and shows the rest on Show more', () => {
    board = testBoard({ repo_facts: Array.from({ length: 11 }, (_, i) => fact('g/r' + i)) })
    render(<ReposList />)
    expect(screen.queryByText('g/r10')).toBeNull()
    fireEvent.click(screen.getByText('Show more 3'))
    expect(screen.getByText('g/r10')).toBeTruthy()
    expect(screen.queryByText(/^Show more/)).toBeNull()
  })

  it('says so when nothing was read or nothing matches', () => {
    board = testBoard({ repo_facts: [] })
    const { unmount } = render(<ReposList />)
    expect(screen.getByText('No repos read yet.')).toBeTruthy()
    unmount()
    board = testBoard({ repo_facts: FACTS })
    render(<ReposList />)
    fireEvent.change(screen.getByLabelText('Search repo or tag'), { target: { value: 'zzz' } })
    expect(screen.getByText('No repo matches.')).toBeTruthy()
  })
})

describe('the head and filter inset', () => {
  const parts = (container: HTMLElement) => ({
    head: container.firstElementChild?.firstElementChild,
    filters: screen.getByLabelText('Search repo or tag').parentElement?.parentElement,
  })

  it('gives the head px-3 pt-2 and the filter row px-3 in the panel', () => {
    const { container } = render(<ReposList />)
    const { head, filters } = parts(container)
    expect(head?.classList.contains('px-3')).toBe(true)
    expect(head?.classList.contains('pt-2')).toBe(true)
    expect(filters?.classList.contains('px-3')).toBe(true)
  })

  it('leaves both to the shell in a wide tab', () => {
    const { container } = render(
      <PanelContext.Provider value={false}>
        <ReposList />
      </PanelContext.Provider>,
    )
    const { head, filters } = parts(container)
    expect(head?.classList.contains('px-3')).toBe(false)
    expect(head?.classList.contains('pt-2')).toBe(false)
    expect(filters?.classList.contains('px-3')).toBe(false)
  })
})

describe('the filters', () => {
  it('searches the repo and its tags', () => {
    render(<ReposList />)
    const search = screen.getByLabelText('Search repo or tag')
    fireEvent.change(search, { target: { value: 'LESSON' } })
    expect(screen.getByText('group/lesson')).toBeTruthy()
    expect(screen.queryByText('group/pictures')).toBeNull()
    fireEvent.change(search, { target: { value: 'backend' } })
    expect(screen.getByText('group/pictures')).toBeTruthy()
    expect(screen.queryByText('group/lesson')).toBeNull()
  })

  const pick = pickMenu

  it('keeps one sync state', async () => {
    render(<ReposList />)
    await pick('Sync', /^dirty /)
    await vi.waitFor(() => {
      expect(screen.getByText('group/pictures')).toBeTruthy()
      expect(screen.queryByText('group/lesson')).toBeNull()
    })
    await pick('Sync', /^behind /)
    await vi.waitFor(() => {
      expect(screen.getByText('group/lesson')).toBeTruthy()
      expect(screen.queryByText('group/pictures')).toBeNull()
    })
  })

  it('keeps one kind, entries without a kind apart', async () => {
    render(<ReposList />)
    await pick('Kind', /^personal /)
    await vi.waitFor(() => {
      expect(screen.getByText('patrol')).toBeTruthy()
      expect(screen.queryByText('group/pictures')).toBeNull()
    })
    await pick('Kind', /^— /)
    await vi.waitFor(() => {
      expect(screen.getByText('group/docs')).toBeTruthy()
      expect(screen.getByText('gitlab/acme')).toBeTruthy()
      expect(screen.queryByText('patrol')).toBeNull()
    })
  })
})
