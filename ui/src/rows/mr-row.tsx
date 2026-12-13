import clsx from 'clsx'
import { GitPullRequest, Loader2 } from 'lucide-react'
import { useState } from 'react'

import { mrAnchor } from '../lib/board'
import { ActLine, TypeIcon } from '../ui/marks'
import { mrActions } from './items'
import { Meta, RefText, RowFrame, TaskKey, ToneText } from './parts'
import { ReviewersWindow } from './reviewer-menu'

import type { MRRow } from '../lib/types'

const MR_STATE: Record<string, string> = {
  review: 'waits for review',
  approved: 'approved',
  'CI running': 'CI running',
  'CI failed': 'CI failed',
  draft: 'draft',
}

export const mrState = (m: MRRow) => {
  if (!/^\d+ threads?$/.test(m.badge)) return MR_STATE[m.badge] ?? m.badge
  if (!m.part) return m.badge + ' to answer'
  return m.part.rebase ? m.badge : m.badge + ' · ' + partState(m.part)
}

const partState = (p: NonNullable<MRRow['part']>) => (p.asks ? 'part asks you' : 'part: ' + p.step.replaceAll('-', ' '))

export const mrTitle = (m: MRRow) => (m.draft ? m.title.replace(/^draft:\s*/i, '') : m.title)

export const MrBadge = ({ m }: { m: MRRow }) => <ToneText tone={m.tone}>{mrState(m)}</ToneText>

const spinner = (
  <Loader2
    className="mr-1 inline size-3 animate-spin align-[-1px] motion-reduce:animate-none"
    role="img"
    aria-label="pipeline running"
  />
)

export function MRLine({ m, hideKey }: { m: MRRow; hideKey?: boolean }) {
  const inState = m.ci_running && m.badge === 'CI running'
  const [picking, setPicking] = useState(false)
  return (
    <RowFrame
      id={mrAnchor(m)}
      lead={<TypeIcon icon={GitPullRequest} tone={m.tone} title="MR" />}
      title={mrTitle(m)}
      titleClass={clsx(m.draft && m.tone === 'idle' && 'text-mute')}
      acts={mrActions(m, () => setPicking(true))}
      beforeMenu={picking && m.can.reviewers && <ReviewersWindow m={m} onClose={() => setPicking(false)} />}
    >
      <Meta
        items={[
          <ToneText key="b" tone={m.tone}>
            {inState && spinner}
            {mrState(m)}
          </ToneText>,
          m.ci_running && !inState && (
            <ToneText key="c" tone="work">
              {spinner}CI running
            </ToneText>
          ),
          m.draft && m.badge !== 'draft' && 'Draft',
          m.approvals > 0 && (
            <ToneText key="a" tone="done">
              ✓ {m.approvals}
            </ToneText>
          ),
          m.threads > 0 && !m.badge.includes('thread') && (
            <ToneText key="t" tone={m.part ? 'work' : 'you'}>
              {m.threads} {m.threads === 1 ? 'thread' : 'threads'}
            </ToneText>
          ),
          !!m.reviewers?.length && (
            <span key="r" title="Reviewers">
              {m.reviewers.join(', ')}
            </span>
          ),
          m.behind > 0 && (
            <span key="d" title="Commits behind its target">
              ↓{m.behind}
            </span>
          ),
          !hideKey && m.key && <TaskKey key="k" k={m.key} />,
          <RefText key="n" name={m.name} />,
        ]}
      />
      {m.part?.rebase && (
        <div className="t-work tone mt-0.5 text-[12px] break-words">
          patrol resolves the rebase locally · {partState(m.part)}
        </div>
      )}
      <ActLine act={m.act} keepDone />
    </RowFrame>
  )
}
