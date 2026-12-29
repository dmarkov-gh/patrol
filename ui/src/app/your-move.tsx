import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import {
  FileDiff,
  GitPullRequest,
  HandHelping,
  Mail,
  Power,
  Rocket,
  Sparkles,
  Tag,
  TriangleAlert,
  Wrench,
  X,
} from 'lucide-react'
import { lazy, type ReactNode, Suspense, useRef, useState } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

import {
  allTasks,
  approvalOfAsk,
  askOf,
  garageAnchor,
  garageMoves,
  instructionWaiting,
  isOffer,
  moveOf,
  mrAnchor,
  newFeatures,
  offerOf,
  refId,
  releaseAnchor,
  rolloutAnchor,
  yourMove,
  yourState,
} from '../lib/board'
import { answerAsk, run } from '../lib/api'
import { agentName, areaLabel } from '../lib/names'
import { releaseState } from '../lib/release'
import { titleOf } from '../features/prompts'
import { taskMoves } from '../features/tasks'
import { leaderName, STEWARD } from '../pages/leader/leader'
import { GARAGE_ROUTE } from '../pages/patrol/feature-pages'
import { DeputyDue, DeputyMark, first } from '../pages/steward/shared'
import { goHash, href } from '../lib/route'
import { useBoard, usePersistent } from '../lib/store'
import { mrState, mrTitle } from '../rows/mr-row'
import { Meta, RefText, ToneText } from '../rows/parts'
import { NextDue, rolloutState } from '../rows/rollout-row'
import { chatLock } from '../pages/task/chat-open'
import { MOVE_ANCHOR, PlannerQuestion } from '../pages/task/planner-ask'
import { Blocks, QuestionAnswer, isUserMessage, MESSAGE_CAP } from '../features/bus'
import { Cmd } from '../ui/cmd'
import { useHeld, useHeldCommand } from '../ui/held'
import { OpenLivePage } from '../ui/live-page'
import { Age, Dot, RowAge, TypeIcon } from '../ui/marks'
import { AgentAsk, bindLabel } from './agent-ask'
import { cap, useCapKeys } from './move-keys'
import {
  authorLabel,
  isAgreed,
  isConfigFile,
  isOpen,
  MarkState,
  ProposalActions,
  reloadKeys,
  SettingProposal,
  targetLabel,
  waitingKeys,
} from '../features/security'
import { useInsideKeys } from '../lib/panel'

import type * as bus from '../api/bus'
import type { FeatureRow } from '../api/web'
import type { Offer } from '../lib/board'
import type { ItemView } from '../lib/cards'
import type { Board, InstructionRow, IssueRow, Move, PlannerAsk, Proposal, Tone } from '../lib/types'

const ROW =
  'flex items-start gap-2 px-2.5 py-1.5 rounded-lg text-12h outline-none cursor-pointer data-[highlighted]:bg-hover'
const HEAD = 'px-2.5 pt-2 pb-1 text-label font-semibold uppercase tracking-wide text-mute'

export type MoveEntry = {
  key: string | number
  title: string
  tip?: string
  tone: Tone
  icon: ReactNode
  verb: string
  meta: ReactNode[]
  to: string
  action?: ReactNode // sits at the row's end; a Cmd's own click never selects the row
  below?: ReactNode // sits under the row's meta
  stay?: boolean // no page shows the row: selecting it goes nowhere, the walk opens it in Your move
  mono?: boolean // the title is code
  fold?: boolean // a group of folding rows shows MESSAGE_CAP of them, the rest on Show more
  tally?: false // the row stands for others already counted, so the Your move counter skips it
  rows?: number[] // the delivery ids it stands for
  desk?: { page: 'tasks' | 'issues' | 'reviews'; of: string; ask?: string } // its desk row, `ask` in the ask book
}

// The window event that opens Your move.
export const OPEN_MOVES = 'patrol:your-move'

const select = (e: MoveEntry) => (ev: Event) => (e.stay ? ev.preventDefault() : goHash(e.to))

// The planner's question in the menu: a button per option, and Write…, which selects the row to land on the task page's field.
function PlannerMoveAction({ taskKey, ask, chat }: { taskKey: string; ask: PlannerAsk; chat?: string }) {
  const box = useRef<HTMLDivElement>(null)
  return (
    <div ref={box} className="pt-1.5">
      <PlannerQuestion
        taskKey={taskKey}
        ask={ask}
        locked={chatLock({ chat })}
        onWrite={() => box.current?.closest<HTMLElement>('[role=menuitem]')?.click()}
      />
    </div>
  )
}

// An action in the menu: the row holds Done, Refuse and the reply field, and in Bridge `p` presses its issue's live page.
function AskMoveAction({ move }: { move: Move }) {
  const box = useRef<HTMLDivElement>(null)
  const keys = useCapKeys(box)
  return (
    <div ref={box} className="pt-1.5">
      <AgentAsk ask={askOf(move)} liveCue={keys ? cap('p') : undefined} />
    </div>
  )
}

const state = (tone: Tone, text: ReactNode) => (
  <ToneText key="state" tone={tone}>
    {text}
  </ToneText>
)

const mono = (key: string, text: ReactNode, accent?: boolean) => (
  <span key={key} className={clsx('font-mono', accent && 'text-accent')}>
    {text}
  </span>
)

const deliveryTo = (anchor: string) => href('tasks') + '#' + anchor

function instructionVerb(w?: InstructionRow) {
  if (w?.state === 'proposed') return 'Approve the proposed instruction'
  return w?.repo ? `Drop ${w.repo} from the instruction` : 'Turn the instruction off'
}

// A task's file opens on its Files tab, an issue's in its Changes, patrol's own on the Patrol page.
function proposalHref(p: Proposal) {
  const [kind, id] = p.owner.split(':')
  if (kind === 'task') return href('task', id, 'files', 'proposal-' + p.id)
  if (kind === 'issue') return href('issues', 'issue', id) + '#issue-diff'
  return href('patrol') + '#proposal-' + p.id
}

// Where the move alone says its file is.
function fileHref(m: Move) {
  if (m.task) return href('task', m.task)
  return m.item && m.item_kind === 'issue' ? href('issues', 'issue', String(m.item)) : href('patrol')
}

// The issue whose desk row draws the file.
function fileIssue(m: Move, p?: Proposal) {
  if (!p) return m.item && m.item_kind === 'issue' && !m.task ? String(m.item) : undefined
  const [kind, id] = p.owner.split(':')
  return kind === 'issue' ? id : undefined
}

// A proposal waiting for the user as a row; the proposal itself may be off the board.
function fileEntry(b: Board, m: Move): MoveEntry {
  const p = b.proposals?.find(x => x.id === refId(m.ref))
  const issue = fileIssue(m, p)
  const s = p?.setting
  if (p && s) {
    // An empty value beside an error is unknown, not unset.
    const now = s.now || (p.error ? '' : 'unset')
    return {
      key: 'proposal' + p.id,
      rows: [m.id],
      title: s.key + (now && ' ' + now) + ' → ' + s.value,
      mono: true,
      tone: 'you',
      icon: <TypeIcon icon={FileDiff} tone="you" title="Recommended setting" />,
      verb: 'Apply or reject',
      meta: [
        state('you', 'setting'),
        p.stale && 'changed since',
        mono('author', s.agent),
        <Age key="at" epoch={p.at} className="text-time text-faint" />,
      ],
      to: '',
      stay: true,
      below: <SettingMove p={p} />,
    }
  }
  if (p && isConfigFile(p)) {
    return {
      desk: issue ? { page: 'issues', of: issue, ask: 'files' } : undefined,
      key: 'proposal' + p.id,
      rows: [m.id],
      title: 'config.yml: ' + p.why,
      tone: 'you',
      icon: <TypeIcon icon={FileDiff} tone="you" title="Proposed file" />,
      verb: p.conflict ? 'Reject' : 'Apply or reject',
      meta: [state('you', 'proposed file'), p.stale && 'changed since', mono('author', authorLabel(p))],
      to: proposalHref(p),
      below: <SettingMove p={p} />,
    }
  }
  return {
    desk: issue ? { page: 'issues', of: issue, ask: 'files' } : undefined,
    key: 'proposal' + (p?.id ?? m.id),
    rows: [m.id],
    title: p ? p.path + ': ' + p.why : m.text,
    tone: 'you',
    icon: <TypeIcon icon={FileDiff} tone="you" title="Proposed file" />,
    verb: 'Apply or reject',
    meta: [
      state('you', p ? targetLabel(p).text : 'proposed file'),
      p?.stale && 'changed since',
      mono('author', p?.author ?? m.sender),
    ],
    to: p ? proposalHref(p) : fileHref(m),
  }
}

// A config.yml the user applied that a reload writes, or whose keys wait for one: nothing to answer, so no count takes it.
function reloadEntry(p: Proposal): MoveEntry {
  const waits = reloadKeys(p)
  const [one] = waits
  return {
    key: 'reload' + p.id,
    title:
      waits.length === 1 ? `${one.feature}.${one.key} → ${one.gone ? 'unset' : one.value}` : 'config.yml: ' + p.why,
    mono: waits.length === 1,
    tone: 'you',
    icon: <TypeIcon icon={FileDiff} tone="you" title="Waits for reload" />,
    verb: p.conflict ? 'Reject' : 'Reload',
    meta: [
      state('you', p.setting ? 'setting' : 'proposed file'),
      isAgreed(p) && 'you applied it',
      mono('author', p.setting?.agent ?? authorLabel(p)),
      <Age key="at" epoch={p.at} className="text-time text-faint" />,
    ],
    to: '',
    stay: true,
    tally: false,
    below: <SettingMove p={p} />,
  }
}

const halt = (e: { stopPropagation: () => void }) => e.stopPropagation()

// Keeps typing and clicks inside, so in a menu row they never select the row or start typeahead; on a Bridge page the
// keys pass on to the page.
function Inside({ className, children }: { className?: string; children: ReactNode }) {
  const keys = useInsideKeys()
  return (
    <div
      role="presentation"
      className={className}
      onClick={halt}
      onPointerDown={halt}
      onPointerMove={halt}
      onPointerUp={halt}
      onKeyDown={keys}
    >
      {children}
    </div>
  )
}

// In Bridge `a` and `r` on the row press Apply, or Reload, and Reject; Apply and Reject arm first and act on the second
// press. `l` switches the rows and the file's diff.
function SettingMove({ p }: { p: Proposal }) {
  const box = useRef<HTMLDivElement>(null)
  const keys = useCapKeys(box)
  return (
    <div ref={box} className="flex min-w-0 flex-col gap-2 pt-1.5">
      <Inside>
        <SettingProposal p={p} cue={keys ? cap('l') : undefined} />
      </Inside>
      {!p.setting && isOpen(p) && (p.failed || p.stale || (p.error && !p.conflict)) && (
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 text-meta">
          <MarkState p={p} />
        </div>
      )}
      <Inside className="flex flex-wrap items-center gap-2">
        <ProposalActions p={p} cues={keys ? { apply: cap('a'), reject: cap('r') } : undefined} />
      </Inside>
    </div>
  )
}

const FeatureMove = lazy(() => import('./feature-move').then(m => ({ default: m.FeatureMove })))

// A new feature, off until the user answers.
function featureEntry(f: FeatureRow): MoveEntry {
  return {
    key: 'feature' + f.name,
    title: f.name,
    mono: true,
    tone: 'you',
    icon: <TypeIcon icon={Power} tone="you" title="New feature" />,
    verb: 'Turn on or keep off',
    meta: [
      state('you', 'new feature'),
      'off until you answer',
      !!f.since && <Age key="at" epoch={f.since} className="text-time text-faint" />,
    ],
    to: href('patrol', 'feature', f.name),
    below: (
      <Inside className="pt-1.5">
        <Suspense fallback={<p>{f.what}</p>}>
          <FeatureMove f={f} />
        </Suspense>
      </Inside>
    ),
  }
}

export const requestCount = (n: number) => n + (n === 1 ? ' request' : ' requests')

const REASON_MAX = 500
const oneLine = (s: string) => s.trim().replace(/\s+/g, ' ')

function closes(n: number) {
  if (n === 1) return 'the request'
  return n === 2 ? 'both requests' : `all ${n} requests`
}

// Start opens the task's chat; No closes the offer's requests and waits for a reason; Not now keeps an offer of guides.
export function OfferAnswer({ offer }: { offer: Offer }) {
  const hold = useHeldCommand('offer:' + offer.id, String(offer.id))
  const draft = 'offer-' + offer.id
  const [text, setText] = usePersistent('draft:' + draft, '')
  const [open, setOpen] = useState(false)
  const shown = hold.kept?.text ?? text
  const reason = oneLine(shown)
  const what = closes(offer.requests.length)
  const guides = offer.requests.length > 0 && offer.requests.every(w => w.guide)
  return (
    <Inside className="t-you rounded-lg border border-[var(--t)]/40 px-2 py-1 text-12h">
      <div className="flex items-center gap-x-2">
        <span className="min-w-0 flex-1 truncate font-medium text-[var(--t)]" title={`${offer.from} proposes a task`}>
          {offer.from} proposes a task
        </span>
        <Cmd
          cmd=""
          start="tasks"
          onPress={() => void hold.send('request-start', { id: offer.id })}
          icon={<Power className="size-3.5" />}
          label="Start"
          title="Open a chat that files the task"
          busy={hold.held}
        />
        {guides ? (
          <Cmd
            cmd=""
            onPress={() => void hold.send('request-decline', { id: offer.id, text: 'not now' })}
            icon={<X className="size-3.5" />}
            label="Not now"
            title="Keep the guide and offer it again after the period"
            busy={hold.held}
          />
        ) : (
          <Cmd
            cmd=""
            onPress={() => setOpen(!open)}
            local
            icon={<X className="size-3.5" />}
            label="No"
            title={`Close ${what} with a reason`}
            busy={hold.held}
          />
        )}
      </div>
      {(open || hold.kept?.text !== undefined) && (
        <div className="mt-1.5 mb-0.5 flex flex-col items-start gap-1.5">
          <textarea
            value={shown}
            readOnly={hold.held}
            data-unsent={(!!reason && !hold.held) || undefined}
            onChange={e => setText(e.target.value)}
            rows={2}
            maxLength={REASON_MAX}
            placeholder={`Why not — closes ${what} with this reason`}
            aria-label="Why not"
            className="w-full min-w-0 rounded-lg border border-line bg-raised px-2.5 py-1.5 text-body text-fg outline-none focus:border-accent"
          />
          <span className="flex flex-wrap items-center gap-2">
            <Cmd
              cmd=""
              onPress={() => void hold.send('request-decline', { id: offer.id, text: reason }, { text: shown }, draft)}
              label="Send"
              title={reason ? `Close ${what}` : 'Write a reason first'}
              inert={!reason}
              busy={hold.held}
            />
            {!reason && <span className="text-mute">Write a reason first</span>}
          </span>
        </div>
      )}
    </Inside>
  )
}

const shortRepoPath = (repo: string) => repo.replace(/^[^/]+\/[^/]+\//, '')

// The requests of an offer, each a link to its row with the repos the offer holds and its age.
export function OfferRequests({ offer }: { offer: Offer }) {
  return (
    <ul className="flex flex-col gap-0.5 text-12">
      {offer.requests.map(w => (
        <li key={w.id} className="break-words">
          <a
            href={href('patrol', 'instructions') + '#instruction-' + w.id}
            onClick={halt}
            className="font-mono text-accent hover:underline"
          >
            #{w.id}
          </a>{' '}
          {w.text}{' '}
          <span className="font-mono text-meta text-mute">
            {(w.marks ?? [])
              .filter(m => m.offer === offer.id)
              .map(m => shortRepoPath(m.repo))
              .join(' ')}
          </span>{' '}
          {!!w.created && <Age epoch={w.created} className="text-time text-faint" />}
        </li>
      ))}
    </ul>
  )
}

// Starts a task from one request; held until the request's row loses `start` or a new run of the command fails.
export function StartTask({ w, note }: { w: InstructionRow; note?: string }) {
  const hold = useHeld('request-task:' + w.id)
  const board = useBoard()
  const failed = (b: Board | null) =>
    b?.commands?.find(c => c.cmd === 'request-task' && c.target === String(w.id) && c.state === 'failed')?.ts
  const press = () => {
    const seen = failed(board)
    const over = (b: Board) => {
      const ts = failed(b)
      return Promise.resolve(!b.instructions.find(x => x.id === w.id)?.start || (ts !== undefined && ts !== seen))
    }
    void hold.send(() => run('request-task', { id: w.id }), undefined, over)
  }
  return (
    <Inside className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <Cmd
        cmd=""
        start="tasks"
        onPress={press}
        icon={<Power className="size-3.5" />}
        label="Start task"
        title="Open a chat that files a task from this request"
        busy={hold.held}
      />
      <span className="text-meta text-mute">
        {!!w.created && (
          <>
            asked <Age epoch={w.created} />
          </>
        )}
        {note && (w.created ? ' · ' : '') + note}
      </span>
    </Inside>
  )
}

// A task an agent offers, as a row holding its answer.
function offerEntry(b: Board, m: Move): MoveEntry {
  const offer = offerOf(b, m)
  return {
    key: 'offer' + offer.id,
    rows: [m.id],
    title: offer.title,
    tone: 'you',
    icon: <TypeIcon icon={Sparkles} tone="you" title="Task offer" />,
    verb: 'Start or decline the task',
    meta: [
      state('you', 'task offered'),
      'from ' + offer.from,
      requestCount(offer.requests.length),
      <Age key="at" epoch={m.at} className="text-time text-faint" />,
    ],
    to: href('patrol', 'instructions') + '#offer-' + offer.id,
    below: (
      <div className="flex flex-col gap-1.5 pt-1">
        {offer.why && <div className="break-words text-mute">{offer.why}</div>}
        <OfferAnswer offer={offer} />
        <OfferRequests offer={offer} />
      </div>
    ),
  }
}

// An instruction waiting for the user as a row; the instruction itself may have left the board.
function instructionEntry(b: Board, m: Move): MoveEntry {
  const id = refId(m.ref)
  const w = b.instructions.find(x => x.id === id)
  return {
    key: 'instruction' + id,
    rows: [m.id],
    title: w?.text ?? m.text,
    tone: 'you',
    icon: <TypeIcon icon={Sparkles} tone="you" title="Instruction" />,
    verb: instructionVerb(w),
    meta: [
      state('you', (w && instructionWaiting(w)) ?? ''),
      mono('id', '#' + id, true),
      ...(w
        ? [titleOf(b.instruction_targets ?? [], w.target) + (w.marks?.length ? ` · ${w.marks.length} repos` : '')]
        : []),
      [w?.asker ?? m.sender, w?.reason].filter(Boolean).join(': '),
    ],
    to: href('patrol', 'instructions') + '#instruction-' + id,
    below: w?.start && w.state === 'proposed' && (
      <div className="pt-1.5">
        <StartTask w={w} note="skips Approve and the next deep pass" />
      </div>
    ),
  }
}

// The options or text field of a question that expects an answer; switch and pick options stay on the item's page.
function answerBelow(m?: Move) {
  const asked = m?.expects === 'answer' ? m.blocks?.question : undefined
  if (!m || !asked || asked.options?.some(o => o.switch || o.pick?.length)) return undefined
  return (
    <div className="pt-1.5">
      <QuestionAnswer
        key={m.id}
        ask={m.id}
        kind={m.item_kind}
        question={asked}
        send={(option, said) => answerAsk(m.id, option, said)}
      />
    </div>
  )
}

// The open question of the part a task row's key `TASK:ID` names.
const partQuestionOf = (waiting: Move[], key: string) =>
  waiting.find(m => m.kind === 'question' && m.item_kind === 'part' && key.endsWith(':' + m.item))

// The deputy on an issue's question: judging it, or why it does not yet.
function judgeMeta(i?: IssueRow) {
  const name = agentName('deputy')
  if (i?.flow?.ask_taken) return undefined
  if (i?.flow?.judging)
    return (
      <span key="judge" className="t-work tone">
        <span aria-hidden className="mr-1 inline-block align-[-2px]">
          <DeputyMark />
        </span>
        {name} judges
      </span>
    )
  if (i?.flow?.judge_left) return <span key="judge">{`${name} left it to you: ${i.flow.judge_left}`}</span>
  return i?.flow?.judge_wait && <span key="judge">{`${name} ${i.flow.judge_wait}`}</span>
}

// An issue's id with the time left before the deputy takes its question, one item so that no separator outlives the time.
const issueId = (id: number, i?: IssueRow) => (
  <span key="id">
    {mono('id', '#' + id, true)}
    {i && <DeputyDue i={i} lead=" · " />}
  </span>
)

// The issue's live page under its row; in Bridge `p` on the row presses it.
function LiveMove({ issue }: { issue: number }) {
  const box = useRef<HTMLDivElement>(null)
  const keys = useCapKeys(box)
  return (
    <div ref={box} className="flex pt-1.5 empty:hidden">
      <OpenLivePage issue={issue} cue={keys ? cap('p') : undefined} />
    </div>
  )
}

const issueBelow = (issue?: IssueRow, m?: Move) =>
  issue?.flow?.live_page ? (
    <>
      {answerBelow(m)}
      <LiveMove issue={issue.id} />
    </>
  ) : (
    answerBelow(m)
  )

// An issue's open question as a row, titled by the issue; one that expects an answer holds its options or text field.
function issueQuestionEntry(b: Board, m: Move, stewardName: string): MoveEntry {
  const issue = b.steward.issues.find(i => i.id === m.item)
  const text = issue?.text ?? m.text
  return {
    below: issueBelow(issue, m),
    key: 'issue' + m.item,
    rows: [m.id],
    title: first(text),
    tip: text.includes('\n') ? '#' + m.item + ' · ' + text : undefined,
    tone: 'you',
    icon: <TypeIcon icon={Wrench} tone="you" title={stewardName} />,
    verb: 'Answer ' + stewardName,
    meta: [state('you', 'asks you'), issueId(m.item ?? 0, issue), judgeMeta(issue)],
    to: href('issues', 'issue', String(m.item)),
    desk: { page: 'issues', of: String(m.item), ask: String(m.id) },
  }
}

function issueAskVerb(b: Board, m: Move) {
  if (approvalOfAsk(b, m.item, m.id)) return 'Approve, rework or wontfix'
  return m.command ? 'Run the command' : 'Do what the issue waits for'
}

// Blocks beyond the text a row's title already shows.
const hasMore = (b: bus.Blocks) =>
  !!(b.refs?.length || Object.keys(b.facts ?? {}).length || b.commands?.length || b.meta)

// The unread messages to the user, a group per sender, the newest first; a message always asks one Read.
function messageGroups(b: Board, waiting: Move[]): [string, MoveEntry[]][] {
  const groups = new Map<string, MoveEntry[]>()
  for (const m of waiting.filter(x => isUserMessage(x.kind)).reverse()) {
    const from = b.areas?.find(x => x.area.agent === m.sender)?.area
    const blocks = m.blocks ?? {}
    const more = hasMore(blocks)
    let to = href('patrol')
    if (from) to = href('team', m.sender) + '#said-' + m.id
    else if (m.task) to = href('task', m.task) + '#message-' + m.id
    else if (m.item_kind === 'issue') to = href('issues', 'issue', String(m.item)) + '#message-' + m.id
    const entry: MoveEntry = {
      key: 'message' + m.id,
      title: blocks.text?.markdown ?? m.text,
      tone: 'you',
      icon: <TypeIcon icon={Mail} tone="you" title="Message" />,
      verb: 'Read',
      meta: more ? [] : ['message', <Age key="at" epoch={m.at} className="text-time text-faint" />],
      below: more && (
        <Blocks rest lead="message" blocks={{ ...blocks, meta: { at: m.at, ...blocks.meta } }} className="pt-0.5" />
      ),
      to,
      action: (
        <Cmd cmd="delivery-read" args={{ ids: [m.id] }} label="Read" title="Mark the message read" track={false} />
      ),
      fold: true,
    }
    const label = from?.name ?? m.sender
    groups.set(label, [...(groups.get(label) ?? []), entry])
  }
  return [...groups]
}

// The user's inbox as one row with the unread count, opening the user's Messages tab.
function inboxEntry(waiting: Move[]): [string, MoveEntry[]] | undefined {
  const n = waiting.filter(x => isUserMessage(x.kind)).length
  if (!n) return undefined
  return [
    'Inbox',
    [
      {
        key: 'inbox',
        title: `Messages · ${n} unread`,
        tone: 'you',
        icon: <TypeIcon icon={Mail} tone="you" title="Messages" />,
        verb: 'Open',
        meta: [],
        to: href('team', 'user') + '#panel-messages',
        tally: false,
      },
    ],
  ]
}

// As the Reviews desk names the ask in its book.
function reviewAsk(c: ItemView) {
  const ask = c.asks?.findLast(a => !a.answered) ?? c.ask
  return ask && String(ask.id)
}

// The feature of an ask's item kind.
const ITEM_FEATURE: Record<string, string> = { issue: 'issues', part: 'tasks', review: 'reviews' }

export function moveGroups(b: Board): [string, MoveEntry[]][] {
  const live = (feature?: string) => !b.features?.some(f => f.name === feature && !f.live)
  const on = <T,>(feature: string, list: T[]) => (live(feature) ? list : [])
  const all = yourMove(b)
  const { moves: waiting } = all
  const mrs = on('gitlab', all.mrs)
  const rel = on('gitlab', all.rel)
  const rev = on('reviews', all.rev)
  const ro = on('rollouts', all.ro)
  const issues = on('issues', all.issues)
  const moves = taskMoves(b)
  const taskKey = (k: string) => mono('key', k, true)
  const chatOf = (key: string) => allTasks(b).find(t => t.key === key)?.chat
  const stewardName = leaderName(b, STEWARD)
  const inbox = inboxEntry(waiting)
  return [
    [
      'Tasks',
      on('tasks', [
        ...moves.asks.map(a => ({
          key: a.key,
          rows: [a.ask?.id, partQuestionOf(waiting, a.key)?.id].filter(id => id !== undefined),
          title: a.text,
          tone: 'you' as const,
          icon: <Dot tone="you" />,
          verb: a.verb,
          meta: [
            state('you', 'your move'),
            taskKey(a.refText),
            a.ask && !a.planner && 'Planner starts on your answer',
            a.ask && <Age key="at" epoch={a.ask.at} className="text-time text-faint" />,
          ],
          to: href(...a.to) + (a.ask ? '#' + MOVE_ANCHOR : ''),
          desk: { page: 'tasks' as const, of: a.refText, ask: a.key.slice(a.key.lastIndexOf(':') + 1) },
          below: a.ask ? (
            <PlannerMoveAction taskKey={a.refText} ask={a.ask} chat={chatOf(a.refText)} />
          ) : (
            answerBelow(partQuestionOf(waiting, a.key))
          ),
        })),
        ...moves.rest.map(t => {
          const m = moveOf(t)
          return {
            key: t.key,
            title: t.summary,
            tone: t.tone,
            icon: <Dot tone={t.tone} />,
            verb: m.verb,
            meta: [state(t.tone, t.line), taskKey(t.key), m.why !== t.line && m.why],
            to: href('task', t.key),
            desk: { page: 'tasks' as const, of: t.key },
          }
        }),
        ...waiting.filter(isOffer).map(m => offerEntry(b, m)),
      ]),
    ],
    ['New features', newFeatures(b).map(featureEntry)],
    [
      'Files',
      [
        ...waiting.filter(m => m.kind === 'proposal').map(m => fileEntry(b, m)),
        ...(b.proposals ?? []).filter(p => isAgreed(p) || waitingKeys(p).length > 0).map(reloadEntry),
      ],
    ],
    [
      'MRs',
      mrs.map(m => ({
        key: m.url,
        title: mrTitle(m),
        tone: m.tone,
        icon: <TypeIcon icon={GitPullRequest} tone={m.tone} title="MR" />,
        verb: moveOf(m).verb,
        meta: [state(m.tone, mrState(m)), <RefText key="ref" name={m.name} />],
        to: deliveryTo(mrAnchor(m)),
      })),
    ],
    [
      'Releases',
      rel.map(r => ({
        key: r.url,
        title: r.title,
        tone: r.tone,
        icon: <TypeIcon icon={Tag} tone={r.tone} title="Release" />,
        verb: moveOf(r).verb,
        meta: [state(r.tone, releaseState(r)), <RefText key="ref" name={r.name} />, mono('tag', r.tag, true)],
        to: deliveryTo(releaseAnchor(r)),
      })),
    ],
    [
      'Reviews',
      rev.map(c => ({
        key: 'review' + c.id,
        rows: [reviewAsk(c)].filter(Boolean).map(Number),
        title: c.title,
        tone: 'you' as const,
        icon: <TypeIcon icon={GitPullRequest} tone="you" title="Review" />,
        verb: 'Pick findings',
        meta: [state('you', 'your pick'), c.extra?.author, c.repo && mono('repo', c.repo.split('/').pop() ?? c.repo)],
        to: href('reviews', String(c.id)),
        desk: { page: 'reviews' as const, of: String(c.id), ask: reviewAsk(c) },
      })),
    ],
    [
      'Deploys',
      ro.map(r => ({
        key: r.id,
        title: r.service + ' ' + r.env + ' ' + r.ref,
        tone: r.tone,
        icon: <TypeIcon icon={Rocket} tone={r.tone} title="Deploy check" />,
        verb: moveOf(r).verb,
        meta: [
          state(
            r.tone,
            <>
              {rolloutState(r)}
              <NextDue r={r} />
            </>,
          ),
          r.verdict,
          <RowAge key="at" ts={r.ts} />,
        ],
        to: deliveryTo(rolloutAnchor(r)),
      })),
    ],
    [
      stewardName,
      [
        ...on('issues', waiting)
          .filter(m => m.kind === 'question' && m.item_kind === 'issue')
          .map(m => issueQuestionEntry(b, m, stewardName)),
        ...issues.map(i => ({
          key: 'issue' + i.id,
          title: first(i.text),
          tip: i.text.includes('\n') ? '#' + i.id + ' · ' + i.text : undefined,
          tone: 'you' as const,
          icon: <TypeIcon icon={Wrench} tone="you" title={stewardName} />,
          verb: 'Answer ' + stewardName,
          meta: [state('you', yourState(i)), issueId(i.id, i), judgeMeta(i)],
          to: href('issues', 'issue', String(i.id)),
          desk: { page: 'issues' as const, of: String(i.id), ask: i.ask && String(i.ask.id) },
          below: issueBelow(i),
        })),
        ...waiting
          .filter(m => m.kind === 'action' && m.item && live(ITEM_FEATURE[m.item_kind ?? '']))
          .map(m => ({
            key: 'ask' + m.id,
            rows: [m.id],
            title: m.text,
            tone: 'you' as const,
            icon: <TypeIcon icon={HandHelping} tone="you" title="Ask" />,
            verb: issueAskVerb(b, m),
            meta: [
              state('you', 'asks you'),
              mono('id', '#' + m.item, true),
              bindLabel(m.bind),
              <Age key="at" epoch={m.at} className="text-time text-faint" />,
            ],
            to: href('issues', 'issue', String(m.item)),
            desk: { page: 'issues' as const, of: String(m.item), ask: 'step-' + m.id },
            below: <AskMoveAction move={m} />,
          })),
        ...waiting.filter(m => m.kind === 'instruction' && !isOffer(m)).map(m => instructionEntry(b, m)),
      ],
    ],
    [
      'Area agents',
      waiting
        .filter(m => m.kind === 'action' && !m.item)
        .map(m => {
          const from = b.areas?.find(x => x.area.agent === m.sender)?.area
          const todo = m.command ? 'Run the command' : 'Do what the agent asks'
          return {
            key: 'ask' + m.id,
            rows: [m.id],
            title: m.text,
            tone: 'you' as const,
            icon: <TypeIcon icon={HandHelping} tone="you" title="Ask" />,
            verb: m.options?.length ? 'Pick an option' : todo,
            meta: [
              state('you', 'asks you'),
              from ? areaLabel(from) : m.sender,
              <Age key="at" epoch={m.at} className="text-time text-faint" />,
            ],
            to: from ? href('team', m.sender) + '#st-area-asks' : href('patrol'),
            below: <AskMoveAction move={m} />,
          }
        }),
    ],
    ...(inbox ? [inbox] : []),
    ...messageGroups(b, waiting),
    [
      'Garage',
      garageMoves(b).map(c => ({
        key: garageAnchor(c),
        title: c.what,
        tone: 'you' as const,
        icon: <TypeIcon icon={TriangleAlert} tone="you" title="Garage" />,
        verb: 'Fix in Garage',
        meta: [state('you', 'your fix'), c.feature],
        to: href(...GARAGE_ROUTE) + '#' + garageAnchor(c),
      })),
    ],
  ]
}

// The menu's entries in its order, each waiting item once.
export const moveStops = (groups: [string, MoveEntry[]][]): MoveEntry[] =>
  groups.flatMap(([, items]) => items.filter(e => e.tally !== false))

export const moveCount = (groups: [string, MoveEntry[]][]) => moveStops(groups).length

// One group of the menu; a group of folding rows shows MESSAGE_CAP of them, the rest behind Show more N.
function MoveGroup({ label, items }: { label: string; items: MoveEntry[] }) {
  const [all, setAll] = useState(false)
  const folds = !all && items.length > MESSAGE_CAP && items.every(e => e.fold)
  return (
    <>
      <DM.Label className={HEAD}>{label}</DM.Label>
      {(folds ? items.slice(0, MESSAGE_CAP) : items).map(e => (
        <DM.Item
          key={e.key}
          data-stop={e.key}
          data-leaves={e.stay ? undefined : e.to}
          className={ROW}
          onSelect={select(e)}
        >
          <span className="mt-0.5 flex size-4 flex-none items-center justify-center">{e.icon}</span>
          <div className="min-w-0 flex-1">
            <span className="line-clamp-2">
              <span className="font-medium">
                <ToneText tone={e.tone}>{e.verb}</ToneText>
              </span>{' '}
              {e.mono ? (
                <span className="font-mono">{e.title}</span>
              ) : (
                <Markdown remarkPlugins={[remarkGfm]} allowedElements={[]} unwrapDisallowed>
                  {e.title}
                </Markdown>
              )}
            </span>
            <Meta items={e.meta} />
            {e.below}
          </div>
          {e.action && <span className="flex-none">{e.action}</span>}
        </DM.Item>
      ))}
      {folds && (
        <DM.Item
          className={clsx(ROW, 'text-mute')}
          onSelect={e => {
            e.preventDefault()
            setAll(true)
          }}
        >
          Show more {items.length - MESSAGE_CAP}
        </DM.Item>
      )}
    </>
  )
}

// What waits for the user, as menu items.
export function YourMoveList({ b }: { b: Board }) {
  return moveGroups(b)
    .filter(([, items]) => items.length)
    .map(([label, items], g) => <MoveGroup key={label + g} label={label} items={items} />)
}
