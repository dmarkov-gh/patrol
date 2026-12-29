import clsx from 'clsx'
import { GitPullRequestDraft } from 'lucide-react'
import { useMemo, type ComponentProps, type ReactNode } from 'react'

import { ColNew, RunStart, RunStop, type Run } from '../../api/tracker'
import { LayoutContext, PanelContext } from '../../lib/route'
import { roleName } from '../../lib/names'
import { BoardFixture, useLoadedBoard } from '../../lib/store'
import { Critter } from '../../scene/critter'
import { HeroBand } from '../../scene/hero'
import { Crew } from '../../crew/crew-section'
import { spotOf } from '../../scene/spot-kinds'
import { FullSpot, GridSpots, SpotCell } from '../../scene/spots'
import { YouSpot } from '../../scene/you-spot'
import { TypeIcon } from '../../ui/marks'
import { reviewGroups } from '../../features/reviews'
import { foremanGroups, shipTasks } from '../../features/tasks'
import { MiniBoard } from '../leader/mini-board'
import { nextSpotOf, type NextView } from '../leader/next-run'
import { AskRow, IntakeToggle, LeaderHero, leaderMood, quietAct } from '../leader/hero'
import { ExpandedStepper, StepperCard, StepperPage, type StepperGroup } from '../leader/board'
import { Conversation, seedOf } from '../leader/conversation'
import { StageTrack } from '../leader/compact'
import { StageLanes, type CellStatus, type StageLane } from '../leader/lanes'
import { StepCard } from '../leader/step-card'
import { FOREMAN, INSPECTOR, LEADERS, STEWARD, intakeOn, leaderCard, type Word } from '../leader/leader'
import { LeaderBoardPage, LeaderConversation, LeaderPage } from '../leader/page'
import { RunToggle } from '../leader/run-control'
import { leaderRunSpot } from '../leader/run-spot'
import { CISpot, CommandsSpot, DeploySpot, TalkSpot, ciChip, talkChip } from '../live-spots'
import { useStewardGroups, StewardStage } from '../../features/issues'
import { ToolMark } from '../steward/lanes'
import { StuckMark } from '../steward/shared'
import { type Fixture } from '../../features/page'
import {
  LONG_TEXT,
  kitBanter,
  kitFlights,
  kitIssues,
  kitLeaderBoard,
  kitMrs,
  kitReviews,
  kitRollouts,
  kitRows,
  kitTalk,
  kitTasks,
} from './fixtures'
import { Caption } from './item'
import { KIT_DECK, KIT_DECK_TIP } from './page-fixtures'

import type { SceneAct } from '../../scene/scene'
import type { AreaCard, Board, LeaderCard, SessionRow, TaskCard, UserAct } from '../../lib/types'

const TASK = ['research', 'design', 'parts', 'release', 'done']
const PART = ['plan', 'code', 'checks', 'review', 'make', 'draft', 'ship', 'ci', 'team-review', 'merged']

const coder = (size: number) => <Critter kind="coder" name="sonnet" mood="busy" size={size} />

const toolDoer = (kind: string, name: string) => (
  <span className="relative flex">
    <Critter kind={kind} name={name} mood="busy" size={26} />
    <ToolMark kind={kind} />
  </span>
)

const stepDoers = (
  <>
    {toolDoer('coder', 'sonnet')}
    {toolDoer('editor', 'editor')}
  </>
)

const LANES: StageLane[] = [
  { key: 'a', refText: 'DEMO-101', to: '#', at: 2, tone: 'work', doers: coder(26) },
  { key: 'b', refText: 'DEMO-105', to: '#', at: 1, tone: 'you', asks: true },
  { key: 'c', refText: 'DEMO-88', to: '#', at: 3, tone: 'work' },
]

const REVIEW = ['new', 'reviewing', 'your pick', 'commented', "author's move", 'verdict']

const DRAFT: StageLane = {
  key: 'draft',
  refText: '!41',
  to: '#',
  at: 0,
  tone: 'idle',
  mark: <TypeIcon icon={GitPullRequestDraft} tone="idle" title="draft" small />,
  tips: (_, n) => (n === 0 ? 'new · draft' : undefined),
}

const ROUTE: CellStatus[] = ['done', 'current', 'todo', 'todo', 'todo', 'todo', 'skipped', 'todo']

const LONG_REF = 'DEMO-105-retry-budget-for-the-poster-client-with-backoff'

// The first two issues, tasks and reviews started then stopped by the user, every intake on or off.
function withRuns(b: Board, intake: boolean): Board {
  const mark = <T,>(list: T[], put: (x: T, run: Run) => T) =>
    list.map((x, n) => (n < 2 ? put(x, n ? RunStop : RunStart) : x))
  return {
    ...b,
    groups: b.groups.map(g => ({ ...g, tasks: mark(g.tasks, (t, run) => ({ ...t, run })) })),
    leaders: b.leaders?.map(l => ({
      ...l,
      intake,
      cards: l.role === 'inspector' ? mark(l.cards, (c, run) => ({ ...c, run })) : l.cards,
    })),
    steward: {
      ...b.steward,
      held: !intake,
      issues: mark(b.steward.issues, (i, run) => (i.flow ? { ...i, flow: { ...i.flow, run } } : i)),
    },
  }
}

function lanesOf(fixture: Fixture): StageLane[] {
  switch (fixture) {
    case 'long':
      return LANES.map(l => ({ ...l, refText: l.key === 'a' ? LONG_REF : l.refText, title: LONG_TEXT }))
    case 'failing':
      return [
        { ...LANES[0], failed: (_, n) => n === 1 },
        { ...LANES[2], tone: 'fail', failed: (_, n) => n === 3 },
      ]
    case 'waiting':
      return LANES.map(l => ({ ...l, tone: 'you', asks: true, doers: undefined }))
  }
  return [...LANES, { ...LANES[2], key: 'd' }, { ...LANES[2], key: 'e' }]
}

// The board's tasks with their second part waiting on the first, as groups; the reviews' for `reviews`.
function boardGroups(b: Board, reviews?: boolean): StepperGroup[] {
  if (reviews) return reviewGroups(b)
  const tasks = (b.tasks ?? []).map(t => ({
    ...t,
    parts: t.parts.map(p => (p.id === 311 ? { ...p, after: [310] } : p)),
  }))
  return foremanGroups(shipTasks({ ...b, tasks }), !b.leaders || intakeOn(b, FOREMAN))
}

const groupsOf = (fixture: Fixture, reviews?: boolean) => boardGroups(kitLeaderBoard(fixture), reviews)

function StewardBoard({ prefix }: { prefix: string }) {
  return <ExpandedStepper prefix={prefix} groups={useStewardGroups()} />
}

// Each leader's Board with the user's run on its first items: at 430px with the intake on and off, and wide with it off.
function RunBoards({ fixture }: { fixture: Fixture }) {
  const views: [string, boolean, boolean][] = [
    ['intake on, 430px', true, true],
    ['intake off, 430px', false, true],
    ['intake off, wide', false, false],
  ]
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {views.map(([name, intake, panel]) => {
        const b = withRuns(kitLeaderBoard(fixture), intake)
        const prefix = 'kit-run-' + name.replace(/\W+/g, '-')
        return (
          <State key={name} name={`${name}: issues, tasks, reviews, items in auto, started, stopped`}>
            <OnBoard b={b}>
              <PanelContext.Provider value={panel}>
                <div className={clsx('card @container overflow-hidden', panel && 'max-w-[430px]')}>
                  <StewardBoard prefix={prefix + '-issues'} />
                  <ExpandedStepper prefix={prefix + '-tasks'} groups={boardGroups(b)} />
                  <ExpandedStepper prefix={prefix + '-reviews'} groups={boardGroups(b, true)} />
                </div>
              </PanelContext.Provider>
            </OnBoard>
          </State>
        )
      })}
    </div>
  )
}

// The board with a held task, 100 not started tasks and 100 new reviews, every title long.
function crowded(b: Board): Board {
  const ref = (n: number) => ['DEMO', 'LESSON', 'POSTER-CLIENT'][n % 3] + '-' + (200 + n)
  const queued: TaskCard[] = Array.from({ length: 100 }, (_, n) => ({
    key: ref(n),
    summary: `${LONG_TEXT} (case ${n})`,
    stage: '',
    parts: [],
  }))
  const [base] = kitTasks('default')
  const held: TaskCard = { ...base, key: 'DEMO-190', summary: LONG_TEXT, hold: 'waits for the lesson release' }
  const [pending] = kitReviews('default').filter(c => c.column === ColNew)
  const fresh = Array.from({ length: 100 }, (_, n) => ({
    ...pending,
    id: 600 + n,
    title: `${LONG_TEXT} (case ${n})`,
    repo: ['acme/core', 'acme/lesson', 'acme/pictures-lesson-reconciliation'][n % 3],
    extra: { author: ['anna', 'bob', 'carol'][n % 3], draft: n % 4 === 0 },
  }))
  return {
    ...b,
    tasks: [...(b.tasks ?? []), held, ...queued],
    leaders: b.leaders?.map(l => (l.role === 'inspector' ? { ...l, cards: [...l.cards, ...fresh] } : l)),
  }
}

// Tasks and reviews on the crowded board: a held task, 100 not started and 100 new, folded to 5 with the head's search.
function CrowdBoards({ fixture }: { fixture: Fixture }) {
  const b = crowded(kitLeaderBoard(fixture))
  const views: [string, boolean][] = [
    ['430px', true],
    ['wide', false],
  ]
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {views.map(([name, panel]) => (
        <State key={name} name={`${name}: a held task, 100 not started tasks and 100 new reviews with long titles`}>
          <OnBoard b={b}>
            <PanelContext.Provider value={panel}>
              <div className={clsx('card @container overflow-hidden', panel && 'max-w-[430px]')}>
                <ExpandedStepper prefix={'kit-crowd-tasks-' + name} groups={boardGroups(b)} />
                <ExpandedStepper prefix={'kit-crowd-reviews-' + name} groups={boardGroups(b, true)} />
              </div>
            </PanelContext.Provider>
          </OnBoard>
        </State>
      ))}
    </div>
  )
}

// The run toggle in its states: running, held and in auto, shut; open on a running and a held item, at the right edge too.
function RunToggles() {
  const cell = (name: string, node: ReactNode) => (
    <State key={name} name={name}>
      <div className="flex h-12 items-start">{node}</div>
    </State>
  )
  return (
    <div className="flex flex-wrap items-start gap-x-6 gap-y-2">
      {cell('running', <RunToggle target="1" run="start" held={false} />)}
      {cell('held', <RunToggle target="1" run="stop" held />)}
      {cell('auto', <RunToggle target="1" held={false} />)}
      {cell('open: running', <RunToggle target="1" run="start" held={false} shown />)}
      {cell('open: held', <RunToggle target="1" run="stop" held shown />)}
      {cell('open at the right edge', <RunToggle target="1" run="start" held={false} shown align="right" />)}
    </div>
  )
}

export const Frame = ({ children }: { children: ReactNode }) => (
  <div className="card max-w-[640px] overflow-hidden px-3 py-2">{children}</div>
)

// One state of a block, named under it.
export function State({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      {children}
      <Caption>{name}</Caption>
    </div>
  )
}

export const OnBoard = ({ b, children }: { b: Board; children: ReactNode }) => (
  <BoardFixture.Provider value={b}>{children}</BoardFixture.Provider>
)

const Spots2 = ({ children }: { children: ReactNode }) => (
  <div className="grid max-w-md grid-cols-2 gap-1.5">{children}</div>
)

const WORDS: Word[] = [
  { state: 'working', tone: 'work' },
  { state: 'asks you', tone: 'you' },
  { state: 'idle', tone: 'idle' },
  { state: 'finishing', tone: 'work' },
  { state: 'stopping', tone: 'work' },
  { state: 'resting', tone: 'idle' },
]

// The idle leader with a deck, away with the tip first and off with the fact first: the lines its scenes say.
const DECK_SCENES: [string, Pick<ComponentProps<typeof LeaderHero>, 'deck' | 'away' | 'off'>][] = [
  ['idle, a deck', { deck: KIT_DECK }],
  ['away, a deck', { deck: KIT_DECK_TIP, away: true }],
  ['off, a deck', { deck: KIT_DECK, off: 'not-ready' }],
]

const NEXT: Record<string, { kind: string; name: string; does: string }> = {
  job: { kind: 'job', name: 'stuck', does: 'Looks for issues that stand still' },
  deep: { kind: 'deep', name: 'deep pass', does: 'Reads its whole zone and files what it finds' },
}

const NEXT_VIEWS: [string, NextView][] = [
  ['30 s before: the timer on top', { run: NEXT.job, state: 'counting', left: 30 }],
  ['a few seconds before', { run: NEXT.deep, state: 'counting', left: 4 }],
  ['planned time passed, the run not on the board yet', { run: NEXT.job, state: 'starting', left: 0 }],
  ['running: the elapsed time', { run: NEXT.deep, state: 'running', left: 73 }],
  ['ended under 5 s after its start: held, then gone', { run: NEXT.job, state: 'done', left: 0 }],
]

const WIDE = { kind: 'bridge' } as const
const FOLDED = { slot: () => {}, report: () => {}, folded: true }

const ROW_CREW: SessionRow[] = Array.from({ length: 5 }, (_, n) => ({
  name: `item:${310 + n}:coder:1`,
  kind: 'step',
  item: 'part',
  task: 'DEMO-101',
  state: 'running',
  busy: true,
}))

function rowSpots(fixture: Fixture) {
  const flights = kitFlights('default')
  const talk = kitTalk('default')
  const { failed } = kitMrs('failing')
  const { running } = kitMrs('default')
  return [
    spotOf('talk', <TalkSpot rows={talk} />, { chip: talkChip(talk) }),
    spotOf('ci', <CISpot failed={failed} running={running} />, { chip: ciChip({ failed, running }) }),
    fixture !== 'empty' &&
      spotOf('acts', <CommandsSpot flights={flights} />, { busy: true, chip: { text: String(flights.length) } }),
  ]
}

function FoldedHero({ act, lanes, crew }: { act: SceneAct; lanes: StageLane[]; crew?: ReactNode }) {
  return (
    <div className="card overflow-x-auto">
      <div className="min-w-[80rem]">
        <PanelContext.Provider value={false}>
          <LayoutContext.Provider value={WIDE}>
            <HeroBand.Provider value={FOLDED}>
              <LeaderHero
                role={FOREMAN}
                act={act}
                word={WORDS[0]}
                mood={leaderMood(WORDS[0])}
                lanes={<StageLanes mini lanes={lanes} stages={TASK} />}
                crew={crew}
                demo
              />
            </HeroBand.Provider>
          </LayoutContext.Provider>
        </PanelContext.Provider>
      </div>
    </div>
  )
}

function Heroes({ fixture }: { fixture: Fixture }) {
  const b = kitLeaderBoard(fixture)
  const paused = { ...b, leaders: (b.leaders ?? []).map(l => ({ ...l, intake: false })) }
  return (
    <div className="flex max-w-[430px] flex-col gap-3">
      {WORDS.map((w, n) => {
        const role = LEADERS[n % LEADERS.length]
        const act = quietAct(w)
        const state = (
          <State key={w.state} name={`${roleName(role)} · ${w.state}`}>
            <div className="card overflow-hidden">
              <LeaderHero
                role={role}
                act={fixture === 'long' ? { ...act, line: LONG_TEXT } : act}
                word={w}
                mood={leaderMood(w)}
                demo
                asks={
                  w.tone === 'you' && (
                    <AskRow role={role} refText="DEMO-105" text="Design · Split the gate" to={['#']} verb="Approve" />
                  )
                }
              />
            </div>
          </State>
        )
        return w.state === 'resting' ? (
          <OnBoard key={w.state} b={paused}>
            {state}
          </OnBoard>
        ) : (
          state
        )
      })}
      {DECK_SCENES.map(([name, scene]) => (
        <State key={name} name={`${roleName(STEWARD)} · ${name}`}>
          <div className="card overflow-hidden">
            <LeaderHero
              role={STEWARD}
              act={quietAct(WORDS[2])}
              word={WORDS[2]}
              mood={leaderMood(WORDS[2])}
              demo
              {...scene}
            />
          </div>
        </State>
      ))}
      <State name="folded in Bridge">
        <FoldedHero act={quietAct(WORDS[0])} lanes={lanesOf(fixture)} />
      </State>
      <OnBoard b={{ ...b, sessions: ROW_CREW }}>
        <State name="folded in Bridge: stages, spots with a failure, crew">
          <FoldedHero
            act={{ kind: 'node', id: 'stage', node: <GridSpots spots={rowSpots(fixture)} /> }}
            lanes={lanesOf(fixture)}
            crew={<Crew scope={{ kind: 'tasks' }} />}
          />
        </State>
      </OnBoard>
      <div className="flex gap-3">
        <State name="intake on">
          <IntakeToggle role={STEWARD} />
        </State>
        <OnBoard b={paused}>
          <State name="intake paused">
            <IntakeToggle role={STEWARD} />
          </State>
        </OnBoard>
      </div>
    </div>
  )
}

function RunSpot({ role }: { role: string }) {
  const spot = leaderRunSpot(useLoadedBoard(), role)
  return spot ? <GridSpots spots={[spot]} /> : <Caption>no run, nothing queued: no spot</Caption>
}

function RunSpots({ fixture }: { fixture: Fixture }) {
  const b = kitLeaderBoard(fixture)
  const { runs } = kitBanter('waiting')
  const board = (over: Partial<LeaderCard>, own: AreaCard['runs'] = []): Board => ({
    ...b,
    leaders: (b.leaders ?? []).map(l => ({ ...l, ...over })),
    areas: b.areas.map(a => ({ ...a, runs: own })),
  })
  const boards: [string, Board][] = [
    ['on a run', board({ running: true, queued: fixture === 'long' ? 12 : 0 })],
    ['reading a message', board({ queued: 2 }, runs)],
    ['queued only', board({ running: false, queued: 3 })],
  ]
  return (
    <Spots2>
      {(fixture === 'empty' ? [['idle', board({})] as const] : boards).map(([name, x]) => (
        <OnBoard key={name} b={x}>
          <State name={name}>
            <RunSpot role={STEWARD} />
          </State>
        </OnBoard>
      ))}
    </Spots2>
  )
}

const now = () => Math.floor(Date.now() / 1000)

const ACTS: UserAct[] = [
  { kind: 'answer', target: 'issue:405', at: now() },
  { kind: 'comment', target: 'task:DEMO-101', at: now() },
  { kind: 'merge', target: 'task:DEMO-101', at: now() },
  { kind: 'review-verdict', target: 'review:520', at: now() },
]

function InboxSpots({ fixture }: { fixture: Fixture }) {
  const issues = kitIssues(fixture === 'empty' ? 'default' : fixture).map(i => ({ ...i, state: 'new' as const }))
  const many = [...issues, ...issues.map(i => ({ ...i, id: i.id + 100 }))]
  return (
    <Spots2>
      <State name="new issues">
        <StewardStage fresh={issues.slice(0, 2)} stopping={false} />
      </State>
      <State name="more than four: +N">
        <StewardStage fresh={many} stopping={false} />
      </State>
      <State name="patrol stopping">
        <StewardStage fresh={[]} stopping />
      </State>
      <State name="nothing new: the say">
        <StewardStage fresh={[]} stopping={false} say={{ text: 'All clear', tone: 'done' }} />
      </State>
    </Spots2>
  )
}

function TalkSpots({ fixture }: { fixture: Fixture }) {
  const rows = kitTalk(fixture)
  if (!rows.length) return <Caption>no call: no spot</Caption>
  return (
    <Spots2>
      <State name="the newest row">
        <TalkSpot rows={rows} head="Stewnick" />
      </State>
      <State name="a face and a session">
        <TalkSpot
          rows={rows.slice(1)}
          who={r => ({ head: r.session ?? '', face: coder(22) })}
          end={<Critter kind="patrol" name="patrol" mood="busy" size={22} />}
        />
      </State>
      <SpotCell.Provider value={{ rows: 3, cols: 4 }}>
        <State name="tall: older lines">
          <TalkSpot rows={rows} label="Patrol" wide />
        </State>
      </SpotCell.Provider>
    </Spots2>
  )
}

const LONG_RESETTER = 'a-reset-by-an-agent-with-a-very-long-name-that-has-to-wrap'

function Conversations({ fixture }: { fixture: Fixture }) {
  const { b, c, long, read } = useMemo(() => {
    const board = kitLeaderBoard(fixture)
    const banter = kitBanter(fixture)
    const card = {
      ...leaderCard(board, STEWARD),
      ...banter,
      window: 20,
      talk: banter.messages.length + banter.runs.length,
    }
    const page = seedOf(card) ?? { entries: [], total: 0, window: 20 }
    return {
      b: board,
      c: card,
      long: { ...card, resets: card.resets.map(r => ({ ...r, by: LONG_RESETTER })) },
      read: () => Promise.resolve(page),
    }
  }, [fixture])
  return (
    <div className="flex max-w-[640px] flex-col gap-3">
      <State name="Conversation, the newest window and the reset divider">
        <Conversation c={c} id="kit-banter" read={read} />
      </State>
      <State name="Conversation, a reset by a long name">
        <Conversation c={long} id="kit-banter-long" read={read} />
      </State>
      <State name="LeaderConversation">
        <BoardFixture.Provider value={{ ...b, areas: [c] }}>
          <LeaderConversation role={STEWARD} read={read} />
        </BoardFixture.Provider>
      </State>
    </div>
  )
}

function Page({ fixture }: { fixture: Fixture }) {
  const groups = groupsOf(fixture)
  const w = WORDS[fixture === 'waiting' ? 1 : 0]
  return (
    <div className="flex max-w-[640px] flex-col gap-3">
      <State name="LeaderPage">
        <LeaderPage
          role={INSPECTOR}
          board={{ prefix: 'kit-lp', groups }}
          hero={<LeaderHero role={INSPECTOR} act={quietAct(w)} word={w} mood={leaderMood(w)} demo />}
        />
      </State>
      <State name="LeaderBoardPage">
        <LeaderBoardPage prefix="kit-lbp" groups={groups} />
      </State>
    </div>
  )
}

// The leader pages' shared elements on the fixture board, shaped by the fixture.
export function leaderDemo(name: string, fixture: Fixture): ReactNode {
  const node = sharedDemo(name, fixture)
  return node && <OnBoard b={kitLeaderBoard(fixture)}>{node}</OnBoard>
}

function sharedDemo(name: string, fixture: Fixture): ReactNode {
  const long = fixture === 'long'
  switch (name) {
    case 'LeaderHero':
      return <Heroes fixture={fixture} />
    case 'Next spot':
      return (
        <div className="flex max-w-[430px] flex-wrap gap-3">
          {NEXT_VIEWS.map(([name, view]) => (
            <State key={name} name={name}>
              <Spots2>
                <GridSpots spots={[nextSpotOf([view])]} />
              </Spots2>
            </State>
          ))}
          {NEXT_VIEWS.map(([name, view]) => (
            <State key={name + ' 2'} name={name + ', 2 columns'}>
              <FullSpot spot={nextSpotOf([view])} />
            </State>
          ))}
        </div>
      )
    case 'StageLanes':
      return (
        <Frame>
          {fixture === 'empty' ? (
            <Caption>no item in work: no lanes</Caption>
          ) : (
            <State name="hero lanes: StageTrack mini, the first four">
              <StageLanes mini lanes={lanesOf(fixture)} stages={TASK} />
            </State>
          )}
          <State name="a draft review in a hero lane">
            <StageLanes mini lanes={[DRAFT]} stages={REVIEW} />
          </State>
          {fixture !== 'empty' && (
            <State name="part lanes on the task page: the stage grid">
              <StageLanes lanes={lanesOf(fixture)} stages={TASK} />
            </State>
          )}
        </Frame>
      )
    case 'RouteStepper · PartLanes':
      return (
        <Frame>
          <StageTrack
            t={{
              steps: PART,
              at: 1,
              tone: 'you',
              asks: true,
              skipped: n => ROUTE[n] === 'skipped',
              failed: n => n === 2,
            }}
            head={stepDoers}
          />
          <StageTrack t={{ steps: PART, at: 1, tone: 'you', label: 'resume' }} />
          <StageTrack t={{ steps: PART, at: 2, label: 'checks' }} head={stepDoers} />
          <StageLanes
            lanes={[
              {
                key: 'p',
                refText: long ? 'pictures-lesson-reconciliation-worker' : 'pictures',
                to: '#',
                at: 1,
                tone: 'work',
                asks: true,
                doers: stepDoers,
                failed: (_, n) => n === 2,
                status: (_, n) => ROUTE[n],
              },
            ]}
            stages={PART.slice(0, 6)}
          />
          <State name="a done step’s card">
            <StepCard
              name="code"
              word="done · round 2"
              tone="text-done"
              run={{ role: 'coder', model: 'opus', tokens: 120_000, minutes: 14, started: 0 }}
              said="Retry the poster upload"
            />
          </State>
          <State name="a current step’s card">
            <StepCard name="ci" word="waiting" status="waits for the pipeline" />
          </State>
          <State name="a skipped step’s card">
            <StepCard name="make" word="skipped" status="no make step for this part" />
          </State>
        </Frame>
      )
    case 'Leader Board': {
      const groups = groupsOf(fixture)
      return (
        <div className="flex min-w-0 flex-col gap-3">
          <State name="MiniBoard, empty">
            <div className="card flex max-w-[430px] justify-end p-3 pl-40">
              <MiniBoard role={FOREMAN} rows={[{ id: 'work', label: 'In work', n: 0 }]} />
            </div>
          </State>
          <State name="MiniBoard, one lane">
            <div className="card flex max-w-[430px] justify-end p-3 pl-40">
              <MiniBoard role={FOREMAN} rows={[{ id: 'work', label: 'In work', n: 1, tone: 'work' }]} />
            </div>
          </State>
          <State name="MiniBoard, four groups; hover for the statistics">
            <div className="card flex max-w-[430px] justify-end p-3 pl-64">
              <MiniBoard
                role={FOREMAN}
                rows={[
                  { id: 'yours', label: 'Your move', n: 1, tone: 'you' },
                  { id: 'work', label: 'In work', n: 6, tone: 'work' },
                  { id: 'queued', label: 'Queued', n: 3 },
                  { id: 'closed', label: 'Closed', n: 12, tone: 'done' },
                ]}
              />
            </div>
          </State>
          <State name="ExpandedStepper, tasks">
            <div className="card max-w-[430px] overflow-hidden">
              <ExpandedStepper prefix="kit-board" groups={groups} />
            </div>
          </State>
          <State name="ExpandedStepper, reviews">
            <div className="card max-w-[430px] overflow-hidden">
              <ExpandedStepper prefix="kit-board-reviews" groups={groupsOf(fixture, true)} />
            </div>
          </State>
          <RunBoards fixture={fixture} />
          <State name="RunToggle">
            <RunToggles />
          </State>
          <CrowdBoards fixture={fixture} />
          <State name="StepperCard, the wide overview">
            <StepperCard prefix="kit-board-card" groups={groups} open={['#']} />
          </State>
          <State name="StepperPage">
            <StepperPage prefix="kit-board-page" groups={groups} />
          </State>
        </div>
      )
    }
    case 'AskRow': {
      const text = (s: string) => (long ? s + ' · ' + LONG_TEXT : s)
      return (
        <div className="flex max-w-[640px] flex-col gap-1">
          <AskRow
            role={FOREMAN}
            refText="DEMO-105"
            text={text('Design · Split the gate into two parts')}
            to={['#']}
            verb="Approve"
          />
          <AskRow
            role={INSPECTOR}
            refText="!41"
            text={text('core · 3 findings to pick and post')}
            to={['#']}
            verb="Pick"
          />
          <AskRow
            role={STEWARD}
            refText="#8"
            text={text(`${roleName(STEWARD)} asks you · plan: the scope names two repos, which one first`)}
            to={['#']}
            verb="Answer"
            lead={<StuckMark />}
            step="review"
          />
          <AskRow
            role={STEWARD}
            refText="#9"
            text={text('waits for the reviewer')}
            to={['#']}
            tone="idle"
            mood="waits"
          />
        </div>
      )
    }
    case 'Run spot':
      return <RunSpots fixture={fixture} />
    case 'You spot':
      return (
        <Spots2>
          {(fixture === 'empty' ? [] : ACTS).map(a => (
            <State key={a.kind} name={a.kind + ' on ' + a.target}>
              <YouSpot act={a} />
            </State>
          ))}
          {fixture === 'empty' && <Caption>no act in the last minute: no spot</Caption>}
        </Spots2>
      )
    case 'Inbox spot':
      return <InboxSpots fixture={fixture} />
    case 'Talk spot':
      return <TalkSpots fixture={fixture} />
    case 'CISpot': {
      const { failed, running } = kitMrs(fixture)
      return (
        <Spots2>
          <State name={failed.length ? 'failed: chips, 4 at most' : 'running'}>
            <CISpot failed={failed} running={running} />
          </State>
          <State name="wide">
            <CISpot failed={failed} running={running} wide />
          </State>
        </Spots2>
      )
    }
    case 'DeploySpot': {
      const ro = kitRollouts(fixture)
      const rel = fixture === 'empty' ? [] : [kitRows(fixture).release]
      return (
        <Spots2>
          <State name="rollouts and releases">
            <DeploySpot rel={rel} ro={ro} />
          </State>
          <State name="one choosing its checks">
            <DeploySpot rel={[]} ro={ro.filter(r => r.status === 'choosing')} />
          </State>
        </Spots2>
      )
    }
    case 'CommandsSpot':
      return (
        <Spots2>
          <State name="in flight">
            <CommandsSpot flights={kitFlights(fixture)} />
          </State>
          <State name="one">
            <CommandsSpot flights={kitFlights(fixture).slice(0, 1)} />
          </State>
        </Spots2>
      )
    case 'Conversation':
      return <Conversations fixture={fixture} />
    case 'LeaderPage':
      return <Page fixture={fixture} />
    default:
      return null
  }
}
