import clsx from 'clsx'
import { ChevronRight, Play, RotateCcw, Rocket, Send } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { answerAsk, postReplies, shipPart } from '../../lib/api'
import { mrTextsDraft, openAsk, type AskOption, type ItemView } from '../../lib/cards'
import { setPersistent, useLoadedBoard, usePersistent } from '../../lib/store'
import { Md } from '../../ui/chat'
import { Cmd } from '../../ui/cmd'
import { CommandErrors } from '../../ui/command-errors'
import { Composer } from '../../ui/composer'
import { useHeld } from '../../ui/held'
import { Age, Tag } from '../../ui/marks'
import { MoveBlock } from '../../ui/move-block'
import { ReviewerMenu } from '../../rows/reviewer-menu'
import { FOREMAN, leaderCritter, leaderName } from '../leader/leader'
import { SEVERITY_HINT, SEVERITY_TONE } from '../review/findings'
import { askAction, partLabel, partTo, resumable, waitsForYou } from './part-route'

import type { Finding } from '../../api/contract'
import type { Reply, Thread } from '../../api/tracker'
import type { TaskDetail } from '../../lib/types'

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
  const list = keys.length > 1 ? `${keys.slice(0, -1).join(', ')} and ${keys[keys.length - 1]}` : keys[0]
  const [be, they] = keys.length > 1 ? ['are', 'they return'] : ['is', 'it returns']
  return `${list} ${be} hidden while the pending design amends this part; ${they} if the design is dropped, and approving it reruns the part.`
}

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
  if (act === 'resume')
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

function whereOf(f: Finding) {
  if (f.path) return f.path + (f.line ? ':' + String(f.line) : '')
  return f.text.startsWith(NOT_MET) ? 'done-when not met' : ''
}

const isNotMet = (f: Finding) => !f.path && f.text.startsWith(NOT_MET)

function shipTitle(rework: boolean, stray: boolean) {
  if (stray) return 'Files go with a comment · write it or pick a finding to fix'
  if (rework) return 'Send the part back to the coder with the comment and the findings picked fix'
  return 'Squash, push and open the MR with the drafted texts'
}

function FindingRow({
  f,
  n,
  pick,
  held,
  onPick,
}: {
  f: Finding
  n: number
  pick?: Pick
  held: boolean
  onPick: (p: Pick) => void
}) {
  const at = whereOf(f)
  const text = f.path ? f.text : f.text.replace(NOT_MET, '')
  return (
    <li className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 first:border-t-0">
      <div className="flex min-w-0 items-center gap-2">
        <Tag
          tone={SEVERITY_TONE[f.severity ?? ''] ?? 'idle'}
          title={isNotMet(f) ? 'A done-when line the checks did not confirm' : SEVERITY_HINT[f.severity ?? '']}
        >
          {f.severity ?? 'note'}
        </Tag>
        <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-mute" title={at}>
          {at}
        </span>
        <span role="group" aria-label={`Finding ${String(n + 1)}`} className="flex flex-none gap-1">
          {PICKS.map(([p, label, tone]) => (
            <button
              key={p}
              type="button"
              aria-pressed={pick === p}
              aria-label={`${label} finding ${String(n + 1)}`}
              disabled={held}
              onClick={() => onPick(p)}
              className={clsx(
                'h-6 cursor-pointer rounded-md px-2 text-[12px] disabled:cursor-default',
                pick === p ? [tone, 'chip-t'] : 'text-mute enabled:hover:bg-hover enabled:hover:text-fg',
              )}
            >
              {label}
            </button>
          ))}
        </span>
      </div>
      <Md className="max-w-[60rem] text-[12.5px] break-words">{text}</Md>
    </li>
  )
}

type MrEdit = { open?: boolean; subject?: string; description?: string }

const NO_EDIT: MrEdit = {}

const TITLE_MAX = 72

// The drafted MR texts a ship sends; undefined before a draft wrote a title.
function draftedTexts(part: ItemView) {
  const drafts = (part.steps ?? []).filter(s => s.step === 'draft' && s.result === 'done')
  const subject = drafts.filter(s => s.output.subject && !s.output.replies?.length).at(-1)?.output.subject
  if (!subject) return
  return { subject, description: mrTextsDraft(drafts)?.output.description ?? '' }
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

function textsProblem(mr?: { subject?: string; description?: string }) {
  const subject = mr?.subject?.trim()
  if (subject === '') return 'The title is empty'
  if (subject && [...subject].length > TITLE_MAX) return `The title is over ${String(TITLE_MAX)} characters`
  if (mr?.description?.trim() === '') return 'The description is empty'
}

const FIELD = 'w-full rounded-lg border border-line bg-bg px-2.5 py-1.5 text-[13px] outline-none focus:border-accent/60'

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
        className="flex h-7 cursor-pointer items-center gap-1.5 text-[12px] font-medium text-mute hover:text-fg"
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
          <span className="text-[12px] text-faint">patrol appends the Closes/Refs line itself</span>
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
  const [ownPicks, setPicks] = useState<Partial<Record<number, Pick>>>({})
  const [ownNames, setNames] = useState<string[]>([])
  const picks = kept?.picks ?? ownPicks
  const names = kept?.reviewers ?? ownNames
  const reviewers = shipPick(part)
  const chosen = names.filter(n => reviewers.includes(n))
  let sent: string[] = []
  if (reviewers.length > 0) sent = chosen.length > 0 ? chosen : [NO_REVIEWER]
  const at = (p: Pick) => findings.map((_, k) => k).filter(k => picks[k] === p)
  const fix = at('fix')
  const accept = at('accept')
  const editKey = `part-mr:${String(part.id)}:${String(askId)}`
  const [ownEdit, setEdit] = usePersistent<MrEdit>(editKey, NO_EDIT)
  const edit: MrEdit = kept?.mr ?? ownEdit
  const drafted = draftedTexts(part)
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
      {problem && <p className="text-[12px] text-fail">{problem}</p>}
      <Composer
        bare
        draft={`part:${part.id}:ship`}
        ask={ask?.id}
        label="Comment to the coder"
        placeholder="for Rework"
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
              {findings.length > 0 && (
                <span className="min-w-36 flex-none text-[12px] text-mute tabular-nums">
                  {rework
                    ? `${String(fix.length)} to fix · ${String(findings.length - fix.length)} accepted`
                    : `${String(findings.length)} of ${String(findings.length)} accepted`}
                </span>
              )}
              <Cmd
                cmd=""
                size="md"
                icon={rework ? <RotateCcw className="size-3.5" /> : <Rocket className="size-3.5" />}
                label={rework ? 'Rework' : 'Ship'}
                tone="you"
                outline
                inert={stray || !!bad}
                busy={d.busy}
                className="min-w-24 justify-center"
                title={bad ?? shipTitle(rework, stray)}
                onPress={() =>
                  d.submit(
                    async (text, files) => {
                      const ok = await (changed && !rework
                        ? shipPart(part.id, sent, text, fix, accept, files, changed)
                        : shipPart(part.id, sent, text, fix, accept, files))
                      if (ok) {
                        setPersistent(editKey, '')
                        onSent?.()
                      }
                      return ok
                    },
                    { picks, reviewers: names, mr: edit },
                  )
                }
              />
              {drop && (
                <Cmd
                  cmd=""
                  size="md"
                  label={drop.key}
                  title={drop.label}
                  tone="fail"
                  confirm="Drop the part?"
                  busy={d.busy}
                  onPress={() =>
                    d.submit(
                      async () => {
                        const ok = await answerAsk(askId, drop.key, '')
                        if (ok) onSent?.()
                        return ok
                      },
                      { picks, reviewers: names, mr: edit },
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

const draftReplies = (part: ItemView): Reply[] =>
  (part.steps ?? []).filter(s => s.step === 'draft' && s.ended).at(-1)?.output.replies ?? []

type Place = { n: number; path?: string; line?: number; author?: string; quote: string }

function ThreadHead({ place, dim }: { place: Place; dim?: boolean }) {
  const at = place.path && place.line ? `${place.path}:${String(place.line)}` : (place.path ?? '')
  return (
    <span className={clsx('flex min-w-0 flex-1 items-baseline gap-1.5 text-[12px]', dim ? 'text-faint' : 'text-mute')}>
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
    <p
      className={clsx('truncate border-l-2 border-line pl-2 text-[12px]', dim ? 'text-faint' : 'text-mute')}
      title={text}
    >
      {text}
    </p>
  )
}

function ReplyRow({
  row,
  place,
  held,
  onChange,
}: {
  row: Row
  place: Place
  held: boolean
  onChange: (r: Row) => void
}) {
  const name = '#' + String(place.n)
  return (
    <div className="flex min-w-0 flex-col gap-1.5 border-t border-line px-3 py-2 first:border-t-0">
      <div className="flex min-w-0 items-center gap-2">
        {row.skip && <span className="flex-none text-[12px] font-medium text-mute">skipped</span>}
        <ThreadHead place={place} dim={row.skip} />
        {!row.skip && (
          <label className="flex flex-none cursor-pointer items-center gap-1.5 text-[12px]">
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
          label={row.skip ? 'Restore' : 'Skip'}
          ariaLabel={(row.skip ? 'Restore ' : 'Skip ') + name}
          title={row.skip ? 'Post this reply' : 'Post no reply to this thread'}
        />
      </div>
      <Quote text={place.quote} dim={row.skip} />
      {!row.skip && (
        <textarea
          value={row.body}
          readOnly={held}
          onChange={e => onChange({ ...row, body: e.target.value })}
          rows={1}
          aria-label={'Reply to ' + name}
          className="field-sizing-content min-h-[2.25rem] w-full resize-y rounded-lg border border-line bg-bg px-2.5 py-1.5 text-[13px] outline-none focus:border-accent/60"
        />
      )}
    </div>
  )
}

// The Post ask's form: one editable row per drafted reply with Resolve and Skip, and the answer to the question threads.
function ReplyForm({ part, onSent }: { part: ItemView; onSent?: () => void }) {
  const hold = useHeld(openAsk(part)?.id)
  const threads = threadsOf(part)
  const [ownRows, setRows] = useState<Row[]>(() => draftReplies(part).map(rowOf))
  const [ownAnswer, setAnswer] = useState('')
  const rows = hold.kept?.replies?.map(rowOf) ?? ownRows
  const answer = hold.kept?.text ?? ownAnswer
  const questions = threads.filter(t => t.question)
  const going = rows.filter(r => !r.skip)
  const empty = going.some(r => !r.body.trim())
  const placeOf = (id: string, k: number): Place => {
    const t = threads.find(x => x.id === id)
    return { n: k + 1, path: t?.path, line: t?.line, author: t?.author, quote: firstLine(t?.note ?? '') }
  }
  const post = () =>
    hold.send(
      async () => {
        const ok = await postReplies(part.id, rows, answer.trim())
        if (ok) onSent?.()
        return ok
      },
      { replies: rows, text: answer },
    )
  return (
    <div className="flex w-full min-w-0 basis-full flex-col gap-2">
      <div className="min-w-0 rounded-lg border border-line bg-panel">
        {rows.map((r, k) => (
          <ReplyRow
            key={r.thread}
            row={r}
            place={placeOf(r.thread, k)}
            held={hold.held}
            onChange={n => setRows(rs => rs.map((x, j) => (j === k ? n : x)))}
          />
        ))}
        {questions
          .map((t, k) => [t.id, placeOf(t.id, rows.length + k)] as const)
          .map(([id, p]) => (
            <div key={id} className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 first:border-t-0">
              <div className="flex min-w-0 items-center gap-2">
                <ThreadHead place={p} />
                <Tag tone="accent">question</Tag>
              </div>
              <Quote text={p.quote} />
              <span className="text-[12px] text-faint">no reply · stays open</span>
            </div>
          ))}
      </div>
      <div className="flex min-w-0 items-start gap-2">
        {questions.length > 0 && (
          <textarea
            value={answer}
            readOnly={hold.held}
            onChange={e => setAnswer(e.target.value)}
            rows={1}
            placeholder="Answer to the question (optional)"
            aria-label={`Answer to ${partLabel(part)}'s questions`}
            className="field-sizing-content min-h-7 min-w-0 flex-1 resize-y rounded-lg border border-line bg-bg px-2.5 py-1 text-[12.5px] outline-none focus:border-accent/60"
          />
        )}
        <Cmd
          cmd=""
          onPress={() => void post()}
          icon={<Send className="size-3.5" />}
          label={<span className="tabular-nums">Post {going.length}</span>}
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
  <Md breaks className="max-w-[60rem] text-[13px] leading-relaxed break-words">
    {text}
  </Md>
)

// A part's ask on every page that shows it: the whole question, Ship, Post or Resume, the other options under the
// comment box, and the hint of a pending design that amends the part.
export function PartAsk({ part, amended, onSent }: { part: ItemView; amended?: boolean; onSent?: () => void }) {
  const ask = openAsk(part)
  if (!ask) {
    if (!resumable(part)) return null
    return (
      <>
        <p className="max-w-[60rem] text-[13px] leading-relaxed break-words">{part.waiting.ref}</p>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <PartTaps part={part} onSent={onSent} />
        </div>
      </>
    )
  }
  const tapped = !amended && askAction(part)
  const others =
    tapped === 'ship'
      ? []
      : ask.options.filter(o =>
          amended ? !HELD_BY_DESIGN.has(o.action ?? '') : o.action !== 'ship' && o.action !== 'post',
        )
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
        <p className="text-[12.5px] text-mute">
          {heldHint(ask.options.filter(o => HELD_BY_DESIGN.has(o.action ?? '')))}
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
          actions={d =>
            others.map(o => {
              const needsText = o.action === 'reply' && !d.text
              const drop = o.action === 'drop'
              return (
                <Cmd
                  key={o.key}
                  cmd=""
                  size="md"
                  label={o.key}
                  title={o.label + (needsText ? ' · type it first' : '')}
                  busy={d.busy}
                  inert={needsText}
                  tone={drop ? 'fail' : undefined}
                  confirm={drop ? 'Drop the part?' : undefined}
                  onPress={() =>
                    d.submit(async (text, files) => {
                      const ok = await answerAsk(ask.id, o.key, text, files)
                      if (ok) onSent?.()
                      return ok
                    })
                  }
                />
              )
            })
          }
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
  if (!waitsForYou(part)) return null
  const ask = openAsk(part)
  return (
    <MoveBlock
      id="part-move"
      critter={leaderCritter(b, FOREMAN)}
      nick={leaderName(b, FOREMAN)}
      head={ask ? 'asks you' : 'waits for you'}
      at={ask?.at ?? part.updated}
    >
      <PartAsk part={part} amended={!!ask && !!detail?.design?.amend?.includes(part.id)} onSent={onSent} />
    </MoveBlock>
  )
}

// The parts' open asks: the foreman's block in a task's questions, each part named and linking its page.
export function PartAsks({
  taskKey,
  parts,
  bare,
  amend,
  id = 'task-part-asks',
  onSent,
}: {
  taskKey: string
  parts: ItemView[]
  bare?: boolean
  amend?: number[]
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
          <li key={p.id} className="flex min-w-0 flex-col gap-1.5">
            <a href={partTo(taskKey, p)} className="group flex min-w-0 items-baseline gap-2 text-[13px]">
              <span className="max-w-[9rem] flex-none truncate font-mono text-[12px] text-accent" title={partLabel(p)}>
                {partLabel(p)}
              </span>
              <span className="min-w-0 flex-1 truncate text-mute group-hover:underline" title={p.title}>
                {p.title}
              </span>
              <Age epoch={openAsk(p)?.at ?? p.updated} className="flex-none text-[11px] text-faint" />
              <ChevronRight className="size-3.5 flex-none self-center text-faint" />
            </a>
            <PartAsk part={p} amended={amend?.includes(p.id)} onSent={onSent} />
          </li>
        ))}
      </ul>
    </MoveBlock>
  )
}
