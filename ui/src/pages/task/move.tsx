import clsx from 'clsx'
import { type ReactNode, useEffect, useRef, useState } from 'react'

import { flashTo, useAnchorFlash } from '../../app/hooks'
import { Blocks, isUserMessage } from '../../features/bus'
import { openProposals, ProposalActions, ProposalCounts, ProposalSummary } from '../../features/security'
import { fixtureState } from '../../fixtures/fixture'
import { plannerAskOf } from '../../lib/board'
import { fullPhone } from '../../lib/entry'
import { dropAnchor, href, openWide, useAnchor, useOpensWide, usePanel } from '../../lib/route'
import { useBoard } from '../../lib/store'
import { Md } from '../../ui/chat'
import { Cmd } from '../../ui/cmd'
import { RecordBox } from '../../ui/desk-keys'
import { Age, WideMark } from '../../ui/marks'
import { MoveBlock, MoveFrame } from '../../ui/move-block'
import { chatLock } from './chat-open'
import { MOVE_ANCHOR, openPlannerAsk, PlannerQuestion } from './planner-ask'

import type { Proposal, TaskDetail, TaskRow } from '../../lib/types'

export const proposalRoute = (p: Proposal) => 'proposal-' + p.id

export const PROPOSAL_ANCHOR = 't-proposal'

// A file the task proposed: one line that opens its diff off a full phone, and its buttons.
export function ProposalLine({ taskKey, p }: { taskKey: string; p: Proposal }) {
  const opensWide = useOpensWide()
  const diff = () => {
    // The route the page is on fires no hashchange, so the scroll is repeated here.
    if (!opensWide && location.hash === href('task', taskKey, 'files', proposalRoute(p))) flashTo(PROPOSAL_ANCHOR)
    else openWide('task', taskKey, 'files', proposalRoute(p))
  }
  return (
    <RecordBox className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 items-start gap-1.5">
        <ProposalSummary p={p} />
        <Age epoch={p.at} className="flex-none text-time text-faint" />
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {fullPhone() ? (
          <span className="inline-flex h-7 min-w-0 items-center gap-1.5 px-1.5 font-mono text-12 text-mute">
            <span className="truncate">{p.path}</span>
            <ProposalCounts p={p} />
          </span>
        ) : (
          <button
            type="button"
            onClick={diff}
            title={opensWide ? 'Diff (opens in Bridge)' : 'Diff'}
            className="inline-flex h-7 min-w-0 cursor-pointer items-center gap-1.5 rounded-lg px-1.5 font-mono text-12 text-mute hover:bg-hover hover:text-fg"
          >
            <span className="truncate">{p.path}</span>
            <ProposalCounts p={p} />
            {opensWide && <WideMark />}
          </button>
        )}
        <span className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-1.5">
          <ProposalActions p={p} />
        </span>
      </div>
    </RecordBox>
  )
}

export const namedMoveId = (taskKey: string) => MOVE_ANCHOR + '-' + taskKey

// What waits for the user on this task, in one block: the planner's question, the files its sessions proposed, then the gates
// (a pending design, the parts' asks). `named` heads it with the task, for a page that lists several.
export function MoveBox({
  t,
  taskKey,
  detail,
  gates,
  named,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  gates?: ReactNode
  named?: boolean
}) {
  const panel = usePanel()
  const frameId = named ? namedMoveId(taskKey) : MOVE_ANCHOR
  const anchor = useAnchor()
  const box = useRef<HTMLDivElement>(null)
  const props = openProposals(detail)
  const [answered, setAnswered] = useState<number>()
  const b = useBoard()
  const open = t ? plannerAskOf(b, taskKey) : openPlannerAsk(detail)
  const ask = open && (open.id !== answered || fixtureState() === 'sent') ? open : undefined
  const planner = !!ask || props.length > 0
  const messages = (b?.moves ?? []).filter(m => isUserMessage(m.kind) && m.task === taskKey)
  useAnchorFlash(undefined, !named && messages.length > 0)
  const shown = planner || !!gates || messages.length > 0
  useEffect(() => {
    const el = box.current
    if (anchor !== frameId || !el) return
    const id = requestAnimationFrame(() => {
      el.scrollIntoView({ block: 'center' })
      el.querySelector('textarea')?.focus({ preventScroll: true })
      el.setAttribute('data-flash', '')
      dropAnchor(frameId)
      setTimeout(() => el.removeAttribute('data-flash'), 1200)
    })
    return () => cancelAnimationFrame(id)
  }, [anchor, shown, frameId])
  if (!shown) return null
  const summary = t?.summary
  return (
    <MoveFrame ref={box} id={frameId} className={clsx('flex flex-col gap-2.5', panel && !named && 'mx-3')}>
      {named && (
        <a data-list-row href={href('task', taskKey)} className="group flex min-w-0 items-baseline gap-2 text-body">
          <span className="flex-none font-mono text-12 text-accent">{taskKey}</span>
          {summary && (
            <span className="min-w-0 flex-1 truncate font-medium group-hover:underline" title={summary}>
              {summary}
            </span>
          )}
        </a>
      )}
      {planner && (
        <MoveBlock
          bare
          critter={{ kind: 'planner', name: taskKey }}
          nick="Planner"
          head={ask ? 'asks you' : 'your move'}
          at={ask?.at}
          gap={3}
        >
          {ask && (
            <RecordBox row={{ ask: 'planner' }} className="flex min-w-0 flex-col gap-2">
              <Md breaks className="max-w-[60rem] text-body leading-relaxed break-words">
                {ask.question}
              </Md>
              <PlannerQuestion
                taskKey={taskKey}
                ask={ask}
                onAnswered={setAnswered}
                locked={chatLock(t, detail)}
                live={detail ? detail.call === 'running' || detail.call === 'waiting' : !!t?.planner}
              />
            </RecordBox>
          )}
          {props.map(p => (
            <ProposalLine key={p.id} taskKey={taskKey} p={p} />
          ))}
        </MoveBlock>
      )}
      {messages.map(m => (
        <div
          key={m.id}
          id={named ? undefined : 'message-' + m.id}
          className="rounded-xl data-[flash]:outline-2 data-[flash]:outline-accent/60"
        >
          <RecordBox loose row={{ acts: [{ label: 'Read', cmd: 'delivery-read', args: { ids: [m.id] } }] }}>
            <MoveBlock bare critter={{ kind: 'planner', name: m.sender }} nick={m.sender} head="messages you" at={m.at}>
              <Blocks blocks={m.blocks} fallback={m.text} time={false} />
              <div data-row-acts className="flex justify-end">
                <Cmd
                  cmd="delivery-read"
                  args={{ ids: [m.id] }}
                  label="Read"
                  title="Mark the message read"
                  track={false}
                />
              </div>
            </MoveBlock>
          </RecordBox>
        </div>
      ))}
      {(planner || messages.length > 0) && gates && <div className="-mx-3 border-t border-line" />}
      {gates}
    </MoveFrame>
  )
}
