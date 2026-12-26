import type { ReactNode } from 'react'

import {
  ExternalLink,
  FileCheck,
  Infinity as AutoIcon,
  LayoutGrid,
  MessageSquare,
  MessagesSquare,
  Play,
  Plus,
  Scale,
  ScrollText,
  Trash2,
} from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import {
  Actions,
  actKey,
  Age,
  answerConfirm,
  boardProposals,
  Bullets,
  ChangedNote,
  closed,
  commentAsked,
  controlTip,
  DeskAskBox,
  DeskButton,
  HaltCap,
  DeskDialog,
  DeskFeedPane,
  DeskGroups,
  DeskRecord,
  DeskShell,
  LeaderConversation,
  Empty,
  FILTER_ID,
  fixable,
  FlatBlocks,
  go,
  goHash,
  GroomBody,
  href,
  isGroom,
  isOpen,
  isResult,
  IssueForm,
  kilo,
  leaderName,
  Md,
  Meta,
  openSession,
  PlanMark,
  planOfIssue,
  run,
  runActs,
  RunBody,
  runOfKey,
  Section,
  StageTrack,
  stagesOfAll,
  stateTone,
  StepNote,
  stepOf,
  STEWARD,
  ToneText,
  unavailable,
  uniqueItems,
  useAvailable,
  useControlTip,
  useDesk,
  useDeskHealth,
  useDeskKept,
  useHeld,
  useHeldKeys,
  useLoadedBoard,
  useNow,
  type Act,
} from '../../sdk'
import { issueTrack } from './board'
import { decisionBy, deputyActs, deputyEntries, DeputyRecord, levelMark, OPEN_RULES, recordHead } from './deputy'
import { isUnread } from './deputy-summary'
import {
  deputyEntry,
  groupId,
  issueKey,
  issueViews,
  landingOf,
  placeOf,
  PREFIX,
  type IssueItem,
  type IssueView,
} from './desk-rows'
import { placeCrew } from './hero'
import { issueFacts, levelChip, RESUME_TITLE, useIssueActions } from './issue-actions'
import {
  AfterLand,
  applyOff,
  Approvals,
  AskBlock,
  canAccept,
  diffRev,
  followsUp,
  hasDiff,
  issueMove,
  IssueFiles,
  IssueStatus,
  openFilesOf,
  SKETCH_OPEN,
  useFullIssue,
  useIssueTalk,
  useTakeAsk,
  type ReadBanter,
} from './issue-card'
import { IssueDiff } from './issue-diff'
import { Author, PullControl, pullState, type PatrolPull } from './issues'
import { LiveRun, liveRunOf } from './live-run'

import type { Board, DeskCmds, DeskOffer, IssueRow, MenuItem, RecordTab, StepAct } from '../../sdk'

const VIEWS: IssueView[] = ['open', 'log', 'deputy']
const BODY = 'flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto pb-3'

const i = 'size-3.5'

const STOPS = ['item-stop', 'issue-delete', 'Stop step', 'Close as wontfix']
const HALTS = ['item-stop', 'Stop step']

// The comment box of the picked issue, in its feed.
const composerOf = () => document.querySelector<HTMLElement>('[data-page-block="activity"] textarea')

type Shared = { item: IssueItem; hot: boolean; tab: RecordTab; onTab: (t: RecordTab) => void }

const Text = ({ id, title, children }: { id: string; title: string; children: ReactNode }) => (
  <Section id={id} title={title}>
    <div className="px-3 py-2.5">{children}</div>
  </Section>
)

// The issue's track with its facts and actions, then what it asks, why it waits and its texts, or its feed instead.
function IssueRecord({
  item,
  hot,
  tab,
  onTab,
  base,
  acts,
  note,
  read,
  onAnswer,
}: Shared & { base: IssueRow; acts: Act[]; note?: ReactNode; read?: ReadBanter; onAnswer: () => void }) {
  const b = useLoadedBoard()
  const now = useNow(5000) / 1000
  const full = useFullIssue(base)
  const issue = full.issue ?? base
  const talk = useIssueTalk(full, read)
  const move = issueMove(b, issue)
  const files = openFilesOf(b, issue)
  const live = !closed(issue)
  const here = live ? (placeCrew(undefined, [issue], b.sessions).get(String(issue.id)) ?? []) : []
  const facts = live ? issueFacts(issue, now) : []
  const groom = talk.groom?.body
  const result = talk.result?.body
  const noteBox = useRef<HTMLDivElement>(null)
  const toNote = (e: Event) => {
    const field = noteBox.current?.querySelector('input')
    if (!field) return
    e.preventDefault()
    field.focus()
  }
  // The now tab names these itself: Start in the status, Sketch under the question its open chat holds.
  const named = (a: Act) =>
    tab === 'now' && (a.label === 'Start' || (a.label === 'Sketch' && move.asking && issue.flow?.sketch === 'open'))
  const shut = live ? acts.filter(a => a.disabled && !named(a)) : []
  return (
    <>
      <DeskRecord item={item} hot={hot} tab={tab} onTab={onTab} fill={tab === 'diff'}>
        <div data-desk-skip className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1 px-3 pb-2">
          {live && <StageTrack t={issueTrack(issue, stagesOfAll([issue]), here)} />}
          <div className="min-w-40 flex-1">
            <Meta
              items={[
                (!live || issue.state === 'landed') && (
                  <ToneText key="state" tone={stateTone(issue)}>
                    {issue.state}
                  </ToneText>
                ),
                issue.category,
                issue.size,
                <Author key="who" who={issue.source} />,
                issue.task && (
                  <a key="task" href={href('task', issue.task)} className="font-mono text-accent">
                    {issue.task}
                  </a>
                ),
                levelChip(issue),
                planOfIssue(issue) && <PlanMark key="plan" i={issue} />,
                <Age key="age" epoch={(!live && issue.closed_at) || issue.at} className="text-time text-faint" />,
              ]}
            />
            {facts.some(Boolean) && <Meta items={facts} />}
          </div>
          {live && (
            <div className="flex flex-none items-center gap-1.5">
              <HaltCap value="x">
                <Actions acts={acts} spacer={false} onMenuClose={toNote} />
              </HaltCap>
            </div>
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
              <div className="flex-none px-3 empty:hidden">
                <LiveRun i={issue} />
              </div>
              <DeskAskBox onAnswer={onAnswer}>
                {(move.any || files.length > 0) && (
                  <div className="flex flex-col gap-3">
                    <AskBlock i={issue} move={move} talk={talk} />
                    {files.length > 0 && <IssueFiles files={files} />}
                  </div>
                )}
              </DeskAskBox>
              <div className="flex flex-none flex-col gap-3 px-3 empty:hidden">
                <IssueStatus i={issue} />
                {!live && issue.changed_note ? (
                  <ChangedNote i={{ changed_note: issue.changed_note }} />
                ) : (
                  !live && isResult(result) && <Bullets text={result.lines.join('\n')} />
                )}
                {!live && !isResult(result) && !issue.changed_note && issue.note && (
                  <p className="text-12h text-mute">
                    Note: <span className="font-mono">{issue.note}</span>
                  </p>
                )}
                <AfterLand i={issue} />
              </div>
              <div className="flex-none border-t border-line empty:hidden">
                <Approvals i={issue} />
                <Text id="desk-issue-filed" title="Filed">
                  <Md issueLinks breaks className="max-w-[60rem] text-body">
                    {talk.first?.filed?.text ?? issue.text}
                  </Md>
                </Text>
                {isGroom(groom) && (
                  <Text id="desk-issue-groom" title={`Groom v${talk.groom?.version}`}>
                    <GroomBody groom={groom} />
                  </Text>
                )}
              </div>
            </div>
          </FlatBlocks.Provider>
        )}
        {tab === 'diff' && (
          <div data-desk-body className={BODY + ' px-3'}>
            {hasDiff(issue, move) ? (
              <IssueDiff bare id={issue.id} landed={issue.note} rev={diffRev(b, issue)} />
            ) : (
              <p className="text-12h text-faint">No changes yet.</p>
            )}
          </div>
        )}
      </DeskRecord>
      {tab === 'activity' && (
        <DeskFeedPane count={talk.count} open onToggle={() => onTab('now')}>
          {talk.composer}
          {talk.loading && (
            <div className="px-3 py-2.5">
              <div className="shimmer h-4 w-2/3 rounded" role="status" aria-label={talk.loading} />
            </div>
          )}
          {talk.error && <p className="px-3 py-2.5 text-body text-fail">{talk.error}</p>}
          <ol className="flex flex-col gap-4 px-3 py-2.5 empty:hidden">{talk.rows}</ol>
          {talk.more}
          {!talk.count && !talk.loading && <Empty compact>Nothing yet.</Empty>}
          {talk.viewer}
        </DeskFeedPane>
      )}
    </>
  )
}

function PullRecord({ item, hot, p, onIssue }: Shared & { p: PatrolPull; onIssue: () => void }) {
  const tip = useControlTip('pull-take')
  const { text, tone } = pullState(p)
  return (
    <DeskRecord item={item} hot={hot} fill>
      <div data-desk-body className={BODY + ' px-3'}>
        <Meta
          items={[
            <ToneText key="state" tone={tone}>
              {text}
            </ToneText>,
            p.author,
            p.issue && <span key="issue">issue #{p.issue}</span>,
          ]}
        />
        <div className="flex flex-wrap items-center gap-3">
          <PullControl p={p} tip={tip} onIssue={onIssue} />
          <a href={p.url} target="_blank" rel="noopener noreferrer" className="text-12h text-accent hover:underline">
            Open on GitHub ↗
          </a>
        </div>
      </div>
    </DeskRecord>
  )
}

type Waits = { offer?: DeskOffer; off: MenuItem[] }

// The hold of a step ask's reply, as useAreaHold names it.
const stepHold = (id: number) => 'area-ask:' + id

// What Enter answers on an issue: its question, a step's, then its files; `off` says why the first of them cannot be.
function waitsOf(
  b: Board,
  issue: IssueRow | undefined,
  sent: { ask: boolean; file: boolean; steps: string[] },
  offline?: string,
): Waits {
  if (!issue) return { off: [] }
  const { asking, stepAsks } = issueMove(b, issue)
  if (asking) {
    const why = (issue.flow?.sketch === 'open' ? SKETCH_OPEN : offline) ?? (sent.ask ? 'Answer sent' : undefined)
    if (why) return { off: [{ label: 'Answer', disabled: why }] }
    return { offer: { label: 'Answer', ask: String(issue.ask?.id), sole: true }, off: [] }
  }
  const step = stepAsks.find(a => !sent.steps.includes(stepHold(a.id)))
  if (step) return { offer: { label: 'Reply', ask: 'step-' + step.id, field: 'input' }, off: [] }
  const files = openFilesOf(b, issue)
  if (!files.length) return { off: stepAsks.length ? [{ label: 'Reply', disabled: 'Answer sent' }] : [] }
  const why = files.every(applyOff) ? applyOff(files[0]) : (offline ?? (sent.file ? 'Apply sent' : undefined))
  if (why) return { off: [{ label: 'Apply', icon: <FileCheck className={i} />, disabled: why }] }
  return { offer: { label: 'Apply', press: 'Apply', ask: 'files' }, off: [] }
}

const applyable = (b: Board, issue?: IssueRow) =>
  issue && boardProposals(b, 'issue:' + issue.id).find(p => isOpen(p) && !applyOff(p))

type IssueDeskProps = {
  q: string
  setQ: (q: string) => void
  keys?: boolean
  readOf?: (i: IssueRow) => ReadBanter
}

// The Issues page's desk in Bridge: what waits, runs and is queued, the closed issues and the steward's log on the left,
// the picked record and its feed on the right. `keys` off keeps the UI kit's desks silent, and `readOf` stands in there
// for the banter route.
export function IssueDesk({ q, setQ, keys = true, readOf }: IssueDeskProps) {
  const b = useLoadedBoard()
  const [filing, setFiling] = useState(false)
  const [filed, setFiled] = useState<number>()
  const [acting, setActing] = useState<{ of: string; act: StepAct }>()
  const can = useAvailable()
  const health = useDeskHealth(STEWARD)
  const [done, setDone] = useDeskKept(PREFIX, 'closed', false, keys)
  const views = issueViews(b, q, done)
  const closedCount = (done ? views.open.groups : views.open.other?.groups)?.flatMap(g => g.rows).length
  const desk = useDesk<IssueItem, IssueView>({
    prefix: PREFIX,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: views[v].mode ?? v, rows: views[v].groups.flatMap(g => g.rows) }),
    group: (v, as) => {
      if (v === 'open') setDone(as === 'closed')
    },
    entry: v => (v === 'deputy' ? deputyEntry(b) : undefined),
  })
  const { cur } = desk
  const showList = (shut: boolean) => {
    desk.show('open', true)
    setDone(shut)
  }
  const issue = cur?.kind === 'issue' ? b.steward.issues.find(x => String(x.id) === cur.of) : undefined
  const pull = cur?.kind === 'pull' ? b.patrol_pulls?.find(p => String(p.number) === cur.of) : undefined
  const move = issue && issueMove(b, issue)
  const { deputy } = b
  const entry = cur?.kind === 'deputy' ? deputy && deputyEntries(deputy).find(e => e.key === cur.of) : undefined

  const mine = useTakeAsk(issue)
  const askHeld = useHeld(issue?.ask?.id).held
  const fileId = applyable(b, issue)?.id
  const fileHeld = useHeld(fileId === undefined ? undefined : 'proposal:' + fileId).held
  const steps = useHeldKeys((move?.stepAsks ?? []).map(a => stepHold(a.id)))
  const { offer, off } = waitsOf(b, issue, { ask: askHeld, file: fileHeld, steps }, can.reason)

  const live = issue && !off.length ? liveRunOf(b, issue) : undefined

  const onAct = (act: StepAct) => {
    const confirm = act.cmd === 'issue-close' ? answerConfirm('issue', 'close', { key: act.label }) : act.confirm
    setActing({ of: String(issue?.id), act: { ...act, confirm } })
  }
  const rowActs = useIssueActions(issue, !!issue && !!move && canAccept(issue, move), onAct, true)
  const closeNote = () => {
    setActing(undefined)
    desk.toList()
  }

  const toIssue = (id: number) => {
    const at = placeOf(b, id)
    if (at) desk.land(at)
    else desk.setSay({ text: `No #${id} on the board`, tone: 'idle' })
  }
  // An issue off the board still opens by its number.
  const fromDeputy = (id: number) => (placeOf(b, id) ? toIssue(id) : go('issues', 'issue', String(id)))
  const toDeputy = () => desk.land({ view: 'deputy', key: deputyEntry(b) })
  const toPlan = () => {
    const plan = issue && planOfIssue(issue)
    if (plan) goHash(plan.href)
    else unavailable('No plan holds this row', 'idle')
  }
  const send = async (sending: Promise<boolean>, label: string) => {
    const ok = await sending
    desk.setSay({ text: label + (ok ? ' sent' : ' failed'), tone: ok ? 'done' : 'fail' })
  }
  const takeAsk = () => {
    if (mine.why) unavailable(mine.why, 'idle')
    else void send(mine.take(), 'I’ll answer')
  }
  const summarize = () => {
    if (deputy?.summary_off) unavailable(deputy.summary_off, 'idle')
    else void send(run('deputy-summary'), 'Summarize')
  }
  const unread = entry?.in === 'summary' && isUnread(entry.row) ? entry.row : undefined
  const markRead = () => unread && void send(run('deputy-summary-read', { id: unread.id }), 'Read')
  const write = () => {
    desk.setTab('activity')
    requestAnimationFrame(() => composerOf()?.focus())
  }

  // A Land ask with findings offers Fix all; the card's own button does it.
  const fixesAll = desk.tab === 'now' && !askHeld && !!move?.asking && !!issue?.ask?.findings?.some(fixable)
  const fixAll = () => {
    const button = document.querySelector<HTMLButtonElement>('[data-fix-all]:not(:disabled)')
    if (!button) return false
    button.click()
  }

  // The steward's question in the comments, answered in the comment box.
  const answersComment = !!issue && !!move && commentAsked(issue) && !move.asking && !followsUp(issue, move)

  const issueItems = (x: IssueRow): (MenuItem | false | undefined)[] => [
    ...off,
    answersComment && { label: 'Answer', icon: <MessageSquare className={i} />, onSelect: write },
    move?.stopped && {
      label: 'Resume',
      icon: <Play className={i} />,
      cmd: 'item-resume',
      args: { id: x.id },
      title: RESUME_TITLE,
    },
    ...rowActs,
    x.state !== 'merged' &&
      !move?.asking &&
      !answersComment && {
        label: move && followsUp(x, move) ? 'Follow up' : 'Comment',
        icon: <MessageSquare className={i} />,
        onSelect: write,
      },
    !!live && {
      label: 'Open run',
      icon: <ScrollText className={i} />,
      href: href('issues', 'issue', String(x.id), 'now', 'run', String(live.step.id)),
    },
    { label: 'Open details', icon: <LayoutGrid className={i} />, href: href('issues', 'issue', String(x.id)) },
    !!x.task && { label: 'Open the task', icon: <LayoutGrid className={i} />, href: href('task', x.task) },
    !closed(x) &&
      !!x.flow?.run && { label: 'Auto', icon: <AutoIcon className={i} />, cmd: 'item-auto', args: { item: x.id } },
    closed(x) && {
      label: 'Delete',
      icon: <Trash2 className={i} />,
      cmd: 'issue-delete',
      args: { id: x.id },
      title: controlTip(b.controls, 'issue-delete'),
      tone: 'fail',
      confirm: `Delete #${x.id}?`,
    },
  ]
  const pullItems = (p: PatrolPull): (MenuItem | false | undefined)[] => [
    p.take && { label: 'Take', icon: <Play className={i} />, cmd: 'pull-take', args: { number: p.number } },
    !!p.issue && {
      label: `Go to #${p.issue}`,
      icon: <LayoutGrid className={i} />,
      onSelect: () => toIssue(p.issue ?? 0),
    },
    { label: 'Open on GitHub', icon: <ExternalLink className={i} />, href: p.url },
  ]
  let acts: MenuItem[] = []
  if (issue) acts = uniqueItems(issueItems(issue))
  else if (pull) acts = uniqueItems(pullItems(pull))
  else if (cur?.kind === 'run') acts = runActs(b, cur.of)
  else if (deputy && entry) acts = deputyActs(deputy, entry, fromDeputy)

  // With its main act off, Enter says why; it never opens the details instead.
  const barred = off.length > 0 || acts.some(a => a.cmd === 'item-start' && a.disabled)
  const cmds: DeskCmds = {
    main: off.length || answersComment ? [] : ['item-start', 'pull-take', 'area-deep', 'deputy', 'deputy-summary-read'],
    labels: [
      'Answer',
      'Reply',
      'Apply',
      'Resume',
      ...acts.filter(a => a.label.startsWith('Retry ') || a.label.startsWith('Go to #')).map(a => a.label),
      'Open the run',
      'Open run',
      OPEN_RULES,
      ...(barred ? [] : ['Open details', 'Open on GitHub']),
    ],
    stops: STOPS,
    halts: HALTS,
  }

  const runs = cur?.kind === 'run' ? runOfKey(b, cur.of)?.run?.session : undefined
  // A headless `call` session has no terminal.
  const session = b.sessions.find(s => !s.call && (issue ? stepOf(s)?.item === cur?.of : s.name === runs))

  // A filed issue is picked once the board has it.
  const landFiled = useEffectEvent((id: number) => {
    setFiled(undefined)
    toIssue(id)
  })
  const arrived = filed !== undefined && b.steward.issues.some(x => x.id === filed) ? filed : undefined
  useEffect(() => {
    if (arrived === undefined) return
    const frame = requestAnimationFrame(() => landFiled(arrived))
    return () => cancelAnimationFrame(frame)
  }, [arrived])

  const shared = cur && { item: cur, hot: !desk.hot, tab: desk.tab, onTab: desk.setTab }
  const note = acting && acting.of === cur?.of && (
    <StepNote key={actKey(acting.act)} act={acting.act} guard onClose={closeNote} />
  )
  let detail: ReactNode
  if (shared && issue)
    detail = (
      <IssueRecord
        key={cur.key}
        {...shared}
        base={issue}
        acts={rowActs}
        note={note}
        read={readOf?.(issue)}
        onAnswer={() => desk.answer()}
      />
    )
  else if (shared && pull)
    detail = <PullRecord key={cur.key} {...shared} p={pull} onIssue={() => toIssue(pull.issue ?? 0)} />
  else if (shared && deputy && entry)
    detail = (
      <DeskRecord key={cur.key} item={recordHead(entry, cur)} hot={shared.hot} fill paper={entry.in === 'summary'}>
        <DeputyRecord d={deputy} e={entry} acts={acts} onIssue={fromDeputy} />
      </DeskRecord>
    )
  else if (shared && cur.kind === 'run')
    detail = (
      <DeskRecord key={cur.key} item={cur} hot={shared.hot} fill>
        <div data-desk-body className={BODY}>
          <RunBody b={b} id={cur.of} />
        </div>
      </DeskRecord>
    )

  const onDeputy = desk.view === 'deputy'
  // What stands in the head of a deputy's group: the level now or the day's tokens.
  const rightOf = (group: string) => {
    if (!deputy) return undefined
    if (group === 'deputy-level')
      return <span className="text-mute">{deputy.trial ? 'trial, none chosen' : 'now ' + levelMark(deputy.level)}</span>
    const spent = { 'deputy-decisions': deputy.today_tokens, 'deputy-summaries': deputy.summary_tokens ?? 0 }[group]
    return spent !== undefined && <span className="text-mute">{kilo(spent)} today</span>
  }
  const summarizes = (
    <DeskButton
      keys="s"
      label="summarize"
      title={deputy?.summary_off || 'Summarize what happened'}
      className={deputy?.summary_off ? 'text-faint' : undefined}
      onPress={summarize}
    />
  )

  return (
    <>
      <DeskShell
        desk={desk}
        widens="issues"
        health={health}
        keys={keys}
        q={q}
        setQ={setQ}
        views={views}
        modes={{
          open: {
            items: [
              { id: 'open', label: 'open' },
              { id: 'closed', label: 'closed', count: closedCount },
            ],
            value: done ? 'closed' : 'open',
            key: 'e',
            onPick: id => showList(id === 'closed'),
          },
        }}
        modesRight={<DeskButton keys="n" label="new issue" onPress={() => setFiling(true)} />}
        tabsRight={onDeputy && deputy && summarizes}
        list={
          <DeskGroups
            groups={views[desk.view].groups}
            q={q}
            {...desk.picking}
            idOf={groupId}
            rightOf={g => rightOf(g.id)}
            mark={r => {
              if (deputy && !deputy.trial && r.key === 'level:' + deputy.level)
                return <span role="img" aria-label="on now" className="size-1.5 flex-none rounded-full bg-accent" />
              const made = r.kind === 'deputy' && deputy ? deputyEntries(deputy).find(e => e.key === r.of) : undefined
              // Its margin takes the empty column of the ages.
              if (made?.in === 'rules')
                return (
                  <span aria-hidden className="-mr-10 flex-none text-faint">
                    →
                  </span>
                )
              if (made?.in === 'decision') {
                const by = decisionBy(made.row)
                return by && <span className="flex-none text-12 text-faint">{by}</span>
              }
              const x = r.kind === 'issue' && b.steward.issues.find(y => issueKey(y.id) === r.key)
              return (
                x && (
                  <>
                    <PlanMark i={x} plain />
                    {levelChip(x)}
                  </>
                )
              )
            }}
          />
        }
        detail={detail}
        tabbed={!!issue}
        feeds={!!issue}
        acts={acts}
        cmds={cmds}
        offer={offer}
        asker={() => ({ from: leaderName(b, STEWARD), at: issue?.ask?.at })}
        terminal={session && (() => openSession(session, b.rollouts))}
        ownKeys={[
          {
            code: 'KeyN',
            once: true,
            run: () => {
              if (desk.view !== 'open') return false
              setFiling(true)
            },
          },
          { code: 'KeyG', once: true, run: toPlan },
          { code: 'KeyI', once: true, run: takeAsk },
          { code: 'KeyE', once: true, run: () => (onDeputy && unread ? void markRead() : false) },
          { code: 'KeyS', once: true, run: () => (onDeputy && deputy ? summarize() : false) },
          { code: 'KeyF', once: true, run: fixAll },
        ]}
        ownHints={[fixesAll && { keys: 'f', label: 'fix all', keep: true, onPress: fixAll }]}
        extras={[]}
        commands={[
          { label: 'New issue', icon: <Plus className={i} />, onSelect: () => setFiling(true) },
          { label: 'Deputy', icon: <Scale className={i} />, onSelect: toDeputy },
          !!deputy && {
            label: 'Summarize',
            icon: <ScrollText className={i} />,
            cmd: 'deputy-summary',
            disabled: deputy.summary_off,
          },
        ]}
        links={[
          { label: 'View closed', onSelect: () => showList(true) },
          { label: 'Banter', icon: <MessagesSquare className={i} />, href: href('issues', 'banter') },
        ]}
        landOf={anchor => landingOf(b, anchor)}
        banter={{ page: 'issues', body: <LeaderConversation role={STEWARD} headless /> }}
        filterId={FILTER_ID}
      />
      {filing && (
        <DeskDialog label="New issue" onClose={() => setFiling(false)}>
          <IssueForm
            onClose={() => setFiling(false)}
            onFiled={id => {
              setFiling(false)
              setFiled(id)
            }}
          />
        </DeskDialog>
      )}
    </>
  )
}
