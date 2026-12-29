import clsx from 'clsx'
import { FolderGit2, Plus, RefreshCw } from 'lucide-react'
import { type ReactNode, Suspense, useState } from 'react'

import {
  askAction,
  busyStep,
  Crew,
  Critter,
  FOREMAN,
  foremanYourMove as yourMove,
  FullCard,
  GridSpots,
  HaltCap,
  headIcon,
  headPressed,
  href,
  intakeOn,
  LeaderBanterPage,
  LeaderBoardPage,
  LeaderHero,
  rowsOf,
  leaderMood,
  leaderOf,
  LeaderPage,
  leaderWord,
  LoadedTaskMove,
  NEW_BOX_OPEN,
  NewBox,
  partAsks,
  PartDoer as Doer,
  partLabel,
  partOpen,
  partStep,
  QueuedFold,
  releaseWaits,
  resumable,
  RETRY_STEPS,
  retryStep,
  RunControl,
  runningStep,
  setPersistent,
  shipTasks,
  DeskSkeleton,
  skippableSteps,
  StageLanes,
  stepActs,
  StepMenu,
  TASK_STAGES,
  ToneText,
  useAvailable,
  useDoerSize,
  useJournal,
  useLoadedBoard,
  useNow,
  usePanel,
  usePersistent,
  useUserAct,
  workingStep,
  type MenuItem,
  type SessionRow,
  type ShipTask,
  type StageLane,
  type StepAct,
} from '../../sdk'
import { BOARD_ID } from '../../sdk/feature'
import { leaderRunSpot, useNextSpot } from '../../sdk/patrol'
import { tasksAct, tasksStage } from './stage'
import {
  ChatsCard,
  ChatsSection,
  everyTask,
  reposChatBlock,
  reposChatButton,
  GroupCard,
  InProgressCard,
  LooseCard,
  ResearchCard,
  TaskLists,
} from './tasks'
import { movingTasks, NEXT_LINE, prodWaits } from './asks'
import { LazyDesk, LazyLauncher } from './lazy'
import { PartsTree, partsSummary } from './parts-tree'
import { mrEventTurn } from './sections'

import type { ItemView, QueuedRow, StepperGroup, TaskCard, Tone } from '../../sdk'

// The confirm of a ship retry: it pushes to the MR, to the comma-joined reviewers the Ship ask stored.
function shipConfirm(reviewer?: string) {
  const names = (reviewer ?? '')
    .split(',')
    .map(n => n.trim())
    .filter(n => n && n !== '-none')
  const to = names.length ? ` and asks ${names.join(', ')} to review` : ''
  return `Run Ship again? It pushes to the MR${to}.`
}

// A part's Stop while an agent step runs, Retry of its broken step (a rollout's sits in the MR block), Skip, Reset.
export function partActs(c: ItemView): StepAct[] {
  const run = runningStep(c)
  const retry = retryStep(c, RETRY_STEPS.part)
  return stepActs('part', c.id, {
    stop: !!run && run.role !== 'patrol',
    retry: retry === 'rollout' ? undefined : retry,
    retryConfirm: retry === 'ship' ? shipConfirm(c.extra?.reviewer) : undefined,
    skip: skippableSteps(c)[0],
    reset: !c.sha && (c.state === 'working' || c.state === 'asking' || resumable(c)),
  })
}

const PREFIX = BOARD_ID.tasks
const MR_EVENTS = { kinds: ['mr.changed'] }

// The step the task's parts are at: the first working part's, else the first open one's.
function partsStep(t: ShipTask) {
  const open = t.parts.filter(partOpen)
  const p = open.find(x => x.state === 'working') ?? open[0]
  return p ? partStep(p, t.mrs) : ''
}

const WAITING_LINES = [NEXT_LINE, 'release held']

// A done task held by open Next items: the user's tick is due.
const nextWaits = (t: ShipTask) => t.stage === 'release' && t.row?.line === NEXT_LINE

// The line of a task at release with nothing deploying: an open research chat, or a hold on a task whose parts are done.
function waitingLine(t: ShipTask) {
  if (t.stage !== 'release' || !t.row) return undefined
  if (t.row.chat) return 'in chat'
  return WAITING_LINES.includes(t.row.line) ? t.row.line : undefined
}

// What a tile says runs now.
export function tileLine(t: ShipTask): { text: string; tone: Tone } | undefined {
  if (t.row?.stopping) return { text: 'stopping · ' + t.row.stopping, tone: 'work' }
  if (t.row?.act?.state === 'failed') return { text: t.row.act.cmd + ' failed', tone: 'fail' }
  if (t.hold) return { text: 'held · ' + t.hold, tone: 'idle' }
  if (t.design) return { text: 'design', tone: 'you' }
  if (t.asks) return { text: 'asks you', tone: 'you' }
  const ask = partAsks(t)[0]
  if (ask) return { text: `${partLabel(ask)} · ${askAction(ask) || 'asks you'}`, tone: 'you' }
  if (prodWaits(t)) return { text: 'ready for prod', tone: 'you' }
  if (t.row?.stopped) return { text: 'Stopped', tone: 'idle' }
  if (!t.stage) return { text: 'not started', tone: 'idle' }
  switch (t.stage) {
    case 'research':
      return t.planner ? { text: 'Planner running', tone: 'work' } : { text: 'queued', tone: 'idle' }
    case 'design':
      return t.planner ? { text: 'Planner running', tone: 'work' } : { text: 'design', tone: 'idle' }
    case 'parts': {
      if (!t.parts.length) return { text: 'parts', tone: 'idle' }
      const done = t.parts.filter(p => !partOpen(p) || !!p.sha).length
      const step = partsStep(t)
      return { text: [`${done}/${t.parts.length}`, step].filter(Boolean).join(' · '), tone: 'work' }
    }
    case 'release': {
      const waiting = waitingLine(t)
      return waiting
        ? { text: waiting, tone: nextWaits(t) ? 'you' : 'idle' }
        : { text: partsStep(t) || 'release', tone: 'work' }
    }
  }
  return undefined
}

function Doers({ t, size }: { t: TaskCard; size: number }) {
  if ((t.stage === 'research' || t.stage === 'design') && t.planner)
    return <Critter kind="planner" name={t.key} mood={t.asks ? 'asks' : 'busy'} size={size} />
  const runs = t.parts.flatMap(p => {
    const s = workingStep(p)
    return s ? [{ p, s }] : []
  })
  if (!runs.length) return null
  return (
    <span className="flex gap-0.5">
      {runs.slice(0, 3).map(({ p, s }) => (
        <Doer key={p.id} s={s} size={size} />
      ))}
    </span>
  )
}

const hasDoer = (t: TaskCard) =>
  ((t.stage === 'research' || t.stage === 'design') && t.planner) || t.parts.some(p => !!workingStep(p))

function LaneDoers({ t }: { t: TaskCard }) {
  return <Doers t={t} size={useDoerSize()} />
}

export const waitsOnUser = (t: ShipTask) => yourMove(t) || releaseWaits(t) || prodWaits(t) || nextWaits(t)

function laneTone(t: ShipTask): Tone {
  if (!t.stage) return 'idle'
  return waitsOnUser(t) ? 'you' : 'work'
}

const openQuestion = (t: ShipTask) =>
  !!t.asks || !!t.design || t.parts.some(p => p.state === 'asking' || !!t.partMoves?.some(m => m.item === p.id))

const afterParts = (t: TaskCard) => t.stage === 'release' || t.stage === 'done'

// Held: the user stopped the task, or, unless they started it, a part waits at its step or the intake is off with no planner running.
export const held = (t: ShipTask, intake: boolean) => {
  const run = t.row?.run
  if (run === 'stop') return true
  if (run === 'start') return false
  return t.parts.some(p => !!p.frozen) || (!intake && !t.planner)
}

const runOf = (t: ShipTask, intake: boolean, confirm?: string) => (
  <RunControl target={t.key} run={t.row?.run} held={held(t, intake)} confirm={confirm} />
)

export const STOP_ASK = 'Stop work on this task?'

// The desk head's pair, `x` beside it unless a force stop takes the key from a running task.
export const headRun = (t: ShipTask, intake: boolean, forced: boolean) => (
  <HaltCap value={forced && !held(t, intake) ? undefined : 'x'}>{runOf(t, intake, STOP_ASK)}</HaltCap>
)

// 0 for a part that asks, 1 for one that works, 2 for the rest.
const partRank = (p: ItemView) => {
  if (askAction(p)) return 0
  return workingStep(p) ? 1 : 2
}

const PART_TONE = ['text-you', 'text-work', 'text-faint']

// A task's open parts, the ones asking or working first, at most three; the rest and the merged ones as one count line.
function OpenParts({ t }: { t: ShipTask }) {
  const open = t.parts.filter(p => partOpen(p) && !p.sha)
  const shown = [...open].sort((a, b) => partRank(a) - partRank(b)).slice(0, 3)
  const rest = open.length - shown.length
  const done = t.parts.length - open.length
  return (
    <div className="mt-0.5 ml-0.5 flex flex-col border-l-2 border-line pl-2.5 text-meta">
      {shown.map(p => (
        <div key={p.id} className="flex h-[18px] min-w-0 items-center gap-2 phone:h-auto">
          <a
            href={href('task', t.key, 'part', String(p.id))}
            className="flex min-w-0 flex-1 items-center gap-2 hover:text-fg"
          >
            <span className="min-w-0 truncate text-mute">{partLabel(p)}</span>
            <span className={clsx('flex-none', PART_TONE[partRank(p)])}>
              {askAction(p) || partStep(p, t.mrs) || p.state}
            </span>
          </a>
          <StepMenu acts={partActs(p)} compact />
        </div>
      ))}
      {(rest > 0 || done > 0) && (
        <span className="h-[18px] text-faint">
          {[rest > 0 && `+${rest} open`, done > 0 && `${done} done`].filter(Boolean).join(' · ')}
        </span>
      )}
    </div>
  )
}

const ATTENTION: Tone[] = ['you', 'fail']

// The muted words after the track: a lone part's step at the parts stage (several parts name theirs below), else the line unless it only repeats the stage.
function laneMeta(t: ShipTask, line?: { text: string }): string | undefined {
  if (t.stage === 'parts') return t.parts.length > 1 ? undefined : partsStep(t)
  return line?.text === t.stage ? undefined : line?.text
}

export const lane = (t: ShipTask, act?: ReactNode): StageLane => {
  const line = tileLine(t)
  const loud = !!line && ATTENTION.includes(line.tone)
  return {
    name: t.summary,
    end:
      loud && line ? (
        <span className="max-w-24 truncate" title={line.text}>
          <ToneText tone={line.tone}>{line.text}</ToneText>
        </span>
      ) : undefined,
    meta: loud ? undefined : laneMeta(t, line),
    head: hasDoer(t) && <Doers t={t} size={22} />,
    below: t.stage === 'parts' && t.parts.length > 1 ? <OpenParts t={t} /> : undefined,
    label:
      t.stage === 'parts' && t.parts.length
        ? `parts ${t.parts.filter(p => !partOpen(p) || !!p.sha).length}/${t.parts.length}`
        : undefined,
    key: t.key,
    refText: t.key,
    title: t.summary,
    to: href('task', t.key),
    at: t.stage ? Math.max(TASK_STAGES.indexOf(t.stage), 0) : -1,
    tone: laneTone(t),
    asks: openQuestion(t),
    doers: hasDoer(t) && <LaneDoers t={t} />,
    unlabeled: !t.stage,
    act,
    tips: t.stage ? undefined : () => 'not started',
    grow: t.stage === 'parts' && t.parts.length > 0 ? <PartsTree parts={t.parts} /> : undefined,
    badge: (stage: string) =>
      stage === 'parts' && afterParts(t) && t.parts.length > 0 ? (
        <span className="text-time text-mute">{partsSummary(t)}</span>
      ) : undefined,
  }
}

const queuedRow = (t: ShipTask): QueuedRow => {
  const line = tileLine(t)
  return {
    key: t.key,
    refText: t.key,
    to: href('task', t.key),
    title: t.summary,
    end: line && <ToneText tone={line.tone}>{line.text}</ToneText>,
    tip: [t.key, t.summary, line?.text].filter(Boolean).join(' · '),
  }
}

// The foreman's groups: the tasks that wait for the user, those in work on their stage lanes, those not started.
export function foremanGroups(tasks: ShipTask[], intake = true): StepperGroup[] {
  const yours = tasks.filter(waitsOnUser)
  const rest = tasks.filter(t => !waitsOnUser(t))
  const work = rest.filter(t => t.stage && t.stage !== 'done')
  const queued = rest.filter(t => !t.stage)
  const lanes = (list: ShipTask[], run?: boolean) => (
    <StageLanes full lanes={list.map(t => lane(t, run ? runOf(t, intake) : undefined))} stages={TASK_STAGES} />
  )
  const groups: StepperGroup[] = [
    { id: 'yours', title: 'Your move', tone: 'you', n: yours.length, refs: yours.map(t => t.key), body: lanes(yours) },
    { id: 'work', title: 'In work', n: work.length, refs: work.map(t => t.key), body: lanes(work, true) },
  ]
  if (queued.length)
    groups.push({
      id: 'queued',
      title: 'Not started',
      fold: 'foreman:board:queued',
      refs: queued.map(t => t.key),
      n: queued.length,
      body: <QueuedFold id="foreman:board:queued" rows={queued.map(queuedRow)} />,
    })
  return groups
}

const VERB: Record<string, string> = { research: 'researching', design: 'designing', release: 'deploying' }

const planning = (t: ShipTask, sessions: SessionRow[]) =>
  sessions.some(s => s.kind === 'planner' && s.state === 'running' && !!s.busy && s.task === t.key)

// The tasks where something runs: a part's step or the planner's turn.
export const runningTasks = (tasks: ShipTask[], sessions: SessionRow[]) =>
  tasks.filter(t => t.parts.some(p => !!busyStep(p)) || planning(t, sessions))

const WAITS: Record<string, string> = {
  'team-review': 'waits for team review',
  merged: 'waits for the merge',
  ci: 'waits for CI',
  rollout: 'waits for the rollout',
}

// What a task with nothing running waits for.
function waitOf(t: ShipTask) {
  const waits = t.parts.filter(partOpen).flatMap(p => {
    const wait = WAITS[runningStep(p)?.step ?? '']
    if (!wait) return []
    const why = partStep(p, t.mrs)
    return [{ wait, why: why === partStep(p) ? '' : why }]
  })
  const found = waits.find(w => w.why) ?? waits[0]
  if (found) return found.why ? `${found.wait} (${found.why})` : found.wait
  const word = partsStep(t) || t.stage
  return `${word} ${word === 'parts' ? 'wait' : 'waits'}`
}

// What runs now across the tasks in work, then what the others wait for, the user's moves last.
export function actLine(tasks: ShipTask[], sessions: SessionRow[] = []): string {
  const run: string[] = []
  const waits = new Map<string, string[]>()
  for (const t of tasks) {
    if (yourMove(t) || !t.stage || t.stage === 'done' || t.hold || waitingLine(t)) continue
    const busy = t.parts.find(p => !!busyStep(p))
    if (busy) run.push(`${partStep(busy, t.mrs) || 'parts'} ${t.key}`)
    else if (planning(t, sessions)) run.push(`${VERB[t.stage] ?? 'planning'} ${t.key}`)
    else if (t.stage === 'release') run.push(`${VERB.release} ${t.key}`)
    else waits.set(waitOf(t), [...(waits.get(waitOf(t)) ?? []), t.key])
  }
  const mine = tasks.filter(yourMove).map(t => `${t.design ? 'design' : 'asks'} ${t.key}`)
  return [
    ...run,
    ...[...waits].map(([wait, keys]) => `${wait} ${keys.join(', ')}`),
    ...(mine.length ? ['waits for you · ' + mine.join(', ')] : []),
  ].join(' · ')
}

export const REFRESH: MenuItem = {
  label: 'Refresh Jira & MRs',
  icon: <RefreshCw className="size-3.5" />,
  cmd: 'refresh',
  args: { jobs: ['jira', 'mrs'] },
}

// The views of the tasks route: the leader's board and a full page for each card of the wide page.
export const TASK_VIEWS = ['board', 'banter', 'chats', 'progress', 'research', 'group', 'loose']

const VIEW_TITLES: Record<string, string> = {
  chats: 'Chats',
  progress: 'In progress',
  research: 'Research reports',
  loose: 'Not linked to a task',
}

// The title of a card's page; a group's is its name.
export const taskViewTitle = (view: string, sub = ''): string => (view === 'group' ? sub : (VIEW_TITLES[view] ?? ''))

// A card's full page, with the card in full mode; `sub` names the Jira group of a group page.
function CardPage({ view, sub }: { view: string; sub?: string }) {
  const title = taskViewTitle(view, sub)
  switch (view) {
    case 'chats':
      return (
        <FullCard name="chats" title={title}>
          <ChatsCard mode="full" />
        </FullCard>
      )
    case 'progress':
      return (
        <FullCard name="progress" title={title}>
          <InProgressCard mode="full" />
        </FullCard>
      )
    case 'research':
      return (
        <FullCard name="research" title={title}>
          <ResearchCard mode="full" />
        </FullCard>
      )
    case 'group':
      return (
        <FullCard name="group" title={title}>
          <GroupCard name={title} mode="full" />
        </FullCard>
      )
    default:
      return (
        <FullCard name="loose" title={title}>
          <LooseCard mode="full" />
        </FullCard>
      )
  }
}

type ForemanProps = {
  view?: string
  sub?: string
  q: string
  setQ: (q: string) => void
  path?: ReactNode // in Bridge the columns under the hero in place of the desk
}

export function Foreman({ view, sub, q, setQ, path }: ForemanProps) {
  const b = useLoadedBoard()
  const you = useUserAct(t => tasksAct(t) || t === 'area:foreman')
  const next = useNextSpot(b, FOREMAN)
  const [newOpen, setNewOpen] = usePersistent(NEW_BOX_OPEN, false)
  const [reposOpen, setReposOpen] = useState(false)
  const can = useAvailable()
  const panel = usePanel()
  const now = useNow(5000) / 1000
  const mrEvents = useJournal(MR_EVENTS).events
  const tasks = shipTasks(b)
  const groups = foremanGroups(tasks, intakeOn(b, FOREMAN))
  if (view === 'board') return <LeaderBoardPage prefix={PREFIX} groups={groups} />
  if (view === 'banter' && panel) return <LeaderBanterPage role={FOREMAN} events={mrEvents.map(mrEventTurn)} />
  if (view && view !== 'banter' && TASK_VIEWS.includes(view)) return <CardPage view={view} sub={sub} />
  const inWork = tasks.filter(t => t.stage !== 'done')
  const lanes = inWork.map(t => lane(t))
  const word = leaderWord(b, leaderOf(b, FOREMAN), runningTasks(inWork, b.sessions).length)
  const stage = tasksStage(b, everyTask(b), you, now)
  const asks = movingTasks(b).map(t => <LoadedTaskMove key={t.key} taskKey={t.key} />)
  const events = mrEvents.map(mrEventTurn)
  const toggle = (
    <button
      type="button"
      onClick={() => {
        if (can.ok) setNewOpen(!newOpen)
      }}
      aria-pressed={newOpen}
      aria-disabled={!can.ok || undefined}
      title={can.reason ?? 'New chat'}
      aria-label="New chat"
      className={clsx(headIcon, headPressed, !can.ok && '!cursor-not-allowed !bg-transparent !text-faint')}
    >
      <Plus className="size-3.5" />
    </button>
  )
  const closeNew = () => setPersistent(NEW_BOX_OPEN, false)
  const page = (
    <LeaderPage
      role={FOREMAN}
      board={{ prefix: PREFIX, groups }}
      hero={
        <LeaderHero
          role={FOREMAN}
          act={{
            kind: 'node',
            id: 'stage',
            node: <GridSpots spots={[leaderRunSpot(b, FOREMAN), next, ...stage.spots]} say={stage.say} />,
            line: actLine(inWork, b.sessions) || stage.line,
          }}
          word={word}
          mood={leaderMood(word)}
          slots={inWork.map(t => ({ id: t.key, tone: laneTone(t), items: t.parts.map(p => p.id) }))}
          lanes={<StageLanes mini lanes={lanes} stages={TASK_STAGES} />}
          board={rowsOf(groups)}
          actions={[
            {
              label: 'New chat',
              icon: <Plus className="size-3.5" />,
              onSelect: () => setNewOpen(!panel || !newOpen),
              sends: true,
              opens: !panel,
              button: panel ? toggle : undefined,
            },
            {
              label: 'Repos chat',
              icon: <FolderGit2 className="size-3.5" />,
              onSelect: () => setReposOpen(true),
              sends: true,
              disabled: reposChatBlock(b),
              opens: true,
              anchor: reposChatButton(b, { open: reposOpen, onOpenChange: setReposOpen, anchor: true }),
            },
            REFRESH,
          ]}
          form={panel && newOpen && <NewBox onStarted={closeNew} onClose={closeNew} />}
          crew={<Crew scope={{ kind: 'tasks' }} />}
        />
      }
      desk={<Suspense fallback={<DeskSkeleton />}>{path ?? <LazyDesk q={q} setQ={setQ} events={events} />}</Suspense>}
      asks={asks.length > 0 && <div className="flex flex-col gap-2.5">{asks}</div>}
      events={events}
      after={<ChatsSection q={q} />}
    >
      <TaskLists q={q} setQ={setQ} />
    </LeaderPage>
  )
  return (
    <>
      {page}
      {!panel && newOpen && (
        <Suspense fallback={null}>
          <LazyLauncher b={b} repos={false} onClose={closeNew} />
        </Suspense>
      )}
    </>
  )
}
