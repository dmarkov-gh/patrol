import type { ReactNode } from 'react'

import { GitBranch, SquareTerminal, Trash2 } from 'lucide-react'
import { createContext, useContext } from 'react'

import { Counts } from '../../ui/diff'
import { TypeIcon, WideMark } from '../../ui/marks'
import { type DevkubeLine } from '../../lib/devkube'
import { fullPhone } from '../../lib/entry'
import { Critter, moodOf } from '../../scene/critter'
import { moodWith, useLiveMoods, usePlayingMatch } from '../../live/reactions'
import { RowFrame } from '../../rows/parts'
import { DevkubeStatusLine } from '../../rows/status-line'
import { useBoard } from '../../lib/store'
import { type Sessions } from './shared'

import type { Event } from '../../api/journal'
import type { Acts } from '../../rows/items'
import type { TaskDetail } from '../../lib/types'

export type Repo = {
  repo: string
  dir?: string
  branch?: string
}

// The running step of the task's part on repo.
export const workerOf = (sessions: Sessions, key: string, repo: string) =>
  sessions.find(s => s.kind === 'step' && s.task === key && s.repo === repo)

const icon = 'size-3.5'

// Whether an MR or worktree event names the repo, in its payload or its text.
function concerns(e: Event, repo: string) {
  const p: unknown = e.payload
  const named = typeof p === 'object' && p !== null ? Reflect.get(p, 'repo') : undefined
  return named === repo || (e.text ?? '').split(/[\s!:]+/).includes(repo)
}

// A repo's worker as its critter; dim while none runs.
export function WorkerCritter({ worker, repo, size }: { worker?: Sessions[number]; repo: string; size: number }) {
  const b = useBoard()
  const moods = useLiveMoods()
  return (
    <span
      title={worker ? 'worker ' + worker.name : 'no worker running'}
      className={worker ? 'flex' : 'flex opacity-35 grayscale'}
    >
      <Critter
        kind="worker"
        name={worker?.name ?? repo}
        mood={worker ? moodWith(moodOf(worker, b), moods[worker.name]) : 'idle'}
        size={size}
      />
    </span>
  )
}

// The more-menu of a worktree line, the same in the panel and the wide view.
export function worktreeMenu(r: Repo, taskKey: string, detail: TaskDetail | null): Acts['menu'] {
  const args = { task: taskKey, repo: r.dir ?? '', branch: r.branch ?? '' }
  const listed = detail?.trees.some(x => x.dir === r.dir && x.branch === r.branch)
  return [
    r.dir &&
      r.branch && {
        label: 'Terminal in this worktree',
        icon: <SquareTerminal className={icon} />,
        cmd: 'console',
        args,
      },
    listed &&
      r.dir &&
      r.branch && {
        label: 'Remove worktree',
        icon: <Trash2 className={icon} />,
        cmd: 'worktree-remove',
        args,
        tone: 'fail',
        confirm: 'Remove the worktree? Uncommitted edits are lost; the branch stays.',
      },
  ]
}

export const treeId = (r: Pick<Repo, 'dir' | 'branch'>) => (r.dir && r.branch ? r.dir + ':' + r.branch : '')

// The cap of the key that presses the Diff button under it.
export const DiffCap = createContext<ReactNode>(null)

// A worktree's line: `repo · branch suffix`, its size, menu and devkube lines; its Diff button shows the diff.
export function TreeLine({
  r,
  taskKey,
  detail,
  sel,
  onDiff,
  devkubes,
  toWide,
}: {
  r: Repo
  taskKey: string
  detail: TaskDetail | null
  sel?: string
  onDiff: (tree: string) => void
  devkubes: DevkubeLine[]
  toWide: boolean // the Diff button opens Bridge
}) {
  const touched = usePlayingMatch('repo', e => e.task === taskKey && concerns(e, r.repo))
  const count = detail?.trees.find(x => x.dir === r.dir && x.branch === r.branch)
  const cap = useContext(DiffCap)
  const tree = treeId(r)
  const suffix = r.branch?.startsWith(taskKey + '-') ? r.branch.slice(taskKey.length + 1) : (r.branch ?? '')
  return (
    <RowFrame
      active={!!tree && tree === sel}
      className={touched ? 'bg-accent/10' : undefined}
      lead={<TypeIcon icon={GitBranch} tone="idle" small title="worktree" />}
      title={
        <span className="font-mono" title={r.branch}>
          {r.repo}
          {suffix && <span className="text-mute"> · {suffix}</span>}
        </span>
      }
      titleClass="text-12h font-normal"
      end={
        <>
          {count && <Counts add={count.adds} del={count.dels} className="text-12" />}
          {tree && (toWide || !fullPhone()) && (
            <button
              type="button"
              onClick={() => onDiff(tree)}
              title={toWide ? 'Diff (opens in Bridge)' : 'Diff'}
              data-page-act
              data-diff-open={tree}
              className="inline-flex h-6 flex-none cursor-pointer items-center gap-1 rounded-md border border-line px-1.5 text-12 text-mute hover:bg-hover hover:text-fg"
            >
              Diff
              {cap}
              {toWide && <WideMark />}
            </button>
          )}
        </>
      }
      acts={{ inline: [], menu: worktreeMenu(r, taskKey, detail) }}
    >
      {devkubes.length > 0 && (
        <div className="mt-0.5 flex min-w-0 flex-col gap-0.5">
          {devkubes.map(l => (
            <DevkubeStatusLine key={l.ns} l={l} />
          ))}
        </div>
      )}
    </RowFrame>
  )
}
