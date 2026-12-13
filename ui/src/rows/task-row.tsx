import type { ReactNode } from 'react'

import { Layers } from 'lucide-react'

import { go, href } from '../lib/route'
import { taskState } from '../lib/board'
import { ActLine, Dot } from '../ui/marks'
import { taskActions } from './items'
import { PlannerLabel, Meta, RowFrame, ToneText } from './parts'

import type { TaskRow } from '../lib/types'

// A task's epic: its page when led, else its Jira issue in a new tab.
export function EpicRefLink({ e }: { e: NonNullable<TaskRow['in_epic']> }) {
  const to = e.led ? href('task', e.key) : e.url
  const key = 'relative z-10 flex-none font-mono'
  return (
    <span className="flex max-w-full min-w-0 items-center gap-1.5 text-[11.5px] text-mute">
      <Layers className="size-3 flex-none" aria-label="epic" />
      {to ? (
        <a
          href={to}
          target={e.led ? undefined : '_blank'}
          rel={e.led ? undefined : 'noopener noreferrer'}
          className={key + ' text-accent'}
        >
          {e.key}
          {!e.led && ' ↗'}
        </a>
      ) : (
        <span className={key}>{e.key}</span>
      )}
      <span className="min-w-0 truncate" title={e.title}>
        {e.title}
      </span>
    </span>
  )
}

export function TaskLine({
  t,
  active,
  beforeMenu,
  children,
}: {
  t: TaskRow
  active?: boolean
  beforeMenu?: ReactNode
  children?: ReactNode
}) {
  const state = taskState(t)
  return (
    <RowFrame
      onOpen={() => go('task', t.key)}
      active={active}
      lead={<Dot tone={t.tone} pulse={t.planner && t.tone === 'work'} />}
      title={t.summary}
      acts={taskActions(t)}
      beforeMenu={beforeMenu}
    >
      <Meta
        items={[
          t.no_card && 'no card',
          t.stopped && (
            <ToneText key="stopped" tone="idle">
              Stopped
            </ToneText>
          ),
          state && (
            <ToneText key="state" tone={state.tone}>
              {state.text}
            </ToneText>
          ),
          <span key="k" className="font-mono">
            {t.key}
          </span>,
          ...t.news.map(n => (
            <ToneText key={n} tone="accent">
              {n}
            </ToneText>
          )),
          t.planner && (
            <ToneText key="planner" tone="work">
              <PlannerLabel t={t} ctxClass="ml-1" />
            </ToneText>
          ),
          t.repos?.length && t.repos.join(', '),
        ]}
      />
      {t.in_epic && <EpicRefLink e={t.in_epic} />}
      <ActLine act={t.act} />
      {children}
    </RowFrame>
  )
}
