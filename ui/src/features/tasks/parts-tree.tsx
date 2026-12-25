import {
  PartDoer as Doer,
  partLabel,
  partStepLabel,
  partTo,
  partTone,
  ToneText,
  useBoard,
  workingStep,
} from '../../sdk'

import type { ItemView, TaskCard } from '../../sdk'

// The parts as a dependency tree: a part sits under the first part of the task it waits for, the rest are roots.
export function partsTree(parts: ItemView[]): { p: ItemView; depth: number }[] {
  const sorted = [...parts].sort((a, b) => a.id - b.id)
  const ids = new Set(sorted.map(p => p.id))
  const parent = (p: ItemView) => p.after?.find(id => ids.has(id) && id !== p.id)
  const out: { p: ItemView; depth: number }[] = []
  const seen = new Set<number>()
  const walk = (p: ItemView, depth: number) => {
    if (seen.has(p.id)) return
    seen.add(p.id)
    out.push({ p, depth })
    for (const c of sorted) if (parent(c) === p.id) walk(c, depth + 1)
  }
  for (const p of sorted) if (parent(p) === undefined) walk(p, 0)
  for (const p of sorted) walk(p, 0)
  return out
}

function PartRow({ p, depth }: { p: ItemView; depth: number }) {
  const step = partStepLabel(p, useBoard()?.mrs) || p.state
  const run = workingStep(p)
  const label = partLabel(p)
  return (
    <li
      title={`${label} · ${step}`}
      className="flex min-w-0 items-center gap-1.5 text-meta"
      style={{ paddingLeft: depth * 14 }}
    >
      {depth > 0 && (
        <span aria-hidden className="mb-1 h-2 w-2.5 flex-none rounded-bl-sm border-b border-l border-line" />
      )}
      {run && <Doer s={run} size={14} />}
      <a href={partTo(p.task ?? '', p)} className="min-w-0 truncate font-medium hover:underline">
        {label}
      </a>
      <span className="flex-none whitespace-nowrap">
        <ToneText tone={partTone(p)}>{step}</ToneText>
      </span>
    </li>
  )
}

// The block a task's lane grows at its parts stage: one row per part, its running step in the part's tone.
export function PartsTree({ parts }: { parts: ItemView[] }) {
  return (
    <ul className="flex min-w-0 flex-col gap-1 rounded-md border border-line bg-hover/40 px-2 py-1.5">
      {partsTree(parts).map(({ p, depth }) => (
        <PartRow key={p.id} p={p} depth={depth} />
      ))}
    </ul>
  )
}

// What replaces the tree on the stages after parts.
export const partsSummary = (t: TaskCard) => `${t.parts.length} part${t.parts.length === 1 ? '' : 's'}`
