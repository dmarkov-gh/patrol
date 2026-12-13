import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { mrAnchor, releaseAnchor, rolloutAnchor } from '../../lib/board'
import { taskRow } from './rows'
import { TaskCard } from './task-card'

import type { MRRow, ReleaseRow, RolloutRow, TaskRow } from '../../lib/types'

const task = (over: Partial<TaskRow> = {}): TaskRow => ({
  key: 'K-1',
  summary: 'A task',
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

const mr: MRRow = {
  name: 'core !7',
  url: 'https://git.example/acme/core/-/merge_requests/7',
  title: 'MR title',
  key: 'K-1',
  badge: 'open',
  tone: 'idle',
  sha: 'abc1234',
  approvals: 0,
  threads: 0,
  behind: 0,
  draft: false,
  can: {},
}

const release: ReleaseRow = {
  name: 'core v1.2.0',
  url: 'https://git.example/acme/core/-/releases/v1.2.0',
  title: 'Release title',
  key: 'K-1',
  tag: 'v1.2.0',
  pipeline: 'passed',
  stage: 'done',
  prod: 'wait',
  tone: 'idle',
  can: {},
}

const rollout: RolloutRow = {
  id: 5,
  service: 'core',
  env: 'prod',
  ref: 'v1.2.0',
  status: 'running',
  tone: 'work',
  key: 'K-1',
  checks: [],
  can: {},
}

const board = () => testBoard({ mrs: [mr], releases: [release], rollouts: [rollout] })
const card = (t: TaskRow = task()) => <TaskCard t={t} b={board()} />
const toggle = () => screen.getByRole('button', { name: 'K-1: MRs, releases and rollouts' })

beforeEach(() => {
  localStorage.clear()
  location.hash = '#/tasks'
})
afterEach(cleanup)

describe('TaskCard rows', () => {
  it('folds its MR, release and rollout rows again after a remount', () => {
    const first = render(card())
    fireEvent.click(toggle())
    expect(toggle().getAttribute('aria-expanded')).toBe('true')
    expect(document.getElementById(mrAnchor(mr))).not.toBeNull()
    first.unmount()
    render(card())
    expect(toggle().getAttribute('aria-expanded')).toBe('false')
    expect(document.getElementById(mrAnchor(mr))).toBeNull()
    expect(localStorage.getItem('tasks:open:K-1')).toBeNull()
  })

  it.each([
    ['a led epic to its page', true, '#/task/E-1'],
    ['another epic to Jira', false, 'https://jira.example/browse/E-1'],
  ])('links %s from the panel and one-line rows', (_name, led, to) => {
    const t = task({ in_epic: { key: 'E-1', title: 'Posters', url: 'https://jira.example/browse/E-1', led } })
    for (const row of [card(t), taskRow(t)]) {
      render(row)
      expect(screen.getByRole('link', { name: /^E-1/ }).getAttribute('href')).toBe(to)
      cleanup()
    }
  })

  it('opens by default for a task waiting on the user', () => {
    render(card(task({ you: true })))
    expect(toggle().getAttribute('aria-expanded')).toBe('true')
  })

  it.each([
    ['an MR', mrAnchor(mr)],
    ['a release', releaseAnchor(release)],
    ['a rollout', rolloutAnchor(rollout)],
  ])('opens when the anchor names %s row', async (_name, anchor) => {
    location.hash = '#/tasks#' + anchor
    render(card())
    await waitFor(() => expect(document.getElementById(anchor)).not.toBeNull())
    expect(toggle().getAttribute('aria-expanded')).toBe('true')
  })
})
