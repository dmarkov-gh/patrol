import { useMemo, useState, type ComponentProps, type ReactNode } from 'react'

import { SeverityNit, SeverityShould, type Finding } from '../../api/contract'
import { navIcon } from '../../app/nav'
import { findTask, plannerAskOf } from '../../lib/board'
import { PanelContext } from '../../lib/route'
import { BoardFixture, useLoadedBoard } from '../../lib/store'
import { type Crumb, HeadChips, PageHead } from '../../ui/page-head'
import { Activity } from '../task/activity'
import { TaskChains } from '../task/chains'
import { PlannerHero, TaskTrack, PartCard, PartColumn } from '../../features/tasks'
import { DiffCard } from '../task/diff-tab'
import { FileBody, Files } from '../task/files'
import { TaskPage } from '../task/page'
import { TaskMove } from '../task/task-move'
import { PartAsks, PartTaps } from '../task/part-asks'
import { TASK_STAGES, waitsForYou } from '../task/part-route'
import { PartsSection } from '../task/parts'
import { Skeleton } from '../../ui/skeleton'
import { TaskFixture, type TaskData } from '../task/shared'
import { TaskWide } from '../task/wide'
import { type Fixture } from '../../features/page'
import { cardBanter, DEMO_DIFF, LONG_TEXT } from './fixtures'
import { Caption } from './item'
import { Frame, OnBoard, State } from './leaders'
import { KIT_TASK, kitParts, kitTaskBoard, kitTaskData, kitTaskRow } from './task-fixtures'
import {
  RefProposals,
  WaitDeferred,
  WaitFeature,
  WaitUserAction,
  type Ask,
  type ItemView,
  type Step,
} from '../../api/tracker'

import type { StepAct } from '../../lib/cards'
import type { RolloutRow, TaskDetail, TaskRow, Tone } from '../../lib/types'

const noop = () => {}

const TASKS_CRUMBS: Crumb[] = [{ label: 'Tasks', to: ['tasks'], icon: navIcon({ id: 'tasks', label: 'Tasks' }, null) }]

// The task's data as the API would give it; `loading` gives none, so the blocks read as still loading.
function WithData({ fixture, children }: { fixture: Fixture; children: (d: TaskData) => ReactNode }) {
  const data = useMemo(() => (fixture === 'loading' ? null : kitTaskData(fixture)), [fixture])
  if (!data) return children({ detail: null })
  return <TaskFixture.Provider value={data}>{children(data)}</TaskFixture.Provider>
}

const Panel = ({ children }: { children: ReactNode }) => (
  <PanelContext.Provider value>
    <div className="card max-w-[430px] overflow-hidden pb-3">{children}</div>
  </PanelContext.Provider>
)

const Wide = ({ children }: { children: ReactNode }) => (
  <PanelContext.Provider value={false}>
    <div className="@container flex min-w-0 flex-col">{children}</div>
  </PanelContext.Provider>
)

const Column = ({ children }: { children: ReactNode }) => <div className="flex min-w-0 flex-col gap-3">{children}</div>

const STAGE_TONE: Partial<Record<string, Tone>> = { design: 'you', done: 'done' }

function Heroes({ fixture }: { fixture: Fixture }) {
  const parts = useParts(KIT_TASK) ?? []
  const base = kitTaskRow(fixture)
  const row = (over: Partial<TaskRow>): TaskRow => ({ ...base, ...over })
  const stages: [string, TaskRow][] = TASK_STAGES.map(stage => [
    stage,
    row({ stage, tone: STAGE_TONE[stage] ?? base.tone }),
  ])
  const states: [string, string, TaskRow][] = [
    ...stages.map(([s, t]): [string, string, TaskRow] => ['stage ' + s, KIT_TASK, t]),
    [
      'the planner asks you',
      'DEMO-102',
      row({ key: 'DEMO-102', tone: 'you', you: true, asks: true, line: 'question' }),
    ],
    ['research chat open', 'DEMO-103', row({ key: 'DEMO-103', planner: false, chat: 'chat-DEMO-103', can: {} })],
    ['planner off', 'DEMO-104', row({ key: 'DEMO-104', planner: false, workers: 0, can: { start: true } })],
  ]
  return (
    <Column>
      {fixture === 'loading' && (
        <State name="no task row yet">
          <Panel>
            <Column>
              <TaskTrack taskKey={KIT_TASK} parts={[]} />
              <PlannerHero taskKey={KIT_TASK} />
            </Column>
          </Panel>
        </State>
      )}
      {states.map(([name, key, t]) => (
        <State key={name} name={name}>
          <Panel>
            <Column>
              <TaskTrack t={t} taskKey={key} parts={key === KIT_TASK ? parts : []} />
              <PlannerHero t={t} taskKey={key} parts={key === KIT_TASK ? parts : []} />
            </Column>
          </Panel>
        </State>
      ))}
    </Column>
  )
}

function useParts(key: string) {
  return useLoadedBoard().tasks.find(x => x.key === key)?.parts
}

function Pages({ fixture }: { fixture: Fixture }) {
  const first = String(useParts(KIT_TASK)?.[0]?.id ?? 310)
  const tabs: [string, ComponentProps<typeof TaskPage>][] = [
    ['Activity', { taskKey: KIT_TASK, tab: 'activity' }],
    ['Files', { taskKey: KIT_TASK, tab: 'files' }],
    ['a part’s route', { taskKey: KIT_TASK, tab: 'part', sub: first }],
  ]
  return (
    <WithData fixture={fixture}>
      {() => (
        <Column>
          {tabs.map(([name, p]) => (
            <State key={name} name={name}>
              <Panel>
                <TaskPage {...p} />
              </Panel>
            </State>
          ))}
        </Column>
      )}
    </WithData>
  )
}

function Wides({ fixture }: { fixture: Fixture }) {
  const b = useLoadedBoard()
  const t = findTask(b, KIT_TASK)
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          {(['changes', 'files'] as const).map(tab => (
            <State key={tab} name={tab}>
              <Wide>
                <TaskWide t={t} taskKey={KIT_TASK} detail={d.detail} tab={tab} err={d.err} />
              </Wide>
            </State>
          ))}
        </Column>
      )}
    </WithData>
  )
}

function Moves({ fixture }: { fixture: Fixture }) {
  const b = useLoadedBoard()
  const t = findTask(b, KIT_TASK)
  const asked = !!plannerAskOf(b, KIT_TASK)
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          <State name={asked ? 'the planner asks you, files proposed, the gates' : 'no question: the gates alone'}>
            <Panel>
              <TaskMove t={t} taskKey={KIT_TASK} detail={d.detail} chained />
            </Panel>
          </State>
          <State name="named, on the tasks page: headed by the task, with rollout checks and prod deploys">
            <div className="max-w-[430px]">
              <TaskMove t={t} taskKey={KIT_TASK} detail={d.detail} named />
            </div>
          </State>
          <State name="nothing waits: no box">
            <Panel>
              <BoardFixture.Provider value={{ ...b, moves: [] }}>
                <TaskMove t={t} taskKey={KIT_TASK} detail={null} chained />
              </BoardFixture.Provider>
              <Caption>no box</Caption>
            </Panel>
          </State>
        </Column>
      )}
    </WithData>
  )
}

function Activities({ fixture }: { fixture: Fixture }) {
  const b = useLoadedBoard()
  const t = findTask(b, KIT_TASK)
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          <State name={d.detail?.call ? 'call ' + d.detail.call : 'no call'}>
            <Panel>
              <Activity t={t} taskKey={KIT_TASK} detail={d.detail} />
            </Panel>
          </State>
          <State name="the research chat holds it">
            <Panel>
              <Activity
                t={t && { ...t, chat: 'chat-' + KIT_TASK }}
                taskKey={KIT_TASK}
                detail={d.detail && { ...d.detail, call: 'locked' }}
              />
            </Panel>
          </State>
        </Column>
      )}
    </WithData>
  )
}

function FilesDemo({ fixture }: { fixture: Fixture }) {
  const [sel, setSel] = useState<string>()
  const t = findTask(useLoadedBoard(), KIT_TASK)
  const long = fixture === 'long'
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          <State name="Files">
            <Panel>
              <Files
                taskKey={KIT_TASK}
                summary={t?.summary}
                detail={d.detail}
                sel={sel}
                onSel={setSel}
                failed={!!d.err}
              />
            </Panel>
          </State>
          <State name="FileBody: the card, markdown, plain text, loading">
            <div className="card flex max-w-[640px] flex-col gap-4 px-6 py-5">
              <FileBody name="task.md" text={d.files?.['task.md'] ?? null} taskKey={KIT_TASK} summary={t?.summary} />
              <FileBody
                name="plan-DEMO-101.md"
                text={'# Plan\n\n' + (long ? LONG_TEXT : 'Retry once within the budget.')}
                taskKey={KIT_TASK}
              />
              <FileBody name="notes-gate.txt" text={long ? LONG_TEXT : 'gate splits env -S once'} taskKey={KIT_TASK} />
              <FileBody name="report.md" text={null} taskKey={KIT_TASK} />
            </div>
          </State>
        </Column>
      )}
    </WithData>
  )
}

type DiffState = ComponentProps<typeof DiffCard>['d']

const diffState = (over: Partial<DiffState>): DiffState => ({
  diff: null,
  err: '',
  setScope: noop,
  reload: noop,
  ...over,
})

function Diffs({ fixture }: { fixture: Fixture }) {
  const states: [string, DiffState, boolean?][] = [
    ['no worktrees', diffState({}), true],
    ['failed', diffState({ err: 'git diff main...DEMO-101-gate: exit 128' })],
    ['loading', diffState({})],
    ['pushed: the scope switch', diffState({ diff: { ...DEMO_DIFF, pushed: 'abc1234' } })],
  ]
  const only: Partial<Record<Fixture, string>> = { loading: 'loading', empty: 'no worktrees' }
  const shown = states.filter(([name]) => !only[fixture] || only[fixture] === name)
  return (
    <Column>
      {shown.map(([name, d, empty]) => (
        <State key={name} name={name}>
          <Wide>
            <div className="flex min-w-0">
              <DiffCard d={d} empty={empty} />
            </div>
          </Wide>
        </State>
      ))}
    </Column>
  )
}

function Parts() {
  const parts = useParts(KIT_TASK) ?? []
  return (
    <Panel>
      <PartsSection parts={parts} taskKey={KIT_TASK} />
    </Panel>
  )
}

const SHIP_FINDINGS: Finding[] = [
  { severity: SeverityShould, path: 'gate/args.go', line: 12, text: 'The flag default is read twice.' },
  { severity: SeverityNit, path: 'gate/args_test.go', line: 40, text: 'The helper name hides what it waits for.' },
]

// A part at one of its asks, under its own id so its drafts stay its own.
function askingPart(p: ItemView, id: number, ask?: Partial<Ask>, over: Partial<ItemView> = {}): ItemView {
  const base = p.asks?.[0]
  return {
    ...p,
    id,
    state: 'asking',
    asks: base ? [{ ...base, id: id * 10, item: id, ...ask }] : [],
    ...over,
  }
}

// A part patrol resumes itself once its proposals are applied.
const proposalsPart = (p: ItemView): ItemView => ({
  ...p,
  id: 335,
  state: 'waiting',
  asks: [],
  ask: undefined,
  waiting: { reason: WaitUserAction, ref: RefProposals },
})

// The part card at each ask form: Rework and Drop alone, Ship with findings, held by the design, Resume or apply proposals with no ask.
function askStates(fixture: Fixture): [string, ItemView, boolean][] {
  const [, shipping, blocked] = kitParts(fixture === 'empty' ? 'default' : fixture)
  const ship = kitParts('default')[1]
  const asking = { ...shipping, asks: ship.asks }
  return [
    [
      'ask: Rework and Drop under What to change',
      askingPart(asking, 330, {
        question: 'Review found a blocker the coder cannot settle; rework it?',
        options: (ship.asks?.[0]?.options ?? []).filter(o => o.action !== 'ship'),
      }),
      false,
    ],
    ['ask: the Ship form with findings', askingPart(asking, 331, { findings: SHIP_FINDINGS }), false],
    ['ask: amended by the pending design, Ship held', askingPart(asking, 332), true],
    [
      'no ask: Resume',
      {
        ...blocked,
        id: 333,
        waiting: { reason: WaitUserAction, ref: 'The devkube was lost; resume when it is back.' },
      },
      false,
    ],
    ['no ask: apply proposals', proposalsPart(blocked), false],
  ]
}

// A part waiting for a feature with the runner's stored decision; `long` gives a reason the line cuts.
function decidedPart(fixture: Fixture): ItemView {
  const [p] = kitParts(fixture === 'empty' ? 'default' : fixture)
  return {
    ...p,
    id: 334,
    state: 'waiting',
    asks: [],
    steps: (p.steps ?? []).map(s => ({ ...s, ended: s.ended || s.started + 60 })),
    trail: (p.trail ?? []).map(s => ({ ...s, ended: s.ended || s.started + 60 })),
    ask: undefined,
    waiting: { reason: WaitFeature, ref: 'docker' },
    decided: {
      step: 'code',
      reason: fixture === 'long' ? LONG_TEXT : 'the code step waits for docker to be ready',
      at: Math.floor(Date.now() / 1000) - 40 * 60,
    },
  }
}

const amending = (d: TaskDetail | null, id: number): TaskDetail | null =>
  d && { ...d, design: { parts: d.design?.parts ?? [], file: d.design?.file, amend: [id] } }

function PartInColumn({ part, parts, detail }: { part: ItemView; parts: ItemView[]; detail: TaskDetail | null }) {
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  const [acting, setActing] = useState<StepAct | null>(null)
  return (
    <div className="flex min-w-0 flex-col rounded-lg border border-line">
      <div ref={setSlot} className="border-b border-line px-3 py-2" />
      <PartColumn
        taskKey={KIT_TASK}
        part={part}
        parts={parts}
        detail={detail}
        read={cardBanter(part)}
        slot={slot}
        acting={acting}
        onAct={setActing}
        onDiff={noop}
        onSent={noop}
      />
    </div>
  )
}

function Cards({ fixture }: { fixture: Fixture }) {
  const parts = useParts(KIT_TASK) ?? []
  const shown: [string, string, ItemView | undefined, boolean][] = [
    ...parts.slice(0, 2).map((p): [string, ItemView, boolean] => [p.state + ' · ' + (p.name ?? ''), p, false]),
    ...askStates(fixture),
  ].map(([name, p, amend]) => [name, String(p.id), p, amend])
  shown.push(['gone or loading', '999', undefined, false])
  const decided = decidedPart(fixture)
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          {shown.map(([name, id, part, amend]) => (
            <State key={name} name={name}>
              <Panel>
                <div className="px-3 pt-2">
                  <PartCard
                    taskKey={KIT_TASK}
                    id={id}
                    part={part}
                    parts={parts}
                    detail={amend ? amending(d.detail, Number(id)) : d.detail}
                    read={cardBanter(part)}
                  />
                </div>
              </Panel>
            </State>
          ))}
          <State name="waiting · stored decision: hero in Lookout">
            <Panel>
              <div className="px-3 pt-2">
                <PartCard
                  taskKey={KIT_TASK}
                  id={String(decided.id)}
                  part={decided}
                  parts={parts}
                  detail={d.detail}
                  read={cardBanter(decided)}
                />
              </div>
            </Panel>
          </State>
          <State name="waiting · stored decision: the part’s column, wide">
            <Wide>
              <PartInColumn part={decided} parts={parts} detail={d.detail} />
            </Wide>
          </State>
        </Column>
      )}
    </WithData>
  )
}

function Asks({ fixture }: { fixture: Fixture }) {
  const parts = useParts(KIT_TASK) ?? []
  const asking = parts.filter(waitsForYou)
  const shipping = asking.find(p => p.asks?.some(a => a.options.some(o => o.action === 'ship')))
  const withFindings = shipping && {
    ...shipping,
    asks: shipping.asks?.map(a => ({ ...a, findings: SHIP_FINDINGS })),
  }
  return (
    <Column>
      <State name="PartAsks">
        <div className="max-w-[430px]">
          <PartAsks taskKey={KIT_TASK} parts={parts} />
          {!asking.length && <Caption>no part asks: no block</Caption>}
        </div>
      </State>
      {parts[0] && (
        <State name="PartAsks · apply proposals: no taps">
          <div className="max-w-[430px]">
            <PartAsks taskKey={KIT_TASK} parts={[proposalsPart(parts[0])]} />
          </div>
        </State>
      )}
      {asking.map(p => (
        <State key={p.id} name={'PartTaps · ' + (p.name ?? '')}>
          <Frame>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <PartTaps part={p} />
            </div>
          </Frame>
        </State>
      ))}
      {parts[0] && (
        <State name="PartTaps · deferred">
          <Frame>
            <PartTaps part={{ ...parts[0], state: 'waiting', waiting: { reason: WaitDeferred, ref: 'DEMO-101' } }} />
            <Caption>deferred · DEMO-101</Caption>
          </Frame>
        </State>
      )}
      {withFindings && (
        <State name="PartTaps · Ship with findings">
          <Frame>
            <PartTaps part={withFindings} />
          </Frame>
        </State>
      )}
      {fixture === 'waiting' && parts[1] && (
        <State name="PartTaps · amended by the pending design: no Ship">
          <Frame>
            <PartTaps part={parts[1]} amended />
            <Caption>no taps</Caption>
          </Frame>
        </State>
      )}
    </Column>
  )
}

function demo(name: string, fixture: Fixture): ReactNode {
  switch (name) {
    case 'PlannerHero':
      return <Heroes fixture={fixture} />
    case 'TaskPage':
      return <Pages fixture={fixture} />
    case 'TaskWide':
      return <Wides fixture={fixture} />
    case 'TaskMove':
      return <Moves fixture={fixture} />
    case 'TaskTitle · Skeleton':
      return (
        <Column>
          <State name="TaskTitle">
            <Panel>
              <div className="px-3 pt-1">
                <PageHead
                  stack
                  lead={<span className="font-mono text-body text-accent">{KIT_TASK}</span>}
                  title={fixture === 'long' ? LONG_TEXT : 'Retry the poster'}
                  crumbs={TASKS_CRUMBS}
                  meta={<HeadChips items={['In Progress']} />}
                />
                <PageHead
                  stack
                  lead={<span className="font-mono text-body text-accent">{KIT_TASK}</span>}
                  title=""
                  crumbs={TASKS_CRUMBS}
                />
              </div>
            </Panel>
          </State>
          <State name="Skeleton while loading">
            <Skeleton />
          </State>
          <State name="Skeleton failed: nothing">
            <Skeleton failed />
          </State>
        </Column>
      )
    case 'Task activity':
      return <Activities fixture={fixture} />
    case 'TaskChains':
      return <Chains fixture={fixture} />
    case 'Files · FileBody':
      return <FilesDemo fixture={fixture} />
    case 'DiffCard':
      return <Diffs fixture={fixture} />
    case 'PartsSection':
      return <Parts />
    case 'PartCard':
      return <Cards fixture={fixture} />
    case 'PartAsks':
      return <Asks fixture={fixture} />
    default:
      return null
  }
}

// The task's chains: a part with worktree, devkube, MR, release, a choosing and a failed rollout; a done part;
// `no part` worktree and MR chains. Then one part's own Chain, open and closed on the Board, and none.
function Chains({ fixture }: { fixture: Fixture }) {
  const b = useLoadedBoard()
  const parts = useParts(KIT_TASK) ?? []
  const t = findTask(b, KIT_TASK)
  const sessions = b.sessions.filter(s => s.task === KIT_TASK)
  const gate = parts.find(p => p.name === 'gate' && p.mr)
  const docs = parts.find(p => p.name === 'docs' && p.mr)
  const [mr0, rel0] = [b.mrs[0], b.releases[0]]
  if (!gate?.mr || !docs?.mr || !mr0 || !rel0 || !t)
    return (
      <WithData fixture={fixture}>
        {d => (
          <Panel>
            <TaskChains t={t} taskKey={KIT_TASK} detail={d.detail} parts={parts} sessions={sessions} onDiff={noop} />
            <Caption>no worktree, MR, release or rollout: no section</Caption>
          </Panel>
        )}
      </WithData>
    )
  const lastStep: Step = {
    id: 99,
    item: gate.id,
    attempt: 1,
    step: 'rollout',
    round: 1,
    role: 'patrol',
    started: 1,
    ended: 2,
    result: 'failed',
    output: {},
  }
  const failed: ItemView = { ...gate, state: 'working', asks: [], steps: [...(gate.steps ?? []), lastStep] }
  const shown = parts.map(p => (p.id === gate.id ? failed : p))
  const ro = (id: number, over: Partial<RolloutRow>): RolloutRow => ({
    id,
    service: 'gate',
    env: 'prod',
    ref: 'v1.2.4',
    status: 'done',
    tone: 'done',
    key: KIT_TASK,
    checks: [],
    can: {},
    ...over,
  })
  const withGate = (part: ItemView) =>
    b.tasks.map(x => (x.key === KIT_TASK ? { ...x, parts: x.parts.map(p => (p.id === gate.id ? part : p)) } : x))
  const board = {
    ...b,
    tasks: withGate(failed),
    mrs: [
      mr0,
      { ...mr0, name: 'gate!17', url: gate.mr, title: 'Gate the split' },
      { ...mr0, name: 'docs!8', url: docs.mr, title: 'Document the retry budget', badge: 'merged', can: {} },
    ],
    releases: [
      { ...rel0, name: 'gate', url: gate.mr, tag: 'v1.2.4' },
      { ...rel0, name: 'docs', url: docs.mr, tag: 'v1.2.0', stage: 'success', prod: 'success', tone: 'done' as const },
    ],
    rollouts: [
      ro(21, {
        env: 'stage',
        status: 'choosing',
        tone: 'you',
        mrs: [gate.mr],
        offer: ['0m', '30m', '1h'],
        pick: ['0m'],
        can: { run: true, skip: true },
      }),
      ro(22, {
        tone: 'fail',
        mrs: [gate.mr],
        verdict: 'error rate 4% after the deploy',
        checks: [
          { name: 'now', mark: '✓', tone: 'done' },
          { name: '30m', mark: '✕', tone: 'fail', text: 'error rate 4%' },
        ],
      }),
      ro(23, { service: 'docs', ref: 'v1.2.0', mrs: [docs.mr] }),
    ],
  }
  const reports = { repo: 'reports', dir: '/repos/reports', branch: KIT_TASK + '-report-fix', path: '/repos/reports' }
  const loose: TaskRow = { ...t, worktrees: [...(t.worktrees ?? []), reports] }
  return (
    <WithData fixture={fixture}>
      {d => (
        <Column>
          <State name="the task's chains: a full chain, a done part, no part chains">
            <OnBoard b={board}>
              <Panel>
                <TaskChains
                  t={loose}
                  taskKey={KIT_TASK}
                  detail={d.detail}
                  parts={shown}
                  sessions={sessions}
                  onDiff={noop}
                />
              </Panel>
            </OnBoard>
          </State>
          <State name="a part's own Chain: no head line, Accept and Retry rollout">
            <OnBoard b={board}>
              <Panel>
                <TaskChains
                  taskKey={KIT_TASK}
                  detail={d.detail}
                  parts={shown}
                  part={failed}
                  sessions={sessions}
                  onDiff={noop}
                />
              </Panel>
            </OnBoard>
          </State>
          <State name="a part closed on the Board, its record still failed: no Accept, no Retry rollout">
            <OnBoard b={{ ...board, tasks: withGate({ ...failed, state: 'done' }) }}>
              <Panel>
                <TaskChains
                  taskKey={KIT_TASK}
                  detail={d.detail}
                  parts={shown}
                  part={failed}
                  sessions={sessions}
                  onDiff={noop}
                />
              </Panel>
            </OnBoard>
          </State>
          <State name="none: no section">
            <OnBoard b={{ ...b, mrs: [], releases: [], rollouts: [], devkubes: [] }}>
              <Panel>
                <TaskChains taskKey={KIT_TASK} detail={null} parts={[]} sessions={[]} onDiff={noop} />
                <Caption>no section</Caption>
              </Panel>
            </OnBoard>
          </State>
        </Column>
      )}
    </WithData>
  )
}

// The task page's blocks on the task board, the data-reading ones on the task's fixture data.
export function taskDemo(name: string, fixture: Fixture): ReactNode {
  const node = demo(name, fixture)
  return node && <OnBoard b={kitTaskBoard(fixture)}>{node}</OnBoard>
}
