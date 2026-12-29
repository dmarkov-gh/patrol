import clsx from 'clsx'
import { Check, Copy, ScrollText } from 'lucide-react'
import { useContext, useState, type ReactNode } from 'react'

import {
  Actions,
  actKey,
  Age,
  agentName,
  ApprovalDiamond,
  approvalsOf,
  Author,
  Banter,
  bindLabel,
  boardProposals,
  Bullets,
  ChangedNote,
  checksOf,
  closed,
  CommandBlock,
  CommandErrors,
  copyToClipboard,
  CostChip,
  Critter,
  DeputyDue,
  doersOf,
  DoerTalk,
  doneText,
  Dot,
  Empty,
  first,
  Fold,
  goHash,
  GroomBody,
  HaltCap,
  hasCost,
  HeadChips,
  heldForReason,
  href,
  isGroom,
  isOpen,
  ItemHead,
  ItemHero,
  judgeChip,
  leaderName,
  Md,
  Meta,
  moveChip,
  onUser,
  OutwardConfirm,
  PageBody,
  PageHead,
  PageTop,
  PlanMark,
  planOfIssue,
  ProposalActions,
  ProposalSummary,
  RecordBox,
  recordKey,
  RecordLink,
  recordHref,
  RecordPeek,
  relatedOf,
  RowFrame,
  Section,
  SettingProposal,
  leaveHeld,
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
  TextLinks,
  ToneText,
  totalsOf,
  Until,
  useAnchorFlash,
  banterAnchor,
  useBefore,
  useCopied,
  useDeskKeys,
  useDue,
  useLoadedBoard,
  useNow,
  usePanel,
  useRoute,
  useSteward,
  Viewer,
  type Files,
} from '../../sdk'
import { placeCrew, useIssueCrew } from './hero'
import { issueHead, issueTrack, rowWait, waitWord } from './board'
import { deputySpot } from './deputy'
import { IssueActions, issueFacts, levelChip, stallChip, useIssueActions, WaitLine } from './issue-actions'
import { AskBlock, issueMove, useTakeAsk, type IssueMove } from './issue-ask'
import { IssueBus, IssueDeliveries, IssueMessages, widgetRow } from './issue-bus'
import { IssueDiff } from './issue-diff'
import { IssueExpect } from './issue-expect'
import { useFullIssue, useIssueTalk, type IssueTalk, type ReadBanter } from './issue-hooks'
import { LiveRun, liveRunOf, openStep } from './live-run'

import type { ActList, ApprovalView, Board, DocVersion, IssueRow, Proposal, StepAct, Tone } from '../../sdk'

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

export const openFilesOf = (b: Board, i: IssueRow) =>
  boardProposals(b, 'issue:' + i.id).filter(p => isOpen(p) && !p.agreed)

// Why a file has no Apply here.
export const applyOff = (p: Proposal): string | undefined =>
  p.error ||
  (p.agreed ? 'Applied: the reload writes it' : undefined) ||
  (p.cut
    ? `Too long to show whole here: run scripts/patrol proposal apply ${p.id} from the patrol repo root`
    : undefined)

// The open files outside git the land did not write, with Apply and Reject, whatever the issue's state.
function IssueFiles({ files }: { files: Proposal[] }) {
  const desk = useContext(OutwardConfirm)
  return (
    <div id="issue-files" data-ask="files" className="bg-t-soft ring-t t-you min-w-0 rounded-xl px-3 py-2.5">
      <div className="tone mb-1 text-12 leading-4 font-medium">Files for you</div>
      <div className="flex flex-col gap-2">
        {files.map(p => (
          <RecordBox key={p.id} className="flex min-w-0 flex-col gap-1.5">
            <ProposalSummary p={p} />
            {p.changes && <SettingProposal p={p} keyed />}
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
      {
        code: 'KeyG',
        once: true,
        run: () => {
          if (!plan) return false
          if (!leaveHeld(plan.href)) goHash(plan.href)
        },
      },
      { code: 'KeyI', once: true, run: () => (mine.offered ? void mine.take() : false) },
    ],
    !panel && (!!plan || mine.offered),
  )
  return (
    <ItemHead
      lead={idLead(i)}
      title={first(i.text)}
      actions={actions}
      keep={[stateChip(i, counts), chip, levelChip(i), stallChip(i), moveChip(i)]}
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
          <HeadChips items={[stateChip(i, counts), chip, levelChip(i), stallChip(i), moveChip(i)]} />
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

// The agent at work on the issue with its recent talk with patrol, else why nothing moves; with `waits` the wait is
// said elsewhere.
function IssueAgent({ i, waits }: { i: IssueRow; waits?: boolean }) {
  const b = useLoadedBoard()
  if (closed(i)) return null
  const s = doersOf(b, i.id)[0]
  const stalled = i.flow?.stalled
  // A stalled issue's reason stands in its own wait line only.
  const wait = waits || stalled ? undefined : i.flow?.wait
  const why = stalled && <WaitLine i={i} />
  if (!s) {
    if (why) return why
    if (i.flow?.wait) return wait ? <WaitLine i={i} /> : null
    const line = idleLineOf(i)
    return line ? <p className="text-12h text-mute">{line}</p> : null
  }
  const line = s.agents?.[0]?.desc ?? wait
  if (!liveRunOf(b, i))
    return (
      <>
        {why}
        <DoerTalk s={s} line={line} />
      </>
    )
  return (
    <>
      {why}
      {wait && <p className="text-12h break-words text-mute">{wait}</p>}
      <DoerTalk s={s} talkOnly />
      <LiveRun i={i} short />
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
      line={s?.agents?.[0]?.desc ?? (i.flow?.stalled ? undefined : (i.flow?.wait ?? idleLine))}
      spots={[b.deputy && deputySpot(b.deputy, i.id)]}
    />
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

// The Section an anchor is in.
function foldOfAnchor(anchor: string) {
  if (anchor === 'issue-diff') return 'issue-diff'
  return /^(text|step)-/.test(anchor) || banterAnchor(anchor) ? 'steward-timeline' : undefined
}

// Skip to Land has something to land and no other button that lands it.
export function canAccept(i: IssueRow, { asking, stopped }: Pick<IssueMove, 'asking' | 'stopped'>): boolean {
  const coded = !!i.flow?.trail?.some(s => s.step === 'code' && s.result === 'done' && s.attempt === i.flow?.attempt)
  const working = !closed(i) && i.flow?.state === 'working'
  const offersLand = !!i.ask?.options?.some(o => o.action === 'land' || o.action === 'accept')
  return coded && (asking || stopped || working) && !offersLand && i.stage !== 'land'
}

export const hasDiff = (i: IssueRow, { kind }: Pick<IssueMove, 'kind'>) =>
  kind !== 'triage' && (i.state === 'working' || i.state === 'asking' || !!i.note)

const changesRev = ({ changes: c }: Proposal) =>
  c ? [c.waits ?? c.error ?? '', ...c.rows.map(r => r.key + '=' + r.value + (r.pending ? '*' : ''))].join('|') : ''

// Moves with the issue's proposed files and the settings read from them, so its diff is read again.
export const diffRev = (b: Board, i: IssueRow) =>
  boardProposals(b, 'issue:' + i.id)
    .map(p =>
      [p.id + p.state, p.card && 'card', p.agreed && 'agreed', p.conflict && 'conflict', changesRev(p)].join(''),
    )
    .join(',')

// Why the issue stands still: the breakage or the step it waits for, its failed commands and what it is stuck on.
function IssueStatus({ i, said, waits }: { i: IssueRow; said?: string; waits?: string }) {
  const b = useLoadedBoard()
  // The wait line already says the hold.
  const repeats = !!waits && !!(i.flow?.held_for?.length || (i.flow?.frozen && !waitWord(i)))
  return (
    <>
      {!closed(i) && !repeats && heldLine(i, said)}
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

// The asks the flow has yet to reach: no command and no answer, so none is run early.
function HeldAsks({ i }: { i: IssueRow }) {
  if (closed(i)) return null
  const held = (i.flow?.actions ?? []).filter(a => a.held && a.state === 'open')
  return held.map(a => (
    <div key={a.id} className="flex min-w-0 flex-col gap-1.5 px-1 text-mute">
      <div className="text-12 leading-4 font-medium text-faint">
        {/* One text run, each dot bound to the word before it, so no wrapped line starts with one. */}
        {bindLabel(a.bind) + '\u00a0· asks you once the flow gets there\u00a0· '}
        <span className="inline-flex">
          <RecordLink
            kind="delivery"
            id={a.id}
            href={recordHref('delivery', a.id)}
            card={<RecordPeek table="delivery" id={String(a.id)} />}
          />
        </span>
      </div>
      <div className="max-w-[60rem] text-12h leading-relaxed break-words">{a.text}</div>
    </div>
  ))
}

// The checks an agent makes after the land, each with when it runs.
function AfterLand({ i }: { i: IssueRow }) {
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
      <Md breaks issueLinks className="max-w-[60rem] text-12h leading-relaxed break-words">
        {a.text}
      </Md>
      {a.command && <CommandBlock command={a.command} dir={a.dir} />}
    </div>
  ))
}

// What the change did, from the card alone, so it is there with the record.
function PatchNote({ i }: { i: IssueRow }) {
  if (i.changed_note) return <ChangedNote i={{ changed_note: i.changed_note }} />
  if (i.flow?.result?.length) return <Bullets text={i.flow.result.join('\n')} />
  return <ClosedNote i={i} />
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

// The text's folded height while a step runs, about 5 lines.
const RUN_CLIP = 120

// Why the issue waits, in its list row's words, `#N` linked.
function WaitWords({ i, words }: { i: IssueRow; words: string }) {
  const decided = i.flow?.decided
  return (
    <div data-wait className="flex min-w-0 flex-wrap items-baseline gap-x-1 text-12h text-mute">
      <Md issueLinks className="min-w-0 break-words">
        {words}
      </Md>
      {decided && decided.reason === i.flow?.wait && decided.at > 0 && (
        <span>
          · <Age epoch={decided.at} />
        </span>
      )}
    </div>
  )
}

// What the issue is about and when it is done.
function IssueText({ i, groom }: { i: IssueRow; groom: unknown }) {
  const b = useLoadedBoard()
  const body = i.flow?.body?.trim()
  const card: unknown = i.flow?.docs?.groom
  const doc = isGroom(card) ? card : groom
  const done = isGroom(doc) ? doc.done_when : []
  return (
    <>
      {body && body !== first(i.text).trim() && (
        <Fold key={i.id} wide clip={liveRunOf(b, i) ? RUN_CLIP : undefined}>
          <Md issueLinks breaks className="max-w-[60rem] text-body">
            {body}
          </Md>
        </Fold>
      )}
      {done.length > 0 && (
        <div className="min-w-0">
          <div className="text-label font-semibold tracking-wide text-mute uppercase">Done when</div>
          <Md issueLinks className="max-w-[60rem] text-body">
            {done.map(line => `- ${doneText(line)}`).join('\n')}
          </Md>
        </div>
      )}
    </>
  )
}

// An issue's record at a glance, on the desk and in its `now` column: the user's move, what happens, the text and when
// it is done. `messages` adds those for the user, `frame` wraps the move, `className` boxes the rest.
export function IssueGist({
  i,
  talk,
  messages,
  frame,
  className,
}: {
  i: IssueRow
  talk: IssueTalk
  messages?: boolean
  frame?: (yours: ReactNode) => ReactNode
  className?: string
}) {
  const b = useLoadedBoard()
  const counts = useSteward()
  const move = issueMove(b, i)
  const files = openFilesOf(b, i)
  const asked = move.any || files.length > 0
  const waits = asked || i.flow?.stalled ? undefined : rowWait(i, counts)
  const yours = (asked || messages) && (
    <>
      <AskBlock i={i} move={move} talk={talk} />
      {files.length > 0 && <IssueFiles files={files} />}
      {messages && <IssueMessages id={i.id} />}
    </>
  )
  const rest = (
    <>
      <IssueAgent i={i} waits={!!waits} />
      {waits && <WaitWords i={i} words={waits} />}
      <IssueStatus i={i} said={waits ? undefined : i.flow?.wait} waits={waits} />
      {(i.state === 'landed' || closed(i)) && <PatchNote i={i} />}
      <IssueExpect i={i} />
      <HeldAsks i={i} />
      <AfterLand i={i} />
      {!i.flow?.lean && <IssueText i={i} groom={talk.groom?.body} />}
    </>
  )
  return (
    <>
      {frame ? frame(yours && <div className="flex flex-col gap-3">{yours}</div>) : yours}
      {className ? <div className={clsx('flex flex-none flex-col gap-3 empty:hidden', className)}>{rest}</div> : rest}
    </>
  )
}

// The latest groom whole, folded.
export function IssueGroom({ doc }: { doc?: DocVersion }) {
  if (!doc || !isGroom(doc.body)) return null
  return (
    <Section id="issue-groom" title={`Groom v${doc.version}`}>
      <div className="px-3 py-2.5">
        <GroomBody groom={doc.body} />
      </div>
    </Section>
  )
}

// The issue as it stands in its `now` column.
export function IssueNow({ i, talk }: { i: IssueRow; talk: IssueTalk }) {
  return (
    <>
      <IssueGist i={i} talk={talk} messages />
      {/* Out of the column's padding, on the text's vertical as on the desk. */}
      {/* An empty box would still hide the column's `Nothing here now.`. */}
      {isGroom(talk.groom?.body) && (
        <div className="-mx-3 border-t border-line">
          <IssueGroom doc={talk.groom} />
        </div>
      )}
      <RelatedIssues i={i} fixed />
      <TranscriptPath path={i.transcript} />
    </>
  )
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
                stallChip(i),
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
      {panel && hero}
      {(before || i.flow?.stalled) && <WaitLine i={i} />}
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
            {!before && <IssueExpect i={i} />}
            {!before && <HeldAsks i={i} />}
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
