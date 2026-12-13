import clsx from 'clsx'
import { ArrowRight, Check, Circle, CircleDot, X } from 'lucide-react'
import { Fragment, type ReactNode } from 'react'

import { Blocks } from '../../features/bus'
import { usePageClock } from '../../lib/store'
import { memberOf } from '../../lib/roster'
import { MemberHead } from '../../scene/critter'
import { Dot, fullDate, Age, isUnbound, Tag, Until } from '../../ui/marks'
import { RecordLink, recordHref } from '../../ui/record-link'
import { Section } from '../../ui/section'

import type * as bus from '../../api/bus'
import type { RecordView } from '../../api/web'

const value = (rec: RecordView, name: string): unknown => rec.fields.find(f => f.name === name)?.value
const str = (rec: RecordView, name: string): string => {
  const v = value(rec, name)
  if (typeof v === 'string') return v
  return typeof v === 'number' ? String(v) : ''
}
const num = (rec: RecordView, name: string): number => {
  const v = value(rec, name)
  return typeof v === 'number' ? v : 0
}

const parsed = (v: unknown): unknown => {
  if (typeof v !== 'string') return v
  try {
    return JSON.parse(v)
  } catch {
    return undefined
  }
}

const RUN = /^(area|ask):([^:]+):(\d+)$/

// A party of a delivery as its agent's head and name; a run of an agent reads as that agent with the run beside it.
function Party({ label, who }: { label: string; who: string }) {
  const run = RUN.exec(who)
  const name = run ? run[2] : who
  const kind = who === 'user' ? 'user' : memberOf(name)?.kind
  return (
    <div className="flex min-w-0 items-center gap-2">
      {kind ? <MemberHead kind={kind} name={name === 'user' ? 'you' : name} /> : <Dot tone="idle" />}
      <div className="flex min-w-0 flex-col leading-tight">
        <span className="truncate font-mono text-[12.5px]">{name}</span>
        <span className="flex items-baseline gap-1.5 text-[11px] text-mute">
          {label}
          {run?.[1] === 'area' && <RecordLink kind="run" id={run[3]} href={recordHref('area_run', run[3])} bare />}
          {run?.[1] === 'ask' && <span className="font-mono">ask {run[3]}</span>}
        </span>
      </div>
    </div>
  )
}

const TOKEN = /("(?:\\.|[^"\\])*")(\s*:)?|\b(true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g

// JSON text with keys, strings, numbers and words in their own colours.
function Highlighted({ text }: { text: string }) {
  const out: ReactNode[] = []
  let last = 0
  for (const m of text.matchAll(TOKEN)) {
    const at = m.index
    if (at > last) out.push(text.slice(last, at))
    const [all, str, colon, word] = m
    let tone = 'text-you'
    if (str) tone = colon ? 'text-accent' : 'text-done'
    else if (word === 'null') tone = 'text-faint'
    out.push(
      <span key={at} className={tone}>
        {str ? str : all}
        {colon && <span className="text-fg">{colon}</span>}
      </span>,
    )
    last = at + all.length
  }
  out.push(text.slice(last))
  return (
    <pre className="m-0 min-w-0 rounded-md bg-hover/60 px-3 py-2 font-mono text-[12px] break-all whitespace-pre-wrap">
      {out.map((x, i) => (
        <Fragment key={i}>{x}</Fragment>
      ))}
    </pre>
  )
}

// The message blocks a column holds, as an object or as its JSON text; a body with no blocks reads as its text.
function blocksOf(v: unknown): bus.Blocks | undefined {
  const o = parsed(v)
  if (o === null || typeof o !== 'object' || Array.isArray(o)) return undefined
  return Object.fromEntries(Object.entries(o))
}

const jsonOf = (v: unknown): string | undefined => {
  const o = parsed(v)
  if (o === null || typeof o !== 'object') return undefined
  if (Array.isArray(o) ? !o.length : !Object.keys(o).length) return undefined
  return JSON.stringify(o, null, 2)
}

function Labeled({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-[11px] text-mute">{label}</span>
      {children}
    </div>
  )
}

// The view of a delivery or a subscription: who, the chips, the body and the payload.
export function deliveryView(rec: RecordView) {
  const sub = rec.table === 'subscription'
  const chips = (
    sub
      ? [str(rec, 'kind'), str(rec, 'state'), num(rec, 'standing') ? 'standing' : '', str(rec, 'task')]
      : [
          str(rec, 'kind'),
          str(rec, 'channel'),
          str(rec, 'transport'),
          str(rec, 'conversation'),
          num(rec, 'attempts') ? `attempts ${num(rec, 'attempts')}` : '',
        ]
  ).filter(Boolean)
  const blocks = blocksOf(value(rec, 'blocks'))
  const body = str(rec, sub ? 'text' : 'body')
  const payload = jsonOf(value(rec, sub ? 'match' : 'payload'))
  const options = sub ? undefined : jsonOf(value(rec, 'options'))
  return (
    <div className="flex min-w-0 flex-col gap-3 p-4">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        {sub ? (
          <Party label="subscriber" who={str(rec, 'subscriber')} />
        ) : (
          <>
            <Party label="sender" who={str(rec, 'sender')} />
            <ArrowRight className="size-3.5 flex-none text-faint" />
            <Party label="recipient" who={str(rec, 'recipient')} />
          </>
        )}
      </div>
      <div className="flex min-w-0 flex-wrap gap-1.5">
        {chips.map(c => (
          <Tag key={c} mono tone={c === 'failed' ? 'fail' : undefined}>
            {c}
          </Tag>
        ))}
      </div>
      {(body || blocks) && (
        <div className="min-w-0 rounded-md border border-line px-3 py-2 text-[13px]">
          <Blocks blocks={blocks} fallback={body} issueLinks />
        </div>
      )}
      {payload && (
        <Labeled label={sub ? 'match' : 'payload'}>
          <Highlighted text={payload} />
        </Labeled>
      )}
      {options && (
        <Labeled label="options">
          <Highlighted text={options} />
        </Labeled>
      )}
    </div>
  )
}

type Step = { label: string; at: number; fail?: boolean }

// A subscription that left `open` waits for nothing more: only the stages it passed stay.
function stepsOf(rec: RecordView, now: number): Step[] {
  const n = (name: string) => num(rec, name)
  if (rec.table === 'subscription') {
    const all = [
      { label: 'created', at: n('created') },
      ...(n('due') > 0 ? [{ label: 'due', at: n('due') }] : []),
      { label: 'fired', at: n('last_fired_at') },
      ...(n('closed_at') > 0 ? [{ label: 'closed', at: n('closed_at') }] : []),
      ...(n('expires_at') > 0 ? [{ label: 'expires', at: n('expires_at') }] : []),
    ]
    const state = str(rec, 'state')
    return state && state !== 'open' ? all.filter(s => s.at > 0 && s.at <= now) : all
  }
  const transport = str(rec, 'transport')
  if (transport === 'failed' || transport === 'cancelled') {
    return [
      { label: 'created', at: n('at') },
      ...(n('not_before') > 0 ? [{ label: 'due', at: n('not_before') }] : []),
      { label: transport, at: n('failed_at') || n('closed_at') || n('at'), fail: true },
    ]
  }
  const closed: Step[] = n('closed_at') > 0 ? [{ label: 'closed', at: n('closed_at') }] : []
  const conversation = str(rec, 'conversation')
  const unanswered = conversation === 'closed' && n('answered_at') <= 0
  const end: Step[] = conversation && !unanswered ? [{ label: 'answered', at: n('answered_at') }, ...closed] : closed
  return [
    { label: 'created', at: n('at') },
    ...(n('not_before') > 0 ? [{ label: 'due', at: n('not_before') }] : []),
    { label: 'delivered', at: n('delivered_at') },
    { label: 'read', at: n('read_at') },
    ...end,
  ]
}

function StepTime({ at, done, now }: { at: number; done: boolean; now: number }) {
  if (isUnbound(at)) return <span className="font-mono">unbound</span>
  if (at <= 0 || (!done && at <= now)) return <span>waits</span>
  return (
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
      <span className="font-mono">{fullDate(at)}</span>
      {done ? (
        <Age epoch={at} className="text-mute" />
      ) : (
        <span>
          in <Until epoch={at} />
        </span>
      )}
    </span>
  )
}

function StepMark({ done, current, fail }: { done: boolean; current: boolean; fail?: boolean }) {
  if (done && fail) return <X className="size-3.5 flex-none text-fail" />
  if (done) return <Check className="size-3.5 flex-none text-done" />
  if (current) return <CircleDot className="size-3.5 flex-none text-accent" />
  return <Circle className="size-3.5 flex-none text-faint" />
}

// The stages of a delivery or a subscription, each with its time or `waits`; the first one not passed is the current.
export function Timeline({ rec }: { rec: RecordView }) {
  const now = usePageClock()
  const steps = stepsOf(rec, now)
  const passed = (s: Step) => s.at > 0 && s.at <= now
  const current = steps.findIndex(s => !passed(s))
  return (
    <Section id="record:history" title="History" count={steps.filter(passed).length + '/' + steps.length} fixed>
      <ol className="m-0 flex list-none flex-col p-0 py-1">
        {steps.map((s, i) => (
          <li
            key={s.label}
            aria-current={i === current ? 'step' : undefined}
            className={clsx(
              'flex min-w-0 items-center gap-3 px-4 py-1.5 text-[12px]',
              !passed(s) && 'text-mute',
              i === current && 'bg-hover/60 text-fg',
              s.fail && 'text-fail',
            )}
          >
            <StepMark done={passed(s)} current={i === current} fail={s.fail} />
            <span className="w-20 flex-none font-mono">{s.label}</span>
            <StepTime at={s.at} done={passed(s)} now={now} />
          </li>
        ))}
      </ol>
    </Section>
  )
}
