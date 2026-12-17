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
import { type ReactNode, useRef, useState } from 'react'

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
  offerOf,
  refId,
  releaseAnchor,
  rolloutAnchor,
  yourMove,
  yourState,
} from '../lib/board'
import { answerAsk, run } from '../lib/api'
import { areaLabel } from '../lib/names'
import { releaseState } from '../lib/release'
import { designAct } from '../features/pocket'
import { titleOf } from '../features/prompts'
import { taskMoves } from '../features/tasks'
import { leaderName, STEWARD } from '../pages/leader/leader'
import { GARAGE_ROUTE } from '../pages/patrol/feature-pages'
import { first } from '../pages/steward/shared'
import { href } from '../lib/route'
import { useBoard, usePersistent } from '../lib/store'
import { mrState, mrTitle } from '../rows/mr-row'
import { Meta, RefText, ToneText } from '../rows/parts'
import { NextDue, rolloutState } from '../rows/rollout-row'
import { chatLock } from '../pages/task/chat-open'
import { MOVE_ANCHOR, PlannerQuestion } from '../pages/task/planner-ask'
import { Blocks, QuestionAnswer, isUserMessage, MESSAGE_CAP } from '../features/bus'
import { Cmd } from '../ui/cmd'
import { copyText } from '../ui/command-block'
import { useHeld, useHeldCommand } from '../ui/held'
import { Age, Dot, RowAge, TypeIcon } from '../ui/marks'
import { AgentAsk, bindLabel } from './agent-ask'
import { targetLabel } from '../features/security'
import { goHash, usePair } from './wide-link'

import type * as bus from '../api/bus'
import type { PocketAct } from '../features/pocket'
import type { Offer } from '../lib/board'
import type { Board, InstructionRow, IssueRow, Move, PlannerAsk, Proposal, TaskRow, Tone } from '../lib/types'

type TaskAsk = ReturnType<typeof taskMoves>['asks'][number]

const ROW =
  'flex items-start gap-2 px-2.5 py-1.5 rounded-lg text-[12.5px] outline-none cursor-pointer data-[highlighted]:bg-hover'
const HEAD = 'px-2.5 pt-2 pb-1 text-[11px] font-semibold uppercase tracking-wide text-mute'

// A row's short card on the pocket page, in place of the menu's `below` and `action`.
export type MoveCard = {
  options?: string[]
  commands?: string[] // as Copy writes them, the `cd` included
  facts?: bus.Facts
  refs?: string[]
  act?: PocketAct // only the pocket page draws it
  mac?: string // why the phone does not take the row, or not all of it
}

export type MoveEntry = {
  card?: MoveCard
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
  fold?: boolean // a group of folding rows shows MESSAGE_CAP of them, the rest on Show more
  tally?: false // the row stands for others already counted, so the Your move counter skips it
}

const select = (e: MoveEntry, paired: boolean) => () => goHash(e.to, paired)

function moveCard(m: Move | undefined, shell: string | undefined): MoveCard | undefined {
  if (!m) return undefined
  const b = m.blocks ?? {}
  const commands = [...(m.command ? [{ command: m.command, dir: m.dir }] : []), ...(b.commands ?? [])]
  return {
    options: (b.question?.options ?? m.options ?? []).map(o => o.label),
    commands: commands.map(c => copyText(c.command, c.dir, shell)),
    facts: b.facts,
    refs: b.refs?.map(r => r.name ?? r.kind + ' ' + r.id),
  }
}

// The options of a planner's question a phone may answer by; patrol refuses it any other.
const onPhone = (o: bus.Option) => ['', 'approve', 'reply'].includes(o.action ?? '')

function plannerAct(task: string, title: string, ask: PlannerAsk, locked?: string): PocketAct {
  const rest = ask.options.filter(o => !onPhone(o))
  return {
    kind: 'answer',
    ask: ask.id,
    task,
    question: ask.question.trim() === title ? undefined : ask.question,
    options: ask.options.filter(onPhone).map(o => ({ key: o.key, label: o.label, reply: o.action === 'reply' })),
    mac: rest.map(o => o.label).join(', ') || undefined,
    locked,
  }
}

// What an issue's question is about, by its step and its options' actions.
function askLead(step: string | undefined, options: bus.Option[] = []): string {
  const has = (action: string) => options.some(o => o.action === action)
  if (step === 'groom') return 'Groom'
  if (has('land')) return 'Land'
  if (step === 'mockup' && has('approve')) return 'Mockup'
  return has('continue') ? 'Rounds cap' : 'Question'
}

// The question of an issue; patrol says with the issue what of it a phone may answer.
function issueAct(b: Board, m: Move): PocketAct | undefined {
  if (!m.item) return undefined
  const step = b.steward.issues.find(i => i.id === m.item)?.flow?.trail?.find(s => s.id === m.step)?.step
  const lead = `${askLead(step, m.blocks?.question?.options ?? m.options)} of #${m.item}`
  return { kind: 'issue', ask: m.id, issue: m.item, lead, question: m.text }
}

// The card of an issue that waits for the user with no delivery of its question, which its own row holds.
function askingCard(i: IssueRow): MoveCard {
  const ask = i.flow?.ask
  if (!ask || ask.answered) return { mac: 'its question is answered there' }
  const lead = `${askLead(i.flow?.trail?.at(-1)?.step, ask.options)} of #${i.id}`
  return { act: { kind: 'issue', ask: ask.id, issue: i.id, lead, question: ask.question } }
}

// An agent's action; one an open approval waits on is the Mac's, as refusing it closes the issue.
function askCard(b: Board, m: Move): MoveCard {
  const card = moveCard(m, b.shell)
  if (approvalOfAsk(b, m.item, m.id)) return { ...card, mac: 'an approval allows a command there' }
  const act = { kind: 'ask', ask: m.id, to: m.item ? 'the steward' : 'the agent' } as const
  if (m.command) return { ...card, act: { ...act, done: false, hint: 'Run it on the Mac, then mark it done there.' } }
  if (m.bind) return { ...card, act: { ...act, done: false, hint: 'Mark it done on the Mac.' } }
  return { ...card, act: { ...act, done: true } }
}

const seenAct = (t: TaskRow): PocketAct | undefined =>
  t.fresh && t.seen_id
    ? { kind: 'read', label: 'Seen', call: { cmd: 'seen', args: { task: t.key, upto: t.seen_id } } }
    : undefined

const readAct = (cmd: 'delivery-read' | 'review-seen', id: number): PocketAct => ({
  kind: 'read',
  label: 'Read',
  call: { cmd, args: { ids: [id] } },
})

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

// An action in the menu: the row holds Done, Refuse and the reply field.
function AskMoveAction({ move }: { move: Move }) {
  return (
    <div className="pt-1.5">
      <AgentAsk ask={askOf(move)} />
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

// A proposal waiting for the user as a row; the proposal itself may be off the board.
function fileEntry(b: Board, m: Move): MoveEntry {
  const p = b.proposals?.find(x => x.id === refId(m.ref))
  return {
    key: 'proposal' + (p?.id ?? m.id),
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
    card: { mac: 'a proposed file is applied there' },
  }
}

const halt = (e: { stopPropagation: () => void }) => e.stopPropagation()

// Keeps typing and clicks inside, so in a menu row they never select the row or start typeahead.
const Inside = ({ className, children }: { className?: string; children: ReactNode }) => (
  <div
    role="presentation"
    className={className}
    onClick={halt}
    onPointerDown={halt}
    onPointerMove={halt}
    onPointerUp={halt}
    onKeyDown={halt}
  >
    {children}
  </div>
)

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
    <Inside className="t-you rounded-lg border border-[var(--t)]/40 px-2 py-1 text-[12.5px]">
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
            onChange={e => setText(e.target.value)}
            rows={2}
            maxLength={REASON_MAX}
            placeholder={`Why not — closes ${what} with this reason`}
            aria-label="Why not"
            className="w-full min-w-0 rounded-lg border border-line bg-raised px-2.5 py-1.5 text-[13px] text-fg outline-none focus:border-accent"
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
    <ul className="flex flex-col gap-0.5 text-[12px]">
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
          <span className="font-mono text-[11.5px] text-mute">
            {(w.marks ?? [])
              .filter(m => m.offer === offer.id)
              .map(m => shortRepoPath(m.repo))
              .join(' ')}
          </span>{' '}
          {!!w.created && <Age epoch={w.created} className="text-[11px] text-faint" />}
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
      <span className="text-[11.5px] text-mute">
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
    title: offer.title,
    tone: 'you',
    icon: <TypeIcon icon={Sparkles} tone="you" title="Task offer" />,
    verb: 'Start or decline the task',
    meta: [
      state('you', 'task offered'),
      'from ' + offer.from,
      requestCount(offer.requests.length),
      <Age key="at" epoch={m.at} className="text-[11px] text-faint" />,
    ],
    to: href('patrol', 'instructions') + '#offer-' + offer.id,
    below: (
      <div className="flex flex-col gap-1.5 pt-1">
        {offer.why && <div className="break-words text-mute">{offer.why}</div>}
        <OfferAnswer offer={offer} />
        <OfferRequests offer={offer} />
      </div>
    ),
    card: { mac: 'a task offer is started or declined there' },
  }
}

// An instruction waiting for the user as a row; the instruction itself may have left the board.
function instructionEntry(b: Board, m: Move): MoveEntry {
  const id = refId(m.ref)
  const w = b.instructions.find(x => x.id === id)
  return {
    key: 'instruction' + id,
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
    card: { mac: 'an instruction is changed there' },
  }
}

// The options or text field of a question that expects an answer; switch and pick options stay on the item's page.
function answerBelow(m?: Move) {
  const asked = m?.expects === 'answer' ? m.blocks?.question : undefined
  if (!m || !asked || asked.options?.some(o => o.switch || o.pick?.length)) return undefined
  return (
    <div className="pt-1.5">
      <QuestionAnswer key={m.id} ask={m.id} question={asked} send={(option, said) => answerAsk(m.id, option, said)} />
    </div>
  )
}

// The open question of the part a task row's key `TASK:ID` names.
const partQuestionOf = (waiting: Move[], key: string) =>
  waiting.find(m => m.kind === 'question' && m.item_kind === 'part' && key.endsWith(':' + m.item))

// The card of a task row: the planner's question, the waiting design, else the part's question.
function taskCard(b: Board, a: TaskAsk, part: Move | undefined, locked?: string): MoveCard {
  if (a.ask) return { act: plannerAct(a.refText, a.text, a.ask, locked) }
  if (a.key === a.refText + ':design') {
    const act = designAct(b, a.refText, locked)
    return act ? { act } : { mac: 'this design is approved there' }
  }
  return { ...moveCard(part, b.shell), mac: 'a part is answered there' }
}

// An issue's open question as a row, titled by the issue; one that expects an answer holds its options or text field.
function issueQuestionEntry(b: Board, m: Move, stewardName: string): MoveEntry {
  const text = b.steward.issues.find(i => i.id === m.item)?.text ?? m.text
  return {
    below: answerBelow(m),
    card: { ...moveCard(m, b.shell), act: issueAct(b, m) },
    key: 'issue' + m.item,
    title: first(text),
    tip: text.includes('\n') ? '#' + m.item + ' · ' + text : undefined,
    tone: 'you',
    icon: <TypeIcon icon={Wrench} tone="you" title={stewardName} />,
    verb: 'Answer ' + stewardName,
    meta: [state('you', 'asks you'), mono('id', '#' + m.item, true)],
    to: href('issues', 'issue', String(m.item)),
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
      card: { ...moveCard(m, b.shell), act: readAct('delivery-read', m.id) },
      key: 'message' + m.id,
      title: blocks.text?.markdown ?? m.text,
      tone: 'you',
      icon: <TypeIcon icon={Mail} tone="you" title="Message" />,
      verb: 'Read',
      meta: more ? [] : ['message', <Age key="at" epoch={m.at} className="text-[11px] text-faint" />],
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
        card: { mac: 'the Messages tab is there, and each unread one has its own row here' },
        tally: false,
      },
    ],
  ]
}

export function moveGroups(b: Board): [string, MoveEntry[]][] {
  const { mrs, rel, rev, ro, moves: waiting, issues } = yourMove(b)
  const moves = taskMoves(b)
  const taskKey = (k: string) => mono('key', k, true)
  const chatOf = (key: string) => allTasks(b).find(t => t.key === key)?.chat
  const stewardName = leaderName(b, STEWARD)
  const inbox = inboxEntry(waiting)
  return [
    [
      'Tasks',
      [
        ...moves.asks.map(a => ({
          key: a.key,
          title: a.text,
          tone: 'you' as const,
          icon: <Dot tone="you" />,
          verb: a.verb,
          meta: [
            state('you', 'your move'),
            taskKey(a.refText),
            a.ask && !a.planner && 'Planner starts on your answer',
            a.ask && <Age key="at" epoch={a.ask.at} className="text-[11px] text-faint" />,
          ],
          to: href(...a.to) + (a.ask ? '#' + MOVE_ANCHOR : ''),
          card: taskCard(b, a, partQuestionOf(waiting, a.key), chatLock({ chat: chatOf(a.refText) })),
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
            card: { act: seenAct(t), mac: "a task's move is made there" },
          }
        }),
        ...waiting.filter(isOffer).map(m => offerEntry(b, m)),
      ],
    ],
    ['Files', waiting.filter(m => m.kind === 'proposal').map(m => fileEntry(b, m))],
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
        card: { mac: 'an MR is fixed and merged there' },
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
        card: { mac: 'a release is tagged and deployed there' },
      })),
    ],
    [
      'Reviews',
      rev.map(c => ({
        key: 'review' + c.id,
        title: c.title,
        tone: 'you' as const,
        icon: <TypeIcon icon={GitPullRequest} tone="you" title="Review" />,
        verb: 'Pick findings',
        meta: [state('you', 'your pick'), c.extra?.author, c.repo && mono('repo', c.repo.split('/').pop() ?? c.repo)],
        to: href('reviews', String(c.id)),
        card: {
          act: c.extra?.unseen ? readAct('review-seen', c.id) : undefined,
          mac: 'picking findings needs the diff',
        },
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
        card: { mac: 'a deploy is checked there' },
      })),
    ],
    [
      stewardName,
      [
        ...waiting
          .filter(m => m.kind === 'question' && m.item_kind === 'issue')
          .map(m => issueQuestionEntry(b, m, stewardName)),
        ...issues.map(i => ({
          key: 'issue' + i.id,
          title: first(i.text),
          tip: i.text.includes('\n') ? '#' + i.id + ' · ' + i.text : undefined,
          tone: 'you' as const,
          icon: <TypeIcon icon={Wrench} tone="you" title={stewardName} />,
          verb: 'Answer ' + stewardName,
          meta: [state('you', yourState(i)), mono('id', '#' + i.id, true)],
          to: href('issues', 'issue', String(i.id)),
          card: askingCard(i),
        })),
        ...waiting
          .filter(m => m.kind === 'action' && m.item)
          .map(m => ({
            key: 'ask' + m.id,
            title: m.text,
            tone: 'you' as const,
            icon: <TypeIcon icon={HandHelping} tone="you" title="Ask" />,
            verb: issueAskVerb(b, m),
            meta: [
              state('you', 'asks you'),
              mono('id', '#' + m.item, true),
              bindLabel(m.bind),
              <Age key="at" epoch={m.at} className="text-[11px] text-faint" />,
            ],
            to: href('issues', 'issue', String(m.item)),
            below: <AskMoveAction move={m} />,
            card: askCard(b, m),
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
          return {
            key: 'ask' + m.id,
            title: m.text,
            tone: 'you' as const,
            icon: <TypeIcon icon={HandHelping} tone="you" title="Ask" />,
            verb: m.command ? 'Run the command' : 'Do what the agent asks',
            meta: [
              state('you', 'asks you'),
              from ? areaLabel(from) : m.sender,
              <Age key="at" epoch={m.at} className="text-[11px] text-faint" />,
            ],
            to: from ? href('team', m.sender) : href('patrol'),
            below: <AskMoveAction move={m} />,
            card: askCard(b, m),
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
        card: { mac: 'the Garage fixes it there' },
      })),
    ],
  ]
}

export const moveCount = (groups: [string, MoveEntry[]][]) =>
  groups.reduce((n, [, items]) => n + items.filter(e => e.tally !== false).length, 0)

// One group of the menu; a group of folding rows shows MESSAGE_CAP of them, the rest behind Show more N.
function MoveGroup({ label, items }: { label: string; items: MoveEntry[] }) {
  const { paired } = usePair()
  const [all, setAll] = useState(false)
  const folds = !all && items.length > MESSAGE_CAP && items.every(e => e.fold)
  return (
    <>
      <DM.Label className={HEAD}>{label}</DM.Label>
      {(folds ? items.slice(0, MESSAGE_CAP) : items).map(e => (
        <DM.Item key={e.key} className={ROW} onSelect={select(e, paired)}>
          <span className="mt-0.5 flex size-4 flex-none items-center justify-center">{e.icon}</span>
          <div className="min-w-0 flex-1">
            <span className="line-clamp-2">
              <span className="font-medium">
                <ToneText tone={e.tone}>{e.verb}</ToneText>
              </span>{' '}
              {e.title}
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
