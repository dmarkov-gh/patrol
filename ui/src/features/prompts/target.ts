import type { InstructionRow, InstructionTarget } from '../../sdk'

const NO_TARGET = 'no target'

export const reposOf = (w: InstructionRow) => (w.marks ?? []).map(m => m.repo)

export const targetOf = (targets: InstructionTarget[], id: string) => targets.find(t => t.id === id)

// A target no longer declared shows its id.
export const titleOf = (targets: InstructionTarget[], id: string) => targetOf(targets, id)?.title ?? (id || NO_TARGET)

export const readBy = (targets: InstructionTarget[], w: InstructionRow, agent: string) =>
  !!targetOf(targets, w.target)?.readers.includes(agent)

// The feature a target belongs to: its id up to the dot.
export const featureOf = (id: string) => id.split('.')[0]

// Targets by feature, in the order the board lists them.
export function groupByFeature(targets: InstructionTarget[]): [string, InstructionTarget[]][] {
  const groups = new Map<string, InstructionTarget[]>()
  for (const t of targets) {
    const f = featureOf(t.id)
    groups.set(f, [...(groups.get(f) ?? []), t])
  }
  return [...groups]
}

export const lifecycleLabel = (t: InstructionTarget) => (t.request ? 'request, done once' : 'standing rule')
