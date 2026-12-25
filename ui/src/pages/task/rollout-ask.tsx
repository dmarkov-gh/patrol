import clsx from 'clsx'
import { Play, SkipForward } from 'lucide-react'
import { useRef, useState } from 'react'

import { rolloutChoosing } from '../../lib/board'
import { Cmd } from '../../ui/cmd'
import { RecordBox } from '../../ui/desk-keys'

import type { Board, RolloutRow } from '../../lib/types'

// The task's deploys that wait for the user's pick of checks.
export const waitingRollouts = (b: Board | null, taskKey: string) =>
  (b?.rollouts ?? []).filter(r => r.key === taskKey && rolloutChoosing(r))

const offsetLabel = (o: string) => (o === '0m' ? 'now' : o)

// The question of a deploy that serves its ref: which checks to run, with the preselected ones marked; Skip ends it.
export function RolloutAsk({ r }: { r: RolloutRow }) {
  const offer = r.offer ?? []
  const [picked, setPicked] = useState<string[]>(r.pick ?? [])
  const chosen = offer.filter(o => picked.includes(o))
  const toggle = (o: string) => setPicked(p => (p.includes(o) ? p.filter(x => x !== o) : [...p, o]))
  const checks = useRef<HTMLDivElement>(null)
  const pick = () => checks.current?.querySelector('button')?.focus()
  return (
    <RecordBox row={{ enter: pick, label: 'Pick checks' }} className="flex min-w-0 flex-col gap-2">
      <div className="text-body leading-snug break-words">
        <span className="tone t-you font-medium">Run rollout checks?</span>{' '}
        <span className="font-mono font-semibold">{r.service}</span> <span className="text-mute">{r.env}</span>{' '}
        <span className="font-mono text-12">{r.ref}</span>
      </div>
      <div ref={checks} role="group" aria-label="Checks to run" className="flex flex-wrap items-center gap-1.5">
        {offer.map(o => (
          <button
            key={o}
            type="button"
            aria-pressed={chosen.includes(o)}
            onClick={() => toggle(o)}
            className={clsx(
              'h-7 cursor-pointer rounded-full px-2.5 font-mono text-12',
              chosen.includes(o) ? 'bg-hover text-fg ring-1 ring-line' : 'text-mute hover:bg-hover/60 hover:text-fg',
            )}
          >
            {offsetLabel(o)}
          </button>
        ))}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Cmd
          cmd="rollout-run"
          args={{ id: r.id, durations: chosen }}
          label={`Run ${chosen.length} ${chosen.length === 1 ? 'check' : 'checks'}`}
          icon={<Play className="size-3.5" />}
          tone="you"
          outline
          inert={chosen.length === 0}
          title={chosen.length === 0 ? 'No checks picked · pick at least one' : 'Run exactly the checks picked'}
        />
        <Cmd cmd="rollout-skip" args={{ id: r.id }} label="Skip" icon={<SkipForward className="size-3.5" />} />
        <span className="text-meta text-mute">skip ends the rollout, the part goes on</span>
      </div>
    </RecordBox>
  )
}
