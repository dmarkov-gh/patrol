import clsx from 'clsx'
import { Check, Copy, RotateCcw, Trash2, X } from 'lucide-react'
import { useCallback, useEffect, useState, type ReactNode } from 'react'

import {
  Actions,
  actMenu,
  Age,
  AgentList,
  asCall,
  Cmd,
  copyToClipboard,
  deliveryQuery,
  Dot,
  Empty,
  Fold,
  getDeliveryWindow,
  HeadChips,
  headBtn,
  headPressed,
  href,
  isUnbound,
  ListDetail,
  type ListDesk,
  members,
  Menu,
  MENU_BTN,
  MenuLabel,
  PageHead,
  pageLabel,
  pageRoute,
  PatrolRow,
  PICKED,
  PickHint,
  Reason,
  recordKey,
  RecordLink,
  recordHref,
  RecordPane,
  RecordPeek,
  ShowMore,
  Skeleton,
  StopBtn,
  ToneText,
  Until,
  useAnchor,
  useAnchorFlash,
  useCopied,
  useInListDetail,
  useListDesk,
  usePageClock,
  usePanel,
  usePick,
  usePickHref,
  usePickRow,
  useTick,
  useWindow,
  type Act,
  type Order,
  type ReadWindow,
} from '../../sdk'
import { Blocks } from './blocks'

import type { DeliveryCause, DeliveryPage, DeliveryRow, DeliveryStep, Tone } from '../../sdk'

const POLL_MS = 10000
const ALL = ''
const KINDS = ['message', 'question', 'reply', 'action', 'deep', 'proposal', 'instruction', 'step', 'run']
const STATES = ['queued', 'delivered', 'read', 'failed', 'cancelled', 'running']
const OPEN_STATES = ['queued', 'delivered']
const NO_ACTIONS = ['proposal', 'instruction']
const BAD_RESULTS = ['failed', 'blocked', 'lost', 'timeout', 'tokens', 'no answer', 'not started']

/** A message or reply to the user: it waits in Your move until the user reads it. */
export const isUserMessage = (kind: string) => kind === 'message' || kind === 'reply'

// A step or run row, read from `item_step` or `area_run`: it has no delivery actions, only Stop while it runs.
const isRun = (d: DeliveryRow) => d.source === 'step' || d.source === 'run'
const anchorOf = (d: DeliveryRow) => (isRun(d) ? d.source : 'delivery') + '-' + d.id

// The server's order of a delivery window: time, then source, then id, newest first.
export const deliveryOrder: Order<DeliveryRow> = {
  key: anchorOf,
  cursor: d => `${d.at}:${d.source ?? ''}:${d.id}`,
  newest: (a, b) => {
    if (a.at !== b.at) return b.at - a.at
    const [sa, sb] = [a.source ?? '', b.source ?? '']
    if (sa !== sb) return sa < sb ? 1 : -1
    return b.id - a.id
  },
}

const ANCHOR = /^(delivery|step|run)-(\d+)$/
const ANCHOR_TABLE: Record<string, string> = { delivery: 'delivery', step: 'item_step', run: 'area_run' }

function stateTone(d: DeliveryRow): Tone {
  if (isRun(d)) {
    if (d.state === 'running') return 'work'
    return BAD_RESULTS.includes(d.state) ? 'fail' : 'done'
  }
  if (d.stuck || d.state === 'failed') return 'fail'
  if (d.state === 'delivered') return 'work'
  return d.state === 'read' ? 'done' : 'idle'
}

const stepText = (s: DeliveryStep) => (s.attempts ? `${s.state} · attempt ${s.attempts}` : s.state)

const subscriptionTo = (id: number) => href(...pageRoute('subscriptions')) + '#subscription-' + id

export const deliveryTo = (id: number) => href(...pageRoute('deliveries')) + '#delivery-' + id

const eventTo = (seq: number) => href(...pageRoute('events')) + '#event-' + seq

/** Where a cause leads: its subscription, its command delivery, the step that sent it, else its event on Events. */
function causeTo(c: DeliveryCause): string {
  if (c.kind === 'subscription') return subscriptionTo(c.id)
  if (c.kind === 'step') return recordHref('item_step', c.id)
  if (c.kind === 'command') return deliveryTo(c.id)
  return eventTo(c.id)
}

// A command's cause is the delivery that carried it; a step's, its record.
function causeKind(c: DeliveryCause): string {
  if (c.kind === 'command') return 'delivery'
  return c.kind === 'step' ? 'item_step' : c.kind
}

// The face of a row's Cancel. In a desk its key shows while the row, a `group/pick`, has the focus, in a place kept for it.
export function cancelFace(desk?: boolean): { label: ReactNode; className?: string } {
  const cap = desk && recordKey('x')
  if (!cap) return { label: 'Cancel' }
  return {
    label: (
      <>
        <span className="invisible absolute left-2 inline-flex group-focus-within/pick:visible">{cap}</span>
        Cancel
      </>
    ),
    className: 'px-9',
  }
}

// The row's one button by state, and the rest of its actions, all in one list for the ⋯ menu to repeat.
function rowActions(d: DeliveryRow, desk?: boolean): Act[] {
  const id = d.id
  const open = OPEN_STATES.includes(d.state)
  const mine = !NO_ACTIONS.includes(d.kind)
  const toUser = d.recipient === 'user'
  const cancel: Act = { label: 'Cancel', icon: <X className="size-4" />, cmd: 'delivery-cancel', args: { id } }
  const remove: Act = {
    label: 'Delete',
    icon: <Trash2 className="size-4" />,
    cmd: 'delivery-delete',
    args: { id },
    tone: 'fail',
    confirm: 'Click again to delete',
  }
  const withButton = (a: Act, title: string): Act => {
    const call = asCall(a.cmd, a.args)
    const face = a.label === cancel.label ? cancelFace(desk) : { label: a.label }
    return { ...a, button: call && <Cmd {...call} {...face} track={false} icon={a.icon} title={title} /> }
  }
  if (d.state === 'failed')
    return [
      withButton(
        { label: 'Retry', icon: <RotateCcw className="size-3.5" />, cmd: 'delivery-retry', args: { id } },
        'Queue delivery ' + id + ' again',
      ),
      ...(mine && !toUser ? [cancel] : []),
      ...(mine ? [remove] : []),
    ]
  if (open && toUser) {
    if (!isUserMessage(d.kind) || d.conversation) return []
    return [
      withButton(
        { label: 'Read', icon: <Check className="size-3.5" />, cmd: 'delivery-read', args: { ids: [id] } },
        'Mark message ' + id + ' read',
      ),
    ]
  }
  if (open) return mine ? [withButton({ ...cancel, icon: <X className="size-3.5" /> }, 'End delivery ' + id)] : []
  return mine && d.conversation !== 'open' ? [remove] : []
}

const STOP_TEXT = { step: 'Stop the session? Its item waits for your Resume.', run: 'Stop the session?' }

// A read-only row's one action, Stop while its session runs, and the empty ⋯ slot.
function StopOnly({ d }: { d: DeliveryRow }) {
  return (
    <>
      {d.session && (
        <StopBtn
          stop={{
            cmd: 'session-stop',
            args: { name: d.session },
            title: 'Stop ' + d.session,
            confirm: STOP_TEXT[d.source === 'step' ? 'step' : 'run'],
          }}
          className="relative z-10"
        />
      )}
      <Menu items={[]} />
    </>
  )
}

// The row's log file: its last two segments in mono, the whole path in the tip and under Copy.
function LogPath({ path }: { path: string }) {
  const [copied, flash] = useCopied()
  const Icon = copied ? Check : Copy
  return (
    <div className="mt-1 flex min-w-0 items-center gap-1.5 font-mono text-meta text-mute">
      <span className="truncate" title={path}>
        {path.split('/').slice(-2).join('/')}
      </span>
      <button
        type="button"
        title={copied ? 'Copied' : 'Copy the log path'}
        aria-label={copied ? 'Copied' : 'Copy log path'}
        className="relative z-10 -mx-0.5 -my-1.5 grid size-6 flex-none cursor-pointer place-items-center rounded-md hover:bg-fg/10 hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
        onClick={() => void copyToClipboard(path, flash)}
      >
        <Icon className={clsx('size-3', copied && 'text-done')} />
      </button>
    </div>
  )
}

const CONVERSATION_TIPS: Record<string, string> = {
  open: 'The conversation waits for an answer or a close',
  answered: 'The conversation was answered',
  closed: 'The conversation was closed without an answer',
}

// A row's drawn actions, marked in a desk, whose Space menu has them already.
export function RowActs({ acts }: { acts: Act[] }) {
  const desk = useListDesk()
  const drawn = <Actions acts={acts} />
  if (!desk) return drawn
  return (
    <span data-row-acts="" className="contents">
      {drawn}
    </span>
  )
}

// A row beside the open record of a desk, its Cancel named while the row is the picked or focused one.
export function ShortRow({
  title,
  text,
  foot,
  cancels,
  picked,
}: {
  title: ReactNode
  text: ReactNode
  foot: ReactNode
  cancels: boolean
  picked: boolean
}) {
  return (
    <div className="flex flex-col gap-0.5 px-3 py-2">
      <div className="truncate text-12h font-medium">{title}</div>
      <div className="truncate text-12 text-mute">{text}</div>
      <div className="flex min-w-0 items-center gap-2 text-meta text-mute">
        {foot}
        {cancels && (
          <span
            className={clsx(
              'ml-auto flex-none items-center gap-1 rounded-md border border-line bg-panel px-1.5 text-fg',
              picked ? 'inline-flex' : 'hidden group-focus-within/pick:inline-flex',
            )}
          >
            {recordKey('x')} Cancel
          </span>
        )}
      </div>
    </div>
  )
}

function DeliveryLine({ d }: { d: DeliveryRow }) {
  const tone = stateTone(d)
  const read = isRun(d)
  const table = d.source === 'step' ? 'item_step' : 'area_run'
  const open = OPEN_STATES.includes(d.state)
  const inList = useInListDetail()
  const desk = useListDesk()
  const acts = read ? [] : rowActions(d, !!desk)
  const row = usePickRow(anchorOf(d), actMenu(acts))
  const picked = usePick(anchorOf(d))
  const to = usePickHref(anchorOf(d), recordHref(read ? table : 'delivery', d.id))
  const now = usePageClock()
  const text = <Blocks blocks={d.blocks} fallback={d.body} time={false} />
  const short = desk?.beside && (
    <ShortRow
      picked={picked}
      cancels={acts.some(a => a.cmd === 'delivery-cancel')}
      title={
        <>
          {d.sender} <span className="font-normal text-mute">→</span> {d.recipient}
          {d.channel && <span className="font-normal text-mute"> · {d.channel}</span>}
        </>
      }
      text={d.body}
      foot={
        <>
          <span className="truncate">
            <ToneText tone={tone}>{d.state}</ToneText>
            {d.held && <span title={d.held}> · waits for limit</span>}
          </span>
          <span className="flex-none font-mono">{read ? `${d.source} ${d.id}` : 'D' + d.id}</span>
        </>
      }
    />
  )
  const line = short || (
    <PatrolRow
      id={anchorOf(d)}
      className={inList ? 'border-t-0!' : undefined}
      nowrap
      lead={<Dot tone={tone} />}
      title={
        <>
          {d.sender} <span className="font-normal text-mute">→</span> {d.recipient}{' '}
          {d.channel && <span className="font-normal text-mute">· {d.channel}</span>}
        </>
      }
      right={
        <>
          <span className="text-meta leading-snug text-mute">
            {d.kind && `${d.kind} · `}
            <ToneText tone={tone}>{d.state}</ToneText>
            {d.state === 'queued' && (d.not_before ?? 0) > now && !isUnbound(d.not_before ?? 0) && (
              <>
                {' · due in '}
                <Until epoch={d.not_before ?? 0} />
              </>
            )}
            {d.conversation && (
              <span title={CONVERSATION_TIPS[d.conversation]}>
                {' · '}
                {d.conversation}
              </span>
            )}
            {d.held && (
              <span className="block" title={d.held}>
                waits for limit
              </span>
            )}
          </span>
          <div className="flex items-center gap-1.5">{read ? <StopOnly d={d} /> : <RowActs acts={acts} />}</div>
        </>
      }
    >
      <div className="text-12 break-words text-mute" title={d.body}>
        {desk ? <div className="line-clamp-2">{text}</div> : <Fold>{text}</Fold>}
      </div>
      {d.log && <LogPath path={d.log} />}
      <div className="mt-1 flex flex-wrap items-baseline gap-x-2.5 gap-y-0.5 font-mono text-meta text-mute">
        {!read && (
          <RecordLink
            kind="delivery"
            id={d.id}
            bare
            row
            href={to}
            card={<RecordPeek table="delivery" id={String(d.id)} />}
          />
        )}
        {d.history.map((s, i) => (
          <span key={i} className="flex gap-1">
            <span>{stepText(s)}</span>
            <Age epoch={s.at} className="text-faint" />
          </span>
        ))}
        {open && (
          <span className={clsx('tabular-nums', d.stuck ? 't-fail tone' : 'text-faint')}>
            {d.attempts}/{d.limit}
          </span>
        )}
        {read && (
          <RecordLink
            kind={d.source === 'step' ? 'step' : 'run'}
            id={d.id}
            bare
            row
            href={to}
            card={<RecordPeek table={table} id={String(d.id)} />}
          />
        )}
      </div>
      {(d.cause || d.reason) && (
        <div className="mt-1 flex flex-wrap items-baseline gap-x-2.5 text-meta text-mute">
          {d.cause && (
            <RecordLink kind={causeKind(d.cause)} id={d.cause.id} href={causeTo(d.cause)} note={d.cause.label} />
          )}
          {d.cause?.kind === 'event' && d.cause.subscription ? (
            <RecordLink kind="subscription" id={d.cause.subscription} href={subscriptionTo(d.cause.subscription)} />
          ) : null}
          {d.reason && (
            <span>
              {d.reason}
              {d.closed_by && ` · ${d.closed_by}`}
            </span>
          )}
        </div>
      )}
    </PatrolRow>
  )
  if (!inList) return line
  return (
    <div
      {...row}
      id={short ? anchorOf(d) : undefined}
      className={clsx('group/pick cursor-pointer border-t border-line first:border-t-0', picked && PICKED)}
    >
      {line}
    </div>
  )
}

// The rows of a list of messages to the user shown before `Show more N`.
export const MESSAGE_CAP = 5

// Who told whom what: each delivery with its kind, state, transitions, cause and actions; `more` ends the list.
export function DeliveryList({
  rows,
  empty = 'No open deliveries.',
  more,
}: {
  rows: DeliveryRow[]
  empty?: string
  more?: ReactNode
}) {
  if (!rows.length) return <Empty compact>{empty}</Empty>
  return (
    <>
      {rows.map(d => (
        <DeliveryLine key={anchorOf(d)} d={d} />
      ))}
      {more}
    </>
  )
}

// A polled answer: its error, nothing while loading, else the list.
export function DeliveriesBody({
  data,
  err,
  empty,
  more,
}: {
  data: DeliveryRow[] | null
  err: string
  empty?: string
  more?: ReactNode
}) {
  if (!data)
    return err ? (
      <div className="px-3 py-2">
        <Reason>{err}</Reason>
      </div>
    ) : null
  return <DeliveryList rows={data} empty={empty} more={more} />
}

// A filter menu: its name and the picked value on the button, one radio item per option.
export function FilterMenu({
  name,
  value,
  options,
  onPick,
}: {
  name: string
  value: string
  options: string[]
  onPick: (v: string) => void
}) {
  return (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'w-36')}
      trigger={<MenuLabel name={name} value={value || 'All'} />}
      items={[ALL, ...options].map(v => ({
        label: v || 'All',
        checked: value === v,
        radio: true,
        onSelect: () => onPick(v),
      }))}
    />
  )
}

const DETAIL_TABLE: Record<string, string> = { delivery: 'delivery', step: 'item_step', run: 'area_run' }

// The record a picked row's anchor (`delivery-N`, `step-N`, `run-N`) names.
function deliveryDetail(anchor: string, gone: boolean) {
  const m = /^(delivery|step|run)-(\d+)$/.exec(anchor)
  if (!m) return undefined
  return <RecordPane table={DETAIL_TABLE[m[1]]} id={m[2]} gone={gone} aside={<PickHint />} />
}

// Flashes the anchored row; without a drawn record column an anchor outside the list opens its record route.
function DeliveriesAnchor({
  ready,
  table,
  linked,
  missed,
}: {
  ready: boolean
  table?: string
  linked: number
  missed: boolean
}) {
  const active = useInListDetail()
  useAnchorFlash(undefined, ready, active)
  useEffect(() => {
    if (table && missed && !active) location.replace(recordHref(table, linked))
  }, [table, linked, missed, active])
  return null
}

const num = (n: number, word: string, tone?: Tone) =>
  n > 0 && (tone ? <span className={clsx('t-' + tone, 'tone tabular-nums')}>{`${n} ${word}`}</span> : `${n} ${word}`)

// The Deliveries page of bus: the open deliveries, item steps and area runs and, with Settled on, those that ended in the
// last day; `member` narrows them to that member from the start. With `desk` the list Patrol's desk draws in its record.
export function DeliveriesPage({ member = '', desk }: { member?: string; desk?: ListDesk }) {
  const panel = usePanel()
  const [who, setWho] = useState(member)
  const [kind, setKind] = useState(ALL)
  const [state, setState] = useState(ALL)
  const [settled, setSettled] = useState(false)
  const key = deliveryQuery({ member: who, kind, state, settled, runs: true })
  const read = useCallback<ReadWindow<DeliveryRow, DeliveryPage>>(
    (before, signal) => getDeliveryWindow({ member: who, kind, state, settled, runs: true }, before, signal),
    [who, kind, state, settled],
  )
  const anchor = useAnchor()
  const link = ANCHOR.exec(anchor)
  const win = useWindow<DeliveryRow, DeliveryPage>({
    scope: key,
    stamp: useTick(POLL_MS),
    read,
    order: deliveryOrder,
    want: link ? d => anchorOf(d) === anchor : undefined,
  })
  const table = link ? ANCHOR_TABLE[link[1]] : undefined
  const linked = Number(link?.[2])
  const anchorProps = { ready: !!win.first && win.ready && !win.missed, table, linked, missed: win.missed }
  const counts = win.first?.counts
  const loaded = !!win.first
  const roles = [...new Set([...members().map(m => m.role), ...(member ? [member] : [])])].sort()
  const filters = (
    <>
      <Menu
        title="Member"
        labelled
        align="start"
        triggerClass={clsx(MENU_BTN, 'w-40')}
        trigger={<MenuLabel name="Member" value={who || 'All'} />}
        items={[]}
        panel={close => (
          <AgentList
            items={['', ...roles]}
            picked={who}
            onPick={a => {
              setWho(a === who ? '' : a)
              close()
            }}
          />
        )}
      />
      <FilterMenu name="Kind" value={kind} options={KINDS} onPick={setKind} />
      <FilterMenu name="State" value={state} options={STATES} onPick={setState} />
      <button
        type="button"
        aria-pressed={settled}
        onClick={() => setSettled(!settled)}
        title="Also the deliveries that ended in the last day"
        className={clsx(headBtn, headPressed)}
      >
        Settled
      </button>
    </>
  )
  const body = (
    <>
      <DeliveriesAnchor {...anchorProps} />
      <div className={clsx('flex flex-col', !panel && !desk && 'card overflow-hidden')}>
        <DeliveriesBody
          data={loaded ? win.entries : null}
          err={win.err}
          empty="No delivery matches."
          more={<ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />}
        />
      </div>
    </>
  )
  const drawn = loaded || !!win.err
  if (desk)
    return (
      <>
        <div className="flex flex-none items-start gap-2 px-3 pb-2">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">{filters}</div>
          {desk.end}
        </div>
        <ListDetail detail={deliveryDetail} desk={desk} route={pageRoute('deliveries', ...(member ? [member] : []))}>
          {drawn ? body : <Skeleton />}
        </ListDetail>
      </>
    )
  return (
    <div id="patrol-deliveries" className="flex min-w-0 flex-col">
      <PageHead
        title={pageLabel('deliveries')}
        meta={
          counts ? (
            <HeadChips
              items={[
                num(counts.stuck, 'stuck', 'fail'),
                num(counts.failed, 'failed', 'fail'),
                num(counts.retrying, 'retrying'),
                `${counts.open} open`,
                settled && `${counts.settled} settled in 1d`,
              ]}
            />
          ) : undefined
        }
      />
      <div className="flex min-w-0 flex-col gap-3">
        <div data-sub-block="Filters" className="flex min-w-0 flex-wrap items-center gap-2">
          {filters}
        </div>
        {drawn ? <ListDetail detail={deliveryDetail}>{body}</ListDetail> : <Skeleton />}
      </div>
    </div>
  )
}
