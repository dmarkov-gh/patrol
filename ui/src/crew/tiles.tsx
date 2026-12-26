import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Users } from 'lucide-react'

import { agentKind, askOf, moodOf, stepOf, type Mood } from '../scene/critter'
import { useBoard } from '../lib/store'
import { plural } from '../ui/text'
import { agentName, roleName } from '../lib/names'
import { roleByCritter } from '../lib/registry'

import type { AgentRow, SessionRow, ShellRow } from '../lib/types'

// One line, cut at a word boundary with an ellipsis.
function oneLine(text: string, max = 60) {
  const t = (text.split('\n')[0] ?? '').trim()
  if (t.length <= max && t === text.trim()) return t
  const cut = t.slice(0, max)
  const at = t.length > max ? cut.lastIndexOf(' ') : cut.length
  return (at > 0 ? cut.slice(0, at) : cut).replace(/[\s.,;:…]+$/, '') + '…'
}

export const listTip = (tips: string[]) => tips.map(t => oneLine(t)).join('\n')

export type CrewItem = {
  key: string
  tip: string
  icon: ReactNode
  idle?: boolean
  open: (el: HTMLElement) => void
  expanded?: boolean // its card is open
  carded?: boolean // its card stands in for the tip
}

// The marks of an agent's button.
const agentMarks = (key: string, expanded?: boolean) =>
  ({ 'data-crew-agent': key, 'aria-haspopup': 'menu', 'aria-expanded': !!expanded }) as const

// The ring of an agent's button: on the keyboard's focus and while its card, which takes the focus, is open.
const HIT = 'ring-accent ring-inset focus-visible:outline-none focus-visible:ring-2 aria-expanded:ring-2'

type CrewMiniProps = {
  items: CrewItem[]
  heads?: number // how many to draw, the rest behind a `+N`; all, wrapping, without it
  onMore?: () => void
  more?: boolean // what `onMore` opens is open
}

// Critters only; the `+N` carries the crew's icon where it stands for them all.
export function CrewMini({ items, heads, onMore, more }: CrewMiniProps) {
  const shown = Math.min(heads ?? items.length, items.length)
  const hidden = items.slice(shown)
  return (
    <div className={clsx('flex items-center gap-1.5', heads === undefined ? 'flex-wrap' : 'flex-none')}>
      {items.slice(0, shown).map(i => (
        <button
          key={i.key}
          type="button"
          {...agentMarks(i.key, i.expanded)}
          onClick={e => i.open(e.currentTarget)}
          aria-label={i.tip}
          title={i.carded ? undefined : i.tip}
          className={clsx('grid size-7 flex-none cursor-pointer place-items-center', i.idle && 'opacity-50', HIT)}
        >
          {i.icon}
        </button>
      ))}
      {hidden.length > 0 && (
        <button
          type="button"
          data-crew-more
          aria-haspopup="dialog"
          aria-expanded={!!more}
          aria-label={plural(hidden.length, 'more agent')}
          title={listTip(hidden.map(i => i.tip))}
          onClick={onMore}
          className={rowMore(!shown)}
        >
          {!shown && <Users className="size-3.5 flex-none" />}+{hidden.length}
        </button>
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
