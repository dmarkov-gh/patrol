import type { ReactNode } from 'react'

import { Infinity as AutoIcon } from 'lucide-react'
import { useEffect, useEffectEvent, useState } from 'react'

import { useAnchorFlash } from '../app/hooks'
import { itemsOf } from '../app/page-acts'
import {
  askOfReview,
  blockersOf,
  HALTS,
  isSettled,
  keepReviewPick,
  outcomeTexts,
  pickOf,
  ReviewColumnHead,
  ReviewDiff,
  reviewHeadActs,
  ReviewNow,
  talkTo,
  useFullCard,
  useReviewControls,
  useReviewTexts,
  useSeenDrawn,
} from '../features/reviews'
import { getReview, run as send } from '../lib/api'
import { actKey, type StepAct } from '../lib/cards'
import { usePoll } from '../lib/poll'
import { href, useAnchor, useRoute } from '../lib/route'
import { useHealth, useLoadedBoard, useNow } from '../lib/store'
import { Timeline } from '../live/timeline'
import { ToneText } from '../rows/parts'
import { Md } from '../ui/chat'
import { OutwardConfirm } from '../ui/cmd'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey, type DeskAct } from '../ui/desk'
import { Age } from '../ui/marks'
import { RecordLink, recordHref } from '../ui/record-link'
import { RecordPeek } from '../ui/record-links'
import { Empty, FlatBlocks } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { plural } from '../ui/text'
import {
  dotted,
  Failed,
  FILE_KEYS,
  focusColumn,
  goColumn,
  Group,
  Line,
  Loading,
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
import { mrRef, reviewCard } from './inspector/cards'
import { ItemTalk, useItemBanter } from './leader/item-feed'
import { textAnchor } from './leader/item-texts'
import { StepNote } from './leader/step-actions'
import { Findings, FindingsBar, focusFindings, useFindingPicks } from './review/findings'
import { ACTIVITY, DIFF_LEVEL, NOW } from './task/tabs'

import type { ItemView, Step, StepHead } from '../api/tracker'
import type { Act } from '../ui/menu'

const REVIEW_REM = 28
const RUNS_REM = 26
const REVIEWS = { label: 'Reviews', href: href('reviews') }
const FINDINGS = 'findings'
const EVENTS = 'events'
const TEXT = 'text'
const STEP = 'step'

// Approve is never the main one.
const NOW_MAIN = [
  '#review-move a[data-main-act]',
  '#review-move button[data-page-act]:not(.t-done, [data-outward^="Approve"], [aria-disabled])',
  '#review-unread button',
]
const FINDINGS_MAIN = ['[data-record-row]:has(input:not(:disabled))', '[data-record-row]']
const DIFF_MAIN = ['[data-diff-head]']

const TEXT_NAMES = {
  description: 'MR description',
  summary: 'Summary',
  posted: 'Posted',
  verdict: 'Verdict',
}
type TextId = keyof typeof TEXT_NAMES
const TEXTS: TextId[] = ['description', 'summary', 'posted', 'verdict']

const textKey = (id: string) => 'text:' + id

// Whether an anchor names a text of the kind, in any version.
const ofText = (id: TextId, anchor: string) => anchor === textAnchor(id) || anchor.startsWith(textAnchor(id) + '-v')

function FindingsBody({ ready, children }: { ready: boolean; children: ReactNode }) {
  useAnchorFlash(undefined, ready)
  return (
    <FlatBlocks.Provider value>
      <div className="font-sans">{children}</div>
    </FlatBlocks.Provider>
  )
}

function NowBody({ ready, children }: { ready: boolean; children: ReactNode }) {
  useAnchorFlash(undefined, ready)
  return (
    <FlatBlocks.Provider value>
      <div className="peer flex min-w-0 flex-col gap-3 p-3 font-sans empty:hidden">{children}</div>
      <div className="hidden peer-empty:block">
        <Empty>Nothing here now.</Empty>
      </div>
    </FlatBlocks.Provider>
  )
}

function ActivityBody({ ready, children }: { ready: boolean; children: ReactNode }) {
  useAnchorFlash(undefined, ready)
  return <div className="flex min-w-0 flex-col font-sans">{children}</div>
}

// `full` is the run with its report, once the review is read whole.
function RunBody({ s, full, pending }: { s: StepHead; full?: Step; pending: boolean }) {
  const report = full?.output.report
  return (
    <>
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 px-3 pt-2 text-12h text-mute">
        <span className="min-w-0 break-words">{runMeta(s)}</span>
        <Age epoch={s.started} className="text-time text-faint" />
        <RecordLink
          kind="step"
          id={s.id}
          bare
          href={recordHref('item_step', s.id)}
          card={<RecordPeek table="item_step" id={String(s.id)} />}
        />
      </div>
      {report && <Md className="max-w-[60rem] p-3 font-sans text-12h">{report}</Md>}
      {!report && (pending ? <Loading label="Loading the report" /> : <Empty>{noReport(s)}</Empty>)}
      <RunSession session={full?.session} />
    </>
  )
}

type Old = { id: string; tab?: string; anchor: string }
type Known = { trail?: StepHead[]; texts?: string[] }

const IN_NOW = /^review-(move|unread|replies)$/
const WHOLE: Record<string, string[] | undefined> = {
  'review-findings': [FINDINGS],
  'review-diff': [DIFF_LEVEL],
  'review-activity': [EVENTS],
  'review-talk': [ACTIVITY],
  'review-steps': [],
}

// Where an anchor of the page without columns leads: a finding's from any column, the others from the review itself.
// Undefined for an address of a column, null while the answer needs the review's steps or texts.
function movedTo({ id, tab, anchor }: Old, { trail, texts }: Known) {
  const at = (...rest: string[]) => href('reviews', id, ...rest)
  if (!anchor || tab === FINDINGS) return undefined
  if (anchor === 'review-findings') return at(FINDINGS)
  if (/^finding-\d+$/.test(anchor)) return `${at(FINDINGS)}#${anchor}`
  if (tab) return undefined
  const whole = WHOLE[anchor]
  if (whole) return at(...whole)
  if (IN_NOW.test(anchor)) return `${at(NOW)}#${anchor}`
  if (/^event-\d+$/.test(anchor)) return `${at(EVENTS)}#${anchor}`
  const text = TEXTS.find(t => ofText(t, anchor))
  if (text && !texts) return null
  if (text && (texts?.includes(anchor) || anchor === textAnchor(text))) return at(TEXT, text)
  const step = /^step-(\d+)$/.exec(anchor)
  if (step) {
    if (!trail) return null
    const run = trail.find(s => s.id === Number(step[1]))
    if (run) return at(STEP, run.step, step[1])
  }
  return `${at(ACTIVITY)}#${anchor}`
}

// What `x` stops among the review's actions, as on the desk.
function haltOf(acts: DeskAct[]) {
  const on = acts.filter(a => !a.disabled)
  const a = HALTS.map(id => on.find(x => x.cmd === id || x.label === id)).find(Boolean)
  if (!a) return undefined
  const run = () => {
    if (a.onSelect) a.onSelect()
    else if (a.cmd) void send(a.cmd, a.args)
  }
  return { label: a.label, confirm: a.confirm ?? a.label + '?', run }
}

const countOf = (c: ItemView) => Object.values(c.findings ?? {}).reduce((sum, n) => sum + n, 0)

// A review, what it asks, its findings, activity, diff, events, texts and the runs of its steps as columns under the
// Reviews hero; `route` is what follows `reviews/`.
export function ReviewColumns({ route }: { route: string[] }) {
  const [id, tab, sub, level] = route
  const here = useRoute().slice(1)
  const b = useLoadedBoard()
  const { gone } = useHealth()
  const anchor = useAnchor()
  const now = useNow(5000) / 1000
  const fold = useFoldKey()
  const num = /^\d+$/.test(id) ? Number(id) : undefined
  const base = reviewCard(b, id)
  const full = useFullCard(base, num)
  const c = full.card
  const polled = usePoll(
    c ? id : '',
    (key, signal) => (key ? getReview(key, signal) : Promise.resolve(undefined)),
    5000,
  )
  const data = polled.data ?? undefined
  const onReview = (...rest: string[]) => href('reviews', id, ...rest)

  const reviewId = 'review:' + id
  let told: string | undefined
  if (tab === TEXT && sub) told = textKey(sub)
  else if (tab === STEP && sub) told = stepKey(sub)
  else if (tab && [NOW, FINDINGS, ACTIVITY, DIFF_LEVEL, EVENTS].includes(tab)) told = tab
  const runsId = (step: string) => `runs:${id}:${step}`
  const inStep = tab === STEP ? sub : undefined
  const { picks, pick, hold } = useColumnPicks({
    [reviewId]: told,
    ...(inStep && { [runsId(inStep)]: level && runKey(level) }),
  })

  const steps = stepsOf(c?.trail)
  // The run the address names, else the picked one, the newest until one is.
  const runOf = (name: string) => {
    const all = steps.get(name) ?? []
    if (level) return all.find(s => String(s.id) === level)
    return all.find(s => runKey(s.id) === picks[runsId(name)]) ?? all.at(-1)
  }
  const shownRun = inStep ? runOf(inStep) : undefined

  const texts = useReviewTexts(c, data, false)
  const win = useItemBanter(c, texts.rows)
  const ask = askOfReview(c)
  const asked = pickOf(c)
  const reload = () => polled.reload()
  const chosen = useFindingPicks({ id, findings: data?.findings, ask: asked?.id, reload })
  const blockers = blockersOf(c, data)
  useSeenDrawn(c, true)

  const keep = useEffectEvent(() => num !== undefined && keepReviewPick(b, num))
  useEffect(() => {
    keep()
  }, [num, base?.state, base?.column])

  // The anchor of a new address may be drawn before its route.
  const settled = here.join('\0') === route.join('\0')
  const read = !full.pending && !texts.pending && (!!data || !!polled.err)
  const to = settled
    ? movedTo(
        { id, tab, anchor },
        {
          trail: c?.trail ?? (full.pending ? undefined : []),
          texts: read ? texts.links.map(l => l.anchor) : undefined,
        },
      )
    : undefined
  useEffect(() => {
    if (to) location.replace(to)
  }, [to])

  const [diffSlot, setDiffSlot] = useState<HTMLElement | null>(null)
  const [acting, setActing] = useState<StepAct>()
  const ctl = useReviewControls(c, data, undefined, setActing, false, { blockers })
  const url = data?.url || c?.mr || ''
  const buttons: Act[] = [...reviewHeadActs(c, url), ...ctl.actions].filter((a): a is Act => !!a)
  const own = itemsOf(buttons, ['reviews', ...route], [])
  const stop = useStopKey(c?.id, haltOf(own))

  const shared = { home: REVIEWS, picks, onPick: pick, onShow: hold, onGo: goColumn, keys: !gone, widens: true }
  const ref = c ? mrRef(c) : '#' + id
  const first = { id: reviewId, name: ref, title: ref, href: onReview(), rem: REVIEW_REM }
  const failed = full.err && <Failed reload={full.retry}>{full.err}</Failed>
  if (!c) {
    const none = full.missing ? <Empty>{`No review #${id}.`}</Empty> : failed || <Skeleton />
    return <Columns {...shared} at={0} columns={[{ ...first, body: none }]} />
  }

  const total = data ? data.findings.length : countOf(c)
  const activity = win.total + texts.rows.length
  const latest = texts.links.flatMap(l => {
    const kind = TEXTS.find(t => ofText(t, l.anchor))
    return kind ? [{ kind, name: l.label, row: texts.rows.find(r => r.anchor === l.anchor) }] : []
  })

  const rows: ColumnRow[] = [
    {
      key: NOW,
      title: NOW,
      href: onReview(NOW),
      head: <Group title="Review" />,
      line: (
        <Line title="now" tone={ask ? 'you' : 'idle'} end={ask && <ToneText tone="you">1 waits for you</ToneText>} />
      ),
    },
    {
      key: FINDINGS,
      title: FINDINGS,
      href: onReview(FINDINGS),
      line: (
        <Line
          title="findings"
          cap={recordKey('f')}
          end={dotted([blockers > 0 && plural(blockers, 'blocker'), total > 0 && String(total)])}
        />
      ),
    },
    {
      key: ACTIVITY,
      title: ACTIVITY,
      href: onReview(ACTIVITY),
      line: <Line title="activity" cap={recordKey('v')} end={activity || undefined} />,
    },
    {
      key: DIFF_LEVEL,
      title: 'diff',
      href: onReview(DIFF_LEVEL),
      line: <Line title="diff" cap={recordKey('d')} />,
    },
    { key: EVENTS, title: EVENTS, href: onReview(EVENTS), line: <Line title="events" /> },
    ...latest.map((t, n): ColumnRow => ({
      key: textKey(t.kind),
      title: t.name,
      href: onReview(TEXT, t.kind),
      head: n === 0 && <Group line title="Texts" />,
      line: <Line title={t.name} end={!!t.row && <Age epoch={t.row.ts} />} />,
    })),
    ...[...steps].map(([name, all], n) => ({
      ...stepRow(name, all, onReview(STEP, name), !!ask && all.some(s => s.id === ask.step)),
      head: n === 0 && <Group line title="Steps" />,
    })),
  ]

  const toFindings = () => {
    if (tab !== FINDINGS) return goColumn(onReview(FINDINGS))
    if (!focusFindings()) return data ? 'No findings' : 'The findings are loading'
  }
  const keysOf = (...more: ColumnKey[]): ColumnKey[] => [
    ...more,
    { letter: 'f', label: 'findings', run: toFindings },
    { letter: 'v', label: 'activity', run: () => goColumn(onReview(ACTIVITY)) },
    { letter: 'd', label: 'diff', run: () => goColumn(onReview(DIFF_LEVEL)) },
    stop,
    fold,
  ]

  // The chat a button opens hangs from it, so its item goes to the column that draws it.
  const atHead = (a: DeskAct): DeskAct =>
    a.opens && a.onSelect
      ? {
          ...a,
          onSelect: () => {
            if (tab) goColumn(first.href)
            a.onSelect?.()
          },
        }
      : a
  const acts: DeskAct[] = [
    ...own.map(atHead),
    ...(!isSettled(c) && c.run
      ? [{ label: 'Auto', icon: <AutoIcon className="size-3.5" />, cmd: 'item-auto' as const, args: { item: c.id } }]
      : []),
  ]
  const plain = { keys: keysOf(), acts, actsOf: ref }

  const review: Column = {
    ...first,
    ...plain,
    head: <ReviewColumnHead c={c} ctl={ctl} acts={buttons} now={now} />,
    rows,
    body: failed,
    loading: !read,
  }

  const loadingSteps = <Loading label="Loading the steps" />
  const runColumns = (name: string): Column[] => {
    const all = steps.get(name) ?? []
    const list: Column = {
      ...plain,
      id: runsId(name),
      name,
      title: name,
      href: onReview(STEP, name),
      rem: RUNS_REM,
      head: <Title meta={runs(all.length)}>{name}</Title>,
      rows: runRows(all, run => onReview(STEP, name, run)),
      body: !all.length && (full.pending ? loadingSteps : <Empty>{`No ${name} step ran.`}</Empty>),
    }
    if (inStep === undefined) return [list]
    const run = {
      ...plain,
      id: 'run:' + id,
      name: 'run',
      main: [],
      href: onReview(STEP, name, level ?? String(shownRun?.id)),
    }
    if (shownRun)
      return [
        list,
        {
          ...run,
          title: runName(all, shownRun),
          head: <Title meta={dotted([name, ...turnOf(shownRun)])}>{runName(all, shownRun)}</Title>,
          body: (
            <RunBody
              key={shownRun.id}
              s={shownRun}
              full={c.steps?.find(s => s.id === shownRun.id)}
              pending={full.pending}
            />
          ),
        },
      ]
    if (!level) return [list]
    const none = full.pending ? loadingSteps : <Empty>{`No run ${level} of ${name}.`}</Empty>
    return [list, { ...run, title: 'run', body: none }]
  }

  const content = (key: string, title: string, over: Partial<Column>): Column => ({
    ...plain,
    id: key,
    name: title,
    title,
    href: onReview(...key.split(':')),
    main: [],
    ...over,
  })

  const findings = () =>
    content(FINDINGS, 'findings', {
      marks: true,
      main: [...(/^finding-\d+$/.test(anchor) ? ['#' + anchor] : []), ...FINDINGS_MAIN],
      body: (
        <FindingsBody ready={!!data}>
          {polled.err && <Failed reload={reload}>{polled.err}</Failed>}
          {data ? (
            <Findings
              id={id}
              findings={data.findings}
              mr={url}
              sha={data.reviewed_sha}
              pick={!!asked}
              picks={chosen}
              reload={reload}
              cap={recordKey('f')}
            />
          ) : (
            <Skeleton failed={!!polled.err} />
          )}
        </FindingsBody>
      ),
      foot: asked && chosen.live > 0 && <FindingsBar picks={chosen} mr={url} />,
    })

  const opened = (): Column[] => {
    const row = told ?? (rows.find(r => r.key === picks[reviewId]) ?? rows[0]).key
    const name = row.startsWith('step:') ? row.slice('step:'.length) : undefined
    if (name !== undefined) return runColumns(name)
    const kind = TEXTS.find(t => textKey(t) === row)
    if (kind) {
      const text = latest.find(t => t.kind === kind)?.row
      const none = read ? <Empty>{`No ${TEXT_NAMES[kind]} yet.`}</Empty> : <Loading label="Loading the text" />
      const body = text ? <ol className="flex flex-col gap-4 p-3 font-sans">{text.node}</ol> : none
      return [content(row, TEXT_NAMES[kind], { body })]
    }
    if (row === FINDINGS) return [findings()]
    if (row === ACTIVITY)
      return [
        content(ACTIVITY, 'activity', {
          head: <Title meta={activity || undefined}>Activity</Title>,
          body: (
            <ActivityBody ready={read && win.ready}>
              <ItemTalk
                bare
                item={c}
                id="review-talk"
                to={talkTo(b, c)}
                pending={full.pending || texts.pending}
                texts={texts.rows}
                win={win}
              />
            </ActivityBody>
          ),
        }),
      ]
    if (row === DIFF_LEVEL) {
      const rev = data?.reviewed_sha || c.sha
      return [
        content(DIFF_LEVEL, 'diff', {
          head: (
            <Title meta={dotted([ref, !!rev && 'reviewed ' + rev.slice(0, 8)])} slot={setDiffSlot}>
              diff
            </Title>
          ),
          body: (
            <div className="p-3 font-sans">
              <ReviewDiff bare slot={diffSlot} id={c.id} rev={rev} />
            </div>
          ),
          main: DIFF_MAIN,
          keys: keysOf(...FILE_KEYS),
          alone: told !== undefined,
        }),
      ]
    }
    if (row === EVENTS)
      return [
        content(EVENTS, 'events', {
          head: <Title>Events</Title>,
          body: (
            <div className="font-sans">
              <Timeline filter={{ item: c.id }} />
            </div>
          ),
        }),
      ]
    return [
      content(NOW, 'now', {
        body: (
          <NowBody ready={read}>
            {polled.err && <p className="text-body break-words text-fail">{polled.err}</p>}
            <ReviewNow
              c={c}
              ctl={ctl}
              picks={chosen}
              blockers={blockers}
              findings={onReview(FINDINGS)}
              outcome={outcomeTexts(texts.rows, !!asked)}
              onAct={setActing}
            />
          </NowBody>
        ),
        main: NOW_MAIN,
      }),
    ]
  }

  const columns = [review, ...opened()]
  let at = told ? 1 : 0
  if (inStep && level) at = 2
  // The note of a picked action stands in the column that has the keys.
  if (acting)
    columns[at] = {
      ...columns[at],
      head: (
        <>
          {columns[at].head}
          <div data-review-note className="px-3 py-2 font-sans">
            <StepNote
              key={actKey(acting)}
              act={acting}
              guard
              onClose={() => {
                setActing(undefined)
                focusColumn()
              }}
            />
          </div>
        </>
      ),
    }

  return (
    <OutwardConfirm.Provider value>
      <Columns {...shared} columns={columns} at={at} />
    </OutwardConfirm.Provider>
  )
}
