import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ChevronRight, ExternalLink, Layers, MessageSquareText } from 'lucide-react'
import { useEffect, useEffectEvent, useState } from 'react'
import { createPortal } from 'react-dom'

import { useAnchorFlash } from '../app/hooks'
import { edge } from '../app/key-echo'
import { pressControl } from '../app/key-hints'
import { itemsOf } from '../app/page-acts'
import { isUserMessage } from '../features/bus'
import { PagePins } from '../features/pins'
import { openProposals } from '../features/security'
import { noTree, partActs, PartColumn, PlannerFacts, TaskTrack, usePlannerActs } from '../features/tasks'
import { findTask, plannerAskOf } from '../lib/board'
import { hasCost, type ItemView, type StepAct } from '../lib/cards'
import { href, useAnchor, useRoute } from '../lib/route'
import { useAvailable, useBoard, useHealth, usePersistent } from '../lib/store'
import { ToneText } from '../rows/parts'
import { EpicRefLink } from '../rows/task-row'
import { Cmd, OpenBtn } from '../ui/cmd'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { CostChip } from '../ui/cost-chip'
import { recordKey, type DeskAct } from '../ui/desk'
import { stepFile } from '../ui/desk-keys'
import { Dot } from '../ui/marks'
import { HeadChips } from '../ui/page-head'
import { Empty, FlatBlocks } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { goColumn, useFoldKey } from './columns-parts'
import { Activity, useActivityCount } from './task/activity'
import { chainsOf, TaskChains, type Chain } from './task/chains'
import { PLANNER_RUNS } from './task/chat-open'
import { DiffCard, DiffScope, useTreeDiff } from './task/diff-tab'
import { listedFiles } from './task/files'
import { NextBlock } from './task/next'
import { EpicSection, useTaskDetail } from './task/page'
import { deferred, partLabel, partNow, partOpen, partStepLabel, partTo, partTone, waitsForYou } from './task/part-route'
import { MOVE_ANCHOR, openPlannerAsk } from './task/planner-ask'
import { DiffCap, treeId } from './task/repos'
import { waitingRollouts } from './task/rollout-ask'
import { useTaskTotals } from './task/shared'
import { ACTIVITY, CHANGES, DIFF_LEVEL, FILES, NOW, PART, PARTS, RENAMED } from './task/tabs'
import { designAsked, TaskMove, waitingProds } from './task/task-move'
import { FilesWide } from './task/wide'

import type { Board, TaskDetail, TaskRow, Tone } from '../lib/types'

const TASK_REM = 28
const DONE = 'done'
const TASKS = { label: 'Tasks', href: href('tasks') }
const BAD_KEY = /^bad key\b/ // patrol's refusal of what is no task key
const DIFF_BUTTON = '[data-diff-open]'
// The task's actions that read as the part's in its menu, so they take the task's key there.
const BARE_ACTS = new Set(['Stop', 'Force stop', 'Continue', 'Release', 'Purge'])
const i = 'size-3.5'

const into = <ChevronRight className={i} />

const partKey = (p: ItemView) => 'part:' + p.id
const changesKey = (tree: string) => 'changes:' + tree
const diffHref = (task: string, p: ItemView) => href('task', task, PART, String(p.id), DIFF_LEVEL)

// The action a your-move block asks for: one that leaves patrol or takes a second press, else its first button.
const mainOf = (id: string) => [
  `#${id} :is([data-main-act], [data-outward])`,
  `#${id} button[data-page-act]:not(.t-fail)`,
  `#${id} button:not(.t-fail)`,
]

const NOW_MAIN = [...mainOf(MOVE_ANCHOR), '[data-next-open] [data-close="done"] button', DIFF_BUTTON]
const PART_MAIN = [...mainOf('part-move'), '#part-threads button', DIFF_BUTTON]
const DIFF_MAIN = ['[data-diff-head]']
const FILES_MAIN = [...mainOf('t-proposal'), 'button']

const Group = ({ title, line }: { title: string; line?: boolean }) => (
  <h3 className={clsx('px-3 pt-2 pb-1 text-label tracking-wide text-mute uppercase', line && 'border-t border-line')}>
    {title}
  </h3>
)

type TitleProps = { children: string; meta?: ReactNode; slot?: (el: HTMLElement | null) => void }

const Title = ({ children, meta, slot }: TitleProps) => (
  <div className="flex min-w-0 items-center gap-2 px-3 py-2">
    <h2 className="flex-none text-prose font-medium">{children}</h2>
    <span className="min-w-0 truncate text-mute">{meta}</span>
    {slot && <span ref={slot} className="ml-auto flex flex-none items-center gap-2" />}
  </div>
)

const Failed = ({ children, reload }: { children: string; reload: () => void }) => (
  <p role="alert" className="flex items-center gap-2 px-3 py-2 text-12h text-fail">
    <span className="min-w-0 break-words">{children}</span>
    <Cmd cmd="" label="Retry" onPress={reload} local />
  </p>
)

const Line = ({ title, tone, mute, end }: { title: string; tone?: Tone; mute?: string; end?: ReactNode }) => (
  <span className="flex h-7 items-center gap-2 px-3">
    {tone && <Dot tone={tone} />}
    <span className="min-w-0 flex-1 truncate">
      {title}
      {mute && <span className="text-mute"> {mute}</span>}
    </span>
    <span className="flex-none text-12 text-mute tabular-nums">{end}</span>
    <span className="flex w-4 flex-none justify-center text-faint">{into}</span>
  </span>
)

// What a part's row says of it: what it asks the user, else that it waits, its step or its state.
function partWords(p: ItemView, b: Board | null): string {
  if (p.state === 'asking' || waitsForYou(p)) return partNow(p).slice(partLabel(p).length + 2)
  if (deferred(p)) return 'deferred'
  if (p.state === 'waiting' || !partOpen(p)) return p.state
  return partStepLabel(p, b?.mrs) || p.state
}

type TaskProps = { t?: TaskRow; taskKey: string; detail: TaskDetail | null; parts: ItemView[] }

// How many things of the task wait for the user, all of them in its `now`.
function waitCount(b: Board | null, { t, taskKey, detail, parts }: TaskProps) {
  const ask = t ? plannerAskOf(b, taskKey) : openPlannerAsk(detail)
  return (
    [ask, !ask && designAsked(t, detail), t?.epic && t.can.release].filter(Boolean).length +
    openProposals(detail).length +
    parts.filter(waitsForYou).length +
    (b?.moves ?? []).filter(m => isUserMessage(m.kind) && m.task === taskKey).length +
    waitingRollouts(b, taskKey).length +
    waitingProds(b, taskKey).length
  )
}

function TaskHead({ t, taskKey, parts, detail }: TaskProps) {
  const { stats, now } = useTaskTotals(detail)
  return (
    <div className="flex flex-col gap-1.5 px-3 py-2">
      <div className="flex min-w-0 items-start gap-2 text-meta text-mute">
        <div className="flex min-h-7 min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="flex-none text-body text-accent">{taskKey}</span>
          <HeadChips
            items={[
              t?.status && (
                <span key="s" className="whitespace-nowrap">
                  {t.status}
                </span>
              ),
              hasCost(stats) && <CostChip key="c" stats={stats} now={now} />,
            ]}
          />
        </div>
        {t?.url && (
          <span className="flex-none">
            <OpenBtn href={t.url} title="Open in Jira" />
          </span>
        )}
      </div>
      {t?.summary && <h2 className="font-sans text-prose leading-snug font-semibold break-words">{t.summary}</h2>}
      {t?.in_epic && <EpicRefLink e={t.in_epic} />}
      <TaskTrack t={t} taskKey={taskKey} parts={parts} />
      {t && <PlannerFacts t={t} taskKey={taskKey} />}
    </div>
  )
}

type BodyProps = TaskProps & { reload: () => void }

// What waits for the user, the Next items, the chains and an epic's tasks.
function NowBody({ t, taskKey, detail, parts, reload, onDiff }: BodyProps & { onDiff: (tree: string) => void }) {
  const b = useBoard()
  const anchor = useAnchor()
  // The your-move block flashes its own anchors.
  const asks = anchor === MOVE_ANCHOR || anchor.startsWith('message-')
  useAnchorFlash(undefined, !!detail && !asks)
  return (
    <FlatBlocks.Provider value>
      <div className="peer flex min-w-0 flex-col font-sans empty:hidden">
        <TaskMove t={t} taskKey={taskKey} detail={detail} chained onSent={reload} />
        <NextBlock
          t={t}
          taskKey={taskKey}
          items={detail?.items ?? []}
          parts={parts}
          canEdit={!!detail?.can_edit_items}
          onChanged={reload}
        />
        <TaskChains
          t={t}
          taskKey={taskKey}
          detail={detail}
          parts={parts}
          sessions={(b?.sessions ?? []).filter(s => s.task === taskKey)}
          onDiff={onDiff}
        />
        {t?.epic && <EpicSection t={t} />}
        <PagePins page="task" />
      </div>
      <div className="hidden peer-empty:block">
        <Empty>Nothing here now.</Empty>
      </div>
    </FlatBlocks.Provider>
  )
}

// A worktree's diff; its reload and scope are drawn in `slot`, the column's head.
function DiffBody({ taskKey, tree, slot }: { taskKey: string; tree: string; slot: HTMLElement | null }) {
  const d = useTreeDiff(taskKey, tree)
  return (
    <div className="flex min-w-0 flex-col p-3 font-sans">
      {slot && createPortal(<DiffScope d={d} />, slot)}
      <DiffCard d={d} stepped />
    </div>
  )
}

const step = (d: 1 | -1) => () => {
  const pane = document.querySelector<HTMLElement>('[data-desk-detail]')
  if (!pane || !stepFile(pane, d)) edge(document.activeElement)
}

const FILE_KEYS: ColumnKey[] = [
  { letter: ',', cap: ', .', label: 'file', hint: true, run: step(-1) },
  { letter: '.', label: 'next file', run: step(1) },
]

// The research chat's launch in the task's head, opened by its button once the menu gave the focus back; an open chat
// has its actions among the planner's.
function useChatAct(t: TaskRow | undefined): DeskAct[] {
  const { reason } = useAvailable('tasks')
  if (!t || t.chat || !(t.can['task-chat'] || t.planner)) return []
  const press = () => {
    const button = document.querySelector<HTMLElement>('[data-task-chat] button')
    if (button) pressControl(button)
  }
  return [
    {
      label: 'Research chat',
      icon: <MessageSquareText className={i} />,
      disabled: t.planner ? PLANNER_RUNS : reason,
      onSelect: () => void requestAnimationFrame(press),
    },
  ]
}

// patrol answers an unknown key with an empty detail.
const holdsNothing = (d: TaskDetail) =>
  !d.card && ![d.files, d.journal, d.trees, d.parts, d.items, d.asks].some(list => list?.length)

const ACTIVITY_ANCHOR = /^(t-activity|(event|run|said|step|message)-)/

type Old = { taskKey: string; tab?: string; sub?: string; level?: string; anchor: string }

// Where an older address of the task leads: a renamed tab, the parts' page, a diff of a part, an anchor of the page
// without columns. Undefined for an address of a column, null while `read` is off and the answer needs the detail.
function movedTo({ taskKey, tab, sub, level, anchor }: Old, chains: Chain[], asked: boolean, read: boolean) {
  const at = (...rest: string[]) => href('task', taskKey, ...rest)
  if (!tab) {
    if (!anchor) return undefined
    return `${at(ACTIVITY_ANCHOR.test(anchor) && !asked ? ACTIVITY : NOW)}#${anchor}`
  }
  if (tab === PARTS) return at()
  if (tab === PART) return anchor === 'part-diff' && sub && level !== DIFF_LEVEL ? at(PART, sub, DIFF_LEVEL) : undefined
  if ((RENAMED[tab] ?? tab) !== CHANGES) return RENAMED[tab] ? at(RENAMED[tab], ...(sub ? [sub] : [])) : undefined
  const trees = chains.filter(c => c.tree && treeId(c.tree))
  const c = trees.find(x => x.tree && treeId(x.tree) === sub) ?? (read ? trees[0] : undefined)
  if (!c?.tree) return read ? at(NOW) : null
  if (c.part) return diffHref(taskKey, c.part)
  const tree = treeId(c.tree)
  return tab === CHANGES && tree === sub ? undefined : at(CHANGES, tree)
}

// A task, its part or another of its rows and the part's diff as columns under the Tasks hero; `route` is what follows
// `task/`.
export function TaskColumns({ route }: { route: string[] }) {
  const [taskKey, tab, sub, level] = route
  const here = useRoute().slice(1)
  const b = useBoard()
  const { gone } = useHealth()
  const anchor = useAnchor()
  const fold = useFoldKey()
  const { detail, err, reload } = useTaskDetail(taskKey)
  const [allDone, setAllDone] = usePersistent('task:done', false)
  // The part's open step form; `entered` once the address was at the part.
  const [acting, setActing] = useState<{ part: number; act: StepAct; entered?: boolean }>()
  const [partSlot, setPartSlot] = useState<HTMLElement | null>(null)
  const [diffSlot, setDiffSlot] = useState<HTMLElement | null>(null)
  const t = findTask(b, taskKey)
  const card = b?.tasks.find(x => x.key === taskKey)
  const parts = detail?.parts ?? card?.parts ?? []
  const read = !!detail || !!err
  const chains = chainsOf(b, t, taskKey, detail, parts)
  const treeOf = (p: ItemView) => {
    const tree = chains.find(c => c.part?.id === p.id)?.tree
    return tree && treeId(tree)
  }
  const { total, unseen } = useActivityCount(t, taskKey, detail)
  const plannerActs = usePlannerActs(t, taskKey)
  const chatActs = useChatAct(t)

  const taskId = 'task:' + taskKey
  const told =
    !tab || tab === PARTS ? undefined : [tab, sub].slice(0, tab === PART || tab === CHANGES ? 2 : 1).join(':')
  const { picks, pick, hold } = useColumnPicks({ [taskId]: told })

  const asked = !!b?.moves?.some(m => m.task === taskKey && 'message-' + m.id === anchor)
  // The anchor of a new address may be drawn before its route.
  const settled = here.join('\0') === route.join('\0')
  const to = settled ? movedTo({ taskKey, tab, sub, level, anchor }, chains, asked, read) : undefined
  const lead = useEffectEvent((next: string) => {
    if (tab === PARTS && parts.length) pick(taskId, partKey(parts[0]))
    location.replace(next)
  })
  useEffect(() => {
    if (to) lead(to)
  }, [to])

  const shared = { home: TASKS, picks, onPick: pick, onShow: hold, onGo: goColumn, keys: !gone }
  const own = { id: taskId, name: taskKey, title: taskKey, href: href('task', taskKey), rem: TASK_REM }
  const failed = err && <Failed reload={reload}>{err}</Failed>
  if (!t && !card && (!detail || holdsNothing(detail))) {
    const none = detail || (err && BAD_KEY.test(err)) ? <Empty>No such task.</Empty> : failed || <Skeleton />
    return <Columns {...shared} at={0} columns={[{ ...own, body: none }]} />
  }

  const closed = parts.filter(p => !partOpen(p))
  const kept = told ?? picks[taskId]
  const listed = [...parts.filter(partOpen), ...(allDone ? closed : closed.filter(p => partKey(p) === kept))]
  const waits = waitCount(b, { t, taskKey, detail, parts })
  const nFiles = listedFiles(detail).length + openProposals(detail).length
  const rows: ColumnRow[] = [
    {
      key: NOW,
      title: 'now',
      href: href('task', taskKey, NOW),
      head: <Group title="Task" />,
      line: (
        <Line
          title="now"
          tone={waits ? 'you' : 'idle'}
          end={waits > 0 && <ToneText tone="you">{`${waits} ${waits === 1 ? 'waits' : 'wait'} for you`}</ToneText>}
        />
      ),
    },
    {
      key: ACTIVITY,
      title: 'activity',
      href: href('task', taskKey, ACTIVITY),
      line: (
        <Line
          title="activity"
          end={
            <>
              {unseen > 0 && <ToneText tone="accent">{unseen} new · </ToneText>}
              {total || undefined}
            </>
          }
        />
      ),
    },
    {
      key: FILES,
      title: 'files',
      href: href('task', taskKey, FILES),
      line: <Line title="files" end={nFiles || undefined} />,
    },
    ...chains.flatMap(({ part, tree }): ColumnRow[] => {
      const id = !part && tree && treeId(tree)
      if (!id) return []
      return [
        {
          key: changesKey(id),
          title: 'changes',
          href: href('task', taskKey, CHANGES, id),
          line: <Line title="changes" mute={tree.repo} />,
        },
      ]
    }),
    ...listed.map((p, n): ColumnRow => ({
      key: partKey(p),
      title: partLabel(p),
      href: partTo(taskKey, p),
      head: n === 0 && <Group line title={`Parts ${parts.length}`} />,
      line: (
        <Line title={partLabel(p)} tone={partTone(p)} end={<ToneText tone={partTone(p)}>{partWords(p, b)}</ToneText>} />
      ),
    })),
  ]
  if (closed.length) {
    const label = `${allDone ? 'Hide' : 'Show'} done ${closed.length}`
    rows.push({
      key: DONE,
      title: label,
      href: href('task', taskKey),
      head: !listed.length && <Group line title={`Parts ${parts.length}`} />,
      line: <span className="flex h-7 items-center px-3 text-mute">{label}</span>,
      away: () => setAllDone(!allDone),
    })
  }

  const row = told ?? (rows.find(r => r.key === picks[taskId]) ?? rows[0]).key
  const picked = parts.find(p => partKey(p) === row)

  // A form left behind would take the focus again when its part is drawn next.
  if (acting) {
    const inPart = tab === PART && sub === String(acting.part) && level !== DIFF_LEVEL
    if (picked?.id !== acting.part || (acting.entered && !inPart)) setActing(undefined)
    else if (inPart && !acting.entered) setActing({ ...acting, entered: true })
  }

  const openDiff = (p: ItemView) => (treeOf(p) ? goColumn(diffHref(taskKey, p)) : noTree(p))
  const diffKey = (p: ItemView, hint = false): ColumnKey => ({
    letter: 'd',
    label: 'diff',
    hint,
    run: () => openDiff(p),
  })
  const onAct = (p: ItemView, act: StepAct | null) => {
    setActing(act ? { part: p.id, act } : undefined)
    if (act) return
    // The closed form leaves the focus on the page.
    requestAnimationFrame(() => {
      if (document.activeElement === document.body)
        document.querySelector<HTMLElement>('[data-desk-detail]')?.focus({ preventScroll: true })
    })
  }
  const actsOf = (p: ItemView): DeskAct[] => [
    ...partActs(p).map((act): DeskAct => ({
      label: act.label,
      tone: act.tone,
      sends: true,
      onSelect: () => onAct(p, act),
    })),
    ...(p.mr ? [{ label: 'Open the MR', icon: <ExternalLink className={i} />, href: p.mr }] : []),
  ]
  // The part's actions, then the task's.
  const bothActs = (p: ItemView): DeskAct[] => [
    ...actsOf(p),
    ...taskActs.map(a => (BARE_ACTS.has(a.label) ? { ...a, label: `${a.label} ${taskKey}` } : a)),
  ]
  const epic = t?.in_epic
  const epicTo = epic && (epic.led ? href('task', epic.key) : epic.url)
  const taskActs: DeskAct[] = [
    ...itemsOf(plannerActs, ['task', ...[taskKey, tab, sub, level].filter(x => x !== undefined)], []),
    ...chatActs,
    ...(epic && epicTo ? [{ label: `Open ${epic.key}`, icon: <Layers className={i} />, href: epicTo }] : []),
  ]

  const task: Column = {
    ...own,
    head: <TaskHead t={t} taskKey={taskKey} parts={parts} detail={detail} />,
    rows,
    body: failed,
    keys: [...(picked ? [diffKey(picked)] : []), fold],
    acts: picked ? bothActs(picked) : taskActs,
    loading: !read,
  }

  const common = { t, taskKey, detail, parts, reload }
  const plain = { keys: [fold], acts: taskActs, actsOf: taskKey }

  const diffColumn = (id: string, name: string, address: string, tree: string | undefined, none: string): Column => ({
    ...plain,
    id,
    name: 'diff',
    title: 'diff',
    href: address,
    head: (
      <Title meta={name} slot={setDiffSlot}>
        diff
      </Title>
    ),
    body: tree ? <DiffBody key={tree} taskKey={taskKey} tree={tree} slot={diffSlot} /> : <Empty>{none}</Empty>,
    main: DIFF_MAIN,
    keys: [...(tree ? FILE_KEYS : []), fold],
  })

  const partColumn = (p: ItemView | undefined): Column => {
    const base = { ...plain, id: 'part:' + taskKey, main: PART_MAIN, deeper: DIFF_BUTTON }
    if (!p) {
      const none = detail ? <Empty>{`No part #${sub} in ${taskKey}.`}</Empty> : failed || <Skeleton />
      return { ...base, name: 'part', title: '#' + sub, href: href('task', taskKey, PART, sub ?? ''), body: none }
    }
    return {
      ...base,
      name: partLabel(p),
      title: partLabel(p),
      href: partTo(taskKey, p),
      head: <div ref={setPartSlot} className="px-3 py-2 font-sans" />,
      body: (
        <DiffCap.Provider value={recordKey('d')}>
          <PartColumn
            key={p.id}
            taskKey={taskKey}
            part={p}
            parts={parts}
            detail={detail}
            slot={partSlot}
            acting={acting?.part === p.id ? acting.act : null}
            onAct={act => onAct(p, act)}
            onDiff={() => void openDiff(p)}
            onSent={reload}
          />
        </DiffCap.Provider>
      ),
      keys: [diffKey(p, !!treeOf(p)), fold],
      acts: bothActs(p),
      actsOf: partLabel(p),
    }
  }

  const content = (): Column => {
    if (row.startsWith('part:')) return partColumn(picked)
    if (row === DONE) {
      const hint = <Empty>Enter shows or hides the done parts.</Empty>
      return { ...plain, id: DONE, name: 'done', title: 'done', href: '', body: hint }
    }
    if (row === ACTIVITY)
      return {
        ...plain,
        id: ACTIVITY,
        name: 'activity',
        title: 'activity',
        href: href('task', taskKey, ACTIVITY),
        head: <Title meta={total || undefined}>Activity</Title>,
        body: (
          <div className="font-sans">
            <Activity bare t={t} taskKey={taskKey} detail={detail} />
          </div>
        ),
        main: [],
      }
    if (row === FILES)
      return {
        ...plain,
        id: FILES,
        name: 'files',
        title: 'files',
        href: href('task', taskKey, FILES),
        head: <Title meta={nFiles || undefined}>Files</Title>,
        body: (
          <div className="p-3 font-sans">
            <FilesWide
              taskKey={taskKey}
              summary={t?.summary}
              detail={detail}
              sel={tab === FILES ? sub : undefined}
              failed={!!err}
            />
          </div>
        ),
        main: FILES_MAIN,
      }
    if (row.startsWith(CHANGES)) {
      const tree = row.slice(CHANGES.length + 1)
      const c = chains.find(x => x.tree && treeId(x.tree) === tree)
      const address = href('task', taskKey, CHANGES, tree)
      if (!c) return { ...plain, id: CHANGES, name: 'diff', title: 'diff', href: address, body: <Skeleton /> }
      return { ...diffColumn(CHANGES, c.repo, address, tree, ''), alone: told !== undefined }
    }
    return {
      ...plain,
      id: NOW,
      name: 'now',
      title: 'now',
      href: href('task', taskKey, NOW),
      body: (
        <NowBody
          {...common}
          onDiff={tree => {
            const part = chains.find(c => c.tree && treeId(c.tree) === tree)?.part
            goColumn(part ? diffHref(taskKey, part) : href('task', taskKey, CHANGES, tree))
          }}
        />
      ),
      main: NOW_MAIN,
    }
  }

  const columns = [task, content()]
  let at = told ? 1 : 0
  if (picked && tab === PART && level === DIFF_LEVEL) {
    const name = partLabel(picked)
    const tree = treeOf(picked)
    const diff = diffColumn('diff:' + taskKey, name, diffHref(taskKey, picked), tree, noTree(picked))
    columns.push({ ...diff, ...(!tree && !read && { body: <Skeleton /> }), alone: true })
    at = 2
  }
  return <Columns {...shared} columns={columns} at={at} />
}
