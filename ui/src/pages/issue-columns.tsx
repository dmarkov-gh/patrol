import type { ReactNode } from 'react'

import { ClipboardList, Infinity as AutoIcon, LayoutGrid } from 'lucide-react'
import { useEffect, useEffectEvent, useState } from 'react'

import { useAnchorFlash } from '../app/hooks'
import { itemsOf } from '../app/page-acts'
import { isUserMessage } from '../features/bus'
import {
  Approvals,
  busLines as BusLines,
  canAccept,
  diffRev,
  hasDiff,
  IssueColumnHead,
  IssueDiff,
  issueMove,
  IssueNow,
  keepIssuePick,
  LiveRun,
  openFilesOf,
  useFullIssue,
  useIssueActions,
  useIssueBus,
  useIssueTalk,
  useTakeAsk,
} from '../features/issues'
import { run as send } from '../lib/api'
import { approvalsOf, commentAsked } from '../lib/board'
import { actKey, type StepAct } from '../lib/cards'
import { goHash, href, useAnchor, useRoute } from '../lib/route'
import { useHealth, useLoadedBoard, useNow } from '../lib/store'
import { ToneText } from '../rows/parts'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey, type DeskAct } from '../ui/desk'
import { Age } from '../ui/marks'
import { goBack } from '../ui/page-head'
import { Empty, FlatBlocks } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { Viewer } from '../ui/viewer'
import {
  dotted,
  Failed,
  FILE_KEYS,
  focusColumn,
  goColumn,
  Group,
  Line,
  Loading,
  mainOf,
  noReport,
  runKey,
  runMeta,
  runName,
  runRows,
  runs,
  RunSession,
  stepKey,
  stepRow,
  stepsOf,
  Title,
  turnOf,
  useFoldKey,
  useStopKey,
} from './columns-parts'
import { textAnchor } from './leader/item-texts'
import { StepNote } from './leader/step-actions'
import { planOfIssue } from './plan-mark'
import { closed } from './steward/shared'
import { ACTIVITY, DIFF_LEVEL, NOW } from './task/tabs'

import type { ItemView, StepHead } from '../api/tracker'
import type { Attachment, Board, IssueRow } from '../lib/types'

const ISSUE_REM = 28
const RUNS_REM = 26
const ISSUES = { label: 'Issues', href: href('issues') }
const BUS = 'bus'
const APPROVALS = 'approvals'
const TEXT = 'text'
const STEP = 'step'
const VIEW = 'view'

// The question's own answers come before the author line's button.
const NOW_MAIN = [
  ...mainOf('steward-move [data-ask]'),
  ...mainOf('steward-move'),
  ...mainOf('issue-files'),
  '[id^="message-"] button',
  '[data-live-run] a',
]
const DIFF_MAIN = ['[data-diff-head]']

const i14 = 'size-3.5'

type TextId = 'filed' | 'groom' | 'result'
const TEXTS: TextId[] = ['filed', 'groom', 'result']
const TEXT_NAMES: Record<TextId, string> = { filed: 'Filed', groom: 'Groom', result: 'Patch note' }

const textKey = (id: string) => 'text:' + id

// How many things of the issue wait for the user, all of them in its `now`.
function waitCount(b: Board, i: IssueRow) {
  const { asking, stopped, stepAsks } = issueMove(b, i)
  const messages = (b.moves ?? []).filter(m => isUserMessage(m.kind) && m.item_kind === 'issue' && m.item === i.id)
  return Number(asking) + Number(stopped) + stepAsks.length + openFilesOf(b, i).length + messages.length
}

type Talk = ReturnType<typeof useIssueTalk>

function NowBody({ i, talk, ready }: { i: IssueRow; talk: Talk; ready: boolean }) {
  // A message flashes its own anchor.
  const message = useAnchor().startsWith('message-')
  useAnchorFlash(undefined, ready && !message)
  return (
    <FlatBlocks.Provider value>
      <div className="peer flex min-w-0 flex-col gap-3 p-3 font-sans empty:hidden">
        <IssueNow i={i} talk={talk} />
      </div>
      <div className="hidden peer-empty:block">
        <Empty>Nothing here now.</Empty>
      </div>
    </FlatBlocks.Provider>
  )
}

function ActivityBody({ talk }: { talk: Talk }) {
  useAnchorFlash(undefined, talk.settled)
  return (
    <div className="flex min-w-0 flex-col font-sans">
      {talk.composer}
      {talk.loading && <Loading label={talk.loading} />}
      {talk.error && <p className="px-3 py-2.5 text-body text-fail">{talk.error}</p>}
      <ol className="flex flex-col gap-4 px-3 py-2.5 empty:hidden">{talk.rows}</ol>
      {talk.more}
      {!talk.count && !talk.loading && <Empty compact>Nothing yet.</Empty>}
    </div>
  )
}

// One row of the banter alone; `none` stands for a row there is not.
function RowBody({ talk, row, none }: { talk: Talk; row: ReactNode; none: string }) {
  if (row) return <ol className="flex flex-col gap-4 p-3 font-sans">{row}</ol>
  if (talk.loading) return <Loading label={talk.loading} />
  if (talk.error) return <p className="px-3 py-2.5 font-sans text-body text-fail">{talk.error}</p>
  return <Empty>{none}</Empty>
}

function RunBody({ i, s, full, talk }: { i: IssueRow; s: StepHead; full?: ItemView; talk: Talk }) {
  return (
    <>
      {!talk.run && <p className="px-3 pt-2 text-12h break-words text-mute">{runMeta(s)}</p>}
      <RowBody talk={talk} row={talk.run} none={noReport(s)} />
      <RunSession session={full?.steps?.find(x => x.id === s.id)?.session} />
      {!s.ended && (
        <div className="px-3 pb-3 font-sans empty:hidden">
          <LiveRun i={i} long />
        </div>
      )}
    </>
  )
}

type Old = { id: string; tab?: string; sub?: string; anchor: string }

const IN_NOW = /^(steward-move|issue-files|steward-related)$/
const WHOLE: Record<string, string | undefined> = {
  'issue-diff': DIFF_LEVEL,
  'issue-approvals': APPROVALS,
  'issue-bus': BUS,
  'steward-timeline': ACTIVITY,
}

// Where an older address of the issue leads: its file, or an anchor of the page without columns. Undefined for an
// address of a column, null while the answer needs the issue.
function movedTo({ id, tab, sub, anchor }: Old, trail: StepHead[] | undefined, waiting: boolean) {
  const at = (...rest: string[]) => href('issues', 'issue', id, ...rest)
  if (tab === VIEW) return sub ? at(ACTIVITY, VIEW, sub) : at()
  if (tab || !anchor) return undefined
  const whole = WHOLE[anchor]
  if (whole) return at(whole)
  if (IN_NOW.test(anchor) || waiting) return `${at(NOW)}#${anchor}`
  const text = TEXTS.find(t => textAnchor(t) === anchor)
  if (text) return at(TEXT, text)
  const step = /^step-(\d+)$/.exec(anchor)
  if (step) {
    if (!trail) return null
    const run = trail.find(s => s.id === Number(step[1]))
    if (run) return at(STEP, run.step, step[1])
  }
  return `${at(ACTIVITY)}#${anchor}`
}

// An issue, what it asks, its activity, diff, bus, approvals, texts and the runs of its steps as columns under the
// Issues hero; `route` is what follows `issues/issue/`.
export function IssueColumns({ route }: { route: string[] }) {
  const [id, tab, sub, level] = route
  const here = useRoute().slice(2)
  const b = useLoadedBoard()
  const { gone } = useHealth()
  const anchor = useAnchor()
  const now = useNow(5000) / 1000
  const fold = useFoldKey()
  const num = /^\d+$/.test(id) ? Number(id) : undefined
  const base = b.steward.issues.find(x => x.id === num)
  const full = useFullIssue(base, num)
  const i = full.issue
  const onIssue = (...rest: string[]) => href('issues', 'issue', id, ...rest)

  const issueId = 'issue:' + id
  let told: string | undefined
  if (tab === TEXT && sub) told = textKey(sub)
  else if (tab === STEP && sub) told = stepKey(sub)
  else if (tab && [NOW, ACTIVITY, DIFF_LEVEL, BUS, APPROVALS].includes(tab)) told = tab
  const runsId = (step: string) => `runs:${id}:${step}`
  const inStep = tab === STEP ? sub : undefined
  const { picks, pick, hold } = useColumnPicks({
    [issueId]: told,
    ...(inStep && { [runsId(inStep)]: level && runKey(level) }),
  })

  const steps = stepsOf(i?.flow?.trail)
  // The run the address names, else the picked one, the newest until one is.
  const runOf = (name: string) => {
    const all = steps.get(name) ?? []
    if (level) return all.find(s => String(s.id) === level)
    return all.find(s => runKey(s.id) === picks[runsId(name)]) ?? all.at(-1)
  }
  // The run `now` opens stands right after it.
  const fromNow = tab === NOW && sub === 'run' && !!level
  const nowRun = fromNow ? i?.flow?.trail?.find(s => String(s.id) === level) : undefined
  const shownRun = nowRun ?? (inStep ? runOf(inStep) : undefined)

  const talk = useIssueTalk(full, undefined, shownRun?.id)
  const bus = useIssueBus(num ?? 0)

  const keep = useEffectEvent(() => num !== undefined && keepIssuePick(b, num))
  useEffect(() => {
    keep()
  }, [num, base?.state, base?.flow?.state])

  const waiting = !!b.moves?.some(m => m.item === num && 'message-' + m.id === anchor)
  // The anchor of a new address may be drawn before its route.
  const settled = here.join('\0') === route.join('\0')
  const known = i?.flow?.trail ?? (full.pending ? undefined : [])
  const to = settled ? movedTo({ id, tab, sub, anchor }, known, waiting) : undefined
  useEffect(() => {
    if (to) location.replace(to)
  }, [to])

  const [diffSlot, setDiffSlot] = useState<HTMLElement | null>(null)
  const [acting, setActing] = useState<StepAct>()
  const move = i && issueMove(b, i)
  const mine = useTakeAsk(i)
  const buttons = useIssueActions(i, !!i && !!move && canAccept(i, move), setActing, true)
  const stops = i && buttons.some(a => a.cmd === 'item-stop')
  const stop = useStopKey(
    i?.id,
    stops ? { label: 'Stop', run: () => void send('item-stop', { item: i.id }) } : undefined,
  )

  const shared = { home: ISSUES, picks, onPick: pick, onShow: hold, onGo: goColumn, keys: !gone, widens: true }
  const own = { id: issueId, name: '#' + id, title: '#' + id, href: onIssue(), rem: ISSUE_REM }
  const failed = full.err && <Failed reload={full.retry}>{full.err}</Failed>
  if (!i || !move) {
    const none = full.missing ? <Empty>{`No issue #${id}.`}</Empty> : failed || <Skeleton />
    return <Columns {...shared} at={0} columns={[{ ...own, body: none }]} />
  }

  const plan = planOfIssue(i)
  const changes = hasDiff(i, move)
  const waits = waitCount(b, i)
  const approvals = approvalsOf(i).length
  const queued = bus.data?.filter(l => l.state === 'queued').length

  const texts = [
    { id: 'filed' as const, name: TEXT_NAMES.filed, at: i.at, there: true },
    {
      id: 'groom' as const,
      name: `Groom v${talk.groom?.version}`,
      at: talk.groom?.at,
      there: !!talk.groom,
    },
    { id: 'result' as const, name: TEXT_NAMES.result, at: talk.result?.at, there: !!talk.result },
  ].filter(t => t.there)

  const rows: ColumnRow[] = [
    {
      key: NOW,
      title: NOW,
      href: onIssue(NOW),
      head: <Group title="Issue" />,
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
      title: ACTIVITY,
      href: onIssue(ACTIVITY),
      line: (
        <Line
          title="activity"
          cap={recordKey('v')}
          tone={commentAsked(i) ? 'you' : undefined}
          end={commentAsked(i) ? <ToneText tone="you">asks you</ToneText> : talk.count || undefined}
        />
      ),
    },
    ...(changes
      ? [
          {
            key: DIFF_LEVEL,
            title: 'diff',
            href: onIssue(DIFF_LEVEL),
            line: <Line title="diff" cap={recordKey('d')} />,
          },
        ]
      : []),
    ...(bus.data?.length
      ? [
          {
            key: BUS,
            title: 'bus',
            href: onIssue(BUS),
            line: <Line title="bus" end={dotted([String(bus.data.length), !!queued && `${queued} queued`])} />,
          },
        ]
      : []),
    ...(approvals
      ? [
          {
            key: APPROVALS,
            title: 'approvals',
            href: onIssue(APPROVALS),
            line: <Line title="approvals" end={approvals} />,
          },
        ]
      : []),
    ...texts.map((t, n): ColumnRow => ({
      key: textKey(t.id),
      title: t.name,
      href: onIssue(TEXT, t.id),
      head: n === 0 && <Group line title="Texts" />,
      line: <Line title={t.name} end={!!t.at && <Age epoch={t.at} />} />,
    })),
    ...[...steps].map(([name, all], n) => ({
      ...stepRow(name, all, onIssue(STEP, name), move.asking && all.some(s => s.id === i.ask?.step)),
      head: n === 0 && <Group line title="Steps" />,
    })),
  ]

  const toActivity = () => goColumn(onIssue(ACTIVITY))
  const keysOf = (...more: ColumnKey[]): ColumnKey[] => [
    ...more,
    { letter: 'v', label: 'activity', run: toActivity },
    { letter: 'd', label: 'diff', run: () => (changes ? goColumn(onIssue(DIFF_LEVEL)) : 'No changes yet') },
    { letter: 'i', label: 'I’ll answer', run: () => mine.why ?? void mine.take() },
    { letter: 'g', label: 'plan', run: () => (plan ? goHash(plan.href) : 'No plan holds this issue') },
    stop,
    fold,
  ]

  // The chat a button opens hangs from it, so its item goes to the column that draws it.
  const atHead = (a: DeskAct): DeskAct =>
    a.opens && a.onSelect
      ? {
          ...a,
          onSelect: () => {
            if (tab) goColumn(own.href)
            a.onSelect?.()
          },
        }
      : a
  const acts: DeskAct[] = [
    ...itemsOf(buttons, ['issues', 'issue', ...route], []).map(atHead),
    ...(!closed(i) && i.flow?.run
      ? [{ label: 'Auto', icon: <AutoIcon className={i14} />, cmd: 'item-auto' as const, args: { item: i.id } }]
      : []),
    ...(plan ? [{ label: 'Open the plan', icon: <ClipboardList className={i14} />, href: plan.href }] : []),
    ...(i.task ? [{ label: 'Open the task', icon: <LayoutGrid className={i14} />, href: href('task', i.task) }] : []),
  ]
  const plain = { keys: keysOf(), acts, actsOf: '#' + id }

  const issue: Column = {
    ...own,
    ...plain,
    head: <IssueColumnHead i={i} now={now} acts={buttons} />,
    rows,
    body: failed,
    loading: full.pending || !talk.settled,
  }

  const loadingSteps = <Loading label="Loading the steps" />
  const runColumn = (all: StepHead[], s: StepHead, to: string): Column => ({
    ...plain,
    id: 'run:' + id,
    name: 'run',
    main: [],
    href: to,
    title: runName(all, s),
    head: <Title meta={dotted([s.step, ...turnOf(s)])}>{runName(all, s)}</Title>,
    body: <RunBody key={s.id} i={i} s={s} full={i.flow && 'steps' in i.flow ? i.flow : undefined} talk={talk} />,
  })
  const runColumns = (name: string): Column[] => {
    const all = steps.get(name) ?? []
    const list: Column = {
      ...plain,
      id: runsId(name),
      name,
      title: name,
      href: onIssue(STEP, name),
      rem: RUNS_REM,
      head: <Title meta={runs(all.length)}>{name}</Title>,
      rows: runRows(all, run => onIssue(STEP, name, run)),
      body: !all.length && (full.pending ? loadingSteps : <Empty>{`No ${name} step ran.`}</Empty>),
    }
    if (inStep === undefined) return [list]
    const content = {
      ...plain,
      id: 'run:' + id,
      name: 'run',
      main: [],
      href: onIssue(STEP, name, level ?? String(shownRun?.id)),
    }
    if (shownRun) return [list, runColumn(all, shownRun, content.href)]
    if (!level) return [list]
    const none = full.pending ? loadingSteps : <Empty>{`No run ${level} of ${name}.`}</Empty>
    return [list, { ...content, title: 'run', body: none }]
  }

  const content = (key: string, title: string, over: Partial<Column>): Column => ({
    ...plain,
    id: key,
    name: title,
    title,
    href: onIssue(...key.split(':')),
    main: [],
    ...over,
  })

  const opened = (): Column[] => {
    const row = told ?? (rows.find(r => r.key === picks[issueId]) ?? rows[0]).key
    const name = row.startsWith('step:') ? row.slice('step:'.length) : undefined
    if (name !== undefined) return runColumns(name)
    const text = TEXTS.find(t => textKey(t) === row)
    if (text) {
      const label = texts.find(t => t.id === text)?.name ?? TEXT_NAMES[text]
      const none = `No ${TEXT_NAMES[text]} text yet.`
      return [content(row, label, { body: <RowBody talk={talk} row={talk.texts[text]} none={none} /> })]
    }
    if (row === ACTIVITY)
      return [
        content(ACTIVITY, 'activity', {
          head: <Title meta={talk.count || undefined}>Activity</Title>,
          body: <ActivityBody talk={talk} />,
        }),
      ]
    if (row === DIFF_LEVEL)
      return [
        content(DIFF_LEVEL, 'diff', {
          head: (
            <Title meta={i.note ? 'landed ' + i.note.slice(0, 8) : i.flow?.lane} slot={setDiffSlot}>
              diff
            </Title>
          ),
          body: changes ? (
            <div className="p-3 font-sans">
              <IssueDiff bare stepped slot={diffSlot} id={i.id} landed={i.note} rev={diffRev(b, i)} />
            </div>
          ) : (
            <Empty>No changes yet.</Empty>
          ),
          main: DIFF_MAIN,
          keys: keysOf(...FILE_KEYS),
          alone: told !== undefined,
        }),
      ]
    if (row === BUS)
      return [
        content(BUS, 'bus', {
          body: (
            <FlatBlocks.Provider value>
              <div className="font-sans">
                {bus.data || bus.err ? <BusLines {...bus} /> : <Loading label="Loading the bus" />}
              </div>
              {bus.data?.length === 0 && <Empty>Nothing on the bus.</Empty>}
            </FlatBlocks.Provider>
          ),
        }),
      ]
    if (row === APPROVALS)
      return [
        content(APPROVALS, 'approvals', {
          body: approvals ? (
            <FlatBlocks.Provider value>
              <div className="font-sans">
                <Approvals i={i} />
              </div>
            </FlatBlocks.Provider>
          ) : (
            <Empty>No approvals.</Empty>
          ),
        }),
      ]
    const now = content(NOW, 'now', {
      body: <NowBody i={i} talk={talk} ready={!full.pending} />,
      main: NOW_MAIN,
      deeper: '[data-live-run] a',
    })
    if (!fromNow) return [now]
    const to = onIssue(NOW, 'run', level)
    if (nowRun) return [now, runColumn(steps.get(nowRun.step) ?? [], nowRun, to)]
    const none = full.pending ? loadingSteps : <Empty>{`No run ${level}.`}</Empty>
    return [now, content('run:' + id, 'run', { href: to, body: none })]
  }

  const columns = [issue, ...opened()]
  let at = told ? 1 : 0
  if ((inStep && level) || fromNow) at = 2
  // The desk opens the run over its own `now` tab, so Esc from `now`'s run goes back to it.
  const onGo = (next: string, back?: boolean) => {
    if (back && fromNow && next === onIssue(NOW) && goBack(hash => hash === href('issues'))) return
    goColumn(next, back)
  }
  const note = acting && (
    <div data-issue-note className="px-3 py-2 font-sans">
      <StepNote
        key={actKey(acting)}
        act={acting}
        onClose={() => {
          setActing(undefined)
          focusColumn()
        }}
      />
    </div>
  )
  // The note of a picked action stands in the column that has the keys.
  if (note)
    columns[at] = {
      ...columns[at],
      head: (
        <>
          {columns[at].head}
          {note}
        </>
      ),
    }

  const files: Attachment[] = talk.first?.files ?? []
  const view = tab === ACTIVITY && sub === VIEW ? Number(level) : 0
  return (
    <>
      <Columns {...shared} onGo={onGo} columns={columns} at={at} />
      {talk.viewer}
      {view >= 1 && view <= files.length && (
        <Viewer
          items={files}
          n={view}
          onClose={() => location.replace(onIssue(ACTIVITY))}
          onStep={n => location.replace(onIssue(ACTIVITY, VIEW, String(n)))}
        />
      )}
    </>
  )
}
