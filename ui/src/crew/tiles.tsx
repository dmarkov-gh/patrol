import clsx from 'clsx'
import { GalleryHorizontalEnd, LayoutGrid, List } from 'lucide-react'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'

import { agentKind, askOf, moodOf, stepOf, type Mood } from '../scene/critter'
import { useBoard, usePersistent } from '../lib/store'
import { ModeToggle } from '../ui/mode-toggle'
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
  open?: () => void
  inert?: boolean
}

export const NO_PAGE = 'No page to open'

const HIT = 'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset'

const CHIP = 28
const CHIP_GAP = 6

// Critters only; what does not fit folds into a +N.
export function CrewMini({ items }: { items: CrewItem[] }) {
  const ref = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState(items.length)
  const measured = useRef(items.length)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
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
  }, [])
  const over = items.length > fit
  const shown = over ? Math.max(0, fit - 1) : items.length
  const hidden = items.slice(shown)
  return (
    <div ref={ref} className="flex min-w-0 items-center gap-1.5 overflow-hidden">
      {items.slice(0, shown).map(i => {
        const cls = clsx('grid size-7 flex-none place-items-center', i.idle && 'opacity-50')
        if (i.open && i.inert)
          return (
            <button
              key={i.key}
              type="button"
              onClick={i.open}
              aria-disabled="true"
              title={tipOf(i.tip, NO_PAGE)}
              className={clsx(cls, HIT, 'cursor-default')}
            >
              {i.icon}
              <span className="sr-only">
                {i.tip} ({NO_PAGE})
              </span>
            </button>
          )
        return i.open ? (
          <button
            key={i.key}
            type="button"
            onClick={i.open}
            aria-label={i.tip}
            title={i.tip}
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
      {over && (
        <span className="flex-none font-mono text-[11px] text-mute" title={listTip(hidden.map(i => i.tip))}>
          +{hidden.length}
        </span>
      )}
    </div>
  )
}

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

// `#ID · role · what`; the issue is the agent's own or its parent's.
export const agentTip = (a: AgentRow, issue = '') => tipOf(issueTag(issue), agentRole(a), agentWhat(a))

export const shellName = (sh: ShellRow) => (sh.desc === 'shell' && sh.cmd) || sh.desc

export const shellTip = (sh: ShellRow, issue = '') =>
  tipOf(issueTag(issue), 'shell', shellName(sh), sh.cmd && sh.cmd !== shellName(sh) && '$ ' + sh.cmd)

export function useSessionTip() {
  const board = useBoard()
  return (s: SessionRow) => tipOf(sessionLabel(s), moodText(s, moodOf(s, board)))
}

export const moodTone = (mood: Mood) =>
  ({ busy: 'text-work', winding: 'text-work', asks: 'text-you', waits: 'text-you', idle: 'text-faint' })[mood]

export const CREW_GRID = 'grid grid-cols-[repeat(auto-fill,minmax(14rem,1fr))] items-start gap-1.5'
export const TILES = 'grid grid-cols-[repeat(auto-fill,minmax(9.5rem,1fr))] gap-1.5'

const MODEL_TONES: [RegExp, string][] = [
  [/opus/i, 't-claude'],
  [/sonnet/i, 't-work'],
  [/haiku/i, 't-done'],
  [/fable/i, 't-you'],
]
const modelTone = (m: string) => MODEL_TONES.find(([re]) => re.test(m))?.[1] ?? 't-idle'

export const TILE =
  'tile relative flex items-center gap-2 h-11 min-w-0 rounded-xl border border-line bg-raised pl-1.5 pr-2 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent'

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
}) {
  return (
    <>
      <span className="grid size-8 flex-none place-items-center rounded-lg bg-hover">{critter}</span>
      <span className="flex min-w-0 flex-1 flex-col gap-px" title={tip}>
        <span className="flex min-w-0 items-center gap-1">
          <span
            className={clsx(
              'min-w-0 flex-1 truncate text-[12.5px] leading-[16px] font-semibold',
              since && !end && 'pr-6',
            )}
          >
            {title}
          </span>
          {end && since && <span className="flex-none text-[11px] leading-[16px] text-faint">{since}</span>}
        </span>
        <span className="flex min-w-0 items-center gap-1.5">
          {chip && (
            <span
              className={clsx(
                'chip-t',
                chipTone ?? modelTone(chip),
                'rounded-full px-1.5 font-mono text-[10px] leading-[15px]',
                whole ? 'min-w-0 truncate' : 'flex-none',
              )}
            >
              {chip}
            </span>
          )}
          {desc && (
            <span
              className={clsx(
                'text-[11.5px] leading-[15px] text-mute',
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
        since && <span className="absolute top-1 right-2 text-[11px] leading-[16px] text-faint">{since}</span>
      )}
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
