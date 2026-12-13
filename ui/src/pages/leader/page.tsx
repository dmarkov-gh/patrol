import clsx from 'clsx'
import { MessagesSquare } from 'lucide-react'
import { type ReactNode } from 'react'

import { useAnchorFlash } from '../../app/hooks'
import { PagePins } from '../../features/pins'
import { NavRow } from '../../app/nav-row'
import { usePair } from '../../app/wide-link'
import { useAnchor, usePanel } from '../../lib/route'
import { useBoardKey } from '../../lib/store'
import { PageHead } from '../../ui/page-head'
import { StepperCard, StepperPage, type StepperGroup } from './board'
import { banterAnchor, Conversation, type TalkEvent } from './conversation'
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
  const page = LEADER_PAGE[role] ?? role
  useAnchorFlash(undefined, !banterAnchor(useAnchor()))
  return (
    <Conversation
      c={card}
      id={page + '-talk'}
      fixed={!panel}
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
      <LeaderConversation role={role} events={events} headless />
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
  // The panel.
  hero: ReactNode
  navs?: ReactNode // nav rows of their own group above the rows
  rows?: ReactNode // nav rows in the group before Banter
  children?: ReactNode // sections between the rows and the conversation
  after?: ReactNode // sections after the conversation
  // At wide.
  above?: ReactNode // before the board, the page's filter
  between?: ReactNode // between the board and the conversation
  cards?: ReactNode // cards beside the conversation
  cardsAfter?: ReactNode // cards after the conversation
  wide?: ReactNode // below them
  events?: TalkEvent[] // shown in the conversation at their time
  asks?: ReactNode // under the hero; at wide between the filter and the board
}

// One leader page shape: hero with its Board link, the leader's sections, the conversation; wide, the Board
// inline, the cards with the conversation, the rest.
export function LeaderPage({
  role,
  board,
  hero,
  navs,
  rows,
  children,
  after,
  above,
  between,
  cards,
  cardsAfter,
  wide,
  events,
  asks,
}: LeaderPageProps) {
  const panel = usePanel()
  const { paired } = usePair()
  const talk = useBoardKey(b => leaderCard(b, role).talk ?? 0)
  if (!panel)
    return (
      <div className="flex min-w-0 flex-col gap-4">
        <PagePins page={pinPage(role)} />
        {above}
        {asks}
        <StepperCard
          prefix={board.prefix}
          groups={board.groups}
          right={board.right}
          open={[LEADER_PAGE[role] ?? role, 'board']}
        />
        {between}
        <div className="grid min-w-0 items-start gap-4 @7xl:grid-cols-2">
          {cards}
          <LeaderConversation role={role} className="@7xl:only:col-span-2" events={events} />
          {cardsAfter}
        </div>
        {wide}
      </div>
    )
  return (
    <div className="flex min-w-0 flex-col">
      {hero}
      {asks && <div className="px-3 py-3">{asks}</div>}
      <PagePins page={pinPage(role)} />
      {navs && <div className="flex flex-col border-b border-line">{navs}</div>}
      {(rows || paired) && (
        <div className="flex flex-col border-b border-line">
          {rows}
          {paired && (
            <NavRow to={[LEADER_PAGE[role] ?? role, 'banter']} icon={MessagesSquare} label="Banter" note={talk} />
          )}
        </div>
      )}
      {children}
      {!paired && <LeaderConversation role={role} events={events} />}
      {after}
    </div>
  )
}
