import { Suspense, useMemo, useState, type ReactNode } from 'react'

import { PanelContext } from '../../lib/route'
import { byModel } from '../../scene/critter'
import {
  Board,
  useStewardGroups,
  IssuePeek,
  StepPeek,
  CrewRun,
  StewardHero,
  IssueActions,
  WaitLine,
  IssueCard,
  IssueBus,
  ControlsTable,
  IssueDiff,
  IssueLine,
  issueTrack,
  LazyIssueDesk,
} from '../../features/issues'
import { Skeleton } from '../../ui/skeleton'
import { ExpandedStepper } from '../leader/board'
import { StageTrack } from '../leader/compact'
import { IssueForm } from '../steward/issue-form'
import { DoerRow, Lanes, type Placed } from '../steward/lanes'
import { AskLines, Stepper } from '../steward/shared'
import { type Fixture } from '../../features/page'
import {
  cardBanter,
  DEMO_ISSUE_ASK_LAND,
  KIT_STAGES,
  kitAskIssue,
  kitIssues,
  kitLeaderBoard,
  kitPreparingIssue,
} from './fixtures'
import { Caption } from './item'
import { Frame, OnBoard, State } from './leaders'

import type { ControlRow } from '../../api/web'
import type { Board as BoardType, IssueRow } from '../../lib/types'

const KIT_CONTROLS: ControlRow[] = [
  {
    name: 'run',
    does: 'Start, Stop or Auto in any open state',
    line: 'Start, Stop or Auto in any open state (page item-start, item-stop, item-auto)',
    page: ['item-start'],
    who: ['user'],
  },
  {
    name: 'retry',
    does: 'reruns a step',
    line: 'reruns a step (page issue-retry; patrol issue retry; steward retry)',
    page: ['issue-retry'],
    who: ['user', 'steward', 'patrol'],
  },
  {
    name: 'comment',
    does: 'adds to the issue conversation',
    line: 'adds to the issue conversation (patrol issue comment; steward comment)',
    page: [],
    who: ['user', 'steward', 'author'],
  },
  {
    name: 'dep',
    does: 'makes the issue wait for an open issue',
    line: 'makes the issue wait for an open issue (steward dep)',
    page: [],
    who: ['steward'],
  },
]

const noop = () => {}

const DESIGN_STAGES = ['plan', 'code', 'checks', 'review', 'design', 'land']

// The issue card on its fixture's own banter.
function KitIssueCard({ issue }: { issue: IssueRow }) {
  const read = useMemo(() => cardBanter(issue.flow), [issue.flow])
  return <IssueCard issue={issue} id={String(issue.id)} read={read} />
}

// One issue per ask the comment form answers, each its own id so each keeps its own draft.
const sketching = (i: IssueRow): IssueRow => ({ ...i, flow: i.flow && { ...i.flow, sketch: 'open' } })

const ASKS: [string, IssueRow][] = [
  ['triage ask · Answer', kitAskIssue(414, 'triage')],
  ['groom ask · Go', kitAskIssue(415, 'groom')],
  ['mockup ask · Approve', kitAskIssue(416, 'mockup')],
  ['mockup-only ask · Approve and close', kitAskIssue(417, 'mockup-only')],
  ['mockup ask · designer’s chat open: the answers inert', sketching(kitAskIssue(425, 'mockup'))],
  ['cap ask · Continue, Skip to Land and Send', kitAskIssue(418, 'cap')],
  ['wontfix ask · Close and Plan', kitAskIssue(419, 'wontfix')],
  ['land ask · Land', kitAskIssue(420, 'land')],
  ['land ask · reload off', kitAskIssue(421, 'land', 'off')],
  ['land ask · reload on', kitAskIssue(422, 'land', 'on')],
  ['land ask · reload required', kitAskIssue(426, 'land', 'required')],
]

const placed = (key: string, kind: string, stage: string): Placed => ({
  key,
  kind,
  name: byModel(kind) ? 'sonnet' : kind,
  tip: '#405 · ' + kind,
  label: '#405 · ' + kind,
  stage,
})

const CREW: Placed[] = [
  placed('a', 'coder', 'code'),
  placed('b', 'reviewer', 'review'),
  placed('c', 'editor', 'review'),
  placed('d', 'sage', 'review'),
]

// A working issue with no step running, waiting as the runner's stored decision says.
function decidedIssue(working: IssueRow): IssueRow {
  const wait = 'waits for #123 to land'
  const at = Math.floor(Date.now() / 1000) - 30 * 60
  const flow = working.flow && {
    ...working.flow,
    id: 426,
    steps: (working.flow.steps ?? []).map(s => ({ ...s, ended: s.ended || s.started + 60 })),
    trail: (working.flow.trail ?? []).map(s => ({ ...s, ended: s.ended || s.started + 60 })),
    wait,
    decided: { step: 'plan', reason: wait, at },
  }
  return { ...working, id: 426, flow }
}

function DecidedStates({ issue }: { issue: IssueRow }) {
  return (
    <>
      <State name="stored decision: the hero in the panel">
        <PanelContext.Provider value>
          <KitIssueCard issue={issue} />
        </PanelContext.Provider>
      </State>
      <State name="stored decision: the wait line under the head, wide">
        <PanelContext.Provider value={false}>
          <KitIssueCard issue={issue} />
        </PanelContext.Provider>
      </State>
    </>
  )
}

const openOf = (fixture: Fixture) => kitIssues(fixture).filter(i => i.state !== 'done')

// Each issue's doers over its stage.
const crewAt = (issues: IssueRow[]) =>
  new Map(issues.map((i, n) => [String(i.id), n % 2 ? [] : [{ ...CREW[0], key: 'k' + i.id, stage: i.stage }]]))

const none = (what: string) => <Caption>{what}</Caption>

const LONG_TITLE = 'Gate env -S arguments across the whole hook chain and report every split the gate cannot read back'
const KINDS = ['friction', 'bug', 'knowledge', 'security'] as const
const AUTHORS = ['steward', 'reviewer', 'user', 'designer']

// The fixture's board with a stuck issue in work, 100 queued and 450 closed issues, every title long.
function crowded(b: BoardType): BoardType {
  const now = Math.floor(Date.now() / 1000)
  const crowd = (n: number, id: number, state: IssueRow['state']): IssueRow => ({
    id,
    category: KINDS[n % KINDS.length],
    text: `${LONG_TITLE} (case ${id})`,
    source: AUTHORS[n % AUTHORS.length],
    size: 'S',
    age: '1h',
    at: now - n * 60,
    state,
    ...(state === 'done' && { closed_at: now - n * 60 }),
  })
  const work = b.steward.issues.find(i => i.state === 'working')
  const stuck: IssueRow[] = work
    ? [{ ...work, id: 450, text: LONG_TITLE, flow: work.flow && { ...work.flow, id: 450, held: 'checks failed' } }]
    : []
  const more = [
    ...stuck,
    ...Array.from({ length: 100 }, (_, n) => crowd(n, 1000 + n, 'new')),
    ...Array.from({ length: 450 }, (_, n) => crowd(n, 2000 + n, 'done')),
  ]
  return { ...b, steward: { ...b.steward, issues: [...b.steward.issues, ...more] } }
}

function QueueGroups({ prefix }: { prefix: string }) {
  const groups = useStewardGroups().filter(g => g.id === 'queued' || g.id === 'closed')
  return <ExpandedStepper prefix={prefix} groups={groups} />
}

// The line under Queued and Closed: the intake off, nothing queued, the steward's own lines, the closed totals.
function Tickers({ fixture }: { fixture: Fixture }) {
  const b = kitLeaderBoard(fixture)
  const states: [string, BoardType][] = [
    ['intake off', { ...b, leaders: b.leaders?.map(l => (l.role === 'steward' ? { ...l, intake: false } : l)) }],
    [
      'all done: nothing queued',
      { ...b, steward: { ...b.steward, issues: b.steward.issues.filter(i => i.state !== 'new') } },
    ],
    [
      "the steward's own lines: they roll every 30 seconds",
      {
        ...b,
        steward: {
          ...b.steward,
          says: { queued: ['Two issues wait for #405 to land'], closed: ['Nothing closed since the morning'] },
        },
      },
    ],
  ]
  return (
    <>
      {states.map(([name, x]) => (
        <State key={name} name={name}>
          <OnBoard b={x}>
            <div className="card max-w-[430px] overflow-hidden">
              <QueueGroups prefix={'kit-ticker-' + name.replace(/\W+/g, '-')} />
            </div>
          </OnBoard>
        </State>
      ))}
    </>
  )
}

const CARD = 'w-80 max-w-full rounded-xl border border-line bg-panel p-3 text-12 shadow-2xl shadow-black/30'

// The hover cards, drawn in place: the card of an `#id` and of a stage's mark.
function Peeks() {
  const [working, held] = kitIssues('failing')
  const rows: [string, ReactNode][] = [
    ['on #id: a working issue', <IssuePeek key="a" i={working} />],
    ['on #id: a stuck issue', <IssuePeek key="b" i={held} />],
    ['on a stage: its last run', <StepPeek key="c" i={working} st="checks" n={2} at={1} skipped={false} />],
    ['on a stage: not started', <StepPeek key="d" i={working} st="land" n={4} at={1} skipped={false} />],
    ['on a stage: skipped', <StepPeek key="e" i={working} st="review" n={3} at={1} skipped />],
    [
      'on a stage: preparing the preview',
      <StepPeek key="f" i={kitPreparingIssue()} st="design" n={4} at={4} skipped={false} />,
    ],
  ]
  return (
    <OnBoard b={kitLeaderBoard('failing')}>
      <div className="flex flex-wrap items-start gap-4">
        {rows.map(([name, card]) => (
          <State key={name} name={name}>
            <div className={CARD}>{card}</div>
          </State>
        ))}
      </div>
    </OnBoard>
  )
}

function Hero({ fixture }: { fixture: Fixture }) {
  return (
    <OnBoard b={kitLeaderBoard(fixture)}>
      <div className="flex max-w-[430px] flex-col gap-3">
        <div className="card overflow-hidden">
          <StewardHero />
        </div>
        <div className="flex flex-wrap gap-4">
          <State name="CrewRun: 3, then +N">
            <CrewRun list={CREW} />
          </State>
          <State name="DoerRow over one stage">
            <DoerRow doers={CREW.slice(1)} size={26} cap={2} />
          </State>
        </div>
      </div>
    </OnBoard>
  )
}

function Steppers() {
  const [working, held, waiting] = kitIssues('failing')
  const asking = kitIssues('waiting')[1]
  const rows: [string, IssueRow, string][] = [
    ['at code, checks failed before', working, 'code'],
    ['stuck at checks', held, 'checks'],
    ['waits on another issue', waiting, 'plan'],
    ['asks you at plan', asking, 'plan'],
  ]
  return (
    <Frame>
      <div className="flex flex-col gap-2">
        {rows.map(([name, i, stage]) => (
          <State key={name} name={name}>
            <Stepper stage={stage} i={i} list={KIT_STAGES} />
          </State>
        ))}
        <State name="preparing the preview before design">
          <StageTrack t={issueTrack(kitPreparingIssue(), DESIGN_STAGES, [])} />
        </State>
        <State name="compact, inline">
          <Stepper stage="review" i={working} list={KIT_STAGES} inline compact />
        </State>
        <State name="skipped review">
          <Stepper
            stage="code"
            i={{
              ...working,
              flow: working.flow && { ...working.flow, shape: { ...working.flow.shape, review: 'none' } },
            }}
            list={KIT_STAGES}
          />
        </State>
      </div>
    </Frame>
  )
}

// An issue with an after:land check: a muted line while it works, the agent's ask with what it tried once it cannot run it.
function AfterLand({ b, issue }: { b: BoardType; issue: IssueRow }) {
  const checked: IssueRow = {
    ...issue,
    flow: issue.flow && {
      ...issue.flow,
      actions: [
        {
          id: DEMO_ISSUE_ASK_LAND.id,
          at: DEMO_ISSUE_ASK_LAND.at,
          text: DEMO_ISSUE_ASK_LAND.text,
          command: DEMO_ISSUE_ASK_LAND.command,
          dir: DEMO_ISSUE_ASK_LAND.dir,
          bind: DEMO_ISSUE_ASK_LAND.bind,
          state: 'open',
          agent: DEMO_ISSUE_ASK_LAND.agent,
          delay: '24h',
        },
      ],
    },
  }
  const id = issue.id + 1
  const landed: IssueRow = { ...issue, id, state: 'landed', flow: issue.flow && { ...issue.flow, id, state: 'landed' } }
  const on = (i: IssueRow, ask: boolean): BoardType => ({
    ...b,
    moves: [
      ...(b.moves ?? []),
      ...(ask
        ? [
            {
              id: DEMO_ISSUE_ASK_LAND.id,
              at: DEMO_ISSUE_ASK_LAND.at,
              kind: 'action',
              sender: DEMO_ISSUE_ASK_LAND.agent,
              text: DEMO_ISSUE_ASK_LAND.text,
              command: DEMO_ISSUE_ASK_LAND.command,
              dir: DEMO_ISSUE_ASK_LAND.dir,
              tried: 'make migrate in /repos/lesson: the stage gate refused it.',
              bind: DEMO_ISSUE_ASK_LAND.bind,
              item: i.id,
              item_kind: 'issue',
              item_state: i.state,
            },
          ]
        : []),
    ],
    steward: { ...b.steward, issues: b.steward.issues.map(x => (x.id === i.id ? i : x)) },
  })
  return (
    <>
      <State name={`#${issue.id} working · after land check waits for its agent`}>
        <OnBoard b={on(checked, false)}>
          <KitIssueCard issue={checked} />
        </OnBoard>
      </State>
      <State name={`#${landed.id} landed · the agent could not check, asks you`}>
        <OnBoard b={on(landed, true)}>
          <KitIssueCard issue={landed} />
        </OnBoard>
      </State>
    </>
  )
}

const HELD = sketching(kitAskIssue(431, 'mockup'))

// A queued issue whose Start an open breakage bars.
const barred = (i: IssueRow): IssueRow => ({
  ...i,
  id: 432,
  state: 'new',
  ask: undefined,
  flow: i.flow && { ...i.flow, id: 432, state: 'groomed', waiting: {}, held_for: [405] },
})

const KIT_PULLS: BoardType['patrol_pulls'] = [
  {
    number: 71,
    title: 'Fix the clock of the queue',
    url: 'https://git.example/pull/71',
    author: 'anna',
    state: 'open',
    check: 'success',
    take: true,
  },
]

const banterOf = (i: IssueRow) => cardBanter(i.flow)

function DeskOn({ name, b }: { name: string; b: BoardType }) {
  const [q, setQ] = useState('')
  return (
    <State name={name}>
      <OnBoard b={b}>
        <div className="@container flex h-[40rem] min-w-0 flex-col">
          <Suspense fallback={<Skeleton />}>
            <LazyIssueDesk q={q} setQ={setQ} keys={false} readOf={banterOf} />
          </Suspense>
        </div>
      </OnBoard>
    </State>
  )
}

function DeskDemo({ fixture }: { fixture: Fixture }) {
  const boards = useMemo(() => {
    const b = kitLeaderBoard(fixture)
    const only = (issues: IssueRow[], patrol_pulls?: BoardType['patrol_pulls']): BoardType => ({
      ...b,
      patrol_pulls,
      steward: { ...b.steward, issues },
    })
    const ask = fixture === 'empty' ? [] : [kitAskIssue(430, 'land', 'on')]
    return {
      full: only([...ask, ...b.steward.issues], fixture === 'empty' ? [] : KIT_PULLS),
      held: only([HELD]),
      off: only([barred(kitAskIssue(432, 'groom'))]),
      pull: only([], KIT_PULLS),
    }
  }, [fixture])
  return (
    <PanelContext.Provider value={false}>
      <div className="flex min-w-0 flex-col gap-3">
        <DeskOn name="the views, a picked question with its answers and its feed" b={boards.full} />
        <DeskOn name="a question the designer’s chat holds: no Enter, the reason beside it" b={boards.held} />
        <DeskOn name="a queued issue whose Start is off" b={boards.off} />
        <DeskOn name="a pull request to take" b={boards.pull} />
      </div>
    </PanelContext.Provider>
  )
}

// The steward's blocks on the fixture board, shaped by the fixture.
export function issuesDemo(name: string, fixture: Fixture): ReactNode {
  const b = kitLeaderBoard(fixture)
  const issues = kitIssues(fixture)
  switch (name) {
    case 'Hero':
      return <Hero fixture={fixture} />
    case 'IssueDesk':
      return <DeskDemo fixture={fixture} />
    case 'Lanes': {
      const open = openOf(fixture)
      const more = [...open, ...open.map(i => ({ ...i, id: i.id + 100 })), ...open.map(i => ({ ...i, id: i.id + 200 }))]
      if (!open.length) return none('no issue in work: no lanes')
      return (
        <OnBoard b={b}>
          <Frame>
            <State name="hero lanes in work: StageTrack mini">
              <Lanes issues={open} list={KIT_STAGES} at={crewAt(open)} />
            </State>
            <State name="more than four: the first four, then the +N in work link to the Board">
              <Lanes issues={more} list={KIT_STAGES} at={crewAt(more)} />
            </State>
          </Frame>
        </OnBoard>
      )
    }
    case 'IssueCard': {
      const shown = [...openOf(fixture).slice(0, 2), ...issues.filter(i => i.state === 'done')]
      const working = issues.find(i => i.state === 'working')
      return (
        <OnBoard b={b}>
          <div className="flex max-w-[640px] flex-col gap-4">
            {shown.map(i => (
              <State key={i.id} name={`#${i.id} ${i.state}`}>
                <KitIssueCard issue={i} />
              </State>
            ))}
            {working && (
              <AfterLand b={b} issue={{ ...working, id: 423, flow: working.flow && { ...working.flow, id: 423 } }} />
            )}
            {working && <DecidedStates issue={decidedIssue(working)} />}
            {ASKS.map(([name, i]) => (
              <State key={name} name={name}>
                <KitIssueCard issue={i} />
              </State>
            ))}
            <State name="gone">
              <IssueCard id="999" />
            </State>
          </div>
        </OnBoard>
      )
    }
    case 'IssueLine':
      return (
        <OnBoard b={b}>
          <div className="card flex max-w-[640px] flex-col overflow-hidden">
            {issues.length ? issues.map(i => <IssueLine key={i.id} i={i} />) : none('no issue')}
          </div>
        </OnBoard>
      )
    case 'AskLines': {
      const rows = issues.filter(i => i.state === 'asking' || !!i.flow?.held)
      return (
        <OnBoard b={b}>
          <div className="flex max-w-[430px] flex-col gap-1">
            {rows.length ? (
              <AskLines rows={rows} laned={new Set([rows[0].id])} />
            ) : (
              none('nothing waits for you: no rows')
            )}
          </div>
        </OnBoard>
      )
    }
    case 'Stepper':
      return <Steppers />
    case 'IssueActions': {
      const open = openOf(fixture)
      return (
        <OnBoard b={b}>
          <div className="flex max-w-[640px] flex-col gap-2">
            {open.length
              ? open.map(i => (
                  <State key={i.id} name={`#${i.id} ${i.flow?.state ?? i.state}`}>
                    <div className="flex flex-wrap items-center gap-2">
                      <IssueActions i={i} />
                    </div>
                    <WaitLine i={i} />
                  </State>
                ))
              : none('no open issue: no actions')}
          </div>
        </OnBoard>
      )
    }
    case 'ControlsTable':
      return (
        <div className="flex max-w-[430px] flex-col gap-3">
          <State name="the table at 430px">
            <div className="card overflow-hidden">
              <ControlsTable rows={KIT_CONTROLS} />
            </div>
          </State>
          <State name="no controls">
            <div className="card overflow-hidden">
              <ControlsTable rows={[]} />
            </div>
          </State>
        </div>
      )
    case 'IssueDiff':
      return (
        <div className="flex max-w-[640px] flex-col gap-3">
          <State name="in work">
            <IssueDiff id={405} />
          </State>
          <State name="landed">
            <IssueDiff id={401} landed="abc1234def5678" />
          </State>
        </div>
      )
    case 'IssueBus':
      return (
        <div className="max-w-[640px]">
          <IssueBus id={97} />
        </div>
      )
    case 'IssueForm':
      return (
        <div className="max-w-[640px]">
          <IssueForm onClose={noop} />
        </div>
      )
    case 'Board':
      return (
        <div className="flex flex-col gap-4">
          <State name="no kind filter in the head, whatever kinds are stored">
            <OnBoard b={b}>
              <Board />
            </OnBoard>
          </State>
          <State name="stuck issue and long titles; 100 queued and 450 closed fold to 5, Show all and the head's search open them">
            <OnBoard b={crowded(b)}>
              <Board />
            </OnBoard>
          </State>
          <Tickers fixture={fixture} />
          <Peeks />
        </div>
      )
    default:
      return null
  }
}
