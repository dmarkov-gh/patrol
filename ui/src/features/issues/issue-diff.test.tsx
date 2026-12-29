import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext, setFold } from '../../sdk'
import { IssueDiff } from './issue-diff'

import type { Diff, Proposal } from '../../sdk'

const diffMock = vi.hoisted(() => vi.fn<(id: number) => Promise<Diff>>())
const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getIssueDiff: diffMock,
  run: runMock,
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
    runMock.mockClear()
  })

  const renderWide = () =>
    render(
      <PanelContext.Provider value={false}>
        <IssueDiff id={7} />
      </PanelContext.Provider>,
    )

  it('the panel lists files without diff lines and a tap opens the wide tab', async () => {
    const apart = lane({ patch: patchOf('CLAUDE.md', 'from-proposal') })
    diffMock.mockResolvedValue(diff({ proposed: [apart] }))
    render(<IssueDiff id={7} />)
    fireEvent.click(await screen.findByRole('button', { name: /a\.txt/ }))
    fireEvent.click(screen.getByRole('button', { name: /CLAUDE\.md\+/ }))
    expect(screen.queryByText('in-patch')).toBeNull()
    expect(screen.queryByText('from-proposal')).toBeNull()
    expect(screen.getByText(/say it once/)).toBeTruthy()
    const bridge = ['bridge', { route: 'issues/issue/7%23issue-diff' }]
    expect(runMock.mock.calls).toEqual([bridge, bridge])
  })

  it('opens nothing on a tap from a full phone', async () => {
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-transport', 'serve'],
      ['patrol-token', 'tok'],
    ].map(([name, content]) => Object.assign(document.createElement('meta'), { name, content }))
    document.head.append(...metas)
    try {
      diffMock.mockResolvedValue(diff())
      render(<IssueDiff id={7} />)
      fireEvent.click(await screen.findByRole('button', { name: /a\.txt/ }))
      expect(runMock).not.toHaveBeenCalled()
      expect(location.hash).not.toContain('issue-diff')
    } finally {
      metas.forEach(m => m.remove())
    }
  })

  it('folds each file and unfolds it on a click', async () => {
    diffMock.mockResolvedValue(diff())
    renderWide()
    const name = await screen.findByRole('button', { name: /a\.txt.*modified/ })
    expect(screen.queryByText('in-patch')).toBeNull()
    fireEvent.click(name)
    expect(screen.getByText('in-patch')).toBeTruthy()
    fireEvent.click(name)
    expect(screen.queryByText('in-patch')).toBeNull()
  })

  it('lists a config.yml read as settings among the files, its rows in place of the lines', async () => {
    const row = {
      feature: 'issues',
      key: 'parallel',
      was: '2',
      value: '3',
      set: true,
      builtin: '4',
      store: 'config.yml',
    }
    const file = {
      target: 'file',
      path: '/w/config.yml',
      file: 'w/config.yml',
      patch: patchOf('w/config.yml', 'parallel: 3'),
    }
    diffMock.mockResolvedValue(diff({ proposed: [lane({ ...file, changes: { rows: [row] } })] }))
    renderWide()
    const name = await screen.findByRole('button', { name: /w\/config\.yml.*modified/ })
    expect(await screen.findByText(/issues\.parallel/)).toBeTruthy()
    fireEvent.click(name)
    expect(screen.queryByText(/issues\.parallel/)).toBeNull()
    fireEvent.click(name)
    expect(screen.getByText(/issues\.parallel/)).toBeTruthy()
    expect(screen.queryByText('parallel: 3')).toBeNull()
    fireEvent.click(screen.getByRole('radio', { name: 'file' }))
    expect(screen.getByText('parallel: 3')).toBeTruthy()
    name.focus()
    fireEvent.keyDown(name, { code: 'KeyL' })
    expect(screen.queryByText('parallel: 3')).toBeNull()
    expect(screen.getByText(/issues\.parallel/)).toBeTruthy()
  })

  it('folds a proposal outside the patch and keeps its mark under the name', async () => {
    diffMock.mockResolvedValue(diff({ proposed: [lane({ patch: patchOf('CLAUDE.md', 'from-proposal') })] }))
    renderWide()
    const name = await screen.findByRole('button', { name: /CLAUDE\.md/ })
    expect(screen.queryByText('from-proposal')).toBeNull()
    expect(screen.getByText(/say it once/)).toBeTruthy()
    fireEvent.click(name)
    await waitFor(() => expect(screen.getByText('from-proposal')).toBeTruthy())
  })
})
