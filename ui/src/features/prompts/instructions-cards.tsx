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

// Patrol's nav row, at the first instruction waiting for the user: total, waiting, agents over the limit.
export function InstructionsRow({ list, use }: { list: InstructionRow[]; use: InstructionUse[] }) {
  const { note, anchor } = instructionsBrief(list, use)
  return <NavRow to={pageRoute('instructions')} anchor={anchor} icon={Sparkles} label="Instructions" note={note} />
}
