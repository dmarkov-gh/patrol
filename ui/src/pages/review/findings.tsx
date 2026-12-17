import clsx from 'clsx'
import { ShieldCheck } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { editFinding, postFindings } from '../../lib/api'
import { usePanel } from '../../lib/route'
import { Cmd } from '../../ui/cmd'
import { Fold } from '../../ui/fold'
import { useHeld } from '../../ui/held'
import { Tag } from '../../ui/marks'
import { Empty, Section } from '../../ui/section'

import type { Finding, Tone } from '../../lib/types'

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
export const SEVERITIES = ['blocker', 'should', 'question', 'nit']

const draftOf = (f: Finding) => f.comment || f.text
// A finding still to decide on: kept, not posted, neither dropped nor refuted.
export const isLive = (f: Finding) => !f.posted && f.status === 'open'

// The file line at the reviewed commit, from the MR's project.
function blobUrl(mr: string, sha: string, f: Finding) {
  const project = mr.replace(/\/-\/merge_requests\/.*$/, '')
  if (!sha || project === mr || !f.path) return ''
  return `${project}/-/blob/${sha}/${f.path}#L${f.line}`
}

function Where({ f, url }: { f: Finding; url: string }) {
  const text = f.path ? `#${f.n} ${f.path}:${f.line}` : `#${f.n}`
  const cls = 'min-w-0 font-mono text-[12px] break-all text-mute'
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
        <span className="text-[11.5px] text-mute tabular-nums" title={`Confidence ${f.confidence}%`}>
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
  return (
    <div
      id={'finding-' + f.n}
      className={clsx(
        'flex gap-2 border-t border-line first:border-t-0',
        panel ? 'px-3 py-2' : 'px-4 py-2.5',
        dim && 'opacity-70',
      )}
    >
      {editing ? (
        <input
          type="checkbox"
          checked={picked}
          disabled={held}
          onChange={onPick}
          aria-label={'Pick finding ' + f.n}
          className="mt-0.5 size-4 flex-none cursor-pointer accent-[var(--accent)] disabled:cursor-default"
        />
      ) : (
        <span aria-hidden className="w-4 flex-none" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2">
          {!live && (
            <span className={clsx('text-[12px] font-medium', dim ? 'text-mute' : 't-done tone')}>{statusWord(f)}</span>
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
            value={draft}
            readOnly={held}
            onChange={e => onDraft(e.target.value)}
            onBlur={onSave}
            rows={2}
            aria-label={'Comment for finding ' + f.n}
            className="field-sizing-content min-h-[3.25rem] w-full max-w-[60rem] resize-y rounded-lg border border-line bg-bg px-2.5 py-1.5 text-[13px] outline-none focus:border-accent/60"
          />
        ) : (
          <Fold>
            <p className="max-w-[60rem] text-[13px] break-words">{f.comment || f.text}</p>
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
      {lead ?? <span aria-hidden className="w-4 flex-none" />}
      <Tag tone={SEVERITY_TONE[severity] ?? 'idle'} title={SEVERITY_HINT[severity]}>
        {severity}
      </Tag>
      <span className="text-[12px] text-faint tabular-nums">{count}</span>
    </div>
  )
}

// The findings by severity; `pick` (level review, waiting for the user) adds the checkboxes, drafts, Drop and Post.
export function Findings({
  id,
  findings,
  mr,
  sha,
  pick,
  reload,
  ask,
}: {
  ask?: number // the open pick's ask, whose hold its other answers share
  id: string
  findings: Finding[]
  mr: string
  sha: string
  pick: boolean
  reload: () => void
}) {
  const panel = usePanel()
  const [drafts, setDrafts] = useState<Record<number, string>>({})
  const [picked, setPicked] = useState<number[]>(() => findings.filter(f => f.picked).map(f => f.n))
  const hold = useHeld(ask)

  const valueOf = (f: Finding) => hold.kept?.drafts?.[f.n] ?? drafts[f.n] ?? draftOf(f)
  const live = findings.filter(isLive)
  const chosen = (hold.kept?.chosen ?? picked).filter(n => live.some(f => f.n === n))
  const toggle = (ns: number[], on: boolean) =>
    setPicked(p => (on ? [...new Set([...p, ...ns])] : p.filter(n => !ns.includes(n))))

  const change = async (f: Finding, status: string) => {
    if (await editFinding(id, f.n, { status })) reload()
  }
  const save = async (f: Finding) => {
    if (hold.held) return
    const v = valueOf(f)
    if (v !== draftOf(f) && (await editFinding(id, f.n, { comment: v }))) reload()
  }
  const post = async () => {
    const comments = Object.fromEntries(live.filter(f => chosen.includes(f.n)).map(f => [f.n, valueOf(f)]))
    await hold.send(() => postFindings(id, comments, chosen), { chosen, drafts })
    reload()
  }

  const groups = SEVERITIES.map(s => [s, findings.filter(f => f.severity === s)] as const).filter(([, fs]) => fs.length)
  const other = findings.filter(f => !SEVERITIES.includes(f.severity))
  if (other.length) groups.push(['other', other] as const)

  return (
    <Section id="review-findings" title="Findings" count={findings.length} fixed flush>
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
                  <input
                    type="checkbox"
                    checked={all}
                    disabled={hold.held}
                    onChange={() => toggle(open, !all)}
                    aria-label={'Pick every ' + s}
                    title="Pick all"
                    className="size-4 flex-none cursor-pointer accent-[var(--accent)] disabled:cursor-default"
                  />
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
                held={hold.held}
                onDraft={v => setDrafts(d => ({ ...d, [f.n]: v }))}
                onSave={() => void save(f)}
                onPick={() => toggle([f.n], !chosen.includes(f.n))}
                onStatus={st => void change(f, st)}
              />
            ))}
          </div>
        )
      })}
      {pick && live.length > 0 && (
        <div
          className={clsx(
            'sticky bottom-0 z-10 flex items-center justify-end gap-2 border-t border-line bg-panel/95 backdrop-blur',
            panel ? 'px-3 py-2' : 'px-4 py-2.5',
          )}
        >
          <Cmd
            cmd=""
            onPress={() => void post()}
            label={<span className="tabular-nums">Post {chosen.length}</span>}
            tone="accent"
            solid
            busy={hold.held}
            inert={!chosen.length}
            title={chosen.length ? 'Post the picked findings as comments on the MR' : 'Pick a finding to post'}
          />
        </div>
      )}
    </Section>
  )
}
