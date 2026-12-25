import type { FocusEvent, KeyboardEvent as KeyEvent, PointerEvent as PointerEv, ReactNode } from 'react'

import clsx from 'clsx'
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  ExternalLink,
  FoldVertical,
  Pencil,
  Pin,
  PinOff,
  RefreshCw,
  Scaling,
  Trash2,
} from 'lucide-react'
import { Reorder, useDragControls } from 'motion/react'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'

import {
  Actions,
  asCall,
  Cmd,
  edge,
  Empty,
  FOCUSABLE,
  nearest,
  OpenLink,
  Peek,
  run,
  runNamed,
  Section,
  ServerCmd,
  Widget,
  useBoard,
  usePanel,
  useRecordRow,
  useTextScale,
  type Act,
  type CardMode,
} from '../../sdk'
import {
  buttonsOf,
  offOf,
  PIN_PAGES,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  restParts,
  sizeName,
  sizesOf,
  spanOf,
} from './board'
import { bareName, bareOf, PinFace, PinPeek, ringedOf } from './body'
import { PinBoundary } from './boundary'

import type { DeskAct, PinAction } from '../../sdk'
import type { PinFold, PinPage, PinPlace, PinView } from './board'

const pageLabel = (page: PinPage) => PIN_PAGES.find(p => p.id === page)?.label ?? page

const PINS_EMPTY = 'Nothing pinned yet. Pin a widget from a feature or member page.'
const ONE_SIZE = 'One size'
export const UNPIN = 'Unpin from Patrol'
const REMOVE = 'Remove from Patrol'
const PLACES = [
  ['top', 'Top'],
  ['bottom', 'Bottom'],
] as const
const FOLDS = [
  ['folds', 'Folds'],
  ['static', 'Static'],
] as const
const OPEN_PAGE = 'Open its page'

const BTN =
  'flex size-6 flex-none items-center justify-center rounded-md text-mute enabled:cursor-pointer enabled:hover:bg-hover enabled:hover:text-fg disabled:opacity-40'

// Edit-mode targets, 24px at least: an icon, a size, a segment's text.
const ICON = 'size-6! justify-center gap-0 px-0!'
const TEXT = 'h-6! px-2! text-meta!'

const COL = { 1: 'col-span-1', 2: 'col-span-2', 3: 'col-span-3', 4: 'col-span-4' }
const ROW = { 1: 'row-span-1', 2: 'row-span-2' }
const GRID = { 6: 'grid-cols-6' }

// `order` with its visible ids taken in `visible`'s order; the broken ones keep their slots.
export function reordered(order: number[], visible: number[]): number[] {
  const shown = new Set(visible)
  let k = 0
  return order.map(id => (shown.has(id) ? (visible[k++] ?? id) : id))
}

const HOLD_MS = 300
const HOLD_SLOP = 8

// The whole widget is the handle: a mouse drags at once, a finger after a long press so the page still scrolls.
function EditItem({
  pin,
  className,
  selected,
  onSelect,
  onDragEnd,
  onArrow,
  children,
}: {
  pin: PinView
  className: string
  selected?: boolean
  onSelect?: () => void
  onDragEnd?: () => void
  onArrow?: (el: HTMLElement, code: string, shift: boolean) => void
  children: ReactNode
}) {
  const controls = useDragControls()
  const hold = useRef<{ timer: number; x: number; y: number } | null>(null)
  const cancel = () => {
    if (hold.current) window.clearTimeout(hold.current.timer)
    hold.current = null
  }
  useEffect(() => cancel, [])
  const down = (e: PointerEv) => {
    if (e.pointerType === 'mouse') {
      controls.start(e)
      return
    }
    cancel()
    const native = e.nativeEvent
    const timer = window.setTimeout(() => {
      controls.start(native)
      cancel()
    }, HOLD_MS)
    hold.current = { timer, x: e.clientX, y: e.clientY }
  }
  const move = (e: PointerEv) => {
    const h = hold.current
    if (h && Math.hypot(e.clientX - h.x, e.clientY - h.y) > HOLD_SLOP) cancel()
  }
  // Reorder.Item has keys of its own, which a prevented event keeps off.
  const key = (e: KeyEvent<HTMLElement>) => {
    if (e.key === 'Enter' || e.key === ' ') onSelect?.()
    if (e.key.startsWith('Arrow') && !e.metaKey && !e.ctrlKey && !e.altKey)
      onArrow?.(e.currentTarget, e.key, e.shiftKey)
    if (e.key === 'Enter' || e.key === ' ' || e.key.startsWith('Arrow') || e.key === 'Escape') e.preventDefault()
  }
  return (
    <Reorder.Item
      as="div"
      value={pin.id}
      layout="position"
      dragListener={false}
      dragControls={controls}
      role="option"
      tabIndex={0}
      aria-selected={!!selected}
      aria-label={`${pin.label}, ${sizeName(spanOf(pin))}`}
      title={pin.label}
      data-pin={pin.id}
      onClick={onSelect}
      onKeyDown={key}
      onPointerDown={down}
      onPointerMove={move}
      onPointerUp={cancel}
      onPointerCancel={cancel}
      onDragEnd={onDragEnd}
      whileDrag={{ scale: 1.04, zIndex: 10 }}
      className={clsx(className, 'cursor-grab items-center', selected && 'ring-2 ring-accent')}
    >
      {children}
    </Reorder.Item>
  )
}

// The ⋯ row of a refresh: its widget and how many jobs it runs.
const refreshLabel = (name: string, args?: { [key: string]: unknown }): string => {
  const jobs = args?.jobs
  const n = Array.isArray(jobs) ? jobs.length : 0
  return `Refresh ${name} · ${n} ${n === 1 ? 'job' : 'jobs'}`
}

function ActionButton({ a }: { a: PinAction }) {
  const refresh = a.cmd === 'refresh'
  const off = offOf(a)
  return (
    <ServerCmd
      cmd={a.cmd}
      args={a.args}
      off={off}
      confirm={a.confirm}
      label={refresh ? undefined : a.label}
      track={!refresh}
      icon={refresh ? <RefreshCw className="size-3.5" /> : undefined}
      title={a.label}
      ariaLabel={refresh && off ? `${a.label} (${off})` : undefined}
      className={refresh ? ICON : clsx(TEXT, 'justify-center')}
    />
  )
}

const nameOf = (pin: PinView, a: PinAction) => (a.cmd === 'refresh' ? refreshLabel(pin.label, a.args) : a.label)

// An action's `⋯` row, with the reason after it while it may not run, and its button.
function actOf(pin: PinView, a: PinAction, button: boolean): Act {
  const name = nameOf(pin, a)
  const off = offOf(a)
  return {
    id: a.cmd + JSON.stringify(a.args ?? {}),
    label: off ? `${name} · ${off}` : name,
    disabled: off,
    confirm: a.confirm,
    ...(asCall(a.cmd, a.args) ?? { onSelect: () => void runNamed(a.cmd, a.args), sends: true }),
    button: button ? <ActionButton a={a} /> : undefined,
  }
}

// The option after `value`, the first one past the last.
const nextOf = <T,>(all: readonly T[], value: T): T => all[(all.indexOf(value) + 1) % all.length]

// What a menu holds for a pin among the page's `pins`: its widget's actions, the next size, its moves and Unpin.
export function pinActs(pin: PinView, pins: PinView[], order: number[]): DeskAct[] {
  const sizes = sizesOf(pin).map(sizeName)
  const size = sizeName(spanOf(pin))
  const next = nextOf(sizes, size)
  const ids = pins.map(p => p.id)
  const at = ids.indexOf(pin.id)
  const move = (label: string, letter: string, d: 1 | -1): DeskAct | false => {
    const other = ids[at + d]
    if (other === undefined) return false
    const swapped = ids.with(at, other).with(at + d, pin.id)
    return {
      label,
      letter,
      icon: d < 0 ? <ArrowUp className="size-3.5" /> : <ArrowDown className="size-3.5" />,
      cmd: 'pin-order',
      args: { ids: reordered(order, swapped) },
    }
  }
  const acts: (DeskAct | false)[] = [
    ...(pin.actions ?? []).map(a => ({ ...actOf(pin, a, false), label: nameOf(pin, a) })),
    {
      label: sizes.length < 2 ? 'Size' : `Size: ${size} → ${next}`,
      letter: 's',
      icon: <Scaling className="size-3.5" />,
      cmd: 'pin-size',
      args: { id: pin.id, size: next },
      disabled: sizes.length < 2 ? ONE_SIZE : undefined,
    },
    move('Move up', '⇧↑', -1),
    move('Move down', '⇧↓', 1),
    {
      label: UNPIN,
      letter: 'x',
      icon: <PinOff className="size-3.5" />,
      cmd: 'unpin',
      args: { id: pin.id },
      confirm: REMOVE,
    },
  ]
  return acts.filter((a): a is DeskAct => !!a)
}

// The block's Place and Fold as one item each, which sets the other choice.
export function settingItems(place: PinPlace, fold: PinFold): DeskAct[] {
  const labelOf = (all: readonly (readonly [string, string])[], v: string) => all.find(([id]) => id === v)?.[1] ?? v
  const otherPlace = nextOf(PLACES, PLACES.find(([id]) => id === place) ?? PLACES[0])[0]
  const otherFold = nextOf(FOLDS, FOLDS.find(([id]) => id === fold) ?? FOLDS[0])[0]
  return [
    {
      label: `Place: ${labelOf(PLACES, place)} → ${labelOf(PLACES, otherPlace)}`,
      letter: 'p',
      icon: <ArrowUpDown className="size-3.5" />,
      cmd: 'pins-place',
      args: { place: otherPlace },
    },
    {
      label: `Fold: ${labelOf(FOLDS, fold)} → ${labelOf(FOLDS, otherFold)}`,
      letter: 'f',
      icon: <FoldVertical className="size-3.5" />,
      cmd: 'pins-fold',
      args: { fold: otherFold },
    },
  ]
}

// One widget by its size; in edit mode it is no link: it is selected and, inside a Reorder.Group, dragged whole.
export function PinWidget({
  pin,
  editing,
  selected,
  onSelect,
  onDragEnd,
  onArrow,
  open,
  block,
  held,
}: {
  pin: PinView
  editing?: boolean
  selected?: boolean
  onSelect?: () => void
  onDragEnd?: () => void // set inside a Reorder.Group: the widget drags
  onArrow?: (el: HTMLElement, code: string, shift: boolean) => void // an arrow key on a widget that drags
  open?: boolean // the Peek with the rest shown from the start
  block?: DeskAct[] // on a desk: what every pin's ⋯ holds after its page and its widget's actions
  held?: boolean // on a desk: the widget's row has the keyboard's focus, so its Peek is open
}) {
  const [menu, setMenu] = useState(false)
  const [near, setNear] = useState(false)
  const scale = useTextScale()
  const s = spanOf(pin)
  const bare = bareOf(s)
  const peek = bare || restParts(pin, s).length > 0 || !!pin.actions?.some(offOf)
  const more = !!block || !!pin.actions?.length
  const corner = s.cols === 1 && more // the ⋯ takes the top, the name sits at the bottom
  const ringed = ringedOf(pin, s)
  // The absolute buttons (28px each with the gap, right-1) and the ⋯ keep the title clear of them; a text button is as wide as its label.
  const shown = (pin.actions ?? []).slice(0, buttonsOf(s))
  const wider = shown.reduce(
    (n, a) => (a.cmd === 'refresh' ? n : n + Math.max(0, 16 + Math.ceil(a.label.length * 6.5 * scale) - 28)),
    0,
  )
  const buttons = (shown.length + 1) * 28 + 4 + wider
  let reserve = ringed ? 0 : buttons
  if (!more || bare) reserve = 0
  const base = clsx(
    'relative flex min-h-0 min-w-0 gap-2 rounded-xl border border-line bg-raised',
    ringed ? 'p-[5px]' : 'p-2',
    pin.body.tone && 't-' + pin.body.tone,
  )
  const box = clsx(base, COL[s.cols], ROW[s.rows])
  if (editing && onDragEnd) {
    return (
      <EditItem
        pin={pin}
        className={box}
        selected={selected}
        onSelect={onSelect}
        onDragEnd={onDragEnd}
        onArrow={onArrow}
      >
        <PinFace pin={pin} />
      </EditItem>
    )
  }
  if (editing) {
    return (
      <div
        role="option"
        tabIndex={0}
        aria-selected={!!selected}
        aria-label={`${pin.label}, ${sizeName(s)}`}
        title={pin.label}
        onClick={onSelect}
        onKeyDown={e => {
          if (e.key !== 'Enter' && e.key !== ' ') return
          e.preventDefault()
          onSelect?.()
        }}
        className={clsx(box, 'cursor-pointer items-center', selected && 'ring-2 ring-accent')}
      >
        <PinFace pin={pin} />
      </div>
    )
  }
  return (
    <Peek
      fill
      className={clsx(COL[s.cols], ROW[s.rows])}
      open={open}
      off={menu || near}
      held={held}
      card={peek ? <PinPeek pin={pin} /> : undefined}
    >
      {/* On a desk the row's own Enter and Space do what the link and the ⋯ in it do. */}
      <div
        data-desk-skip={block && ''}
        className={clsx(base, 'h-full hover:bg-hover', block && 'group-focus-visible/pin:bg-hover')}
      >
        <a
          href={pin.route}
          data-list-row={block && ''}
          title={peek ? undefined : pin.label}
          aria-label={bare ? bareName(pin, s) : undefined}
          style={reserve ? { paddingRight: reserve } : undefined}
          className={clsx('flex min-h-0 min-w-0 flex-1', corner ? 'items-end' : 'items-center')}
        >
          <PinFace pin={pin} menu={corner} />
        </a>
        {more && (
          <div
            data-row-acts={block && ''}
            className={clsx('absolute flex items-center gap-0.5', ringed ? 'top-0.5 right-0.5' : 'top-1 right-1')}
            onPointerEnter={() => setNear(true)}
            onPointerLeave={() => setNear(false)}
            onFocus={() => setNear(true)}
            onBlur={e => {
              if (!e.currentTarget.contains(e.relatedTarget)) setNear(false)
            }}
          >
            <Actions
              always
              spacer={false}
              onOpenChange={setMenu}
              triggerClass={clsx('justify-center hover:bg-line!', ringed ? 'size-5' : 'size-7')}
              acts={[
                !!block && { label: OPEN_PAGE, icon: <ExternalLink className="size-3.5" />, href: pin.route },
                ...(pin.actions ?? []).map((a, i) => actOf(pin, a, i < shown.length)),
                ...(block ?? [
                  {
                    label: UNPIN,
                    icon: <PinOff className="size-3.5" />,
                    cmd: 'unpin' as const,
                    args: { id: pin.id },
                  },
                ]),
              ]}
            />
          </div>
        )}
      </div>
    </Peek>
  )
}

// The widget's sizes that fit the grid, the current one marked; inert on a one-size widget.
export function SizePicker({ pin, gridCols = 6 }: { pin: PinView; gridCols?: number }) {
  const sizes = sizesOf(pin).filter(z => z.cols <= gridCols)
  const cur = sizeName(spanOf(pin))
  const one = sizes.length < 2
  return (
    <span role="group" aria-label="Size" className="flex items-center gap-0.5">
      {one ? (
        <button
          type="button"
          aria-disabled
          title={ONE_SIZE}
          className={clsx(BTN, 'w-auto px-1.5 text-meta opacity-100!')}
        >
          {ONE_SIZE}
        </button>
      ) : (
        sizes.map(z => (
          <Cmd
            key={sizeName(z)}
            cmd="pin-size"
            args={{ id: pin.id, size: sizeName(z) }}
            label={sizeName(z)}
            doneLabel={<span className="sr-only">{sizeName(z)}</span>}
            solid={sizeName(z) === cur}
            cue={sizeName(z) === cur ? <span className="sr-only">selected</span> : undefined}
            title={sizeName(z)}
            className="h-6! min-w-6 justify-center gap-0! px-1.5! text-meta! tabular-nums"
          />
        ))
      )}
    </span>
  )
}

// What the selected widget takes: its size and the trash, which arms on a first click and removes on a second.
export function PinEditBar({
  pin,
  armed,
  gridCols = 6,
  keys,
}: {
  pin: PinView
  armed?: boolean
  gridCols?: number
  keys?: boolean // names the arrows of the edit mode
}) {
  return (
    <div
      role="toolbar"
      aria-label={`Edit ${pin.label}`}
      className="flex items-center gap-2 border-t border-line px-3 py-2"
    >
      <span className="min-w-0 flex-1 truncate text-12 font-medium">{pin.label}</span>
      {keys && <span className="flex-none text-meta text-mute">←↑↓→ select · ⇧ move</span>}
      <SizePicker pin={pin} gridCols={gridCols} />
      <Cmd
        cmd="unpin"
        args={{ id: pin.id }}
        icon={<Trash2 className="size-3.5" />}
        title={REMOVE}
        confirm={REMOVE}
        armed={armed}
        className={ICON}
      />
    </div>
  )
}

// A segmented choice: one box, the picked segment filled, never a solid button.
export const SEG_BOX = 'flex overflow-hidden rounded-lg border border-line'
export const segCls = (picked: boolean) =>
  clsx(
    'rounded-none! border-0! not-first:border-l! not-first:border-solid! not-first:border-line!',
    picked ? 'bg-hover! font-semibold text-fg' : 'text-mute! hover:bg-hover/60',
  )

function Seg({
  label,
  cmd,
  value,
  options,
}: {
  label: string
  cmd: 'pins-place' | 'pins-fold'
  value: string
  options: readonly (readonly [string, string])[]
}) {
  const field = cmd === 'pins-place' ? 'place' : 'fold'
  return (
    <span role="group" aria-label={label} className="flex items-center gap-1.5 text-12 text-mute">
      {label}:
      <span className={SEG_BOX}>
        {options.map(([v, text]) => {
          const call = asCall(cmd, { [field]: v })
          return (
            call && (
              <Cmd
                key={v}
                {...call}
                label={text}
                cue={value === v ? <span className="sr-only">selected</span> : undefined}
                className={clsx(TEXT, segCls(value === v))}
              />
            )
          )
        })}
      </span>
    </span>
  )
}

// The block's own settings: where it sits and whether it folds.
export function PinsSettings({ place, fold }: { place: PinPlace; fold: PinFold }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 px-3 py-2">
      <Seg label="Place" cmd="pins-place" value={place} options={PLACES} />
      <Seg label="Fold" cmd="pins-fold" value={fold} options={FOLDS} />
    </div>
  )
}

function useEsc(on: boolean | undefined, onDone?: () => void) {
  useEffect(() => {
    if (!on) return
    const esc = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !onDone) return
      e.preventDefault()
      onDone()
    }
    document.addEventListener('keydown', esc)
    return () => document.removeEventListener('keydown', esc)
  }, [on, onDone])
}

const doneBtn = (onDone?: () => void) => (
  <button
    type="button"
    onClick={onDone}
    className="h-6 cursor-pointer rounded-md bg-hover px-2 text-12 font-medium hover:bg-hover/60"
  >
    Done
  </button>
)

const pencilBtn = (onEdit?: () => void) =>
  onEdit && (
    <button type="button" title="Edit pins" aria-label="Edit pins" onClick={onEdit} className={BTN}>
      <Pencil className="size-3.5" />
    </button>
  )

type Cols = keyof typeof GRID

// Square cells: the row is as tall as a column, at most 64px; 46 = 2 * 8 padding + 5 * 6 gap. Needs an `@container` parent.
export const gridCls = (cols: Cols) =>
  clsx('grid max-w-[430px] auto-rows-[var(--cell)] gap-1.5 p-2 [--cell:min(64px,calc((100cqw-46px)/6))]', GRID[cols])

// A widget as a row of the desk's record: Enter opens its page, Space lists `acts`, the widget's own first.
function DeskPin({ pin, acts, onFocus }: { pin: PinView; acts: DeskAct[]; onFocus: () => void }) {
  const mark = useRecordRow({ label: OPEN_PAGE, acts })
  const [held, setHeld] = useState(false)
  const s = spanOf(pin)
  return (
    <div
      {...mark}
      role="group"
      aria-label={pin.label}
      data-act-name={pin.label}
      data-pin={pin.id}
      onFocus={e => {
        setHeld(e.target === e.currentTarget && e.target.matches(':focus-visible'))
        onFocus()
      }}
      onBlur={() => setHeld(false)}
      className={clsx(
        COL[s.cols],
        ROW[s.rows],
        'group/pin min-h-0 min-w-0 rounded-xl outline-accent focus-visible:outline-2 data-[menu-open]:outline-2',
      )}
    >
      <PinWidget pin={pin} block={acts.slice(pin.actions?.length ?? 0)} held={held} />
    </div>
  )
}

const DESK_GRID =
  'grid auto-rows-[var(--cell)] grid-cols-[repeat(auto-fill,var(--cell))] gap-2 [--cell:min(80px,calc((100cqw-25px)/4))]'

// Every pin on the desk: square cells of 80px at most, as many as the width holds and never under four, the widest pin.
export function DeskPins({
  pins,
  order,
  settings,
  onFocusPin,
}: {
  pins: PinView[]
  order: number[]
  settings: DeskAct[]
  onFocusPin: (id?: number) => void
}) {
  const grid = useRef<HTMLDivElement>(null)
  const held = useRef<{ id: number; at: number }>(undefined)
  const ids = pins.map(p => p.id).join(' ')
  // React's reorder and Unpin drop the focus without a blur: the same pin takes it back, else the one in its place.
  useLayoutEffect(() => {
    const was = held.current
    if (!was || document.activeElement !== document.body) return
    const cells = [...(grid.current?.querySelectorAll<HTMLElement>('[data-pin]') ?? [])]
    const cell = cells.find(c => c.dataset.pin === String(was.id)) ?? cells.at(Math.min(was.at, cells.length - 1))
    cell?.focus({ preventScroll: true })
  }, [ids])
  const focus = (id: number, at: number) => {
    held.current = { id, at }
    onFocusPin(id)
  }
  // A menu gives the focus back when it closes: its pin stays the focused one.
  const blur = (e: FocusEvent) => {
    const to = e.relatedTarget
    if (e.currentTarget.contains(to)) return
    held.current = undefined
    if (!(to instanceof Element && to.closest('[role="menu"]'))) onFocusPin(undefined)
  }
  if (!pins.length) return <Empty compact>{PINS_EMPTY}</Empty>
  return (
    <div className="p-3">
      <div className="@container">
        <div ref={grid} role="presentation" onBlur={blur} className={DESK_GRID}>
          {pins.map((p, at) => (
            <PinBoundary key={p.id} id={p.id}>
              <DeskPin pin={p} acts={[...pinActs(p, pins, order), ...settings]} onFocus={() => focus(p.id, at)} />
            </PinBoundary>
          ))}
        </div>
      </div>
    </div>
  )
}

// The widgets as links.
function ViewGrid({ pins, cols }: { pins: PinView[]; cols: Cols }) {
  return (
    <div className="@container">
      <div className={gridCls(cols)}>
        {pins.map(p => (
          <PinBoundary key={p.id} id={p.id}>
            <PinWidget pin={p} />
          </PinBoundary>
        ))}
      </div>
    </div>
  )
}

// The widgets to select and drag whole, the others making way; the order is sent once, on drop. The selected one's size and trash sit below.
function EditGrid({ pins, order, cols, armed }: { pins: PinView[]; order: number[]; cols: Cols; armed?: boolean }) {
  const served = pins.map(p => p.id)
  const [ids, setIds] = useState(served)
  const [sel, setSel] = useState<number>()
  const live = useRef({ ids, order, served })
  const key = served.join(' ')
  const [seen, setSeen] = useState(key)
  if (seen !== key) {
    setSeen(key)
    setIds(served)
  }
  useLayoutEffect(() => {
    live.current = { ids, order, served }
  })
  const drop = () => {
    const l = live.current
    if (l.ids.join(' ') !== l.served.join(' ')) void run('pin-order', { ids: reordered(l.order, l.ids) })
  }
  const byId = new Map(pins.map(p => [p.id, p]))
  const chosen = pins.find(p => p.id === sel)

  const panel = usePanel()
  const grid = useRef<HTMLDivElement>(null)
  const moving = useRef<number>(undefined) // the widget a key moved: its new place drops the focus
  useLayoutEffect(() => {
    if (moving.current === undefined) return
    grid.current?.querySelector<HTMLElement>(`[data-pin="${moving.current}"]`)?.focus({ preventScroll: true })
    moving.current = undefined
  }, [ids])
  // In Bridge an arrow selects the nearest widget, or focuses the block's nearest control past them; with ⇧ the widget
  // takes the place of the nearest one.
  const onArrow = (el: HTMLElement, code: string, shift: boolean) => {
    const block = el.closest('[data-block-root], [data-sub-block]') ?? el.parentElement
    const widgets = [...(grid.current?.querySelectorAll<HTMLElement>('[data-pin]') ?? [])]
    const others = [...(block?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])].filter(c => c.tabIndex >= 0)
    const aside = () => nearest(el, others, code) ?? nearest(el, [...widgets, ...others], code, { beyond: true })
    const next = nearest(el, widgets, code) ?? (shift ? undefined : aside())
    if (!next) return edge(el)
    if (!shift) {
      next.focus()
      if (widgets.includes(next)) next.click()
      return
    }
    const id = Number(el.dataset.pin)
    const moved = ids.filter(x => x !== id).toSpliced(ids.indexOf(Number(next.dataset.pin)), 0, id)
    moving.current = id
    setSel(id)
    setIds(moved)
    void run('pin-order', { ids: reordered(order, moved) })
  }
  return (
    <>
      <div ref={grid} className="@container">
        <Reorder.Group
          as="div"
          axis="xy"
          values={ids}
          onReorder={setIds}
          role="listbox"
          aria-label="Pins"
          className={gridCls(cols)}
        >
          {ids.map(id => {
            const p = byId.get(id)
            return (
              p && (
                <PinBoundary key={id} id={id}>
                  <PinWidget
                    pin={p}
                    editing
                    selected={id === sel}
                    onSelect={() => setSel(id)}
                    onDragEnd={drop}
                    onArrow={panel ? undefined : onArrow}
                  />
                </PinBoundary>
              )
            )
          })}
        </Reorder.Group>
      </div>
      {chosen && <PinEditBar pin={chosen} armed={armed} gridCols={cols} keys={!panel} />}
    </>
  )
}

function PinsGrid({ pins, order, cols, editing }: { pins: PinView[]; order: number[]; cols: Cols; editing?: boolean }) {
  if (pins.length === 0) return <Empty compact>{PINS_EMPTY}</Empty>
  if (editing) return <EditGrid pins={pins} order={order} cols={cols} />
  return <ViewGrid pins={pins} cols={cols} />
}

// Patrol's Pins block at 430px: widgets on a grid of 6 square columns; edit mode selects, drags and sizes them.
export function PinsBlock({
  pins,
  order,
  place,
  fold,
  editing,
  onEdit,
  onDone,
  page = 'patrol',
}: {
  pins: PinView[]
  order: number[]
  place: PinPlace
  fold: PinFold
  editing?: boolean
  onEdit?: () => void
  onDone?: () => void
  page?: PinPage // the page the block sits on; its place and fold settings are Patrol's alone
}) {
  useEsc(editing, onDone)
  return (
    <div data-place={place} data-page={page} className="min-w-0">
      <Section
        id={page + '-pins'}
        title="Pins"
        count={pins.length || undefined}
        right={
          editing ? (
            doneBtn(onDone)
          ) : (
            <>
              {pencilBtn(onEdit)}
              {page === 'patrol' && <OpenLink to={['patrol', 'pins']} label="Pins" expand />}
            </>
          )
        }
        fixed={fold === 'static' || editing}
        flush
        overview
      >
        {editing && page === 'patrol' && <PinsSettings place={place} fold={fold} />}
        <div className={clsx(editing && page === 'patrol' && 'border-t border-line')}>
          <PinsGrid pins={pins} order={order} cols={6} editing={editing} />
        </div>
      </Section>
    </div>
  )
}

// The Pins block of a page other than Patrol: drawn once something is pinned there, with its own edit mode.
export function PagePins({ page }: { page: Exclude<PinPage, 'patrol'> }) {
  const b = useBoard()
  const [editing, setEditing] = useState(false)
  if (!b?.pins) return null
  const pins = pinsOf(b.pins, page)
  if (!pins.length && !editing) return null
  return (
    <PinsBlock
      page={page}
      pins={pins}
      order={pinsOrder(b.pins, page)}
      place={pinsPlace(b.pins)}
      fold={pinsFold(b.pins)}
      editing={editing}
      onEdit={() => setEditing(true)}
      onDone={() => setEditing(false)}
    />
  )
}

// The expanded Pins block, and its states on the UI kit.
export function PinsWidget({
  pins,
  order,
  place = 'top',
  fold = 'folds',
  mode = 'compact',
  editing,
  onEdit,
  onDone,
  collapse,
}: {
  pins: PinView[]
  order?: number[]
  place?: PinPlace
  fold?: PinFold
  mode?: CardMode
  collapse?: string[]
  editing?: boolean
  onEdit?: () => void
  onDone?: () => void
}) {
  const edit = !!editing && mode === 'compact'
  useEsc(edit, onDone)
  return (
    <Widget
      id="patrol-pins"
      title="Pins"
      count={pins.length || undefined}
      right={edit ? doneBtn(onDone) : mode === 'compact' && pencilBtn(onEdit)}
      mode={mode}
      collapse={collapse}
    >
      {edit && (
        <div className="flex-none">
          <PinsSettings place={place} fold={fold} />
        </div>
      )}
      <div className={clsx('min-h-0 flex-1 overflow-y-auto', edit && 'border-t border-line')}>
        <PinsGrid pins={pins} order={order ?? pins.map(p => p.id)} cols={6} editing={edit} />
      </div>
    </Widget>
  )
}

// A feature page's or a member page's catalog: its widgets in one grid like the Pins block; a click opens the selected one's name, size select, page select and Pin icon (disabled once pinned), no trash.
export function PinCatalog({ pins }: { pins: PinView[] }) {
  const [sel, setSel] = useState<number>()
  const [sizes, setSizes] = useState<Record<number, string>>({})
  const at = (p: PinView) => sizes[p.id] ?? sizeName(spanOf(p))
  const chosen = pins.find(p => p.id === sel)
  return (
    <>
      <div className="px-3 pt-2 text-12 text-mute">
        Widgets you can pin to a page. Click one to pick its size and page.
      </div>
      <div className="@container">
        <div role="listbox" aria-label="Widgets" className={gridCls(6)}>
          {pins.map(p => {
            const z = sizesOf(p).find(s => sizeName(s) === at(p)) ?? spanOf(p)
            return (
              <PinBoundary key={p.id} id={p.id}>
                <PinWidget
                  pin={{ ...p, cols: z.cols, rows: z.rows }}
                  editing
                  selected={p.id === sel}
                  onSelect={() => setSel(p.id)}
                />
              </PinBoundary>
            )
          })}
        </div>
      </div>
      {chosen && (
        <CatalogBar
          key={chosen.id}
          pin={chosen}
          at={at(chosen)}
          onSize={v => setSizes(s => ({ ...s, [chosen.id]: v }))}
        />
      )}
    </>
  )
}

function CatalogBar({ pin, at, onSize }: { pin: PinView; at: string; onSize: (v: string) => void }) {
  const sizes = sizesOf(pin)
  const [page, setPage] = useState<PinPage>('patrol')
  const pinned = (pin.pinnedOn ?? (pin.pinned ? ['patrol'] : [])).includes(page)
  const where = pageLabel(page)
  return (
    <div className="flex items-center gap-2 border-t border-line px-3 py-2 text-12 text-mute">
      <span title={pin.name ?? pin.label} className="min-w-0 flex-1 truncate font-medium text-fg">
        {pin.name ?? pin.label}
      </span>
      <div className="flex items-center gap-2">
        <label className="flex items-center gap-1.5">
          <span className="sr-only">Size of {pin.label}</span>
          <select
            value={at}
            disabled={sizes.length < 2}
            title={sizes.length < 2 ? ONE_SIZE : undefined}
            onChange={e => onSize(e.target.value)}
            className="h-6 rounded-md border border-line bg-panel px-1 text-meta text-fg"
          >
            {sizes.map(s => (
              <option key={sizeName(s)} value={sizeName(s)}>
                {sizeName(s)}
              </option>
            ))}
          </select>
        </label>
        <label className="flex items-center gap-1.5">
          <span className="sr-only">Page of {pin.label}</span>
          <select
            value={page}
            onChange={e => setPage(PIN_PAGES.find(p => p.id === e.target.value)?.id ?? 'patrol')}
            className="h-6 rounded-md border border-line bg-panel px-1 text-meta text-fg"
          >
            {PIN_PAGES.map(p => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </label>
        <Cmd
          cmd="pin"
          args={{
            route: pin.route.replace(/^#\//, ''),
            widget: pin.widget,
            size: sizes.map(sizeName).find(z => z === at),
            page,
          }}
          icon={<Pin className="size-3.5" />}
          title={pinned ? `Already in ${where}` : `Pin to ${where}`}
          ariaLabel={pinned ? `Already in ${where}` : `Pin to ${where}`}
          disabled={pinned}
          track={false}
          className={ICON}
        />
      </div>
    </div>
  )
}

// A fixed height, so the page below does not jump when the pins arrive.
export function PinsSkeleton() {
  return (
    <div className="card flex h-[8.5rem] flex-col gap-3 overflow-hidden p-4" aria-busy>
      {[80, 60, 70].map(w => (
        <div key={w} className="shimmer h-4 rounded" style={{ width: w + '%' }} />
      ))}
    </div>
  )
}
