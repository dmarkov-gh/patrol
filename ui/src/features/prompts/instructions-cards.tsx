import { Sparkles } from 'lucide-react'
import { type ReactNode } from 'react'

import { instructionWaiting, NavRow, pageRoute, ToneText } from '../../sdk'

import type { InstructionRow, InstructionUse } from '../../sdk'

const waitingInstruction = (list: InstructionRow[]) => list.find(w => instructionWaiting(w))?.id

// Total, waiting and over-limit agents, and the anchor of the first instruction waiting for the user.
export function instructionsBrief(list: InstructionRow[], use: InstructionUse[]): { note: ReactNode; anchor?: string } {
  const waiting = list.filter(w => instructionWaiting(w)).length
  const over = use.filter(u => u.over).length
  const first = waitingInstruction(list)
  return {
    anchor: first ? 'instruction-' + first : undefined,
    note: (
      <>
        {list.length}
        {waiting > 0 && (
          <>
            {' · '}
            <ToneText tone="you">{waiting} wait</ToneText>
          </>
        )}
        {over > 0 && (
          <>
            {' · '}
            <ToneText tone="fail">{over} over</ToneText>
          </>
        )}
      </>
    ),
  }
}

// What waits for the user by its kind, the task offers first; with no instruction waiting, how many are off.
export function instructionLead(offers: number, list: InstructionRow[]): ReactNode[] {
  const kinds = new Map<string, number>()
  for (const w of list) {
    const word = instructionWaiting(w)
    if (word) kinds.set(word, (kinds.get(word) ?? 0) + 1)
  }
  const waits = [...kinds].sort(([a], [b]) => a.localeCompare(b))
  const off = kinds.size ? 0 : list.filter(w => w.state === 'off').length
  if (offers) waits.unshift(['to start', offers])
  const lead: ReactNode[] = waits.map(([word, n]) => (
    <ToneText key={word} tone="you">
      {n} {word}
    </ToneText>
  ))
  return off ? [...lead, `${off} off`] : lead
}

// Patrol's nav row, at the first instruction waiting for the user: total, waiting, agents over the limit.
export function InstructionsRow({ list, use }: { list: InstructionRow[]; use: InstructionUse[] }) {
  const { note, anchor } = instructionsBrief(list, use)
  return <NavRow to={pageRoute('instructions')} anchor={anchor} icon={Sparkles} label="Instructions" note={note} />
}
