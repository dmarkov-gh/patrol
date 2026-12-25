import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { DiffPane, DiffView, FileTree, treeOf } from './diff'

import type { Diff } from '../lib/types'

afterEach(cleanup)

const file = (path: string) => ({ path, from: undefined, status: 'modified' as const, add: 1, del: 0 })

const names = (nodes: ReturnType<typeof treeOf>) => nodes.map(n => n.name)

describe('treeOf', () => {
  it('joins single-child folder chains', () => {
    const tree = treeOf([file('app/a/x.go'), file('app/a/y.go')])
    expect(names(tree)).toEqual(['app/a'])
    expect(names(tree[0].children)).toEqual(['x.go', 'y.go'])
  })

  it('keeps a root file on top and does not join a folder with two subfolders', () => {
    const tree = treeOf([file('README.md'), file('app/a/x.go'), file('app/b/y.go')])
    expect(names(tree)).toEqual(['app', 'README.md'])
    expect(names(tree[0].children)).toEqual(['a', 'b'])
  })
})

describe('FileTree', () => {
  it('folds a folder and picks a file by its full path', () => {
    const onPick = vi.fn()
    render(<FileTree files={[file('app/a/x.go'), file('app/a/y.go')]} onPick={onPick} />)
    fireEvent.click(screen.getByText('x.go'))
    expect(onPick).toHaveBeenCalledWith('app/a/x.go')
    fireEvent.click(screen.getByText('app/a'))
    expect(screen.queryByText('x.go')).toBeNull()
    fireEvent.click(screen.getByText('app/a'))
    expect(screen.getByText('x.go')).toBeTruthy()
  })
})

const patch = [
  'diff --git a/app/a/x.go b/app/a/x.go',
  '--- a/app/a/x.go',
  '+++ b/app/a/x.go',
  '@@ -1,1 +1,2 @@',
  ' one',
  '+two',
  '',
].join('\n')

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const diff = {
  repo: 'r',
  branch: 'b',
  base: 'main',
  scope: 'branch',
  patch,
  commits: [],
  untracked: [],
} as unknown as Diff

describe('DiffView', () => {
  it('shows the tree beside the cards at full width', () => {
    const { container } = render(
      <PanelContext.Provider value={false}>
        <DiffView diff={diff} />
      </PanelContext.Provider>,
    )
    expect(screen.getByText('app/a')).toBeTruthy()
    expect(container.querySelector('[id="f:app/a/x.go"]')).not.toBeNull()
  })

  it('lays the file tree out by the diff’s own column', () => {
    for (const ui of [<DiffView key="v" diff={diff} />, <DiffPane key="p" diff={diff} />]) {
      render(<PanelContext.Provider value={false}>{ui}</PanelContext.Provider>)
      const grid = screen.getByText('app/a').closest('nav')?.parentElement
      expect(grid?.parentElement?.classList.contains('@container')).toBe(true)
      cleanup()
    }
  })

  it('lists only files in the panel', () => {
    const { container } = render(
      <PanelContext.Provider value={true}>
        <DiffView diff={diff} />
      </PanelContext.Provider>,
    )
    expect(screen.queryByText('app/a')).toBeNull()
    expect(container.querySelector('[id="f:app/a/x.go"]')).toBeNull()
  })

  it('shows the lines in a Bridge tab narrower than Bridge, not in Lookout of the same width', () => {
    vi.stubGlobal('innerWidth', 864)
    try {
      render(<DiffView diff={diff} />)
      expect(screen.queryByText('two')).toBeNull()
      cleanup()
      history.replaceState(null, '', '/?in=cmux&bridge')
      render(<DiffView diff={diff} />)
      expect(screen.getByText('two')).toBeTruthy()
    } finally {
      history.replaceState(null, '', '/')
      vi.unstubAllGlobals()
    }
  })
})
