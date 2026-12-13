// Who wrote a journal entry, as a critter, and the filter family of its kind.

import { familyOfKind } from '../../lib/events'

type Actor = { kind: string; name: string; label: string }

type Family = 'talk' | 'mr' | 'sessions' | 'patrol'

export const FAMILIES: [Family | 'all', string][] = [
  ['all', 'All'],
  ['talk', 'Talk'],
  ['mr', 'MR'],
  ['sessions', 'Sessions'],
  ['patrol', 'Patrol'],
]

const FAMILY: Record<string, Family> = {
  comment: 'talk',
  share: 'talk',
  mail: 'talk',
  mr: 'mr',
  deploy: 'mr',
  follow: 'mr',
  autopilot: 'mr',
  push: 'mr',
  squash: 'mr',
  ship: 'mr',
  rebase: 'mr',
  'rebase-from': 'mr',
  rebased: 'mr',
  retitle: 'mr',
  wasready: 'mr',
  undrafted: 'mr',
  rollout: 'mr',
  'task.session': 'sessions',
  worker: 'sessions',
  conversation: 'sessions',
  devkube: 'sessions',
  devenv: 'sessions', // stored before the rename
  worktree: 'sessions',
  chat: 'sessions',
}

const FAMILY_NAMES: Family[] = ['talk', 'mr', 'sessions', 'patrol']

export const familyOf = (kind: string): Family => {
  const f = FAMILY[kind] ?? familyOfKind(kind)
  return FAMILY_NAMES.find(n => n === f) ?? 'patrol'
}

// Old entries carry no actor: their kind names who wrote them.
const BY_KIND: Record<string, string> = {
  comment: 'user',
  reject: 'user',
  chat: 'user',
  share: 'planner',
  card: 'planner',
  jira: 'planner',
  rebase: 'planner',
  retitle: 'planner',
  conversation: 'planner',
}

const WORKER = /^[A-Z][A-Z0-9]*-\d+:/

export function actorOf(who: string | undefined, kind: string, taskKey: string): Actor {
  const w = who || BY_KIND[kind] || 'patrol'
  if (w === 'user') return { kind: 'user', name: 'you', label: 'You' }
  if (w === 'planner' || w === taskKey) return { kind: 'planner', name: taskKey, label: 'Planner' }
  if (w.startsWith(taskKey + ':')) return { kind: 'worker', name: w, label: 'worker ' + w.slice(taskKey.length + 1) }
  if (w.startsWith('review:')) return { kind: 'review', name: w, label: w }
  if (w === 'steward') return { kind: 'steward', name: 'steward', label: 'steward' }
  if (w === 'patrol') return { kind: 'patrol', name: 'patrol', label: 'patrol' }
  if (WORKER.test(w)) return { kind: 'worker', name: w, label: 'worker ' + w.slice(w.indexOf(':') + 1) }
  if (/^[A-Z][A-Z0-9]*-\d+$/.test(w)) return { kind: 'planner', name: w, label: w + ' planner' }
  return { kind: 'planner', name: w, label: w }
}
