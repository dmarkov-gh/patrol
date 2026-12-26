import { GitPullRequest, GitPullRequestDraft, RefreshCw, Users } from 'lucide-react'
import { Suspense, type ReactNode } from 'react'

import {
  AskRow,
  BOARD_ID,
  busyStep,
  closedCards,
  ColAuthor,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  COLUMNS,
  ColVerdict,
  Crew,
  Critter,
  Crowd,
  doersOf,
  Dot,
  findingCounts,
  FoldRows,
  shownRows,
  gateWord,
  GridSpots,
  href,
  INSPECTOR,
  LeaderBanterPage,
  LeaderBoardPage,
  LeaderHero,
  rowsOf,
  leaderMood,
  leaderOf,
  LeaderPage,
  leaderWord,
  matchRow,
  mrRef,
  pipelineWord,
  QueuedFold,
  quietSay,
  RETRY_STEPS,
  retryStep,
  reviewCards,
  ruleActed,
  RunControl,
  sessionCritter,
  shortRepo,
  DeskSkeleton,
  usePanel,
  Spot,
  spotOf,
  StageLanes,
  STAGES,
  stateWord,
  stepActs,
  StepMenu,
  Tag,
  ToneText,
  TypeIcon,
  useBoardKey,
  useDoerSize,
  useUserAct,
  WaitUserAction,
  Who,
  youSpot,
  type Face,
  type GridSpot,
  type StageLane,
  type StepAct,
  type StepperGroup,
  type Word,
} from '../../sdk'
import { leaderRunSpot, useNextSpot } from '../../sdk/patrol'
import { LazyReviewDesk } from './lazy'
import { Rules } from './rules'
import { closedReviewLines, ReviewLine, useSeenOnOpen } from './settled'

import type { Board, ItemView, SceneAct, SessionRow, Tone, UserAct } from '../../sdk'

export const PREFIX = BOARD_ID.reviews

const cardTo = (c: ItemView) => href('reviews', String(c.id))

const face = (s: SessionRow): Face => {
  const c = sessionCritter(s)
  return { key: s.name, kind: c.kind, name: c.name, tip: s.name, s, mood: s.busy ? 'busy' : 'idle' }
}

function Doers({ b, c, size }: { b: Board; c: ItemView; size: number }) {
  const ss = doersOf(b, c.id)
  if (!ss.length) return null
  return (
    <>
      {ss.slice(0, 2).map(s => {
        const k = sessionCritter(s)
        return (
          <span key={s.name} title={s.name} className="flex">
            <Critter kind={k.kind} name={k.name} mood={s.busy ? 'busy' : 'idle'} size={size} />
          </span>
        )
      })}
    </>
  )
}

function LaneDoers({ b, c }: { b: Board; c: ItemView }) {
  return <Doers b={b} c={c} size={useDoerSize()} />
}

// A review's draft icon and pipeline dot, and their words for a tip; none for an MR with neither.
function reviewMarks(draft?: boolean, pipeline?: string): { narrow?: ReactNode; facts?: string } {
  const p = pipelineWord(pipeline)
  if (!draft && !p) return {}
  return {
    narrow: (
      <>
        {p && <Dot tone={p.tone} title={`pipeline ${p.text}`} />}
        {draft && <TypeIcon icon={GitPullRequestDraft} tone="idle" title="draft" small />}
      </>
    ),
    facts: [draft && 'draft', p && `pipeline ${p.text}`].filter(Boolean).join(' · '),
  }
}

// The columns with a lane, the user's pick and the running reviews first.
const LANE_ORDER = [ColPick, ColReviewing, ColNew, ColCommented, ColAuthor]

const LANE_TONE: Record<string, Tone> = { [ColReviewing]: 'work', [ColPick]: 'you' }

// The draft icon or the running pipeline's dot of a new review; none for one without either.
function gateMark(c: ItemView) {
  if (c.extra?.draft) return <GitPullRequestDraft className="size-3 text-mute" aria-label="draft" />
  const p = gateWord(c) && pipelineWord(c.extra?.pipeline)
  return p ? <Dot tone={p.tone} /> : undefined
}

// The review's Stop while an agent step runs, Retry of its broken step and Reset; a review has no Skip.
export function reviewActs(c: ItemView): StepAct[] {
  const step = c.trail?.findLast(s => !s.ended)
  const retry = retryStep(c, RETRY_STEPS.review)
  return stepActs('review', c.id, {
    stop: !!step && step.role !== 'patrol',
    retry,
    retryConfirm: retry === 'post' ? 'Run Post again? It posts the comments to the MR.' : undefined,
    reset:
      c.state === 'working' || c.state === 'asking' || (c.state === 'waiting' && c.waiting.reason === WaitUserAction),
  })
}

export const reviewLane = (b: Board, c: ItemView, run?: boolean): StageLane => {
  const at = Math.max(
    COLUMNS.findIndex(([id]) => id === c.column),
    0,
  )
  const fresh = c.column === ColNew
  const mark = fresh ? gateMark(c) : undefined
  const marks = reviewMarks(c.extra?.draft, c.extra?.pipeline)
  const shown = mark ? undefined : marks.narrow
  const auto = ruleActed(c)
  const facts = [marks.facts, auto && 'auto'].filter(Boolean).join(' · ')
  const word = stateWord(c)
  const doer = doersOf(b, c.id)[0]
  const k = doer && sessionCritter(doer)
  return {
    name: c.title,
    end: <span className="max-w-40 truncate">{[c.extra?.author, shortRepo(c.repo)].filter(Boolean).join(' · ')}</span>,
    meta: [c.column === ColPick ? findingCounts(c) : word?.text, facts].filter(Boolean).join(' · '),
    head: k && <Doers b={b} c={c} size={22} />,
    key: 'review-' + c.id,
    refText: mrRef(c),
    to: cardTo(c),
    at,
    status: c.column === ColVerdict && c.state === 'done' ? (_, n) => (n <= at ? 'done' : 'todo') : undefined,
    title: c.title,
    tone: LANE_TONE[c.column ?? ''] ?? 'idle',
    asks: c.column === ColPick,
    doers: doersOf(b, c.id).length > 0 && <LaneDoers b={b} c={c} />,
    mark,
    act: run && <RunControl target={String(c.id)} run={c.run} held={!!c.frozen || c.run === 'stop'} />,
    menu: run && <StepMenu acts={reviewActs(c)} />,
    tips: (_, n) => {
      if (n !== at) return undefined
      if (fresh) return `new · ${gateWord(c) ?? 'not taken'}`
      return facts ? `${STAGES[n]} · ${facts}` : undefined
    },
    badge: (_, n) =>
      n === at && (shown || auto) ? (
        <>
          {shown}
          {auto && <Tag tone="claude">auto</Tag>}
        </>
      ) : undefined,
  }
}

// The open reviews: Your pick, Reviewing, New, Commented, Author's move, by id within a column; none for a verdict.
const openCards = (b: Board) =>
  reviewCards(b)
    .filter(c => LANE_ORDER.includes(c.column ?? ''))
    .sort((x, y) => LANE_ORDER.indexOf(x.column ?? '') - LANE_ORDER.indexOf(y.column ?? '') || x.id - y.id)

export const reviewLanes = (b: Board): StageLane[] => openCards(b).map(c => reviewLane(b, c))

// The inspector's groups; `opened` are the ids unseen when the Board opened, `now` epoch seconds.
export function reviewGroups(b: Board, opened: number[] = [], now = Math.floor(Date.now() / 1000)): StepperGroup[] {
  const cards = openCards(b)
  const closed = closedCards(b)
  const unseen = closed.filter(c => opened.includes(c.id) || c.extra?.unseen).length
  const picks = cards.filter(c => c.column === ColPick)
  const rest = cards.filter(c => c.column !== ColPick && c.column !== ColNew)
  const fresh = cards.filter(c => c.column === ColNew)
  const lanes = (list: ItemView[], run?: boolean) => (
    <StageLanes full lanes={list.map(c => reviewLane(b, c, run))} stages={STAGES} />
  )
  const queued = fresh.map(c => ({
    key: 'review-' + c.id,
    refText: mrRef(c),
    to: cardTo(c),
    title: c.title,
    tip: [mrRef(c), c.title, gateWord(c) ?? 'new'].join(' · '),
    end: (
      <span className="max-w-40 truncate text-mute">
        {[c.extra?.author, shortRepo(c.repo)].filter(Boolean).join(' · ')}
      </span>
    ),
  }))
  return [
    { id: 'yours', title: 'Your move', tone: 'you', n: picks.length, refs: picks.map(mrRef), body: lanes(picks) },
    { id: 'work', title: 'In work', n: rest.length, refs: rest.map(mrRef), body: lanes(rest, true) },
    {
      id: 'queued',
      title: 'Queued',
      fold: 'inspector:board:queued',
      refs: fresh.map(mrRef),
      n: queued.length,
      body: <QueuedFold id="inspector:board:queued" rows={queued} />,
    },
    {
      id: 'closed',
      title: 'Closed',
      tone: 'done',
      fold: 'inspector:board:closed',
      ticker: closedReviewLines(closed, now),
      speaker: <Who who="inspector" head />,
      n: closed.length,
      refs: closed.map(mrRef),
      count: unseen > 0 ? <ClosedCount n={closed.length} unseen={unseen} /> : undefined,
      body: (
        <FoldRows
          id="inspector:board:closed"
          rows={closed}
          n={shownRows()}
          match={(c, q) => matchRow({ refText: mrRef(c), title: c.title }, q)}
          render={c => <ReviewLine key={c.id} c={c} fresh={opened.includes(c.id)} />}
        />
      ),
    },
  ]
}

// The Closed head's count with the unseen part in the claude tone: `6 · 2 new`.
function ClosedCount({ n, unseen }: { n: number; unseen: number }) {
  return (
    <>
      {n} · <ToneText tone="claude">{unseen} new</ToneText>
    </>
  )
}

const pick = (b: Board) => b
// The keys the inspector's page reads.
const READS = ['leaders', 'sessions', 'state', 'areas', 'registry', 'talk', 'user_acts'] as const
const INSPECTOR_READS = (a: Board, b: Board) => READS.every(k => a[k] === b[k])

// The Board page: opening it marks the unseen closed reviews seen, once.
function InspectorBoard() {
  const b = useBoardKey(pick, INSPECTOR_READS)
  const opened = useSeenOnOpen()
  return <LeaderBoardPage prefix={PREFIX} groups={reviewGroups(b, opened)} />
}

// Run: the inspector reading messages; You: the user's message; Inbox: the new MRs; Desk: the review steps running.
function scene(b: Board, word: Word, next: GridSpot | false, you?: UserAct): SceneAct {
  const cards = reviewCards(b)
  const fresh = cards.filter(c => c.column === ColNew)
  const doers = cards.flatMap(c => doersOf(b, c.id))
  return {
    kind: 'node',
    id: 'stage',
    node: (
      <GridSpots
        spots={[
          leaderRunSpot(b, INSPECTOR),
          next,
          !!you && youSpot(you),
          fresh.length > 0 &&
            spotOf(
              'inbox',
              <Spot key="inbox" icon={GitPullRequest} label="Inbox" text={`${fresh.length} new`}>
                <span className="flex min-w-0 flex-wrap gap-1">
                  {fresh.slice(0, 4).map(c => (
                    <a
                      key={c.id}
                      href={cardTo(c)}
                      title={c.title}
                      className="rounded bg-hover px-1.5 py-0.5 font-mono text-time text-accent hover:underline"
                    >
                      {mrRef(c)}
                    </a>
                  ))}
                </span>
              </Spot>,
              { icon: GitPullRequest, chip: { text: `${fresh.length} new` } },
            ),
          doers.length > 0 &&
            spotOf(
              'desk',
              <Spot key="desk" icon={Users} label="Desk">
                <Crowd faces={doers.map(face)} />
              </Spot>,
              { busy: true, chip: { text: String(doers.length) } },
            ),
        ]}
        say={quietSay(word)}
      />
    ),
  }
}

export const runningReviews = (cards: ItemView[]) => cards.filter(c => !!busyStep(c))

const answering = (c: ItemView) => ['answer', 'answer-edit'].includes(busyStep(c)?.step ?? '')

const named = (cards: ItemView[]) => cards.map(c => `${mrRef(c)} ${shortRepo(c.repo)}`).join(', ')

// `reviewing !92 pictures · answering !77 core · waits !17 · waits for you · pick findings on !41`
export function actLine(cards: ItemView[]) {
  const running = runningReviews(cards)
  const working = running.filter(c => c.column !== ColPick && !answering(c))
  const replies = running.filter(answering)
  const waiting = cards.filter(c => c.column === ColReviewing && !running.includes(c))
  const picks = cards.filter(c => c.column === ColPick)
  return [
    working.length > 0 && 'reviewing ' + named(working),
    replies.length > 0 && 'answering ' + named(replies),
    waiting.length > 0 && 'waits ' + waiting.map(mrRef).join(', '),
    picks.length > 0 && 'waits for you · pick findings on ' + picks.map(mrRef).join(', '),
  ]
    .filter(Boolean)
    .join(' · ')
}

type InspectorProps = {
  view?: string
  q: string
  setQ: (q: string) => void
  path?: ReactNode // the review as columns under the hero, in Bridge
}

export function Inspector({ view, q, setQ, path }: InspectorProps) {
  const b = useBoardKey(pick, INSPECTOR_READS)
  const you = useUserAct(t => t === 'area:inspector')
  const next = useNextSpot(b, INSPECTOR)
  const panel = usePanel()
  const groups = reviewGroups(b)
  if (view === 'board' || view === 'auto') return <InspectorBoard />
  if (view === 'banter' && panel) return <LeaderBanterPage role={INSPECTOR} />
  const cards = reviewCards(b)
  const lanes = reviewLanes(b)
  const word = leaderWord(b, leaderOf(b, INSPECTOR), runningReviews(cards).length)
  const picks = cards.filter(c => c.column === ColPick)
  const act = scene(b, word, next, you)
  const line = actLine(cards)
  return (
    <LeaderPage
      role={INSPECTOR}
      board={{ prefix: PREFIX, groups }}
      hero={
        <LeaderHero
          role={INSPECTOR}
          act={{ ...act, line: line || undefined, tone: picks.length ? 'you' : undefined }}
          word={word}
          mood={leaderMood(word)}
          actions={[
            {
              label: 'Refresh reviews',
              icon: <RefreshCw className="size-3.5" />,
              cmd: 'refresh',
              args: { jobs: ['reviews'] },
            },
          ]}
          slots={cards.map(c => ({ id: String(c.id), tone: c.column === ColPick ? 'you' : 'work', items: [c.id] }))}
          lanes={<StageLanes mini lanes={lanes} stages={STAGES} />}
          board={rowsOf(groups)}
          crew={<Crew scope={{ kind: 'reviews' }} />}
          asks={
            picks.length > 0 &&
            picks.map(c => (
              <AskRow
                key={c.id}
                role={INSPECTOR}
                refText={mrRef(c)}
                text={[shortRepo(c.repo), findingCounts(c) || 'findings'].join(' · ') + ' to pick and post'}
                to={['reviews', String(c.id)]}
                verb="Pick"
              />
            ))
          }
        />
      }
      desk={<Suspense fallback={<DeskSkeleton />}>{path ?? <LazyReviewDesk q={q} setQ={setQ} />}</Suspense>}
    >
      <Rules />
    </LeaderPage>
  )
}
