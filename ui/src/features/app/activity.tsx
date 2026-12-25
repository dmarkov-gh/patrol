import { type ReactNode } from 'react'
import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'

import {
  CRITTERS_ROUTE,
  getDeliveries,
  getSubscriptions,
  href,
  members,
  pageLabel,
  pageRoute,
  Section,
  usePoll,
  Widget,
} from '../../sdk'
import { instructionsBrief } from '../../sdk/patrol'

import type { Board, DeliveryRow, SubscriptionRow } from '../../sdk'

const POLL_MS = 10000

// Handed to a run or session and not stuck.
const inWork = (deliveries: DeliveryRow[] | null): number =>
  deliveries?.filter(d => d.transport === 'delivered' && !d.stuck).length ?? 0

// `M in work`, then `K stuck` in the fail tone while K open deliveries are stuck.
function useActivity(deliveries: DeliveryRow[] | null): { count: ReactNode } {
  const stuck = deliveries?.filter(d => d.stuck).length ?? 0
  const count = (
    <>
      {inWork(deliveries)} in work
      {stuck > 0 && (
        <>
          {' · '}
          <span className="t-fail tone">{stuck} stuck</span>
        </>
      )}
    </>
  )
  return { count }
}

export type Links = { deliveries: DeliveryRow[] | null; subscriptions: SubscriptionRow[] | null }

// The open deliveries and the subscriptions, polled at block level: a folded Section unmounts its body.
export function useLinks(): Links {
  const d = usePoll('', (_k, signal) => getDeliveries({}, signal), POLL_MS)
  const s = usePoll('', (_k, signal) => getSubscriptions(signal), POLL_MS)
  return { deliveries: d.data, subscriptions: s.data }
}

type Part = [number, string, boolean?]

// The counts above zero of each page, the red ones marked.
export function linkParts({ deliveries, subscriptions }: Links): { deliveries: Part[]; subscriptions: Part[] } {
  const above = (parts: Part[]) => parts.filter(([n]) => n > 0)
  return {
    deliveries: above(
      deliveries
        ? [
            [deliveries.filter(d => d.stuck).length, 'stuck', true],
            [deliveries.length, 'open'],
            [inWork(deliveries), 'in work'],
          ]
        : [],
    ),
    subscriptions: above(
      subscriptions
        ? [
            [subscriptions.filter(s => s.state === 'failed').length, 'failed', true],
            [subscriptions.filter(s => s.state === 'open').length, 'open'],
          ]
        : [],
    ),
  }
}

const partText = ([n, word, fail]: Part) => (
  <span className={clsx('tabular-nums', fail && 't-fail tone')}>{`${n} ${word}`}</span>
)

// A status line that links to the page owning the kind: its name, then its counts.
function LinkLine({
  to,
  anchor,
  label,
  note,
  parts = [],
}: {
  to: string[]
  anchor?: string
  label: string
  note?: ReactNode
  parts?: Part[]
}) {
  return (
    <a
      data-list-row
      href={href(...to) + (anchor ? '#' + anchor : '')}
      className="flex h-8 min-w-0 items-center gap-x-1.5 border-t border-line px-3 text-12 text-mute first:border-t-0 hover:bg-hover hover:text-fg"
    >
      <span className="font-medium text-fg">{label}</span>
      {note != null && (
        <span className="flex gap-x-1.5">
          <span aria-hidden>·</span>
          <span className="tabular-nums">{note}</span>
        </span>
      )}
      {parts.map(p => (
        <span key={p[1]} className="flex gap-x-1.5">
          <span aria-hidden>·</span>
          {partText(p)}
        </span>
      ))}
      <ChevronRight className="ml-auto size-3.5 flex-none text-faint" />
    </a>
  )
}

function LinkLines({ children, ...links }: Links & { children?: ReactNode }) {
  const parts = linkParts(links)
  return (
    <div className="flex flex-none flex-col">
      <LinkLine to={pageRoute('deliveries')} label={pageLabel('deliveries')} parts={parts.deliveries} />
      <LinkLine to={pageRoute('subscriptions')} label={pageLabel('subscriptions')} parts={parts.subscriptions} />
      <LinkLine to={pageRoute('events')} label={pageLabel('events')} />
      {children}
    </div>
  )
}

// The block on the links it is given; `id` and `fixed` let the UI kit draw it on fixtures.
export function ActivityView({
  deliveries,
  subscriptions,
  id = 'patrol-activity',
  fixed,
}: Links & { id?: string; fixed?: boolean }): ReactNode {
  const a = useActivity(deliveries)
  return (
    <Section id={id} title="Activity" count={a.count} fixed={fixed}>
      <LinkLines deliveries={deliveries} subscriptions={subscriptions} />
    </Section>
  )
}

// A status line to the deliveries, one to the subscriptions and one to the events.
export function Activity(): ReactNode {
  const links = useLinks()
  return <ActivityView deliveries={links.deliveries} subscriptions={links.subscriptions} />
}

// Wide Activity.
export function ActivityWidget({ b }: { b: Board }): ReactNode {
  const { deliveries, subscriptions } = useLinks()
  const a = useActivity(deliveries)
  const instructions = instructionsBrief(b.instructions, b.instruction_use ?? [])
  return (
    <Widget id="patrol-activity" title="Activity" count={a.count} span={4} short>
      <LinkLines deliveries={deliveries} subscriptions={subscriptions}>
        <LinkLine
          to={pageRoute('instructions')}
          anchor={instructions.anchor}
          label="Instructions"
          note={instructions.note}
        />
        <LinkLine to={CRITTERS_ROUTE} label="Critters" note={members().length + ' roles'} />
      </LinkLines>
    </Widget>
  )
}
