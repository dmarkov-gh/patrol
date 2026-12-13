import clsx from 'clsx'
import { Check, CheckCheck, Square, X } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import { useBefore } from '../../lib/before'
import { useBoard, usePersistent } from '../../lib/store'
import { Cmd } from '../../ui/cmd'
import { Empty, Section } from '../../ui/section'
import { partLabel } from './part-route'

import type { TaskItem } from '../../api/web'
import type { ItemView } from '../../lib/cards'

const HELD = 'The planner or the research chat holds the task: the Next items unlock when its turn ends'
const CHECKED = 'patrol checks this Next item itself. Close it by hand?'

const WHO: Record<string, string> = { user: 'you', patrol: 'patrol' }

const who = (by?: string) => WHO[by ?? ''] ?? by ?? ''

const textOf = (it: TaskItem) => it.text || [it.env, it.service].filter(Boolean).join(' ')

const where = (it: TaskItem) => [it.env, it.service, it.part && `(${it.part})`].filter(Boolean).join(' ')

type Closing = 'done' | 'dropped'

const CMD: Record<Closing, 'task-item-done' | 'task-item-drop'> = { done: 'task-item-done', dropped: 'task-item-drop' }
const WAIT_MS = 10000
const POLL_MS = 1000

const waitsOf = (it: TaskItem, parts: ItemView[]) =>
  [
    ...(it.waits_parts ?? []).map(id => {
      const p = parts.find(x => x.id === id)
      return p ? partLabel(p) : `part #${id}`
    }),
    ...(it.waits_items ?? []).map(n => `Next #${n}`),
  ].join(', ')

// `showArmed` draws a rollout item's confirm armed without a click: the UI kit.
export function OpenItem({
  taskKey,
  it,
  canEdit,
  parts = [],
  closing: closingNow,
  showArmed,
  onClosing,
}: {
  taskKey: string
  it: TaskItem
  canEdit: boolean
  parts?: ItemView[]
  closing?: Closing
  showArmed?: boolean
  onClosing: (state: Closing) => void
}) {
  const closing = useBefore() ? undefined : closingNow
  const [armed, setArmed] = useState(false)
  const waits = waitsOf(it, parts)
  const rollout = it.kind === 'rollout'
  const text = textOf(it)
  const common = {
    args: { task: taskKey, id: it.id, ...(rollout && { confirmed: true }) },
    track: false,
    inert: !canEdit || !!closing,
    confirm: rollout ? CHECKED : undefined,
    onArm: rollout ? setArmed : undefined,
  }
  const tip = (ready: string) => {
    if (closing) return 'Closing'
    return canEdit ? ready : HELD
  }
  const doneIcon = armed || closing === 'done' ? <Check className="size-3.5" /> : <Square className="size-3.5" />
  return (
    <li className="flex flex-col gap-0.5 px-3 py-1.5">
      <div className="flex items-start gap-2">
        <Cmd
          {...common}
          armed={showArmed}
          cmd={CMD.done}
          inert={common.inert || !!waits}
          icon={doneIcon}
          ariaLabel={`Done: ${text}`}
          title={tip(waits ? `Waits for ${waits}` : 'Mark it done')}
          tone="done"
          onDone={ok => ok && onClosing('done')}
        />
        <span className="flex-none pt-1 text-[12px] text-faint tabular-nums">#{it.id}</span>
        <span
          className={clsx(
            'min-w-0 flex-1 pt-1 text-[13px] leading-snug break-words',
            closing && 'text-mute',
            closing === 'done' && 'line-through',
          )}
        >
          {text}
        </span>
        <Cmd
          {...common}
          cmd={CMD.dropped}
          icon={<X className="size-3.5" />}
          ariaLabel={`Drop: ${text}`}
          title={tip('Drop it: it no longer applies')}
          tone="fail"
          onDone={ok => ok && onClosing('dropped')}
        />
      </div>
      {waits && <div className="pl-10 text-[12px] text-mute">waits for {waits}</div>}
      {rollout && (
        <div className="pl-10 text-[12px] text-mute">
          patrol checks it · {where(it)}
          {armed && <span className="t-you tone"> · press again to close it by hand</span>}
        </div>
      )}
    </li>
  )
}

export function ClosedItem({ it }: { it: TaskItem }) {
  return (
    <li className="flex items-start gap-2 px-3 py-1.5 text-[13px] text-mute">
      {it.state === 'done' ? <Check className="mt-0.5 size-3.5" /> : <X className="mt-0.5 size-3.5" />}
      <span className="flex-none text-[12px] text-faint tabular-nums">#{it.id}</span>
      <span className="min-w-0 flex-1 break-words">{textOf(it)}</span>
      <span className="flex-none text-[12px] whitespace-nowrap text-faint">
        {it.state} · by {who(it.closed_by)}
      </span>
    </li>
  )
}

type Pending = { state: Closing; from?: number; n: number }

// The task's Next checklist: tick or drop an open item; patrol closes a rollout item itself, so closing one by hand
// asks twice. A sent close shows as closing until the item leaves `items`' open list, its board entry fails or WAIT_MS passes.
export function NextBlock({
  taskKey,
  items,
  parts = [],
  canEdit,
  onChanged,
  showClosed,
}: {
  taskKey: string
  items: TaskItem[]
  parts?: ItemView[]
  canEdit: boolean
  onChanged?: () => void
  showClosed?: boolean
}) {
  const [shown, setShown] = usePersistent('next:closed', !!showClosed)
  const [pending, setPending] = useState<Record<number, Pending>>({})
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>())
  const flew = useRef(new Set<number>())
  const reloaded = useRef(new Set<number>())
  const seq = useRef(0)
  const atClick = useRef<Partial<Record<Closing, number>>>({})
  const commands = useBoard()?.commands
  const entryOf = (state: Closing) => commands?.find(c => c.cmd === CMD[state] && (c.target ?? '') === taskKey)
  const done = entryOf('done')
  const dropped = entryOf('dropped')
  const changed = useEffectEvent(() => onChanged?.())

  useEffect(() => {
    const live = timers.current
    return () => live.forEach(clearTimeout)
  }, [])

  const open = items.filter(i => i.state === 'open')
  const entry = (p: Pending) => (p.state === 'done' ? done : dropped)
  const closingOf = (id: number): Closing | undefined => {
    const p = pending[id]
    const e = p && entry(p)
    return p && !(e?.state === 'failed' && e.ts !== p.from) ? p.state : undefined
  }
  const waiting = open.some(i => closingOf(i.id))
  const doneState = done?.state
  const droppedState = dropped?.state

  // A finished command leaves `commands` (the board lists only queued, running and failed ones): one seen flying and
  // now gone has run, so the detail reloads; a missed frame falls to the interval below.
  useEffect(() => {
    for (const p of Object.values(pending)) {
      const s = p.state === 'done' ? doneState : droppedState
      if (s === 'queued' || s === 'running') flew.current.add(p.n)
      else if (flew.current.has(p.n) && !reloaded.current.has(p.n)) {
        reloaded.current.add(p.n)
        changed()
      }
    }
  }, [pending, doneState, droppedState])

  useEffect(() => {
    if (!waiting) return
    const t = setInterval(changed, POLL_MS)
    return () => clearInterval(t)
  }, [waiting])

  const onClosing = (id: number, state: Closing) => {
    const n = ++seq.current
    setPending(c => ({ ...c, [id]: { state, from: atClick.current[state], n } }))
    onChanged?.()
    const t = setTimeout(() => {
      timers.current.delete(t)
      setPending(c => {
        if (c[id]?.n !== n) return c
        const { [id]: _, ...rest } = c
        return rest
      })
    }, WAIT_MS)
    timers.current.add(t)
  }

  if (!items.length) return null
  const closed = items.length - open.length
  const label = shown ? 'Hide closed' : 'Show closed'
  const toggle = closed > 0 && (
    <button
      type="button"
      aria-pressed={shown}
      aria-label={label}
      title={label}
      onClick={() => setShown(!shown)}
      className="flex size-6 cursor-pointer items-center justify-center rounded border border-line bg-panel text-mute hover:bg-hover aria-pressed:bg-hover aria-pressed:text-fg"
    >
      <CheckCheck className="size-3.5" />
    </button>
  )
  const rows = shown ? items : open
  return (
    <Section
      id="t-next"
      title="Next"
      count={open.length ? `${open.length} open` : 'all closed'}
      right={toggle || undefined}
      flush
    >
      {!canEdit && open.length > 0 && (
        <p className="px-3 pt-2 text-[12px] text-mute">Planner is working · the Next items unlock when its turn ends</p>
      )}
      {rows.length > 0 ? (
        <ul
          className="flex flex-col py-1"
          onClickCapture={() => {
            atClick.current = { done: done?.ts, dropped: dropped?.ts }
          }}
        >
          {rows.map(it =>
            it.state === 'open' ? (
              <OpenItem
                key={it.id}
                taskKey={taskKey}
                it={it}
                canEdit={canEdit}
                parts={parts}
                closing={closingOf(it.id)}
                onClosing={state => onClosing(it.id, state)}
              />
            ) : (
              <ClosedItem key={it.id} it={it} />
            ),
          )}
        </ul>
      ) : (
        <Empty compact>{closed} closed hidden</Empty>
      )}
    </Section>
  )
}
