import { ExternalLink, Play } from 'lucide-react'

import { EndClosed, KindCall, KindChat, KindDeep, KindMessage, ResAnswer, ResClean, ResFindings } from '../api/area'
import { plainLine } from '../lib/markdown'
import { areaOf, deepReason } from '../pages/areas/areas'
import { leaderName, leaderOf, runsOf, STEWARD } from '../pages/leader/leader'
import { Meta, ToneText } from '../rows/parts'
import { Md } from '../ui/chat'
import { Ahead } from '../ui/desk'
import { ageOf } from '../ui/marks'
import { RecordLink, recordHref } from '../ui/record-link'
import { uniqueItems, type DeskGroup, type DeskItem } from './desk-shell'

import type { Board, Tone } from '../lib/types'
import type { MenuItem } from '../ui/menu'

type AreaRun = NonNullable<ReturnType<typeof runsOf>>[number]
type Planned = NonNullable<Board['leaders'][number]['next']>[number]

export type DeskRun<R extends DeskItem = DeskItem<'run'>> = { item: R; ended: boolean }

const i = 'size-3.5'

const RUN_TYPE: Partial<Record<string, string>> = {
  [KindMessage]: 'reply',
  [KindDeep]: 'deep pass',
  [KindChat]: 'chat',
  [KindCall]: 'job failed',
}

const TYPE_WORDS: Partial<Record<string, string>> = {
  reply: 'Reply to a message',
  check: 'Check',
  'deep pass': 'Deep pass',
  chat: 'Chat',
  'job failed': 'Failed job',
}

const RUN_ABOUT: Partial<Record<string, string>> = {
  reply: 'decided and filed on a message',
  'deep pass': 'found reading everything it owns',
  chat: 'did after a chat with you',
  'job failed': 'did about a failed job',
}

const RUN_DOING: Partial<Record<string, string>> = {
  reply: 'is deciding and filing on a message',
  'deep pass': 'is looking for in everything it owns',
  chat: 'is doing after a chat with you',
  'job failed': 'is doing about a failed job',
}

const runAbout = (r: AreaRun) =>
  r.ended ? (RUN_ABOUT[runType(r)] ?? 'did on this run') : (RUN_DOING[runType(r)] ?? 'is doing on this run')

// A run's title before it has a report.
const RUN_DOES: Partial<Record<string, string>> = {
  reply: 'Answers a message',
  'deep pass': 'Reads everything it owns',
  chat: 'Follows up a chat with you',
  'job failed': 'Looks into a job that failed',
}

const runType = (r: AreaRun) => RUN_TYPE[r.kind] ?? r.kind
const plannedType = (n: Planned) => (n.kind === 'deep' ? 'deep pass' : 'check')

const DID = ['issues', 'instructions', 'asks', 'checks', 'sent', 'actions', 'settings', 'acted', 'doc_commit'] as const

function outcomeWord(r: AreaRun) {
  if (!r.ended) return 'running'
  if (r.result === ResFindings || DID.some(k => r.outcome[k]?.length)) return 'acted'
  if (r.result === ResClean || r.result === ResAnswer) return 'no action'
  return r.result === EndClosed ? 'closed' : 'failed'
}

const OUTCOME_TONE: Partial<Record<string, Tone>> = { running: 'work', failed: 'fail' }

const runKey = (r: AreaRun) => 'run:' + r.id
const plannedKey = (role: string, n: Planned) => ['next', role, n.kind, n.name].join(':')

function plannedState(n: Planned): 'running' | 'planned' | 'ended' {
  if (n.start && !n.ended) return 'running'
  return n.at || n.kind === 'deep' || !n.start ? 'planned' : 'ended'
}

function plannedWord(n: Planned) {
  if (plannedState(n) === 'running') return 'running'
  if (n.kind === 'deep') return 'when due'
  return n.ended ? 'last ' + ageOf(n.ended) : ''
}

// A leader's runs, begun and planned; a planned deep pass that runs is its run's row.
export function leaderRuns(b: Board, role: string): DeskRun[] {
  const runs = runsOf(b, role) ?? []
  const next = leaderOf(b, role)?.next ?? []
  const deepDoes = next.find(n => n.kind === 'deep')?.does
  const open = runs.some(r => !r.ended && r.kind === KindDeep)
  return [
    ...runs.map((r): DeskRun => {
      const state = outcomeWord(r)
      return {
        ended: !!r.ended,
        item: {
          key: runKey(r),
          kind: 'run',
          of: runKey(r),
          ref: runType(r),
          title:
            plainLine(r.output.report) || (r.kind === KindDeep && deepDoes) || (RUN_DOES[runType(r)] ?? runType(r)),
          state,
          tone: OUTCOME_TONE[state] ?? 'idle',
          at: r.ended ?? r.started,
          yours: false,
          log: true,
        },
      }
    }),
    ...next
      .filter(n => !(n.kind === 'deep' && open && plannedState(n) === 'running'))
      .map((n): DeskRun => {
        const state = plannedState(n)
        return {
          ended: state === 'ended',
          item: {
            key: plannedKey(role, n),
            kind: 'run',
            of: plannedKey(role, n),
            ref: plannedType(n),
            title: n.does,
            state: plannedWord(n),
            tone: state === 'running' ? 'work' : 'idle',
            at: { running: n.start, ended: n.ended, planned: undefined }[state],
            due: state === 'planned' ? n.at : undefined,
            yours: false,
            log: true,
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

// The groups of a desk's `log` view; `note` says what the Next ones are.
export function runGroups<R extends DeskItem>(all: DeskRun<R>[], note: string): DeskGroup<R>[] {
  const soon = all.filter(r => !r.ended).map(r => r.item)
  const past = all.filter(r => r.ended).map(r => r.item)
  return [
    {
      id: 'next',
      title: 'Next · ' + note,
      tone: 'work',
      empty: 'Nothing is planned.',
      rows: soon.sort((a, z) => soonRank(a) - soonRank(z) || (a.due ?? 0) - (z.due ?? 0)),
    },
    { id: 'done', title: 'Done', rows: past.sort((a, z) => (z.at ?? 0) - (a.at ?? 0)) },
  ]
}

export function runActs(b: Board, key: string): MenuItem[] {
  const found = runOfKey(b, key)
  const card = found?.next?.kind === 'deep' ? areaOf('area:' + found.role, b.areas) : undefined
  return uniqueItems([
    !!found?.run && {
      label: 'Open the run',
      icon: <ExternalLink className={i} />,
      href: recordHref('area_run', found.run.id),
    },
    !!found &&
      !!card && {
        label: 'Deep pass',
        icon: <Play className={i} />,
        cmd: 'area-deep',
        args: { name: found.role },
        title: 'Queue a deep pass',
        disabled: deepReason(card),
      },
  ])
}

export function RunBody({ b, id }: { b: Board; id: string }) {
  const found = runOfKey(b, id)
  if (!found) return null
  const { role, run: r, next } = found
  const who = leaderName(b, role)
  const type = r ? runType(r) : next && plannedType(next)
  const finds = role === STEWARD ? 'comes to the queue as issues' : 'goes to ' + who
  const starts = !!next && (!!next.at || next.kind === 'deep' || plannedState(next) === 'running')
  const planned = starts ? `It starts by itself; what it finds ${finds}.` : 'It is not planned to start now.'
  return (
    <div className="flex flex-col gap-3 px-3">
      <Meta
        items={[
          type && (TYPE_WORDS[type] ?? type),
          who,
          next?.kind === 'deep' && plannedState(next) !== 'running' && 'when due',
          next?.every && `every ${next.every}`,
          !!next?.at && (
            <span key="in">
              next <Ahead epoch={next.at} />
            </span>
          ),
          r && <RecordLink key="run" kind="run" id={r.id} href={recordHref('area_run', r.id)} />,
          r && outcomeWord(r) === 'failed' && (
            <ToneText key="result" tone="fail">
              {r.result || 'no result'}
            </ToneText>
          ),
        ]}
      />
      {next && <p className="text-body">{next.does}.</p>}
      <p className="text-body">{r ? `What ${who} ${runAbout(r)}.` : planned} Nothing here waits for you.</p>
      {r?.output.report && <Md className="max-w-[60rem] text-body">{r.output.report}</Md>}
      {r && !r.output.report && (
        <p className="text-12h text-faint">{r.ended ? 'No report.' : 'It reports when it ends.'}</p>
      )}
    </div>
  )
}
