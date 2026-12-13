import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { Fragment, useState } from 'react'

import { mrAnchor, releaseAnchor, releaseDone, rolloutAnchor, rolloutDone } from '../../lib/board'
import { useAnchor } from '../../lib/route'
import { Age } from '../../ui/marks'
import { MRLine } from '../../rows/mr-row'
import { Meta, ToneText, Wrap } from '../../rows/parts'
import { ReleaseLine } from '../../rows/release-row'
import { RolloutLine } from '../../rows/rollout-row'
import { MrStatusLine, ReleaseStatusLine } from '../../rows/status-line'
import { TaskLine } from '../../rows/task-row'

import type { Board, RunsRow, TaskRow } from '../../lib/types'

const REPLACED = "Another deploy replaced this task's version"

const env = (label: string, version: string, off?: boolean) => {
  const text = (
    <>
      {label} <span className="font-mono">{version || 'none'}</span>
    </>
  )
  return off ? (
    <ToneText tone="fail" title={REPLACED}>
      {text}
    </ToneText>
  ) : (
    text
  )
}

const runsItems = (r: RunsRow) => [
  <span key="s" className="font-mono">
    {r.service}
  </span>,
  <span key="st">{env('stage', r.stage, r.stage_off)}</span>,
  <span key="p">{env('prod', r.prod, r.prod_off)}</span>,
]

export function TaskCard({ t, b }: { t: TaskRow; b: Board }) {
  const [pref, setPref] = useState<boolean | null>(null)
  const anchor = useAnchor()
  const mrs = b.mrs.filter(m => m.key === t.key)
  const rel = b.releases.filter(r => r.key === t.key)
  const ro = b.rollouts.filter(r => r.key === t.key)
  const items = mrs.length + rel.length + ro.length
  const named =
    !!anchor &&
    (mrs.some(m => mrAnchor(m) === anchor) ||
      rel.some(r => releaseAnchor(r) === anchor) ||
      ro.some(r => rolloutAnchor(r) === anchor))
  if (named && pref !== true) setPref(true)
  const open = items > 0 && (pref ?? !!t.you)
  const toggle = items > 0 && (
    <button
      type="button"
      aria-expanded={open}
      aria-label={`${t.key}: MRs, releases and rollouts`}
      title={open ? 'Fold its MRs and releases' : 'Show its MRs and releases'}
      onClick={() => {
        setPref(!open)
      }}
      className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg"
    >
      <ChevronRight className={clsx('size-4 transition-transform', open && 'rotate-90')} />
    </button>
  )
  return (
    <div className="border-t border-line first:border-t-0">
      <TaskLine t={t} beforeMenu={toggle}>
        {t.change && (
          <Meta
            className="mt-0.5"
            items={[
              <Age key="a" epoch={t.change.at} />,
              <Wrap key="c">
                <ToneText tone={t.change.tone}>{t.change.text}</ToneText>
              </Wrap>,
            ]}
          />
        )}
        {t.runs?.map(r => (
          <Meta key={r.service} className="mt-0.5" items={runsItems(r)} />
        ))}
        {!open && (
          <>
            {mrs.map(m => (
              <MrStatusLine key={m.url} m={m} />
            ))}
            {rel.map(r => (
              <ReleaseStatusLine key={r.url} r={r} />
            ))}
          </>
        )}
      </TaskLine>
      {open && (
        <div className="mb-2 ml-4 border-l border-line pl-3">
          {[false, true].map(fin => (
            <Fragment key={String(fin)}>
              {!fin && mrs.map(m => <MRLine key={m.url} m={m} hideKey />)}
              {rel
                .filter(r => releaseDone(r) === fin)
                .map(r => (
                  <ReleaseLine key={r.url} r={r} hideKey nested />
                ))}
              {ro
                .filter(r => rolloutDone(r) === fin)
                .map(r => (
                  <RolloutLine key={r.id} r={r} hideKey />
                ))}
            </Fragment>
          ))}
        </div>
      )}
    </div>
  )
}
