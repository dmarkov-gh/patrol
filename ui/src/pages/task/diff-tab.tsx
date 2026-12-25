import clsx from 'clsx'
import { RefreshCw } from 'lucide-react'
import { useContext, useEffect, useState } from 'react'

import { getDiff } from '../../lib/api'
import { DiffPane, DiffView } from '../../ui/diff'
import { errorText } from '../../lib/error'
import { Pane } from '../../ui/widget'
import { TaskFixture } from './shared'

import type { Diff } from '../../lib/types'

// A worktree's diff, `sel` being `dir:branch`, in the scope the user picked.
export function useTreeDiff(taskKey: string, sel: string | undefined) {
  const fixed = useContext(TaskFixture)?.diff
  const id = sel ?? ''
  const [repo, branch] = [id.slice(0, id.indexOf(':')), id.slice(id.indexOf(':') + 1)]
  const [diff, setDiff] = useState<Diff | null>(null)
  const [failed, setFailed] = useState<{ k: string; err: string } | null>(null)
  const [n, setN] = useState(0)
  const [asked, setAsked] = useState<[string, string]>(['', ''])
  const tree = repo + '\0' + branch
  const scope = asked[0] === tree ? asked[1] : 'branch'
  const k = [taskKey, tree, scope, n].join('\0')
  useEffect(() => {
    if (!repo) return
    let live = true
    getDiff(taskKey, repo, branch, scope)
      .then(d => live && (setDiff(d), setFailed(null)))
      .catch((e: unknown) => live && (setDiff(null), setFailed({ k, err: errorText(e) })))
    return () => {
      live = false
    }
  }, [taskKey, repo, branch, scope, k])
  return {
    diff: fixed ?? (diff && diff.repo === repo && diff.branch === branch ? diff : null),
    err: failed?.k === k ? failed.err : '',
    setScope: (m: string) => setAsked([tree, m]),
    reload: () => setN(n + 1),
  }
}

const SCOPES = [
  ['round', 'This round'],
  ['branch', 'Whole branch'],
] as const

type TreeDiff = ReturnType<typeof useTreeDiff>

// The reload of a diff and, once its branch is pushed, the switch of its scope.
export function DiffScope({ d: { diff, setScope, reload } }: { d: TreeDiff }) {
  return (
    <>
      <button
        type="button"
        onClick={reload}
        title="Reload"
        aria-label="Reload"
        className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover"
      >
        <RefreshCw className="size-3.5" />
      </button>
      {diff?.pushed && (
        <div className="flex flex-none overflow-hidden rounded-lg border border-line text-12">
          {SCOPES.map(([m, label]) => (
            <button
              key={m}
              type="button"
              onClick={() => setScope(m)}
              aria-pressed={diff.scope === m}
              className={clsx(
                'h-7 cursor-pointer px-2.5 whitespace-nowrap',
                diff.scope === m ? 'bg-hover text-fg' : 'text-faint hover:text-fg',
              )}
            >
              {label}
            </button>
          ))}
        </div>
      )}
    </>
  )
}

// The diff card of the wide Changes view, with its scope switch and reload. `stepped` suits the file keys of a column,
// whose head holds those two.
export function DiffCard({ d, empty, stepped }: { d: TreeDiff; empty?: boolean; stepped?: boolean }) {
  const { diff, err } = d
  if (empty)
    return (
      <Pane title="Diff" className="flex-1">
        <p className="px-3 py-4 text-12h text-faint">No worktrees to diff.</p>
      </Pane>
    )
  if (err)
    return (
      <Pane title="Diff" className="flex-1">
        <p className="px-3 py-3 text-12h text-fail">{err}</p>
      </Pane>
    )
  if (!diff)
    return (
      <Pane title="Diff" className="flex-1">
        <div className="flex flex-col gap-3 p-4">
          {[80, 60, 70].map(w => (
            <div key={w} className="shimmer h-4 rounded" style={{ width: w + '%' }} />
          ))}
        </div>
      </Pane>
    )
  return stepped ? <DiffView diff={diff} stepped /> : <DiffPane diff={diff} scope={<DiffScope d={d} />} />
}
