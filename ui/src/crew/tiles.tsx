import clsx from 'clsx'
import { GalleryHorizontalEnd, LayoutGrid, List, Users } from 'lucide-react'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'

import { agentKind, askOf, moodOf, stepOf, type Mood } from '../scene/critter'
import { useBoard, usePersistent } from '../lib/store'
import { ModeToggle } from '../ui/mode-toggle'
import { plural } from '../ui/text'
import { agentName, roleName } from '../lib/names'
import { roleByCritter } from '../lib/registry'
import { noteUpdate } from '../lib/update-trail'

import type { AgentRow, SessionRow, ShellRow } from '../lib/types'

export type CrewMode = 'pets' | 'list' | 'mini'

// One line, cut at a word boundary with an ellipsis.
function oneLine(text: string, max = 60) {
  const t = (text.split('\n')[0] ?? '').trim()
  if (t.length <= max && t === text.trim()) return t
  const cut = t.slice(0, max)
  const at = t.length > max ? cut.lastIndexOf(' ') : cut.length
  return (at > 0 ? cut.slice(0, at) : cut).replace(/[\s.,;:…]+$/, '') + '…'
}

export const listTip = (tips: string[]) => tips.map(t => oneLine(t)).join('\n')

export const useCrewMode = () => usePersistent<CrewMode>('crew:mode', 'pets')

export function CrewModeToggle({ value, onChange }: { value: CrewMode; onChange: (m: CrewMode) => void }) {
  return (
    <ModeToggle
      value={value}
      onChange={onChange}
      options={[
        ['pets', <LayoutGrid key="pets" className="size-3.5" />, 'Pets'],
        ['list', <List key="list" className="size-3.5" />, 'List'],
        ['mini', <GalleryHorizontalEnd key="mini" className="size-3.5" />, 'Mini'],
      ]}
    />
  )
}

export type CrewItem = {
  key: string
  tip: string
  icon: ReactNode
  idle?: boolean
  open?: (el: HTMLElement) => void
  expanded?: boolean // its card is open
  carded?: boolean // its card stands in for the tip
}

// The marks of an agent's button in every mode.
export const agentMarks = (key: string, expanded?: boolean) =>
  ({ 'data-crew-agent': key, 'aria-haspopup': 'menu', 'aria-expanded': !!expanded }) as const

// The ring of an agent's button: on the keyboard's focus and while its card, which takes the focus, is open.
const HIT = 'ring-accent ring-inset focus-visible:outline-none focus-visible:ring-2 aria-expanded:ring-2'

const CHIP = 28
const CHIP_GAP = 6

type CrewMiniProps = {
  items: CrewItem[]
  heads?: number // how many to draw, in place of as many as fit
  onMore?: () => void // makes the `+N` a button
  more?: boolean // what `onMore` opens is open
}

// Critters only; the rest fold into a +N, which carries the crew's icon where it stands for them all.
export function CrewMini({ items, heads, onMore, more }: CrewMiniProps) {
  const ref = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState(items.length)
  const measured = useRef(items.length)
  const given = heads !== undefined
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || given) return
    const measure = () => {
      const next = Math.max(1, Math.floor((el.clientWidth + CHIP_GAP) / (CHIP + CHIP_GAP)))
      if (next !== measured.current) noteUpdate('CrewMini')
      measured.current = next
      setFit(next)
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [given])
  const own = items.length > fit ? Math.max(0, fit - 1) : items.length
  const shown = Math.min(heads ?? own, items.length)
  const hidden = items.slice(shown)
  const tip = listTip(hidden.map(i => i.tip))
  return (
    <div ref={ref} className={clsx('flex items-center gap-1.5', given ? 'flex-none' : 'min-w-0 overflow-hidden')}>
      {items.slice(0, shown).map(i => {
        const cls = clsx('grid size-7 flex-none place-items-center', i.idle && 'opacity-50')
        const open = i.open
        return open ? (
          <button
            key={i.key}
            type="button"
            {...agentMarks(i.key, i.expanded)}
            onClick={e => open(e.currentTarget)}
            aria-label={i.tip}
            title={i.carded ? undefined : i.tip}
            className={clsx(cls, HIT, 'cursor-pointer')}
          >
            {i.icon}
          </button>
        ) : (
          <span key={i.key} role="img" aria-label={i.tip} title={i.tip} className={cls}>
            {i.icon}
          </span>
        )
      })}
      {hidden.length > 0 && onMore && (
        <button
          type="button"
          data-crew-more
          aria-haspopup="dialog"
          aria-expanded={!!more}
          aria-label={plural(hidden.length, 'more agent')}
          title={tip}
          onClick={onMore}
          className={rowMore(!shown)}
        >
          {!shown && <Users className="size-3.5 flex-none" />}+{hidden.length}
        </button>
      )}
      {hidden.length > 0 && !onMore && (
        <span className="flex-none font-mono text-time text-mute" title={tip}>
          +{hidden.length}
        </span>
      )}
    </div>
  )
}

// The `+N` of a group in the folded hero's row, wider with the group's icon where no item is drawn.
export const rowMore = (icon: boolean, fail = false) =>
  clsx(
    'flex h-7 flex-none cursor-pointer items-center justify-center gap-1 rounded-lg border px-1 text-meta tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-accent aria-expanded:bg-hover',
    icon ? 'min-w-14' : 'min-w-9',
    fail ? 'border-fail/60 text-fail' : 'border-line text-mute hover:text-fg',
  )

export const moodText = (s: SessionRow, mood: Mood) =>
  ({ busy: 'working', asks: 'waits for you', waits: 'waits for you', idle: 'asleep', winding: s.wind })[mood]

export const tipOf = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(' · ')

export function sessionLabel(s: { kind: string; name: string }) {
  const ask = askOf(s)
  if (ask) return agentName(ask)
  const st = stepOf(s)
  if (st) return `#${st.item} ${roleName(st.role)}`
  return s.kind === 'planner' ? 'Planner ' + s.name : s.name
}

const ISSUE_HEAD = /^#\d+\s*/

const ROLE_NAMES: Record<string, string> = { scout: 'explore', kitten: 'agent' }

// The role its critter plays, never the agent type.
export const agentRole = (a: AgentRow) => {
  const k = agentKind(a)
  return ROLE_NAMES[k] ?? roleByCritter(k)?.name ?? k
}

const EFFORT_NAMES: Record<string, string> = { medium: 'med' }

const effortName = (e?: string) => (e && (EFFORT_NAMES[e] ?? e)) || undefined

// `model · effort`.
export const modelLine = (model?: string, effort?: string) => [model, effortName(effort)].filter(Boolean).join(' · ')

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// What an agent works on: its desc without the issue and the role word it starts with.
export const agentWhat = (a: AgentRow) => {
  const bare = a.desc.replace(ISSUE_HEAD, '') || a.desc
  const lead = new RegExp(`^(?:${[agentRole(a), a.type].map(escape).join('|')})\\b[\\s:·–—-]*`, 'i')
  return bare.replace(lead, '')
}

const issueTag = (issue: string) => issue && '#' + issue

// `#ID · role · feature · what`; the issue is the agent's own or its parent's.
export const agentTip = (a: AgentRow, issue = '', feature?: string) =>
  tipOf(issueTag(issue), agentRole(a), feature, agentWhat(a))

export const shellName = (sh: ShellRow) => (sh.desc === 'shell' && sh.cmd) || sh.desc

export const shellTip = (sh: ShellRow, issue = '', feature?: string) =>
  tipOf(issueTag(issue), 'shell', feature, shellName(sh), sh.cmd && sh.cmd !== shellName(sh) && '$ ' + sh.cmd)

export function useSessionTip() {
  const board = useBoard()
  return (s: SessionRow, feature?: string) => tipOf(sessionLabel(s), feature, moodText(s, moodOf(s, board)))
}

export const moodTone = (mood: Mood) =>
  ({ busy: 'text-work', winding: 'text-work', asks: 'text-you', waits: 'text-you', idle: 'text-faint' })[mood]

export const CREW_GRID = 'grid grid-cols-[repeat(auto-fill,minmax(14rem,1fr))] gap-1.5 phone:grid-cols-1'
export const TILES = 'grid grid-cols-[repeat(auto-fill,minmax(9.5rem,1fr))] gap-1.5 phone:grid-cols-1'

const MODEL_TONES: [RegExp, string][] = [
  [/opus/i, 't-claude'],
  [/sonnet/i, 't-work'],
  [/haiku/i, 't-done'],
  [/fable/i, 't-you'],
]
const modelTone = (m: string) => MODEL_TONES.find(([re]) => re.test(m))?.[1] ?? 't-idle'

export const TILE =
  'tile relative flex items-center gap-2 h-full min-h-11 min-w-0 rounded-xl border border-line bg-raised py-1 pl-1.5 pr-2 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent phone:min-h-13'

export const TILE_LIVE = 'cursor-pointer hover:border-accent hover:bg-hover'

export function TileBody({
  critter,
  title,
  chip,
  chipTone,
  desc,
  since,
  end,
  tip,
  whole,
  foot,
}: {
  critter: ReactNode
  title: ReactNode
  chip?: string
  chipTone?: string
  desc?: ReactNode
  since?: ReactNode
  end?: ReactNode
  tip?: string
  whole?: boolean
  foot?: ReactNode
}) {
  return (
    <>
      <span className="grid size-8 flex-none place-items-center rounded-lg bg-hover">{critter}</span>
      <span className="flex min-w-0 flex-1 flex-col gap-px" title={tip}>
        <span className="flex min-w-0 items-center gap-1">
          <span
            className={clsx('min-w-0 flex-1 truncate text-12h leading-[16px] font-semibold', since && !end && 'pr-6')}
          >
            {title}
          </span>
          {end && since && <span className="flex-none text-time leading-[16px] text-faint">{since}</span>}
        </span>
        <span className="flex min-w-0 items-center gap-1.5">
          {chip && (
            <span
              className={clsx(
                'chip-t',
                chipTone ?? modelTone(chip),
                'rounded-full px-1.5 font-mono text-10 leading-[15px]',
                whole ? 'min-w-0 truncate' : 'flex-none',
              )}
            >
              {chip}
            </span>
          )}
          {desc && (
            <span
              className={clsx(
                'text-meta leading-[15px] text-mute',
                whole ? 'flex-none whitespace-nowrap' : 'min-w-0 flex-1 truncate',
              )}
            >
              {desc}
            </span>
          )}
        </span>
      </span>
      {end ? (
        <span className="flex flex-none items-center">{end}</span>
      ) : (
        since && <span className="absolute top-1 right-2 text-time leading-[16px] text-faint">{since}</span>
      )}
      {foot && <span className="min-w-0 basis-full truncate text-meta leading-[15px] text-mute">{foot}</span>}
    </>
  )
}

const RING = 14
const RING_STROKE = 2

function ringTone(ctx?: number) {
  if (!ctx) return 'idle'
  if (ctx >= 80) return 'fail'
  return ctx >= 60 ? 'you' : 'done'
}

// The context a session holds, as a ring that fills.
export function CtxRing({ ctx }: { ctx?: number }) {
  const r = (RING - RING_STROKE) / 2
  const len = 2 * Math.PI * r
  const tone = ringTone(ctx)
  const text = ctx ? `context ${ctx}%` : 'no context yet'
  return (
    <span title={text} className={clsx('t-' + tone, 'flex flex-none')}>
      <svg
        width={RING}
        height={RING}
        viewBox={`0 0 ${RING} ${RING}`}
        role="img"
        aria-label={text}
        className="-rotate-90"
      >
        <circle cx={RING / 2} cy={RING / 2} r={r} fill="none" stroke="var(--line)" strokeWidth={RING_STROKE} />
        {!!ctx && (
          <circle
            cx={RING / 2}
            cy={RING / 2}
            r={r}
            fill="none"
            stroke="var(--t)"
            strokeWidth={RING_STROKE}
            strokeLinecap="round"
            strokeDasharray={`${(len * Math.min(ctx, 100)) / 100} ${len}`}
          />
        )}
      </svg>
    </span>
  )
}
