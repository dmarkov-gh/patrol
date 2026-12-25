import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Check, Loader2, RefreshCw, X } from 'lucide-react'

import { useLoadedBoard } from '../../lib/store'
import { Cmd, useAction, useFlash } from '../../ui/cmd'
import { Age, ageOf, fullDate } from '../../ui/marks'
import { jobDown } from '../../lib/board'
import { Critter } from '../../scene/critter'
import { Meta, ToneText } from '../../rows/parts'
import { JobRuns } from './job-runs'
import { JobStrip } from './job-strip'
import { PatrolRow, Reason } from './row'

import type { AreaCard, Job, Tone } from '../../lib/types'
import type { DeskAct } from '../../ui/desk'

const jobRefresh = (j: Job) => {
  if (!j.paused) return 'Refresh ' + j.label
  const why = j.held ? 'held · ' + j.held : (j.feature ? j.feature + ' ' : '') + 'not live'
  return 'Refresh ' + j.label + ' once; ' + why
}
const short = (every: string) => every.replace(/(\d[hm])0s$/, '$1').replace(/(\dh)0m$/, '$1')

type Action = ReturnType<typeof useAction>

const useJobRefresh = (j: Job) =>
  useAction('refresh', { jobs: [j.name] }, { busy: j.state === 'running', track: false })

function refreshStyle(phase: Action['phase']) {
  if (phase === 'ok') return 't-done chip-t'
  if (phase === 'fail') return 't-fail chip-t'
  return 'text-mute hover:bg-hover hover:text-fg'
}

function RefreshIcon({ a }: { a: Action }) {
  if (a.busy) return <Loader2 className="size-3 animate-spin" />
  if (a.phase === 'ok') return <Check className="size-3" />
  if (a.phase === 'fail') return <X className="size-3" />
  return <RefreshCw className="size-3" />
}

function GhostRefresh({ a, title }: { a: Action; title: string }) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      aria-disabled={a.busy || undefined}
      onClick={() => !a.busy && void a.fire()}
      className={clsx(
        'flex size-6 flex-none cursor-pointer items-center justify-center rounded-md transition-colors aria-disabled:cursor-progress',
        refreshStyle(a.phase),
      )}
    >
      <RefreshIcon a={a} />
    </button>
  )
}

// Why a refresh button ignores taps: the job runs, a rerun the scheduler queued included.
const jobBusyTip = (j: Job) => j.label + ' is running; refresh opens again when the run ends'

// The next run in full; a paused job has none.
export const nextRun = (j: Job) => (j.due && !j.paused ? 'next ' + fullDate(j.due) : '')

// The last and next run in full, for a tip.
function jobDates(j: Job): string[] {
  return [j.ran ? 'last ' + fullDate(j.ran) : '', nextRun(j)].filter(Boolean)
}

// A job that missed its run: `overdue` and how long ago it was due.
const Overdue = ({ due }: { due: number }) => (
  <>
    overdue <Age epoch={due} />
  </>
)

// `held`, with why when the job names it: `held · intake off`.
const heldWord = (j: Job) => (j.held ? 'held · ' + j.held : 'held')

function jobWord(j: Job) {
  if (j.state === 'running') return 'running'
  return j.paused ? heldWord(j) : ''
}

// The feature a network job waits for and whether it is live; none for any other job.
const jobFeature = (j: Job) => (j.net && j.feature ? j.feature + (j.paused ? ' not live' : ' live') : '')

// A job's tip: its head, its last and next run, what it does one fragment a line, why it fails, and with `refresh` what the button does.
export function jobTip(j: Job, refresh?: boolean): string {
  const age = jobWord(j) || (j.ran ? ageOf(j.ran) : '')
  const head = [j.label, jobFeature(j), 'every ' + short(j.every), age].filter(Boolean).join(' · ')
  const why = j.error ?? (j.state === 'overdue' && j.due ? 'overdue ' + ageOf(j.due) : j.state)
  const sections = [
    head,
    jobDates(j).join(' · '),
    j.does.join('\n'),
    jobDown(j) ? why : '',
    refresh ? jobRefresh(j) : '',
  ]
  return sections.filter(Boolean).join('\n\n')
}

function JobRefreshButton({ j }: { j: Job }) {
  const a = useJobRefresh(j)
  return <GhostRefresh a={a} title={a.busy ? jobBusyTip(j) : jobTip(j, true)} />
}

// A refresh button for the job `name`, for a page other than Patrol's; none when the board has no such job.
export function JobRefresh({ name }: { name: string }): ReactNode {
  const j = useLoadedBoard().jobs.find(x => x.name === name)
  return j ? <JobRefreshButton j={j} /> : null
}

function RowRefresh({ j }: { j: Job }) {
  const a = useJobRefresh(j)
  return <GhostRefresh a={a} title={a.busy ? jobBusyTip(j) : jobRefresh(j)} />
}

const OWNER_PATROL = { kind: 'patrol', name: 'patrol' }

export function stateTone(j: Job): Tone | undefined {
  if (jobDown(j)) return 'fail'
  if (j.state === 'finding') return 'claude'
  if (j.state === 'running') return 'work'
  return j.paused ? 'idle' : undefined
}

export const stateWord = (j: Job) => (j.paused ? heldWord(j) : j.state)

const ownerOf = (j: Job, areas: AreaCard[]) => areas.find(a => a.area.agent === j.owner)?.area

// Whose job it is, the feature it waits for and how often it runs.
export function jobMeta(j: Job, areas: AreaCard[]) {
  const own = j.feature === j.owner ? '' : j.feature
  return [ownerOf(j, areas)?.name || j.owner, j.net ? jobFeature(j) : own, j.every ? 'every ' + short(j.every) : 'loop']
}

// Why a failing job fails; none where its state says it all.
export function jobWhy(j: Job): ReactNode {
  if (!jobDown(j)) return null
  if (!j.error && j.state === 'overdue' && j.due) return <Overdue due={j.due} />
  const why = j.error ?? j.state
  return why === stateWord(j) ? null : why
}

// The refresh of a job in a desk's menu; none for one the page cannot refresh.
export const refreshAct = (j: Job): DeskAct | undefined =>
  j.no_refresh
    ? undefined
    : {
        label: 'Refresh ' + j.label,
        letter: 'r',
        icon: <RefreshCw className="size-3.5" />,
        cmd: 'refresh',
        args: { jobs: [j.name] },
        disabled: j.state === 'running' ? jobBusyTip(j) : undefined,
      }

// The labelled refresh button of a job's column; `cue` is its key.
export const RefreshButton = ({ j, cue }: { j: Job; cue: ReactNode }) => (
  <Cmd
    cmd="refresh"
    args={{ jobs: [j.name] }}
    track={false}
    busy={j.state === 'running'}
    label="Refresh"
    cue={cue}
    title={j.state === 'running' ? jobBusyTip(j) : jobRefresh(j)}
  />
)

// A job's row: owner, feature, the strip of its last runs, state, last run, refresh unless `no_refresh`, Output, History, and why a failing one failed.
export function JobLine({ j, areas }: { j: Job; areas: AreaCard[] }) {
  const flash = useFlash(j.ran)
  const critter = ownerOf(j, areas)?.critter ?? OWNER_PATROL
  const why = jobWhy(j)
  return (
    <PatrolRow
      className={flash ? 't-done bg-t-soft' : undefined}
      lead={
        <Critter kind={critter.kind} name={critter.name} mood={j.state === 'running' ? 'busy' : 'idle'} size={20} />
      }
      title={j.label}
      titleClass={clsx(j.name.includes('/') && 'font-mono', j.paused && 'text-mute')}
      right={
        <>
          <JobStrip ticks={j.recent} />
          <ToneText tone={stateTone(j)}>{stateWord(j)}</ToneText>
          <span className="text-meta text-faint tabular-nums" title={jobDates(j).join(' · ')}>
            {j.ran ? <Age epoch={j.ran} /> : 'never'}
          </span>
          {!j.no_refresh && <RowRefresh j={j} />}
        </>
      }
    >
      <Meta items={jobMeta(j, areas)} />
      {why && <Reason>{why}</Reason>}
      {j.output && (
        <details className="mt-1">
          <summary className="cursor-pointer text-12 text-mute hover:text-fg">Output</summary>
          <pre className="mt-1 font-mono text-meta break-words whitespace-pre-wrap text-mute">{j.output}</pre>
        </details>
      )}
      <JobRuns job={j.name} />
    </PatrolRow>
  )
}
