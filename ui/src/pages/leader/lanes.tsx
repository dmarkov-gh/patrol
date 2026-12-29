import clsx from 'clsx'
import { Ban } from 'lucide-react'
import { motion } from 'motion/react'
import { useContext, useId, type ReactNode } from 'react'

import { tipOf } from '../../crew/tiles'
import { useBefore } from '../../lib/before'
import { useWidth } from '../../lib/route'
import { useTextScale } from '../../lib/text-size'
import { StageMark } from '../steward/shared'
import { CompactLane, LaneLine, LaneRow, REF, refVar, StageTrack, type DotTone, type Track } from './compact'
import { RUN_SLOT } from './run-control'

import type { Tone } from '../../lib/types'
import type { MenuItem } from '../../ui/menu'

export type CellStatus = 'done' | 'current' | 'skipped' | 'todo'

export type StageLane = {
  key: string
  refText: string
  to: string
  title?: string // the ref's tip
  at: number // index of the current stage
  tone: Tone
  asks?: boolean // the current stage waits for the user
  unlabeled?: boolean // no stage label, whatever the width
  doers?: ReactNode // over the current stage
  reserve?: boolean // keep the doer row without doers
  mark?: ReactNode // in place of the current stage's dot
  status?: (stage: string, n: number) => CellStatus
  failed?: (stage: string, n: number) => boolean // a stage whose last run failed
  tips?: (stage: string, n: number) => string | undefined // a cell's tip; none keeps `stage · status`
  grow?: ReactNode // full lanes: a block under the lane from the current stage to the track's end
  badge?: (stage: string, n: number) => ReactNode // full lanes: a mark beside a stage's label
  act?: ReactNode // full lanes: the run control, in a RUN_SLOT + STEP_SLOT slot at the end of line 1 with `menu`
  menu?: ReactNode // the step menu: before the run control in full lanes, after `end` in compact ones
  name?: string // compact lanes: the title shown after the ref
  end?: ReactNode // compact lanes: what needs attention, at the end of line 1
  meta?: ReactNode // compact lanes: muted facts after the dots
  head?: ReactNode // compact lanes: the doer's 16px head on the current dot
  below?: ReactNode // compact lanes: a block under the lane, in place of `grow`
  label?: string // the current stage's word in place of its id
  peek?: ReactNode // compact lanes: the hover card on the ref
  acts?: MenuItem[] // compact lanes: its actions as a desk's record row
  card?: (stage: string, n: number) => ReactNode // a track's step card, on hover and focus
}

export const STEP_SLOT = 32

export const LANES_MAX = 4

// A doer over its stage, in every leader lane and item stepper.
export const useDoerSize = () => (useWidth() < 480 ? 22 : 26)

// Whether every stage label fits beside its connectors at this width; else only the current one keeps its label.
function useLabelsFit(stages: string[], full?: boolean) {
  const width = useWidth()
  const scale = useTextScale()
  if (width < 480) return false
  return stages.reduce((n, s) => n + s.length * 6.2 * scale + 30, 0) <= (full ? width - 24 : Math.min(width, 640) - 100)
}

const line = (done: boolean, hidden: boolean, tight: boolean) =>
  clsx('h-px flex-1', tight ? 'min-w-0' : 'min-w-1.5', hidden && 'invisible', done ? 'bg-done' : 'bg-line')

function labelTone(st: CellStatus, tone: Tone, failed?: boolean) {
  if (st === 'skipped') return 'text-faint line-through'
  if (failed) return clsx('t-fail tone', st === 'current' && 'font-medium')
  if (st === 'current') return tone === 'idle' ? 'font-medium text-fg' : clsx('tone font-medium', 't-' + tone)
  return 'text-mute'
}

// The current stage's dot; with a `glide` id it moves to the lane's next stage and pulses.
function Now({ glide, className }: { glide?: string; className: string }) {
  const dot = clsx('size-1.5 rounded-full', className)
  if (!glide) return <span className={dot} />
  return (
    <motion.span
      layoutId={glide}
      transition={{ duration: 0.18, ease: 'easeOut' }}
      className={clsx(dot, 'motion-safe:animate-pulse')}
    />
  )
}

function Mark({
  st,
  tone,
  asks,
  failed,
  mark,
  glide,
}: {
  st: CellStatus
  tone: Tone
  asks?: boolean
  failed?: boolean
  mark?: ReactNode
  glide?: string
}) {
  if (st === 'skipped') return <Ban className="size-2.5 text-faint" />
  if (st === 'current' && asks) return <StageMark done={false} failed={false} stuck={false} at ask />
  if (failed) return <StageMark done={false} failed stuck={false} at={false} />
  if (st === 'current' && mark) return mark
  if (st === 'current' && tone === 'idle') return <Now glide={glide} className="bg-fg" />
  if (st === 'current') return <Now glide={glide} className={clsx('bg-[var(--t)]', 't-' + tone)} />
  return <StageMark done={st === 'done'} failed={false} stuck={false} at={false} />
}

const statusAt =
  (l: StageLane) =>
  (_: string, n: number): CellStatus => {
    if (n === l.at) return 'current'
    return n < l.at ? 'done' : 'todo'
  }

const laneStatus = (l: StageLane) => l.status ?? statusAt(l)

// The stages a shown lane is current on.
const currentStages = (shown: StageLane[], stages: string[]) =>
  stages.map((s, n) => shown.some(l => laneStatus(l)(s, n) === 'current'))

// Whether the ref column, the current labels and a 16px mark per stage fit this width.
function nowLabelsFit(
  width: number,
  textScale: number,
  stages: string[],
  now: boolean[],
  shown: StageLane[],
  full?: boolean,
) {
  const refs = full ? 0 : Math.max(...shown.map(l => Math.min(144, Math.ceil(l.refText.length * 7.2) + 8)))
  const word = (s: string, n: number) =>
    Math.max(...shown.filter(l => laneStatus(l)(s, n) === 'current').map(l => (l.label ?? s).length))
  const labels = stages.reduce((n, s, i) => (now[i] ? n + Math.ceil(word(s, i) * 6.2) + 4 : n), 0)
  return (refs + stages.length * 16 + labels) * textScale <= Math.min(width, 640) - 37
}

// One stage cell: the doers over it, then its mark and label between the connectors to its neighbours.
function StageCell({
  stage,
  word,
  st,
  prev,
  first,
  last,
  tone,
  asks,
  failed,
  labels,
  nowLabel = true,
  tight = false,
  doers,
  mark,
  doerRow,
  tip,
  glide,
  badge,
  trunk,
}: {
  stage: string
  word?: string // the current stage's label in place of `stage`
  st: CellStatus
  prev?: CellStatus // the stage before: its connector is done when it is
  first: boolean
  last: boolean
  tone: Tone
  asks?: boolean
  failed?: boolean // the stage's last run failed: an X, unless the stage asks
  labels: boolean
  nowLabel?: boolean // the current stage keeps its label when the others have none
  tight?: boolean // connectors shrink to nothing so the cell needs only its mark
  doers?: ReactNode
  mark?: ReactNode // the current stage's mark in place of its dot
  doerRow?: number // the doer row's height; none without
  tip?: string
  glide?: string // the current dot's layout id: it glides to the lane's next stage
  badge?: ReactNode // beside the label
  trunk?: boolean // a connector from the mark down to the lane's grow block
}) {
  const now = st === 'current'
  return (
    <span data-stepper className="flex min-w-0 flex-col" title={tip ?? `${stage} · ${st}`}>
      {doerRow !== undefined && (
        <span className="flex items-end justify-center gap-0.5" style={{ height: doerRow }}>
          {now && doers}
        </span>
      )}
      <span className="flex h-[18px] min-w-0 items-center text-meta leading-[18px]">
        <span className={line(prev === 'done' || st === 'done', first, tight)} />
        <span className={clsx('flex min-w-0 items-center gap-1', labels ? 'px-1' : 'px-0.5')}>
          <span className="relative flex size-3 flex-none items-center justify-center">
            <Mark st={st} tone={tone} asks={now && asks} failed={failed} mark={mark} glide={glide} />
            {trunk && <span aria-hidden className="absolute top-full left-1/2 h-3.5 w-px -translate-x-1/2 bg-line" />}
          </span>
          {(labels || (now && nowLabel)) && (
            <span className={clsx('whitespace-nowrap', labelTone(st, tone, failed && !(now && asks)))}>
              {(now && word) || stage}
            </span>
          )}
          {badge && <span className="flex flex-none items-center gap-1 whitespace-nowrap">{badge}</span>}
        </span>
        <span className={line(st === 'done', last, tight)} />
      </span>
    </span>
  )
}

function Lane({
  l,
  stages,
  labels,
  nowLabel,
  size,
  full,
  glide,
  slot,
}: {
  l: StageLane
  stages: string[]
  labels: boolean
  nowLabel: boolean
  size: number
  full?: boolean
  glide: string
  slot: boolean // a RUN_SLOT + STEP_SLOT wide slot ends line 1, empty without `act`
}) {
  const status = laneStatus(l)
  const cells = stages.map((s, n) => status(s, n))
  return (
    <div className="col-span-full grid grid-cols-subgrid items-end">
      <span
        data-stepper={full ? undefined : true}
        className={clsx(
          'flex gap-2 self-end',
          full ? 'col-span-full h-[18px] w-0 min-w-full items-center phone:h-auto' : 'min-w-0 items-baseline pr-2',
        )}
      >
        <a
          data-list-row
          href={l.to}
          title={l.title}
          className="max-w-[9rem] flex-none truncate font-mono text-12 leading-[18px] text-accent hover:underline"
        >
          {l.refText}
        </a>
        {full && l.title && (
          <span title={l.title} className="min-w-0 flex-1 truncate text-12 leading-[18px] text-mute">
            {l.title}
          </span>
        )}
        {slot && (
          <span
            className="ml-auto flex h-[18px] flex-none items-center justify-end phone:h-auto"
            style={{ width: RUN_SLOT + STEP_SLOT }}
          >
            {l.menu}
            {l.act}
          </span>
        )}
      </span>
      {stages.map((s, n) => (
        <StageCell
          key={s}
          stage={s}
          word={l.label}
          st={cells[n]}
          prev={cells[n - 1]}
          first={n === 0}
          last={n === stages.length - 1}
          tone={l.tone}
          asks={l.asks}
          failed={l.failed?.(s, n)}
          labels={labels && !l.unlabeled}
          nowLabel={nowLabel && !l.unlabeled}
          tight={!labels}
          doers={l.doers}
          mark={l.mark}
          doerRow={full || l.doers || l.reserve ? size : undefined}
          tip={l.tips?.(s, n)}
          glide={glide}
          badge={full ? l.badge?.(s, n) : undefined}
          trunk={full && !!l.grow && n === l.at}
        />
      ))}
      {full && l.grow && (
        <div className="w-0 min-w-full pt-1 pb-1.5" style={{ gridColumn: `${Math.max(l.at, 0) + 1} / -1` }}>
          {l.grow}
        </div>
      )}
    </div>
  )
}

const dotTone = (l: StageLane): DotTone => {
  if (l.tone === 'you' || l.asks) return 'you'
  return l.tone === 'fail' || l.tone === 'idle' ? l.tone : 'work'
}

// A lane whose current stage `status` marks done is settled: no current dot, the checks follow `status`.
export const trackOf = (l: StageLane, stages: string[]): Track => {
  const settled = l.status?.(stages[l.at], l.at) === 'done'
  const { card } = l
  return {
    peek: card && (n => card(stages[n], n)),
    steps: stages,
    at: settled ? -1 : l.at,
    tone: dotTone(l),
    asks: l.asks,
    label: l.label,
    done: settled ? n => l.status?.(stages[n], n) === 'done' : undefined,
    skipped: n => l.status?.(stages[n], n) === 'skipped',
    failed: n => !!l.failed?.(stages[n], n),
  }
}

// A lane per item in work over shared stage tracks; `full`: all of them, with grow blocks and badges.
export function StageLanes({
  lanes,
  stages,
  max = LANES_MAX,
  full,
  mini,
}: {
  lanes: StageLane[]
  stages: string[]
  max?: number
  full?: boolean
  mini?: boolean // hero lanes: the ref and a wordless track on one line
}) {
  const before = useBefore()
  const slot = !!full && lanes.some(l => !!l.act)
  const labels = useLabelsFit(stages, full)
  const size = useDoerSize()
  const width = useWidth()
  const textScale = useTextScale()
  const id = useId()
  const line = useContext(LaneRow) !== undefined
  if (!lanes.length) return null
  if (line && !full)
    return (
      <LaneLine
        items={lanes.map(l => ({
          key: l.key,
          link: (
            <a href={l.to} title={tipOf(l.refText, l.title)} className="truncate hover:underline">
              {l.refText}
            </a>
          ),
          title: l.name ?? l.title,
          track: trackOf(l, stages),
        }))}
      />
    )
  if (full && !before)
    return (
      <div className="flex flex-col">
        {lanes.map(l => (
          <CompactLane
            key={l.key}
            refText={l.refText}
            to={l.to}
            title={l.name ?? l.title ?? ''}
            tip={l.title}
            end={
              l.menu ? (
                <>
                  {l.end}
                  {l.menu}
                </>
              ) : (
                l.end
              )
            }
            quiet={l.tone === 'idle'}
            track={trackOf(l, stages)}
            head={l.head}
            meta={l.meta}
            run={l.act}
            peek={l.peek}
            below={l.below}
            acts={l.acts}
          />
        ))}
      </div>
    )
  if (mini && !before)
    return (
      <div
        data-stepper
        className="mt-2 flex flex-col gap-1.5"
        style={refVar(Math.min(14, Math.max(...lanes.slice(0, max).map(l => l.refText.length))))}
      >
        {lanes.slice(0, max).map(l => (
          <div key={l.key} className="flex min-w-0 items-center gap-2 text-12">
            <a data-list-row href={l.to} title={l.title} className={clsx(REF, 'flex-none truncate hover:underline')}>
              {l.refText}
            </a>
            <StageTrack t={trackOf(l, stages)} density="mini" />
          </div>
        ))}
      </div>
    )
  const shown = full ? lanes : lanes.slice(0, max)
  const now = currentStages(shown, stages)
  const nowLabel = labels || nowLabelsFit(width, textScale, stages, now, shown, full)
  const roomy = (n: number) => !!full && shown.some(l => !!l.badge?.(stages[n], n))
  const track = (n: number) =>
    labels || (nowLabel && now[n]) || roomy(n) ? 'minmax(max-content, 1fr)' : 'minmax(0, 1fr)'
  return (
    <div
      className={clsx('grid w-full items-end gap-y-1.5', !full && 'mt-2')}
      style={{ gridTemplateColumns: `${full ? '' : 'max-content '}${stages.map((_, n) => track(n)).join(' ')}` }}
    >
      {shown.map(l => (
        <Lane
          key={l.key}
          l={l}
          stages={stages}
          labels={labels}
          nowLabel={nowLabel}
          size={size}
          full={full}
          glide={id + l.key}
          slot={slot}
        />
      ))}
    </div>
  )
}
