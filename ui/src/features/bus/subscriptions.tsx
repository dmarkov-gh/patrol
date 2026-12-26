import clsx from 'clsx'
import { RotateCcw, X } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import {
  actMenu,
  Age,
  Cmd,
  Dot,
  Empty,
  Fields,
  getSubscriptionWindow,
  HeadChips,
  ListDetail,
  PageHead,
  pageLabel,
  pageRoute,
  PatrolRow,
  PICKED,
  PickHint,
  Reason,
  RecordLink,
  recordHref,
  RecordPane,
  ShowMore,
  Skeleton,
  Tag,
  ToneText,
  useAnchor,
  useAnchorFlash,
  useListDesk,
  usePanel,
  usePick,
  usePickRow,
  useTick,
  useWindow,
  type Act,
  type Field,
  type ListDesk,
  type Order,
} from '../../sdk'
import { cancelFace, RowActs, ShortRow } from './deliveries'

import type { SubscriptionRow, Tone } from '../../sdk'

const POLL_MS = 10000

// The server's order of a subscription window: newest id first.
export const subscriptionOrder: Order<SubscriptionRow> = {
  key: s => 'subscription-' + s.id,
  cursor: s => `${s.id}:subscription:${s.id}`,
  newest: (a, b) => b.id - a.id,
}

const ANCHOR = /^subscription-(\d+)$/

function stateTone(s: SubscriptionRow): Tone {
  if (s.state === 'failed') return 'fail'
  return s.state === 'fired' ? 'done' : 'idle'
}

// Every field of the subscription, then the deliveries it made, each with links to the delivery and its event.
function SubscriptionDetail({ s }: { s: SubscriptionRow }) {
  const t = (key: string, value?: number): Field => ({ key, value: value || null, time: true })
  const fields: Field[] = [
    { key: 'subscriber', value: s.subscriber },
    { key: 'kind', value: s.kind },
    { key: 'item', value: s.item },
    { key: 'task', value: s.task },
    { key: 'match', value: s.match },
    { key: 'delay', value: s.delay },
    t('at', s.at),
    t('due', s.due),
    t('expires_at', s.expires_at),
    { key: 'standing', value: s.standing },
    { key: 'fixed', value: s.fixed },
    { key: 'state', value: s.state },
    { key: 'reason', value: s.reason },
    t('created', s.created),
    t('closed_at', s.closed_at),
    { key: 'fired_count', value: s.fired_count },
    t('last_fired_at', s.last_fired_at),
    { key: 'failures', value: s.failures },
    { key: 'text', value: s.text },
  ]
  const firings = s.firings ?? []
  const capped = firings.length > 0 && s.fired_count > firings.length
  let head = `Firings, ${firings.length}`
  if (!firings.length) head = 'No firings'
  else if (capped) head = `Firings, newest ${firings.length} of ${s.fired_count}`
  return (
    <div className="mt-1 mb-1 flex flex-col gap-2 text-meta text-mute">
      <Fields id={'subscription-' + s.id + ':fields'} fields={fields} />
      <div>
        {capped ? (
          <a
            href={recordHref('subscription', s.id)}
            onClick={e => e.stopPropagation()}
            className="relative z-10 text-accent hover:underline"
          >
            {head}
          </a>
        ) : (
          <div className="text-faint">{head}</div>
        )}
        {firings.map(f => (
          <div key={f.delivery} className="flex flex-wrap items-baseline gap-x-2.5">
            <Age epoch={f.at} className="text-faint" />
            <span>{f.state}</span>
            <RecordLink kind="delivery" id={f.delivery} href={recordHref('delivery', f.delivery)} />
            {f.event && (
              <RecordLink kind="event" id={f.event.id} href={recordHref('event', f.event.id)} note={f.event.label} />
            )}
          </div>
        ))}
      </div>
    </div>
  )
}

function rowActions(s: SubscriptionRow, desk: boolean): Act[] {
  const id = String(s.id)
  const failed = s.state === 'failed'
  const cancel = !s.fixed && (s.state === 'open' || failed)
  const cancelCmd = { cmd: 'subscription-cancel' as const, args: { id: s.id } }
  const acts: (Act | false)[] = [
    s.state === 'open' &&
      cancel && {
        label: 'Cancel',
        icon: <X className="size-4" />,
        ...cancelCmd,
        button: (
          <Cmd
            {...cancelCmd}
            {...cancelFace(desk)}
            track={false}
            icon={<X className="size-3.5" />}
            title={'End subscription ' + id}
          />
        ),
      },
    failed && {
      label: 'Retry',
      icon: <RotateCcw className="size-4" />,
      cmd: 'subscription-retry',
      args: { id: s.id },
      button: (
        <Cmd
          cmd="subscription-retry"
          args={{ id: s.id }}
          track={false}
          label="Retry"
          icon={<RotateCcw className="size-3.5" />}
          title={'Reopen subscription ' + id}
        />
      ),
    },
    failed && cancel && { label: 'Cancel', icon: <X className="size-4" />, ...cancelCmd, tone: 'fail' as const },
  ]
  return acts.filter(a => !!a)
}

function SubscriptionLine({ s }: { s: SubscriptionRow }) {
  const [more, setMore] = useState(false)
  const anchor = 'subscription-' + s.id
  const tone = stateTone(s)
  const failed = s.state === 'failed'
  const desk = useListDesk()
  const acts = rowActions(s, !!desk)
  const row = usePickRow(anchor, actMenu(acts))
  const picked = usePick(anchor)
  const short = desk?.beside && (
    <ShortRow
      picked={picked}
      cancels={acts.some(a => a.cmd === 'subscription-cancel')}
      title={s.subscriber}
      text={<span className="font-mono">{s.filter || 'any event'}</span>}
      foot={
        <span className="truncate">
          <ToneText tone={tone}>{s.state}</ToneText> · fired {s.fired_count}
        </span>
      }
    />
  )
  const line = short || (
    <PatrolRow
      id={anchor}
      className={desk ? 'border-t-0!' : undefined}
      nowrap
      lead={<Dot tone={tone} />}
      title={
        <>
          {s.subscriber}
          {s.standing && <span className="font-normal text-mute"> · standing</span>}
          {s.fixed && <span className="font-normal text-mute"> · fixed</span>}
        </>
      }
      right={
        <>
          <span className="text-meta leading-snug">
            <ToneText tone={tone}>{s.state}</ToneText>
          </span>
          <div className="flex items-center gap-1.5">
            <RowActs acts={acts} />
          </div>
        </>
      }
    >
      <div className="font-mono text-12 break-words text-fg" title={s.filter}>
        {s.filter || 'any event'}
      </div>
      {s.text && (
        <div className="mt-0.5 line-clamp-2 text-12 break-words text-mute" title={s.text}>
          {s.text}
        </div>
      )}
      <div className="mt-1 flex flex-wrap items-baseline gap-x-2.5 gap-y-0.5 text-meta text-mute">
        <span className="tabular-nums">fired {s.fired_count}</span>
        {s.last_fired_at ? <Age epoch={s.last_fired_at} className="text-faint" /> : null}
        {s.failures > 0 && <span className="t-fail tone tabular-nums">{s.failures} failures</span>}
        <span className="text-faint">
          created <Age epoch={s.created} />
        </span>
        {!desk && (
          <button
            type="button"
            aria-expanded={more}
            onClick={() => setMore(!more)}
            className="relative z-10 cursor-pointer text-accent hover:underline"
          >
            {more ? 'Hide' : 'Details'}
          </button>
        )}
      </div>
      {s.state !== 'open' && s.reason && (
        <div className="mt-1 flex flex-wrap items-baseline gap-x-2.5 text-meta text-mute">
          <Tag tone={failed ? 'fail' : undefined}>{s.reason}</Tag>
          {s.closed_at ? <Age epoch={s.closed_at} className="text-faint" /> : null}
        </div>
      )}
      {more && !desk && <SubscriptionDetail s={s} />}
    </PatrolRow>
  )
  if (!desk) return line
  return (
    <div
      {...row}
      id={short ? anchor : undefined}
      className={clsx('group/pick cursor-pointer border-t border-line first:border-t-0', picked && PICKED)}
    >
      {line}
    </div>
  )
}

// The subscriptions with their owner, filter, deliveries, failures and the reason a closed one ended.
export function SubscriptionList({ rows, more }: { rows: SubscriptionRow[]; more?: ReactNode }) {
  if (!rows.length) return <Empty compact>No subscriptions.</Empty>
  return (
    <>
      {rows.map(s => (
        <SubscriptionLine key={s.id} s={s} />
      ))}
      {more}
    </>
  )
}

// The record a picked row's anchor names.
function subscriptionDetail(anchor: string, gone: boolean) {
  const id = ANCHOR.exec(anchor)?.[1]
  return id ? <RecordPane table="subscription" id={id} gone={gone} aside={<PickHint />} /> : undefined
}

// The Subscriptions page of bus: the open and failed subscriptions and those closed in the last day. With `desk` the
// list Patrol's desk draws in its record.
export function SubscriptionsPage({ desk }: { desk?: ListDesk }) {
  const panel = usePanel()
  const anchor = useAnchor()
  const link = Number(ANCHOR.exec(anchor)?.[1] ?? 0)
  const win = useWindow({
    scope: 'subscriptions',
    stamp: useTick(POLL_MS),
    read: getSubscriptionWindow,
    order: subscriptionOrder,
    want: link ? s => s.id === link : undefined,
    beyond: link ? s => s.id < link : undefined,
  })
  const loaded = !!win.first
  const inDesk = !!desk
  useAnchorFlash(undefined, loaded && win.ready && !win.missed, inDesk)
  useEffect(() => {
    if (link && win.missed && !inDesk) location.replace(recordHref('subscription', link))
  }, [link, win.missed, inDesk])
  const counts = win.first?.counts
  const drawn = loaded || !!win.err
  const body = loaded ? (
    <SubscriptionList rows={win.entries} more={<ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />} />
  ) : (
    <div className="px-3 py-2">
      <Reason>{win.err}</Reason>
    </div>
  )
  if (desk)
    return (
      <>
        <div className="flex flex-none justify-end px-3 pb-2">{desk.end}</div>
        <ListDetail detail={subscriptionDetail} desk={desk} route={pageRoute('subscriptions')}>
          {drawn ? <div className="flex flex-col">{body}</div> : <Skeleton />}
        </ListDetail>
      </>
    )
  return (
    <div id="patrol-subscriptions" className="flex min-w-0 flex-col">
      <PageHead
        title={pageLabel('subscriptions')}
        meta={
          counts ? (
            <HeadChips
              items={[
                counts.failed > 0 && (
                  <span key="failed" className="t-fail tone tabular-nums">
                    {counts.failed} failed
                  </span>
                ),
                `${counts.open} open`,
                `${counts.closed} closed in 1d`,
              ]}
            />
          ) : undefined
        }
      />
      <div className="flex min-w-0 flex-col gap-3">
        {drawn ? (
          <div data-sub-block="Subscriptions" className={clsx('flex flex-col', !panel && 'card overflow-hidden')}>
            {body}
          </div>
        ) : (
          <Skeleton />
        )}
      </div>
    </div>
  )
}
