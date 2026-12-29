import clsx from 'clsx'
import { ShieldCheck } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'

import { editFinding, postFindings } from '../../lib/api'
import { answerConfirm } from '../../lib/cards'
import { usePanel } from '../../lib/route'
import { usePersistent } from '../../lib/store'
import { Cmd } from '../../ui/cmd'
import { useRecordRow } from '../../ui/desk-keys'
import { Fold } from '../../ui/fold'
import { useHeld } from '../../ui/held'
import { Tag } from '../../ui/marks'
import { Empty, Section } from '../../ui/section'
import { mrIid } from '../inspector/cards'

import type { Finding, Tone } from '../../lib/types'
import type { MenuItem } from '../../ui/menu'

export const SEVERITY_TONE: Record<string, Tone> = {
  blocker: 'fail',
  should: 'claude',
  question: 'accent',
  nit: 'idle',
}
export const SEVERITY_HINT: Record<string, string> = {
  blocker: 'Must be fixed before the work goes on',
  should: 'A real gap that sends the work back',
  question: 'Needs an answer, not a change',
  nit: 'Minor, safe to leave',
}
const SEVERITIES = ['blocker', 'should', 'question', 'nit']

const draftOf = (f: Finding) => f.comment || f.text
// A finding still to decide on: kept, not posted, neither dropped nor refuted.
const isLive = (f: Finding) => !f.posted && f.status === 'open'

// The file line at the reviewed commit, from the MR's project.
function blobUrl(mr: string, sha: string, f: Finding) {
  const project = mr.replace(/\/-\/merge_requests\/.*$/, '')
  if (!sha || project === mr || !f.path) return ''
  return `${project}/-/blob/${sha}/${f.path}#L${f.line}`
}

function Where({ f, url }: { f: Finding; url: string }) {
  const text = f.path ? `#${f.n} ${f.path}:${f.line}` : `#${f.n}`
  const cls = 'min-w-0 font-mono text-12 break-all text-mute'
  return url ? (
    <a href={url} target="_blank" rel="noreferrer" className={clsx(cls, 'hover:text-fg hover:underline')}>
      {text}
    </a>
  ) : (
    <span className={cls}>{text}</span>
  )
}

const statusWord = (f: Finding) => (f.posted ? 'posted' : f.status)

function Marks({ f }: { f: Finding }) {
  return (
    <>
      {!!f.confidence && (
        <span className="text-meta text-mute tabular-nums" title={`Confidence ${f.confidence}%`}>
          {f.confidence}%
        </span>
      )}
      {f.verified && (
        <span className="t-done tone inline-flex items-center" title="Verified" aria-label="Verified">
          <ShieldCheck className="size-3.5" />
        </span>
      )}
    </>
  )
}

type RowProps = {
  f: Finding
  url: string
  pick: boolean
  draft: string
  picked: boolean
  held: boolean
  onDraft: (v: string) => void
  onSave: () => void
  onPick: () => void
  onStatus: (s: string) => void
}

function FindingRow({ f, url, pick, draft, picked, held, onDraft, onSave, onPick, onStatus }: RowProps) {
  const panel = usePanel()
  const live = isLive(f)
  const editing = pick && live
  const dim = f.status === 'dropped' || f.status === 'refuted'
  const comment = useRef<HTMLTextAreaElement>(null)
  const mine = editing && !held
  // After the menu has given the focus back to the row.
  const write = () => void requestAnimationFrame(() => comment.current?.focus())
  const reopens = pick && f.status === 'dropped' && !held
  const acts: MenuItem[] = [
    ...(mine
      ? [
          { label: 'Edit the comment', onSelect: write },
          { label: 'Drop', onSelect: () => onStatus('dropped') },
        ]
      : []),
    ...(reopens ? [{ label: 'Reopen', onSelect: () => onStatus('open') }] : []),
    ...(url ? [{ label: 'Open the line', href: url }] : []),
  ]
  const mark = useRecordRow({ ...(mine && { enter: onPick, label: picked ? 'Unpick' : 'Pick', inPlace: true }), acts })
  return (
    <div
      {...mark}
      id={'finding-' + f.n}
      data-act-row
      className={clsx(
        'flex gap-2 border-t border-line first:border-t-0',
        panel ? 'px-3 py-2' : 'px-4 py-2.5',
        dim && 'opacity-70',
      )}
    >
      {editing ? (
        <label
          data-row-acts
          className="contents phone:flex phone:w-11 phone:flex-none phone:items-start phone:justify-center phone:self-start"
        >
          <input
            type="checkbox"
            checked={picked}
            disabled={held}
            onChange={onPick}
            aria-label={'Pick finding ' + f.n}
            className="mt-0.5 size-4 flex-none cursor-pointer scroll-mb-28 accent-[var(--accent)] disabled:cursor-default"
          />
        </label>
      ) : (
        <span aria-hidden className="w-4 flex-none phone:w-11" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div data-row-acts className="flex min-w-0 flex-wrap items-center gap-x-2">
          {!live && (
            <span className={clsx('text-12 font-medium', dim ? 'text-mute' : 't-done tone')}>{statusWord(f)}</span>
          )}
          <Where f={f} url={url} />
          <Marks f={f} />
          <span className="flex-1" />
          {editing && (
            <Cmd
              cmd=""
              onPress={() => onStatus('dropped')}
              disabled={held}
              label="Drop"
              title="Drop this finding"
              ariaLabel={'Drop finding ' + f.n}
            />
          )}
          {pick && f.status === 'dropped' && (
            <Cmd
              cmd=""
              onPress={() => onStatus('open')}
              disabled={held}
              label="Reopen"
              ariaLabel={'Reopen finding ' + f.n}
            />
          )}
        </div>
        {editing ? (
          <textarea
            ref={comment}
            data-row-acts
            value={draft}
            readOnly={held}
            data-unsent={(draft !== draftOf(f) && !held) || undefined}
            onChange={e => onDraft(e.target.value)}
            onBlur={onSave}
            rows={2}
            aria-label={'Comment for finding ' + f.n}
            className="field-sizing-content min-h-[3.25rem] w-full max-w-[60rem] resize-y rounded-lg border border-line bg-bg px-2.5 py-1.5 text-body outline-none focus:border-accent/60"
          />
        ) : (
          <Fold>
            <p className="max-w-[60rem] text-body break-words">{f.comment || f.text}</p>
          </Fold>
        )}
      </div>
    </div>
  )
}

function Group({ severity, count, lead }: { severity: string; count: number; lead?: ReactNode }) {
  const panel = usePanel()
  return (
    <div
      className={clsx(
        'flex items-center gap-2 border-t border-line bg-raised/40 first:border-t-0',
        panel ? 'px-3 py-1' : 'px-4 py-1.5',
      )}
    >
      {lead ?? <span aria-hidden className="w-4 flex-none phone:w-11" />}
      <Tag tone={SEVERITY_TONE[severity] ?? 'idle'} title={SEVERITY_HINT[severity]}>
        {severity}
      </Tag>
      <span className="text-12 text-faint tabular-nums">{count}</span>
    </div>
  )
}

type Edits = { picked?: number[]; drafts: Record<number, string> }

const NO_EDITS: Edits = { drafts: {} }

// The typed comments not saved yet, by finding n.
type Kept = Record<number, string>

const NO_KEPT: Kept = {}

type PicksProps = {
  ask?: number // the open pick's ask, whose hold its other answers share
  id: string
  findings?: Finding[] // none while they load
  reload: () => void
  onPost?: () => void
}

// What the user picked and edited to post, kept per review and ask while its caller is mounted; the stored picks until
// the first change. `signature` moves with what a Post sends.
export function useFindingPicks({ id, findings: loaded, ask, reload, onPost }: PicksProps) {
  const findings = loaded ?? []
  const [edits, setEdits] = useState<Record<string, Edits>>({})
  const hold = useHeld(ask)
  const scope = `${id}:${ask ?? ''}`
  const { picked, drafts } = edits[scope] ?? NO_EDITS
  const edit = (to: (was: Edits) => Edits) => setEdits(all => ({ ...all, [scope]: to(all[scope] ?? NO_EDITS) }))
  // '' drops the key.
  const [stash, setStash] = usePersistent<Kept | ''>('draft:findings:' + scope, NO_KEPT)
  const kept = stash || NO_KEPT
  const keep = (to: (was: Kept) => Kept) =>
    setStash(was => {
      const next = to(was || NO_KEPT)
      return Object.keys(next).length ? next : ''
    })
  const unkeep = (gone: (n: number, text: string) => boolean) =>
    keep(was => Object.fromEntries(Object.entries(was).filter(([n, text]) => !gone(+n, text))))

  const stored = findings.filter(f => f.picked).map(f => f.n)
  const valueOf = (f: Finding) => hold.kept?.drafts?.[f.n] ?? drafts[f.n] ?? kept[f.n] ?? draftOf(f)
  const live = findings.filter(isLive)
  const chosen = (hold.kept?.chosen ?? picked ?? stored).filter(n => live.some(f => f.n === n))
  const comments = Object.fromEntries(live.filter(f => chosen.includes(f.n)).map(f => [f.n, valueOf(f)]))

  return {
    chosen,
    live: live.length,
    loading: !loaded,
    held: hold.held,
    signature: JSON.stringify(comments),
    valueOf,
    write: (f: Finding, text: string) => {
      edit(was => ({ ...was, drafts: { ...was.drafts, [f.n]: text } }))
      if (text === draftOf(f)) unkeep(n => n === f.n)
      else keep(was => ({ ...was, [f.n]: text }))
    },
    toggle: (ns: number[], on: boolean) =>
      edit(was => {
        const now = was.picked ?? stored
        return { ...was, picked: on ? [...new Set([...now, ...ns])] : now.filter(n => !ns.includes(n)) }
      }),
    change: async (f: Finding, status: string) => {
      if (await editFinding(id, f.n, { status })) reload()
    },
    save: async (f: Finding) => {
      if (hold.held) return
      const v = valueOf(f)
      if (v === draftOf(f) || !(await editFinding(id, f.n, { comment: v }))) return
      unkeep((n, text) => n === f.n && text === v)
      reload()
    },
    post: async () => {
      onPost?.()
      const sent = { chosen, drafts: { ...kept, ...drafts } }
      if (await hold.send(() => postFindings(id, comments, chosen), sent)) unkeep(n => chosen.includes(n))
      reload()
    },
  }
}

export type FindingPicks = ReturnType<typeof useFindingPicks>

// Heads the scrolling body with `el`, leaving the page where it is.
function headBox(el: Element | null) {
  const box = el?.closest('[data-desk-body]')
  if (el && box) box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top
}

// Focuses the next severity's box after the focus, wrapping; with none, the Findings' first control. False without one.
export function focusFindings(): boolean {
  const detail = document.querySelector('[data-desk-detail]')
  const boxes = [...(detail?.querySelectorAll<HTMLElement>('[data-pick-all]:not(:disabled)') ?? [])]
  const at = document.activeElement ?? document.body
  const box = boxes.find(el => at.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING) ?? boxes.at(0)
  const section = detail?.querySelector('#review-findings') ?? null
  headBox(box ? box.closest('[role="group"]') : section)
  const target = box ?? section?.querySelector<HTMLElement>('[data-record-row], a[href], button:not(:disabled)')
  target?.focus({ preventScroll: true })
  return !!target
}

// Why Post is off, if it is.
export const postOff = ({ chosen, live, loading }: FindingPicks) => {
  if (loading) return 'The findings are loading'
  if (chosen.length) return undefined
  return live ? 'Pick a finding to post' : 'No open finding to post'
}

// The line under the findings with Post; on a desk its second press names the comments and the MR, and a changed pick
// or text asks for it anew.
export function FindingsBar({ picks, mr }: { picks: FindingPicks; mr: string }) {
  const panel = usePanel()
  const n = picks.chosen.length
  const iid = mrIid(mr)
  const sure = answerConfirm('review', 'post', { key: 'Post', n, mr: iid && '!' + iid })
  const [armed, setArmed] = useState(false)
  return (
    <div
      className={clsx(
        'sticky bottom-0 z-10 flex flex-none items-center justify-end gap-2 border-t border-line bg-panel/95 backdrop-blur',
        panel ? 'px-3 py-2' : 'px-4 py-2.5',
      )}
    >
      {armed && <span className="min-w-0 text-12h break-words text-fg">{sure}</span>}
      <Cmd
        key={picks.signature}
        cmd=""
        onPress={() => void picks.post()}
        label={<span className="tabular-nums">Post {n}</span>}
        tone="accent"
        solid
        outward={sure}
        onArm={setArmed}
        busy={picks.held}
        inert={!n}
        title={postOff(picks) ?? 'Post the picked findings as comments on the MR'}
      />
    </div>
  )
}

type FindingsProps = PicksProps & {
  findings: Finding[]
  mr: string
  sha: string
  pick: boolean
  picks?: FindingPicks // of the caller, which draws the FindingsBar itself
  cap?: ReactNode // the key that goes to them, on their head
}

export function Findings({ picks, ...p }: FindingsProps) {
  return picks ? <FindingList {...p} picks={picks} /> : <OwnFindings {...p} />
}

function OwnFindings(p: FindingsProps) {
  return <FindingList {...p} picks={useFindingPicks(p)} bar />
}

// The findings by severity; `pick` (level review, waiting for the user) adds the checkboxes, drafts, Drop and Post.
function FindingList({
  findings,
  mr,
  sha,
  pick,
  picks,
  bar,
  cap,
}: FindingsProps & { picks: FindingPicks; bar?: boolean }) {
  const { chosen, valueOf, toggle, held } = picks
  const groups = SEVERITIES.map(s => [s, findings.filter(f => f.severity === s)] as const).filter(([, fs]) => fs.length)
  const other = findings.filter(f => !SEVERITIES.includes(f.severity))
  if (other.length) groups.push(['other', other] as const)

  return (
    <Section id="review-findings" title="Findings" count={findings.length} right={cap} fixed flush>
      {!findings.length && <Empty>No findings.</Empty>}
      {groups.map(([s, fs]) => {
        const open = fs.filter(isLive).map(f => f.n)
        const all = open.length > 0 && open.every(n => chosen.includes(n))
        return (
          <div key={s} role="group" aria-label={s}>
            <Group
              severity={s}
              count={fs.length}
              lead={
                pick &&
                open.length > 0 && (
                  <label className="contents phone:flex phone:w-11 phone:flex-none phone:items-center phone:justify-center">
                    <input
                      type="checkbox"
                      checked={all}
                      disabled={held}
                      onChange={() => toggle(open, !all)}
                      aria-label={'Pick every ' + s}
                      title="Pick all"
                      data-pick-all
                      className="size-4 flex-none cursor-pointer accent-[var(--accent)] disabled:cursor-default"
                    />
                  </label>
                )
              }
            />
            {fs.map(f => (
              <FindingRow
                key={f.n}
                f={f}
                url={blobUrl(mr, sha, f)}
                pick={pick}
                draft={valueOf(f)}
                picked={chosen.includes(f.n)}
                held={held}
                onDraft={v => picks.write(f, v)}
                onSave={() => void picks.save(f)}
                onPick={() => toggle([f.n], !chosen.includes(f.n))}
                onStatus={st => void picks.change(f, st)}
              />
            ))}
          </div>
        )
      })}
      {bar && pick && picks.live > 0 && <FindingsBar picks={picks} mr={mr} />}
    </Section>
  )
}
