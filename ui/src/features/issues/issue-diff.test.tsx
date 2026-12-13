import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { setFold } from '../../sdk'
import { IssueDiff } from './issue-diff'

import type { Diff, Proposal } from '../../sdk'

const diffMock = vi.hoisted(() => vi.fn<(id: number) => Promise<Diff>>())
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getIssueDiff: diffMock,
}))

const patchOf = (path: string, line: string) =>
  `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-old\n+${line}\n`

const diff = (over: Partial<Diff> = {}): Diff => ({
  repo: 'r',
  branch: 'b',
  base: 'main',
  scope: 'branch',
  commits: [],
  dirty: false,
  untracked: [],
  patch: patchOf('a.txt', 'in-patch'),
  ...over,
})

const lane = (over: Partial<Proposal> = {}): Proposal => ({
  id: 3,
  owner: 'issue:7',
  author: 'item:7:coder:1',
  target: 'lane',
  path: 'CLAUDE.md',
  file: 'CLAUDE.md',
  why: 'say it once',
  state: 'waiting',
  at: 1,
  current: 'a'.repeat(64),
  ...over,
})

describe('IssueDiff Changes', () => {
  beforeEach(() => {
    localStorage.clear()
    setFold('issue-diff', true)
  })
  afterEach(() => {
    cleanup()
    diffMock.mockReset()
  })

  it('folds each file and unfolds it on a click', async () => {
    diffMock.mockResolvedValue(diff())
    render(<IssueDiff id={7} />)
    const name = await screen.findByRole('button', { name: /a\.txt/ })
    expect(screen.queryByText('in-patch')).toBeNull()
    fireEvent.click(name)
    expect(screen.getByText('in-patch')).toBeTruthy()
    fireEvent.click(name)
    expect(screen.queryByText('in-patch')).toBeNull()
  })

  it('folds a proposal outside the patch and keeps its mark under the name', async () => {
    diffMock.mockResolvedValue(diff({ proposed: [lane({ patch: patchOf('CLAUDE.md', 'from-proposal') })] }))
    render(<IssueDiff id={7} />)
    const name = await screen.findByRole('button', { name: /CLAUDE\.md/ })
    expect(screen.queryByText('from-proposal')).toBeNull()
    expect(screen.getByText(/say it once/)).toBeTruthy()
    fireEvent.click(name)
    await waitFor(() => expect(screen.getByText('from-proposal')).toBeTruthy())
  })
})
