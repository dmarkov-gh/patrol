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
  Trash2,
} from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import {
  Actions,
  actKey,
  Age,
  agentName,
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
  DeskPane,
  DeskRecord,
  DeskShell,
  Empty,
  FILTER_ID,
  FlatBlocks,
  go,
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
  uniqueItems,
  useAvailable,
  useControlTip,
  useDesk,
  useHeld,
  useHeldKeys,
  useLoadedBoard,
  useNow,
  type Act,
} from '../../sdk'
import { issueTrack } from './board'
import { decisionBy, DEPUTY, deputyActs, deputyEntries, DeputyRecord, RecordForm, recordHead } from './deputy'
import {
  deputyFirst,
  groupId,
  issueKey,
  issueViews,
  landingOf,
  placeOf,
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
  type ReadBanter,
} from './issue-card'
import { IssueDiff } from './issue-diff'
import { Author, PullControl, pullState, type PatrolPull } from './issues'

import type { Board, DeskCmds, DeskOffer, IssueRow, MenuItem, RecordTab, StepAct } from '../../sdk'

const VIEWS: IssueView[] = ['open', 'closed', 'runs', 'deputy']
const PREFIX = 'desk:issues:'
const BODY = 'flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto pb-3'

const i = 'size-3.5'

const STOPS = ['item-stop', 'issue-delete', 'deputy-standing-drop', 'Stop step', 'Close as wontfix']
const HALTS = ['item-stop', 'deputy-standing-drop', 'Stop step']

// The comment box of the picked issue, in its feed.
const composerOf = () => document.querySelector<HTMLElement>('[data-page-block="activity"] textarea')

type Shared = { item: IssueItem; hot: boolean; tab: RecordTab; onTab: (t: RecordTab) => void }

const Text = ({ id, title, children }: { id: string; title: string; children: ReactNode }) => (
  <Section id={id} title={title}>
    <div className="px-3 py-2.5">{children}</div>
  </Section>
)

// The issue's track with its facts and actions, then what it asks, why it waits and its texts; its feed under it.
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
                {issue.changed_note && (!live || issue.state === 'landed') ? (
                  <ChangedNote i={issue} />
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
      {tab !== 'diff' && (
        <DeskFeedPane
          count={talk.count}
          open={tab === 'activity'}
          folded={item.yours && !commentAsked(issue)}
          onToggle={() => onTab(tab === 'activity' ? 'now' : 'activity')}
        >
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

const FORM_HINTS = [
  { keys: '⏎', label: 'adds', keep: true },
  { keys: 'esc', label: 'leaves', keep: true },
]

type NewRecordProps = {
  onTyping: (on: boolean) => void // whether the field has the focus
  onClose: () => void
}

// The form of a new rule of the user's for the deputy, under the picked record.
function NewRecord({ onTyping, onClose }: NewRecordProps) {
  return (
    <DeskPane title="New rule">
      <div
        className="flex flex-col gap-1.5 px-3 pb-3"
        onFocus={e => onTyping(e.target.matches('textarea'))}
        onBlur={() => onTyping(false)}
      >
        <RecordForm onClose={onClose} />
        <p className="text-12 text-faint">⏎ adds · esc leaves</p>
      </div>
    </DeskPane>
  )
}

const focusForm = () =>
  requestAnimationFrame(() => document.querySelector<HTMLElement>('[data-deputy-form] textarea')?.focus())

type IssueDeskProps = {
  q: string
  setQ: (q: string) => void
  keys?: boolean
  readOf?: (i: IssueRow) => ReadBanter
}

// The Issues page's desk in Bridge: what waits, runs and is queued, the closed issues and the steward's runs on the left,
// the picked record and its feed on the right. `keys` off keeps the UI kit's desks silent, and `readOf` stands in there
// for the banter route.
export function IssueDesk({ q, setQ, keys = true, readOf }: IssueDeskProps) {
  const b = useLoadedBoard()
  const [filing, setFiling] = useState(false)
  const [filed, setFiled] = useState<number>()
  const [acting, setActing] = useState<{ of: string; act: StepAct }>()
  const [adding, setAdding] = useState(false)
  const [typing, setTyping] = useState(false)
  const can = useAvailable()
  const views = issueViews(b, q)
  const desk = useDesk<IssueItem, IssueView>({
    prefix: PREFIX,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: v, rows: views[v].groups.flatMap(g => g.rows) }),
  })
  const { cur } = desk
  const issue = cur?.kind === 'issue' ? b.steward.issues.find(x => String(x.id) === cur.of) : undefined
  const pull = cur?.kind === 'pull' ? b.patrol_pulls?.find(p => String(p.number) === cur.of) : undefined
  const move = issue && issueMove(b, issue)
  const { deputy } = b
  const entry = cur?.kind === 'deputy' ? deputy && deputyEntries(deputy).find(e => e.key === cur.of) : undefined

  const askHeld = useHeld(issue?.ask?.id).held
  const fileId = applyable(b, issue)?.id
  const fileHeld = useHeld(fileId === undefined ? undefined : 'proposal:' + fileId).held
  const steps = useHeldKeys((move?.stepAsks ?? []).map(a => stepHold(a.id)))
  const { offer, off } = waitsOf(b, issue, { ask: askHeld, file: fileHeld, steps }, can.reason)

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
  // An issue off the board still has its page.
  const fromDeputy = (id: number) => (placeOf(b, id) ? toIssue(id) : go('issues', 'issue', String(id)))
  const toDeputy = () => desk.land({ view: 'deputy', key: deputyFirst(b) })
  const addRule = () => {
    if (desk.view !== 'deputy') toDeputy()
    setAdding(true)
    focusForm()
  }
  const closeRule = () => {
    setAdding(false)
    setTyping(false)
    desk.toList()
  }
  const write = () => {
    desk.setTab('activity')
    requestAnimationFrame(() => composerOf()?.focus())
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

  // With its main act off, Enter says why; it never opens the page instead.
  const barred = off.length > 0 || acts.some(a => a.cmd === 'item-start' && a.disabled)
  const cmds: DeskCmds = {
    main: off.length || answersComment ? [] : ['item-start', 'pull-take', 'area-deep', 'deputy'],
    labels: [
      'Answer',
      'Reply',
      'Apply',
      'Resume',
      ...acts.filter(a => a.label.startsWith('Retry ') || a.label.startsWith('Go to #')).map(a => a.label),
      'Open the run',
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
      <DeskRecord key={cur.key} item={recordHead(entry, cur)} hot={shared.hot} fill>
        <DeputyRecord d={deputy} e={entry} acts={acts} />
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
  // What stands in the head of a deputy's group: the level now, the way to a new rule or the day's tokens.
  const rightOf = (group: string) => {
    if (!deputy) return undefined
    if (group === 'deputy-level')
      return <span className="text-mute">{deputy.trial ? 'trial, none chosen' : 'now ' + deputy.level}</span>
    if (group === 'deputy-standing') return <DeskButton keys="n" label="add" onPress={addRule} />
    return group === 'deputy-decisions' && <span className="text-mute">{kilo(deputy.today_tokens)} today</span>
  }

  return (
    <>
      <DeskShell
        desk={desk}
        keys={keys}
        q={q}
        setQ={setQ}
        views={views}
        tabsRight={!onDeputy && <DeskButton keys="n" label="new issue" onPress={() => setFiling(true)} />}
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
              if (made?.in === 'decision') {
                const by = decisionBy(made.row)
                return by && <span className="flex-none text-12 text-faint">{by}</span>
              }
              const x = r.kind === 'issue' && b.steward.issues.find(y => issueKey(y.id) === r.key)
              return x && levelChip(x)
            }}
          />
        }
        detail={
          onDeputy && adding ? (
            <>
              {detail}
              <NewRecord onTyping={setTyping} onClose={closeRule} />
            </>
          ) : (
            detail
          )
        }
        tabbed={!!issue}
        feeds={!!issue}
        acts={acts}
        cmds={cmds}
        offer={offer}
        asker={() => ({ from: leaderName(b, STEWARD), at: issue?.ask?.at })}
        terminal={session && (() => openSession(session, b.rollouts))}
        ownKeys={[
          { code: 'KeyN', once: true, run: () => (onDeputy ? addRule() : setFiling(true)) },
          { code: 'KeyP', once: true, run: toDeputy },
        ]}
        ownHints={[]}
        typing={onDeputy && adding && typing ? FORM_HINTS : undefined}
        extras={[]}
        commands={[
          { label: 'New issue', icon: <Plus className={i} />, onSelect: () => setFiling(true) },
          { label: 'Deputy', icon: <Scale className={i} />, onSelect: toDeputy },
          { label: `Add a rule for the ${agentName(DEPUTY)}`, icon: <Plus className={i} />, onSelect: addRule },
        ]}
        links={[
          { label: 'Board', icon: <LayoutGrid className={i} />, href: href('issues', 'board') },
          { label: 'Banter', icon: <MessagesSquare className={i} />, href: href('issues', 'banter') },
        ]}
        landOf={anchor => landingOf(b, anchor)}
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
