import { ChevronsUpDown, List, Plus, Search } from 'lucide-react'
import { Suspense, useState, type ReactNode } from 'react'

import { WalkBar, type Walk } from '../../app/walk'
import { PanelContext } from '../../lib/route'
import { useLoadedBoard } from '../../lib/store'
import { DeskFooter, DeskFrame, DeskKeyButton, DeskMeter, DeskPane, DeskRow, DeskTabs } from '../../ui/desk'
import { FullPage } from '../../ui/full-card'
import { CrumbsContext } from '../../ui/page-head'
import { DeskSkeleton, Skeleton } from '../../ui/skeleton'
import { Pane, WRow, WideGrid, Widget } from '../../ui/widget'
import {
  ChatsSection,
  ChatsWide,
  FilterInput,
  InProgressCard,
  LazyDesk,
  LooseCard,
  TaskLists,
  TaskListsWide,
  everyTask,
} from '../../features/tasks'
import { TaskFixture } from '../task/shared'
import { NewBox } from '../tasks/new-box'
import { ChatWRow } from '../tasks/rows'
import { TaskCard } from '../tasks/task-card'
import { type Fixture } from '../../features/page'
import { Caption } from './item'
import { OnBoard, State } from './leaders'
import { kitDeskBoard, kitTaskBoard, kitTaskData } from './task-fixtures'

import type { DeskHint } from '../../ui/desk'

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
        <State name="DeskSkeleton: a Bridge page while it loads">
          <Wide>
            <div className="col-span-12 flex">
              <DeskSkeleton label="Loading the board…" />
            </div>
          </Wide>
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

const DESK_VIEWS = [
  { id: 'jira', label: 'jira', count: 2, hot: true },
  { id: 'local', label: 'local', count: 1 },
]

const MANY_VIEWS = ['jira', 'local', 'research', 'runs', 'releases', 'archive', 'drafts'].map((id, n) => ({
  id,
  label: id,
  count: n + 1,
}))

function ManyViews() {
  const [view, setView] = useState('jira')
  return (
    <div className="max-w-80">
      <DeskTabs label="Many views" tabs={MANY_VIEWS} value={view} onPick={setView} turnKeys={['[', ']']} overflow />
    </div>
  )
}

const NO_HINTS: DeskHint[] = [
  { keys: '⏎', label: 'Ship it?', tone: 'fail', onPress: noop },
  { keys: '↑↓', label: 'move', onPress: noop },
  { keys: '?', label: 'keys', onPress: noop },
]

// A desk of its own parts: an armed Enter, a failed command and the find field.
function DeskParts() {
  const [q, setQ] = useState('poster')
  const [mode, setMode] = useState('epics')
  const modes = {
    items: [
      { id: 'tasks', label: 'tasks', icon: <List className="size-3.5" /> },
      { id: 'epics', label: 'epics', icon: <span aria-hidden>◆</span> },
    ],
    value: mode,
    key: 'e',
    onPick: setMode,
  }
  return (
    <div className="flex h-[36rem] min-w-0 flex-col">
      <DeskFrame
        label="Desk parts"
        tabs={
          <DeskTabs
            label="Views"
            tabs={DESK_VIEWS.map(v => (v.id === 'jira' ? { ...v, modes } : v))}
            value="jira"
            onPick={noop}
            turnKeys={['[', ']']}
            overflow
            right={
              <>
                <DeskKeyButton keys="/" label="Find" icon={<Search className="size-3.5" />} onPress={noop} />
                <DeskKeyButton keys="z" label="Fold" icon={<ChevronsUpDown className="size-3.5" />} onPress={noop} />
                <DeskKeyButton keys="n" label="New chat" icon={<Plus className="size-3.5" />} onPress={noop} />
              </>
            }
          />
        }
        list={
          <>
            <DeskPane
              title="Your move"
              tone="you"
              count={1}
              on
              rows={[
                <DeskRow
                  key="DEMO-101"
                  refText="DEMO-101"
                  title="Retry the poster within a budget"
                  mark={<DeskMeter done={2} work={1} total={6} />}
                  state="ship"
                  tone="you"
                  on
                  hot
                  onPick={noop}
                />,
              ]}
            />
            <DeskPane title="In work" count={0} rows={[]} empty="Nothing in work." />
          </>
        }
        detail={<DeskPane title="DEMO-101 Retry the poster within a budget" className="flex-1" />}
        footer={
          <>
            <DeskFooter
              block="jira"
              keys={NO_HINTS}
              say={{ text: 'Ship failed', tone: 'fail' }}
              mark={{ label: '5', title: 'Next item that waits for you', onPress: noop }}
            />
            <DeskFooter
              block="jira"
              keys={NO_HINTS}
              echo={{ id: 1, key: 'q', text: 'no action here', tone: 'idle' }}
              onKeys={noop}
              again="Press x again"
              mark={{ label: '5', title: 'Next item that waits for you', onPress: noop }}
            />
            <DeskFooter
              block="find"
              keys={[]}
              find={{ value: q, onChange: setQ, onStep: noop, onClose: noop }}
              mark={{
                label: '2 of 5',
                title: 'Next item that waits for you',
                onPress: noop,
                before: { title: 'Previous item that waits for you', onPress: noop },
              }}
            />
          </>
        }
      />
    </div>
  )
}

const kitWalk = (now: Partial<Walk>): Walk => ({
  on: false,
  n: 5,
  bar: true,
  next: noop,
  prev: noop,
  leave: noop,
  seat: () => noop,
  press: noop,
  ...now,
})

function WalkBarOn({ walk }: { walk: Walk }) {
  return (
    <Panel>
      <p className="px-3 py-3 text-body">Ship the poster retry?</p>
      <WalkBar walk={walk} />
    </Panel>
  )
}

function DeskDemo({ fixture }: { fixture: Fixture }) {
  const [q, setQ] = useState('')
  return (
    <PanelContext.Provider value={false}>
      <TaskFixture.Provider value={kitTaskData(fixture)}>
        <OnBoard b={kitDeskBoard(fixture)}>
          <div className="flex min-w-0 flex-col gap-3">
            <State name="Desk: the views, the picked record and its feed; e groups Jira by epic">
              <div className="@container flex h-[48rem] min-w-0 flex-col">
                <Suspense fallback={<Skeleton />}>
                  <LazyDesk q={q} setQ={setQ} keys={false} />
                </Suspense>
              </div>
            </State>
            <State name="Its parts: an armed Enter, a failed command, a key with no action, the find field">
              <DeskParts />
            </State>
            <State name="DeskTabs: more views than fit, the rest behind +N">
              <ManyViews />
            </State>
            <State name="WalkBar in Lookout: before a walk">
              <WalkBarOn walk={kitWalk({})} />
            </State>
            <State name="WalkBar: during a walk">
              <WalkBarOn walk={kitWalk({ on: true, at: 2 })} />
            </State>
            <State name="WalkBar: during a walk, nothing waits any more">
              <WalkBarOn walk={kitWalk({ on: true, n: 0 })} />
            </State>
          </div>
        </OnBoard>
      </TaskFixture.Provider>
    </PanelContext.Provider>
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
  if (name === 'Desk') return <DeskDemo fixture={fixture} />
  const node = demo(name)
  return node && <OnBoard b={kitTaskBoard(fixture)}>{node}</OnBoard>
}
