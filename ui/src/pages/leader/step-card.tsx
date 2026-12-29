import type { ReactNode } from 'react'

import { Age } from '../../ui/marks'
import { Who } from './item-feed'

import type { StepHead } from '../../api/tracker'

// The hover card of a stepper's step: its state, who ran it and for how long, why or what now, and what was said.
export function StepCard({
  name,
  word,
  tone = 'text-mute',
  run,
  live,
  status,
  said,
  children,
}: {
  name: string
  word: string
  tone?: string
  run?: Pick<StepHead, 'role' | 'model' | 'tokens' | 'minutes' | 'started'>
  live?: boolean // the run goes on: its start is shown
  status?: ReactNode
  said?: string
  children?: ReactNode
}) {
  return (
    <span className="flex flex-col gap-1.5 text-left">
      <span className="flex items-baseline gap-1.5">
        <span className="text-title font-medium text-fg">{name}</span>
        <span className={tone}>{word}</span>
      </span>
      {run && (
        <span className="flex items-center gap-1.5 text-mute">
          <Who who={run.role} model={run.model} head />
          {[
            run.role,
            run.model,
            run.tokens ? `${Math.round(run.tokens / 1000)}k tok` : '',
            run.minutes ? `${run.minutes}m` : '',
          ]
            .filter(Boolean)
            .join(' · ')}
          {live && (
            <span>
              · started <Age epoch={run.started} />
            </span>
          )}
        </span>
      )}
      {status && <span className="whitespace-pre-line text-mute">{status}</span>}
      {said && (
        <span className="line-clamp-4 border-t border-line pt-1.5 leading-snug whitespace-pre-line text-fg/90">
          {said}
        </span>
      )}
      {children}
    </span>
  )
}
