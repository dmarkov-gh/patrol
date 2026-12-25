import type { ReactNode } from 'react'

import { Container, GitPullRequest, Tag } from 'lucide-react'

import { mrAnchor, releaseAnchor } from '../lib/board'
import { devkubeAnchor, queuePlace, type DevkubeLine } from '../lib/devkube'
import { releaseState } from '../lib/release'
import { href } from '../lib/route'
import { Age, TypeIcon } from '../ui/marks'
import { mrState } from './mr-row'
import { RefText, ToneText } from './parts'

import type { MRRow, ReleaseRow, Tone } from '../lib/types'
import type { LucideIcon } from 'lucide-react'

function StatusLine({
  to,
  icon,
  tone,
  title,
  children,
}: {
  to: string
  icon: LucideIcon
  tone: Tone
  title: string
  children: ReactNode
}) {
  return (
    <a
      href={to}
      className="relative z-10 mt-0.5 flex w-fit max-w-full items-start gap-1.5 text-meta leading-snug text-mute hover:text-fg phone:[&_.whitespace-nowrap]:whitespace-normal"
    >
      <span className="flex size-4 flex-none items-center justify-center">
        <TypeIcon small icon={icon} tone={tone} title={title} />
      </span>
      {children}
    </a>
  )
}

export const MrStatusLine = ({ m }: { m: MRRow }) => (
  <StatusLine to={href('tasks') + '#' + mrAnchor(m)} icon={GitPullRequest} tone={m.tone} title="MR">
    <span className="min-w-0 break-words">
      <ToneText tone={m.tone}>{mrState(m)}</ToneText> · <RefText name={m.name} />
    </span>
  </StatusLine>
)

export const ReleaseStatusLine = ({ r }: { r: ReleaseRow }) => (
  <StatusLine to={href('tasks') + '#' + releaseAnchor(r)} icon={Tag} tone={r.tone} title="Release">
    <span className="min-w-0 break-words">
      <ToneText tone={r.tone}>{releaseState(r)}</ToneText> · <RefText name={r.name} /> ·{' '}
      <span className="font-mono text-accent">{r.tag}</span>
    </span>
  </StatusLine>
)

// The task's place in a devkube: holding it, or waiting for its holder.
export function DevkubeStatusLine({ l }: { l: DevkubeLine }) {
  const held = l.place === 0
  const tone = held ? 'work' : 'idle'
  const waits = l.holder ? 'waiting for' : 'waiting'
  return (
    <StatusLine to={href('patrol') + '#' + devkubeAnchor(l.ns)} icon={Container} tone={tone} title="Devkube">
      <span className="min-w-0 break-words">
        <ToneText tone={tone}>{held ? 'held by' : waits}</ToneText>
        {l.holder && <span className="font-mono text-accent"> {l.holder}</span>}
        {!held && ' · ' + queuePlace(l.place)} ·{' '}
        <span className="whitespace-nowrap">
          devkube <span className="font-mono">{l.ns}</span>
        </span>{' '}
        · <Age epoch={l.since} />
      </span>
    </StatusLine>
  )
}
