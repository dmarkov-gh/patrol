import type { ReactNode } from 'react'

import { GitBranch, GitPullRequest, Workflow } from 'lucide-react'

import { agentKind, Critter, type Mood } from './critter'
import { type SceneAct, type RailStation } from './scene'

import type { AgentRow, MRRow, RolloutRow } from '../lib/types'

export const rolloutLive = (x: RolloutRow) => x.status === 'deploying' || x.checks.some(c => c.mark === '…')

export const MRGlyph = ({ count }: { count?: number }) => (
  <span className="relative flex size-[52px] items-center justify-center rounded-full bg-raised text-mute">
    <GitPullRequest className="size-6" />
    {count !== undefined && (
      <span className="absolute -top-1 -right-1 min-w-5 rounded-full bg-claude px-1 text-center text-[11px] leading-5 font-semibold text-white">
        {count}
      </span>
    )}
  </span>
)

export const critter = (kind: string, name: string, mood: Mood = 'busy', size = 56) => (
  <Critter kind={kind} name={name} mood={mood} size={size} />
)

const MAX_ROW = 6

export const AsksBadge = ({ title, children }: { title?: string; children: ReactNode }) => (
  <span title={title} className="relative block">
    {children}
    <span className="absolute -top-3 -right-1 rounded-full border border-line bg-raised px-1.5 text-[11px] leading-[16px] font-semibold shadow-sm">
      ?
    </span>
  </span>
)

export const sageAct = (sage: AgentRow): SceneAct => ({
  kind: 'sage',
  id: sage.id,
  partner: critter('sage', 'sage'),
  text: sage.desc,
  line: 'asks the sage',
  title: 'asks the sage: ' + sage.desc,
})

export const reviewerAct = (line?: ReactNode, id?: string): SceneAct => ({
  kind: 'review',
  id,
  partner: critter('reviewer', 'reviewer'),
  line,
})

export const designAct = (designer: AgentRow, line?: ReactNode): SceneAct => ({
  kind: 'design',
  id: designer.id,
  partner: critter('designer', 'designer'),
  line,
})

export const codeAct = (
  coders: AgentRow[],
  line?: ReactNode,
  designers: AgentRow[] = [],
  hit?: (a: AgentRow) => { open: () => void; tip: string },
): SceneAct => {
  const all = [...coders, ...designers]
  return {
    kind: 'code',
    partners: all
      .slice(0, 3)
      .map(a => ({ id: a.id, node: critter(agentKind(a), a.model || a.id, 'busy', 40), ...hit?.(a) })),
    more: Math.max(all.length - 3, 0),
    line,
  }
}

export const row = (partners: NonNullable<SceneAct['partners']>, line: string, max = MAX_ROW): SceneAct => ({
  kind: 'row',
  id: 'row',
  partners: partners.slice(0, max),
  more: Math.max(partners.length - max, 0),
  line,
})

export function ciAct(mr: Pick<MRRow, 'name' | 'badge'>): SceneAct {
  const failed = mr.badge === 'CI failed'
  const stations: RailStation[] = [
    { key: 'branch', label: mr.name, icon: GitBranch, tone: 'done' },
    {
      key: 'ci',
      label: 'Pipeline',
      sub: failed ? 'failed' : 'running',
      icon: Workflow,
      tone: failed ? 'fail' : 'work',
    },
  ]
  return {
    kind: 'rail',
    id: 'ci',
    rail: { stations, at: 0, travel: !failed },
    tone: failed ? 'fail' : undefined,
    line: failed ? 'CI failed on ' + mr.name : 'waits for CI on ' + mr.name,
  }
}
