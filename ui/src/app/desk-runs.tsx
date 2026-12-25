import { ExternalLink, Play } from 'lucide-react'

import { plainLine } from '../lib/markdown'
import { areaOf } from '../pages/areas/areas'
import { leaderName, leaderOf, runsOf } from '../pages/leader/leader'
import { Meta } from '../rows/parts'
import { Md } from '../ui/chat'
import { Age, Until } from '../ui/marks'
import { RecordLink, recordHref } from '../ui/record-link'
import { uniqueItems, type DeskGroup, type DeskItem } from './desk-shell'

import type { Board, Tone } from '../lib/types'
import type { MenuItem } from '../ui/menu'

type AreaRun = NonNullable<ReturnType<typeof runsOf>>[number]
type Planned = NonNullable<Board['leaders'][number]['next']>[number]

export type DeskRun<R extends DeskItem = DeskItem<'run'>> = { item: R; ended: boolean }

const i = 'size-3.5'

const GOOD = new Set(['clean', 'answer'])
const NEUTRAL = new Set(['findings', 'closed'])

function resultTone(result: string): Tone {
  if (GOOD.has(result)) return 'done'
  return NEUTRAL.has(result) ? 'idle' : 'fail'
}

const runKey = (r: AreaRun) => 'run:' + r.id
const plannedKey = (role: string, n: Planned) => ['next', role, n.kind, n.name].join(':')

function plannedState(n: Planned) {
  if (n.ended) return 'ended'
  return n.start ? 'running' : 'planned'
}

// A leader's runs, begun and planned; a planned deep pass that runs is its run's row. `alone`: a desk of this leader's
// runs only, whose refs name the run.
export function leaderRuns(b: Board, role: string, alone = false): DeskRun[] {
  const runs = runsOf(b, role) ?? []
  const next = leaderOf(b, role)?.next ?? []
  const who = leaderName(b, role)
  const open = runs.some(r => !r.ended)
  return [
    ...runs.map((r): DeskRun => ({
      ended: !!r.ended,
      item: {
        key: runKey(r),
        kind: 'run',
        of: runKey(r),
        ref: alone ? r.kind : who,
        title: plainLine(r.output.report) || r.kind,
        state: r.ended ? r.result || 'ended' : 'running',
        tone: r.ended ? resultTone(r.result ?? 'clean') : 'work',
        at: r.ended ?? r.started,
        yours: false,
      },
    })),
    ...next
      .filter(n => !(n.kind === 'deep' && n.start && open))
      .map((n): DeskRun => {
        const state = plannedState(n)
        return {
          ended: !!n.ended,
          item: {
            key: plannedKey(role, n),
            kind: 'run',
            of: plannedKey(role, n),
            ref: alone ? n.name : who,
            title: alone ? n.does : n.name,
            state,
            tone: state === 'running' ? 'work' : 'idle',
            at: n.ended ?? n.start,
            due: state === 'planned' ? n.at : undefined,
            yours: false,
          },
        }
      }),
  ]
}

// What a `run` row stands for: a begun run or a planned one.
export function runOfKey(b: Board, key: string): { role: string; run?: AreaRun; next?: Planned } | undefined {
  for (const l of b.leaders) {
    const run = runsOf(b, l.role)?.find(r => runKey(r) === key)
    const next = l.next?.find(n => plannedKey(l.role, n) === key)
    if (run || next) return { role: l.role, run, next }
  }
  return undefined
}

const soonRank = (r: DeskItem) => {
  if (r.yours) return 0
  return r.due ? 2 : 1
}

// The groups of a desk's `runs` view.
export function runGroups<R extends DeskItem>(all: DeskRun<R>[]): DeskGroup<R>[] {
  const soon = all.filter(r => !r.ended).map(r => r.item)
  const past = all.filter(r => r.ended).map(r => r.item)
  return [
    {
      id: 'soon',
      title: 'Soon',
      tone: 'work',
      empty: 'No run is planned.',
      rows: soon.sort((a, z) => soonRank(a) - soonRank(z) || (a.due ?? 0) - (z.due ?? 0)),
    },
    { id: 'results', title: 'Results', rows: past.sort((a, z) => (z.at ?? 0) - (a.at ?? 0)) },
  ]
}

export function runActs(b: Board, key: string): MenuItem[] {
  const found = runOfKey(b, key)
  const deep = found?.next?.kind === 'deep' && !found.next.start && !areaOf('area:' + found.role, b.areas)?.deep_due
  return uniqueItems([
    !!found?.run && {
      label: 'Open the run',
      icon: <ExternalLink className={i} />,
      href: recordHref('area_run', found.run.id),
    },
    deep && {
      label: 'Deep pass',
      icon: <Play className={i} />,
      cmd: 'area-deep',
      args: { name: found.role },
      title: 'Queue a deep pass',
    },
  ])
}

export function RunBody({ b, id }: { b: Board; id: string }) {
  const found = runOfKey(b, id)
  if (!found) return null
  const { role, run: r, next } = found
  return (
    <div className="flex flex-col gap-3 px-3">
      <Meta
        items={[
          leaderName(b, role),
          r?.kind ?? next?.kind,
          r?.result,
          r && (
            <span key="started">
              started <Age epoch={r.started} />
            </span>
          ),
          next?.at && !next.start && (
            <span key="in">
              in <Until epoch={next.at} />
            </span>
          ),
          r && <RecordLink key="run" kind="run" id={r.id} href={recordHref('area_run', r.id)} />,
        ]}
      />
      {next && <p className="text-body">{next.does}</p>}
      {r?.output.report && <Md className="max-w-[60rem] text-body">{r.output.report}</Md>}
      {r && !r.output.report && (
        <p className="text-12h text-faint">{r.ended ? 'No report.' : 'It reports when it ends.'}</p>
      )}
    </div>
  )
}
