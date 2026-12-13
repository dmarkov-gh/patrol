import { useBoard } from '../lib/store'
import { ToneText } from '../rows/parts'

// The target's commands that failed lately, with patrol's reason, until the board drops them.
export function CommandErrors({ target }: { target: string }) {
  const b = useBoard()
  const failed = (b?.commands ?? []).filter(c => c.state === 'failed' && c.target === target && c.error)
  if (!failed.length) return null
  return (
    <ul className="flex flex-col gap-0.5 text-[12.5px]" role="alert">
      {failed.map(c => (
        <li key={c.cmd + c.ts}>
          <ToneText tone="fail">
            {c.cmd} failed: {c.error}
          </ToneText>
        </li>
      ))}
    </ul>
  )
}
