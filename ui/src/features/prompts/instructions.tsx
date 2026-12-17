import clsx from 'clsx'
import { Check, ChevronRight, Pencil, Plus, Trash2, X } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'

import {
  addInstruction,
  approveInstruction,
  area,
  Author,
  authorName,
  bytes,
  CHATS_ANCHOR,
  Cmd,
  deleteInstruction,
  dropLocks,
  editInstruction,
  Empty,
  field,
  FormShell,
  goHash,
  HeadChips,
  headBtn,
  headPressed,
  href,
  instructionWaiting,
  Md,
  Menu,
  MENU_BTN,
  MenuLabel,
  MultiSelect,
  noteInstruction,
  OfferAnswer,
  OfferRequests,
  offersOf,
  OpenBtn,
  PageHead,
  pageLabel,
  pageRoute,
  rejectInstruction,
  requestCount,
  StartTask,
  Tag,
  ToneText,
  useAnchor,
  useAnchorFlash,
  useAvailable,
  useBoard,
  useHeld,
  usePanel,
  usePersistent,
} from '../../sdk'
import { featureOf, groupByFeature, readBy, reposOf, targetOf, titleOf } from './target'
import { TargetCard } from './target-card'

import type { InstructionMark, InstructionRow, InstructionTarget, InstructionUse, Offer, Tone } from '../../sdk'

const MAX_INSTRUCTION = 500
const MAX_DETAIL = 8192
const mrLabel = (url: string) => url.replace(/.*\/-\/merge_requests\//, '!')

// The ids an over-limit agent does not see: over instructions whose target it reads.
function overErrors(list: InstructionRow[], use: InstructionUse[], targets: InstructionTarget[]) {
  return use
    .filter(u => u.over)
    .map(u => {
      const ids = list.filter(w => w.over && readBy(targets, w, u.agent)).map(w => '#' + w.id)
      const lost = ids.length ? `: ${ids.join(', ')} ${ids.length > 1 ? 'do' : 'does'} not reach it` : ''
      return `${u.nick || u.agent} is at its ${u.limit / 1024} KB${lost}`
    })
}

// The only place the limit shows: the agents past it and the instructions they do not see.
function LimitError({
  list,
  use,
  targets,
}: {
  list: InstructionRow[]
  use: InstructionUse[]
  targets: InstructionTarget[]
}) {
  const errors = overErrors(list, use, targets)
  if (!errors.length) return null
  return (
    <div role="alert" className="t-fail rounded-lg border border-[var(--t)]/40 px-3 py-2 text-[12px]">
      <span className="font-medium text-[var(--t)]">Over the limit</span>
      <span className="text-mute"> · {errors.join(' · ')}</span>
    </div>
  )
}

const BLOCKED = /^blocked:?\s*/i

function Note({ id, mark }: { id: number; mark: InstructionMark }) {
  const [edit, setEdit] = useState(false)
  const [v, setV] = useState(mark.note ?? '')
  const input = useRef<HTMLInputElement>(null)
  const can = useAvailable()
  const shown = (mark.note ?? '').replace(BLOCKED, '')
  useEffect(() => {
    if (edit) input.current?.focus({ preventScroll: true })
  }, [edit])
  if (!edit)
    return (
      <button
        type="button"
        title="Edit the note"
        onClick={() => {
          setV(mark.note ?? '')
          setEdit(true)
        }}
        className="min-w-0 cursor-pointer text-left break-words text-faint hover:text-fg"
      >
        {shown ? '— ' + shown : '+ note'}
      </button>
    )
  const save = async () => {
    if (await noteInstruction(id, mark.repo, v)) setEdit(false)
  }
  return (
    <input
      ref={input}
      value={v}
      onChange={e => setV(e.target.value)}
      maxLength={MAX_INSTRUCTION}
      aria-label={'Note for ' + mark.repo}
      title={can.reason}
      onKeyDown={e => {
        if (e.key === 'Enter' && can.ok) void save()
        else if (e.key === 'Escape') setEdit(false)
      }}
      onBlur={() => setEdit(false)}
      className={clsx(field, 'h-6 min-w-40 flex-1 text-[11.5px]')}
    />
  )
}

function MarkState({ m }: { m: InstructionMark }) {
  if (m.done)
    return (
      <ToneText tone="done">
        <Check className="-mt-0.5 inline size-3" /> done
        {m.mr && (
          <>
            {' '}
            · <span className="font-mono">{mrLabel(m.mr)}</span>
            {/^https?:\/\//.test(m.mr) && <OpenBtn href={m.mr} title="Open the MR" className="size-5! align-middle" />}
          </>
        )}
      </ToneText>
    )
  if (m.task)
    return (
      <ToneText tone="work">
        taken by{' '}
        <a href={href('task', m.task)} className="font-mono hover:underline">
          {m.task}
        </a>
      </ToneText>
    )
  if (m.offer) return <ToneText tone="you">offered as a task</ToneText>
  if (m.chat)
    return (
      <ToneText tone="claude">
        in chat <span className="font-mono">{m.chat}</span>
      </ToneText>
    )
  return <span className="text-mute">{m.note && BLOCKED.test(m.note) ? 'blocked' : 'open'}</span>
}

function marksSummary(marks: InstructionMark[]) {
  const done = marks.filter(m => m.done).length
  const taken = marks.filter(m => !m.done && m.task).length
  const open = marks.filter(m => !m.done && !m.task)
  const offered = open.filter(m => m.offer).length
  const chat = open.filter(m => !m.offer && m.chat).length
  const free = open.length - offered - chat
  return [
    done && done + ' done',
    taken && taken + ' taken',
    offered && offered + ' offered',
    chat && chat + ' in chat',
    free && free + ' open',
  ]
    .filter(Boolean)
    .join(' · ')
}

// Where a request stands, in place of its `on` or `off`; undefined for one that waits for the user or is no request.
function requestState(w: InstructionRow): { word: ReactNode; tone?: Tone; title: string } | undefined {
  const marks = w.marks ?? []
  if (w.state === 'off' && w.rejected) return { word: 'declined', title: 'You closed it with a reason' }
  if (w.state !== 'on') return undefined
  if (w.start) return { word: 'open', tone: 'you', title: 'No task has it yet' }
  if (marks.some(m => m.offer)) return { word: 'offered as a task', tone: 'you', title: 'Your move holds the offer' }
  if (marks.some(m => m.chat)) return { word: 'in chat', tone: 'claude', title: 'A chat is filing its task' }
  const task = marks.find(m => m.task && !m.done)?.task
  if (!task) return undefined
  return {
    word: (
      <>
        taken by{' '}
        <a href={href('task', task)} className="font-mono text-accent hover:underline">
          {task}
        </a>
      </>
    ),
    title: 'A task works on it',
  }
}

// What holds a request: the offer it is part of, the chat that files its task.
function Holder({ w }: { w: InstructionRow }) {
  const b = useBoard()
  const marks = w.marks ?? []
  const id = marks.find(m => m.offer)?.offer
  const offer = b && id ? offersOf(b).find(o => o.id === id) : undefined
  const chat = marks.find(m => m.chat)?.chat
  return (
    <>
      {offer && (
        <div className="mt-1 text-[12px] break-words text-mute">
          in{' '}
          <a href={href(...pageRoute('instructions')) + '#offer-' + offer.id} className="text-accent hover:underline">
            {offer.title}
          </a>{' '}
          · waits in Your move
        </div>
      )}
      {chat && (
        <div className="mt-1 text-[12px] break-words text-mute">
          chat{' '}
          <a href={href('tasks') + '#' + CHATS_ANCHOR} className="font-mono text-accent hover:underline">
            {chat}
          </a>{' '}
          holds it · freed if the chat closes without a task
        </div>
      )}
    </>
  )
}

function Marks({ id, marks }: { id: number; marks: InstructionMark[] }) {
  const [open, setOpen] = useState(marks.length <= 3)
  const summary = marksSummary(marks)
  return (
    <div className="mt-1">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="inline-flex cursor-pointer items-center gap-1 text-[11.5px] text-mute select-none hover:text-fg"
      >
        <ChevronRight className={clsx('size-3 transition-transform', open && 'rotate-90')} />
        Repos: {summary}
      </button>
      {open && (
        <ul className="mt-1 flex flex-col gap-0.5 text-[11.5px]">
          {marks.map(m => (
            <li key={m.repo} className="flex min-w-0 flex-wrap items-center gap-x-1.5">
              <span title={m.repo} className="font-mono break-all text-mute">
                {m.repo.replace(/^[^/]+\/[^/]+\//, '')}
              </span>
              <MarkState m={m} />
              <Note id={id} mark={m} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

const STATE_TIP: Record<string, string> = {
  proposed: 'Proposed by an agent: agents read it, but follow it only once you approve',
  on: 'On: agents follow it',
  'off-asked': 'An agent asked to turn it off: agents still follow it until you agree',
  off: 'Off',
}

const ASK: Record<string, string> = { proposed: 'asks to turn it on', 'off-asked': 'asks to turn it off' }

const verdictKey = (id: number) => `instruction:${id}:`

// What waits for the user on a proposed or an off-asked instruction: ✓ agrees, ✗ sends the agent a reason.
function Verdict({ w, onChange }: { w: InstructionRow; onChange: () => void }) {
  const target = targetOf(useBoard()?.instruction_targets ?? [], w.target)
  const proposed = w.state === 'proposed'
  const missing = proposed && target?.repos === 'required' && !reposOf(w).length
  const { held, kept, send } = useHeld(
    [verdictKey(w.id), w.state, w.repo ?? '', w.asker ?? '', w.reason ?? ''].join(' '),
  )
  const [open, setOpen] = useState(false)
  const [typed, setReason] = useState('')
  const rejecting = open || kept?.text !== undefined
  const reason = kept?.text ?? typed
  const repo = w.state === 'off-asked' ? w.repo : undefined
  const approveTitle = repo ? `Drop ${repo} from it` : 'Approve'
  return (
    <div className="t-you mt-1.5 rounded-lg border border-[var(--t)]/40 px-2 py-1 text-[12.5px]">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="min-w-0 flex-1 break-words">
          <span className="font-medium text-[var(--t)]">
            <Author who={w.asker || w.source} /> {repo ? `says ${repo} is done: drop ${repo}` : ASK[w.state]}
          </span>
          {w.reason && <span className="text-mute"> · {w.reason}</span>}
        </span>
        <Cmd
          cmd=""
          onPress={() => void send(() => approveInstruction(w.id))}
          icon={<Check className="size-3.5" />}
          title={missing ? 'Pick a repo: this target needs one' : approveTitle}
          inert={missing}
          busy={held}
        />
        {proposed && (
          <Cmd
            cmd=""
            onPress={onChange}
            local
            icon={<Pencil className="size-3.5" />}
            label="Change"
            title="Change the target or repos before you approve"
            busy={held}
          />
        )}
        <Cmd
          cmd=""
          onPress={() => setOpen(!open)}
          local
          icon={<X className="size-3.5" />}
          title="Reject with a reason"
          busy={held}
        />
      </div>
      {proposed && w.start && (
        <div className="mt-1.5">
          <StartTask w={w} note="skips Approve and the next deep pass" />
        </div>
      )}
      {proposed && target && (
        <div className="mt-1.5">
          <TargetCard target={target} />
        </div>
      )}
      {rejecting && (
        <div className="mt-1.5 flex items-center gap-2">
          <input
            value={reason}
            readOnly={held}
            onChange={e => setReason(e.target.value)}
            maxLength={MAX_INSTRUCTION}
            placeholder="Why not: the agent reads this"
            aria-label="Reason"
            className={clsx(field, 'h-6 min-w-40 flex-1 text-[11.5px]')}
          />
          <Cmd
            cmd=""
            onPress={() => void send(() => rejectInstruction(w.id, reason.trim()), { text: reason })}
            label="Send"
            title="Send the reason"
            disabled={!reason.trim()}
            busy={held}
          />
        </div>
      )}
    </div>
  )
}

function rejectedLead(state: string, request: boolean) {
  if (state === 'on') return 'Ask to turn it off rejected'
  return request ? 'Declined' : 'Rejected'
}

// A task offered from requests: its why, the answer and the requests it takes.
function OfferLine({ offer }: { offer: Offer }) {
  const panel = usePanel()
  return (
    <div
      id={'offer-' + offer.id}
      className={clsx(
        'relative flex min-w-0 items-start border-t border-line before:pointer-events-none before:absolute before:inset-0 before:bg-accent/10 before:opacity-0 before:transition-opacity first:border-t-0 data-[flash]:before:opacity-100 motion-reduce:before:transition-none',
        panel ? 'gap-x-2 px-3 py-2' : 'gap-x-3 px-4 py-2.5',
      )}
    >
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="max-w-[60rem] text-[13px] leading-snug break-words">{offer.title}</div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Tag tone="you">task offered</Tag>
          <Tag>from {offer.from}</Tag>
          <Tag>{requestCount(offer.requests.length)}</Tag>
        </div>
        {offer.why && <div className="max-w-[60rem] text-[12px] break-words text-mute">{offer.why}</div>}
        <OfferAnswer offer={offer} />
        <OfferRequests offer={offer} />
      </div>
      {/* The ⋯ slot of an instruction's row. */}
      <span aria-hidden className="size-7 flex-none" />
    </div>
  )
}

function InstructionLine({ w }: { w: InstructionRow }) {
  const panel = usePanel()
  const targets = useBoard()?.instruction_targets ?? []
  const target = targetOf(targets, w.target)
  const [edit, setEdit] = useState(false)
  const [full, setFull] = useState(false)
  const [clamped, setClamped] = useState(false)
  const textRef = useRef<HTMLDivElement>(null)
  const waits = !!instructionWaiting(w)
  const stands = target?.request ? requestState(w) : undefined
  // A later ask of the same words starts free.
  useEffect(() => {
    if (!waits) dropLocks(verdictKey(w.id))
  }, [waits, w.id])
  useLayoutEffect(() => {
    const el = textRef.current
    if (!el || full) return
    const measure = () => setClamped(el.scrollHeight > el.clientHeight)
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [full, edit, w.text])
  if (edit)
    return (
      <div className="border-t border-line px-3 py-2.5 first:border-t-0">
        <InstructionForm instruction={w} onClose={() => setEdit(false)} />
      </div>
    )
  return (
    <div
      id={'instruction-' + w.id}
      className={clsx(
        'relative flex min-w-0 items-start border-t border-line before:pointer-events-none before:absolute before:inset-0 before:bg-accent/10 before:opacity-0 before:transition-opacity first:border-t-0 data-[flash]:before:opacity-100 motion-reduce:before:transition-none',
        panel ? 'gap-x-2 px-3 py-2' : 'gap-x-3 px-4 py-2.5',
      )}
    >
      <div className={clsx('min-w-0 flex-1', w.state === 'off' && 'opacity-60')}>
        <div
          ref={textRef}
          className={clsx(
            'max-w-[60rem] text-[13px] leading-snug break-words whitespace-pre-wrap',
            !full && 'line-clamp-2',
          )}
        >
          <span className="font-mono text-[12px] text-accent">#{w.id}</span> {w.text}
        </div>
        {clamped && (
          <button
            type="button"
            onClick={() => setFull(!full)}
            className="cursor-pointer text-[11.5px] text-mute hover:text-fg"
          >
            {full ? 'less' : 'more'}
          </button>
        )}
        <div className="relative mt-1 flex flex-wrap items-center gap-1.5">
          <Tag tone={stands?.tone} title={stands?.title ?? STATE_TIP[w.state]}>
            {stands?.word ?? w.state}
          </Tag>
          <Tag title={target?.does ?? 'Nobody reads it: no feature declares its target'}>
            {titleOf(targets, w.target)}
          </Tag>
          {reposOf(w).map(r => (
            <Tag key={r} mono title={'Repo ' + r} className="max-w-full min-w-0">
              <span className="truncate">{r}</span>
            </Tag>
          ))}
          {w.ask_off && <Tag title="An agent may ask you to turn it off once its work is done">may ask off</Tag>}
          {w.source !== 'user' && (
            <Tag title="Who made the instruction">
              from <Author who={w.source} />
            </Tag>
          )}
        </div>
        {w.rejected && (
          <div className="mt-1 text-[12px] text-mute">
            {rejectedLead(w.state, !!stands)}: {w.rejected}
          </div>
        )}
        {w.start && w.state !== 'proposed' && (
          <div className="mt-1.5">
            <StartTask w={w} />
          </div>
        )}
        {target?.request && <Holder w={w} />}
        {instructionWaiting(w) && <Verdict w={w} onChange={() => setEdit(true)} />}
        {target?.request && !(w.state === 'off' && w.rejected) && w.marks && w.marks.length > 0 && (
          <Marks id={w.id} marks={w.marks} />
        )}
        {w.detail && (
          <details
            className="group mt-1.5"
            onToggle={e => {
              if (e.currentTarget.open) setFull(true)
            }}
          >
            <summary className="inline-flex cursor-pointer list-none items-center gap-1 text-[11.5px] text-mute select-none hover:text-fg">
              <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
              How to do it
            </summary>
            <Md className="mt-1 text-[12.5px]">{w.detail}</Md>
          </details>
        )}
      </div>
      <Menu
        items={[
          { label: 'Edit', icon: <Pencil className="size-3.5" />, onSelect: () => setEdit(true) },
          {
            label: 'Delete',
            icon: <Trash2 className="size-3.5" />,
            tone: 'fail',
            confirm: 'Click again to delete',
            onSelect: () => void deleteInstruction(w.id),
          },
        ]}
      />
    </div>
  )
}

function instructionState(list: InstructionRow[]): ReactNode[] {
  const off = list.filter(w => w.state === 'off').length
  const kinds = new Map<string, number>()
  for (const w of list) {
    const word = instructionWaiting(w)
    if (word) kinds.set(word, (kinds.get(word) ?? 0) + 1)
  }
  if (kinds.size)
    return [...kinds]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([word, n]) => (
        <ToneText key={word} tone="you">
          {n} {word}
        </ToneText>
      ))
  if (off) return [`${off} off`]
  return []
}

let addedAfter = 0

const ALL = '*'
// setPersistent drops an empty value, so a row without a target filters by this one.
const targetKey = (w: InstructionRow) => w.target || 'none'
const STATES: [string, string, (w: InstructionRow) => boolean][] = [
  ['waiting', 'Waits for you', w => !!instructionWaiting(w)],
  ['on', 'on', w => w.state === 'on'],
  ['off', 'off', w => w.state === 'off'],
]

const SectionLabel = ({ children }: { children: ReactNode }) => (
  <div className="border-t border-line px-4 pt-2 pb-1 text-[11px] font-semibold tracking-wide text-mute uppercase first:border-t-0">
    {children}
  </div>
)

export function Instructions() {
  const b = useBoard()
  const anchor = useAnchor()
  const panel = usePanel()
  const list = b?.instructions ?? []
  const newest = list.reduce((m, w) => Math.max(m, w.id), 0)
  const fresh = anchor === 'instruction-new'
  useEffect(() => {
    if (!fresh || newest <= addedAfter) return
    addedAfter = 0
    location.replace(href(...pageRoute('instructions')) + '#instruction-' + newest)
  }, [fresh, newest])
  const [state, setState] = usePersistent<string>('patrol:instructions:state', ALL)
  const [target, setTarget] = usePersistent<string>('patrol:instructions:target-id', ALL)
  const [repo, setRepo] = usePersistent<string>('patrol:instructions:repo', ALL)
  const [author, setAuthor] = usePersistent<string>('patrol:instructions:author', ALL)
  const [adding, setAdding] = useState(false)
  useAnchorFlash(undefined, !!b && !fresh)
  // A row waiting for the user always shows: the filters never hide what Your move offers.
  const pass = (w: InstructionRow, skip?: string) =>
    !!instructionWaiting(w) ||
    ((skip === 'state' || state === ALL || STATES.find(s => s[0] === state)?.[2](w)) &&
      (skip === 'target' || target === ALL || targetKey(w) === target) &&
      (skip === 'repo' || repo === ALL || reposOf(w).includes(repo)) &&
      (skip === 'author' || author === ALL || w.source === author))
  const hidden = anchor?.startsWith('instruction-') ? list.find(w => 'instruction-' + w.id === anchor) : undefined
  const clash = !!hidden && !pass(hidden)
  const cleared = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (!clash || cleared.current === anchor) return
    cleared.current = anchor
    setState(ALL)
    setTarget(ALL)
    setRepo(ALL)
    setAuthor(ALL)
  }, [clash, anchor, setState, setTarget, setRepo, setAuthor])
  if (!b) return null
  const use = b.instruction_use ?? []
  const targets = b.instruction_targets ?? []
  const repos = [...new Set(list.flatMap(reposOf))].sort()
  const named = [...new Map(list.map(w => [targetKey(w), titleOf(targets, w.target)]))].sort(
    ([a, x], [b, y]) => featureOf(a).localeCompare(featureOf(b)) || x.localeCompare(y),
  )
  const authors = [...new Set(list.map(w => w.source))].sort()
  const shown = list.filter(w => pass(w))
  const waiting = shown.filter(w => instructionWaiting(w))
  const rest = shown.filter(w => !instructionWaiting(w))
  const offers = [ALL, 'waiting'].includes(state)
    ? offersOf(b).filter(o => !o.requests.length || o.requests.some(w => pass(w, 'state')))
    : []
  const count = (skip: string, f: (w: InstructionRow) => boolean) => list.filter(w => pass(w, skip) && f(w)).length
  const lead = [
    ...(offers.length
      ? [
          <ToneText key="offers" tone="you">
            {offers.length} to start
          </ToneText>,
        ]
      : []),
    ...instructionState(shown),
  ]
  const waits = waiting.length > 0 || offers.length > 0
  // A fourth option field is its group: a heading shows where it changes.
  const menu = (
    name: string,
    value: string,
    set: (v: string) => void,
    options: ([string, string, number] | [string, string, number, string])[],
  ) => (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'w-36')}
      trigger={<MenuLabel name={name} value={options.find(o => o[0] === value)?.[1] ?? 'All'} />}
      items={options.flatMap(([v, label, n, group], i) => [
        ...(group && group !== options[i - 1]?.[3] ? [{ label: group, info: true }] : []),
        { label: `${label} ${n}`, checked: value === v, radio: true, onSelect: () => set(v) },
      ])}
    />
  )
  return (
    <div id="patrol-instructions" className="flex min-w-0 flex-col">
      <PageHead
        title={pageLabel('instructions')}
        meta={<HeadChips items={[...lead, `${shown.length} instructions`]} />}
        acts={[
          {
            label: 'New instruction',
            icon: <Plus className="size-4" />,
            onSelect: () => setAdding(!adding),
            button: (
              <button
                type="button"
                onClick={() => setAdding(!adding)}
                aria-pressed={adding}
                className={clsx(headBtn, headPressed)}
              >
                <Plus className="size-3.5" />
                New instruction
              </button>
            ),
          },
        ]}
      />
      <div className="flex min-w-0 flex-col gap-3">
        <LimitError list={list} use={use} targets={targets} />
        {adding && <InstructionForm onClose={() => setAdding(false)} />}
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {menu('State', state, setState, [
            [ALL, 'All', count('state', () => true)],
            ...STATES.map(([k, label, f]): [string, string, number] => [k, label, count('state', f)]),
          ])}
          {menu('Target', target, setTarget, [
            [ALL, 'All', count('target', () => true)],
            ...named.map(([k, title]): [string, string, number, string] => [
              k,
              title,
              count('target', w => targetKey(w) === k),
              featureOf(k),
            ]),
          ])}
          {menu('Repo', repo, setRepo, [
            [ALL, 'All', count('repo', () => true)],
            ...repos.map((r): [string, string, number] => [
              r,
              r.split('/').pop() ?? r,
              count('repo', w => reposOf(w).includes(r)),
            ]),
          ])}
          {menu('From', author, setAuthor, [
            [ALL, 'All', count('author', () => true)],
            ...authors.map((a): [string, string, number] => [
              a,
              authorName(a, b.areas),
              count('author', w => w.source === a),
            ]),
          ])}
        </div>
        <div className={clsx('flex flex-col', !panel && 'card overflow-hidden')}>
          {waits && <SectionLabel>Waits for you</SectionLabel>}
          {offers.map(o => (
            <OfferLine key={'offer' + o.id} offer={o} />
          ))}
          {waiting.map(w => (
            <InstructionLine key={w.id} w={w} />
          ))}
          {waits && rest.length > 0 && <SectionLabel>The rest</SectionLabel>}
          {rest.map(w => (
            <InstructionLine key={w.id} w={w} />
          ))}
          {shown.length === 0 && offers.length === 0 && (
            <Empty>
              {list.length
                ? 'No instruction matches.'
                : 'No instructions. An instruction tells sessions how you want it done.'}
            </Empty>
          )}
        </div>
      </div>
    </div>
  )
}

function instructionReason(n: number, nd: number, target: InstructionTarget | undefined, repos: string[]) {
  if (n === 0) return 'No text'
  if (n > MAX_INSTRUCTION) return `Text is over ${MAX_INSTRUCTION} characters`
  if (nd > MAX_DETAIL) return `Detail is over ${MAX_DETAIL} bytes`
  if (!target) return 'Pick a target'
  if (target.repos === 'required' && !repos.length) return 'Pick a repo: this target needs one'
  return undefined
}

function TargetSelect({
  targets,
  value,
  onChange,
}: {
  targets: InstructionTarget[]
  value?: InstructionTarget
  onChange: (id: string) => void
}) {
  return (
    <div className="block">
      <label>
        <div className="mb-1 text-[11px] tracking-wide text-mute uppercase">Target</div>
        <select
          value={value?.id ?? ''}
          onChange={e => onChange(e.target.value)}
          className={clsx(field, 'h-8 w-full max-w-sm cursor-pointer')}
        >
          <option value="" disabled>
            Pick a target
          </option>
          {groupByFeature(targets).map(([feature, list]) => (
            <optgroup key={feature} label={feature}>
              {list.map(t => (
                <option key={t.id} value={t.id}>
                  {t.title}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
      </label>
      {value && (
        <div className="pt-1">
          <TargetCard target={value} />
        </div>
      )}
    </div>
  )
}

// `patrol` is this repo, which no target takes.
const isCheckout = (repo: string) => repo !== 'patrol'

// Adds an instruction, or edits `instruction`.
export function InstructionForm({ instruction, onClose }: { instruction?: InstructionRow; onClose: () => void }) {
  const stored = instruction ? reposOf(instruction).filter(isCheckout) : []
  const [targetId, setTargetId] = useState(instruction?.target ?? '')
  const [picked, setPicked] = useState(stored)
  const [text, setText] = useState(instruction?.text ?? '')
  const [detail, setDetail] = useState(instruction?.detail ?? '')
  const [askOff, setAskOff] = useState(instruction?.ask_off ?? false)
  const [busy, setBusy] = useState(false)
  const b = useBoard()
  const known = b?.instructions
  const targets = b?.instruction_targets ?? []
  const target = targetOf(targets, targetId)
  const takesRepos = !!target && target.repos !== 'none'
  const repos = takesRepos ? picked : []
  const repoItems = [...new Set([...(b?.repos ?? []).filter(isCheckout), ...stored])]
  const flip = (x: string) => setPicked(picked.includes(x) ? picked.filter(y => y !== x) : [...picked, x])
  const n = [...text.trim().replace(/\s+/g, ' ')].length
  const nd = bytes(detail.trim())
  const reason = instructionReason(n, nd, target, repos)
  const lost = (instruction?.marks ?? []).filter(m => (m.done || m.note) && !repos.includes(m.repo))
  const save = async () => {
    setBusy(true)
    const done = instruction
      ? await editInstruction(instruction.id, text, detail, targetId, repos, askOff)
      : await addInstruction(text, detail, targetId, repos, askOff)
    setBusy(false)
    if (!done) return
    if (!instruction) {
      addedAfter = (known ?? []).reduce((m, w) => Math.max(m, w.id), 0)
      goHash(href(...pageRoute('instructions')) + '#instruction-new', false)
    }
    onClose()
  }
  return (
    <FormShell title={instruction ? 'Edit instruction #' + instruction.id : 'New instruction'} onClose={onClose}>
      <div className="flex max-w-[60rem] flex-col gap-2">
        <textarea
          value={text}
          onChange={e => setText(e.target.value)}
          rows={3}
          placeholder="What sessions should do"
          className={area}
        />
        <textarea
          value={detail}
          onChange={e => setDetail(e.target.value)}
          rows={4}
          placeholder="Detail, markdown (optional): the recipe sessions read with patrol instruction show"
          aria-label="Detail"
          className={area}
        />
        <TargetSelect targets={targets} value={target} onChange={setTargetId} />
        {takesRepos && (
          <div>
            <div className="mb-1 text-[11px] tracking-wide text-mute uppercase">
              Repos{' '}
              <span className="normal-case">
                · {target.repos === 'optional' ? 'optional, none: every repo' : 'required'}
              </span>
            </div>
            <MultiSelect
              items={repoItems}
              picked={repos}
              onPick={flip}
              placeholder={target.repos === 'optional' ? 'Every repo' : 'Pick a repo'}
            />
          </div>
        )}
        <label className="flex cursor-pointer items-center gap-2 text-[12.5px] text-mute select-none">
          <input type="checkbox" checked={askOff} onChange={e => setAskOff(e.target.checked)} />
          Agents may ask to turn it off
        </label>
        {lost.length > 0 && (
          <div className="t-fail tone text-[12px]">
            Saving drops the marks of {lost.map(m => m.repo).join(', ')}: their{' '}
            {lost.some(m => m.done) ? 'done state and ' : ''}notes are lost.
          </div>
        )}
        <div className="flex items-center gap-3">
          <Cmd
            cmd=""
            onPress={() => void save()}
            solid
            size="md"
            tone="accent"
            icon={<Check className="size-3.5" />}
            label="Save"
            busy={busy}
            inert={!!reason}
            title={reason}
          />
          <span className={clsx('text-[11.5px] tabular-nums', n > MAX_INSTRUCTION ? 't-fail tone' : 'text-faint')}>
            {n} / {MAX_INSTRUCTION} characters
          </span>
          {nd > 0 && (
            <span className={clsx('text-[11.5px] tabular-nums', nd > MAX_DETAIL ? 't-fail tone' : 'text-faint')}>
              detail {nd} / {MAX_DETAIL}
            </span>
          )}
        </div>
      </div>
    </FormShell>
  )
}
