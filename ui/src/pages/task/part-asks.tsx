import clsx from 'clsx'
import { ChevronRight, Play, RotateCcw, Rocket, Send } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { answerAsk, postReplies, shipPart } from '../../lib/api'
import { answerConfirm, mrTextsDraft, openAsk, type AskOption, type ItemView } from '../../lib/cards'
import { href } from '../../lib/route'
import { setPersistent, useLoadedBoard, usePersistent } from '../../lib/store'
import { Md } from '../../ui/chat'
import { Cmd } from '../../ui/cmd'
import { CommandErrors } from '../../ui/command-errors'
import { Composer, type Draft } from '../../ui/composer'
import { RecordBox } from '../../ui/desk-keys'
import { useHeld } from '../../ui/held'
import { Age, Tag } from '../../ui/marks'
import { MoveBlock } from '../../ui/move-block'
import { Switch } from '../../ui/switch'
import { ReviewerMenu } from '../../rows/reviewer-menu'
import { FOREMAN, leaderCritter, leaderName } from '../leader/leader'
import { SEVERITY_HINT, SEVERITY_TONE } from '../review/findings'
import { ProposalLine } from './move'
import { askAction, deferred, deferredSay, partLabel, partTo, resumable, waitsForYou } from './part-route'
import { AskPort, draftLine } from './planner-ask'
import { isOpen } from '../../features/security'

import type { Finding } from '../../api/contract'
import type { Reply, Thread } from '../../api/tracker'
import type { Proposal, TaskDetail } from '../../lib/types'

const firstLine = (s: string) =>
  s
    .split('\n')
    .map(l => l.replace(/^[#>*\s-]+/, '').trim())
    .find(Boolean) ?? ''

const NO_REVIEWER = '-none'

export const HELD_BY_DESIGN = new Set(['ship', 'land', 'done', 'post'])

export function heldHint(held: AskOption[]): string {
  if (held.length === 0) return 'The pending design amends this part; approving it reruns the part.'
  const keys = held.map(o => o.key)
  const list = andList(keys)
  const [be, they] = keys.length > 1 ? ['are', 'they return'] : ['is', 'it returns']
  return `${list} ${be} hidden while the pending design amends this part; ${they} if the design is dropped, and approving it reruns the part.`
}

const HELD_BY_PROPOSAL = new Set(['ship', 'land', 'post'])

const andList = (keys: string[]) =>
  keys.length > 1 ? `${keys.slice(0, -1).join(', ')} and ${keys[keys.length - 1]}` : keys[0]

function proposalHint(held: AskOption[]): string {
  const why = 'a proposed file is open on this branch; apply or reject it first.'
  if (held.length === 0) return `This part is held: ${why}`
  return `${andList(held.map(o => o.key))} ${held.length > 1 ? 'are' : 'is'} hidden while ${why}`
}

// The open proposals on the part's worktree.
const partProposals = (part: ItemView, proposals?: Proposal[]) =>
  (proposals ?? []).filter(p => isOpen(p) && p.target === 'repo' && p.repo === part.repo && p.branch === part.branch)

// A part ask's taps: Ship, the Post form, or Resume; no Ship while a pending design amends the part.
// `children` is the ask's question, which a Ship ask with findings sets below its findings.
export function PartTaps({
  part,
  amended,
  children,
  onSent,
}: {
  part: ItemView
  amended?: boolean
  children?: ReactNode
  onSent?: () => void
}) {
  const act = askAction(part)
  if (act === 'ship' && amended) return null
  if (act === 'resume' || deferred(part))
    return (
      <Cmd
        cmd="item-resume"
        args={{ id: part.id }}
        icon={<Play className="size-3.5" />}
        label="Resume"
        tone="you"
        outline
        title="Put the part back into its flow at its next step"
      />
    )
  if (act === 'ship')
    return (
      <ShipForm part={part} onSent={onSent}>
        {children}
      </ShipForm>
    )
  if (act !== 'post') return null
  return <ReplyForm key={openAsk(part)?.id} part={part} onSent={onSent} />
}

const shipPick = (part: ItemView) => openAsk(part)?.options.find(o => o.action === 'ship')?.pick ?? []

type Pick = 'fix' | 'accept'

const PICKS: [Pick, string, string][] = [
  ['fix', 'Fix', 't-fail'],
  ['accept', 'Accept', 't-done'],
]

const NOT_MET = 'not met: '
const NOT_CHECKED = 'not checked: '

const isNotMet = (f: Finding) => !f.path && f.text.startsWith(NOT_MET)
const isNotChecked = (f: Finding) => !f.path && f.text.startsWith(NOT_CHECKED)

function whereOf(f: Finding) {
  if (f.path) return f.path + (f.line ? ':' + String(f.line) : '')
  if (isNotChecked(f)) return 'done-when not checked'
  return isNotMet(f) ? 'done-when not met' : ''
}

function tagOf(f: Finding) {
  if (isNotChecked(f)) return { tone: 'idle' as const, title: 'Nobody checked this done-when line', label: 'unchecked' }
  const severity = f.severity ?? ''
  return {
    tone: SEVERITY_TONE[severity] ?? 'idle',
    title: isNotMet(f) ? 'A done-when line the checks did not confirm' : SEVERITY_HINT[severity],
    label: f.severity ?? 'note',
  }
}

const LINK = 'flex-none text-12 text-accent hover:underline'

function RouteLink({ f, task }: { f: Finding; task: string }) {
  const to = f.routed ?? ''
  if (f.instruction)
    return (
      <a href={href('patrol', 'instructions') + '#instruction-' + String(f.instruction)} className={LINK}>
        instruction #{f.instruction}
      </a>
    )
  if (to.startsWith('#'))
    return (
      <a href={href('task', task, 'part', to.slice(1))} className={LINK}>
        part {to}
      </a>
    )
  return (
    <span className="min-w-0 truncate font-mono text-12 text-mute" title={to}>
      {to}
    </span>
  )
}

function shipTitle(rework: boolean, stray: boolean) {
  if (stray) return 'Files go with a comment · write it or pick a finding to fix'
  if (rework) return 'Send the part back to the coder with the comment and the findings picked fix'
  return 'Squash, push and open the MR with the drafted texts'
}

function FindingRow({
  f,
  n,
  task,
  pick,
  held,
  onPick,
}: {
  f: Finding
  n: number
  task: string
  pick?: Pick
  held: boolean
  onPick: (p: Pick) => void
}) {
  const at = whereOf(f)
  const unchecked = isNotChecked(f)
  let text = f.text
  if (unchecked) text = text.slice(NOT_CHECKED.length)
  else if (isNotMet(f)) text = text.slice(NOT_MET.length)
  const tag = tagOf(f)
  return (
    <li className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 first:border-t-0">
      <div className="flex min-w-0 items-center gap-2 phone:flex-wrap">
        <Tag tone={tag.tone} title={tag.title}>
          {tag.label}
        </Tag>
        <span className="min-w-0 flex-1 truncate font-mono text-12 text-mute phone:basis-full" title={at}>
          {at}
        </span>
        {f.routed ? (
          <>
            <Tag tone="idle" title="No file of this part fixes it">
              routed
            </Tag>
            <RouteLink f={f} task={task} />
          </>
        ) : (
          <span role="group" aria-label={`Finding ${String(n + 1)}`} className="flex flex-none gap-1 phone:basis-full">
            {PICKS.filter(([p]) => !unchecked || p === 'accept').map(([p, label, tone]) => (
              <button
                key={p}
                type="button"
                aria-pressed={pick === p}
                aria-label={`${label} finding ${String(n + 1)}`}
                disabled={held}
                onClick={() => onPick(p)}
                className={clsx(
                  'h-6 cursor-pointer rounded-md px-2 text-12 disabled:cursor-default',
                  pick === p ? [tone, 'chip-t'] : 'text-mute enabled:hover:bg-hover enabled:hover:text-fg',
                )}
              >
                {label}
              </button>
            ))}
          </span>
        )}
      </div>
      <Md className="max-w-[60rem] text-12h break-words">{text}</Md>
      {unchecked && (
        <p className="text-12 text-mute">No clean design check covers this line. Ship takes it unchecked.</p>
      )}
    </li>
  )
}

type MrEdit = { open?: boolean; subject?: string; description?: string }

const NO_EDIT: MrEdit = {}

const TITLE_MAX = 72

// The drafted MR texts a ship sends; undefined before a draft wrote a title.
function draftedTexts(part: ItemView) {
  const drafts = (part.steps ?? []).filter(s => s.step === 'draft' && s.result === 'done')
  const titled = drafts.filter(s => s.output.subject && !s.output.replies?.length).at(-1)
  const subject = titled?.output.subject
  if (!titled || !subject) return
  return { step: titled.id, subject, description: mrTextsDraft(drafts)?.output.description ?? '' }
}

// The edits that differ from the drafted texts; undefined when none does.
function changedTexts(edit: MrEdit, drafted: { subject: string; description: string }) {
  const out: { subject?: string; description?: string } = {}
  for (const k of ['subject', 'description'] as const) {
    const v = edit[k]
    if (v !== undefined && v.trim() !== drafted[k].trim()) out[k] = v
  }
  return Object.keys(out).length > 0 ? out : undefined
}

function textsProblem(mr?: { subject?: string }) {
  const subject = mr?.subject?.trim()
  if (subject === '') return 'The title is empty'
  if (subject && [...subject].length > TITLE_MAX) return `The title is over ${String(TITLE_MAX)} characters`
}

const FIELD = 'w-full rounded-lg border border-line bg-bg px-2.5 py-1.5 text-body outline-none focus:border-accent/60'

function MrTexts({
  texts,
  open,
  held,
  onToggle,
  onChange,
}: {
  texts: { subject: string; description: string }
  open: boolean
  held: boolean
  onToggle: () => void
  onChange: (e: MrEdit) => void
}) {
  return (
    <div className="flex min-w-0 flex-col items-start gap-1.5">
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className="flex h-7 cursor-pointer items-center gap-1.5 text-12 font-medium text-mute hover:text-fg"
      >
        <ChevronRight className={clsx('size-3.5 flex-none transition-transform', open && 'rotate-90')} />
        MR title and description
      </button>
      {open && (
        <div className="flex w-full max-w-[60rem] min-w-0 flex-col gap-1.5">
          <input
            value={texts.subject}
            readOnly={held}
            onChange={e => onChange({ subject: e.target.value })}
            aria-label="MR title"
            className={FIELD}
          />
          <textarea
            value={texts.description}
            readOnly={held}
            onChange={e => onChange({ description: e.target.value })}
            rows={3}
            aria-label="MR description"
            className={clsx(FIELD, 'field-sizing-content resize-y')}
          />
          <span className="text-12 text-faint">patrol appends the Closes/Refs line itself</span>
        </div>
      )}
    </div>
  )
}

// The Ship ask's form: findings picked fix or accept, `children` (the question), the MR texts, one comment box and
// one button: Rework when a finding is fix or the comment is written, else Ship. Drop sits beside it.
function ShipForm({ part, children, onSent }: { part: ItemView; children?: ReactNode; onSent?: () => void }) {
  return (
    <ShipPicks key={openAsk(part)?.id} part={part} onSent={onSent}>
      {children}
    </ShipPicks>
  )
}

function ShipPicks({ part, children, onSent }: { part: ItemView; children?: ReactNode; onSent?: () => void }) {
  const ask = openAsk(part)
  const { held, kept } = useHeld(ask?.id)
  const findings = ask?.findings ?? []
  const askId = ask?.id ?? 0
  const drop = ask?.options.find(o => o.action === 'drop')
  const later = ask?.options.find(o => o.action === 'defer')
  const [ownPicks, setPicks] = useState<Partial<Record<number, Pick>>>({})
  const [ownNames, setNames] = useState<string[]>([])
  const [ownDraft, setDraft] = useState<boolean>()
  const keep = kept?.draft ?? ownDraft ?? !!part.extra?.keep_draft
  const picks = kept?.picks ?? ownPicks
  const names = kept?.reviewers ?? ownNames
  const reviewers = shipPick(part)
  const chosen = names.filter(n => reviewers.includes(n))
  let sent: string[] = []
  if (reviewers.length > 0) sent = chosen.length > 0 ? chosen : [NO_REVIEWER]
  const at = (p: Pick) => findings.map((_, k) => k).filter(k => picks[k] === p)
  const fix = at('fix')
  const accept = at('accept')
  const open = findings.filter(f => !f.routed).length
  const drafted = draftedTexts(part)
  // Keyed by the draft, so the edits outlive a new ask on it.
  const editKey = `part-mr:${String(part.id)}:${String(drafted?.step ?? 0)}`
  const [ownEdit, setEdit] = usePersistent<MrEdit>(editKey, NO_EDIT)
  const edit: MrEdit = kept?.mr ?? ownEdit
  const changed = drafted && changedTexts(edit, drafted)
  const problem = textsProblem(changed)
  return (
    <div className="flex w-full min-w-0 basis-full flex-col gap-2">
      {findings.length > 0 && (
        <ul className="min-w-0 rounded-lg border border-line bg-panel">
          {findings.map((f, k) => (
            <FindingRow
              key={k}
              f={f}
              n={k}
              task={part.task ?? ''}
              pick={picks[k]}
              held={held}
              onPick={p => setPicks(s => ({ ...s, [k]: p }))}
            />
          ))}
        </ul>
      )}
      {children}
      {drafted && (
        <MrTexts
          texts={{ ...drafted, ...edit }}
          open={edit.open ?? !!changed}
          held={held}
          onToggle={() => setEdit(e => ({ ...e, open: !(e.open ?? !!changed) }))}
          onChange={v => setEdit(e => ({ ...e, ...v, open: true }))}
        />
      )}
      {problem && <p className="text-12 text-fail">{problem}</p>}
      <Composer
        bare
        draft={`part:${part.id}:ship`}
        ask={ask?.id}
        label="Comment to the coder"
        placeholder={later ? 'for Rework · #N or a task key for Later' : 'for Rework'}
        actions={d => {
          const rework = fix.length > 0 || !!d.text
          const stray = !rework && d.files.length > 0
          const bad = rework ? undefined : problem
          return (
            <>
              {reviewers.length > 0 && (
                <span inert={rework || held} className={clsx('flex-none', rework && 'invisible', held && 'opacity-60')}>
                  <ReviewerMenu pick={reviewers} chosen={chosen} onPick={setNames} />
                </span>
              )}
              {!part.extra?.ready && (
                <span inert={rework || held} className={clsx('flex-none', rework && 'invisible', held && 'opacity-60')}>
                  <Switch
                    label="Keep draft"
                    on={keep}
                    onChange={setDraft}
                    title="The MR stays a draft until you mark it ready"
                  />
                </span>
              )}
              {open > 0 && (
                <span className="min-w-36 flex-none text-12 text-mute tabular-nums">
                  {rework
                    ? `${String(fix.length)} to fix · ${String(open - fix.length)} accepted`
                    : `${String(open)} of ${String(open)} accepted`}
                </span>
              )}
              <Cmd
                cmd=""
                size="md"
                icon={rework ? <RotateCcw className="size-3.5" /> : <Rocket className="size-3.5" />}
                label={rework ? 'Rework' : 'Ship'}
                outward={rework ? undefined : 'Ship it?'}
                tone="you"
                outline
                inert={stray || !!bad}
                busy={d.busy}
                className="min-w-24 justify-center"
                title={bad ?? shipTitle(rework, stray)}
                onPress={() =>
                  d.submit(
                    async (text, files) => {
                      const mr = rework ? undefined : changed
                      let call = () => shipPart(part.id, sent, text, fix, accept, files)
                      if (mr) call = () => shipPart(part.id, sent, text, fix, accept, files, mr)
                      if (keep && !part.extra?.ready && !rework)
                        call = () => shipPart(part.id, sent, text, fix, accept, files, mr ?? {}, true)
                      const ok = await call()
                      if (ok) {
                        setPersistent(editKey, '')
                        onSent?.()
                      }
                      return ok
                    },
                    { picks, reviewers: names, draft: keep, mr: edit },
                  )
                }
              />
              {later && (
                <Cmd
                  cmd=""
                  size="md"
                  label={later.key}
                  title={later.label}
                  busy={d.busy}
                  onPress={() =>
                    d.submit(
                      async (text, files) => {
                        const ok = await answerAsk(askId, later.key, text, files)
                        if (ok) onSent?.()
                        return ok
                      },
                      { picks, reviewers: names, draft: keep, mr: edit },
                    )
                  }
                />
              )}
              {drop && (
                <Cmd
                  cmd=""
                  size="md"
                  label={drop.key}
                  title={drop.label}
                  tone="fail"
                  confirm={answerConfirm('part', drop.action)}
                  busy={d.busy}
                  onPress={() =>
                    d.submit(
                      async () => {
                        const ok = await answerAsk(askId, drop.key, '')
                        if (ok) onSent?.()
                        return ok
                      },
                      { picks, reviewers: names, draft: keep, mr: edit },
                    )
                  }
                />
              )}
            </>
          )
        }}
      />
      <CommandErrors target={String(part.id)} />
    </div>
  )
}

type Row = { thread: string; body: string; open: boolean; skip: boolean }

const rowOf = (r: Reply): Row => ({ thread: r.thread, body: r.body, open: !!r.open, skip: !!r.skip })

const isThread = (v: unknown): v is Thread =>
  typeof v === 'object' && v !== null && 'id' in v && typeof v.id === 'string'

function threadsOf(part: ItemView): Thread[] {
  const d = part.docs?.threads
  if (typeof d !== 'object' || d === null || !('threads' in d) || !Array.isArray(d.threads)) return []
  return d.threads.filter(isThread)
}

const draftStep = (part: ItemView) => (part.steps ?? []).filter(s => s.step === 'draft' && s.ended).at(-1)

// What the user changed in the Post form: the rows by thread and the note to the foreman.
type RepliesEdit = { rows?: Partial<Record<string, Row>>; answer?: string }

const NO_REPLIES_EDIT: RepliesEdit = {}

type Place = { n: number; path?: string; line?: number; author?: string; quote: string }

function ThreadHead({ place, dim }: { place: Place; dim?: boolean }) {
  const at = place.path && place.line ? `${place.path}:${String(place.line)}` : (place.path ?? '')
  return (
    <span className={clsx('flex min-w-0 flex-1 items-baseline gap-1.5 text-12', dim ? 'text-faint' : 'text-mute')}>
      <span className="flex-none font-medium tabular-nums">#{place.n}</span>
      {at && (
        <span className="min-w-0 truncate font-mono" title={at}>
          {at}
        </span>
      )}
      {place.author && <span className="flex-none text-mute">@{place.author}</span>}
    </span>
  )
}

function Quote({ text, dim }: { text: string; dim?: boolean }) {
  if (!text) return null
  return (
    <p className={clsx('truncate border-l-2 border-line pl-2 text-12', dim ? 'text-faint' : 'text-mute')} title={text}>
      {text}
    </p>
  )
}

// The threads a post step of this thread round already sent a reply to.
function postedThreads(part: ItemView) {
  const steps = part.steps ?? []
  const round = steps.filter(s => s.step === 'team-review' && s.ended && s.result !== 'stopped').at(-1)
  const posts = steps.filter(s => s.step === 'post' && s.id > (round?.id ?? 0))
  const sent = posts.flatMap(s => s.output.replies ?? []).filter(r => !r.skip)
  return new Set(sent.map(r => r.thread))
}

const ROW = 'flex min-w-0 flex-col gap-1.5 border-t border-line px-3 py-2 first:border-t-0'

// A thread with nothing to edit: its reply is posted, or the draft holds none for it.
function StillRow({ place, question, why, says }: { place: Place; question?: boolean; why?: string; says: string[] }) {
  return (
    <div className={ROW}>
      <div className="flex min-w-0 items-center gap-2">
        <ThreadHead place={place} />
      </div>
      {question && <QuestionMark />}
      <Quote text={place.quote} />
      <Why text={why} />
      {says.map(s => (
        <span key={s} className="text-12 text-faint">
          {s}
        </span>
      ))}
    </div>
  )
}

// The question tag on its own line, so the head keeps the path's width.
function QuestionMark({ off }: { off?: boolean }) {
  return (
    <div className="flex items-center gap-2">
      <Tag tone="accent">question</Tag>
      {off && <span className="text-12 text-faint">not posted</span>}
    </div>
  )
}

function Why({ text }: { text?: string }) {
  if (!text) return null
  return (
    <p className="max-w-[60rem] text-12h break-words">
      <span className="text-mute">Waits for you: </span>
      {text}
    </p>
  )
}

// A drafted reply. A question's is a proposal, off until the user types or turns it on.
function ReplyRow({
  row,
  place,
  question,
  why,
  settled,
  held,
  onChange,
}: {
  row: Row
  place: Place
  question?: boolean
  why?: string
  settled: boolean
  held: boolean
  onChange: (r: Row) => void
}) {
  const name = '#' + String(place.n)
  const dim = row.skip && !question
  let label = 'Skip'
  if (row.skip) label = question ? 'Reply' : 'Restore'
  return (
    <div className={ROW}>
      <div className="flex min-w-0 items-center gap-2">
        {dim && <span className="flex-none text-12 font-medium text-mute">skipped</span>}
        <ThreadHead place={place} dim={dim} />
        {!row.skip && (
          <label className="flex flex-none cursor-pointer items-center gap-1.5 text-12">
            <input
              type="checkbox"
              checked={!row.open}
              disabled={held}
              onChange={e => onChange({ ...row, open: !e.target.checked })}
              aria-label={'Resolve ' + name}
              className="size-4 cursor-pointer accent-[var(--accent)] disabled:cursor-default"
            />
            Resolve
          </label>
        )}
        <Cmd
          cmd=""
          onPress={() => onChange({ ...row, skip: !row.skip })}
          local
          disabled={held}
          label={label}
          ariaLabel={`${label} ${name}`}
          title={row.skip ? 'Post this reply' : 'Post no reply to this thread'}
        />
      </div>
      {question && <QuestionMark off={row.skip} />}
      <Quote text={place.quote} dim={dim} />
      <Why text={why} />
      {dim && (
        <span className="text-12 text-faint">
          {settled ? 'already answered or resolved on the MR' : 'skipped by you'}
        </span>
      )}
      {!dim && (
        <textarea
          value={row.body}
          readOnly={held}
          onChange={e => {
            const body = e.target.value
            onChange(question ? { ...row, body, skip: !body.trim() } : { ...row, body })
          }}
          rows={1}
          aria-label={'Reply to ' + name}
          className="field-sizing-content min-h-[2.25rem] w-full resize-y rounded-lg border border-line bg-bg px-2.5 py-1.5 text-body outline-none focus:border-accent/60"
        />
      )}
    </div>
  )
}

// The Post ask's form: one row per thread, drafted replies editable, and the note to the foreman on the question threads.
function ReplyForm({ part, onSent }: { part: ItemView; onSent?: () => void }) {
  const hold = useHeld(openAsk(part)?.id)
  const threads = threadsOf(part)
  const draft = draftStep(part)
  const drafted = draft?.output.replies ?? []
  const editKey = `draft:part:${String(part.id)}:replies:${String(draft?.id ?? 0)}`
  const [edit, setEdit] = usePersistent<RepliesEdit>(editKey, NO_REPLIES_EDIT)
  const rows = hold.kept?.replies?.map(rowOf) ?? drafted.map(r => edit.rows?.[r.thread] ?? rowOf(r))
  const answer = hold.kept?.text ?? edit.answer ?? ''
  const questions = threads.filter(t => t.question)
  const posted = postedThreads(part)
  const sending = rows.filter(r => !posted.has(r.thread))
  const going = sending.filter(r => !r.skip)
  const empty = going.some(r => !r.body.trim())
  const settled = new Set(drafted.filter(r => r.skip && !r.body.trim()).map(r => r.thread))
  const ids = [...new Set([...threads.map(t => t.id), ...drafted.map(r => r.thread)])]
  const post = () =>
    hold.send(
      async () => {
        const ok = await postReplies(part.id, sending, answer.trim())
        if (ok) {
          setPersistent(editKey, '')
          onSent?.()
        }
        return ok
      },
      { replies: sending, text: answer },
    )
  const threadRow = (id: string, k: number) => {
    const t = threads.find(x => x.id === id)
    const why = t?.question ? t.note : undefined
    const quote = firstLine((t?.question ? t.text : t?.note) ?? '')
    const place = { n: k + 1, path: t?.path, line: t?.line, author: t?.author, quote }
    const row = rows.find(r => r.thread === id)
    if (posted.has(id)) return <StillRow key={id} place={place} question={t?.question} says={['reply posted']} />
    if (!row) {
      const says = t?.question
        ? ['no reply · stays open', 'No reply was drafted; the box below goes to the foreman.']
        : ['no reply was drafted']
      return <StillRow key={id} place={place} question={t?.question} why={why} says={says} />
    }
    return (
      <ReplyRow
        key={id}
        row={row}
        place={place}
        question={t?.question && !settled.has(id)}
        why={settled.has(id) ? undefined : why}
        settled={settled.has(id)}
        held={hold.held}
        onChange={n => setEdit(e => ({ ...e, rows: { ...e.rows, [id]: n } }))}
      />
    )
  }
  return (
    <div className="flex w-full min-w-0 basis-full flex-col gap-2">
      <div className="min-w-0 rounded-lg border border-line bg-panel">{ids.map(threadRow)}</div>
      <div className="flex min-w-0 items-start gap-2">
        {questions.length > 0 && (
          <textarea
            value={answer}
            readOnly={hold.held}
            onChange={({ target }) => setEdit(e => ({ ...e, answer: target.value }))}
            rows={1}
            placeholder="To the foreman, not to the MR"
            aria-label={`Answer to ${partLabel(part)}'s questions`}
            className="field-sizing-content min-h-7 min-w-0 flex-1 resize-y rounded-lg border border-line bg-bg px-2.5 py-1 text-12h outline-none focus:border-accent/60"
          />
        )}
        <Cmd
          cmd=""
          onPress={() => void post()}
          icon={<Send className="size-3.5" />}
          label={<span className="tabular-nums">Post {going.length}</span>}
          outward="Post the replies?"
          tone="you"
          outline
          inert={empty}
          busy={hold.held}
          className="ml-auto flex-none"
          title={
            empty
              ? 'A kept reply is empty · write it or skip it'
              : 'Push the fixes, post the replies and resolve the ticked threads'
          }
        />
      </div>
    </div>
  )
}

const question = (text: string) => (
  <Md breaks className="max-w-[60rem] text-body leading-relaxed break-words">
    {text}
  </Md>
)

// A part's ask on every page that shows it: the whole question, Ship, Post or Resume, the other options under the
// comment box, and the hint of a pending design that amends the part or of an open proposal on its branch.
export function PartAsk({
  part,
  amended,
  unapplied,
  onSent,
}: {
  part: ItemView
  amended?: boolean
  unapplied?: boolean
  onSent?: () => void
}) {
  const ask = openAsk(part)
  if (!ask) {
    if (!resumable(part) && !deferred(part)) return null
    return (
      <>
        <p className="max-w-[60rem] text-body leading-relaxed break-words">
          {deferred(part) ? deferredSay(part) : part.waiting.ref}
        </p>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <PartTaps part={part} onSent={onSent} />
        </div>
      </>
    )
  }
  const act = askAction(part)
  const tapped = !amended && !(unapplied && HELD_BY_PROPOSAL.has(act)) && act
  const held = (action = '') =>
    (!!amended && HELD_BY_DESIGN.has(action)) || (!!unapplied && HELD_BY_PROPOSAL.has(action))
  const others =
    tapped === 'ship'
      ? []
      : ask.options.filter(o => !held(o.action) && (amended || (o.action !== 'ship' && o.action !== 'post')))
  const choicesOf = (d: Draft) =>
    others.map(o => {
      const drop = o.action === 'drop'
      return {
        key: o.key,
        label: o.label,
        write: o.action === 'reply' && !d.text,
        tone: drop ? ('fail' as const) : undefined,
        confirm: answerConfirm('part', o.action),
        press: () =>
          d.submit(async (text, files) => {
            const ok = await answerAsk(ask.id, o.key, text, files)
            if (ok) onSent?.()
            return ok
          }),
      }
    })
  // A switch or a pick is chosen in the card alone.
  const ported = !tapped && !others.some(o => o.pick || o.switch)
  return (
    <>
      {tapped === 'ship' ? (
        <PartTaps part={part} onSent={onSent}>
          {question(ask.question)}
        </PartTaps>
      ) : (
        question(ask.question)
      )}
      {amended && (
        <p className="text-12h text-mute">{heldHint(ask.options.filter(o => HELD_BY_DESIGN.has(o.action ?? '')))}</p>
      )}
      {unapplied && (
        <p className="text-12h text-mute">
          {proposalHint(ask.options.filter(o => HELD_BY_PROPOSAL.has(o.action ?? '')))}
        </p>
      )}
      {tapped && tapped !== 'ship' && (
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <PartTaps part={part} onSent={onSent} />
        </div>
      )}
      {others.length > 0 && (
        <Composer
          bare
          draft={`part:${part.id}:rework`}
          ask={ask.id}
          label="What to change"
          placeholder="for Rework"
          actions={d => {
            const choices = choicesOf(d)
            return (
              <>
                {ported && (
                  <AskPort
                    id={String(part.id)}
                    ask={ask.id}
                    question={ask.question}
                    choices={choices.map(c => ({ ...c, label: c.key === c.label ? c.key : `${c.key} · ${c.label}` }))}
                    draft={draftLine(d)}
                    blocked={d.busy ? 'Answer sent' : undefined}
                  />
                )}
                {choices.map(c => (
                  <Cmd
                    key={c.key}
                    cmd=""
                    size="md"
                    label={c.key}
                    title={c.label + (c.write ? ' · type it first' : '')}
                    busy={d.busy}
                    inert={c.write}
                    tone={c.tone}
                    confirm={c.confirm}
                    onPress={c.press}
                  />
                ))}
              </>
            )
          }}
        />
      )}
    </>
  )
}

// The part page's your-move block: the foreman's ask of this part.
export function PartAskBlock({
  part,
  detail,
  onSent,
}: {
  part: ItemView
  detail: TaskDetail | null
  onSent?: () => void
}) {
  const b = useLoadedBoard()
  const proposals = partProposals(part, detail?.proposals)
  const lines = proposals.map(p => <ProposalLine key={p.id} taskKey={detail?.key ?? ''} p={p} />)
  const unapplied = proposals.length > 0
  if (deferred(part))
    return (
      <div className="flex min-w-0 flex-col gap-2">
        <PartAsk part={part} unapplied={unapplied} onSent={onSent} />
        {lines}
      </div>
    )
  const waits = waitsForYou(part)
  if (!waits && !unapplied) return null
  const ask = openAsk(part)
  let head = 'your move'
  if (waits) head = ask ? 'asks you' : 'waits for you'
  return (
    <MoveBlock
      id="part-move"
      critter={leaderCritter(b, FOREMAN)}
      nick={leaderName(b, FOREMAN)}
      head={head}
      at={ask?.at ?? part.updated}
    >
      {waits && (
        <PartAsk
          part={part}
          amended={!!ask && !!detail?.design?.amend?.includes(part.id)}
          unapplied={unapplied}
          onSent={onSent}
        />
      )}
      {lines}
    </MoveBlock>
  )
}

// The parts' open asks: the foreman's block in a task's questions, each part named and linking its page.
export function PartAsks({
  taskKey,
  parts,
  bare,
  amend,
  proposals,
  id = 'task-part-asks',
  onSent,
}: {
  taskKey: string
  parts: ItemView[]
  bare?: boolean
  amend?: number[]
  proposals?: Proposal[]
  id?: string
  onSent?: () => void
}) {
  const b = useLoadedBoard()
  const asking = parts.filter(waitsForYou)
  if (!asking.length) return null
  const c = leaderCritter(b, FOREMAN)
  return (
    <MoveBlock id={id} bare={bare} critter={c} nick={leaderName(b, FOREMAN)} head="asks you">
      <ul className="flex flex-col gap-3">
        {asking.map(p => (
          <RecordBox as="li" key={p.id} row={{ ask: String(p.id) }} className="flex min-w-0 flex-col gap-1.5">
            <a data-list-row href={partTo(taskKey, p)} className="group flex min-w-0 items-baseline gap-2 text-body">
              <span className="max-w-[9rem] flex-none truncate font-mono text-12 text-accent" title={partLabel(p)}>
                {partLabel(p)}
              </span>
              <span className="min-w-0 flex-1 truncate text-mute group-hover:underline" title={p.title}>
                {p.title}
              </span>
              <Age epoch={openAsk(p)?.at ?? p.updated} className="flex-none text-time text-faint" />
              <ChevronRight className="size-3.5 flex-none self-center text-faint" />
            </a>
            <PartAsk
              part={p}
              amended={amend?.includes(p.id)}
              unapplied={partProposals(p, proposals).length > 0}
              onSent={onSent}
            />
          </RecordBox>
        ))}
      </ul>
    </MoveBlock>
  )
}
