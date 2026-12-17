import type { ReactNode } from 'react'

import clsx from 'clsx'
import { useState } from 'react'

import {
  Age,
  getDeliveries,
  getSubscriptions,
  Cmd,
  Md,
  MoveBlock,
  RecordLink,
  recordHref,
  RecordPeek,
  Section,
  ShowMore,
  ToneText,
  Until,
  usePanel,
  useAnchorFlash,
  useBoard,
  usePoll,
} from '../../sdk'

import type { DeliveryRow, SubscriptionRow } from '../../sdk'

const POLL_MS = 10000

export const widgetTitle = (text: string) => <span className="text-[14px] font-bold">{text}</span>

export const countPill = (n: number) => (
  <span className="rounded-full bg-hover px-2 py-0.5 text-[11px] font-medium text-mute">{n}</span>
)

// One card row of the Approvals and Bus widgets: a 16px marker, two text lines, the state over its age.
function WidgetRow({
  marker,
  title,
  sub,
  state,
  age,
  panel,
}: {
  marker: ReactNode
  title: ReactNode
  sub?: ReactNode
  state: ReactNode
  age?: ReactNode
  panel: boolean
}) {
  return (
    <li
      className={clsx(
        'grid min-w-0 grid-cols-[16px_minmax(0,1fr)_auto] items-start gap-x-3 py-2 text-[12.5px]',
        panel ? 'px-3' : 'px-4',
      )}
    >
      <span className="flex h-5 items-center justify-center">{marker}</span>
      <div className="min-w-0">
        <div className="min-w-0 break-words">{title}</div>
        {sub && <div className="min-w-0 text-[12px] break-words text-mute">{sub}</div>}
      </div>
      <div className="flex flex-col items-end text-right text-[12px] whitespace-nowrap">
        <span>{state}</span>
        {age && <span className="text-faint">{age}</span>}
      </div>
    </li>
  )
}

// Lowercase so the kit catalogue, which lists capitalised component exports, does not ask for it.
export const widgetRow = WidgetRow

type Line = {
  table: 'delivery' | 'subscription'
  id: number
  at: number
  open: boolean
  what: string
  state: string
  due?: number
}

const openDelivery = (d: DeliveryRow) =>
  (d.state === 'queued' || d.state === 'delivered') && (!d.conversation || d.conversation === 'open')

function linesOf(deliveries: DeliveryRow[], subs: SubscriptionRow[]): Line[] {
  const lines: Line[] = [
    ...deliveries.map(d => ({
      table: 'delivery' as const,
      id: d.id,
      at: d.at,
      open: openDelivery(d),
      what: `${d.kind} · ${d.sender} → ${d.recipient}`,
      state: d.state,
    })),
    ...subs.map(s => ({
      table: 'subscription' as const,
      id: s.id,
      at: s.created,
      open: s.state === 'open',
      what: s.filter,
      state: s.state,
      due: s.due || undefined,
    })),
  ]
  return lines.sort((a, b) => Number(b.open) - Number(a.open) || b.at - a.at)
}

function BusLine({ l, panel }: { l: Line; panel: boolean }) {
  return (
    <WidgetRow
      panel={panel}
      marker={<span className={clsx('size-2 rounded-full', l.open ? 'bg-accent' : 'bg-faint')} />}
      title={
        <RecordLink
          kind={l.table}
          id={l.id}
          href={recordHref(l.table, l.id)}
          card={<RecordPeek table={l.table} id={String(l.id)} />}
        />
      }
      sub={l.what}
      state={<ToneText tone={l.open ? 'work' : 'idle'}>{l.state}</ToneText>}
      age={
        <>
          {!!l.due && <Until epoch={l.due} className="mr-2" />}
          <Age epoch={l.at} />
        </>
      }
    />
  )
}

// The issue's unread messages to the user, each with its Read; `#message-<id>` scrolls to one.
export function IssueMessages({ id }: { id: number }) {
  const b = useBoard()
  const messages = (b?.moves ?? []).filter(
    m => (m.kind === 'message' || m.kind === 'reply') && m.item_kind === 'issue' && m.item === id,
  )
  useAnchorFlash(undefined, messages.length > 0)
  return messages.map(m => (
    <MoveBlock
      key={m.id}
      id={'message-' + m.id}
      critter={{ kind: 'steward', name: m.sender }}
      nick={m.sender}
      head="messages you"
      at={m.at}
    >
      <Md breaks className="max-w-[60rem] text-[13px] leading-relaxed break-words">
        {m.blocks?.text?.markdown ?? m.text}
      </Md>
      <div className="flex justify-end">
        <Cmd cmd="delivery-read" args={{ ids: [m.id] }} label="Read" title="Mark the message read" track={false} />
      </div>
    </MoveBlock>
  ))
}

// The issue's deliveries and subscriptions, open ones first, settled ones behind Show more.
export function IssueBus({ id }: { id: number }) {
  return (
    <>
      <IssueMessages id={id} />
      <IssueDeliveries id={id} />
    </>
  )
}

export function IssueDeliveries({ id }: { id: number }) {
  const panel = usePanel()
  const [all, setAll] = useState(false)
  const { data, err } = usePoll(
    'issue-bus:' + id,
    async (_k, signal) => {
      const [deliveries, subs] = await Promise.all([
        getDeliveries({ item: id, settled: true }, signal),
        getSubscriptions(signal, id),
      ])
      return linesOf(deliveries, subs)
    },
    POLL_MS,
  )
  if (err && !data) return <div className="px-1 text-[12px] text-mute">{err}</div>
  if (!data?.length) return null
  const open = data.filter(l => l.open)
  const settled = data.filter(l => !l.open)
  const fold = settled.length > 1
  const rows = (
    <>
      <ul className="divide-y divide-line">
        {open.map(l => (
          <BusLine key={l.table + l.id} l={l} panel={panel} />
        ))}
        {(all || !fold) && settled.map(l => <BusLine key={l.table + l.id} l={l} panel={panel} />)}
      </ul>
      {!all && fold && <ShowMore hidden={settled.length} onShow={() => setAll(true)} />}
    </>
  )
  return (
    <Section id="issue-bus" title={widgetTitle('Bus')} count={countPill(data.length)} fixed flush>
      {rows}
    </Section>
  )
}
