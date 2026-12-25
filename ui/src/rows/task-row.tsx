import { Layers } from 'lucide-react'
import { lazy, Suspense, useState, type ReactNode } from 'react'

import { go, href, usePanel } from '../lib/route'
import { plannerAskOf, taskState } from '../lib/board'
import { useBoard } from '../lib/store'
import { ActLine, Dot } from '../ui/marks'
import { taskActions } from './items'
import { PlannerLabel, Meta, RowFrame, ToneText } from './parts'

import type { TaskRow } from '../lib/types'

const AskSheet = /* @__PURE__ */ lazy(() => import('../ui/ask-sheet').then(m => ({ default: m.AskSheet })))

// The row's state word; in Lookout "asks you" opens the planner's question as a sheet.
function StateWord({ t, state }: { t: TaskRow; state: NonNullable<ReturnType<typeof taskState>> }) {
  const panel = usePanel()
  const board = useBoard()
  const [opened, setOpened] = useState<number>() // the ask's id, so the next question stays closed
  const ask = panel && t.asks && !t.stopping ? plannerAskOf(board, t.key) : undefined
  if (!ask) return <ToneText tone={state.tone}>{state.text}</ToneText>
  return (
    <>
      <button
        type="button"
        data-stretched
        aria-haspopup="dialog"
        title="Answer the planner"
        onClick={() => setOpened(ask.id)}
        className="t-you tone relative z-10 cursor-pointer rounded px-1 ring-1 ring-[var(--t)] ring-inset after:absolute after:-inset-x-1 after:-inset-y-1 after:content-[''] hover:bg-hover phone:after:-inset-y-3.5"
      >
        {state.text} <span aria-hidden>›</span>
      </button>
      {opened === ask.id && (
        <Suspense fallback={null}>
          <AskSheet t={t} ask={ask} onClose={() => setOpened(undefined)} />
        </Suspense>
      )}
    </>
  )
}

// A task's epic: its page when led, else its Jira issue in a new tab.
export function EpicRefLink({ e }: { e: NonNullable<TaskRow['in_epic']> }) {
  const to = e.led ? href('task', e.key) : e.url
  const key = 'relative z-10 flex-none font-mono'
  return (
    <span className="flex max-w-full min-w-0 items-center gap-1.5 text-meta text-mute">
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
          state && <StateWord key="state" t={t} state={state} />,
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
