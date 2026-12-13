// @vitest-environment node
import { describe, expect, it } from 'vitest'

import sidebar from '../../../cmux/patrol.js?raw'

const from = sidebar.indexOf('function syncTarget')
const to = sidebar.indexOf('const GROUP_INDENT')
const syncTarget: (syncs: string[] | undefined, dir: string | undefined) => string | null = new Function(
  `${sidebar.slice(from, to)}\nreturn syncTarget`,
)()

const syncs = ['/r/grp/svc', '/r/grp/svc/.claude/worktrees/stray']

describe('syncTarget', () => {
  it('returns a listed checkout and a listed unowned worktree', () => {
    expect(syncTarget(syncs, '/r/grp/svc')).toBe('/r/grp/svc')
    expect(syncTarget(syncs, '/r/grp/svc/.claude/worktrees/stray')).toBe('/r/grp/svc/.claude/worktrees/stray')
  })

  it('strips trailing slashes from the folder', () => {
    expect(syncTarget(syncs, '/r/grp/svc/')).toBe('/r/grp/svc')
  })

  it('matches exactly: a subdirectory and a part worktree inside a checkout get nothing', () => {
    expect(syncTarget(syncs, '/r/grp/svc/internal')).toBeNull()
    expect(syncTarget(syncs, '/r/grp/svc/.claude/worktrees/AB-1-api')).toBeNull()
  })

  it('returns null for an unlisted, an empty or a missing folder and for missing syncs', () => {
    expect(syncTarget(syncs, '/r/other')).toBeNull()
    expect(syncTarget(syncs, '')).toBeNull()
    expect(syncTarget(syncs, undefined)).toBeNull()
    expect(syncTarget(undefined, '/r/grp/svc')).toBeNull()
  })
})
