import type { KeyboardEvent, ReactNode } from 'react'

import {
  BookOpen,
  ExternalLink,
  Infinity as AutoIcon,
  LayoutGrid,
  MessagesSquare,
  Play,
  Plus,
  Square,
  SquareTerminal,
} from 'lucide-react'
import { useContext, useEffect, useEffectEvent, useRef, useState } from 'react'

import {
  ActBar,
  actItems,
  actKey,
  Age,
  allTasks,
  banterAnchor,
  BOARD_ID,
  chainsOf,
  chatActions,
  ChatLine,
  CHATS_ANCHOR,
  Cmd,
  currentStep,
  DeskAskBox,
  DeskButton,
  DeskDialog,
  DeskGroups,
  DeskKeyButton,
  DeskMeter,
  DeskPane,
  DeskRecord,
  DeskRow,
  deskRow,
  DeskShell,
  LeaderConversation,
  DeskTabs,
  DiffCard,
  FOREMAN,
  getTask,
  href,
  intakeOn,
  jumpCaps,
  KeyOutward,
  MergeTagDialog,
  Md,
  Meta,
  mrActions,
  mrAnchor,
  MRLine,
  NEW_BOX_ID,
  NewBox,
  NextBlock,
  openSession,
  OutwardConfirm,
  partLabel,
  partOpen,
  partStepLabel,
  partTo,
  partTone,
  releaseActions,
  releaseAnchor,
  ReleaseLine,
  researchActions,
  ResearchDoc,
  ResearchLine,
  recordKey,
  HaltCap,
  ReviewersWindow,
  rolloutActions,
  rolloutAnchor,
  RolloutAsk,
  rolloutChoosing,
  RolloutLine,
  RolloutReport,
  hasReport,
  run,
  runActs,
  RunBody,
  ShowMore,
  StageLanes,
  StepMenu,
  StepNote,
  taskActions,
  TaskChains,
  TaskFixture,
  TaskMove,
  treeId,
  unavailable,
  uniqueItems,
  useAvailable,
  useDesk,
  useDeskHealth,
  useDeskArm,
  useDeskKept,
  useLoadedBoard,
  usePersistent,
  usePoll,
  useShown,
  useTreeDiff,
  waitsForYou,
} from '../../sdk'
import { shipAsks, shipTasks } from './asks'
import { DeskFeed, SessionFeed } from './desk-feed'
import {
  childState,
  deskViews,
  epicPanes,
  openEpicItems,
  startable,
  taskKeyOf,
  type DeskView,
  type TaskItem,
} from './desk-rows'
import { TAKE_CONFIRM, type EpicChildRow } from './epics'
import { held, partActs, REFRESH, runOf } from './foreman'
import { TaskTrack } from './task-hero'
import { FILTER_ID, reposChatBlock, reposChatButton } from './tasks'

import type {
  Acts,
  Board,
  DeskAct,
  DeskAsker,
  DeskCmds,
  DeskLanding,
  DeskOffer,
  DeskPicking,
  ItemView,
  MenuItem,
  MRRow,
  RecordTab,
  RolloutRow,
  StageLane,
  StepAct,
  TalkEvent,
  TaskRow,
  Tone,
} from '../../sdk'

const VIEWS: DeskView[] = ['jira', 'local', 'research', 'log']
const EPICS = 'epics'
const PREFIX = 'desk:'

const i = 'size-3.5'

const taskOf = (b: Board, key: string) => allTasks(b).find(t => t.key === key)

type Items = (MenuItem | false | '' | undefined)[]

type Opens = {
  onMerge: (url: string) => void
  onReport: (id: number) => void
  onReviewers: () => void
  onRead: () => void
}

const link = (label: string, to: string): MenuItem => ({ label, icon: <ExternalLink className={i} />, href: to })

function taskItems(b: Board, key: string): Items {
  const t = taskOf(b, key)
  if (t) return actItems(taskActions(t))
  const epic = (b.open_epics ?? []).find(e => e.key === key)
  const queued = (b.task_queue ?? []).find(r => r.key === key)
  const child = allTasks(b)
    .flatMap(x => x.epic?.children ?? [])
    .find(c => c.key === key)
  const url = epic?.url ?? queued?.url ?? child?.url
  return [
    epic && {
      label: 'Take into work',
      icon: <Play className={i} />,
      cmd: 'start',
      args: { task: key },
      start: 'tasks',
      tone: 'accent',
      confirm: TAKE_CONFIRM,
      title: TAKE_CONFIRM,
      disabled: epic.why,
    },
    (queued?.card || child?.card) && {
      label: 'Open details',
      icon: <LayoutGrid className={i} />,
      href: href('task', key),
    },
    url && link('Open in Jira', url),
  ]
}

const reportedActions = (r: RolloutRow, onReport: Opens['onReport']) =>
  rolloutActions(r, hasReport(r) ? () => onReport(r.id) : undefined)

// Every action of a record, the ones its row carries on the other pages.
function itemActs(b: Board, item: TaskItem, on: Opens): MenuItem[] {
  switch (item.kind) {
    case 'chat': {
      const s = b.chats?.find(x => x.name === item.of)
      if (!s) return []
      const focus: MenuItem = {
        label: 'Focus',
        icon: <SquareTerminal className={i} />,
        cmd: 'focus',
        args: { name: s.name },
      }
      return uniqueItems([!s.parked && focus, ...actItems(chatActions(s))])
    }
    case 'mr': {
      const m = b.mrs.find(x => x.url === item.of)
      return m ? uniqueItems(actItems(mrActions(m, on.onReviewers), () => on.onMerge(m.url))) : []
    }
    case 'release': {
      const r = b.releases.find(x => x.url === item.of)
      return r ? uniqueItems(actItems(releaseActions(r))) : []
    }
    case 'rollout': {
      const r = b.rollouts.find(x => String(x.id) === item.of)
      return r ? uniqueItems(actItems(reportedActions(r, on.onReport))) : []
    }
    case 'research': {
      const r = b.research?.find(x => x.slug === item.of)
      if (!r) return []
      return uniqueItems([
        { label: 'Read', icon: <BookOpen className={i} />, onSelect: on.onRead },
        ...actItems(researchActions(r)),
      ])
    }
    case 'run':
      return runActs(b, item.of)
    default:
      return uniqueItems(taskItems(b, item.of))
  }
}

// Enter on a row with no question takes its next step, never a stop or a delete.
const CMDS: DeskCmds = {
  main: ['start', 'task-resume', 'resume', 'focus', 'release', 'merge', 'prod', 'tag', 'rollout-now', 'area-deep'],
  labels: ['Merge & tag', 'Read', 'Open the run'],
  stops: ['stop', 'force', 'item-stop', 'rollout-stop', 'Stop step'],
  halts: ['stop', 'force', 'item-stop', 'rollout-stop'],
}

// What the record's header offers besides the task's own actions: its run, its epic and its parts.
function headItems(b: Board, key: string, onTask: OnKey): (DeskAct | false)[] {
  const ship = shipTasks(b).find(t => t.key === key)
  const epic = taskOf(b, key)?.in_epic
  const run = (cmd: 'item-start' | 'item-stop' | 'item-auto', label: string, icon: ReactNode): DeskAct => ({
    label,
    icon,
    cmd,
    args: { item: key },
  })
  const stopped = !!ship && held(ship, intakeOn(b, FOREMAN))
  const working = !!ship?.stage && ship.stage !== 'done'
  return [
    working &&
      (stopped
        ? run('item-start', 'Start the task', <Play className={i} />)
        : run('item-stop', 'Stop the task', <Square className={i} />)),
    working && !!ship.row?.run && run('item-auto', 'Auto', <AutoIcon className={i} />),
    !!epic?.led && { label: 'Go to ' + epic.key, icon: <LayoutGrid className={i} />, onSelect: () => onTask(epic.key) },
    !!ship?.parts.length && {
      label: 'Open parts',
      icon: <LayoutGrid className={i} />,
      href: href('task', key, 'parts'),
    },
  ]
}

// The commands of a task's MRs, releases and rollouts, each MR's Merge & tag and each rollout's Report, named by their record.
function ownedActs(b: Board, key: string, { onMerge, onReport }: Opens): MenuItem[] {
  const named = (name: string, acts: Acts, merge?: () => void) =>
    uniqueItems(actItems(acts, merge))
      .filter(a => a.cmd || a.label === 'Merge & tag' || a.label === 'Report')
      .map(a => ({ ...a, label: `${name} · ${a.label}` }))
  return [
    ...b.mrs.filter(m => m.key === key).flatMap(m => named(m.name, mrActions(m), () => onMerge(m.url))),
    ...b.releases.filter(r => r.key === key).flatMap(r => named(r.name, releaseActions(r))),
    ...b.rollouts.filter(r => r.key === key).flatMap(r => named(r.service, reportedActions(r, onReport))),
  ]
}

// Where a `#/tasks#ANCHOR` link lands on the desk.
function landingOf(b: Board, anchor: string): DeskLanding<DeskView> | undefined {
  if (banterAnchor(anchor)) return { href: href('tasks', 'banter') + '#' + anchor }
  const viewOf = (key: string): DeskView => (key.startsWith('NOTASK-') ? 'local' : 'jira')
  const records = [
    ...b.mrs.map(m => ({ id: mrAnchor(m), task: m.key, key: 'mr:' + m.url })),
    ...b.releases.map(r => ({ id: releaseAnchor(r), task: r.key, key: 'rel:' + r.url })),
    ...b.rollouts.map(r => ({ id: rolloutAnchor(r), task: r.key, key: 'ro:' + r.id })),
  ]
  const record = records.find(r => r.id === anchor)
  if (record) {
    const owner = b.groups.some(g => g.name !== 'Epics' && g.tasks.some(t => t.key === record.task))
    return owner && record.task
      ? { view: viewOf(record.task), key: taskKeyOf(record.task), flash: anchor }
      : { view: 'local', key: record.key, flash: anchor }
  }
  if (anchor === BOARD_ID.tasks || anchor.startsWith(BOARD_ID.tasks + '-')) return boardLanding(b, anchor)
  return listLanding(b, anchor) ?? (anchor.startsWith('tasks-') ? { view: 'jira', flash: GROUP_ID.queued } : undefined)
}

// A Board group's anchor picks the group's first row, in `jira` else in `local`.
function boardLanding(b: Board, anchor: string): DeskLanding<DeskView> {
  const group = anchor.slice(BOARD_ID.tasks.length + 1)
  const views = deskViews(b, '')
  for (const view of ['jira', 'local'] as const) {
    const key = views[view].groups.find(g => g.id === group)?.rows.at(0)?.key
    if (key) return { view, key, flash: anchor }
  }
  return { view: 'jira', flash: anchor }
}

// A list's anchor picks the first row of the list, else of its view.
function listLanding(b: Board, anchor: string): DeskLanding<DeskView> | undefined {
  const status = anchor.startsWith(JIRA_GROUP) ? decodeURIComponent(anchor.slice(JIRA_GROUP.length)) : undefined
  const list = status === undefined ? LISTS[anchor] : { view: 'jira' as const, group: undefined }
  if (!list) return undefined
  const { groups } = deskViews(b, '')[list.view]
  const rows = groups.flatMap(g => g.rows)
  const inStatus = new Set([
    ...b.groups.filter(g => g.name === status).flatMap(g => g.tasks.map(t => t.key)),
    ...(b.task_queue ?? []).filter(r => r.status === status).map(r => r.key),
  ])
  const listed =
    status === undefined ? groups.find(g => g.id === list.group)?.rows.at(0) : rows.find(r => inStatus.has(r.of))
  return { view: list.view, key: (listed ?? rows.at(0))?.key, flash: anchor }
}

// The anchors other pages link a group by.
const GROUP_ID = {
  work: 'tasks-progress',
  queued: 'desk-queued',
  chats: CHATS_ANCHOR,
  loose: 'tasks-loose',
  research: 'tasks-research',
}

const LISTS: Partial<Record<string, { view: DeskView; group: string }>> = {
  [GROUP_ID.chats]: { view: 'local', group: 'chats' },
  [GROUP_ID.loose]: { view: 'local', group: 'loose' },
  [GROUP_ID.research]: { view: 'research', group: 'research' },
  [GROUP_ID.work]: { view: 'jira', group: 'work' },
}

// Ahead of a Jira status in the anchor of its group.
const JIRA_GROUP = 'tasks-g-'

const idOf = (group: string) => Object.entries(GROUP_ID).find(([k]) => k === group)?.[1]

const epicMark = ({ epic }: TaskItem) =>
  epic && (
    <span className="t-claude tone min-w-3 truncate text-12 @max-lg/row:flex-none" title={'Epic ' + epic}>
      ◆ <span className="@max-lg/row:hidden">{epic}</span>
    </span>
  )

function EpicPanes({ b, q, ...pick }: DeskPicking<TaskItem> & { b: Board; q: string }) {
  const panes = epicPanes(b, q)
  const open = openEpicItems(b, q)
  const at = (rows: TaskItem[]) => rows.findIndex(r => r.key === pick.cur?.key)
  if (!panes.length && !open.length)
    return <p className="px-3 text-12h text-faint">{q ? 'Nothing matches.' : 'No epic.'}</p>
  const folds = [
    ...panes.map(p => ({ id: 'epic:' + p.epic.of, rows: [p.epic, ...p.rows] })),
    { id: 'open', rows: open },
  ]
  const caps = jumpCaps(
    folds.map(f => f.rows.length),
    folds.findIndex(f => f.id === pick.more || at(f.rows) >= 0),
  )
  return (
    <>
      {panes.map((p, i) => {
        const { id, rows } = folds[i]
        return (
          <DeskPane
            key={p.epic.key + q}
            paneId={id}
            jumpCap={caps[i]}
            title="◆ epic"
            tone="claude"
            on={pick.hot && (at(rows) >= 0 || pick.more === id)}
            reveal={at(rows)}
            rows={rows.map((r, n) =>
              deskRow(
                r,
                pick,
                n ? { indent: true } : { mark: <DeskMeter done={p.done} work={p.work} total={p.total} /> },
              ),
            )}
          />
        )
      })}
      {open.length > 0 && (
        <DeskPane
          key={'open' + q}
          paneId="open"
          jumpCap={caps[panes.length]}
          title="Epics not taken"
          count={open.length}
          on={pick.hot && (at(open) >= 0 || pick.more === 'open')}
          reveal={at(open)}
          rows={open.map(r => deskRow(r, pick))}
        />
      )}
    </>
  )
}

type PartAct = { part: number; act: StepAct }

type Laned = { taskKey: string; steps: string[]; mrs: MRRow[]; onAct: (picked: PartAct) => void }

function partLanes(parts: ItemView[], { taskKey, steps, mrs, onAct }: Laned): StageLane[] {
  return parts.map(p => ({
    key: String(p.id),
    refText: partLabel(p),
    name: p.title,
    title: p.title,
    to: partTo(taskKey, p),
    at: steps.indexOf(currentStep(p)),
    tone: partTone(p),
    asks: waitsForYou(p),
    meta: partStepLabel(p, mrs) || p.state,
    menu: (
      <span data-row-acts className="contents">
        <StepMenu acts={partActs(p)} compact />
      </span>
    ),
    acts: partActs(p).map((act): MenuItem => ({
      label: act.label === 'Stop' ? 'Stop step' : act.label,
      onSelect: () => onAct({ part: p.id, act }),
    })),
  }))
}

// The open parts on their steps, each with its step actions.
function Parts({ b, taskKey, parts }: { b: Board; taskKey: string; parts: ItemView[] }) {
  const open = parts.filter(partOpen)
  const { shown, hidden, more } = useShown(open)
  const [acting, setActing] = useState<PartAct>()
  const box = useRef<HTMLElement>(null)
  if (!open.length) return null
  const noted = open.find(p => p.id === acting?.part)
  const closeNote = () => {
    setActing(undefined)
    if (!noted) return
    const row = box.current?.querySelector(`a[href="${partTo(taskKey, noted)}"]`)?.closest('[data-record-row]')
    if (row instanceof HTMLElement) row.focus({ preventScroll: true })
  }
  const order = b.registry.routes.find(r => r.kind === 'part')?.steps ?? []
  const steps = order.filter(s => open.some(p => p.route?.some(x => x.step === s)))
  return (
    <section ref={box} aria-label="Parts" className="flex-none border-t border-line pt-2">
      <a
        data-desk-skip
        href={href('task', taskKey, 'parts')}
        className="block px-3 pb-1 text-12 text-mute hover:text-fg"
      >
        Parts{' '}
        <span className="text-faint tabular-nums">
          {parts.length - open.length}/{parts.length}
        </span>
      </a>
      <div className="px-3">
        <StageLanes full lanes={partLanes(shown, { taskKey, steps, mrs: b.mrs, onAct: setActing })} stages={steps} />
      </div>
      {acting && noted && (
        <div className="flex flex-wrap items-center gap-2 px-3 py-1.5">
          <span className="font-mono text-12 text-accent">{partLabel(noted)}</span>
          <StepNote key={actKey(acting.act)} act={acting.act} guard onClose={closeNote} />
        </div>
      )}
      {hidden > 0 && <ShowMore hidden={hidden} onShow={more} />}
    </section>
  )
}

const LANES = [
  { id: 'work', title: 'In work', tone: 'work' },
  { id: 'ready', title: 'Ready to start', tone: 'accent' },
  { id: 'blocked', title: 'Blocked', tone: 'fail' },
  { id: 'done', title: 'Done', tone: 'done' },
] as const

const whoOf = (c: EpicChildRow) => {
  if (c.mine) return 'you'
  return c.assignee || 'nobody'
}

function EpicLane({ title, tone, rows, onPick }: { title: string; tone: Tone; rows: EpicChildRow[]; onPick: OnKey }) {
  const { shown, hidden, more } = useShown(rows)
  if (!rows.length) return null
  return (
    <section aria-label={title} className="flex-none">
      <h3 className="px-3 pb-0.5 text-12h">
        <span className={`t-${tone} tone`}>{title}</span> <span className="text-faint tabular-nums">{rows.length}</span>
      </h3>
      <ul>
        {shown.map(c => (
          <DeskRow
            key={c.key}
            refText={c.key}
            title={c.summary}
            state={c.blocked_by.length && !c.done ? 'after ' + c.blocked_by.join(', ') : c.status}
            tone="idle"
            mark={<span className="max-w-[12ch] min-w-0 truncate text-12 text-faint">{whoOf(c)}</span>}
            dim={!!c.done}
            onPick={() => onPick(c.key)}
          />
        ))}
      </ul>
      {hidden > 0 && <ShowMore hidden={hidden} onShow={more} />}
    </section>
  )
}

type OnKey = (task: string) => void

// The start of an epic's ready tasks: the first press arms it, the second sends; `armed` is its question meanwhile.
type ReadyStart = { armed?: string | false; onPress: () => void }

// An epic's share done, its next step and its tasks by what they wait for.
function EpicBody({ b, t, start, onTask }: { b: Board; t: TaskRow; start: ReadyStart; onTask: OnKey }) {
  const children = t.epic?.children ?? []
  const ready = startable(b, t).length
  const work = children.filter(c => childState(c) === 'work').length
  return (
    <>
      <div data-desk-skip className="flex flex-none flex-wrap items-center gap-3 px-3">
        <DeskMeter done={t.epic?.done ?? 0} work={work} total={t.epic?.total ?? 0} />
        {ready > 0 && (
          <DeskButton
            keys="a"
            tone="you"
            armed={!!start.armed}
            label={start.armed || `next: start ${ready} ready ${ready === 1 ? 'task' : 'tasks'}`}
            onPress={start.onPress}
          />
        )}
      </div>
      {!children.length && <p className="px-3 text-12h text-faint">No task yet.</p>}
      {LANES.map(l => (
        <EpicLane
          key={l.id}
          title={l.title}
          tone={l.tone}
          rows={children.filter(c => childState(c) === l.id)}
          onPick={onTask}
        />
      ))}
    </>
  )
}

const treeLabel = (r: { repo: string; branch?: string }) => [r.repo, r.branch].filter(Boolean).join(' · ')

type Trees = { id: string; label: string }[]

function DiffBody({ taskKey, trees, sel, onSel }: { taskKey: string; trees: Trees; sel?: string; onSel: OnKey }) {
  const shown = trees.some(r => r.id === sel) ? sel : trees[0]?.id
  const d = useTreeDiff(taskKey, shown)
  return (
    <div data-desk-body className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto px-3 pb-3">
      {trees.length > 1 && <DeskTabs label="Worktrees" tabs={trees} value={shown ?? ''} onPick={onSel} />}
      <DiffCard d={d} empty={!trees.length} />
    </div>
  )
}

const isStop = (a: Acts['inline'][number]) => !!a.cmd && ['stop', 'force'].includes(a.key)

// The header's actions: `x` caps the Stop it presses, and a key on the task's `stop` asks twice.
const capped = (acts: Acts): Acts => ({
  ...acts,
  inline: acts.inline.map(a => {
    if (!a.cmd || !isStop(a)) return a
    const icon = (
      <>
        {recordKey('x')}
        {a.cmd.icon}
      </>
    )
    return { ...a, cmd: { ...a.cmd, icon, outward: a.cmd.cmd === 'stop' ? 'Stop work on this task?' : undefined } }
  }),
})

const BODY = 'flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto pb-3'

type Shared = { hot: boolean; tab: RecordTab; onTab: (t: RecordTab) => void }

type TaskRecordProps = Shared & {
  item: TaskItem
  onAnswer: () => void
  start: ReadyStart
  onTask: OnKey
}

// A task or led epic: its stages, then what it asks with its parts and chains, its feed or a diff.
function TaskRecord({ item, hot, tab, onTab, onAnswer, start, onTask }: TaskRecordProps) {
  const b = useLoadedBoard()
  const taskKey = item.of
  const t = taskOf(b, taskKey)
  const fixed = useContext(TaskFixture)
  const polled = usePoll(taskKey, getTask, 10000)
  const own = fixed?.detail?.key === taskKey ? fixed.detail : null
  const detail = fixed ? own : polled.data
  const err = fixed ? fixed.err : polled.err
  const [tree, setTree] = useState<string>()
  const ship = shipTasks(b).find(x => x.key === taskKey)
  const parts = detail?.parts ?? ship?.parts ?? []
  const working = !!ship?.stage && ship.stage !== 'done'
  const chains = chainsOf(b, t, taskKey, detail, parts)
  const trees = chains.flatMap((c): Trees => {
    const id = c.tree && treeId(c.tree)
    return c.tree && id ? [{ id, label: treeLabel(c.tree) }] : []
  })
  const epic = t?.in_epic
  const acts = t && taskActions(t)
  return (
    <>
      <DeskRecord item={item} hot={hot} tab={tab} onTab={onTab} fill={tab === 'diff'}>
        <div data-desk-skip className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1 px-3 pb-2">
          <div className="min-w-48 flex-1">
            <TaskTrack t={t} taskKey={taskKey} parts={parts} />
          </div>
          {epic &&
            (epic.led ? (
              <button
                type="button"
                title={epic.title}
                onClick={() => onTask(epic.key)}
                className="t-claude tone cursor-pointer text-12 hover:underline"
              >
                ◆ {epic.key}
              </button>
            ) : (
              <span className="text-12 text-mute" title={epic.title}>
                ◆ {epic.key}
              </span>
            ))}
          {working && (
            // `x` presses the run's Stop only without a stop of the task's own.
            <HaltCap value={acts?.inline.some(isStop) ? undefined : 'x'}>{runOf(ship, intakeOn(b, FOREMAN))}</HaltCap>
          )}
          {acts && (
            <KeyOutward.Provider value>
              <ActBar acts={capped(acts)} />
            </KeyOutward.Provider>
          )}
        </div>
        {err && (
          <p role="alert" className="flex flex-none items-center gap-2 px-3 pb-2 text-12h text-fail">
            <span className="min-w-0 break-words">{err}</span>
            <Cmd cmd="" label="Retry" onPress={polled.reload} local />
          </p>
        )}
        {tab === 'now' && (
          <div data-desk-body className={BODY}>
            <DeskAskBox onAnswer={onAnswer}>
              <TaskMove t={t} taskKey={taskKey} detail={detail} onSent={polled.reload} />
            </DeskAskBox>
            {t?.epic && <EpicBody b={b} t={t} start={start} onTask={onTask} />}
            <Parts b={b} taskKey={taskKey} parts={parts} />
            <div className="flex-none px-3 empty:hidden">
              <NextBlock
                t={t}
                taskKey={taskKey}
                items={detail?.items ?? []}
                parts={parts}
                canEdit={!!detail?.can_edit_items}
                onChanged={polled.reload}
              />
            </div>
            {chains.length > 0 && (
              <div className="flex-none px-3">
                <TaskChains
                  wide
                  gated
                  t={t}
                  taskKey={taskKey}
                  detail={detail}
                  parts={parts}
                  sessions={b.sessions.filter(s => s.task === taskKey)}
                  onDiff={id => {
                    setTree(id)
                    onTab('diff')
                  }}
                />
              </div>
            )}
          </div>
        )}
        {tab === 'diff' && <DiffBody taskKey={taskKey} trees={trees} sel={tree} onSel={setTree} />}
      </DeskRecord>
      {tab === 'activity' && <DeskFeed taskKey={taskKey} t={t} detail={detail} open onToggle={() => onTab('now')} />}
    </>
  )
}

// A Jira task or epic patrol does not lead: what the board knows of it and its links.
function JiraRecord({ b, item, onTask }: { b: Board; item: TaskItem; onTask: OnKey }) {
  const queued = (b.task_queue ?? []).find(r => r.key === item.of)
  const epic = (b.open_epics ?? []).find(e => e.key === item.of)
  const child = allTasks(b)
    .flatMap(t => t.epic?.children ?? [])
    .find(c => c.key === item.of)
  const url = queued?.url ?? epic?.url ?? child?.url
  const owner = queued?.in_epic
  const starts = useAvailable('tasks')
  const why = epic && (epic.why ?? starts.reason)
  return (
    <div className="flex flex-col gap-3 px-3">
      <Meta
        items={[
          queued?.status ?? epic?.status ?? child?.status,
          queued?.priority,
          child && whoOf(child),
          queued?.updated && (
            <span key="at">
              updated <Age epoch={queued.updated} />
            </span>
          ),
          owner && `◆ ${owner.key} ${owner.title}`,
        ]}
      />
      {child && child.blocked_by.length > 0 && !child.done && (
        <p className="flex flex-wrap items-center gap-2 text-12h">
          <span className="t-fail tone">Blocked by</span>
          {child.blocked_by.map(k => (
            <button
              key={k}
              type="button"
              onClick={() => onTask(k)}
              className="cursor-pointer text-accent hover:underline"
            >
              {k}
            </button>
          ))}
        </p>
      )}
      {epic && <p className="text-12h text-mute">{TAKE_CONFIRM}</p>}
      <div className="flex flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-3">
          {epic && (
            <Cmd
              cmd="start"
              args={{ task: epic.key }}
              start="tasks"
              icon={<Play className={i} />}
              label="Take into work"
              tone="accent"
              outline
              inert={!epic.can.start}
              title={why}
              confirm="Start its planner?"
            />
          )}
          {url && (
            <a href={url} target="_blank" rel="noopener noreferrer" className="text-12h text-accent hover:underline">
              Open in Jira ↗
            </a>
          )}
          {(queued?.card || child?.card) && (
            <a href={href('task', item.of)} className="text-12h text-accent hover:underline">
              Open details
            </a>
          )}
        </div>
        {why && <p className="text-12h break-words text-mute">{why}</p>}
      </div>
    </div>
  )
}

function RolloutBody({ b, id }: { b: Board; id: string }) {
  const r = b.rollouts.find(x => String(x.id) === id)
  if (!r) return null
  const reports = r.checks.filter(c => c.report)
  return (
    <>
      <RolloutLine r={r} mapActs={capped} />
      {rolloutChoosing(r) && (
        <div className="px-3">
          <RolloutAsk r={r} />
        </div>
      )}
      {reports.map(c => (
        <section key={c.name} aria-label={c.name} className="border-t border-line px-3 pt-2">
          <h3 className="text-12h">
            {c.name} <span className={`t-${c.tone} tone`}>{c.mark}</span>
          </h3>
          <Md className="max-w-[60rem] text-body">{c.report ?? ''}</Md>
        </section>
      ))}
    </>
  )
}

function RecordBody({ b, item, onTask }: { b: Board; item: TaskItem; onTask: OnKey }) {
  switch (item.kind) {
    case 'chat': {
      const s = b.chats?.find(x => x.name === item.of)
      return s && <ChatLine s={s} />
    }
    case 'mr': {
      const m = b.mrs.find(x => x.url === item.of)
      return m && <MRLine m={m} />
    }
    case 'release': {
      const r = b.releases.find(x => x.url === item.of)
      return r && <ReleaseLine r={r} />
    }
    case 'research': {
      const r = b.research?.find(x => x.slug === item.of)
      return r && <ResearchLine r={r} />
    }
    case 'rollout':
      return <RolloutBody b={b} id={item.of} />
    case 'run':
      return <RunBody b={b} id={item.of} />
    default:
      return <JiraRecord b={b} item={item} onTask={onTask} />
  }
}

type LooseRecordProps = Shared & { item: TaskItem; onAnswer: () => void; onTask: OnKey }

// Any record but a task: its row as the other pages draw it, with what it reported; a chat has its feed.
function LooseRecord({ item, hot, tab, onTab, onAnswer, onTask }: LooseRecordProps) {
  const b = useLoadedBoard()
  const chat = item.kind === 'chat'
  return (
    <>
      <DeskRecord item={item} hot={hot} fill={!chat}>
        {!(chat && tab === 'activity') && (
          <OutwardConfirm.Provider value>
            <div data-desk-ask data-desk-body role="presentation" onClickCapture={onAnswer} className={BODY}>
              <RecordBody b={b} item={item} onTask={onTask} />
            </div>
          </OutwardConfirm.Provider>
        )}
      </DeskRecord>
      {chat && (
        <SessionFeed
          session={item.of}
          open={tab === 'activity'}
          onToggle={() => onTab(tab === 'activity' ? 'now' : 'activity')}
        />
      )}
    </>
  )
}

const REPOS = 'repos'
const MODES = [
  { id: '', label: 'Chat' },
  { id: '/research', label: '/research' },
  { id: '/incident', label: '/incident' },
  { id: '/task-new', label: '/task-new' },
  { id: REPOS, label: 'Repos chat' },
]

type Picks = { mode?: string; opened?: boolean }
const NO_PICKS: Picks = {}

// A new chat by its mode: Tab turns the mode, Enter starts, Shift+Enter breaks the line.
function Launcher({ b, repos, onClose }: { b: Board; repos: boolean; onClose: () => void }) {
  const [picks, setPicks] = usePersistent('chat:picks', NO_PICKS)
  const [inRepos, setInRepos] = useState(repos)
  const [picking, setPicking] = useState(repos)
  const root = useRef<HTMLDivElement>(null)
  const [filing, setFiling] = useState(false)
  const mode = inRepos ? REPOS : (picks.mode ?? '')
  const block = reposChatBlock(b)
  const pick = (id: string) => {
    setInRepos(id === REPOS)
    setPicking(id === REPOS)
    if (id === REPOS) setFiling(false)
    if (id !== REPOS) setPicks(p => ({ ...p, mode: id, opened: true }))
  }
  const arm = useEffectEvent(() => setPicks(p => ({ ...p, opened: true })))
  useEffect(() => arm(), [])
  const onKeyDown = (e: KeyboardEvent) => {
    if (!(e.target instanceof HTMLTextAreaElement) || e.target.id !== NEW_BOX_ID || e.metaKey || e.ctrlKey || e.altKey)
      return
    if (e.key === 'Tab') {
      e.preventDefault()
      const at = MODES.findIndex(m => m.id === mode)
      pick(MODES[(at + (e.shiftKey ? MODES.length - 1 : 1)) % MODES.length].id)
    } else if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      if (!e.target.value.trim() || e.repeat) return
      const start = [...(root.current?.querySelectorAll('button') ?? [])].filter(x => /^Start\b/.test(x.textContent))
      start.at(-1)?.click()
    }
  }
  return (
    <DeskDialog label="New chat" onClose={onClose}>
      <div ref={root} role="presentation" onKeyDown={onKeyDown}>
        <div className="border-b border-line px-2 py-1.5">
          <DeskTabs label="Mode" tabs={MODES} value={mode} onPick={pick} />
        </div>
        {inRepos ? (
          <div className="flex flex-wrap items-center gap-2 px-3 py-3 text-12h text-mute">
            {reposChatButton(b, picking && !block, setPicking)}
            <span className="min-w-0 flex-1">
              {block ?? 'The coder writes code with you in new worktrees of the picked repos.'}
            </span>
          </div>
        ) : (
          <NewBox onStarted={onClose} onClose={onClose} onFiling={setFiling} />
        )}
        <div className="flex flex-wrap items-center gap-x-3 border-t border-line px-3 py-1.5 text-12 text-mute">
          {!inRepos && !filing && <span>⏎ start</span>}
          {!inRepos && !filing && <span>tab mode</span>}
          <span>esc close</span>
        </div>
      </div>
    </DeskDialog>
  )
}

const PLANNER = 'planner'

const PROD: DeskOffer = { label: 'Prod', press: 'Prod' }
const CHECKS: DeskOffer = { label: 'Pick checks', field: '[aria-label="Checks to run"] button' }

// A task offers what its first question asks, then its prod deploy, then its checks.
function offerOf(b: Board, item: TaskItem): DeskOffer {
  if (item.kind === 'release') return PROD
  if (item.kind === 'rollout') return CHECKS
  const t = shipTasks(b).find(x => x.key === item.of)
  const first = t && shipAsks([t]).at(0)
  if (first) {
    const { key, verb } = first
    const ask = key.slice(key.lastIndexOf(':') + 1)
    return { label: verb, press: verb.split(' ')[0], ask, sole: ask === PLANNER }
  }
  if (t?.prod) return PROD
  return b.rollouts.some(r => r.key === item.of && rolloutChoosing(r)) ? CHECKS : { label: 'Answer' }
}

function askerOf(b: Board, item: TaskItem, id: string): DeskAsker {
  const t = shipTasks(b).find(x => x.key === item.of)
  if (id === PLANNER) return { from: 'Planner', at: t?.ask?.at }
  const part = t?.parts.find(p => String(p.id) === id)
  return { from: part ? partLabel(part) : '', at: t?.partMoves?.find(m => String(m.item) === id)?.at }
}

type Open = 'launch' | 'repos' | 'reviewers' | 'read'

type TaskDeskProps = {
  q: string
  setQ: (q: string) => void
  keys?: boolean
  events?: TalkEvent[] // the MR events of its Banter
}

// The Tasks page's desk in Bridge: views of what waits, runs and is queued on the left, the picked record and its feed
// on the right, every action by key. `keys` off keeps the UI kit's desks silent and their choices to themselves.
export function TaskDesk({ q, setQ, keys = true, events }: TaskDeskProps) {
  const b = useLoadedBoard()
  const [byEpic, setByEpic] = useDeskKept(PREFIX, 'epics', false, keys)
  const [open, setOpen] = useState<Open>()
  const [merging, setMerging] = useState<string>()
  const [reporting, setReporting] = useState<number>()
  const starts = useAvailable('tasks')
  const health = useDeskHealth(FOREMAN)
  const views = deskViews(b, q)
  const desk = useDesk<TaskItem, DeskView>({
    prefix: PREFIX,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v =>
      v === 'jira' && byEpic
        ? { mode: EPICS, rows: [...epicPanes(b, q).flatMap(p => [p.epic, ...p.rows]), ...openEpicItems(b, q)] }
        : { mode: v, rows: views[v].groups.flatMap(g => g.rows) },
    group: (v, as) => {
      if (v === 'jira') setByEpic(as === EPICS)
    },
  })
  const { cur, mode, view, setSay } = desk

  const showJira = (epics: boolean) => {
    desk.show('jira', true)
    setByEpic(epics)
  }
  // Opens a task of an epic where its epic lists it.
  const openTask = (task: string) => {
    showJira(true)
    desk.pickIn(EPICS, taskKeyOf(task))
  }

  const isTask = !!cur && (cur.kind === 'task' || (cur.kind === 'epic' && !!taskOf(b, cur.of)))
  const opens: Opens = {
    onMerge: setMerging,
    onReport: setReporting,
    onReviewers: () => setOpen('reviewers'),
    onRead: () => setOpen('read'),
  }
  const acts = cur ? itemActs(b, cur, opens) : []
  // An MR that waits asks nothing here: its threads are answered elsewhere, so Enter runs its main action.
  const offer = cur?.yours && cur.kind !== 'mr' ? offerOf(b, cur) : undefined

  // The epic on the desk: the picked one, or the one the picked task belongs to.
  const epicRow = cur && [cur.of, cur.epic].map(k => k && taskOf(b, k)).find(t => t && t.epic)
  const ready = epicRow ? startable(b, epicRow) : []
  const n = `${ready.length} ready ${ready.length === 1 ? 'task' : 'tasks'}`
  const readyConfirm = ready.length > 0 ? `Start ${n}?` : undefined
  const readyArm = useDeskArm(desk, 'ready:' + ready.join(), readyConfirm)
  const startReady = () => {
    readyArm.disarm()
    void Promise.all(ready.map(task => run('start', { task }))).then(sent => {
      const failed = sent.filter(ok => !ok).length
      setSay(
        failed ? { text: `${failed} of ${n} did not start`, tone: 'fail' } : { text: `Started ${n}`, tone: 'done' },
      )
    })
  }
  const pressReady = () => {
    if (!ready.length) return unavailable('No ready task to start', 'idle')
    if (!starts.ok) return unavailable(starts.reason ?? '')
    readyArm.press(startReady, () => setSay(undefined))
  }
  const session = cur && (b.sessions.find(s => s.name === cur.of) ?? b.sessions.find(s => s.task === cur.of))

  const startAll = allTasks(b).filter(
    t => t.can.begin && b.groups.some(g => g.name === 'In Progress' && g.tasks.includes(t)),
  )
  const startAllConfirm = `Start planner for ${startAll.length} ${startAll.length === 1 ? 'task' : 'tasks'}?`
  const startAllItem: MenuItem | false = startAll.length > 0 && {
    label: `Start all (${startAll.length})`,
    icon: <Play className={i} />,
    cmd: 'start-all',
    start: 'tasks',
    confirm: startAllConfirm,
    tone: 'accent',
  }
  const readyItem: DeskAct | false = ready.length > 0 && {
    label: `Start ${n}`,
    letter: 'a',
    icon: <Play className={i} />,
    confirm: readyConfirm,
    safe: true,
    onSelect: startReady,
    sends: true,
    start: 'tasks',
  }
  const start: ReadyStart = { armed: readyArm.armed && readyConfirm, onPress: pressReady }
  const mr = open === 'reviewers' && b.mrs.find(m => m.url === cur?.of)
  const doc = open === 'read' && b.research?.find(r => r.slug === cur?.of)
  const merge = merging ? b.mrs.find(m => m.url === merging) : undefined
  const reported = b.rollouts.find(r => r.id === reporting)
  const close = () => setOpen(undefined)

  return (
    <>
      <DeskShell
        desk={desk}
        widens="tasks"
        health={health}
        keys={keys}
        q={q}
        setQ={setQ}
        views={views}
        modes={{
          jira: {
            items: [
              { id: 'tasks', label: 'tasks' },
              { id: EPICS, label: EPICS },
            ],
            value: byEpic ? EPICS : 'tasks',
            key: 'e',
            onPick: id => showJira(id === EPICS),
          },
        }}
        tabsRight={
          <DeskKeyButton keys="n" label="New chat" icon={<Plus className={i} />} onPress={() => setOpen('launch')} />
        }
        list={
          mode === EPICS ? (
            <EpicPanes b={b} q={q} {...desk.picking} />
          ) : (
            <DeskGroups
              groups={views[view].groups}
              q={q}
              {...desk.picking}
              idOf={idOf}
              mark={epicMark}
              rightOf={g =>
                startAllItem &&
                g.rows.some(r => r.of === startAll.at(0)?.key) && (
                  <Cmd
                    cmd="start-all"
                    start="tasks"
                    icon={<Play className={i} />}
                    label={startAllItem.label}
                    tone="accent"
                    confirm={startAllConfirm}
                    className="!h-6"
                  />
                )
              }
            />
          )
        }
        detail={
          cur && (
            <Record
              key={cur.key}
              item={cur}
              task={isTask}
              start={start}
              hot={!desk.hot}
              tab={desk.tab}
              onTab={desk.setTab}
              onAnswer={() => desk.answer()}
              onTask={openTask}
            />
          )
        }
        tabbed={isTask}
        feeds={isTask || cur?.kind === 'chat'}
        acts={acts}
        cmds={CMDS}
        offer={offer}
        asker={(item, ask) => askerOf(b, item, ask)}
        terminal={session && (() => openSession(session, b.rollouts))}
        ownKeys={[
          { code: 'KeyA', once: true, run: pressReady },
          { code: 'KeyN', once: true, run: () => setOpen('launch') },
        ]}
        ownHints={[
          ready.length > 0 && {
            keys: 'a',
            label: readyArm.armed ? (readyConfirm ?? '') : `start ${ready.length} ready`,
            tone: readyArm.armed ? 'you' : undefined,
            keep: readyArm.armed,
            onPress: pressReady,
          },
        ]}
        armedKey={readyArm.armed ? { key: 'a', tone: 'you' } : undefined}
        extras={[readyItem, ...(isTask ? headItems(b, cur.of, openTask) : [])]}
        commands={[
          ...(isTask ? ownedActs(b, cur.of, opens) : []),
          startAllItem,
          REFRESH,
          { label: 'New chat', icon: <Plus className={i} />, onSelect: () => setOpen('launch') },
          {
            label: 'Repos chat',
            icon: <MessagesSquare className={i} />,
            onSelect: () => setOpen('repos'),
            disabled: reposChatBlock(b),
          },
        ]}
        links={[
          { label: 'View epics', onSelect: () => showJira(true) },
          { label: 'Banter', icon: <MessagesSquare className={i} />, href: href('tasks', 'banter') },
        ]}
        landOf={anchor => landingOf(b, anchor)}
        banter={{ page: 'tasks', body: <LeaderConversation role={FOREMAN} events={events} headless /> }}
        filterId={FILTER_ID}
      />
      {(open === 'launch' || open === 'repos') && <Launcher b={b} repos={open === 'repos'} onClose={close} />}
      {mr && <ReviewersWindow m={mr} onClose={close} />}
      {merge && <MergeTagDialog m={merge} onClose={() => setMerging(undefined)} />}
      {doc && <ResearchDoc r={doc} onClose={close} />}
      {reported && <RolloutReport r={reported} onClose={() => setReporting(undefined)} />}
    </>
  )
}

const Record = ({ task, start, ...p }: TaskRecordProps & { task: boolean }) =>
  task ? <TaskRecord {...p} start={start} /> : <LooseRecord {...p} />
