import type { ReactNode } from 'react'

import { Infinity as AutoIcon, LayoutGrid, ListFilter, MessageSquare, MessagesSquare } from 'lucide-react'
import { useRef, useState } from 'react'

import {
  Actions,
  actKey,
  Age,
  CommandErrors,
  DecidedLine,
  DeskAskBox,
  DeskButton,
  HaltCap,
  recordKey,
  DeskDialog,
  DeskFeedPane,
  DeskGroups,
  DeskRecord,
  DeskShell,
  LeaderConversation,
  FILTER_ID,
  Findings,
  FindingsBar,
  FlatBlocks,
  flashTo,
  focusFindings,
  getReview,
  href,
  INSPECTOR,
  ItemTalk,
  leaderName,
  Meta,
  openSession,
  OutwardConfirm,
  reviewCard,
  ruleActed,
  runActs,
  RunBody,
  runOfKey,
  setFold,
  shortRepo,
  Skeleton,
  StageTrack,
  STAGES,
  StepNote,
  stepOf,
  Tag,
  ToneText,
  trackOf,
  unavailable,
  uniqueItems,
  useAvailable,
  useDesk,
  useDeskHealth,
  useFindingPicks,
  useHeld,
  useItemBanter,
  useLoadedBoard,
  usePoll,
} from '../../sdk'
import { DESK_PREFIX, groupId, HALTS, landingOf, reviewViews, type ReviewItem, type ReviewView } from './desk-rows'
import {
  askOfReview,
  blockersOf,
  EarlierReplies,
  isSettled,
  outcomeTexts,
  PickBox,
  pickOf,
  reviewHeadActs,
  StandingAsk,
  Steps,
  talkTo,
  UnreadReplies,
  useFullCard,
  useReviewControls,
  useSeenDrawn,
} from './review'
import { ReviewDiff } from './review-diff'
import { useReviewTexts } from './review-texts'
import { Rules } from './rules'

import type {
  Act,
  Board,
  DeskCmds,
  DeskOffer,
  FindingPicks,
  ItemView,
  MenuItem,
  ReadWindow,
  RecordTab,
  ReviewDetail,
  StepAct,
} from '../../sdk'

const VIEWS: ReviewView[] = ['open', 'closed', 'log']
const BODY = 'flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto pb-3'
const RULES = 'sq-rules'
const STOPS = ['item-stop', 'session-stop', 'Stop step']
// An anchor inside the picked review: a finding, or a text or a step of its feed.
const IN_RECORD = /^(finding-\d+|review-findings|text-.+|step-\d+)$/

const i = 'size-3.5'

// The comment box of the picked review, in its feed.
const composerOf = () => document.querySelector<HTMLElement>('[data-page-block="activity"] textarea')

// What stands in for the review's routes on the UI kit.
export type ReviewReads = { detail?: ReviewDetail; banter?: ReadWindow }

type RecordProps = {
  item: ReviewItem
  hot: boolean
  tab: RecordTab
  onTab: (t: RecordTab) => void
  base: ItemView
  data?: ReviewDetail
  err?: string
  url: string
  ctl: ReturnType<typeof useReviewControls>
  acts: Act[]
  off: MenuItem[]
  picks: FindingPicks
  blockers: number
  note?: ReactNode
  read?: ReadWindow
  reload: () => void
  onAct: (act: StepAct) => void
  onAnswer: () => void
}

// The review's track with its facts and actions, then what it asks with its findings, its replies, steps and texts, or
// its feed instead.
function ReviewRecord({
  item,
  hot,
  tab,
  onTab,
  base,
  data,
  err,
  url,
  ctl,
  acts,
  off,
  picks,
  blockers,
  note,
  read,
  reload,
  onAct,
  onAnswer,
}: RecordProps) {
  const b = useLoadedBoard()
  const { card: c = base, pending, err: fullErr } = useFullCard(base)
  const { rows, pending: textsPending } = useReviewTexts(c, data, false)
  const win = useItemBanter(c, rows, read)
  const asked = pickOf(base)
  const open = askOfReview(base)
  const shut = [...off, ...acts].filter(a => a.disabled)
  const outcome = outcomeTexts(rows, !!asked)
  const noteBox = useRef<HTMLDivElement>(null)
  const toNote = (e: Event) => {
    const field = noteBox.current?.querySelector('input')
    if (!field) return
    e.preventDefault()
    field.focus()
  }
  return (
    <>
      <DeskRecord item={item} hot={hot} tab={tab} onTab={onTab} fill={tab === 'diff'}>
        <div data-desk-skip className="relative flex flex-none flex-wrap items-center gap-x-3 gap-y-1 px-3 pb-2">
          {ctl.lane && !isSettled(c) && <StageTrack t={trackOf(ctl.lane, STAGES)} head={ctl.lane.head} />}
          <div className="min-w-40 flex-1">
            <Meta
              items={[
                <ToneText key="state" tone={ctl.word.tone}>
                  {ctl.word.state}
                </ToneText>,
                c.extra?.author,
                shortRepo(c.repo),
                ...ctl.meta,
                <Age key="age" epoch={c.closed ?? c.created} className="text-time text-faint" />,
              ]}
            />
          </div>
          <div className="flex flex-none items-center gap-1.5">
            <OutwardConfirm.Provider value>
              <HaltCap value="x">
                <Actions acts={acts} spacer={false} onMenuClose={toNote} />
              </HaltCap>
            </OutwardConfirm.Provider>
          </div>
          {ctl.sure && (
            <p className="absolute top-full right-3 z-10 -mt-2 max-w-[calc(100%-1.5rem)] rounded-md border border-line bg-raised px-2 text-right text-12h break-words text-fg">
              {ctl.sure}
            </p>
          )}
        </div>
        {shut.map(a => (
          <p key={a.label} className="flex-none px-3 pb-2 text-12h break-words text-mute">
            {a.label}: {a.disabled}
          </p>
        ))}
        {note && (
          <div ref={noteBox} className="flex-none px-3 pb-2">
            {note}
          </div>
        )}
        {tab === 'now' && (
          <FlatBlocks.Provider value>
            <div data-desk-body className={BODY}>
              <DeskAskBox onAnswer={onAnswer}>
                {asked && <PickBox key={asked.id} c={base} picks={picks} blockers={blockers} />}
                {open && !asked && <StandingAsk key={open.id} c={base} ask={open} />}
              </DeskAskBox>
              <div className="flex flex-none flex-col gap-2 px-3 empty:hidden">
                {ctl.line && !item.yours && <p className="text-12h text-mute">{ctl.line}</p>}
                {ctl.waitLine && <p className="text-12h text-mute">{ctl.waitLine}</p>}
                <DecidedLine c={c} />
                <CommandErrors target={String(c.id)} />
                {err && <p className="text-body text-fail">{err}</p>}
              </div>
              <div className="flex-none border-t border-line">
                <UnreadReplies c={c} again={ctl.again} onAct={onAct} />
                {data ? (
                  <OutwardConfirm.Provider value>
                    <Findings
                      id={String(c.id)}
                      findings={data.findings}
                      mr={url}
                      sha={data.reviewed_sha}
                      pick={!!asked}
                      picks={picks}
                      reload={reload}
                      cap={recordKey('f')}
                    />
                  </OutwardConfirm.Provider>
                ) : (
                  <Skeleton failed={!!err} />
                )}
                {outcome.length > 0 && (
                  <ol className="flex flex-col gap-4 border-b border-line px-3 py-2.5">{outcome}</ol>
                )}
                <EarlierReplies c={c} />
                <Steps c={c} pending={pending} err={fullErr} />
              </div>
            </div>
          </FlatBlocks.Provider>
        )}
        {tab === 'now' && asked && picks.live > 0 && (
          <OutwardConfirm.Provider value>
            <FindingsBar picks={picks} mr={url} />
          </OutwardConfirm.Provider>
        )}
        {tab === 'diff' && (
          <div data-desk-body className={BODY + ' px-3'}>
            <ReviewDiff bare id={c.id} rev={data?.reviewed_sha || c.sha} />
          </div>
        )}
      </DeskRecord>
      {tab === 'activity' && (
        <DeskFeedPane count={win.total + rows.length} open onToggle={() => onTab('now')}>
          <ItemTalk
            bare
            item={c}
            id="review-talk"
            to={talkTo(b, c)}
            pending={pending || textsPending}
            texts={rows}
            win={win}
          />
        </DeskFeedPane>
      )}
    </>
  )
}

type Waits = { offer?: DeskOffer; off: MenuItem[] }

// What Enter answers on a review: its own open ask, or why it cannot be answered now.
function waitsOf(ask: number | undefined, sent: boolean, offline?: string): Waits {
  if (ask === undefined) return { off: [] }
  const why = offline ?? (sent ? 'Answer sent' : undefined)
  if (why) return { off: [{ label: 'Answer', disabled: why }] }
  return { offer: { label: 'Answer', ask: String(ask), sole: true }, off: [] }
}

const closedMark = (b: Board, r: ReviewItem) => {
  const c = r.kind === 'review' && reviewCard(b, r.of)
  if (!c || !isSettled(c)) return undefined
  return (
    <>
      {ruleActed(c) && <Tag tone="claude">auto</Tag>}
      {c.extra?.unseen && <Tag tone="claude">new</Tag>}
    </>
  )
}

type ReviewDeskProps = {
  q: string
  setQ: (q: string) => void
  keys?: boolean
  readOf?: (c: ItemView) => ReviewReads
}

// The Reviews page's desk in Bridge: what waits, runs, waits for its author and is queued, the closed reviews and the
// inspector's log on the left, the picked record and its feed on the right. `keys` off keeps the UI kit's desks silent.
export function ReviewDesk({ q, setQ, keys = true, readOf }: ReviewDeskProps) {
  const b = useLoadedBoard()
  const [acting, setActing] = useState<{ of: string; act: StepAct }>()
  const [rules, setRules] = useState(false)
  const can = useAvailable()
  const health = useDeskHealth(INSPECTOR)
  const views = reviewViews(b, q)
  const desk = useDesk<ReviewItem, ReviewView>({
    prefix: DESK_PREFIX,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: v, rows: views[v].groups.flatMap(g => g.rows) }),
  })
  const { cur } = desk
  const c = cur?.kind === 'review' ? reviewCard(b, cur.of) : undefined
  const id = c ? String(c.id) : ''
  const fixed = c && readOf?.(c)
  const polled = usePoll<ReviewDetail | undefined>(
    fixed ? '' : id,
    (key, signal) => (key ? getReview(key, signal) : Promise.resolve(undefined)),
    5000,
  )
  const data = (fixed ? fixed.detail : polled.data) ?? undefined
  const reload = () => void polled.reload()
  useSeenDrawn(c, keys)

  const asked = askOfReview(c)
  const sent = useHeld(asked?.id).held
  const { offer, off } = waitsOf(asked?.id, sent, can.reason)
  const picks = useFindingPicks({
    id,
    findings: data?.findings,
    ask: pickOf(c)?.id,
    reload,
    onPost: () => desk.answer(),
  })
  const blockers = blockersOf(c, data)
  const onAct = (act: StepAct) => setActing({ of: id, act })
  const ctl = useReviewControls(c, data, undefined, onAct, false, { blockers })
  const url = data?.url || c?.mr || ''
  const recordActs: Act[] = [...reviewHeadActs(c, url), ...ctl.actions].filter((a): a is Act => !!a)

  const closeNote = () => {
    setActing(undefined)
    desk.toList()
  }
  const write = () => {
    desk.setTab('activity')
    requestAnimationFrame(() => composerOf()?.focus())
  }
  const toFindings = () => {
    desk.setTab('now')
    if (!data) return unavailable('The findings are loading', 'idle')
    if (!data.findings.length) return unavailable('No findings', 'idle')
    requestAnimationFrame(() => {
      if (!focusFindings()) desk.toDetail()
    })
  }
  const openRules = () => {
    setFold(RULES, true)
    setRules(true)
  }

  const reviewItems = (x: ItemView): (MenuItem | false | undefined)[] => [
    ...off,
    ...recordActs,
    !!talkTo(b, x) && { label: 'Comment', icon: <MessageSquare className={i} />, onSelect: write },
    { label: 'Open details', icon: <LayoutGrid className={i} />, href: href('reviews', String(x.id)) },
    !isSettled(x) &&
      !!x.run && { label: 'Auto', icon: <AutoIcon className={i} />, cmd: 'item-auto', args: { item: x.id } },
  ]
  let acts: MenuItem[] = []
  if (c) acts = uniqueItems(reviewItems(c))
  else if (cur?.kind === 'run') acts = runActs(b, cur.of)

  // With its answer off, Enter says why; it never does another act instead.
  const cmds: DeskCmds = {
    main: off.length ? [] : ['item-start', 'area-deep'],
    labels: off.length
      ? ['Answer']
      : [
          'Resume',
          ...acts.filter(a => a.label.startsWith('Retry ')).map(a => a.label),
          'Go to chat',
          'Review now',
          'Open the run',
          'Open details',
        ],
    stops: STOPS,
    halts: HALTS,
  }

  const runs = cur?.kind === 'run' ? runOfKey(b, cur.of)?.run?.session : undefined
  // A headless `call` session has no terminal.
  const session = b.sessions.find(
    s => !s.call && (c ? stepOf(s)?.item === id || s.name === 'chat-review-' + id : s.name === runs),
  )

  const shared = cur && { item: cur, hot: !desk.hot, tab: desk.tab, onTab: desk.setTab }
  let detail: ReactNode
  if (shared && c)
    detail = (
      <ReviewRecord
        key={cur.key}
        {...shared}
        base={c}
        data={data}
        err={fixed ? undefined : polled.err}
        url={url}
        ctl={ctl}
        acts={recordActs}
        off={off}
        picks={picks}
        blockers={blockers}
        note={acting?.of === id && <StepNote key={actKey(acting.act)} act={acting.act} guard onClose={closeNote} />}
        read={fixed?.banter}
        reload={reload}
        onAct={onAct}
        onAnswer={() => desk.answer()}
      />
    )
  else if (shared)
    detail = (
      <DeskRecord key={cur.key} item={cur} hot={shared.hot} fill>
        <div data-desk-body className={BODY}>
          <RunBody b={b} id={cur.of} />
        </div>
      </DeskRecord>
    )

  const landOf = (anchor: string) => {
    if (anchor === RULES || /^rule-\d+$/.test(anchor))
      return {
        open: () => {
          openRules()
          flashTo(anchor)
        },
      }
    if (c && IN_RECORD.test(anchor))
      return {
        open: () => {
          desk.setTab(/^(text|step)-/.test(anchor) ? 'activity' : 'now')
          flashTo(anchor)
        },
      }
    return landingOf(b, anchor)
  }

  return (
    <>
      <DeskShell
        desk={desk}
        widens="reviews"
        health={desk.view === 'log' ? undefined : health}
        keys={keys}
        q={q}
        setQ={setQ}
        views={views}
        tabsRight={<DeskButton keys="r" label="rules" onPress={openRules} />}
        list={
          <DeskGroups
            groups={views[desk.view].groups}
            q={q}
            {...desk.picking}
            idOf={groupId}
            mark={r => closedMark(b, r)}
          />
        }
        detail={detail}
        tabbed={!!c}
        stepsFiles
        feeds={!!c}
        acts={acts}
        cmds={cmds}
        offer={offer}
        asker={() => ({ from: leaderName(b, INSPECTOR), at: asked?.at })}
        terminal={session && (() => openSession(session, b.rollouts))}
        ownKeys={[
          { code: 'KeyR', once: true, run: openRules },
          ...(c ? [{ code: 'KeyF', once: true, run: toFindings }] : []),
        ]}
        ownHints={[!!c && { keys: 'f', label: 'findings', onPress: toFindings }]}
        extras={[]}
        commands={[{ label: 'Rules', icon: <ListFilter className={i} />, onSelect: openRules }]}
        links={[{ label: 'Banter', icon: <MessagesSquare className={i} />, href: href('reviews', 'banter') }]}
        landOf={landOf}
        banter={{ page: 'reviews', body: <LeaderConversation role={INSPECTOR} headless /> }}
        filterId={FILTER_ID}
      />
      {rules && (
        <DeskDialog label="Rules" onClose={() => setRules(false)}>
          <Rules />
        </DeskDialog>
      )}
    </>
  )
}
