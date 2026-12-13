import clsx from 'clsx'
import { Check, ChevronRight, Pencil, Plus, Trash2, X } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'

import {
  addInstruction,
  AgentSelect,
  approveInstruction,
  area,
  Author,
  authorName,
  bytes,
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
  OpenBtn,
  PageHead,
  pageLabel,
  pageRoute,
  rejectInstruction,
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
import { AGENT, EVERYONE, forOf, parseTarget, REPO } from './target'

import type { InstructionMark, InstructionRow, InstructionUse } from '../../sdk'

const MAX_INSTRUCTION = 500
const MAX_DETAIL = 8192
const mrLabel = (url: string) => url.replace(/.*\/-\/merge_requests\//, '!')

export const buildTarget = (repos: string[], agents: string[]) =>
  [...repos.map(r => REPO + r), ...agents.map(a => AGENT + a)].join(' ')

const nickOf = (use: InstructionUse[], agent: string) => use.find(u => u.agent === agent)?.nick || agent

// The ids an over-limit agent does not see: over instructions that name it or no agent.
function overErrors(list: InstructionRow[], use: InstructionUse[]) {
  return use
    .filter(u => u.over)
    .map(u => {
      const ids = list.filter(w => w.over && forOf(w).some(a => a === u.agent || a === EVERYONE)).map(w => '#' + w.id)
      const lost = ids.length ? `: ${ids.join(', ')} ${ids.length > 1 ? 'do' : 'does'} not reach it` : ''
      return `${u.nick || u.agent} is at its ${u.limit / 1024} KB${lost}`
    })
}

// The only place the limit shows: the agents past it and the instructions they do not see.
function LimitError({ list, use }: { list: InstructionRow[]; use: InstructionUse[] }) {
  const errors = overErrors(list, use)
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
  return <span className="text-mute">{m.note && BLOCKED.test(m.note) ? 'blocked' : 'open'}</span>
}

function marksSummary(marks: InstructionMark[]) {
  const done = marks.filter(m => m.done).length
  const taken = marks.filter(m => !m.done && m.task).length
  const free = marks.length - done - taken
  return [done && done + ' done', taken && taken + ' taken', free && free + ' open'].filter(Boolean).join(' · ')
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
function Verdict({ w }: { w: InstructionRow }) {
  const { held, kept, send } = useHeld(
    [verdictKey(w.id), w.state, w.repo ?? '', w.asker ?? '', w.reason ?? ''].join(' '),
  )
  const [open, setOpen] = useState(false)
  const [typed, setReason] = useState('')
  const rejecting = open || kept?.text !== undefined
  const reason = kept?.text ?? typed
  const repo = w.state === 'off-asked' ? w.repo : undefined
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
          title={repo ? `Drop ${repo} from it` : 'Approve'}
          busy={held}
        />
        <Cmd
          cmd=""
          onPress={() => setOpen(!open)}
          local
          icon={<X className="size-3.5" />}
          title="Reject with a reason"
          busy={held}
        />
      </div>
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

function InstructionLine({ w }: { w: InstructionRow }) {
  const panel = usePanel()
  const use = useBoard()?.instruction_use ?? []
  const { repos, agents } = parseTarget(w.target)
  const [edit, setEdit] = useState(false)
  const [full, setFull] = useState(false)
  const [clamped, setClamped] = useState(false)
  const textRef = useRef<HTMLDivElement>(null)
  const waits = !!instructionWaiting(w)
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
          <Tag title={STATE_TIP[w.state]}>{w.state}</Tag>
          {repos.length === 0 && agents.length === 0 && <Tag title="Every repo, every agent">{EVERYONE}</Tag>}
          {repos.map(r => (
            <Tag key={'repo:' + r} mono title={'Repo ' + r} className="max-w-full min-w-0">
              <span className="truncate">{r}</span>
            </Tag>
          ))}
          {agents.map(a => (
            <Tag key={'agent:' + a} title={'Agent ' + a}>
              {nickOf(use, a)}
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
            {w.state === 'on' ? 'Ask to turn it off rejected' : 'Rejected'}: {w.rejected}
          </div>
        )}
        {instructionWaiting(w) && <Verdict w={w} />}
        {w.marks && w.marks.length > 0 && <Marks id={w.id} marks={w.marks} />}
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
  const [target, setTarget] = usePersistent<string>('patrol:instructions:target', ALL)
  const [repo, setRepo] = usePersistent<string>('patrol:instructions:repo', ALL)
  const [author, setAuthor] = usePersistent<string>('patrol:instructions:author', ALL)
  const [adding, setAdding] = useState(false)
  useAnchorFlash(undefined, !!b && !fresh)
  if (!b) return null
  const use = b.instruction_use ?? []
  const repos = [...new Set(list.flatMap(w => parseTarget(w.target).repos))].sort()
  const agents = [...new Set(list.flatMap(forOf))].sort()
  const authors = [...new Set(list.map(w => w.source))].sort()
  const pass = (w: InstructionRow, skip?: string) =>
    (skip === 'state' || state === ALL || STATES.find(s => s[0] === state)?.[2](w)) &&
    (skip === 'target' || target === ALL || forOf(w).includes(target)) &&
    (skip === 'repo' || repo === ALL || parseTarget(w.target).repos.includes(repo)) &&
    (skip === 'author' || author === ALL || w.source === author)
  const shown = list.filter(w => pass(w))
  const waiting = shown.filter(w => instructionWaiting(w))
  const rest = shown.filter(w => !instructionWaiting(w))
  const count = (skip: string, f: (w: InstructionRow) => boolean) => list.filter(w => pass(w, skip) && f(w)).length
  const lead = instructionState(shown)
  const menu = (name: string, value: string, set: (v: string) => void, options: [string, string, number][]) => (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'w-36')}
      trigger={<MenuLabel name={name} value={options.find(o => o[0] === value)?.[1] ?? 'All'} />}
      items={options.map(([v, label, n]) => ({
        label: `${label} ${n}`,
        checked: value === v,
        radio: true,
        onSelect: () => set(v),
      }))}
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
        <LimitError list={list} use={use} />
        {adding && <InstructionForm onClose={() => setAdding(false)} />}
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {menu('State', state, setState, [
            [ALL, 'All', count('state', () => true)],
            ...STATES.map(([k, label, f]): [string, string, number] => [k, label, count('state', f)]),
          ])}
          {menu('For', target, setTarget, [
            [ALL, 'All', count('target', () => true)],
            ...agents.map((k): [string, string, number] => [
              k,
              k === EVERYONE ? k : nickOf(use, k),
              count('target', w => forOf(w).includes(k)),
            ]),
          ])}
          {menu('Repo', repo, setRepo, [
            [ALL, 'All', count('repo', () => true)],
            ...repos.map((r): [string, string, number] => [
              r,
              r.split('/').pop() ?? r,
              count('repo', w => parseTarget(w.target).repos.includes(r)),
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
          {waiting.length > 0 && <SectionLabel>Waits for you</SectionLabel>}
          {waiting.map(w => (
            <InstructionLine key={w.id} w={w} />
          ))}
          {waiting.length > 0 && rest.length > 0 && <SectionLabel>The rest</SectionLabel>}
          {rest.map(w => (
            <InstructionLine key={w.id} w={w} />
          ))}
          {shown.length === 0 && (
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

function instructionReason(n: number, nd: number) {
  if (n === 0) return 'No text'
  if (n > MAX_INSTRUCTION) return `Text is over ${MAX_INSTRUCTION} characters`
  if (nd > MAX_DETAIL) return `Detail is over ${MAX_DETAIL} bytes`
  return undefined
}

// Adds an instruction, or edits `instruction`.
export function InstructionForm({ instruction, onClose }: { instruction?: InstructionRow; onClose: () => void }) {
  const stored = parseTarget(instruction?.target ?? '')
  const [repos, setRepos] = useState(stored.repos)
  const [agents, setAgents] = useState(stored.agents)
  const [touched, setTouched] = useState(false)
  const [text, setText] = useState(instruction?.text ?? '')
  const [detail, setDetail] = useState(instruction?.detail ?? '')
  const [askOff, setAskOff] = useState(instruction?.ask_off ?? false)
  const [busy, setBusy] = useState(false)
  const b = useBoard()
  const known = b?.instructions
  const use = b?.instruction_use ?? []
  const repoItems = [...new Set(['patrol', ...(b?.repos ?? []), ...stored.repos])]
  const agentItems = [...new Set([...use.map(u => u.agent), ...stored.agents])]
  const flip = (list: string[], set: (v: string[]) => void) => (x: string) => {
    setTouched(true)
    set(list.includes(x) ? list.filter(y => y !== x) : [...list, x])
  }
  const n = [...text.trim().replace(/\s+/g, ' ')].length
  const nd = bytes(detail.trim())
  const reason = instructionReason(n, nd)
  const lost = (instruction?.marks ?? []).filter(m => (m.done || m.note) && !repos.includes(m.repo))
  const save = async () => {
    setBusy(true)
    const target = instruction && !touched ? instruction.target : buildTarget(repos, agents)
    const done = instruction
      ? await editInstruction(instruction.id, text, detail, target, askOff)
      : await addInstruction(text, detail, target, askOff)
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
        <div>
          <div className="mb-1 text-[11px] tracking-wide text-mute uppercase">
            Repos <span className="normal-case">· none: every repo</span>
          </div>
          <MultiSelect
            items={repoItems}
            picked={repos}
            onPick={flip(repos, setRepos)}
            placeholder="Every repo"
            first="patrol"
          />
        </div>
        <div>
          <div className="mb-1 text-[11px] tracking-wide text-mute uppercase">
            Agents <span className="normal-case">· none: everyone patrol launches</span>
          </div>
          <AgentSelect
            items={agentItems}
            picked={agents}
            onPick={flip(agents, setAgents)}
            placeholder="Everyone patrol launches"
          />
        </div>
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
