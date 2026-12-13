import { useState, type ReactNode } from 'react'

import { PanelContext } from '../../lib/route'
import { useLoadedBoard } from '../../lib/store'
import { FullPage } from '../../ui/full-card'
import { CrumbsContext } from '../../ui/page-head'
import { Skeleton } from '../../ui/skeleton'
import { Pane, WRow, WideGrid, Widget } from '../../ui/widget'
import {
  ChatsSection,
  ChatsWide,
  FilterInput,
  InProgressCard,
  LooseCard,
  TaskLists,
  TaskListsWide,
  everyTask,
} from '../../features/tasks'
import { NewBox } from '../tasks/new-box'
import { ChatWRow } from '../tasks/rows'
import { TaskCard } from '../tasks/task-card'
import { type Fixture } from '../../features/page'
import { Caption } from './item'
import { OnBoard, State } from './leaders'
import { kitTaskBoard } from './task-fixtures'

const noop = () => {}

const Panel = ({ children }: { children: ReactNode }) => (
  <PanelContext.Provider value>
    <div className="card max-w-[430px] overflow-hidden">{children}</div>
  </PanelContext.Provider>
)

const Wide = ({ children }: { children: ReactNode }) => (
  <PanelContext.Provider value={false}>
    <WideGrid>{children}</WideGrid>
  </PanelContext.Provider>
)

function Lists() {
  const [q, setQ] = useState('')
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <State name="FilterInput: it filters both lists">
        <FilterInput q={q} setQ={setQ} />
      </State>
      <State name="TaskLists">
        <Panel>
          <TaskLists q={q} setQ={setQ} />
        </Panel>
      </State>
      <State name="TaskListsWide">
        <Wide>
          <TaskListsWide q={q} />
        </Wide>
      </State>
      <State name="InProgressCard and LooseCard in full mode: every row, no fold, no open icon">
        <Wide>
          <InProgressCard mode="full" />
          <LooseCard mode="full" />
        </Wide>
      </State>
    </div>
  )
}

function Chats() {
  const b = useLoadedBoard()
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <State name="ChatsSection">
        <Panel>
          <ChatsSection q="" />
        </Panel>
      </State>
      <State name="ChatsWide">
        <Wide>
          <ChatsWide q="" />
        </Wide>
      </State>
      {b.chats.length > 0 ? (
        <State name="ChatWRow: busy, parked, a command failing">
          <PanelContext.Provider value={false}>
            <Pane title="Chats" count={b.chats.length} className="max-w-[640px]">
              {b.chats.map(s => (
                <ChatWRow key={s.name} s={s} />
              ))}
            </Pane>
          </PanelContext.Provider>
        </State>
      ) : (
        <Caption>no chat: no section, no card</Caption>
      )}
    </div>
  )
}

function Cards() {
  const b = useLoadedBoard()
  const tasks = everyTask(b)
  if (!tasks.length) return <Caption>no task: no card</Caption>
  return (
    <Panel>
      {tasks.map(t => (
        <TaskCard key={t.key} t={t} b={b} />
      ))}
    </Panel>
  )
}

const CARD_ROWS = ['DEMO-101', 'DEMO-102', 'DEMO-103', 'DEMO-104', 'DEMO-105', 'DEMO-106', 'DEMO-107'].map(key => (
  <WRow key={key} tone="idle" refText={key} title={'Task ' + key} />
))

const TASKS_CRUMB = [{ label: 'Tasks', to: ['tasks'] }]

// A card's open icon and See all foot link, then its page: a Skeleton before its request answers, the card in full mode after.
function FullCards() {
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <State name="OpenLink and SeeAll on a grid card">
        <Wide>
          <Widget
            title="In progress"
            count={7}
            span={6}
            open={['tasks', 'progress']}
            seeAll={['tasks', 'progress']}
            items={CARD_ROWS}
          />
        </Wide>
      </State>
      <CrumbsContext.Provider value={TASKS_CRUMB}>
        <State name="FullPage: PageHead over a Skeleton">
          <FullPage title="In progress">
            <Skeleton />
          </FullPage>
        </State>
        <State name="FullPage: the card in full mode">
          <FullPage title="In progress">
            <Wide>
              <Widget title="In progress" count={7} mode="full" items={CARD_ROWS} />
            </Wide>
          </FullPage>
        </State>
      </CrumbsContext.Provider>
    </div>
  )
}

function demo(name: string): ReactNode {
  switch (name) {
    case 'FullCard':
      return <FullCards />
    case 'TaskLists · TaskListsWide':
      return <Lists />
    case 'ChatsSection · ChatsWide':
      return <Chats />
    case 'TaskCard':
      return <Cards />
    case 'NewBox':
      return (
        <Panel>
          <NewBox onStarted={noop} onClose={noop} />
        </Panel>
      )
    default:
      return null
  }
}

// The Tasks page's lists, chats and new box on the task board, shaped by the fixture.
export function listsDemo(name: string, fixture: Fixture): ReactNode {
  const node = demo(name)
  return node && <OnBoard b={kitTaskBoard(fixture)}>{node}</OnBoard>
}
