// @vitest-environment node
import { describe, expect, it } from 'vitest'

import sidebar from '../../../cmux/patrol.js?raw'

type Wt = { path: string; owner?: string; ref?: string; task?: string; devkube?: string }
type Link = { kind: string; label: string; route: string }

const from = sidebar.indexOf('function worktreeOf')
const to = sidebar.indexOf('const GROUP_INDENT')
const worktreeOf: (dir: string, list: Wt[]) => Wt | null = new Function(
  `${sidebar.slice(from, to)}\nreturn worktreeOf`,
)()
const worktreeLink: (wt: Wt) => Link = new Function(`${sidebar.slice(from, to)}\nreturn worktreeLink`)()

describe('worktreeOf', () => {
  const list: Wt[] = [{ path: '/a/wt', owner: 'task', ref: 'K-1' }, { path: '/a/wt/sub' }, { path: '/a/wt2' }]

  it('matches the path and a subdirectory', () => {
    expect(worktreeOf('/a/wt', list)?.path).toBe('/a/wt')
    expect(worktreeOf('/a/wt/src/x', list)?.path).toBe('/a/wt')
  })

  it('does not match a sibling sharing the prefix', () => {
    expect(worktreeOf('/a/wtx', list)).toBeNull()
    expect(worktreeOf('/a/wt2', list)?.path).toBe('/a/wt2')
  })

  it('prefers the longest match', () => {
    expect(worktreeOf('/a/wt/sub/deep', list)?.path).toBe('/a/wt/sub')
  })

  it('gives null for an empty dir', () => {
    expect(worktreeOf('', list)).toBeNull()
  })
})

describe('worktreeLink', () => {
  it('routes each owner', () => {
    expect(worktreeLink({ path: '/p', owner: 'part', ref: '7', task: 'K-1' })).toEqual({
      kind: 'part',
      label: 'K-1 · part 7',
      route: 'task/K-1/part/7',
    })
    expect(worktreeLink({ path: '/p', owner: 'task', ref: 'K-1', task: 'K-1' })).toEqual({
      kind: 'task',
      label: 'K-1',
      route: 'task/K-1',
    })
    expect(worktreeLink({ path: '/p', owner: 'issue', ref: '12' })).toEqual({
      kind: 'issue',
      label: '#12',
      route: 'issues/issue/12',
    })
    expect(worktreeLink({ path: '/p', owner: 'review', ref: 'r9' })).toEqual({
      kind: 'review',
      label: 'review r9',
      route: 'reviews/r9',
    })
  })

  it('gives an empty link for a lease without an owner', () => {
    expect(worktreeLink({ path: '/p', devkube: 'ns1' })).toEqual({ kind: '', label: '', route: '' })
  })
})
