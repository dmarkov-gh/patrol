import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Check, X } from 'lucide-react'

import {
  ageOf,
  clockOf,
  Critter,
  Dot,
  FeatureIcon,
  oneOf,
  PartCount,
  PartDots,
  PartLine,
  PartMark,
  PartMeter,
  PartRings,
  PinFeature,
  RecordLink,
  ToneText,
} from '../../sdk'
import { critterOf, faceParts, heldAt, offOf, partsAt, recordOf, restParts, spanOf } from './board'

import type { PinDot, PinGauge, PinPart, PinRun, Tone } from '../../sdk'
import type { PinSpan, PinView } from './board'

const TONES: readonly Tone[] = ['idle', 'work', 'you', 'fail', 'done', 'claude', 'team']
const toneOf = (tone?: string): Tone | undefined => (tone ? oneOf(TONES, tone) : undefined)

const kindName = (kind: string) => kind.slice(0, 1).toUpperCase() + kind.slice(1)

function runText(r: PinRun): string {
  let text = r.text ?? ''
  if (r.clock) text += clockOf(r.clock)
  if (r.age) {
    const age = ageOf(r.age)
    text += age === 'now' ? age : `${age} ago`
  }
  return text
}

const Runs = ({ spans }: { spans?: PinRun[] }) =>
  spans?.map((r, i) => (
    <ToneText key={i} tone={toneOf(r.tone)}>
      {runText(r)}
    </ToneText>
  ))

const textCls = (p: PinPart, whole?: boolean) =>
  clsx('min-w-0 text-time tabular-nums', p.faint ? 'text-faint' : 'text-mute', whole ? 'break-words' : 'truncate')

function Meter({ g }: { g: PinGauge }) {
  return (
    <span
      className={clsx('t-' + (g.tone ?? 'idle'), 'flex items-center gap-1.5 text-time text-mute tabular-nums')}
      title={g.title}
    >
      <span className="w-14 flex-none truncate">{g.label}</span>
      <span className="h-1 min-w-0 flex-1 rounded-full bg-line">
        <span className="block h-full rounded-full bg-[var(--t)]" style={{ width: `${g.percent}%` }} />
      </span>
      <span className="w-8 flex-none text-right">{g.percent}%</span>
    </span>
  )
}

const RING = 12
const RING_LEN = 2 * Math.PI * RING

// A percent as a ring in its tone, its number inside and its label beside it.
function Ring({ g }: { g: PinGauge }) {
  const pct = Math.min(100, Math.max(0, g.percent))
  return (
    <span
      className={clsx('t-' + (g.tone ?? 'idle'), 'flex flex-none items-center gap-1')}
      title={g.title ?? g.label}
      data-ring={g.label}
    >
      <span className="text-10 whitespace-nowrap text-mute">{g.label}</span>
      <span className="relative size-7 flex-none">
        <svg viewBox="0 0 28 28" className="size-7 -rotate-90" aria-hidden>
          <circle cx="14" cy="14" r={RING} fill="none" strokeWidth="2.5" className="stroke-line" />
          <circle
            cx="14"
            cy="14"
            r={RING}
            fill="none"
            strokeWidth="2.5"
            strokeLinecap="round"
            strokeDasharray={`${(RING_LEN * pct) / 100} ${RING_LEN}`}
            className="stroke-[var(--t)]"
          />
        </svg>
        <span className="absolute inset-0 flex items-center justify-center text-time leading-none text-[var(--t)] tabular-nums">
          {g.percent}
        </span>
      </span>
    </span>
  )
}

const DotText = ({ d }: { d: PinDot }) => {
  const tone = toneOf(d.tone)
  return (
    <>
      {tone && <Dot tone={tone} title={d.text ? undefined : d.title} />}
      {d.text}
    </>
  )
}

// The dots in groups: a joined one stands with the one before.
function Dots({ p, whole }: { p: PinPart; whole?: boolean }) {
  const groups: PinDot[][] = []
  for (const d of p.dots ?? []) {
    const last = groups.at(-1)
    if (d.joined && last) last.push(d)
    else groups.push([d])
  }
  const bare = !p.dots?.some(d => d.text)
  return (
    <span
      className={clsx(textCls(p, whole), 'flex min-h-4 items-center', bare ? 'gap-1' : 'gap-2', whole && 'flex-wrap')}
    >
      {groups.map((group, i) => (
        <span
          key={i}
          className="flex items-center gap-1 whitespace-nowrap"
          title={group.length === 1 && group[0]?.text ? group[0].title : undefined}
        >
          {group.map((d, k) => (
            <DotText key={k} d={d} />
          ))}
        </span>
      ))}
      <Runs spans={p.spans} />
    </span>
  )
}

function Mark({ p, className }: { p: PinPart; className: string }) {
  const fail = toneOf(p.tone) === 'fail'
  const Glyph = fail ? X : Check
  const name = fail ? 'failed' : 'done'
  return <Glyph role="img" aria-label={name} className={clsx('tone', 't-' + (p.tone ?? 'idle'), className)} />
}

// A count without a tone is in the plain text colour, not dimmed as idle.
const countCls = (tone?: string) => tone && clsx('t-' + tone, 'tone')

const Lead = ({ p }: { p: PinPart }) =>
  p.kind === PartCount ? (
    <span className={clsx(countCls(p.tone), 'font-semibold')}>{p.count ?? 0}</span>
  ) : (
    <Mark p={p} className="inline size-3 align-[-1.5px]" />
  )

function Part({ p, whole, actions }: { p: PinPart; whole?: boolean; actions?: boolean }) {
  if (p.kind === PartMeter) return p.gauges?.map(g => <Meter key={g.label} g={g} />)
  if (p.kind === PartDots) return <Dots p={p} whole={whole} />
  if (p.kind === PartRings)
    return (
      <span className={clsx('flex min-w-0 items-center justify-center-safe gap-2', actions && 'pr-[18px]')}>
        {p.gauges?.map(g => (
          <Ring key={g.label} g={g} />
        ))}
      </span>
    )
  return (
    <span className={textCls(p, whole)}>
      {p.kind !== PartLine && (
        <>
          <Lead p={p} />{' '}
        </>
      )}
      <Runs spans={p.spans} />
    </span>
  )
}

const Rows = ({ children }: { children: ReactNode }) => <span className="flex min-w-0 flex-col">{children}</span>

// A pin at 1x1 draws its icon alone, or its critter, count or mark in the icon's place; only an own pin's count or mark
// keeps the name, under it.
export const bareOf = (s: PinSpan) => s.cols === 1 && s.rows === 1

// Rings lead a 2x1 pin: its head is a caption under them.
export const ringedOf = (p: PinView, s: PinSpan) =>
  s.cols === 2 && s.rows === 1 && faceParts(p, s)[0]?.kind === PartRings

const leadOf = (p: PinView, s: PinSpan) =>
  partsAt(p, s).find(x => !x.peek && (x.kind === PartCount || x.kind === PartMark))

const titleOf = (p: PinView) => p.body.head.title ?? p.label

// The name of a bare pin: its label, with what its count or mark says.
export function bareName(p: PinView, s: PinSpan): string {
  const lead = leadOf(p, s)
  if (!lead) return p.label
  const text = (lead.spans ?? []).map(runText).join('')
  const what = lead.kind === PartCount ? `${lead.count ?? 0} ${text}`.trim() : text
  return what ? `${p.label}, ${what}` : p.label
}

function Icon({ p, className = 'size-4' }: { p: PinView; className?: string }) {
  const { icon } = p.body.head
  if (!icon && p.kind !== PinFeature) return null
  const cls = clsx(className, 'flex-none', p.body.tone ? 'text-[var(--t)]' : 'text-mute')
  return <FeatureIcon f={{ icon }} className={cls} />
}

function Face({ p, size, head }: { p: PinView; size: number; head?: boolean }) {
  const look = critterOf(p)
  return look && <Critter kind={look.kind} name={look.name} mood="rest" size={size} head={head} />
}

function Bare({ p, s, menu }: { p: PinView; s: PinSpan; menu?: boolean }) {
  if (critterOf(p)) return <Face p={p} size={78} head />
  const lead = leadOf(p, s)
  if (!lead) return <Icon p={p} />
  const glyph =
    lead.kind === PartMark ? (
      <Mark p={lead} className="size-6" />
    ) : (
      <span className={clsx(countCls(lead.tone), 'text-18 leading-none font-semibold tabular-nums')}>
        {lead.count ?? 0}
      </span>
    )
  if (!p.feature) return glyph
  return (
    <span className="flex w-full min-w-0 flex-col items-center gap-0.5">
      <span className={clsx('flex h-6 items-center', menu && 'pr-5')}>{glyph}</span>
      <span className="max-w-full truncate text-time text-mute">{titleOf(p)}</span>
    </span>
  )
}

// The head of a ringed pin: the red word is cut before the title.
function Caption({ p }: { p: PinView }) {
  const { word } = p.body.head
  return (
    <span className="flex min-w-0 items-center justify-center-safe gap-1 text-time text-mute">
      <Icon p={p} className="size-3" />
      <span className="flex min-w-0 items-baseline gap-1">
        <span className="max-w-full shrink-0 truncate">{titleOf(p)}</span>
        {word && (
          <span className="min-w-0 truncate before:content-['·_']">
            <Runs spans={[word]} />
          </span>
        )}
      </span>
    </span>
  )
}

function Head({ p, s }: { p: PinView; s: PinSpan }) {
  const big = s.rows === 2 && s.cols > 1
  const stack = big && s.cols === 2 && !!critterOf(p)
  const record = recordOf(p)
  return (
    <span className={clsx('flex min-w-0 gap-2', stack ? 'flex-col items-center' : 'items-center')}>
      {critterOf(p) ? <Face p={p} size={big ? 56 : 20} head={!big} /> : <Icon p={p} />}
      <span
        className={clsx(
          'min-w-0 text-title font-medium',
          stack ? 'max-w-full text-center break-words' : 'flex-1 truncate',
        )}
      >
        {record ? <RecordLink kind={record.table} id={record.id} state={record.state} /> : titleOf(p)}
      </span>
    </span>
  )
}

// A pin's face at its size: its head and the parts that fit; why a drawn button may not run stands in the first line's place.
export function PinFace({ pin, menu }: { pin: PinView; menu?: boolean }) {
  const s = spanOf(pin)
  if (bareOf(s))
    return (
      <span
        className={clsx(
          'flex min-h-0 min-w-0 flex-1 items-center justify-center self-stretch [&>svg]:max-h-full [&>svg]:w-auto',
          menu && critterOf(pin) && '-mb-1 pt-2', // the head clears the ⋯ in the corner
        )}
      >
        <Bare p={pin} s={s} menu={menu} />
      </span>
    )
  const ringed = ringedOf(pin, s)
  const held = heldAt(pin, s)
  const why = held && (
    <span title={held.why} className="truncate text-time text-mute">
      {held.why}
    </span>
  )
  const rows = faceParts(pin, s).map((x, i) => (
    <Rows key={i}>{x === held?.line ? why : <Part p={x} actions={!!pin.actions?.length} />}</Rows>
  ))
  return (
    <span
      className={clsx(
        'flex min-h-0 min-w-0 flex-1 flex-col justify-center overflow-hidden',
        ringed ? 'gap-0' : 'gap-1',
      )}
    >
      {!ringed && <Head p={pin} s={s} />}
      {rows}
      {!held?.line && why}
      {ringed && <Caption p={pin} />}
    </span>
  )
}

// The Peek of a widget with less room than content: the rest of its parts; an own pin names its feature, another its kind.
export function PinPeek({ pin }: { pin: PinView }) {
  const s = spanOf(pin)
  return (
    <span className="flex flex-col gap-1.5">
      {pin.feature && (
        <span className="text-title font-medium break-words">
          <span className="text-time font-normal text-mute">feature</span> {pin.feature}
        </span>
      )}
      {bareOf(s) && <span className="text-title font-medium">{titleOf(pin)}</span>}
      {restParts(pin, s).map((x, i) => (
        <Rows key={i}>
          <Part p={x} whole />
        </Rows>
      ))}
      {pin.actions?.map(
        a =>
          offOf(a) && (
            <span key={a.cmd + JSON.stringify(a.args ?? {})} className="text-time break-words text-mute">
              {a.label}: {offOf(a)}
            </span>
          ),
      )}
      {!pin.feature && <span className="text-time text-faint">{kindName(pin.kind)} pin</span>}
    </span>
  )
}
