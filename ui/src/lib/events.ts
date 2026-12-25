import {
  AtSign,
  Ban,
  BookOpen,
  CircleCheck,
  CircleDot,
  CircleHelp,
  CirclePlay,
  CircleStop,
  ClipboardCheck,
  FilePlus2,
  Flame,
  GitBranch,
  GitMerge,
  GitPullRequest,
  Heart,
  Lightbulb,
  MessageCircle,
  MessagesSquare,
  Moon,
  Paperclip,
  Pause,
  RefreshCw,
  Rocket,
  Send,
  ShieldX,
  Stethoscope,
  Terminal,
  type LucideIcon,
} from 'lucide-react'

import type { Event } from '../api/journal'
import type { EventKind } from '../api/manifest'
import type { Tone } from './types'

type EventLook = { icon: LucideIcon; tone: Tone; family: string; verb: string }

// What happens every turn: the page plays it, a timeline hides it unless asked. The board carries the list from Go.
let CHATTER = new Set<string>()
export function setChatter(kinds: string[]): void {
  CHATTER = new Set(kinds)
}
export const isChatter = (kind: string) => CHATTER.has(kind)

// A task note is journaled as a `comment` and as a `say`; the page's feed keeps the `say`, which names its actor.
export const isNoteCopy = (e: Event) => e.kind === 'comment'

const look = (icon: LucideIcon, tone: Tone, family: string, verb: string): EventLook => ({ icon, tone, family, verb })

// The table's kinds no feature publishes.
export const UNPUBLISHED = ['ship', 'worktree.added', 'worktree.merged', 'worktree.closed'] as const

type Widened<K> = K extends `${infer Head}.*` ? `${Head}.${string}` : K
type TableKind = Widened<EventKind> | (typeof UNPUBLISHED)[number]

const KINDS: Record<string, EventLook> = {
  'item.filed': look(FilePlus2, 'accent', 'patrol', 'filed'),
  'item.groomed': look(Stethoscope, 'claude', 'patrol', 'groomed'),
  'item.state': look(CircleDot, 'work', 'patrol', 'moved'),
  'item.comment': look(MessageCircle, 'idle', 'talk', 'commented'),
  'item.asked': look(CircleHelp, 'you', 'talk', 'asks'),
  'item.answered': look(MessageCircle, 'done', 'talk', 'answered'),
  'item.artifact': look(Paperclip, 'idle', 'patrol', 'attached'),
  'item.doc': look(BookOpen, 'idle', 'patrol', 'documented'),
  'item.retried': look(RefreshCw, 'work', 'patrol', 'retried'),
  'item.accepted': look(CircleCheck, 'done', 'patrol', 'skipped to Land'),
  'item.problem': look(Flame, 'fail', 'patrol', 'problem'),
  'item.rebased': look(GitBranch, 'idle', 'patrol', 'rebased'),
  'patrol.error': look(Flame, 'fail', 'patrol', 'error'),
  'step.started': look(CirclePlay, 'work', 'patrol', 'step started'),
  'step.ended': look(ClipboardCheck, 'done', 'patrol', 'step ended'),
  'patrol.restarted': look(RefreshCw, 'idle', 'patrol', 'patrol restarted'),
  'session.running': look(CirclePlay, 'work', 'sessions', 'started'),
  'session.ended': look(CircleStop, 'idle', 'sessions', 'ended'),
  'session.parked': look(Pause, 'idle', 'sessions', 'parked'),
  'session.busy': look(Terminal, 'work', 'sessions', 'working'),
  'session.idle': look(Moon, 'idle', 'sessions', 'idle'),
  say: look(Send, 'accent', 'talk', 'says'),
  'say.queued': look(AtSign, 'idle', 'talk', 'queued'),
  'say.delivered': look(AtSign, 'idle', 'talk', 'delivered'),
  'say.read': look(AtSign, 'idle', 'talk', 'read'),
  'say.failed': look(AtSign, 'fail', 'talk', 'failed'),
  'say.answered': look(AtSign, 'idle', 'talk', 'answered'),
  'say.closed': look(AtSign, 'idle', 'talk', 'closed'),
  'call.allowed': look(Terminal, 'idle', 'sessions', 'ran'),
  'call.passed': look(Terminal, 'idle', 'sessions', 'passed'),
  'call.denied': look(ShieldX, 'fail', 'sessions', 'denied'),
  'call.answered': look(MessagesSquare, 'idle', 'sessions', 'answered'),
  'mr.changed': look(GitPullRequest, 'accent', 'mr', 'MR'),
  'worktree.added': look(GitBranch, 'work', 'sessions', 'worktree added'),
  'worktree.merged': look(GitMerge, 'done', 'mr', 'worktree merged'),
  'worktree.closed': look(Ban, 'idle', 'sessions', 'worktree closed'),
  'rollout.check': look(Stethoscope, 'work', 'mr', 'deploy check'),
  'instruction.added': look(Heart, 'accent', 'patrol', 'instruction added'),
  'instruction.done': look(Heart, 'done', 'patrol', 'instruction done'),
  'instruction.changed': look(Heart, 'accent', 'patrol', 'instruction changed'),
  'instruction.offer': look(Heart, 'accent', 'patrol', 'task offer'),
  'instruction.removed': look(Heart, 'idle', 'patrol', 'instruction removed'),
  'expert.call': look(Lightbulb, 'claude', 'talk', 'asked an expert'),
  // The task journal's own kinds.
  comment: look(MessageCircle, 'accent', 'talk', 'comment'),
  share: look(Paperclip, 'accent', 'talk', 'shared'),
  push: look(GitBranch, 'accent', 'mr', 'pushed'),
  ship: look(Rocket, 'accent', 'mr', 'shipped'),
  deploy: look(Rocket, 'work', 'mr', 'deploy'),
} satisfies Partial<Record<TableKind, EventLook>>

export const tableKinds = (): string[] => Object.keys(KINDS)

// A kind's last word tells its tone when the table lacks the kind.
const BY_WORD: [RegExp, Tone][] = [
  [/(denied|failed|error|problem|refused|rejected)$/, 'fail'],
  [/(done|ended|passed|merged|landed|answered|approved|released)$/, 'done'],
  [/(started|running|busy|added|checking|deploying)$/, 'work'],
  [/(asked|asks|needs?)$/, 'you'],
]

const FAMILY_BY_HEAD: Record<string, string> = {
  mr: 'mr',
  rollout: 'mr',
  release: 'mr',
  session: 'sessions',
  worktree: 'sessions',
  call: 'sessions',
  say: 'talk',
  review: 'patrol',
}

// Kinds whose text already reads as the sentence; so does that of a kind the table lacks.
const TEXT_ONLY = new Set(['mr.changed', 'comment', 'share', 'push', 'ship', 'deploy'])

const humanize = (kind: string) => kind.replace(/[._-]+/g, ' ').trim() || 'event'

// How a kind looks; a kind the table does not know gets a generic dot, a tone from its last word and its words as verb.
export function lookOf(kind: string): EventLook {
  const known = KINDS[kind]
  if (known) return known
  const word = kind.split('.').at(-1) ?? kind
  const tone = BY_WORD.find(([re]) => re.test(word))?.[1] ?? 'idle'
  const head = kind.split('.')[0]
  const review = head === 'review' && kind.includes('.')
  return {
    icon: review ? GitPullRequest : CircleDot,
    tone,
    family: FAMILY_BY_HEAD[head] ?? 'patrol',
    verb: humanize(kind),
  }
}

export const familyOfKind = (kind: string) => lookOf(kind).family

const str = (payload: unknown, key: string): string => {
  if (typeof payload !== 'object' || payload === null) return ''
  const v: unknown = Reflect.get(payload, key)
  return typeof v === 'string' ? v : ''
}

const join = (...parts: (string | undefined | false)[]) => parts.filter(Boolean).join(' · ')

// The event as one line of prose; the actor and the entities it names show beside it.
export function lineOf(e: Event): string {
  const text = e.text?.trim() ?? ''
  const p = e.payload
  switch (e.kind) {
    case 'call.denied':
      return join('✕ ' + text, str(p, 'reason'))
    case 'call.allowed':
    case 'call.passed':
      return '› ' + text
    case 'call.answered':
      return '‹ ' + text
    case 'say':
      return join(e.session && '→ ' + e.session, text)
    case 'item.state': {
      const [from, to] = [str(p, 'from'), str(p, 'to')]
      if (from || to) return from + ' → ' + to
      break
    }
    case 'worktree.added':
      if (str(p, 'repo') || str(p, 'branch')) return join(lookOf(e.kind).verb, str(p, 'repo'), str(p, 'branch'))
      break
    case 'mr.changed':
      return text || str(p, 'action') || lookOf(e.kind).verb
  }
  const { verb } = lookOf(e.kind)
  if (!text) return verb
  return TEXT_ONLY.has(e.kind) || !KINDS[e.kind] ? text : join(verb, text)
}

// The entities an event names, for its meta line.
export function refsOf(e: Event): { kind: 'item' | 'task' | 'review' | 'session'; text: string }[] {
  return [
    e.item ? { kind: 'item' as const, text: '#' + e.item } : null,
    e.task ? { kind: 'task' as const, text: e.task } : null,
    e.session && e.session !== e.task ? { kind: 'session' as const, text: e.session } : null,
  ].filter(r => r !== null)
}
