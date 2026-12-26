import clsx from 'clsx'
import { Check, Copy, Play, RotateCw, ScrollText } from 'lucide-react'
import { useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

import {
  Actions,
  actKey,
  Age,
  AgentAsk,
  agentName,
  answerAsk,
  answerConfirm,
  ApprovalDiamond,
  approvalsOf,
  askOf,
  AskPort,
  Author,
  Banter,
  banterOrder,
  bindLabel,
  boardProposals,
  Bullets,
  ChangedNote,
  checksOf,
  closed,
  Cmd,
  CommandBlock,
  CommandErrors,
  commentIssue,
  CommentView,
  Composer,
  copyToClipboard,
  CostChip,
  Critter,
  dataUrl,
  DeputyDue,
  doersOf,
  DoerTalk,
  Dot,
  draftLine,
  Empty,
  errorText,
  FeedEvent as Event,
  feedStamp,
  FileList,
  first,
  fixable,
  Fold,
  getIssue,
  getIssueBanter,
  goHash,
  GroomBody,
  GroomChangeList,
  HaltCap,
  hasCost,
  HeadChips,
  heldForReason,
  href,
  isGroom,
  isOpen,
  isResult,
  ItemHead,
  ItemHero,
  itemMovesOf,
  judgeChip,
  leaderName,
  Md,
  Meta,
  MoveBlock,
  moveChip,
  onTailnet,
  onUser,
  OutwardConfirm,
  PageBody,
  PageHead,
  PageTop,
  PickList,
  PlanMark,
  planOfIssue,
  ProposalActions,
  ProposalSummary,
  RecordBox,
  recordKey,
  RecordLink,
  recordHref,
  RecordPeek,
  RefusedRead,
  relatedOf,
  routed,
  RowFrame,
  Section,
  setPersistent,
  ShowMore,
  StageTrack,
  stagesOfAll,
  stateLabel,
  stateTone,
  landedCheck,
  StepNote,
  stepRole,
  STEWARD,
  stewardAsked,
  textAnchor,
  TextBlock,
  TextLinks,
  toIssueRow,
  ToneText,
  totalsOf,
  Until,
  useAnchor,
  useAnchorFlash,
  banterAnchor,
  useAvailable,
  useBefore,
  useCopied,
  useDeskKeys,
  useDue,
  useHeld,
  useHeldCommand,
  useItemDocs,
  useLoadedBoard,
  useNow,
  usePanel,
  usePersistent,
  useRoute,
  useSteward,
  useWindow,
  Viewer,
  WaitUserAction,
  Who,
  type Files,
  type FindingPick,
  type ReadWindow,
} from '../../sdk'
import { Switch, SwitchButton } from '../../sdk/patrol'
import { placeCrew, useIssueCrew } from './hero'
import { issueHead, issueTrack } from './board'
import { DEPUTY, deputyLook, deputySpot } from './deputy'
import { IssueActions, issueFacts, levelChip, RESUME_TITLE, useIssueActions, WaitLine } from './issue-actions'
import { IssueBus, IssueDeliveries, IssueMessages, widgetRow } from './issue-bus'
import { IssueDiff } from './issue-diff'
import { LiveRun, liveRunOf, openStep } from './live-run'

import type {
  ActList,
  ApprovalView,
  Ask,
  AskChoice,
  BanterEntry,
  BanterPage,
  Board,
  DocVersion,
  Draft,
  FeedComment,
  FeedLine,
  IssueRow,
  ItemView,
  Proposal,
  StepAct,
  Tone,
} from '../../sdk'

// The step an item waits to start while it is held.
export const frozenStep = (step: string) => (
  <div className="min-w-0 text-12h">
    <ToneText tone="idle">Frozen: waits to start {step}</ToneText>
  </div>
)

// The line under the actions: why an open breakage holds the issue, else the step it waits to start; none for `said`,
// the reason the Bridge hero's act line already says.
function heldLine(i: IssueRow, said?: string) {
  const f = i.flow
  if (f?.held_for?.length) {
    const reason = heldForReason(f.held_for)
    return (
      reason !== said && (
        <div className="min-w-0 text-12h">
          <ToneText tone="idle">{reason}</ToneText>
        </div>
      )
    )
  }
  return f?.frozen && frozenStep(f.frozen)
}

function Box({ tone, title, children }: { tone: Tone; title: ReactNode; children: ReactNode }) {
  return (
    <div className={clsx('bg-t-soft ring-t min-w-0 rounded-xl px-3 py-2.5', 't-' + tone)}>
      <div className="tone mb-1 text-meta font-semibold">{title}</div>
      {children}
    </div>
  )
}

export const openFilesOf = (b: Board, i: IssueRow) => boardProposals(b, 'issue:' + i.id).filter(isOpen)

// Why a file has no Apply here.
export const applyOff = (p: Proposal): string | undefined =>
  p.error ||
  (p.cut
    ? `Too long to show whole here: run scripts/patrol proposal apply ${p.id} from the patrol repo root`
    : undefined)

// The open files outside git the land did not write, with Apply and Reject, whatever the issue's state.
export function IssueFiles({ files }: { files: Proposal[] }) {
  const desk = useContext(OutwardConfirm)
  return (
    <div id="issue-files" data-ask="files" className="bg-t-soft ring-t t-you min-w-0 rounded-xl px-3 py-2.5">
      <div className="tone mb-1 text-12 leading-4 font-medium">Files for you</div>
      <div className="flex flex-col gap-2">
        {files.map(p => (
          <RecordBox key={p.id} className="flex min-w-0 flex-col gap-1.5">
            <ProposalSummary p={p} />
            {p.failed && <span className="tone t-fail min-w-0 text-12 break-words">{p.failed}</span>}
            <div className="flex flex-wrap items-center gap-1.5">
              <ProposalActions p={p} />
            </div>
            {desk && p.cut && !p.error && <p className="text-12h break-words text-mute">{applyOff(p)}</p>}
          </RecordBox>
        ))}
      </div>
    </div>
  )
}

const Row = widgetRow

const APPROVAL_TONE: Record<ApprovalView['state'], Tone> = {
  'not asked': 'idle',
  open: 'work',
  approved: 'done',
  reworked: 'idle',
  outdated: 'idle',
  answered: 'idle',
  wontfix: 'fail',
}

// The issue's approvals, a row each: bind, approver, the step it covers and its state.
export function Approvals({ i }: { i: IssueRow }) {
  const rows = approvalsOf(i)
  const panel = usePanel()
  if (!rows.length) return null
  return (
    <Section id="issue-approvals" title="Approvals" count={rows.length} fixed flush>
      <ul className="divide-y divide-line">
        {rows.map(a => {
          const asked = i.flow?.approvals?.find(x => x.bind === a.bind)?.asked
          return (
            <Row
              key={a.bind}
              panel={panel}
              marker={<ApprovalDiamond a={a} />}
              title={a.bind.replace(':', ' ')}
              sub={
                <>
                  {a.by === 'user' ? 'You' : agentName(a.by)}
                  {a.step && (
                    <>
                      {' · covers '}
                      {asked ? (
                        <a
                          href={href('issues', 'issue', String(i.id)) + '#step-' + asked}
                          className="font-mono text-accent hover:underline"
                        >
                          {a.step}
                        </a>
                      ) : (
                        <span className="font-mono">{a.step}</span>
                      )}
                    </>
                  )}
                </>
              }
              state={
                <ToneText tone={a.state === 'open' && onUser(a) ? 'you' : APPROVAL_TONE[a.state]}>{a.state}</ToneText>
              }
            />
          )
        })}
      </ul>
    </Section>
  )
}

// The option buttons of an open ask, beside the box's Send only on an ask with no reply option: each answers with the draft and its files; a switch option folds into the one before it.
function AskOptions({
  ask,
  triage,
  who,
  d,
  held,
  picks = NO_PICKS,
}: {
  ask: Ask
  triage?: boolean
  who: string
  d: Draft
  held?: boolean
  picks?: Picks
}) {
  const desk = useContext(OutwardConfirm)
  const findings = ask.findings ?? []
  const at = (p: FindingPick) => findings.map((_, k) => k).filter(k => picks[k] === p)
  const fix = at('fix')
  const accept = at('accept')
  const open = listsFindings(ask) ? findings.filter(f => !f.routed).length : 0
  const summary = fix.length
    ? `Land is off: ${String(fix.length)} to fix, ${String(open - fix.length)} accepted`
    : `Land leaves all ${String(open)} as is`
  const can = useAvailable()
  const [turned, setTurned] = useState<Partial<Record<string, boolean>>>({})
  const choices = ask.options.flatMap((o, k): Choice[] => {
    if (o.switch) return []
    const next = ask.options[k + 1]
    const toggle = next?.switch ? next : undefined
    const on = !!toggle && (!!toggle.required || (turned[toggle.key] ?? !!toggle.on))
    const key = toggle && on ? toggle.key : o.key
    const reply = o.action === 'reply'
    let tone: Choice['tone']
    if (gives(o)) tone = 'done'
    else if (o.action === 'drop') tone = 'fail'
    return [
      {
        o,
        toggle,
        on,
        key,
        label: key === o.label ? key : `${key} · ${o.label}`,
        confirm: answerConfirm('issue', o.action, { key }),
        tone,
        write: reply && !d.text && !fix.length,
        off: offReason(o, d, fix.length),
        press: () =>
          d.submit(
            async (text, files) => {
              const ok = await (reply && fix.length + accept.length > 0
                ? answerAsk(ask.id, key, text, files, fix, accept)
                : answerAsk(ask.id, key, text, files))
              if (ok) setPersistent(picksKey(ask.id), '')
              return ok
            },
            open > 0 ? { picks } : undefined,
          ),
      },
    ]
  })
  const stop = held ? SKETCH_OPEN : can.reason
  const takesNone = choices.some(c => c.off === TAKES_NONE)
  const off = stop ?? (open > 0 && !takesNone ? summary : offLine(choices, !!d.text))
  const says = (desk || open > 0) && off && !d.busy
  return (
    <>
      <AskPort
        id={String(ask.id)}
        ask={ask.id}
        question={ask.question}
        choices={choices}
        draft={draftLine(d)}
        blocked={stop ?? (d.busy ? 'Answer sent' : undefined)}
      />
      {choices.map(c => (
        <AskButton
          key={c.o.key}
          c={c}
          onTurn={on => c.toggle && setTurned({ ...turned, [c.toggle.key]: on })}
          triage={triage}
          who={who}
          busy={d.busy}
          held={held}
        />
      ))}
      {says && <p className="basis-full text-12h break-words text-mute">{off}</p>}
    </>
  )
}

type AskOption = Ask['options'][number]

// An answer that lets the work through.
const gives = ({ action }: AskOption) => action === 'land' || action === 'approve' || action === 'accept'

// An option as its button and as a choice of the desk's question menu. `key` is what it sends now: the switch's own
// while `on`.
type Choice = AskChoice & { o: AskOption; toggle?: AskOption; on: boolean }

export const SKETCH_OPEN = "The designer's chat on this issue is open; answer once it closes"
const TAKES_NONE = 'takes no comment or files: clear them, or answer with them'

type Picks = Partial<Record<number, FindingPick>>

const NO_PICKS: Picks = {}

const picksKey = (ask?: number) => `ask-picks:${String(ask ?? 0)}`

// A Land ask lists its findings to pick.
const listsFindings = (ask: Ask) => !!ask.findings?.length && ask.options.some(o => o.action === 'land')

function offReason(o: AskOption, d: Draft, fix: number): string | undefined {
  if (o.action !== 'reply' && !d.empty) return TAKES_NONE
  return o.action === 'land' && fix ? 'findings are picked to fix: Rework sends them' : undefined
}

// Why some buttons are off, in one line.
function offLine(choices: Choice[], typed: boolean): string | undefined {
  const keys = (list: Choice[]) => list.map(c => c.o.key).join(', ')
  const none = choices.filter(c => c.off === TAKES_NONE)
  if (none.length) return `${keys(none)}: ${TAKES_NONE}`
  const write = typed ? [] : choices.filter(c => c.write)
  return write.length ? `${keys(write)}: type a text first` : undefined
}

function AskButton({
  c,
  onTurn,
  triage,
  who,
  busy,
  held,
}: {
  c: Choice
  onTurn: (on: boolean) => void
  triage?: boolean
  who: string
  busy: boolean
  held?: boolean
}) {
  const before = useBefore()
  const panel = usePanel()
  const [armed, setArmed] = useState(false)
  const { o, toggle, on } = c
  let tip = triage && o.action === 'reply' ? `Reply: the reply box goes back to ${who}'s triage` : o.label
  if (held) tip = SKETCH_OPEN
  else if (c.write) tip += ' · type it first'
  else if (c.off) tip += ' · ' + c.off
  const split = !!toggle && !before
  const button = (
    <Cmd
      key={c.key}
      cmd=""
      size="md"
      label={o.key}
      busy={busy}
      inert={c.write || !!c.off || held}
      title={tip}
      solid={gives(o)}
      tone={c.tone}
      confirm={answerConfirm('issue', o.action)}
      outward={c.confirm}
      className={clsx(
        'phone:h-auto phone:min-h-[44px]',
        split && 'min-w-0 flex-1 justify-center rounded-r-none !px-1 shadow-none phone:!px-3',
      )}
      onArm={setArmed}
      onPress={c.press}
    />
  )
  if (!toggle) return button
  if (before)
    return (
      <span className="inline-flex items-center gap-1 rounded-xl border border-line pr-1">
        {button}
        <Switch label="reload" on={on} onChange={onTurn} disabled={busy} title={toggle.label} />
      </span>
    )
  // One split button, of a fixed width off the phone: Land, then the ⟳ toggle, lit while the land reloads and fixed lit when it must.
  const must = !!toggle.required
  // Picks to fix put both halves out, drawn as one button that is off.
  const dead = !!c.off && c.off !== TAKES_NONE
  const locked = must || busy || held || dead
  return (
    <span
      className={clsx(
        armed && !panel && 'armed',
        't-done tone inline-flex h-8 w-[86px] flex-none items-stretch rounded-lg phone:h-auto phone:min-h-[44px] phone:w-auto',
        !dead && 'shadow-sm',
      )}
    >
      {button}
      <SwitchButton
        on={on}
        aria-label="reload"
        aria-disabled={locked || undefined}
        title={must ? 'This land reloads patrol' : toggle.label}
        onClick={() => !locked && onTurn(!on)}
        className={clsx(
          'flex w-7 flex-none items-center justify-center rounded-r-lg transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--on-t)] focus-visible:ring-inset',
          dead && 'border-y border-r border-line bg-panel text-mute',
          !dead && 'border-l border-[color-mix(in_srgb,var(--on-t)_25%,transparent)]',
          !dead && on && 'bg-[var(--t)] text-[var(--on-t)]',
          !dead &&
            !on &&
            'bg-[color-mix(in_srgb,var(--t)_45%,var(--panel))] text-[color-mix(in_srgb,var(--on-t)_55%,transparent)]',
          locked ? 'cursor-default' : 'cursor-pointer hover:brightness-110',
        )}
      >
        <RotateCw className={clsx('size-3.5 transition-transform duration-200', on && 'rotate-180')} />
      </SwitchButton>
    </span>
  )
}

// The echo of a sent file until the board shows it: an image as a screenshot, a document as sending.
async function echoOf(files: File[]): Promise<Files> {
  const sent = await Promise.all(
    files.map(async (f): Promise<Files[number]> => ({
      kind: f.type.startsWith('image/') ? 'image' : 'doc',
      url: await dataUrl(f),
      name: f.name,
      local: true,
    })),
  )
  const pics = sent.filter(f => f.kind === 'image').map((f, k) => ({ ...f, name: `You · Screenshot ${k + 1}` }))
  return [...pics, ...sent.filter(f => f.kind === 'doc')]
}

function CommentBox({
  id,
  ask,
  bare,
  triage,
  askStep,
  followUp,
  held,
  picks,
  onSent,
}: {
  id: number
  picks?: Picks
  ask?: Ask
  bare?: boolean
  triage?: boolean
  askStep?: string
  followUp?: boolean
  held?: boolean
  onSent: (text: string, files: Files) => void
}) {
  const b = useLoadedBoard()
  const who = leaderName(b, STEWARD)
  const reply = ask?.options.find(o => o.action === 'reply')
  const replyOnly = !!reply
  let hint = 'a question'
  if (askStep === 'groom') hint = 'Rework to rewrite the card with your answers, a question or changes'
  else if (triage) hint = 'Answer to send the reply back to triage'
  else if (reply) {
    hint =
      reply.key === 'Rework' ? 'Rework to send the issue back with these changes' : `${reply.key} to say what to do`
  }
  const send = async (text: string, files: File[]) => {
    const echo = await echoOf(files)
    const ok = await commentIssue(id, text, files)
    if (ok) onSent(text, echo)
    return ok
  }
  const sendTip = (empty: boolean) => {
    if (followUp) return empty ? 'Empty · describe the follow-up' : 'Files a new issue linked to this one'
    return empty ? 'Empty · type a question' : `Ask ${who}; the ask stays open and nothing is redone`
  }
  return (
    <Composer
      draft={`issue:${id}:${followUp ? 'followup' : 'comment'}`}
      label={followUp ? 'Describe a follow-up issue' : `Write to ${who}`}
      placeholder={followUp ? 'it files a new issue linked to this one' : hint}
      bare={bare}
      ask={ask?.id}
      sendLabel={followUp ? 'Follow up' : 'Send'}
      sendTip={sendTip}
      onSend={replyOnly ? undefined : send}
      actions={
        ask && (d => <AskOptions key={ask.id} ask={ask} triage={triage} who={who} d={d} held={held} picks={picks} />)
      }
    />
  )
}

type FullIssue = {
  issue?: IssueRow
  pending: boolean
  missing: boolean // there is no such issue
  err?: string
  retry: () => void
}

type GotIssue = { id: number; k: string; full?: ItemView; missing?: boolean; err?: string }

// The board's summary with all of the issue, fetched again on each move of the summary, the last full record kept
// while a fetch runs. `wanted` names an issue the board may not list.
export function useFullIssue(base?: IssueRow, wanted?: number): FullIssue {
  const id = base?.id ?? wanted
  const summary = base ? !!base.flow && !base.flow.steps : id !== undefined
  const [tries, setTries] = useState(0)
  const k = [id, feedStamp(base?.flow), base?.flow?.updated, tries].join('\0')
  const [got, setGot] = useState<GotIssue | null>(null)
  useEffect(() => {
    if (!summary || id === undefined) return
    const ctrl = new AbortController()
    getIssue(id, ctrl.signal)
      .then(full => setGot(full.id === id ? { id, k, full } : { id, k, missing: true }))
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        const missing = e instanceof RefusedRead && e.status === 404
        setGot(was => ({ id, k, full: was?.id === id ? was.full : undefined, missing, err: errorText(e) }))
      })
    return () => ctrl.abort()
  }, [summary, id, k])
  const same = got?.id === id ? got : null
  const full = same?.full
  const issue = useMemo(() => {
    if (!base) return full && toIssueRow(full)
    if (!base.flow || !full) return base
    const { docs, steps, asks, comments, artifacts, events, calls, body, files } = full
    return {
      ...base,
      ...toIssueRow({
        ...base.flow,
        docs,
        steps,
        trail: base.flow.trail ?? full.trail,
        asks,
        comments,
        artifacts,
        events,
        calls,
        body,
        files,
        lean: false,
      }),
    }
  }, [base, full])
  return {
    issue,
    pending: summary && !full && !same?.err && !same?.missing,
    missing: !issue && (id === undefined || !!same?.missing),
    err: same?.k === k ? same.err : undefined,
    retry: () => setTries(n => n + 1),
  }
}

const idLead = (i: IssueRow) => <span className="font-mono text-body text-accent">#{i.id}</span>

const stateChip = (i: IssueRow, counts: Parameters<typeof stateLabel>[1]) => (
  <span key="s">
    <ToneText tone={stateTone(i)}>{stateLabel(i, counts)}</ToneText>
    {closed(i) && i.closed_at ? (
      <>
        {' '}
        <Age epoch={i.closed_at ?? 0} className="text-time text-faint" />
      </>
    ) : null}
  </span>
)

const sourceChips = (i: IssueRow) => [i.category, i.size && 'size ' + i.size, <Author key="who" who={i.source} />]

// The plan the issue is an item of, `g` its key in Bridge.
function PlanChip({ i }: { i: IssueRow }) {
  const panel = usePanel()
  return (
    <span className="inline-flex max-w-full items-center gap-1.5">
      <PlanMark i={i} />
      {!panel && recordKey('g')}
    </span>
  )
}

const taskChip = (i: IssueRow) =>
  i.task && (
    <a key="t" href={href('task', i.task)} className="font-mono text-accent">
      {i.task}
    </a>
  )

const ageChip = (i: IssueRow) => <Age key="age" epoch={i.at} className="text-time text-faint" />

// The deputy on the issue's question, for a head: the time left before it takes the question, or that it judges.
const useDeputyChip = (i?: IssueRow) =>
  useDue(i) && i ? <DeputyDue key="due" i={i} ring narrows /> : i && judgeChip(i)

// The issue page's head: crumbs and buttons, the whole title, one line of chips, the track with its facts and the links to its texts.
function IssueHead({
  i,
  now,
  accept,
  onAct,
  texts,
}: {
  i: IssueRow
  now: number
  accept: boolean
  onAct: (a: StepAct) => void
  texts: ReactNode
}) {
  const b = useLoadedBoard()
  const counts = useSteward()
  const here = placeCrew(undefined, [i], b.sessions).get(String(i.id)) ?? []
  const actions = useIssueActions(i, accept, onAct, true)
  const live = !closed(i)
  const panel = usePanel()
  const plan = planOfIssue(i)
  const chip = useDeputyChip(i)
  const mine = useTakeAsk(i)
  useDeskKeys(
    [
      { code: 'KeyG', once: true, run: () => (plan ? goHash(plan.href) : false) },
      { code: 'KeyI', once: true, run: () => (mine.offered ? void mine.take() : false) },
    ],
    !panel && (!!plan || mine.offered),
  )
  return (
    <ItemHead
      lead={idLead(i)}
      title={first(i.text)}
      actions={actions}
      keep={[stateChip(i, counts), chip, levelChip(i), moveChip(i)]}
      chips={[plan && <PlanChip key="plan" i={i} />, ...sourceChips(i), taskChip(i), ageChip(i)]}
      stats={i.flow?.stats}
      now={now}
      stepper={live && <StageTrack t={issueTrack(i, stagesOfAll([i]), here)} head={issueHead(i, here)} />}
      status={live ? issueFacts(i, now) : []}
      texts={texts}
    />
  )
}

// The issue in the first of its columns: its id and buttons, the whole title, the track, a line of chips and the facts.
export function IssueColumnHead({ i, now, acts }: { i: IssueRow; now: number; acts: ActList }) {
  const b = useLoadedBoard()
  const chip = useDeputyChip(i)
  const counts = useSteward()
  const here = placeCrew(undefined, [i], b.sessions).get(String(i.id)) ?? []
  const live = !closed(i)
  const idle = live && !here.length && !openStep(i)
  const facts = [...issueFacts(i, now), idle && 'no step running'].filter(Boolean)
  // A note opened from the menu keeps the focus the menu gives back.
  const toNote = (e: Event) => {
    const field = document.querySelector<HTMLElement>('[data-issue-note] input')
    if (!field) return
    e.preventDefault()
    field.focus()
  }
  return (
    <div className="flex flex-col gap-0.5 px-3 pt-1.5 pb-1">
      <div className="flex min-w-0 items-start gap-2 text-meta text-mute">
        <div className="flex min-h-7 min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          {idLead(i)}
          <HeadChips items={[stateChip(i, counts), chip, levelChip(i), moveChip(i)]} />
        </div>
        {live && (
          <div className="flex flex-none items-center gap-1.5">
            <HaltCap value="x">
              <Actions acts={acts} spacer={false} onMenuClose={toNote} />
            </HaltCap>
          </div>
        )}
      </div>
      <h2 className="font-sans text-prose leading-snug font-semibold break-words">{first(i.text)}</h2>
      {live && <StageTrack t={issueTrack(i, stagesOfAll([i]), here)} />}
      <Meta
        items={[
          ...sourceChips(i),
          planOfIssue(i) && <PlanChip key="plan" i={i} />,
          taskChip(i),
          ageChip(i),
          hasCost(i.flow?.stats) && <CostChip key="cost" stats={i.flow?.stats} now={now} />,
        ]}
      />
      {facts.length > 0 && <div className="text-meta leading-snug break-words text-mute">{facts.join(' · ')}</div>}
    </div>
  )
}

// An open step patrol runs itself says it runs, an agent's step with no session says so.
function idleLineOf(i: IssueRow): string | undefined {
  const open = openStep(i)
  if (!open) return undefined
  return (open.role || stepRole(open.step)) === 'patrol' ? `${open.step} running` : `${open.step} step, no session`
}

// The agent at work on the issue with its recent talk with patrol, else why nothing moves.
function IssueAgent({ i }: { i: IssueRow }) {
  const b = useLoadedBoard()
  if (closed(i)) return null
  const s = doersOf(b, i.id)[0]
  if (!s) {
    if (i.flow?.wait) return <WaitLine i={i} />
    const line = idleLineOf(i)
    return line ? <p className="text-12h text-mute">{line}</p> : null
  }
  const line = s.agents?.[0]?.desc ?? i.flow?.wait
  if (!liveRunOf(b, i)) return <DoerTalk s={s} line={line} />
  return (
    <>
      {i.flow?.wait && <p className="text-12h break-words text-mute">{i.flow.wait}</p>}
      <DoerTalk s={s} talkOnly />
      <LiveRun i={i} />
    </>
  )
}

// An open issue's hero: the running step's agent, else the steward at rest; the head draws its title, track and actions.
function IssueHero({ i }: { i: IssueRow }) {
  const b = useLoadedBoard()
  const counts = useSteward()
  const s = doersOf(b, i.id)[0]
  const panel = usePanel()
  // Bridge has no WaitLine under the hero.
  const idleLine = panel || s ? undefined : idleLineOf(i)
  // A landed issue runs nothing: `work` would draw the scene at work, `idle` would put it to sleep and say `All clear`.
  const settled = i.state === 'landed' && !i.flow?.held
  const word = { state: stateLabel(i, counts), tone: settled ? ('done' as const) : stateTone(i) }
  // The scene's words take their own tone, never the critter's `done`; ItemHero draws a `work` one grey.
  let say: typeof word | { state: string; tone: 'you' | 'work' } = word
  if (settled)
    say = landedCheck(i)?.user ? { state: 'Waits for you', tone: 'you' } : { state: word.state, tone: 'work' }
  return (
    <ItemHero
      c={i.flow}
      idle={{ role: 'steward', critter: { kind: 'steward', name: 'steward' } }}
      word={word}
      say={say}
      bare
      untitled
      line={s?.agents?.[0]?.desc ?? i.flow?.wait ?? idleLine}
      spots={[b.deputy && deputySpot(b.deputy, i.id)]}
    />
  )
}

const revOf = (doc: unknown) => (doc === undefined ? '' : JSON.stringify(doc))

// An issue's versions of a document: the fetched ones, else the card's latest as the only one when the fetch failed.
function versionsOf(got: ReturnType<typeof useItemDocs>, i: IssueRow | undefined, kind: string): DocVersion[] {
  if (got.docs?.length || !got.err) return got.docs ?? []
  const body = i?.flow?.docs?.[kind]
  const at = kind === 'result' ? (i?.closed_at ?? 0) : (i?.flow?.updated ?? 0)
  return body === undefined ? [] : [{ version: 1, at, actor: '', body }]
}

// A version of the groom or the result as a row of the banter at its time; `last` marks the latest of its kind.
type TextRow = { block: 'groom' | 'result'; ts: number; doc: DocVersion; last: boolean }

function textRows(vs: DocVersion[], block: TextRow['block']): TextRow[] {
  const ok = vs.filter(d => (block === 'groom' ? isGroom(d.body) : isResult(d.body)))
  return ok.map((doc, n) => ({ block, ts: doc.at, doc, last: n === ok.length - 1 }))
}

function TextRowView({ i, r, panel }: { i: IssueRow; r: TextRow; panel?: boolean }) {
  const { doc } = r
  if (r.block === 'groom' && isGroom(doc.body)) {
    return (
      <TextBlock
        kind="groom"
        version={doc.version}
        slot={<Who who={doc.actor || 'lead'} head />}
        label={`Groom v${doc.version}`}
        meta={doc.body.size && 'size ' + doc.body.size}
        at={doc.at}
        folded={!r.last}
        panel={panel}
      >
        <GroomChangeList changes={doc.changes ?? []} since={doc.version - 1} />
        <Fold>
          <GroomBody groom={doc.body} />
        </Fold>
      </TextBlock>
    )
  }
  if (!isResult(doc.body)) return null
  return (
    <TextBlock
      kind="result"
      version={r.last ? undefined : doc.version}
      slot={<ScrollText className="size-3.5 flex-none text-done" aria-hidden />}
      label="Patch note"
      meta={r.last && i.note && <span className="font-mono normal-case">{i.note.slice(0, 7)}</span>}
      at={doc.at}
      folded={!r.last}
      panel={panel}
    >
      <Fold>
        {doc.body.changed_note ? (
          <ChangedNote i={{ changed_note: doc.body.changed_note }} />
        ) : (
          <Bullets text={doc.body.lines.join('\n')} />
        )}
      </Fold>
    </TextBlock>
  )
}

// The page under the head: Lookout stacks the lead, the blocks and the talk; Bridge puts the lead and blocks left, the talk right, `full` under both (PageBody).
function Body({
  wide,
  lead,
  talk,
  full,
  children,
}: {
  wide: boolean
  lead: ReactNode
  talk: ReactNode
  full?: ReactNode
  children: ReactNode
}) {
  if (!wide)
    return (
      <div className="flex min-w-0 flex-col gap-3">
        {lead}
        {children}
        {talk}
      </div>
    )
  return (
    <PageBody side={talk} full={full}>
      <div className="flex min-w-0 flex-col gap-3 p-3">
        {lead}
        {children}
      </div>
    </PageBody>
  )
}

export type ReadBanter = ReadWindow<BanterEntry, BanterPage>

const IDLE: ReadBanter = () => Promise.resolve({ entries: [], total: 0, window: 0 })

// A row of the issue's banter: an entry's row or line, a text version, or the echo of a comment the user sent.
type Bantered = { key: string; x: FeedComment | FeedLine | TextRow; local?: Files }

// The banter entry an anchor names: a step, or a version of the groom or the patch note.
function entryOfAnchor(anchor: string): ((e: BanterEntry) => boolean) | undefined {
  const step = /^step-(\d+)$/.exec(anchor)
  if (step) return isStep(Number(step[1]))
  const text = ['groom', 'result'] as const
  if (!text.some(k => anchor === textAnchor(k) || anchor.startsWith(textAnchor(k) + '-v'))) return undefined
  return e =>
    (e.kind === 'groom' || e.kind === 'result') && [textAnchor(e.kind), textAnchor(e.kind, e.id)].includes(anchor)
}

// The Section an anchor is in.
function foldOfAnchor(anchor: string) {
  if (anchor === 'issue-diff') return 'issue-diff'
  return /^(text|step)-/.test(anchor) || banterAnchor(anchor) ? 'steward-timeline' : undefined
}

type IssueMove = {
  asking: boolean // its own question
  stopped: boolean // it waits for an action of the user, then Resume
  stepAsks: ReturnType<typeof askOf>[]
  kind?: string // the step that asked
  any: boolean
}

// What an issue waits for from the user.
export function issueMove(b: Board, i: IssueRow): IssueMove {
  const asking = i.state === 'asking' && !!i.ask
  const stopped = !closed(i) && i.flow?.state === 'waiting' && i.flow.waiting?.reason === WaitUserAction
  const stepAsks = closed(i)
    ? []
    : itemMovesOf(b, i.id)
        .filter(m => m.kind === 'action')
        .map(askOf)
  const kind = i.ask?.step ? i.flow?.trail?.find(s => s.id === i.ask?.step)?.step : undefined
  return { asking, stopped, stepAsks, kind, any: asking || stopped || stepAsks.length > 0 }
}

// A comment files a follow-up issue instead; on a landed issue an open ask takes the text.
export const followsUp = (i: IssueRow, { stepAsks }: Pick<IssueMove, 'stepAsks'>) =>
  ['landed', 'done', 'wontfix'].includes(i.state) && !stepAsks.length

// Skip to Land has something to land and no other button that lands it.
export function canAccept(i: IssueRow, { asking, stopped }: Pick<IssueMove, 'asking' | 'stopped'>): boolean {
  const coded = !!i.flow?.trail?.some(s => s.step === 'code' && s.result === 'done' && s.attempt === i.flow?.attempt)
  const working = !closed(i) && i.flow?.state === 'working'
  const offersLand = !!i.ask?.options?.some(o => o.action === 'land' || o.action === 'accept')
  return coded && (asking || stopped || working) && !offersLand && i.stage !== 'land'
}

export const hasDiff = (i: IssueRow, { kind }: Pick<IssueMove, 'kind'>) =>
  kind !== 'triage' && (i.state === 'working' || i.state === 'asking' || !!i.note)

// Moves with the issue's proposed files, so its diff is read again.
export const diffRev = (b: Board, i: IssueRow) =>
  boardProposals(b, 'issue:' + i.id)
    .map(p => p.id + p.state)
    .join(',')

// Why the issue stands still: the breakage or the step it waits for, its failed commands and what it is stuck on.
export function IssueStatus({ i, said }: { i: IssueRow; said?: string }) {
  const b = useLoadedBoard()
  return (
    <>
      {!closed(i) && heldLine(i, said)}
      <CommandErrors target={String(i.id)} />
      {!closed(i) && i.flow?.held && (
        <Box tone="fail" title="Stuck">
          <Fold>
            <div className="max-w-[60rem] text-body leading-relaxed break-words whitespace-pre-wrap">{i.flow.held}</div>
          </Fold>
          <div className="mt-1.5 text-12 text-mute">
            {stewardAsked(i)
              ? `${leaderName(b, STEWARD)} asks you in the comments`
              : `${leaderName(b, STEWARD)} decides; nothing needed from you`}
          </div>
        </Box>
      )}
    </>
  )
}

// The deputy's outfit while it judges, also before its own board block says so.
const judgingName = (b: Board) => (b.deputy?.judging?.length ? deputyLook(b.deputy, Infinity).name : 'trial judging')

// The user's take of an issue's question from the deputy; `why` says why there is none to make.
export function useTakeAsk(i: IssueRow | undefined) {
  const ask = i?.ask?.id
  const hold = useHeldCommand('deputy-mine:' + ask, String(ask))
  const flow = i?.state === 'asking' && ask ? i.flow : undefined
  const taken = !!flow?.ask_taken
  const offered = !taken && !!(flow?.judge_due || flow?.judging || flow?.judge_wait)
  let why: string | undefined
  if (hold.held && offered) why = 'Sent already'
  else if (taken) why = 'Yours to answer already'
  else if (!offered) why = `No question ${agentName(DEPUTY)} would take`
  const take = () => (ask && !why ? hold.send('deputy-mine', { id: ask }) : Promise.resolve(false))
  return { offered, taken, held: hold.held, why, take }
}

// The your-move block: the issue's question with its answers, or why it stopped, then the asks of its steps.
export function AskBlock({ i, move, talk }: { i: IssueRow; move: IssueMove; talk: IssueTalk }) {
  const b = useLoadedBoard()
  const { asking, stopped, stepAsks, kind } = move
  const panel = usePanel()
  const mine = useTakeAsk(i)
  const sent = useHeld(i.ask?.id)
  // Stored by the ask, so the picks outlive the desk's tabs and rows.
  const [own, setOwn] = usePersistent<Picks>(picksKey(i.ask?.id), NO_PICKS)
  const listed = !!i.ask && listsFindings(i.ask)
  useDeskKeys(
    [
      {
        code: 'KeyF',
        once: true,
        run: () => {
          const button = document.querySelector<HTMLButtonElement>('[data-fix-all]:not(:disabled)')
          if (!button) return false
          button.click()
        },
      },
    ],
    !panel && move.asking && listed,
  )
  if (!move.any) return null
  const picks = sent.kept?.picks ?? own
  const pick = (more: Picks) => setOwn({ ...picks, ...more })
  const findings = i.ask?.findings ?? []
  const asksYou = asking || stepAsks.length > 0
  const resting = asksYou ? 'asks' : 'waits'
  const open = i.ask?.question
  const shots = talk.first?.shots
  const judged = asking && mine.offered && !!i.flow?.judging
  const deputy = agentName(DEPUTY)
  const wait = asking && mine.offered && !judged && i.flow?.judge_wait ? `${deputy} ${i.flow.judge_wait}` : ''
  const left =
    asking && !mine.taken && !judged && i.flow?.judge_left ? `${deputy} left it to you: ${i.flow.judge_left}` : ''
  const asks = asksYou ? 'asks you' : 'waits for you'
  const head = judged ? <span className="t-work tone">judging this question</span> : asks
  const yours = asking && mine.taken && <span className="text-12 text-mute">yours to answer</span>
  const due = asking && <DeputyDue i={i} ring />
  const take = asking && mine.offered && (
    <Cmd
      cmd=""
      onPress={() => void mine.take()}
      busy={mine.held}
      label="I’ll answer"
      cue={!panel && recordKey('i')}
      title={`${deputy} leaves this question to you`}
      className="phone:h-auto phone:min-h-[44px]"
    />
  )
  const row = { ask: i.ask && String(i.ask.id) }
  const said = (
    <>
      {panel && yours}
      {panel && take && (
        <div className="flex min-w-0 items-center gap-2 text-12">
          {wait ? <span className="min-w-0 text-mute">{wait}</span> : due}
          <span className="ml-auto flex-none">{take}</span>
        </div>
      )}
      {panel && left && <span className="text-12 text-mute">{left}</span>}
      {open && (
        <Md issueLinks breaks className="max-w-[60rem] text-body leading-relaxed break-words">
          {open}
        </Md>
      )}
      {shots?.files?.length ? (
        <FileList items={shots.files} link={routed(i.id, shots.view ? shots.view - 1 : undefined)} onView={() => {}} />
      ) : null}
    </>
  )
  const box = (
    <CommentBox
      id={i.id}
      ask={i.ask}
      bare
      triage={kind === 'triage'}
      askStep={kind}
      held={i.flow?.sketch === 'open'}
      picks={picks}
      onSent={talk.onSent}
    />
  )
  // Listed findings are record rows of their own, so only the box keeps the ask's row.
  const question = listed ? (
    <div className="flex min-w-0 flex-col gap-2">
      {said}
      <PickList
        findings={findings}
        picks={picks}
        held={sent.held}
        onPick={(k, p) => pick({ [k]: p })}
        onFixAll={() => pick(Object.fromEntries(findings.flatMap((f, k) => (fixable(f) ? [[k, 'fix']] : []))))}
        verb="Land"
        keyed={!panel}
        readOnly={onTailnet()}
      />
      <RecordBox row={row} className="flex min-w-0 flex-col gap-2">
        {box}
      </RecordBox>
    </div>
  ) : (
    <RecordBox row={row} className="flex min-w-0 flex-col gap-2">
      {said}
      {box}
    </RecordBox>
  )
  return (
    <MoveBlock
      id="steward-move"
      critter={judged ? { kind: DEPUTY, name: judgingName(b) } : { kind: 'steward', name: 'steward' }}
      mood={judged ? 'busy' : resting}
      nick={judged ? deputy : leaderName(b, STEWARD)}
      head={head}
      at={(asking && i.ask?.at) || (stopped && i.flow?.updated) || stepAsks[0]?.at || undefined}
      note={panel ? undefined : wait || left}
      right={
        !panel &&
        (yours || take) && (
          <>
            {yours}
            {due}
            {take}
          </>
        )
      }
    >
      {asking
        ? question
        : stopped && (
            <RecordBox
              row={{ acts: [{ label: 'Resume', cmd: 'item-resume', args: { id: i.id }, title: RESUME_TITLE }] }}
              className="flex min-w-0 flex-col gap-2"
            >
              <p className="max-w-[60rem] text-body leading-relaxed break-words">{i.flow?.waiting?.ref}</p>
              <div data-row-acts>
                <Cmd
                  cmd="item-resume"
                  args={{ id: i.id }}
                  icon={<Play className="size-3.5" />}
                  label="Resume"
                  tone="you"
                  outline
                  title={RESUME_TITLE}
                />
              </div>
            </RecordBox>
          )}
      {stepAsks.map(a => (
        <RecordBox key={a.id} row={{ ask: 'step-' + a.id, label: 'Reply' }} className="flex min-w-0 flex-col gap-1.5">
          <div className="max-w-[60rem] text-body leading-relaxed break-words">{a.text}</div>
          <AgentAsk ask={a} />
        </RecordBox>
      ))}
    </MoveBlock>
  )
}

// The checks an agent makes after the land, each with when it runs.
export function AfterLand({ i }: { i: IssueRow }) {
  if (closed(i)) return null
  return checksOf(i).map(a => (
    <div key={a.id} className="flex min-w-0 flex-col gap-1.5 px-1 text-mute">
      <div className="flex flex-wrap items-center gap-x-1.5 text-12 leading-4 font-medium text-faint *:whitespace-nowrap">
        <span>{bindLabel(a.bind, a.delay)}</span>
        <span>· {a.agent} checks</span>
        {(a.on?.count ?? 0) > 1 && (
          <span>
            · {a.seen ?? 0} of {a.on?.count} {a.on?.kind}
          </span>
        )}
        {!!a.due && (
          <span>
            · <Until epoch={a.due} />
          </span>
        )}
        <span className="inline-flex items-center gap-1">
          ·
          <RecordLink
            kind="delivery"
            id={a.id}
            href={recordHref('delivery', a.id)}
            card={<RecordPeek table="delivery" id={String(a.id)} />}
          />
        </span>
      </div>
      <div className="max-w-[60rem] text-12h leading-relaxed break-words">{a.text}</div>
      {a.command && <CommandBlock command={a.command} dir={a.dir} />}
    </div>
  ))
}

// What a closed issue says of itself with no patch note.
function ClosedNote({ i }: { i: IssueRow }) {
  if (!closed(i) || i.result || i.changed_note || !i.note) return null
  return (
    <div className="text-12h text-mute">
      Note: <span className="font-mono">{i.note}</span>
    </div>
  )
}

// The issues it relates to; the feed states split-from and merged-here with a link, so only the other relations get a row.
function RelatedIssues({ i, fixed }: { i: IssueRow; fixed?: boolean }) {
  const b = useLoadedBoard()
  const counts = useSteward()
  const panel = usePanel()
  const related = relatedOf(i, b.steward.issues)
    .filter(({ rel }) => rel !== 'Merged here')
    .sort((p, q) => p.x.id - q.x.id)
  if (!related.length) return null
  const rows = related.map(({ rel, x }) => (
    <RowFrame
      key={rel + x.id}
      compact
      to={href('issues', 'issue', String(x.id))}
      dim={closed(x)}
      lead={<Dot tone={stateTone(x)} title={stateLabel(x, counts)} />}
      titleClass="block truncate"
      title={
        <>
          <span className="text-time font-normal text-faint">{rel}</span>{' '}
          <span className="font-mono font-normal text-accent">#{x.id}</span> {first(x.text)}
        </>
      }
    />
  ))
  if (panel) return rows
  return (
    <Section id="steward-related" title="Related" count={related.length} fixed={fixed}>
      {rows}
    </Section>
  )
}

function TranscriptPath({ path }: { path?: string }) {
  const [copied, flash] = useCopied()
  if (!path) return null
  return (
    <button
      type="button"
      title={copied ? 'Copied' : 'Copy the transcript path'}
      aria-label={copied ? 'Copied' : 'Copy transcript path'}
      className="flex w-fit max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1 text-mute hover:bg-fg/10 hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
      onClick={() => void copyToClipboard(path, flash)}
    >
      {copied ? <Check className="size-3 flex-none text-done" /> : <Copy className="size-3 flex-none" />}
      <span className="min-w-0 truncate font-mono text-time">{path}</span>
    </button>
  )
}

// The issue as it stands in its `now` column: who works or why nothing moves, what it asks, and what is left of it.
export function IssueNow({ i, talk }: { i: IssueRow; talk: IssueTalk }) {
  const b = useLoadedBoard()
  const move = issueMove(b, i)
  const files = openFilesOf(b, i)
  return (
    <>
      <IssueAgent i={i} />
      <IssueStatus i={i} said={i.flow?.wait} />
      <IssueMessages id={i.id} />
      <AskBlock i={i} move={move} talk={talk} />
      <AfterLand i={i} />
      {files.length > 0 && <IssueFiles files={files} />}
      <ClosedNote i={i} />
      <RelatedIssues i={i} fixed />
      <TranscriptPath path={i.transcript} />
    </>
  )
}

export type IssueTalk = {
  first?: BanterPage // the newest page, with what was filed
  count: number
  loading?: string
  error?: string
  rows: ReactNode
  more: ReactNode
  viewer: ReactNode // the open file of a row
  composer?: ReactNode // none while a question has the box, and on a merged issue
  groom?: DocVersion
  result?: DocVersion
  settled: boolean // the texts and the first page are in
  run?: ReactNode // the row of the `step` asked for
  texts: { filed?: ReactNode; groom?: ReactNode; result?: ReactNode } // the latest of each as a row
  onSent: (text: string, files: Files) => void
}

const isStep = (id: number) => (e: BanterEntry) => e.kind === 'step' && e.id === id

// An issue's banter with its texts and the echo of what the user just sent, read down to `step` when it is given.
export function useIssueTalk(
  { issue: i, pending: stepsPending, err }: Pick<FullIssue, 'issue' | 'pending' | 'err'>,
  read?: ReadBanter,
  step?: number,
): IssueTalk {
  const b = useLoadedBoard()
  const [pending, setPending] = useState<{ id: number; text: string; seen: number[]; files: Files }[]>([])
  const [cview, setCview] = useState<{ items: Files; n: number } | null>(null)
  const panel = usePanel()
  const before = useBefore()
  const itemId = i?.id ?? 0
  const groomGot = useItemDocs(itemId, 'groom', before ? '' : revOf(i?.flow?.docs?.groom))
  const resultGot = useItemDocs(itemId, 'result', before ? '' : revOf(i?.flow?.docs?.result))
  const docsPending = (!groomGot.docs && !groomGot.err) || (!resultGot.docs && !resultGot.err)
  const readBanter = useCallback<ReadBanter>((from, signal) => getIssueBanter(itemId, from, signal), [itemId])
  const anchored = entryOfAnchor(useAnchor())
  const win = useWindow({
    scope: 'issue:' + itemId,
    stamp: feedStamp(i?.flow),
    read: i ? (read ?? readBanter) : IDLE,
    order: banterOrder,
    want: step === undefined ? anchored : isStep(step),
  })
  const mine = pending.filter(p => p.id === i?.id)
  const userComments = win.entries.flatMap(e => (e.comment?.author === 'user' ? [e.comment.id] : []))
  const fresh = mine.length ? userComments.filter(c => !mine[0].seen.includes(c)).length : 0
  const move = i && issueMove(b, i)
  const asking = !!move?.asking
  const inMove = !!move?.any
  const groomRows = before ? [] : textRows(versionsOf(groomGot, i, 'groom'), 'groom')
  const resultRows = before ? [] : textRows(versionsOf(resultGot, i, 'result'), 'result')
  const askStep = i?.ask?.step
  const feed = win.entries.flatMap((e): Bantered[] => {
    if (e.kind === 'groom' || e.kind === 'result') {
      if (before) return []
      const row = (e.kind === 'groom' ? groomRows : resultRows).find(r => r.doc.version === e.id)
      return row ? [{ key: e.key, x: row }] : []
    }
    if (inMove && askStep && e.kind === 'step' && e.id === askStep) return []
    if (asking && e.kind === 'ask' && e.id === i?.ask?.id) return []
    const x = e.line ?? e.row
    return x ? [{ key: e.key, x }] : []
  })
  const filed = win.first?.filed
  const tail: Bantered[] = filed ? [{ key: 'filed', x: filed }] : []
  const sent = mine
    .map((p, n): Bantered => ({
      key: 'sent:' + n,
      x: { id: -1 - n, ts: 0, who: 'user', kind: 'comment', text: p.text },
      local: p.files,
    }))
    .filter((_, n) => fresh <= n)
  let loading: string | undefined
  if (stepsPending) loading = 'Loading the step reports'
  else if (docsPending) loading = 'Loading the texts'
  else if (!win.ready) loading = 'Loading the banter'
  const onSent = (text: string, files: Files) =>
    setPending(p => [...p, { id: itemId, text, files, seen: userComments }])
  const bantered = ({ key, x, local }: Bantered) => {
    if (!i) return null
    if ('block' in x) return <TextRowView key={key} i={i} r={x} panel={panel} />
    if ('what' in x) return <Event key={key} e={x} panel={panel} />
    return (
      <CommentView
        key={key}
        i={i}
        c={x}
        local={local}
        start={x.view ? x.view - 1 : undefined}
        panel={panel}
        onView={(items, n) => setCview({ items, n })}
      />
    )
  }
  const textsErr = groomGot.err || resultGot.err
  const run = step === undefined ? undefined : win.entries.find(isStep(step))?.row
  const textOf = (r?: TextRow) => r && bantered({ key: r.block, x: r })
  return {
    first: win.first,
    count: win.total + tail.length + sent.length,
    loading,
    error:
      (err && `Step reports did not load: ${err}`) ||
      (textsErr && `Texts did not load: ${textsErr}`) ||
      (win.err ? `Banter did not load: ${win.err}` : undefined),
    rows: [...sent.reverse(), ...feed, ...tail].map(bantered),
    more: <ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />,
    viewer: cview && (
      <Viewer items={cview.items} n={cview.n} onClose={() => setCview(null)} onStep={n => setCview({ ...cview, n })} />
    ),
    composer:
      i && move && i.state !== 'merged' && !asking ? (
        <CommentBox id={i.id} followUp={followsUp(i, move)} onSent={onSent} />
      ) : undefined,
    groom: groomRows.at(-1)?.doc,
    result: resultRows.at(-1)?.doc,
    settled: !!i && !docsPending && win.ready,
    run: run && bantered({ key: 'run', x: run }),
    texts: {
      filed: tail.map(bantered).at(0),
      groom: textOf(groomRows.at(-1)),
      result: textOf(resultRows.at(-1)),
    },
    onSent,
  }
}

// `read` stands in for the banter route, as the UI kit's fixtures need.
export function IssueCard({ issue: base, id, read }: { issue?: IssueRow; id: string; read?: ReadBanter }) {
  const full = useFullIssue(base)
  const i = full.issue
  const chip = useDeputyChip(i)
  const talked = useIssueTalk(full, read)
  const b = useLoadedBoard()
  const counts = useSteward()
  const { lane } = useIssueCrew()
  const now = useNow(5000) / 1000
  const [acting, setActing] = useState<StepAct | null>(null)
  const panel = usePanel()
  const before = useBefore()
  const route = useRoute()
  useAnchorFlash(foldOfAnchor, talked.settled)
  const files: Files = talked.first?.files ?? []
  const view = route[3] === 'view' && Number(route[4]) >= 1 && Number(route[4]) <= files.length ? Number(route[4]) : 0

  if (!i)
    return (
      <div className="flex flex-col">
        <PageHead title={<span className="font-mono">#{id}</span>} />
        <div className="card">
          <Empty>No issue #{id}; it may be closed and gone.</Empty>
        </div>
      </div>
    )

  const move = issueMove(b, i)
  const accept = canAccept(i, move)
  const openFiles = openFilesOf(b, i)
  const textLinks = before
    ? undefined
    : [
        { label: 'Filed', anchor: textAnchor('filed') },
        ...(talked.groom
          ? [{ label: `Groom v${talked.groom.version}`, anchor: textAnchor('groom', talked.groom.version) }]
          : []),
        ...(talked.result ? [{ label: 'Patch note', anchor: textAnchor('result') }] : []),
      ]
  const wide = !panel && !before
  const diff = hasDiff(i, move) && <IssueDiff id={i.id} landed={i.note} rev={diffRev(b, i)} />

  const talk = (
    <>
      <Banter
        id="steward-timeline"
        count={talked.count}
        composer={talked.composer}
        loading={talked.loading}
        error={talked.error}
        empty="No comments."
        more={talked.more}
      >
        {talked.rows}
      </Banter>
      {talked.viewer}
    </>
  )

  const head = (
    <>
      {before ? (
        <PageHead
          stack
          lead={idLead(i)}
          title={first(i.text)}
          right={<IssueActions i={i} accept={accept} onAct={setActing} />}
          meta={
            <HeadChips
              items={[
                stateChip(i, counts),
                chip,
                levelChip(i),
                moveChip(i),
                ...sourceChips(i),
                ...totalsOf(i.flow?.stats, now),
                ...issueFacts(i, now),
                taskChip(i),
                ageChip(i),
              ]}
            />
          }
        />
      ) : (
        <IssueHead
          i={i}
          accept={accept}
          onAct={setActing}
          now={now}
          texts={textLinks && <TextLinks links={textLinks} />}
        />
      )}
      {acting && (
        <div className="pb-2">
          <StepNote key={actKey(acting)} act={acting} onClose={() => setActing(null)} />
        </div>
      )}
    </>
  )
  // Lookout draws the hero under the head, Bridge in one band with it.
  const hero = !before && !closed(i) && <IssueHero i={i} />
  const status = (
    <>
      {before && lane(i)}
      {before && <WaitLine i={i} />}
      {panel && hero}
      <IssueStatus i={i} said={!panel && hero ? i.flow?.wait : undefined} />
    </>
  )

  return (
    <div className="flex min-w-0 flex-col">
      <PageTop head={head} hero={!panel && hero} />
      <Body
        wide={wide}
        talk={talk}
        full={wide && diff && <div className="p-3 empty:hidden">{diff}</div>}
        lead={
          <>
            {status}
            {!before && <LiveRun i={i} />}

            <Approvals i={i} />
            {!before && (wide ? <IssueMessages id={i.id} /> : <IssueBus id={i.id} />)}

            <AskBlock i={i} move={move} talk={talked} />
            {!before && <AfterLand i={i} />}

            {openFiles.length > 0 && <IssueFiles files={openFiles} />}
          </>
        }
      >
        {wide && <IssueDeliveries id={i.id} />}

        {before && (i.changed_note || i.result) && (
          <Box
            tone="done"
            title={
              <span className="flex items-center gap-1.5">
                <ScrollText className="size-3.5 flex-none" aria-hidden />
                Patch note
                {i.note && (
                  <span className="font-normal text-mute">
                    {' · '}
                    <span className="font-mono">{i.note.slice(0, 7)}</span>
                  </span>
                )}
              </span>
            }
          >
            <Fold>
              {i.changed_note ? (
                <ChangedNote i={{ changed_note: i.changed_note }} />
              ) : (
                <Bullets text={i.result_plain ?? ''} />
              )}
            </Fold>
          </Box>
        )}
        <ClosedNote i={i} />

        {view > 0 && (
          <Viewer
            items={files}
            n={view}
            onClose={() => location.replace(href('issues', 'issue', String(i.id)))}
            onStep={n => location.replace(href('issues', 'issue', String(i.id), 'view', String(n)))}
            wideArg={panel ? ['issues', 'issue', String(i.id), 'view', String(view)].join('/') : undefined}
          />
        )}

        {before && i.groom && (
          <Box
            tone="accent"
            title={
              <span className="flex items-center gap-1.5">
                <Critter kind="steward" name="steward" mood="idle" size={18} />
                Groom
              </span>
            }
          >
            <Fold>
              <Md issueLinks className="max-w-[60rem] text-12h">
                {i.groom}
              </Md>
            </Fold>
          </Box>
        )}

        {!wide && diff}

        <RelatedIssues i={i} />

        <TranscriptPath path={i.transcript} />
      </Body>
    </div>
  )
}
