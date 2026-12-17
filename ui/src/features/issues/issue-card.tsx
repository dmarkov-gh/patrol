import clsx from 'clsx'
import { Check, Copy, Play, RotateCw, ScrollText } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'

import {
  actKey,
  Age,
  AgentAsk,
  agentName,
  answerAsk,
  ApprovalDiamond,
  approvalsOf,
  askOf,
  Author,
  Banter,
  banterOrder,
  bindLabel,
  boardProposals,
  Bullets,
  checksOf,
  closed,
  Cmd,
  CommandBlock,
  CommandErrors,
  commentIssue,
  CommentView,
  Composer,
  copyToClipboard,
  Critter,
  dataUrl,
  doersOf,
  Dot,
  Empty,
  errorText,
  FeedEvent as Event,
  feedStamp,
  FileList,
  first,
  Fold,
  getIssue,
  getIssueBanter,
  GroomBody,
  GroomChangeList,
  HeadChips,
  heldForReason,
  href,
  isGroom,
  isOpen,
  isResult,
  ItemHead,
  ItemHero,
  itemMovesOf,
  leaderName,
  Md,
  MoveBlock,
  moveChip,
  onUser,
  PageHead,
  ProposalActions,
  ProposalSummary,
  RecordLink,
  recordHref,
  RecordPeek,
  relatedOf,
  routed,
  RowFrame,
  Section,
  ShowMore,
  StageTrack,
  stagesOfAll,
  stateLabel,
  stateTone,
  StepNote,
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
  useBefore,
  useCopied,
  useItemDocs,
  useLoadedBoard,
  useNow,
  usePair,
  usePanel,
  useRoute,
  useSteward,
  useWindow,
  Viewer,
  WaitUserAction,
  Who,
  type Files,
  type ReadWindow,
} from '../../sdk'
import { Switch, SwitchButton } from '../../sdk/patrol'
import { placeCrew, useIssueCrew } from './hero'
import { issueHead, issueTrack } from './board'
import { IssueActions, issueFacts, levelChip, useIssueActions, WaitLine } from './issue-actions'
import { countPill, IssueBus, IssueDeliveries, IssueMessages, widgetRow, widgetTitle } from './issue-bus'
import { IssueDiff } from './issue-diff'

import type {
  ApprovalView,
  Ask,
  BanterEntry,
  BanterPage,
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
  <div className="min-w-0 text-[12.5px]">
    <ToneText tone="idle">Frozen: waits to start {step}</ToneText>
  </div>
)

// The line under the actions: why an open breakage holds the issue, else the step it waits to start.
function heldLine(i: IssueRow) {
  const f = i.flow
  if (f?.held_for?.length)
    return (
      <div className="min-w-0 text-[12.5px]">
        <ToneText tone="idle">{heldForReason(f.held_for)}</ToneText>
      </div>
    )
  return f?.frozen && frozenStep(f.frozen)
}

function Box({ tone, title, children }: { tone: Tone; title: ReactNode; children: ReactNode }) {
  return (
    <div className={clsx('bg-t-soft ring-t min-w-0 rounded-xl px-3 py-2.5', 't-' + tone)}>
      <div className="tone mb-1 text-[11.5px] font-semibold">{title}</div>
      {children}
    </div>
  )
}

// The open files outside git the land did not write, with Apply and Reject, whatever the issue's state.
function IssueFiles({ files }: { files: Proposal[] }) {
  return (
    <div id="issue-files" className="bg-t-soft ring-t t-you min-w-0 rounded-xl px-3 py-2.5">
      <div className="tone mb-1 text-[12px] leading-4 font-medium">Files for you</div>
      <div className="flex flex-col gap-2">
        {files.map(p => (
          <div key={p.id} className="flex min-w-0 flex-col gap-1.5">
            <ProposalSummary p={p} />
            {p.failed && <span className="tone t-fail min-w-0 text-[12px] break-words">{p.failed}</span>}
            <div className="flex flex-wrap items-center gap-1.5">
              <ProposalActions p={p} />
            </div>
          </div>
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
  answered: 'idle',
  wontfix: 'fail',
}

// The issue's approvals, a row each: bind, approver, the step it covers and its state.
function Approvals({ i }: { i: IssueRow }) {
  const rows = approvalsOf(i)
  const panel = usePanel()
  if (!rows.length) return null
  return (
    <Section id="issue-approvals" title={widgetTitle('Approvals')} count={countPill(rows.length)} fixed flush>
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
}: {
  ask: Ask
  triage?: boolean
  who: string
  d: Draft
  held?: boolean
}) {
  return ask.options.map((o, k) => {
    if (o.switch) return null
    const next = ask.options[k + 1]
    return (
      <AskButton
        key={o.key}
        askId={ask.id}
        o={o}
        toggle={next?.switch ? next : undefined}
        triage={triage}
        who={who}
        d={d}
        held={held}
      />
    )
  })
}

type AskOption = Ask['options'][number]

function AskButton({
  askId,
  o,
  toggle,
  triage,
  who,
  d,
  held,
}: {
  askId: number
  o: AskOption
  toggle?: AskOption
  triage?: boolean
  who: string
  d: Draft
  held?: boolean
}) {
  const before = useBefore()
  const must = !!toggle?.required
  const [on, setOn] = useState(!!toggle?.on || must)
  const key = toggle && on ? toggle.key : o.key
  const reply = o.action === 'reply'
  const needsText = reply && !d.text
  const takesNone = !reply && !d.empty
  let tip = triage && reply ? `Reply: the reply box goes back to ${who}'s triage` : o.label
  if (held) tip = "The designer's chat on this issue is open; answer once it closes"
  else if (needsText) tip += ' · type it first'
  else if (takesNone) tip += ' · takes no comment or files: clear them, or answer with them'
  const gives = o.action === 'land' || o.action === 'approve' || o.action === 'accept'
  const drop = o.action === 'drop'
  let tone: Tone | undefined
  if (gives) tone = 'done'
  else if (drop) tone = 'fail'
  const button = (
    <Cmd
      cmd=""
      size="md"
      label={o.key}
      busy={d.busy}
      inert={needsText || takesNone || held}
      title={tip}
      solid={gives}
      tone={tone}
      confirm={drop ? 'Close the issue?' : undefined}
      onPress={() => d.submit((text, files) => answerAsk(askId, key, text, files))}
    />
  )
  if (!toggle) return button
  if (before)
    return (
      <span className="inline-flex items-center gap-1 rounded-xl border border-line pr-1">
        {button}
        <Switch label="reload" on={on} onChange={setOn} disabled={d.busy} title={toggle.label} />
      </span>
    )
  // One split button of a fixed width: Land, then the ⟳ toggle, lit while the land reloads and fixed lit when it must.
  const locked = must || d.busy || held
  return (
    <span className="t-done tone inline-flex h-8 w-[86px] flex-none items-stretch rounded-lg shadow-sm">
      <Cmd
        cmd=""
        size="md"
        label={o.key}
        busy={d.busy}
        inert={needsText || takesNone || held}
        title={tip}
        solid
        tone="done"
        className="min-w-0 flex-1 justify-center rounded-r-none !px-1 shadow-none"
        onPress={() => d.submit((text, files) => answerAsk(askId, key, text, files))}
      />
      <SwitchButton
        on={on}
        aria-label="reload"
        aria-disabled={locked || undefined}
        title={must ? 'This land reloads patrol' : toggle.label}
        onClick={() => !locked && setOn(!on)}
        className={clsx(
          'flex w-7 flex-none items-center justify-center rounded-r-lg border-l border-[color-mix(in_srgb,var(--on-t)_25%,transparent)] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--on-t)] focus-visible:ring-inset',
          on
            ? 'bg-[var(--t)] text-[var(--on-t)]'
            : 'bg-[color-mix(in_srgb,var(--t)_45%,var(--panel))] text-[color-mix(in_srgb,var(--on-t)_55%,transparent)]',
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
  onSent,
}: {
  id: number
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
      actions={ask && (d => <AskOptions ask={ask} triage={triage} who={who} d={d} held={held} />)}
    />
  )
}

// The board holds an issue's summary; this fetches the full issue again on each move of the summary and lays the row
// out with all of it, keeping the last full record of the same issue while a fetch runs.
function useFullIssue(base?: IssueRow): { issue?: IssueRow; pending: boolean; err?: string } {
  const summary = !!base?.flow && !base.flow.steps
  const id = base?.id
  const k = [id, feedStamp(base?.flow), base?.flow?.updated].join('\0')
  const [got, setGot] = useState<{ id: number; k: string; full?: ItemView; err?: string } | null>(null)
  useEffect(() => {
    if (!summary || id === undefined) return
    const ctrl = new AbortController()
    getIssue(id, ctrl.signal)
      .then(full => setGot({ id, k, full }))
      .catch(
        (e: unknown) =>
          !ctrl.signal.aborted &&
          setGot(was => ({ id, k, full: was?.id === id ? was.full : undefined, err: errorText(e) })),
      )
    return () => ctrl.abort()
  }, [summary, id, k])
  const same = got?.id === id ? got : null
  const full = same?.full
  const issue = useMemo(() => {
    if (!base?.flow || !full) return base
    const { docs, steps, asks, comments, artifacts, events, calls, body, files } = full
    return {
      ...base,
      ...toIssueRow({
        ...base.flow,
        docs,
        steps,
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
  return { issue, pending: summary && !full && !same?.err, err: same?.k === k ? same.err : undefined }
}

const idLead = (i: IssueRow) => <span className="font-mono text-[13px] text-accent">#{i.id}</span>

const stateChip = (i: IssueRow, counts: Parameters<typeof stateLabel>[1]) => (
  <span key="s">
    <ToneText tone={stateTone(i)}>{stateLabel(i, counts)}</ToneText>
    {closed(i) && i.closed_at ? (
      <>
        {' '}
        <Age epoch={i.closed_at ?? 0} className="text-[11px] text-faint" />
      </>
    ) : null}
  </span>
)

const sourceChips = (i: IssueRow) => [i.category, i.size && 'size ' + i.size, <Author key="who" who={i.source} />]

const taskChip = (i: IssueRow) =>
  i.task && (
    <a key="t" href={href('task', i.task)} className="font-mono text-accent">
      {i.task}
    </a>
  )

const ageChip = (i: IssueRow) => <Age key="age" epoch={i.at} className="text-[11px] text-faint" />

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
  return (
    <ItemHead
      lead={idLead(i)}
      title={first(i.text)}
      actions={actions}
      keep={[stateChip(i, counts), levelChip(i), moveChip(i)]}
      chips={[...sourceChips(i), taskChip(i), ageChip(i)]}
      stats={i.flow?.stats}
      now={now}
      stepper={live && <StageTrack t={issueTrack(i, stagesOfAll([i]), here)} head={issueHead(i, here)} />}
      status={live ? issueFacts(i, now) : []}
      texts={texts}
    />
  )
}

// An open issue's hero: the running step's agent, else the steward at rest; the head draws its title, track and actions.
function IssueHero({ i }: { i: IssueRow }) {
  const b = useLoadedBoard()
  const counts = useSteward()
  const s = doersOf(b, i.id)[0]
  return (
    <ItemHero
      c={i.flow}
      idle={{ role: 'steward', critter: { kind: 'steward', name: 'steward' } }}
      word={{ state: stateLabel(i, counts), tone: stateTone(i) }}
      bare
      untitled
      line={s?.agents?.[0]?.desc ?? i.flow?.wait}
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
        <Bullets text={doc.body.lines.join('\n')} />
      </Fold>
    </TextBlock>
  )
}

// The page under the head: one column; at wide the lead spans the page above two columns, the talk on the right.
function Body({
  wide,
  lead,
  talk,
  children,
}: {
  wide: boolean
  lead: ReactNode
  talk: ReactNode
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
    <div className="flex min-w-0 flex-col gap-3 pt-3">
      <div className="flex min-w-0 flex-col gap-3 empty:hidden">{lead}</div>
      <div className="grid min-w-0 items-start gap-3 @5xl:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-3">{children}</div>
        <div className="min-w-0">{talk}</div>
      </div>
    </div>
  )
}

type ReadBanter = ReadWindow<BanterEntry, BanterPage>

const IDLE: ReadBanter = () => Promise.resolve({ entries: [], total: 0, window: 0 })

// A row of the issue's banter: an entry's row or line, a text version, or the echo of a comment the user sent.
type Bantered = { key: string; x: FeedComment | FeedLine | TextRow; local?: Files }

// The banter entry an anchor names: a step, or a version of the groom or the patch note.
function entryOfAnchor(anchor: string): ((e: BanterEntry) => boolean) | undefined {
  const step = /^step-(\d+)$/.exec(anchor)
  if (step) return e => e.kind === 'step' && e.id === Number(step[1])
  const text = ['groom', 'result'] as const
  if (!text.some(k => anchor === textAnchor(k) || anchor.startsWith(textAnchor(k) + '-v'))) return undefined
  return e =>
    (e.kind === 'groom' || e.kind === 'result') && [textAnchor(e.kind), textAnchor(e.kind, e.id)].includes(anchor)
}

// `read` stands in for the banter route, as the UI kit's fixtures need.
export function IssueCard({ issue: base, id, read }: { issue?: IssueRow; id: string; read?: ReadBanter }) {
  const { issue: i, pending: stepsPending, err: stepsErr } = useFullIssue(base)
  const b = useLoadedBoard()
  const counts = useSteward()
  const { lane } = useIssueCrew()
  const now = useNow(5000) / 1000
  const transcript = i?.transcript
  const [copied, flash] = useCopied()
  const [pending, setPending] = useState<{ id: number; text: string; seen: number[]; files: Files }[]>([])
  const [cview, setCview] = useState<{ items: Files; n: number } | null>(null)
  const [acting, setActing] = useState<StepAct | null>(null)
  const panel = usePanel()
  const { paired } = usePair()
  const before = useBefore()
  const route = useRoute()
  const itemId = i?.id ?? 0
  const groomGot = useItemDocs(itemId, 'groom', before ? '' : revOf(i?.flow?.docs?.groom))
  const resultGot = useItemDocs(itemId, 'result', before ? '' : revOf(i?.flow?.docs?.result))
  const docsPending = (!groomGot.docs && !groomGot.err) || (!resultGot.docs && !resultGot.err)
  const readBanter = useCallback<ReadBanter>((from, signal) => getIssueBanter(itemId, from, signal), [itemId])
  const win = useWindow({
    scope: 'issue:' + itemId,
    stamp: feedStamp(i?.flow),
    read: i ? (read ?? readBanter) : IDLE,
    order: banterOrder,
    want: entryOfAnchor(useAnchor()),
  })
  useAnchorFlash('issue-diff', !!i && !docsPending && win.ready)
  const mine = pending.filter(p => p.id === i?.id)
  const userComments = win.entries.flatMap(e => (e.comment?.author === 'user' ? [e.comment.id] : []))
  const fresh = mine.length ? userComments.filter(c => !mine[0].seen.includes(c)).length : 0
  const files: Files = win.first?.files ?? []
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

  // The feed states split-from and merged-here with a link; only the other relations get a row.
  const related = relatedOf(i, b.steward.issues)
    .filter(({ rel }) => rel !== 'Merged here')
    .sort((p, q) => p.x.id - q.x.id)
  const relatedRows = related.map(({ rel, x }) => (
    <RowFrame
      key={rel + x.id}
      compact
      to={href('issues', 'issue', String(x.id))}
      dim={closed(x)}
      lead={<Dot tone={stateTone(x)} title={stateLabel(x, counts)} />}
      titleClass="block truncate"
      title={
        <>
          <span className="text-[11px] font-normal text-faint">{rel}</span>{' '}
          <span className="font-mono font-normal text-accent">#{x.id}</span> {first(x.text)}
        </>
      }
    />
  ))
  const asking = i.state === 'asking' && !!i.ask
  const open = i.ask?.question
  const stopped = !closed(i) && i.flow?.state === 'waiting' && i.flow.waiting?.reason === WaitUserAction
  const coded = !!i.flow?.trail?.some(s => s.step === 'code' && s.result === 'done' && s.attempt === i.flow?.attempt)
  const working = !closed(i) && i.flow?.state === 'working'
  const offersLand = !!i.ask?.options?.some(o => o.action === 'land' || o.action === 'accept')
  const canAccept = coded && (asking || stopped || working) && !offersLand && i.stage !== 'land'
  const stepAsks = closed(i)
    ? []
    : itemMovesOf(b, i.id)
        .filter(m => m.kind === 'action')
        .map(askOf)
  const afterLand = closed(i) || before ? [] : checksOf(i)
  const inMove = asking || stopped || stepAsks.length > 0
  const openFiles = boardProposals(b, 'issue:' + i.id).filter(isOpen)
  const asksYou = asking || stepAsks.length > 0
  const moveHead = asksYou ? 'asks you' : 'waits for you'
  const moveAt = (asking && i.ask?.at) || (stopped && i.flow?.updated) || stepAsks[0]?.at || undefined
  const askShots = win.first?.shots
  const askKind = i.ask?.step ? i.flow?.trail?.find(s => s.id === i.ask?.step)?.step : undefined
  const triage = askKind === 'triage'
  const groomRows = before ? [] : textRows(versionsOf(groomGot, i, 'groom'), 'groom')
  const resultRows = before ? [] : textRows(versionsOf(resultGot, i, 'result'), 'result')
  const askStep = i.ask?.step
  const feed = win.entries.flatMap((e): Bantered[] => {
    if (e.kind === 'groom' || e.kind === 'result') {
      if (before) return []
      const row = (e.kind === 'groom' ? groomRows : resultRows).find(r => r.doc.version === e.id)
      return row ? [{ key: e.key, x: row }] : []
    }
    if (inMove && askStep && e.kind === 'step' && e.id === askStep) return []
    if (asking && e.kind === 'ask' && e.id === i.ask?.id) return []
    const x = e.line ?? e.row
    return x ? [{ key: e.key, x }] : []
  })
  const lastGroom = groomRows.at(-1)?.doc
  const textLinks = before
    ? undefined
    : [
        { label: 'Filed', anchor: textAnchor('filed') },
        ...(lastGroom
          ? [{ label: `Groom v${lastGroom.version}`, anchor: textAnchor('groom', lastGroom.version) }]
          : []),
        ...(resultRows.length ? [{ label: 'Patch note', anchor: textAnchor('result') }] : []),
      ]
  const filed = win.first?.filed
  const tail: Bantered[] = filed ? [{ key: 'filed', x: filed }] : []
  const sent = mine
    .map((p, n): Bantered => ({
      key: 'sent:' + n,
      x: { id: -1 - n, ts: 0, who: 'user', kind: 'comment', text: p.text },
      local: p.files,
    }))
    .filter((_, n) => fresh <= n)
  const rows = [...sent.reverse(), ...feed]
  const commentable = i.state !== 'merged'
  let loading: string | undefined
  if (stepsPending) loading = 'Loading the step reports'
  else if (docsPending) loading = 'Loading the texts'
  else if (!win.ready) loading = 'Loading the banter'
  const wide = !panel && !before
  const diff = !triage && (i.state === 'working' || i.state === 'asking' || !!i.note) && (
    <IssueDiff
      id={i.id}
      landed={i.note}
      rev={boardProposals(b, 'issue:' + i.id)
        .map(p => p.id + p.state)
        .join(',')}
    />
  )
  const onSent = (text: string, sentFiles: Files) =>
    setPending(p => [...p, { id: i.id, text, files: sentFiles, seen: userComments }])
  const bantered = ({ key, x, local }: Bantered) => {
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

  const talk = (
    <>
      <Banter
        id="steward-timeline"
        count={win.total + tail.length + sent.length}
        composer={
          commentable && !asking ? (
            <CommentBox id={i.id} followUp={['done', 'wontfix'].includes(i.state)} onSent={onSent} />
          ) : undefined
        }
        loading={loading}
        error={
          (stepsErr && `Step reports did not load: ${stepsErr}`) ||
          ((groomGot.err || resultGot.err) && `Texts did not load: ${groomGot.err || resultGot.err}`) ||
          (win.err && `Banter did not load: ${win.err}`)
        }
        empty="No comments."
        more={<ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />}
      >
        {rows.map(bantered)}
        {tail.map(bantered)}
      </Banter>
      {cview && (
        <Viewer
          items={cview.items}
          n={cview.n}
          onClose={() => setCview(null)}
          onStep={n => setCview({ ...cview, n })}
        />
      )}
    </>
  )

  const head = (
    <>
      {before ? (
        <PageHead
          stack
          lead={idLead(i)}
          title={first(i.text)}
          right={<IssueActions i={i} accept={canAccept} onAct={setActing} />}
          meta={
            <HeadChips
              items={[
                stateChip(i, counts),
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
          accept={canAccept}
          onAct={setActing}
          now={now}
          texts={!paired && textLinks && <TextLinks links={textLinks} />}
        />
      )}
      {acting && (
        <div className="pb-2">
          <StepNote key={actKey(acting)} act={acting} onClose={() => setActing(null)} />
        </div>
      )}
    </>
  )
  const status = (
    <>
      {before && lane(i)}
      {(before || (!panel && !i.flow?.held_for?.length)) && <WaitLine i={i} />}
      {panel && !before && !closed(i) && <IssueHero i={i} />}
      {!closed(i) && heldLine(i)}
      <CommandErrors target={String(i.id)} />

      {!closed(i) && i.flow?.held && (
        <Box tone="fail" title="Stuck">
          <Fold>
            <div className="max-w-[60rem] text-[13px] leading-relaxed break-words whitespace-pre-wrap">
              {i.flow.held}
            </div>
          </Fold>
          <div className="mt-1.5 text-[12px] text-mute">
            {stewardAsked(i)
              ? `${leaderName(b, STEWARD)} asks you in the comments: reply ${paired ? 'in the wide tab' : 'below'}`
              : `${leaderName(b, STEWARD)} decides; nothing needed from you`}
          </div>
        </Box>
      )}
    </>
  )

  // Paired, the wide tab holds everything below the hero and the hold.
  if (paired)
    return (
      <div className="flex min-w-0 flex-col">
        {head}
        <div className="flex min-w-0 flex-col gap-3">{status}</div>
      </div>
    )

  return (
    <div className="flex min-w-0 flex-col">
      {head}
      <Body
        wide={wide}
        talk={talk}
        lead={
          <>
            {status}

            <Approvals i={i} />
            {!before && (wide ? <IssueMessages id={i.id} /> : <IssueBus id={i.id} />)}

            {inMove && (
              <MoveBlock
                id="steward-move"
                critter={{ kind: 'steward', name: 'steward' }}
                mood={asksYou ? 'asks' : 'waits'}
                nick={leaderName(b, STEWARD)}
                head={moveHead}
                at={moveAt}
              >
                {asking ? (
                  <>
                    {open && (
                      <Md issueLinks breaks className="max-w-[60rem] text-[13px] leading-relaxed break-words">
                        {open}
                      </Md>
                    )}
                    {askShots?.files?.length ? (
                      <FileList
                        items={askShots.files}
                        link={routed(i.id, askShots.view ? askShots.view - 1 : undefined)}
                        onView={() => {}}
                      />
                    ) : null}
                    <CommentBox
                      id={i.id}
                      ask={i.ask}
                      bare
                      triage={triage}
                      askStep={askKind}
                      held={i.flow?.sketch === 'open'}
                      onSent={onSent}
                    />
                  </>
                ) : (
                  <>
                    {stopped && (
                      <p className="max-w-[60rem] text-[13px] leading-relaxed break-words">{i.flow?.waiting?.ref}</p>
                    )}
                    {stopped && (
                      <div>
                        <Cmd
                          cmd="item-resume"
                          args={{ id: i.id }}
                          icon={<Play className="size-3.5" />}
                          label="Resume"
                          tone="you"
                          outline
                          title="Put it back to work while a slot is free, else into the queue"
                        />
                      </div>
                    )}
                  </>
                )}
                {stepAsks.map(a => (
                  <div key={a.id} className="flex min-w-0 flex-col gap-1.5">
                    <div className="max-w-[60rem] text-[13px] leading-relaxed break-words">{a.text}</div>
                    <AgentAsk ask={a} />
                  </div>
                ))}
              </MoveBlock>
            )}

            {afterLand.map(a => (
              <div key={a.id} className="flex min-w-0 flex-col gap-1.5 px-1 text-mute">
                <div className="flex flex-wrap items-center gap-x-1.5 text-[12px] leading-4 font-medium text-faint">
                  <span>{bindLabel(a.bind, a.delay)}</span>
                  <span>· {a.agent} checks</span>
                  {!!a.due && (
                    <span>
                      · <Until epoch={a.due} />
                    </span>
                  )}
                  <span>
                    ·{' '}
                    <RecordLink
                      kind="delivery"
                      id={a.id}
                      href={recordHref('delivery', a.id)}
                      card={<RecordPeek table="delivery" id={String(a.id)} />}
                    />
                  </span>
                </div>
                <div className="max-w-[60rem] text-[12.5px] leading-relaxed break-words">{a.text}</div>
                {a.command && <CommandBlock command={a.command} dir={a.dir} />}
              </div>
            ))}

            {openFiles.length > 0 && <IssueFiles files={openFiles} />}
            {wide && diff}
          </>
        }
      >
        {wide && <IssueDeliveries id={i.id} />}

        {before && i.result && (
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
              <Bullets text={i.result_plain ?? ''} />
            </Fold>
          </Box>
        )}
        {closed(i) && !i.result && i.note && (
          <div className="text-[12.5px] text-mute">
            Note: <span className="font-mono">{i.note}</span>
          </div>
        )}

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
              <Md issueLinks className="max-w-[60rem] text-[12.5px]">
                {i.groom}
              </Md>
            </Fold>
          </Box>
        )}

        {!wide && diff}

        {related.length > 0 &&
          (panel ? (
            relatedRows
          ) : (
            <Section id="steward-related" title="Related" count={related.length}>
              {relatedRows}
            </Section>
          ))}

        {transcript && (
          <button
            type="button"
            title={copied ? 'Copied' : 'Copy the transcript path'}
            aria-label={copied ? 'Copied' : 'Copy transcript path'}
            className="flex w-fit max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1 text-mute hover:bg-fg/10 hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
            onClick={() => void copyToClipboard(transcript, flash)}
          >
            {copied ? <Check className="size-3 flex-none text-done" /> : <Copy className="size-3 flex-none" />}
            <span className="min-w-0 truncate font-mono text-[11px]">{transcript}</span>
          </button>
        )}
      </Body>
    </div>
  )
}
