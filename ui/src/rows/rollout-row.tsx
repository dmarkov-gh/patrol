import clsx from 'clsx'
import { Clock, Loader2, Rocket } from 'lucide-react'
import { useState } from 'react'

import { rolloutAnchor } from '../lib/board'
import { ActLine, RowAge, TypeIcon, Until } from '../ui/marks'
import { Viewer } from '../ui/viewer'
import { rolloutActions, type Acts } from './items'
import { Meta, RowFrame, TaskKey, ToneText } from './parts'

import type { RolloutRow } from '../lib/types'

const running = (r: RolloutRow) => r.checks.find(c => c.mark === '…')

// The check a rollout waits for while none runs; its `due` counts down.
const nextCheck = (r: RolloutRow) =>
  ['stopped', 'choosing', 'done'].includes(r.status) || running(r) ? undefined : r.checks.find(c => c.due)

export const rolloutState = (r: RolloutRow) => {
  const now = running(r)
  const next = nextCheck(r)
  if (r.status === 'stopped') return 'stopped'
  if (r.status === 'choosing') return 'waits for your pick'
  if (r.status === 'done') return r.tone === 'fail' ? 'found a problem' : 'checked'
  if (now) return 'checking ' + now.name
  return next ? 'next check ' + next.name : r.status
}

// The countdown to the next check, after `rolloutState`.
export const NextDue = ({ r }: { r: RolloutRow }) => {
  const due = nextCheck(r)?.due
  return due ? (
    <>
      {' in '}
      <Until epoch={due} />
    </>
  ) : null
}

const CheckMark = ({ mark, due }: { mark: string; due?: number }) => {
  const c = 'size-3 inline-block align-[-2px]'
  if (mark === '…')
    return <Loader2 className={clsx(c, 'animate-spin motion-reduce:animate-none')} aria-label="running" role="img" />
  if (due)
    return (
      <>
        in <Until epoch={due} />
      </>
    )
  if (mark === '') return <Clock className={c} aria-label="pending" role="img" />
  return <>{mark}</>
}

const finished = (r: RolloutRow) => r.checks.filter(c => c.mark !== '' && c.mark !== '…')

export const hasReport = (r: RolloutRow) => finished(r).length > 0

// A section per finished check.
const report = (r: RolloutRow) =>
  finished(r)
    .map(c => [`## ${c.name} ${c.mark}`, c.text, c.report].filter(Boolean).join('\n\n'))
    .join('\n\n')

export function RolloutReport({ r, onClose }: { r: RolloutRow; onClose: () => void }) {
  const name = `${r.service} ${r.env} ${r.ref} · report`
  return (
    <Viewer
      items={[{ kind: 'doc', url: '', name, local: true, text: report(r) }]}
      n={1}
      onStep={() => {}}
      onClose={onClose}
    />
  )
}

export function RolloutLine({
  r,
  hideKey,
  mapActs,
}: {
  r: RolloutRow
  hideKey?: boolean
  mapActs?: (acts: Acts) => Acts
}) {
  const [open, setOpen] = useState(false)
  const acts = rolloutActions(r, hasReport(r) ? () => setOpen(true) : undefined)
  const row = (
    <RowFrame
      id={rolloutAnchor(r)}
      lead={<TypeIcon icon={Rocket} tone={r.tone} pulse={r.status === 'running'} title="Deploy check" />}
      title={
        <>
          <b className="font-mono font-semibold">{r.service}</b> <span className="font-normal text-mute">{r.env}</span>{' '}
          <span className="font-mono text-12 font-normal">{r.ref}</span>
        </>
      }
      acts={mapActs ? mapActs(acts) : acts}
    >
      <Meta
        items={[
          <ToneText key="s" tone={r.tone}>
            {rolloutState(r)}
            <NextDue r={r} />
          </ToneText>,
          <span key="id" className="font-mono">
            #{r.id}
          </span>,
          <RowAge key="at" ts={r.ts} />,
          !hideKey && r.key && <TaskKey key="k" k={r.key} />,
        ]}
      />
      <Meta
        items={r.checks.map(c => (
          <ToneText key={c.name} tone={c.tone} title={c.text}>
            {c.name} <CheckMark mark={c.mark} due={c.due} />
          </ToneText>
        ))}
      />
      {r.verdict && (
        <div
          className={clsx(
            'line-clamp-3 text-meta leading-snug break-words',
            r.tone === 'fail' ? 't-fail tone' : 'text-mute',
          )}
        >
          {r.verdict}
        </div>
      )}
      <ActLine act={r.act} />
    </RowFrame>
  )
  return (
    <>
      {row}
      {open && <RolloutReport r={r} onClose={() => setOpen(false)} />}
    </>
  )
}
