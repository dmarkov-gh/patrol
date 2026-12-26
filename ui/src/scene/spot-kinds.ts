import { type ReactNode } from 'react'
import {
  Activity,
  Boxes,
  Building2,
  CircleDashed,
  Gavel,
  GitMerge,
  Hammer,
  Hand,
  Inbox,
  Laptop,
  Mail,
  MailExclamationPoint,
  MessagesSquare,
  Power,
  RotateCw,
  Rocket,
  Send,
  Timer,
  Unplug,
  Users,
  WandSparkles,
  Workflow,
  type LucideIcon,
} from 'lucide-react'

import type { GridSpot, SpotChip, SpotFit } from './spots'

export type SpotSet = 'patrol' | 'leader' | 'item'

export type SpotKindKey =
  | 'checks'
  | 'update'
  | 'stop'
  | 'cmds'
  | 'talk'
  | 'auto'
  | 'deploy'
  | 'devkube'
  | 'power'
  | 'next'
  | 'run'
  | 'you'
  | 'inbox'
  | 'outside'
  | 'planner'
  | 'workers'
  | 'desk'
  | 'ci'
  | 'acts'
  | 'mail'
  | 'deliveries'
  | 'mrevents'
  | 'deputy'
  | 'mac'

type SpotKind = {
  label: string
  icon: LucideIcon
  // The live process it draws.
  shows: string
  // The board fields or event kinds it reads.
  reads: string[]
  fit: SpotFit
  sets: SpotSet[]
}

const fit = (min: SpotFit['min'], max: SpotFit['max'], weight: number, alone?: SpotFit['alone']): SpotFit => ({
  min,
  max,
  weight,
  alone,
})

// The order is that of the folded hero's row: the first kinds stay in sight.
export const SPOT_KINDS: Record<SpotKindKey, SpotKind> = {
  run: {
    label: 'Run',
    icon: Mail,
    shows: "the leader's queued messages or open run",
    reads: ['leaders.queued', 'leaders.running', 'areas.runs'],
    fit: fit([2, 1], [2, 2], 9),
    sets: ['leader'],
  },
  next: {
    label: 'Next run',
    icon: Timer,
    shows: "the leader's next planned run: the countdown, then the run going",
    reads: ['leaders.next'],
    fit: fit([2, 1], [2, 2], 10, [4, 4]),
    sets: ['leader'],
  },
  planner: {
    label: 'Planner',
    icon: Building2,
    shows: 'the planners at work, the ones that ask first, and the research chat that holds a task',
    reads: ['sessions', 'tasks'],
    fit: fit([2, 1], [2, 2], 7, [4, 4]),
    sets: ['leader', 'item'],
  },
  checks: {
    label: 'Checks',
    icon: Activity,
    shows: 'the jobs patrol runs now, a mark each',
    reads: ['jobs'],
    fit: fit([2, 2], [4, 2], 7, [4, 4]),
    sets: ['patrol'],
  },
  update: {
    label: 'Update',
    icon: RotateCw,
    shows: 'main moving ahead of this build, and the update that runs',
    reads: ['ahead', 'stale', 'steward.pending'],
    fit: fit([2, 1], [2, 2], 6, [4, 4]),
    sets: ['patrol'],
  },
  stop: {
    label: 'Stopping',
    icon: Unplug,
    shows: 'the sessions patrol waits for while it stops',
    reads: ['state', 'sessions.wind'],
    fit: fit([2, 2], [4, 2], 5, [4, 4]),
    sets: ['patrol', 'leader'],
  },
  cmds: {
    label: 'Commands',
    icon: Send,
    shows: "patrol's commands in flight",
    reads: ['commands'],
    fit: fit([2, 2], [4, 2], 4, [4, 4]),
    sets: ['patrol'],
  },
  deploy: {
    label: 'Deploy',
    icon: Rocket,
    shows: 'the releases and rollouts that run now',
    reads: ['releases', 'rollouts'],
    fit: fit([2, 1], [2, 2], 4, [4, 4]),
    sets: ['patrol', 'leader', 'item'],
  },
  devkube: {
    label: 'Devkube',
    icon: Boxes,
    shows: 'the devkube namespaces held by a test, and who waits',
    reads: ['devkubes'],
    fit: fit([2, 1], [2, 2], 2, [4, 4]),
    sets: ['patrol', 'leader'],
  },
  deliveries: {
    label: 'Deliveries',
    icon: MailExclamationPoint,
    shows:
      'the deliveries in motion not for the user — just queued, handed to a run or session, a just read or failed one fading, a stuck one marked',
    reads: ['deliveries'],
    fit: fit([2, 1], [2, 2], 4, [4, 4]),
    sets: ['patrol'],
  },
  power: {
    label: 'Power',
    icon: Power,
    shows: 'docker and kind starting, stopping, waiting to retry or stopping on idle',
    reads: ['power'],
    fit: fit([2, 1], [2, 2], 3, [4, 4]),
    sets: ['patrol'],
  },
  talk: {
    label: 'Talk',
    icon: MessagesSquare,
    shows: "a session's exchange with patrol",
    reads: ['talk'],
    fit: fit([2, 2], [4, 2], 3, [4, 4]),
    sets: ['patrol', 'leader', 'item'],
  },
  auto: {
    label: 'On its own',
    icon: WandSparkles,
    shows: 'what patrol did itself in the last minutes',
    reads: ['changes'],
    fit: fit([2, 1], [4, 1], 1, [4, 4]),
    sets: ['patrol'],
  },
  you: {
    label: 'You',
    icon: Hand,
    shows: "the user's latest act",
    reads: ['user_acts'],
    fit: fit([2, 1], [2, 2], 8),
    sets: ['leader', 'item'],
  },
  inbox: {
    label: 'Inbox',
    icon: Inbox,
    shows: 'new issues or MRs the leader reads',
    reads: ['steward.issues', 'reviews'],
    fit: fit([2, 1], [2, 2], 6),
    sets: ['leader'],
  },
  outside: {
    label: 'Outside slots',
    icon: CircleDashed,
    shows: 'issues at work outside the slots, a chip each',
    reads: ['steward.issues'],
    fit: fit([2, 2], [4, 2], 5, [4, 4]),
    sets: ['leader'],
  },
  workers: {
    label: 'Workers',
    icon: Hammer,
    shows: 'the part steps at work',
    reads: ['sessions', 'tasks.parts'],
    fit: fit([2, 1], [2, 2], 6, [4, 4]),
    sets: ['leader', 'item'],
  },
  desk: {
    label: 'Desk',
    icon: Users,
    shows: 'the review steps running',
    reads: ['sessions', 'reviews'],
    fit: fit([2, 1], [2, 2], 5, [4, 4]),
    sets: ['leader'],
  },
  ci: {
    label: 'CI',
    icon: Workflow,
    shows: 'the pipelines running or failed on the MRs',
    reads: ['mrs.badge', 'mrs.pipeline_url'],
    fit: fit([2, 1], [2, 2], 7, [4, 4]),
    sets: ['leader', 'item'],
  },
  acts: {
    label: 'Commands',
    icon: Send,
    shows: "patrol's commands on tasks and MRs in flight",
    reads: ['tasks.act', 'mrs.act'],
    fit: fit([2, 1], [2, 2], 3, [4, 4]),
    sets: ['leader', 'item'],
  },
  mail: {
    label: 'Mail',
    icon: Mail,
    shows: "patrol's mail to the planner",
    reads: ['mail'],
    fit: fit([2, 1], [2, 2], 2, [4, 4]),
    sets: ['item'],
  },
  mrevents: {
    label: 'MR events',
    icon: GitMerge,
    shows: 'what patrol did to the MRs lately, newest first',
    reads: ['mrevents'],
    fit: fit([2, 1], [2, 2], 2, [4, 4]),
    sets: ['patrol', 'leader'],
  },
  deputy: {
    label: 'Deputy',
    icon: Gavel,
    shows: "the leader's deputy and the issues it judges",
    reads: ['deputy'],
    fit: fit([2, 1], [2, 2], 8),
    sets: ['leader'],
  },
  mac: {
    label: 'Mac',
    icon: Laptop,
    shows: "the Mac's standing state: a low battery, Low Power Mode and who holds it awake",
    reads: ['mac'],
    fit: fit([2, 1], [2, 2], 0, [4, 2]),
    sets: ['patrol', 'leader', 'item'],
  },
}

// The members whose scenes draw each set; the item set is the agent at work on an item, and the planner's task scene.
export const SET_MEMBERS: Record<SpotSet, string[]> = {
  patrol: ['patrol'],
  leader: ['steward', 'foreman', 'inspector'],
  item: ['planner', 'item hero'],
}

const isKind = (k: string): k is SpotKindKey => k in SPOT_KINDS
const KINDS = Object.keys(SPOT_KINDS).filter(isKind)

const byWeight = (a: SpotKindKey, b: SpotKindKey) => SPOT_KINDS[b].fit.weight - SPOT_KINDS[a].fit.weight

// A set's kinds, the heaviest first.
export function spotSet(set: SpotSet): SpotKindKey[] {
  return KINDS.filter(k => SPOT_KINDS[k].sets.includes(set)).sort(byWeight)
}

type SpotOver = {
  key?: string
  label?: string
  icon?: LucideIcon
  fit?: SpotFit
  busy?: boolean
  rank?: number
  chip?: SpotChip
}

// A grid spot of a kind: its label, icon, size and place from the registry, unless `o` overrides them for one scene, and
// `chip`, what the folded hero's row says of it.
export function spotOf(kind: SpotKindKey, node: ReactNode, o: SpotOver = {}): GridSpot {
  const k = SPOT_KINDS[kind]
  return {
    key: o.key ?? kind,
    fit: o.fit ?? k.fit,
    icon: o.icon ?? k.icon,
    label: o.label ?? k.label,
    node,
    busy: o.busy,
    rank: o.rank ?? KINDS.indexOf(kind),
    chip: o.chip,
  }
}
