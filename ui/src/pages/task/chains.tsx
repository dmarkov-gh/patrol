import clsx from 'clsx'
import { Check, RefreshCw } from 'lucide-react'
import { Fragment, useEffect, type ReactNode } from 'react'

import { flashTo } from '../../app/hooks'
import { rolloutChoosing, rolloutDone, serviceOf } from '../../lib/board'
import { RETRY_STEPS, retryStep, type ItemView } from '../../lib/cards'
import { devkubeLines, type DevkubeLine } from '../../lib/devkube'
import { fullPhone } from '../../lib/entry'
import { useOpensWide } from '../../lib/route'
import { useBoard } from '../../lib/store'
import { MRLine } from '../../rows/mr-row'
import { ToneText } from '../../rows/parts'
import { ReleaseLine } from '../../rows/release-row'
import { RolloutLine } from '../../rows/rollout-row'
import { DevkubeStatusLine } from '../../rows/status-line'
import { Cmd } from '../../ui/cmd'
import { Section } from '../../ui/section'
import { Pane } from '../../ui/widget'
import {
  partLabel,
  partOpen,
  partStepLabel,
  partTo,
  partTone,
  repoName,
  rolloutAcceptable,
  stepLabel,
} from './part-route'
import { TreeLine, WorkerCritter, workerOf, type Repo } from './repos'
import { RolloutAsk } from './rollout-ask'
import { treesOf, type Sessions } from './shared'

import type { Board, MRRow, ReleaseRow, RolloutRow, TaskDetail, TaskRow } from '../../lib/types'

// A part's worktree, MR, release, rollouts and devkube lines; a chain without `part` holds what no part claims.
export type Chain = {
  part?: ItemView
  repo: string
  tree?: Repo
  mr?: MRRow
  rel?: ReleaseRow
  ro: RolloutRow[]
  devkubes: DevkubeLine[]
}

const failed = (r: RolloutRow) => rolloutDone(r) && r.tone === 'fail'

const tail = (s: string) => s.split('/').at(-1) ?? s

const repoOf = (x: { name: string; repo?: string }) => (x.repo ? tail(x.repo) : serviceOf(x.name))

const names = (r: RolloutRow, url: string) => r.mr_url === url || !!r.mrs?.includes(url)

const openFirst = (ro: RolloutRow[]) => [...ro.filter(r => !rolloutDone(r)), ...ro.filter(rolloutDone)]

// The task's chains: one per part with records, then loose ones; every record lands in exactly one chain.
export function chainsOf(
  b: Board | null,
  t: TaskRow | undefined,
  taskKey: string,
  detail: TaskDetail | null,
  parts: ItemView[],
): Chain[] {
  const trees: Repo[] = treesOf(t, detail)
  const mrs = b?.mrs ?? []
  const rels = b?.releases ?? []
  const ros = b?.rollouts ?? []
  const used = new Set<object>()
  const take = <T extends object>(x: T | undefined) => {
    if (x) used.add(x)
    return x
  }
  const chains: Chain[] = []
  for (const p of parts) {
    const url = p.mr
    const free = trees.filter(x => !used.has(x) && !!p.branch && x.branch === p.branch)
    const tree = take(free.find(x => tail(x.repo) === repoName(p)) ?? free[0])
    const mr = take(url ? mrs.find(m => !used.has(m) && m.url === url) : undefined)
    const rel = take(url ? rels.find(r => !used.has(r) && r.url === url) : undefined)
    const ro = url ? ros.filter(r => !used.has(r) && names(r, url)) : []
    ro.forEach(r => used.add(r))
    if (!tree && !mr && !rel && !ro.length && !rolloutAcceptable(p)) continue
    chains.push({ part: p, repo: tree?.repo ?? repoName(p), tree, mr, rel, ro: openFirst(ro), devkubes: [] })
  }
  const loose: Chain[] = []
  const add = (repo: string, over: Partial<Chain> = {}) => {
    const c: Chain = { repo, ro: [], devkubes: [], ...over }
    loose.push(c)
    return c
  }
  for (const x of trees) if (!used.has(x)) add(x.repo, { tree: x })
  for (const m of mrs) {
    if (used.has(m) || m.key !== taskKey) continue
    const repo = repoOf(m)
    const c = loose.find(c => c.repo === repo && !c.mr && !c.rel) ?? add(repo)
    c.mr = m
  }
  for (const x of rels) {
    if (used.has(x) || x.key !== taskKey) continue
    const repo = repoOf(x)
    const c =
      loose.find(c => !c.rel && c.mr?.url === x.url) ?? loose.find(c => c.repo === repo && !c.mr && !c.rel) ?? add(repo)
    c.rel = x
  }
  for (const r of ros) {
    if (used.has(r) || r.key !== taskKey) continue
    const c = loose.find(c => [c.mr?.url, c.rel?.url].some(u => !!u && names(r, u))) ?? add(r.service)
    c.ro.push(r)
  }
  for (const c of loose) c.ro = openFirst(c.ro)
  const all = [...chains, ...loose]
  const lines = devkubeLines(b?.devkubes, taskKey)
  const home = (l: DevkubeLine) =>
    (l.repo ? (all.find(c => c.repo === l.repo && c.tree) ?? all.find(c => c.repo === l.repo)) : undefined) ?? all[0]
  const homeless: DevkubeLine[] = []
  for (const l of lines) {
    const c = home(l)
    if (c) c.devkubes.push(l)
    else homeless.push(l)
  }
  if (homeless.length) all.push({ repo: '', ro: [], devkubes: homeless })
  return all
}

// Accept for a part whose last rollout failed, and Retry rollout while that step can be retried.
function RolloutTaps({ part }: { part: ItemView }) {
  const id = part.id
  const retry = retryStep(part, RETRY_STEPS.part) === 'rollout'
  return (
    <>
      {rolloutAcceptable(part) && (
        <Cmd
          cmd="part-accept"
          args={{ id }}
          label="Accept"
          icon={<Check className="size-3.5" />}
          tone="done"
          confirm="Accept the failed rollout and mark the part done?"
        />
      )}
      {retry && (
        <Cmd
          cmd="part-retry"
          args={{ id, step: 'rollout' }}
          label={`Retry ${stepLabel('rollout')}`}
          icon={<RefreshCw className="size-3.5" />}
        />
      )}
    </>
  )
}

const tapsOf = (p: ItemView) => rolloutAcceptable(p) || retryStep(p, RETRY_STEPS.part) === 'rollout'

const ActRow = ({ children }: { children: ReactNode }) => (
  <div className="flex min-w-0 flex-col gap-2 px-3 pt-1.5 pb-1 pl-9">{children}</div>
)

const stateOf = (p: ItemView, mr?: MRRow) => partStepLabel(p, mr && [mr]) || p.state

type LineProps = {
  taskKey: string
  detail: TaskDetail | null
  sel?: string
  onDiff: (tree: string) => void
  toWide: boolean
  gated?: boolean
}

// The chain's lines: worktree, MR, release, then rollouts with the check pick and the part's rollout taps.
function ChainLines({ c, gated, ...p }: LineProps & { c: Chain }) {
  // The task's own check pick and prod deploy, which the your-move block holds.
  const held = (key?: string) => !!gated && key === p.taskKey
  const owner = c.part
  const tapAt = owner && tapsOf(owner) ? c.ro.find(failed) : undefined
  const alone = owner && rolloutAcceptable(owner) && !tapAt
  return (
    <div className="flex min-w-0 flex-col gap-1.5 [&>*]:border-t-0">
      {c.tree && <TreeLine r={c.tree} devkubes={c.devkubes} {...p} />}
      {!c.tree && c.devkubes.length > 0 && (
        <div className="flex min-w-0 flex-col gap-0.5 px-3 py-1 pl-9">
          {c.devkubes.map(l => (
            <DevkubeStatusLine key={l.ns} l={l} />
          ))}
        </div>
      )}
      {c.mr && <MRLine m={c.mr} hideKey />}
      {c.rel && !(c.rel.prod === 'manual' && held(c.rel.key)) && <ReleaseLine r={c.rel} hideKey />}
      {c.ro.map(r => {
        const choosing = rolloutChoosing(r) && !held(r.key)
        const taps = owner && r === tapAt
        return (
          <Fragment key={r.id}>
            <RolloutLine r={r} hideKey />
            {(choosing || taps) && (
              <ActRow>
                {choosing && <RolloutAsk r={r} />}
                {taps && (
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <RolloutTaps part={owner} />
                  </div>
                )}
              </ActRow>
            )}
          </Fragment>
        )
      })}
      {alone && (
        <div className="flex min-w-0 flex-wrap items-center gap-2 px-3 pt-1.5 pb-1 pl-9">
          <span className="min-w-0 flex-1 basis-32 text-12h text-mute">rollout failed</span>
          <RolloutTaps part={owner} />
        </div>
      )}
    </div>
  )
}

// One chain on the task page: its head (worker, part or repo, state) and its lines.
function ChainBlock({ c, sessions, ...p }: LineProps & { c: Chain; sessions: Sessions }) {
  const label = c.part ? partLabel(c.part) : c.repo || 'devkube'
  const state = c.part ? <ToneText tone={partTone(c.part)}>{stateOf(c.part, c.mr)}</ToneText> : 'no part'
  return (
    <div data-chain={label} className="min-w-0 border-t border-line py-2.5 first:border-t-0">
      <div data-select-row className="flex min-w-0 items-center gap-2 px-3 py-1">
        {c.part ? (
          <>
            <WorkerCritter worker={workerOf(sessions, p.taskKey, c.repo)} repo={c.repo} size={18} />
            <a
              data-select
              href={partTo(p.taskKey, c.part)}
              className="min-w-0 truncate font-mono text-body text-accent"
            >
              {label}
            </a>
          </>
        ) : (
          <span className="min-w-0 truncate font-mono text-body">{label}</span>
        )}
        <span className={clsx('ml-auto flex-none text-12', !c.part && 'text-mute')}>{state}</span>
      </div>
      <div className="mt-1 ml-[21px] min-w-0 border-l border-line">
        <ChainLines c={c} {...p} />
      </div>
    </div>
  )
}

// The task's chains, a Section in the panel and a Pane with `wide`; with `part` that part's own Chain, no head line.
export function TaskChains({
  t,
  taskKey,
  detail,
  parts,
  part,
  sessions,
  sel,
  onDiff,
  wide,
  land,
  gated,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  parts: ItemView[]
  part?: ItemView
  sessions: Sessions
  sel?: string
  onDiff: (tree: string) => void
  wide?: boolean
  land?: boolean // scrolls to and flashes the Section once a chain renders
  gated?: boolean // a your-move block holds the check pick and prod deploy
}) {
  const b = useBoard()
  const opensWide = useOpensWide()
  // The task record lags the board: a part the board has closed takes its state from there.
  const live = b?.tasks.find(x => x.key === taskKey)?.parts
  const fresh = (part ? [part] : parts).map(p => {
    const now = live?.find(x => x.id === p.id)
    return now && !partOpen(now) ? { ...p, state: now.state, route: now.route } : p
  })
  const all = chainsOf(b, t, taskKey, detail, fresh)
  const shown = all.length > 0
  useEffect(() => {
    if (land && shown) return flashTo('t-chains')
  }, [land, shown])
  // A full phone may not switch to Bridge.
  const toWide = opensWide && !wide && !fullPhone()
  const lp = { taskKey, detail, sel, onDiff, toWide, gated }
  if (part) {
    const own = all.find(c => c.part?.id === part.id)
    if (!own) return null
    const c = { ...own, devkubes: own.devkubes.filter(l => l.repo === own.repo) }
    return (
      <Section id="t-chains" title="Chain" fixed flush>
        <div className="py-1">
          <ChainLines c={c} {...lp} />
        </div>
      </Section>
    )
  }
  const blocks = all.map(c => (
    <ChainBlock
      key={(c.part ? 'p' + c.part.id : 'r' + c.repo) + (c.tree?.branch ?? '') + (c.mr?.url ?? '') + (c.ro[0]?.id ?? '')}
      c={c}
      sessions={sessions}
      {...lp}
    />
  ))
  if (wide)
    return (
      <Pane title="Chains" count={all.length} className="flex-none">
        {blocks}
        {!all.length && <p className="px-3 py-4 text-12h text-faint">No chains yet.</p>}
      </Pane>
    )
  if (!all.length) return null
  return (
    <Section id="t-chains" title="Chains" count={all.length} fixed flush>
      {blocks}
    </Section>
  )
}
