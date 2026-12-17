import { agentKind, Critter } from '../../sdk'
import { lifecycleLabel } from './target'

import type { InstructionTarget } from '../../sdk'

// What a target does, who reads it and when, and whether it stands or is done once.
export function TargetCard({ target }: { target: InstructionTarget }) {
  return (
    <div className="flex flex-col gap-1 text-[11.5px] text-mute">
      <div className="break-words">{target.does}</div>
      <ul className="flex flex-col gap-0.5">
        {target.reads.map(r => (
          <li key={r.agent + ' ' + r.at} className="flex items-center gap-1.5">
            <Critter kind={agentKind({ type: r.agent, desc: '' })} name={r.agent} mood="rest" size={16} />
            <span className="text-fg">{r.agent}</span>
            <span>reads at {r.at}</span>
          </li>
        ))}
      </ul>
      <div>{lifecycleLabel(target)}</div>
    </div>
  )
}
