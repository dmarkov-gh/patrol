import clsx from 'clsx'
import { useContext, type ReactNode } from 'react'

import { useAnchorFlash } from '../../app/hooks'
import { PagePins } from '../../features/pins'
import { useAnchor, usePanel } from '../../lib/route'
import { useBoardKey } from '../../lib/store'
import { HeroBox, HeroUnder } from '../../scene/hero'
import { PageBody } from '../../ui/page-body'
import { PageHead } from '../../ui/page-head'
import { FlatBlocks } from '../../ui/section'
import { StepperCard, StepperPage, type StepperGroup } from './board'
import { banterAnchor, Conversation, type TalkEvent } from './conversation'
import { BoardHealth } from './health'
import { LEADER_PAGE, leaderCard } from './leader'

import type { ReadWindow } from '../../ui/windowed-list'

// `<total> · <exception>`: the exception only when there is one.
export const note = (total: number | string, exception?: ReactNode) =>
  exception ? (
    <>
      {total} · {exception}
    </>
  ) : (
    total
  )

export function LeaderConversation({
  role,
  className,
  read,
  events,
  headless,
}: {
  role: string
  className?: string
  read?: ReadWindow
  events?: TalkEvent[]
  headless?: boolean
}) {
  const card = useBoardKey(b => leaderCard(b, role))
  const panel = usePanel()
  const flat = useContext(FlatBlocks)
  const page = LEADER_PAGE[role] ?? role
  useAnchorFlash(undefined, !banterAnchor(useAnchor()))
  return (
    <Conversation
      c={card}
      id={page + '-talk'}
      fixed={!panel && !flat}
      overview={!panel}
      className={className}
      read={read}
      events={events}
      headless={headless}
    />
  )
}

export function LeaderBanterPage({ role, events }: { role: string; events?: TalkEvent[] }) {
  const panel = usePanel()
  return (
    <div className="flex min-w-0 flex-col">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead title="Banter" />
      </div>
      <div data-sub-block="Banter" className="flex min-w-0 flex-col">
        <LeaderConversation role={role} events={events} headless />
      </div>
    </div>
  )
}

export function LeaderBoardPage({
  prefix,
  groups,
  right,
}: {
  prefix: string
  groups: StepperGroup[]
  right?: ReactNode
}) {
  return <StepperPage prefix={prefix} groups={groups} right={right} />
}

// The Pins page a leader's page is.
const pinPage = (role: string) => {
  const page = LEADER_PAGE[role]
  return page === 'tasks' || page === 'reviews' ? page : 'issues'
}

type LeaderPageProps = {
  role: string
  board: { prefix: string; groups: StepperGroup[]; right?: ReactNode }
  hero: ReactNode
  navs?: ReactNode // nav rows of their own group above the rows
  rows?: ReactNode // nav rows in the group before Banter
  children?: ReactNode // sections between the rows and the conversation
  after?: ReactNode // sections after the conversation
  events?: TalkEvent[] // shown in the conversation at their time
  asks?: ReactNode // under the hero
  desk?: ReactNode // in Bridge the rest of the page's height under the hero and pins, in place of all the rest
}

// One leader page shape: hero, asks, the leader's sections, the conversation, the rest. Bridge opens the sections with
// the Board, ends them with the rest and puts the conversation in the right column.
export function LeaderPage({ role, board, hero, navs, rows, children, after, events, asks, desk }: LeaderPageProps) {
  const panel = usePanel()
  if (desk && !panel)
    return (
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <HeroBox>
          <HeroUnder.Provider value={<BoardHealth role={role} />}>{hero}</HeroUnder.Provider>
          <PagePins page={pinPage(role)} />
        </HeroBox>
        {desk}
      </div>
    )
  return (
    <div className="flex min-w-0 flex-col">
      {hero}
      {asks && <div className="px-3 py-3">{asks}</div>}
      <BoardHealth role={role} />
      <PageBody side={<LeaderConversation role={role} events={events} />}>
        {!panel && (
          <StepperCard
            prefix={board.prefix}
            groups={board.groups}
            right={board.right}
            open={[LEADER_PAGE[role] ?? role, 'board']}
          />
        )}
        <PagePins page={pinPage(role)} />
        {navs && <div className="flex flex-col border-b border-line">{navs}</div>}
        {rows && <div className="flex flex-col border-b border-line">{rows}</div>}
        {children}
        {!panel && after}
      </PageBody>
      {panel && after}
    </div>
  )
}
