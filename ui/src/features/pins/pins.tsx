import type { KeyboardEvent as KeyEvent, PointerEvent as PointerEv, ReactNode } from 'react'

import clsx from 'clsx'
import { Pencil, Pin, PinOff, RefreshCw, Trash2 } from 'lucide-react'
import { Reorder, useDragControls } from 'motion/react'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'

import {
  Actions,
  asCall,
  Cmd,
  Empty,
  OpenLink,
  Peek,
  run,
  runNamed,
  Section,
  ServerCmd,
  Widget,
  useBoard,
  usePair,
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

import type { PinAction } from '../../sdk'
import type { PinFold, PinPage, PinPlace, PinView } from './board'

const pageLabel = (page: PinPage) => PIN_PAGES.find(p => p.id === page)?.label ?? page

const EMPTY = 'Nothing pinned yet. Pin a widget from a feature or member page.'
const ONE_SIZE = 'One size'

const BTN =
  'flex size-6 flex-none items-center justify-center rounded-md text-mute enabled:cursor-pointer enabled:hover:bg-hover enabled:hover:text-fg disabled:opacity-40'

// Edit-mode targets, 24px at least: an icon, a size, a segment's text.
const ICON = 'size-6! justify-center gap-0 px-0!'
const TEXT = 'h-6! px-2! text-[11.5px]!'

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
  children,
}: {
  pin: PinView
  className: string
  selected?: boolean
  onSelect?: () => void
  onDragEnd?: () => void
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
  const key = (e: KeyEvent) => {
    if (e.key === 'Enter' || e.key === ' ') onSelect?.()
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

// An action's `⋯` row, with the reason after it while it may not run, and its button.
function actOf(pin: PinView, a: PinAction, button: boolean): Act {
  const name = a.cmd === 'refresh' ? refreshLabel(pin.label, a.args) : a.label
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

// One widget by its size; in edit mode it is no link: it is selected and, inside a Reorder.Group, dragged whole.
export function PinWidget({
  pin,
  editing,
  selected,
  onSelect,
  onDragEnd,
  open,
}: {
  pin: PinView
  editing?: boolean
  selected?: boolean
  onSelect?: () => void
  onDragEnd?: () => void // set inside a Reorder.Group: the widget drags
  open?: boolean // the Peek with the rest shown from the start
}) {
  const [menu, setMenu] = useState(false)
  const [near, setNear] = useState(false)
  const s = spanOf(pin)
  const bare = bareOf(s)
  const peek = bare || restParts(pin, s).length > 0 || !!pin.actions?.some(offOf)
  const corner = s.cols === 1 && !!pin.actions?.length // the ⋯ takes the top, the name sits at the bottom
  const ringed = ringedOf(pin, s)
  const nActions = pin.actions?.length ?? 0
  // The absolute buttons (28px each with the gap, right-1) and the ⋯ keep the title clear of them; a text button is as wide as its label.
  const shown = (pin.actions ?? []).slice(0, buttonsOf(s))
  const wider = shown.reduce(
    (n, a) => (a.cmd === 'refresh' ? n : n + Math.max(0, 16 + Math.ceil(a.label.length * 6.5) - 28)),
    0,
  )
  const buttons = (shown.length + 1) * 28 + 4 + wider
  let reserve = ringed ? 0 : buttons
  if (!nActions || bare) reserve = 0
  const base = clsx(
    'relative flex min-h-0 min-w-0 gap-2 rounded-xl border border-line bg-raised',
    ringed ? 'p-[5px]' : 'p-2',
    pin.body.tone && 't-' + pin.body.tone,
  )
  const box = clsx(base, COL[s.cols], ROW[s.rows])
  if (editing && onDragEnd) {
    return (
      <EditItem pin={pin} className={box} selected={selected} onSelect={onSelect} onDragEnd={onDragEnd}>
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
      card={peek ? <PinPeek pin={pin} /> : undefined}
    >
      <div className={clsx(base, 'h-full hover:bg-hover')}>
        <a
          href={pin.route}
          title={peek ? undefined : pin.label}
          aria-label={bare ? bareName(pin, s) : undefined}
          style={reserve ? { paddingRight: reserve } : undefined}
          className={clsx('flex min-h-0 min-w-0 flex-1', corner ? 'items-end' : 'items-center')}
        >
          <PinFace pin={pin} menu={corner} />
        </a>
        {!!pin.actions?.length && (
          <div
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
                ...pin.actions.map((a, i) => actOf(pin, a, i < shown.length)),
                {
                  label: 'Unpin from Patrol',
                  icon: <PinOff className="size-3.5" />,
                  cmd: 'unpin',
                  args: { id: pin.id },
                },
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
          className={clsx(BTN, 'w-auto px-1.5 text-[11.5px] opacity-100!')}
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
            className="h-6! min-w-6 justify-center gap-0! px-1.5! text-[11.5px]! tabular-nums"
          />
        ))
      )}
    </span>
  )
}

// What the selected widget takes: its size and the trash, which arms on a first click and removes on a second.
export function PinEditBar({ pin, armed, gridCols = 6 }: { pin: PinView; armed?: boolean; gridCols?: number }) {
  return (
    <div
      role="toolbar"
      aria-label={`Edit ${pin.label}`}
      className="flex items-center gap-2 border-t border-line px-3 py-2"
    >
      <span className="min-w-0 flex-1 truncate text-[12px] font-medium">{pin.label}</span>
      <SizePicker pin={pin} gridCols={gridCols} />
      <Cmd
        cmd="unpin"
        args={{ id: pin.id }}
        icon={<Trash2 className="size-3.5" />}
        title="Remove from Patrol"
        confirm="Remove from Patrol"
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
  options: [string, string][]
}) {
  const field = cmd === 'pins-place' ? 'place' : 'fold'
  return (
    <span role="group" aria-label={label} className="flex items-center gap-1.5 text-[12px] text-mute">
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
      <Seg
        label="Place"
        cmd="pins-place"
        value={place}
        options={[
          ['top', 'Top'],
          ['bottom', 'Bottom'],
        ]}
      />
      <Seg
        label="Fold"
        cmd="pins-fold"
        value={fold}
        options={[
          ['folds', 'Folds'],
          ['static', 'Static'],
        ]}
      />
    </div>
  )
}

function useEsc(on: boolean | undefined, onDone?: () => void) {
  useEffect(() => {
    if (!on) return
    const esc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onDone?.()
    }
    document.addEventListener('keydown', esc)
    return () => document.removeEventListener('keydown', esc)
  }, [on, onDone])
}

const doneBtn = (onDone?: () => void) => (
  <button
    type="button"
    onClick={onDone}
    className="h-6 cursor-pointer rounded-md bg-hover px-2 text-[12px] font-medium hover:bg-hover/60"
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

// Square cells: the row is as tall as a column, at most 96px; 46 = 2 * 8 padding + 5 * 6 gap. Needs an `@container` parent.
export const gridCls = (cols: Cols) =>
  clsx('grid max-w-[622px] auto-rows-[var(--cell)] gap-1.5 p-2 [--cell:min(96px,calc((100cqw-46px)/6))]', GRID[cols])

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
  return (
    <>
      <div className="@container">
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
                  <PinWidget pin={p} editing selected={id === sel} onSelect={() => setSel(id)} onDragEnd={drop} />
                </PinBoundary>
              )
            )
          })}
        </Reorder.Group>
      </div>
      {chosen && <PinEditBar pin={chosen} armed={armed} gridCols={cols} />}
    </>
  )
}

function PinsGrid({ pins, order, cols, editing }: { pins: PinView[]; order: number[]; cols: Cols; editing?: boolean }) {
  if (pins.length === 0) return <Empty compact>{EMPTY}</Empty>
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
  const { paired } = usePair()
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
              {page === 'patrol' && !paired && <OpenLink to={['patrol', 'pins']} label="Pins" expand />}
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
      <div className="px-3 pt-2 text-[12px] text-mute">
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
    <div className="flex items-center gap-2 border-t border-line px-3 py-2 text-[12px] text-mute">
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
            className="h-6 rounded-md border border-line bg-panel px-1 text-[11.5px] text-fg"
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
            className="h-6 rounded-md border border-line bg-panel px-1 text-[11.5px] text-fg"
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
