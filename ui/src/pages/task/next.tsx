import type { KeyboardEvent } from 'react'

import clsx from 'clsx'
import { Check, CheckCheck, Square, Stamp, X } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import { keyHintsOn } from '../../app/hooks'
import { unavailable, whyOff } from '../../app/key-echo'
import { useBefore } from '../../lib/before'
import { usePanel } from '../../lib/route'
import { useBoard, usePersistent } from '../../lib/store'
import { Cmd } from '../../ui/cmd'
import { useRecordRow } from '../../ui/desk-keys'
import { Kbd } from '../../ui/marks'
import { Empty, Section } from '../../ui/section'
import { partLabel } from './part-route'

import type { TaskItem, TaskRow } from '../../api/web'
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

const KEYS: Partial<Record<string, Closing>> = { KeyG: 'done', KeyH: 'dropped' }

const openRow = '[data-next-open]'

const cap = (key: string) => (
  <span aria-hidden className="inline-flex">
    <Kbd>{key}</Kbd>
  </span>
)

// In Bridge `g` presses Done and `h` Drop of the open Next item that holds the focus; a held key presses once.
function pressKey(e: KeyboardEvent) {
  const state = KEYS[e.code]
  if (!state || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || !(e.target instanceof Element)) return
  const button = e.target.closest(openRow)?.querySelector<HTMLElement>(`[data-close="${state}"] button`)
  if (!button) return
  e.preventDefault()
  e.stopPropagation()
  if (e.repeat) return
  if (button.getAttribute('aria-disabled') === 'true') unavailable(whyOff(button))
  else button.click()
}

// Moves the focus off a Next item just closed: to the next open one, else the one before, else the desk's record or
// the block's head.
function leave(ul: HTMLElement | null, id: number) {
  const li = document.activeElement?.closest<HTMLElement>(openRow)
  if (!ul || !li || !ul.contains(li) || li.dataset.nextOpen !== String(id)) return
  const rows = [...ul.querySelectorAll<HTMLElement>(openRow)]
  const at = rows.indexOf(li)
  const free = (row: HTMLElement) => row !== li && !row.dataset.closing
  const to = rows.slice(at).find(free) ?? rows.slice(0, at).findLast(free)
  if (to) return (to.matches('[data-record-row]') ? to : to.querySelector('button'))?.focus()
  const root = ul.closest<HTMLElement>('[data-desk-detail]')
  ;(root ?? ul.closest('[data-block-root]')?.querySelector<HTMLElement>('[data-block-head]'))?.focus()
}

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
  const [armed, setArmed] = useState<'done' | 'fail'>() // the tone of the button that waits
  const waits = waitsOf(it, parts)
  const rollout = it.kind === 'rollout'
  const text = textOf(it)
  const common = {
    args: { task: taskKey, id: it.id, ...(rollout && { confirmed: true }) },
    track: false,
    inert: !canEdit || !!closing,
    confirm: rollout ? CHECKED : undefined,
  }
  const armsIn = (tone: 'done' | 'fail') => {
    if (!rollout) return undefined
    return (on: boolean) =>
      setArmed(was => {
        if (on) return tone
        return was === tone ? undefined : was
      })
  }
  const tip = (ready: string) => {
    if (closing) return 'Closing'
    return canEdit ? ready : HELD
  }
  const doneIcon = armed || closing === 'done' ? <Check className="size-3.5" /> : <Square className="size-3.5" />
  const mark = useRecordRow()
  const keys = !usePanel() && keyHintsOn()
  return (
    <li {...mark} data-next-open={it.id} data-closing={closing} className="flex flex-col gap-0.5 px-3 py-1.5">
      <div className="flex items-start gap-2">
        <span data-close="done" className="contents">
          <Cmd
            {...common}
            armed={showArmed}
            cmd={CMD.done}
            inert={common.inert || !!waits}
            icon={doneIcon}
            cue={keys && cap('g')}
            ariaLabel={`Done: ${text}`}
            title={tip(waits ? `Waits for ${waits}` : 'Mark it done')}
            tone="done"
            onArm={armsIn('done')}
            onDone={ok => ok && onClosing('done')}
          />
        </span>
        <span className="flex-none pt-1 text-12 text-faint tabular-nums">#{it.id}</span>
        <span
          className={clsx(
            'min-w-0 flex-1 pt-1 text-body leading-snug break-words',
            closing && 'text-mute',
            closing === 'done' && 'line-through',
          )}
        >
          {text}
        </span>
        <span data-close="dropped" className="contents">
          <Cmd
            {...common}
            cmd={CMD.dropped}
            icon={<X className="size-3.5" />}
            cue={keys && cap('h')}
            ariaLabel={`Drop: ${text}`}
            title={tip('Drop it: it no longer applies')}
            tone="fail"
            onArm={armsIn('fail')}
            onDone={ok => ok && onClosing('dropped')}
          />
        </span>
      </div>
      {waits && <div className="pl-10 text-12 text-mute">waits for {waits}</div>}
      {rollout && (
        <div className="pl-10 text-12 text-mute">
          patrol checks it · {where(it)}
          {armed && <span className={`t-${armed} tone`}> · press again to close it by hand</span>}
        </div>
      )}
    </li>
  )
}

export function ClosedItem({ it }: { it: TaskItem }) {
  return (
    <li className="flex items-start gap-2 px-3 py-1.5 text-body text-mute">
      {it.state === 'done' ? <Check className="mt-0.5 size-3.5" /> : <X className="mt-0.5 size-3.5" />}
      <span className="flex-none text-12 text-faint tabular-nums">#{it.id}</span>
      <span className="min-w-0 flex-1 break-words">{textOf(it)}</span>
      <span className="flex-none text-12 whitespace-nowrap text-faint">
        {it.state} · by {who(it.closed_by)}
      </span>
    </li>
  )
}

type Pending = { state: Closing; from?: number; n: number }

// What the open Next items of a done task hold: its Release, or patrol's purge of a task closed in Jira.
function HeldRelease({ t, n }: { t: TaskRow; n: number }) {
  const left = n === 1 ? '1 open Next item' : `${n} open Next items`
  return (
    <div className="flex flex-col gap-1.5 border-t border-line px-3 py-2.5 text-12 text-mute">
      {t.closed ? (
        <p>Closed in Jira · {left} left. patrol removes the card and its Next items after the last one closes.</p>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <Cmd
            cmd="release"
            args={{ task: t.key }}
            icon={<Stamp className="size-3.5" />}
            label="Release"
            title={`Release waits for ${left}`}
            tone="done"
            inert
          />
          <span aria-hidden>waits for {left}</span>
        </div>
      )}
      <p>
        Move put-off work to a new task, research or the epic card before you tick it
        {!t.closed && ': Release removes the card with its Next items'}. Unsure about one? Ask the planner in the task’s
        composer.
      </p>
    </div>
  )
}

// The task's Next checklist: tick or drop an open item; patrol closes a rollout item itself, so closing one by hand
// asks twice. A sent close shows as closing until the item leaves `items`' open list, its board entry fails or WAIT_MS passes.
export function NextBlock({
  t,
  taskKey,
  items,
  parts = [],
  canEdit,
  onChanged,
  showClosed,
}: {
  t?: TaskRow
  taskKey: string
  items: TaskItem[]
  parts?: ItemView[]
  canEdit: boolean
  onChanged?: () => void
  showClosed?: boolean
}) {
  const [shown, setShown] = usePersistent('next:closed', !!showClosed)
  const [pending, setPending] = useState<Record<number, Pending>>({})
  const [kept, setKept] = useState<string>()
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>())
  const flew = useRef(new Set<number>())
  const reloaded = useRef(new Set<number>())
  const seq = useRef(0)
  const list = useRef<HTMLUListElement>(null)
  const panel = usePanel()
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
  const held = open.length > 0 && !!t?.hold?.some(why => why.startsWith('Next item #'))
  // A block once held stays fixed: Section swaps its head with `fixed`, which would lose the focus on the last close.
  if (held && kept !== taskKey) setKept(taskKey)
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
    if (!panel) leave(list.current, id)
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
      fixed={held || kept === taskKey}
      flush
    >
      {!canEdit && open.length > 0 && (
        <p className="px-3 pt-2 text-12 text-mute">Planner is working · the Next items unlock when its turn ends</p>
      )}
      {rows.length > 0 ? (
        <ul
          ref={list}
          className="flex flex-col py-1"
          onKeyDownCapture={panel ? undefined : pressKey}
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
      {t && held && <HeldRelease t={t} n={open.length} />}
    </Section>
  )
}
