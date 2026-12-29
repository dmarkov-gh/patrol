import clsx from 'clsx'
import { ChevronRight, Loader2 } from 'lucide-react'
import { Fragment, useState, type ReactNode } from 'react'

import { Age, Cmd, Empty, href, kilo, Meta, RecordBox, recordKey, spanText } from '../../sdk'

import type { Board } from '../../sdk'

type Deputy = NonNullable<Board['deputy']>
export type Summary = NonNullable<Deputy['summaries']>[number]
type Line = NonNullable<Summary['lines']>[number]

// The newest written summary while the user has not read it.
export function unreadSummary(d: Deputy): Summary | undefined {
  const last = d.summaries?.find(s => !s.writing)
  return last?.read ? undefined : last
}

export const writingSummary = (d: Deputy) => d.summaries?.find(s => s.writing)

export function earlierSummaries(d: Deputy): Summary[] {
  const unread = unreadSummary(d)
  return (d.summaries ?? []).filter(s => !s.writing && s !== unread)
}

const lengthOf = (s: Summary) => spanText(s.until - s.since)

export const periodText = (s: Summary) => lengthOf(s) + (s.cause === 'asked' ? ' · asked' : ' · on return')

export const sinceText = (s: Summary) => 'Since your last read · ' + lengthOf(s)

const itemsOf = (lines: Line[]) => new Set(lines.flatMap(l => l.items ?? [])).size

const inSection = (s: Summary, section: string) => (s.lines ?? []).filter(l => l.section === section)

export const waitingIn = (s: Summary) => inSection(s, 'waiting').length

// What a summary tells, in counts.
export function countsText(s: Summary): string {
  const n = (section: string) => inSection(s, section).length
  const parts = [
    itemsOf(inSection(s, 'landed')) && itemsOf(inSection(s, 'landed')) + ' landed',
    n('waiting') && n('waiting') + ' waited for you',
    n('mistakes') && n('mistakes') + ' went wrong',
    n('decided') && n('decided') + ' decided',
    n('stops') && 'work stood',
  ]
  return parts.filter(Boolean).slice(0, 3).join(', ')
}

// Whether the summary may be marked read; reading one reads the older ones too.
export const isUnread = (s: Summary) => !s.read && !s.writing

export const stateOf = (s: Summary) => (s.read ? 'read' : 'not read')

// A corner count on its positioned parent; the parent's own label names the summary.
export const UnreadMark = ({ className }: { className?: string }) => (
  <span
    aria-hidden
    className={clsx(
      'badge-t t-accent pointer-events-none absolute flex h-3.5 min-w-3.5 items-center justify-center rounded-full px-1 text-9 font-semibold tabular-nums',
      className,
    )}
  >
    1
  </span>
)

const RIBBONS = ['M22 38 L15 61 L22 57 L27 62 L31 42 Z', 'M42 38 L49 61 L42 57 L37 62 L33 42 Z']
const PETALS = Array.from({ length: 12 }, (_, n) => (n * Math.PI) / 6)

// The summary's own seal: a wax rosette with ribbons and a sloth's face pressed into it.
const Seal = ({ className }: { className?: string }) => (
  <svg viewBox="0 0 64 64" aria-hidden className={clsx('flex-none', className)}>
    {RIBBONS.map(d => (
      <path key={d} d={d} fill="var(--seal-deep)" />
    ))}
    <g fill="var(--seal)">
      {PETALS.map(a => (
        <circle key={a} cx={32 + 18 * Math.cos(a)} cy={25 + 18 * Math.sin(a)} r="6" />
      ))}
      <circle cx="32" cy="25" r="20" />
    </g>
    <circle cx="32" cy="25" r="16" fill="var(--seal-deep)" />
    <circle cx="32" cy="25" r="14.5" fill="var(--seal)" />
    <g>
      <ellipse cx="32" cy="25.5" rx="11" ry="10" fill="var(--seal-fur)" />
      <path d="M25 20.5 Q32 14.5 39 20.5 Q32 18.5 25 20.5 Z" fill="var(--seal-deep)" />
      <ellipse cx="26.8" cy="25" rx="3.6" ry="2.5" transform="rotate(24 26.8 25)" fill="var(--seal-deep)" />
      <ellipse cx="37.2" cy="25" rx="3.6" ry="2.5" transform="rotate(-24 37.2 25)" fill="var(--seal-deep)" />
      <path
        d="M25.4 25.4 Q27 26.6 28.6 25.6 M35.4 25.6 Q37 26.6 38.6 25.4"
        stroke="var(--seal-fur)"
        strokeWidth="0.9"
        strokeLinecap="round"
        fill="none"
      />
      <ellipse cx="32" cy="28.4" rx="2" ry="1.4" fill="var(--seal-deep)" />
      <path
        d="M28.4 30.8 Q32 33.4 35.6 30.8"
        stroke="var(--seal-deep)"
        strokeWidth="1.1"
        strokeLinecap="round"
        fill="none"
      />
    </g>
  </svg>
)

type Look = {
  desk?: boolean // Bridge's record, not Lookout's block
  onIssue?: (id: number) => void // opens the issue in place of its page
}

const IssueLink = ({ id, onIssue }: { id: number } & Pick<Look, 'onIssue'>) => (
  <a
    href={href('issues', 'issue', String(id))}
    onClick={e => {
      if (!onIssue || e.metaKey || e.ctrlKey || e.shiftKey) return
      e.preventDefault()
      onIssue(id)
    }}
    className="font-mono whitespace-nowrap text-accent hover:underline"
  >
    #{id}
  </a>
)

const REF = /(#\d+)/

// The text with its `#N` as links, then the line's issues it does not name.
function Linked({ text, items, onIssue }: { text: string; items: number[] } & Pick<Look, 'onIssue'>) {
  const parts = text.split(REF)
  const rest = items.filter(id => !parts.includes('#' + id))
  return (
    <>
      {parts.map((p, n) => {
        const key = `${n}:${p}`
        return REF.test(p) ? (
          <IssueLink key={key} id={Number(p.slice(1))} onIssue={onIssue} />
        ) : (
          <Fragment key={key}>{p}</Fragment>
        )
      })}
      {rest.map(id => (
        <Fragment key={id}>
          {' '}
          <IssueLink id={id} onIssue={onIssue} />
        </Fragment>
      ))}
    </>
  )
}

const LEAD = /^#(\d+)[\s:,.—–-]*/

function SummaryLineRow({ line, desk, onIssue }: { line: Line } & Look) {
  const items = line.items ?? []
  const aside = line.section !== 'stops' && items.length > 0
  const [first] = items
  const lead = LEAD.exec(line.text)
  const text = aside && lead && Number(lead[1]) === first ? line.text.slice(lead[0].length) : line.text
  const notes = [line.reload && 'reload', line.grounds, line.plain && 'in patrol’s words'].flatMap(n => n || [])
  const row =
    onIssue && items.length ? { enter: () => onIssue(first), label: `Go to #${first}`, inPlace: true } : undefined
  return (
    <RecordBox as="li" row={row} className="flex min-w-0 items-baseline gap-2 py-0.5">
      {aside && <IssueLink id={first} onIssue={onIssue} />}
      <span className="min-w-0 flex-1 break-words">
        <Linked text={text} items={aside ? items.slice(1) : items} onIssue={onIssue} />
        {desk
          ? notes.map(n => (
              <span key={n} className="text-mute">
                {' · '}
                {n}
              </span>
            ))
          : notes.length > 0 && <span className="block text-meta text-mute">{notes.join(' · ')}</span>}
      </span>
      {line.section === 'waiting' && <Age epoch={line.at} className="flex-none text-time text-faint" />}
    </RecordBox>
  )
}

type Part = {
  id: string
  title: string
  tone?: string
  side: 'left' | 'right'
  shown?: [lookout: number, desk: number]
}

const PARTS: Part[] = [
  { id: 'waiting', title: 'Waiting for you', tone: 't-you tone', side: 'left' },
  { id: 'mistakes', title: 'Went wrong', tone: 't-fail tone', side: 'left' },
  { id: 'landed', title: 'Landed', side: 'right', shown: [3, 5] },
  { id: 'decided', title: 'Decided for you', side: 'right', shown: [2, 2] },
  { id: 'stops', title: 'Work stood', side: 'left' },
]

function SummaryPart({ s, part, desk, onIssue }: { s: Summary; part: Part } & Look) {
  const [all, setAll] = useState(false)
  const lines = inSection(s, part.id)
  if (!lines.length) return null
  const limit = part.shown?.[desk ? 1 : 0]
  const shown = all || !limit ? lines : lines.slice(0, limit)
  const hidden = lines.slice(shown.length)
  const count = (of: Line[]) => (part.id === 'landed' ? itemsOf(of) : of.length)
  return (
    <section aria-label={part.title}>
      <h4 className={clsx('pb-0.5 font-serif text-12 font-bold tracking-wide uppercase', part.tone ?? 'text-mute')}>
        {part.title}
        {part.id !== 'stops' && <span className="tabular-nums"> {count(lines)}</span>}
      </h4>
      <ul className="min-w-0">
        {shown.map(line => (
          <SummaryLineRow
            key={[line.section, line.at, line.ask, line.items?.join(), line.text].join()}
            line={line}
            desk={desk}
            onIssue={onIssue}
          />
        ))}
      </ul>
      {hidden.length > 0 && (
        <button
          type="button"
          onClick={() => setAll(true)}
          className={clsx('cursor-pointer text-accent hover:underline', desk ? 'h-6' : 'min-h-11')}
        >
          Show {count(hidden)} more
        </button>
      )}
    </section>
  )
}

const READ = 'Read'

const ReadButton = ({ s, desk }: { s: Summary; desk?: boolean }) => (
  <Cmd
    cmd="deputy-summary-read"
    args={{ id: s.id }}
    icon={desk && recordKey('e')}
    label={READ}
    className={clsx('flex-none justify-center', !desk && '!h-11 min-w-16')}
  />
)

const Rule = () => (
  <div aria-hidden className="relative my-2.5 h-px bg-[var(--gilt)]">
    <span className="absolute top-1/2 left-1/2 size-1.5 -translate-1/2 rotate-45 bg-[var(--gilt)]" />
  </div>
)

// A summary as a sealed report: the seal, the opening and the sections, two columns where the record is wide. `meta`
// leads the line under its head in Bridge.
export function SummaryReport({ s, meta, desk, onIssue }: { s: Summary; meta?: ReactNode[] } & Look) {
  const title = s.read ? `Summary · ${periodText(s)} · read` : sinceText(s)
  const opening = s.opening && <p className="font-serif text-14 leading-snug font-bold break-words">{s.opening}</p>
  const facts = [
    ...(meta ?? []),
    <Age key="at" epoch={s.at} />,
    s.tokens ? `this summary ${kilo(s.tokens)} tokens` : 'no tokens',
  ]
  const parts = (side: Part['side']) =>
    PARTS.filter(p => p.side === side).map(p => <SummaryPart key={p.id} s={s} part={p} desk={desk} onIssue={onIssue} />)
  return (
    <article aria-label={title} className="@container/report min-w-0">
      <div className="flex items-center gap-3">
        <Seal className={desk ? 'size-16' : 'size-12'} />
        <div className="min-w-0 flex-1">
          {(desk && opening) || <h3 className="font-serif text-14 font-bold break-words">{title}</h3>}
          <Meta items={facts} />
        </div>
        {isUnread(s) && <ReadButton s={s} desk={desk} />}
      </div>
      <Rule />
      {!desk && opening && <div className="pb-2.5">{opening}</div>}
      {desk ? (
        <div className="grid gap-x-7 gap-y-3 @min-[36rem]/report:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-3">{parts('left')}</div>
          <div className="flex min-w-0 flex-col gap-3">{parts('right')}</div>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {PARTS.map(p => (
            <SummaryPart key={p.id} s={s} part={p} />
          ))}
        </div>
      )}
    </article>
  )
}

export const WritingNote = () => (
  <p className="flex items-center gap-2 text-body text-mute">
    <Loader2 aria-hidden className="size-3.5 flex-none animate-spin motion-reduce:animate-none" />
    Writing the summary
  </p>
)

const SHEET = 'paper m-1.5 rounded-lg border p-3'

// What Lookout's block shows above its parts, folded too.
export function NewSummary({ d }: { d: Deputy }) {
  const unread = unreadSummary(d)
  return (
    <>
      {writingSummary(d) && (
        <div className="border-t border-line px-3 py-2.5">
          <WritingNote />
        </div>
      )}
      {unread && (
        <div className={SHEET}>
          <SummaryReport s={unread} />
        </div>
      )}
    </>
  )
}

function Earlier({ s }: { s: Summary }) {
  const [open, setOpen] = useState(false)
  return (
    <li className="border-t border-line first:border-t-0">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left hover:bg-hover/60"
      >
        <span className="min-w-0 flex-1">
          <span className="block text-body break-words">
            {[periodText(s), countsText(s)].filter(Boolean).join(' · ')}
          </span>
          <Meta items={[stateOf(s), !!s.tokens && kilo(s.tokens) + ' tokens']} />
        </span>
        <Age epoch={s.at} className="flex-none text-time text-faint" />
        <ChevronRight
          className={clsx(
            'size-4 flex-none text-faint transition-transform motion-reduce:transition-none',
            open && 'rotate-90',
          )}
        />
      </button>
      {open && (
        <div className={SHEET}>
          <SummaryReport s={s} />
        </div>
      )}
    </li>
  )
}

// The earlier summaries of Lookout's block.
export function EarlierSummaries({ d }: { d: Deputy }) {
  const rows = earlierSummaries(d)
  if (!rows.length) return <Empty compact>No earlier summary.</Empty>
  return (
    <ul>
      {rows.map(s => (
        <Earlier key={s.id} s={s} />
      ))}
    </ul>
  )
}

// What an unread summary holds, for a tip.
export const unreadText = (s: Summary) =>
  ['unread summary', waitingIn(s) && waitingIn(s) + ' waiting for you'].filter(Boolean).join(', ')
