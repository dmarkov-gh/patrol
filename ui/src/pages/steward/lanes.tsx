import clsx from 'clsx'
import {
  Brain,
  Cog,
  DraftingCompass,
  Keyboard,
  Minus,
  MousePointer2,
  Pencil,
  Search,
  SquareTerminal,
  Stamp,
  Undo2,
  type LucideIcon,
} from 'lucide-react'
import { AnimatePresence, LayoutGroup, motion, useReducedMotion, type TargetAndTransition } from 'motion/react'
import { useContext, useState, type ReactNode } from 'react'

import { issueTrack, IssuePeek } from '../../features/issues'
import { useBefore } from '../../lib/before'
import { Critter } from '../../scene/critter'
import { Peek } from '../../ui/peek'
import { LaneLine, LaneRow, REF, refVar, StageTrack } from '../leader/compact'
import { BOARD_ID } from '../leader/leader'
import { openSession, sessionPage } from '../../crew/families'
import { listTip } from '../../crew/tiles'
import { closed } from '../../lib/board'
import { stepHash } from '../../lib/cards'
import { agentName } from '../../lib/names'
import { stepStage } from '../../lib/registry'
import { href, useWidth } from '../../lib/route'
import { issuePulseKind, useIssuePulse } from '../../lib/store'
import {
  first,
  idLink,
  inWork,
  skippedStages,
  SLOT_WAIT,
  StageMark,
  stageRun,
  stageTip,
  stepText,
  StuckMark,
} from './shared'

import type { IssueRow, SessionRow } from '../../lib/types'

export type Placed = {
  key: string
  tip: string
  label: string
  kind: string
  name: string
  expert?: boolean
  stage?: string
  step?: boolean
  s?: SessionRow
}

type Tool = { icon: LucideIcon; move: TargetAndTransition }

const loop = (duration: number) => ({ duration, repeat: Infinity, ease: 'easeInOut' as const })

const ROBOT: Tool = { icon: SquareTerminal, move: { opacity: [1, 0.35, 1], transition: loop(1.1) } }

// What each doer works with beside it, and how it moves.
const TYPING: Tool = { icon: Keyboard, move: { y: [0, -1.5, 0, -1, 0], transition: loop(0.6) } }

const TOOLS: Record<string, Tool> = {
  kitten: TYPING,
  coder: TYPING,
  reviewer: { icon: Search, move: { x: [-2, 2, -2], rotate: [-12, 10, -12], transition: loop(1.6) } },
  designer: { icon: MousePointer2, move: { x: [0, 3, 1, 0], y: [0, 2, 4, 0], transition: loop(2.2) } },
  sage: { icon: Brain, move: { scale: [1, 1.18, 1], opacity: [0.7, 1, 0.7], transition: loop(1.8) } },
  architect: { icon: DraftingCompass, move: { rotate: [-16, 16, -16], transition: loop(1.8) } },
  editor: { icon: Pencil, move: { x: [-2, 2, -2, 1, -2], y: [0, 1, 0, 1, 0], transition: loop(1.4) } },
  lead: { icon: Stamp, move: { y: [-3, 0, 0, -3], scale: [1, 1.15, 1, 1], transition: loop(1.2) } },
  pipeline: { icon: Cog, move: { rotate: 360, transition: { duration: 2.4, repeat: Infinity, ease: 'linear' } } },
  robot: ROBOT,
  patrol: ROBOT,
}

// The one stage rule: '' for a closed issue, the running step's stage, plan for a grooming issue with no stage.
export function stageNow(g: IssueRow, here: Placed[]) {
  if (closed(g)) return ''
  const running = g.flow?.trail?.filter(st => st.attempt === g.flow?.attempt && !st.ended).at(-1)
  const at = running && stepStage(running.step)
  if (at) return at
  if (!g.stage && (g.grooming || here.some(p => p.kind === 'lead'))) return 'plan'
  return g.stage ?? ''
}

// The tool beside a doer's critter, drawn still under reduced motion; none for a kind without one.
export function ToolMark({ kind }: { kind: string }) {
  const calm = useReducedMotion()
  const tool = TOOLS[kind]
  if (!tool) return null
  return (
    <motion.span
      aria-hidden
      className="absolute -top-0.5 -right-1.5 flex rounded-full bg-panel/80 p-px text-work"
      animate={calm ? undefined : tool.move}
    >
      <tool.icon className="size-3" strokeWidth={2.2} />
    </motion.span>
  )
}

export function Doer({ p, size }: { p: Placed; size: number }) {
  const s = p.s
  return (
    <motion.button
      layout="position"
      layoutId={'lane-' + p.key}
      initial={{ opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, y: -6, transition: { duration: 0.2 } }}
      transition={{ duration: 0.6, ease: 'easeInOut' }}
      type="button"
      aria-disabled={!s || (s.call && !sessionPage(s)) || undefined}
      onClick={() => {
        if (s) openSession(s)
      }}
      title={p.tip}
      aria-label={p.tip}
      className="relative flex cursor-pointer items-end rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none aria-disabled:cursor-default"
    >
      <Critter kind={p.kind} name={p.name} mood="busy" tone="work" size={size} />
      <ToolMark kind={p.kind} />
      {p.expert && <span aria-hidden className="absolute top-0 left-0 size-1.5 rounded-full bg-mute" />}
    </motion.button>
  )
}

const doerRowHeight = (size: number) => (size * 58) / 64

export function DoerRow({ doers, size, cap }: { doers: Placed[]; size: number; cap: number }) {
  return (
    <div className="flex items-end justify-center gap-0.5" style={{ height: doerRowHeight(size) }}>
      <AnimatePresence mode="popLayout">
        {doers.slice(0, cap).map(p => (
          <Doer key={p.key} p={p} size={size} />
        ))}
      </AnimatePresence>
      {doers.length > cap && (
        <span className="pb-1 text-time text-mute" title={listTip(doers.slice(cap).map(p => p.label))}>
          +{doers.length - cap}
        </span>
      )}
    </div>
  )
}

// The stage a step ended at since the page opened, and whether it failed.
function useLastEnd(g: IssueRow) {
  const pulse = useIssuePulse(g.id)
  const flow = g.flow
  const last = flow?.trail?.filter(st => st.attempt === flow.attempt && st.ended).at(-1)
  if (!pulse || !last || issuePulseKind(g.id) !== 'step.ended') return undefined
  const failed = last.result === 'failed' || (last.blockers ?? 0) > 0
  return { key: pulse, stage: stepStage(last.step), failed }
}

// A lane going back to an earlier stage, as a rework does, until it moves again.
type Back = { from: number; to: number; key: number }

function useBack(at: number) {
  const [seen, setSeen] = useState<{ at: number; back?: Back }>({ at })
  if (seen.at !== at)
    setSeen({ at, back: at >= 0 && at < seen.at ? { from: seen.at, to: at, key: seen.at * 100 + at } : undefined })
  return seen.back
}

const lineTone = (done: boolean, hidden: boolean) =>
  clsx('h-px flex-1', hidden && 'invisible', done ? 'bg-done' : 'bg-line')

function labelTone(skipped: boolean, current: boolean) {
  if (skipped) return 'text-faint line-through'
  return current ? 't-work tone font-medium' : 'text-mute'
}

function laneTitle(g: IssueRow, held?: string) {
  if (held) return `stuck · ${held}`
  return (g.flow?.slot_wait ? 'waits for a slot · ' : '') + first(g.text)
}

// Under the current stage: that the issue waits for a slot, else its running step.
const caption = (g: IssueRow) => {
  if (inWork(g) && g.flow?.slot_wait) return SLOT_WAIT
  return g.flow?.trail?.some(s => !s.ended) ? stepText(g) : ''
}

type Slots = {
  act?: (g: IssueRow) => ReactNode
  end?: (g: IssueRow) => ReactNode
  more?: (g: IssueRow) => ReactNode
}

function Lane({
  g,
  list,
  here,
  full,
  act,
  end,
  more,
  bare,
}: Slots & {
  g: IssueRow
  list: string[]
  here: Placed[]
  full?: boolean
  bare?: boolean
}) {
  const narrow = useWidth() < 480
  const cap = narrow ? 2 : 3
  const size = narrow ? 28 : 32
  const skip = skippedStages(g)
  const stage = stageNow(g, here)
  const at = g.state === 'landed' ? list.length : list.indexOf(stage)
  const busy = new Set(here.flatMap(p => (p.stage ? [p.stage] : [])))
  const ended = useLastEnd(g)
  const back = useBack(at)
  const held = g.flow?.held
  return (
    <motion.div
      layout="position"
      initial={{ opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, x: 32, transition: { duration: 0.4 } }}
      className="col-span-full grid grid-cols-subgrid items-end"
    >
      {!bare && (
        <span
          className={clsx(
            'flex items-center gap-1 self-end text-meta',
            full ? 'col-span-full min-h-5 w-0 min-w-full gap-1.5' : 'h-[18px] pr-2',
          )}
        >
          {held && !end && <StuckMark />}
          {idLink(g, laneTitle(g, held), true)}
          {full && (
            <span title={first(g.text)} className="min-w-0 flex-1 truncate text-mute">
              {first(g.text)}
            </span>
          )}
          {full && end && <span className="flex flex-none items-center gap-1.5">{end(g)}</span>}
          {full && !narrow && more && <span className="flex flex-none items-center gap-1.5">{more(g)}</span>}
        </span>
      )}
      {list.map((st, n) => {
        const doers = here.filter(p => p.stage === st)
        const run = stageRun(g, st)
        const skipped = skip.includes(st)
        const done = n < at && !busy.has(st)
        const failed = !!run?.failed && n !== at && !busy.has(st)
        const asks = n === at && g.state === 'asking'
        const judged = asks && !!g.flow?.judging
        const askTip = judged ? `${agentName('deputy')} judges` : 'asks you'
        const said = n === at ? caption(g) : ''
        const text = said === st ? '' : said
        const tip = stageTip(st, skipped, n === at ? held : undefined, run?.tip)
        return (
          <div key={st} data-stepper className="relative flex flex-col">
            {back?.to === n && (
              <motion.span
                key={back.key}
                aria-hidden
                initial={{ x: `${(back.from - back.to) * 100}%`, opacity: 1 }}
                animate={{ x: '0%', opacity: [1, 1, 0] }}
                transition={{ duration: 1, ease: 'easeInOut' }}
                className="t-fail tone pointer-events-none absolute inset-x-0 top-0 z-10 flex justify-center"
              >
                <Undo2 className="size-3.5" strokeWidth={2.4} />
              </motion.span>
            )}
            {(full || here.length > 0) && <DoerRow doers={doers} size={size} cap={cap} />}
            <div
              className={clsx(
                'relative flex h-[18px] items-center text-meta leading-[18px]',
                labelTone(skipped, n === at),
              )}
            >
              {!full && <span className={lineTone(n - 1 < at, n === 0)} />}
              <a
                href={run ? href('issues', 'issue', String(g.id)) + '#' + stepHash(run.last.id) : undefined}
                title={asks && !held ? `${askTip} · ${tip}` : tip}
                className="relative flex flex-none items-center gap-1 px-1"
              >
                <span className="relative flex size-3 items-center justify-center">
                  {skipped ? (
                    <Minus className="size-2.5 text-faint" />
                  ) : (
                    <StageMark
                      done={done}
                      failed={failed}
                      stuck={n === at && !!held}
                      at={n === at}
                      ask={asks}
                      judged={judged}
                    />
                  )}
                  {ended?.stage === st && (
                    <motion.span
                      key={ended.key}
                      aria-hidden
                      initial={{ scale: 0.6, opacity: 0.9 }}
                      animate={{ scale: 2.6, opacity: 0 }}
                      transition={{ duration: 0.9, ease: 'easeOut' }}
                      className={clsx(
                        'absolute size-3 rounded-full border-2',
                        ended.failed ? 'border-fail' : 'border-done',
                      )}
                    />
                  )}
                </span>
                <span className={clsx('whitespace-nowrap', n !== at && '@max-[479px]:hidden')}>{st}</span>
                {(run?.round ?? 1) > 1 && (
                  <span className="-ml-0.5 self-start text-9h leading-[12px] font-medium text-mute tabular-nums">
                    ×{run?.round}
                  </span>
                )}
              </a>
              {full ? (
                n < list.length - 1 && <span className={clsx('h-px w-2.5 flex-none', n < at ? 'bg-done' : 'bg-line')} />
              ) : (
                <span className={lineTone(n < at, n === list.length - 1)} />
              )}
            </div>
            {full && (
              <span
                title={text || undefined}
                className="block h-3.5 w-0 min-w-full truncate px-1 text-center text-10h leading-[14px] text-mute"
              >
                {text}
              </span>
            )}
          </div>
        )
      })}
      {full && !bare && (act || (narrow && more)) && (
        <div
          className={clsx(
            'mb-[9px] flex min-w-0 self-end pl-1.5',
            act ? 'flex-col items-start gap-0.5' : 'h-7 items-center',
          )}
        >
          {narrow && more && <span className="flex items-center gap-1.5">{more(g)}</span>}
          {act?.(g)}
        </div>
      )}
    </motion.div>
  )
}

export const LANES_MAX = 4

// One lane per issue in work, at most four unless `full`: its doers stand over their stage with their tools and walk on as it moves.
export function Lanes({
  issues,
  list,
  at,
  full,
  act,
  end,
  more,
  bare,
}: Slots & {
  issues: IssueRow[]
  list: string[]
  at: Map<string, Placed[]>
  full?: boolean // the stage track flush left, a last track for `act`; `act`, `end` and `more` are for it only
  bare?: boolean // full lanes: no line 1, for a page that names the issue itself
}) {
  const before = useBefore()
  const line = useContext(LaneRow) !== undefined
  if (line && !full)
    return (
      <LaneLine
        items={issues.map(g => ({
          key: String(g.id),
          link: (
            <>
              {g.flow?.held && <StuckMark />}
              <Peek card={<IssuePeek i={g} />}>{idLink(g, undefined, true)}</Peek>
            </>
          ),
          title: first(g.text),
          track: issueTrack(g, list, at.get(String(g.id)) ?? []),
        }))}
      />
    )
  const shown = full ? issues : issues.slice(0, LANES_MAX)
  const rest = !full && issues.length > LANES_MAX && (
    <a href={href('issues', 'board') + '#' + BOARD_ID.issues + '-work'} className="text-12 text-mute hover:underline">
      +{issues.length - LANES_MAX} in work
    </a>
  )
  if (!full && !before)
    return (
      <>
        <div
          data-stepper
          className="mt-2 flex flex-col gap-1.5"
          style={refVar(Math.max(0, ...shown.map(g => String(g.id).length + 1)))}
        >
          {shown.map(g => (
            <div key={g.id} className="flex min-w-0 items-center gap-2 text-12">
              <span className={clsx(REF, 'flex items-center gap-1')}>
                {g.flow?.held && <StuckMark />}
                <Peek card={<IssuePeek i={g} />}>{idLink(g, undefined, true)}</Peek>
              </span>
              <StageTrack t={issueTrack(g, list, at.get(String(g.id)) ?? [])} density="mini" />
            </div>
          ))}
        </div>
        {rest}
      </>
    )
  const cols = full
    ? [...list.map(() => 'max-content'), 'minmax(0, 1fr)']
    : ['max-content', ...list.map(() => 'minmax(max-content, 1fr)')]
  return (
    <LayoutGroup id={full ? 'steward-lanes-full' : 'steward-lanes'}>
      <div
        style={{ gridTemplateColumns: cols.join(' ') }}
        className={clsx('grid w-full items-end', full ? 'gap-y-2' : 'mt-1 gap-y-1')}
      >
        <AnimatePresence>
          {shown.map(g => (
            <Lane
              key={g.id}
              g={g}
              list={list}
              here={at.get(String(g.id)) ?? []}
              full={full}
              act={full ? act : undefined}
              end={full ? end : undefined}
              more={full ? more : undefined}
              bare={full && bare}
            />
          ))}
        </AnimatePresence>
      </div>
      {rest}
    </LayoutGroup>
  )
}
