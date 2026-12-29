import clsx from 'clsx'
import { ArrowUpRight, ChevronDown, ChevronLeft, ChevronRight, Columns2, ExternalLink, Loader2, X } from 'lucide-react'
import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'

import { KeyListContext } from '../app/hooks'
import { Md } from './chat'
import { fileHref } from '../lib/api'
import { pageFetch } from '../lib/credential'
import { fullPhone } from '../lib/entry'
import { usePanel } from '../lib/route'
import { usePersistent } from '../lib/store'
import { Cmd } from './cmd'
import { FileImg } from './file-img'
import { Kbd } from './marks'
import { Menu } from './menu'

import type { Attachment } from '../lib/types'

export const dataUrl = (f: Blob) =>
  new Promise<string>(res => {
    const r = new FileReader()
    r.onload = () => res(String(r.result))
    r.onerror = () => res('')
    r.readAsDataURL(f)
  })

const btn =
  'inline-flex items-center justify-center size-8 rounded-lg text-fg hover:bg-hover transition-colors aria-disabled:opacity-40 aria-disabled:cursor-not-allowed aria-disabled:hover:bg-transparent cursor-pointer'

const Loading = () => (
  <Loader2 role="status" aria-label="Loading" className="m-auto size-5 flex-none animate-spin text-mute" />
)

function DocBody({ url }: { url: string }) {
  const [text, setText] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    void pageFetch(url)
      .then(r => (r.ok ? r.text() : 'Cannot load the document.'))
      .catch(() => 'Cannot load the document.')
      .then(t => {
        if (live) setText(t)
      })
    return () => {
      live = false
    }
  }, [url])
  if (text === null) return <Loading />
  return <Doc text={text} />
}

const Doc = ({ text }: { text: string }) => <Md className="w-full px-4 py-3 text-body">{text}</Md>

const grouped = (a: Attachment) => !!a.view || !!a.width

const unique = <T,>(all: T[]) => [...new Set(all)]

// The 1-based places of n's set: the shots of one row, view and width; n alone for any other item.
function setOf(items: Attachment[], n: number): number[] {
  const it = items[n - 1]
  if (!it || !grouped(it)) return [n]
  return items.flatMap((a, i) => (a.row === it.row && a.view === it.view && a.width === it.width ? [i + 1] : []))
}

// The views of n's row and the widths of n's view.
function picks(items: Attachment[], n: number) {
  const it = items[n - 1]
  if (!it || !grouped(it)) return { views: [], widths: [] }
  const row = items.filter(a => grouped(a) && a.row === it.row)
  return {
    views: unique(row.map(a => a.view ?? '')),
    widths: unique(row.filter(a => a.view === it.view).map(a => a.width ?? 0)),
  }
}

// The place in n's row with that view or width, keeping the other one and the variant where the row has them.
function jump(items: Attachment[], n: number, to: { view?: string; width?: number }): number {
  const it = items[n - 1]
  const view = to.view ?? it.view ?? ''
  const width = to.width ?? it.width ?? 0
  let best = n
  let score = -1
  items.forEach((a, i) => {
    if (!grouped(a) || a.row !== it.row || (a.view ?? '') !== view) return
    if (to.width !== undefined && (a.width ?? 0) !== width) return
    const s = ((a.width ?? 0) === width ? 2 : 0) + (a.caption === it.caption ? 1 : 0)
    if (s > score) [best, score] = [i + 1, s]
  })
  return best
}

const after = <T,>(all: T[], at: T) => all[(all.indexOf(at) + 1) % all.length]

const label = (a: Attachment) => a.caption || a.name
const viewName = (v: string) => v || 'other'
const widthName = (w: number) => (w ? String(w) : 'any')

// A shot under this width is drawn in two columns side by side.
const NARROW_SHOT = 600

// An in-page overlay over an issue's attachments; n is 1-based, `onStep` and `onClose` change the route.
export function Viewer(props: ViewerProps) {
  const [side, setSide] = usePersistent('viewer-side', false)
  const phone = props.phone ?? fullPhone()
  return (
    <ViewerBody key={setOf(props.items, props.n)[0]} {...props} phone={phone} side={side === true} onSide={setSide} />
  )
}

type ViewerProps = {
  items: Attachment[]
  n: number
  onStep: (n: number) => void
  onClose: () => void
  onEnter?: (n: number) => void // the answers of n's question: Answers, or Enter with the focus on no control
  wideArg?: string
  phone?: boolean // Prev and Next in a bar at the thumb, no raw file and no wide tab
}

type BodyProps = ViewerProps & { side: boolean; onSide: (side: boolean) => void }

type Steps = { prev?: () => void; next?: () => void }

const tool =
  'flex cursor-pointer items-center justify-center gap-2 rounded-lg border px-3 py-1.5 text-12h whitespace-nowrap phone:min-h-11'
const toolTone = (on: boolean) =>
  on ? 'border-accent bg-hover text-fg' : 'border-transparent text-mute hover:bg-hover'

function Pick<T extends string | number>({
  name,
  value,
  all,
  text,
  hint,
  onPick,
}: {
  name: string
  value: T
  all: T[]
  text: (v: T) => string
  hint?: string
  onPick: (v: T) => void
}) {
  const shown = (
    <>
      <span className="text-mute">{name}:</span>
      <span className="min-w-0 truncate">{text(value)}</span>
    </>
  )
  if (all.length < 2) return <span className="flex min-w-0 items-center gap-1 px-1 text-12h">{shown}</span>
  return (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass="min-w-0 flex-1 gap-1 border border-line px-3 py-1.5 text-12h !text-fg phone:min-h-11"
      trigger={
        <>
          {shown}
          <ChevronDown className="ml-auto size-3.5 flex-none text-mute" />
          {hint && <Kbd>{hint}</Kbd>}
        </>
      }
      items={all.map(v => ({ label: text(v), radio: true, checked: v === value, onSelect: () => onPick(v) }))}
    />
  )
}

// The switch of a set, side by side, and the pickers of the row's views and widths.
function Tools({
  items,
  n,
  onStep,
  side,
  onSide,
  keys,
  narrow,
  bottom,
}: Pick<BodyProps, 'items' | 'n' | 'onStep' | 'side' | 'onSide'> & {
  keys: boolean
  narrow: boolean
  bottom: boolean
}) {
  const it = items[n - 1]
  const set = setOf(items, n)
  const { views, widths } = picks(items, n)
  const many = set.length > 1
  const go = (to: { view?: string; width?: number }) => onStep(jump(items, n, to))
  const toggle = many && (
    <button
      type="button"
      aria-label="Side by side"
      aria-pressed={side}
      title="Side by side"
      onClick={() => onSide(!side)}
      className={clsx(tool, 'flex-none', side ? 'border-accent bg-hover text-accent' : 'border-line text-fg')}
    >
      <Columns2 className="size-4" />
      {!narrow && 'Side by side'}
      {keys && <Kbd>S</Kbd>}
    </button>
  )
  return (
    <div
      className={clsx(
        'flex flex-none gap-2 border-line px-3 py-2',
        narrow ? 'flex-col' : 'items-center',
        bottom ? 'border-t' : 'border-b',
      )}
    >
      {many && (
        <div role="group" aria-label="Variant" className="flex flex-wrap rounded-xl border border-line p-0.5">
          {set.map((m, i) => (
            <button
              key={m}
              type="button"
              aria-label={label(items[m - 1])}
              aria-pressed={m === n}
              onClick={() => onStep(m)}
              className={clsx(tool, narrow && 'flex-auto !px-1', toolTone(m === n))}
            >
              <span>{label(items[m - 1])}</span>
              {keys && i < 9 && <Kbd>{i + 1}</Kbd>}
            </button>
          ))}
        </div>
      )}
      {!narrow && toggle}
      <div className={clsx('flex min-w-0 items-center justify-end gap-2', !narrow && 'ml-auto w-96')}>
        {(views.length > 1 || !!it.view) && (
          <Pick
            name="View"
            value={it.view ?? ''}
            all={views}
            text={viewName}
            hint={keys ? 'V' : undefined}
            onPick={view => go({ view })}
          />
        )}
        {(widths.length > 1 || !!it.width) && (
          <Pick
            name="Width"
            value={it.width ?? 0}
            all={widths}
            text={widthName}
            hint={keys ? 'W' : undefined}
            onPick={width => go({ width })}
          />
        )}
        {narrow && toggle}
      </div>
    </div>
  )
}

// All members of a set at once; a press on one opens it alone.
function Side({
  items,
  set,
  n,
  keys,
  narrow,
  onOpen,
}: {
  items: Attachment[]
  set: number[]
  n: number
  keys: boolean
  narrow: boolean
  onOpen: (n: number) => void
}) {
  const width = items[n - 1].width
  const two = !narrow || (!!width && width < NARROW_SHOT)
  return (
    <div
      className={clsx('grid w-full gap-2', two ? 'grid-cols-2' : 'grid-cols-1', narrow && 'h-max auto-rows-max')}
      style={narrow ? undefined : { gridAutoRows: set.length > 2 ? 'calc(50% - 0.25rem)' : '100%' }}
    >
      {set.map((m, i) => (
        <button
          key={m}
          type="button"
          aria-label={'Open ' + label(items[m - 1])}
          onClick={() => onOpen(m)}
          className={clsx(
            'flex min-w-0 cursor-zoom-in flex-col gap-1 rounded-lg border p-1.5',
            !narrow && 'min-h-0',
            m === n ? 'border-accent' : 'border-line',
          )}
        >
          <span className="flex flex-none items-center justify-center gap-2 text-12h font-medium">
            {label(items[m - 1])}
            {keys && i < 9 && <Kbd>{i + 1}</Kbd>}
          </span>
          <FileImg
            src={items[m - 1].url}
            alt={items[m - 1].name}
            wait={<Loading />}
            className={clsx('w-full', !narrow && 'min-h-0 flex-1 object-contain')}
          />
        </button>
      ))}
    </div>
  )
}

const SWIPE_PX = 50

// Whether the touch starts in a box that scrolls sideways itself.
function scrollsSideways(from: EventTarget, box: Element) {
  for (let el = from instanceof Element ? from : null; el && el !== box; el = el.parentElement) {
    if (el.scrollWidth > el.clientWidth && /auto|scroll/.test(getComputedStyle(el).overflowX)) return true
  }
  return false
}

const isPinched = () => (window.visualViewport?.scale ?? 1) > 1

const onViewport = (l: () => void) => {
  window.visualViewport?.addEventListener('resize', l)
  return () => window.visualViewport?.removeEventListener('resize', l)
}

// A one-finger horizontal swipe steps; its touchend is cancelled, so no click zooms or closes.
function useSwipe(zoomed: boolean, { prev, next }: Steps) {
  const from = useRef<{ x: number; y: number } | null>(null)
  return {
    onTouchStart: (e: React.TouchEvent) => {
      const t = e.touches[0]
      const off = e.touches.length > 1 || zoomed || isPinched() || scrollsSideways(e.target, e.currentTarget)
      from.current = off ? null : { x: t.clientX, y: t.clientY }
    },
    onTouchEnd: (e: React.TouchEvent) => {
      const start = from.current
      from.current = null
      if (!start || e.touches.length) return
      const dx = e.changedTouches[0].clientX - start.x
      const dy = e.changedTouches[0].clientY - start.y
      if (Math.abs(dx) < SWIPE_PX || Math.abs(dx) < 2 * Math.abs(dy)) return
      e.preventDefault()
      if (dx < 0) next?.()
      else prev?.()
    },
    onTouchCancel: () => {
      from.current = null
    },
  }
}

const phoneStep =
  'flex min-h-11 cursor-pointer items-center gap-1 px-1 text-14 text-accent aria-disabled:cursor-default aria-disabled:text-faint'

function PhoneBar({ prev, next }: Steps) {
  return (
    <div className="flex flex-none items-center justify-between border-t border-line px-3 py-1 pb-[calc(0.25rem+var(--safe-bottom))]">
      <button
        type="button"
        aria-label="Previous"
        aria-disabled={!prev || undefined}
        onClick={prev}
        className={phoneStep}
      >
        <ChevronLeft className="size-4" /> Prev
      </button>
      <button type="button" aria-label="Next" aria-disabled={!next || undefined} onClick={next} className={phoneStep}>
        Next <ChevronRight className="size-4" />
      </button>
    </div>
  )
}

function PhoneHead({ name, at, onClose }: { name: string; at: string; onClose: () => void }) {
  return (
    <div className="flex min-h-11 flex-none items-center gap-2 border-b border-line pt-[var(--safe-top)] pr-1 pl-3">
      <span className="flex min-w-0 flex-1 font-mono text-12 text-mute">
        <span className="min-w-0 truncate">{name}</span>
        <span className="flex-none tabular-nums">&nbsp;· {at}</span>
      </span>
      <button
        type="button"
        aria-label="Close"
        onClick={onClose}
        className="grid size-11 flex-none cursor-pointer place-items-center"
      >
        <X className="size-4" />
      </button>
    </div>
  )
}

function DeskHead({
  it,
  at,
  wideArg,
  onClose,
  onAnswers,
  prev,
  next,
  keys,
}: Steps & {
  it: Attachment
  at: string
  wideArg?: string
  onClose: () => void
  onAnswers?: () => void
  keys: boolean
}) {
  return (
    <div className="flex h-[49px] flex-none items-center gap-2 border-b border-line bg-bg px-3 phone:h-auto phone:flex-wrap phone:py-1">
      <button
        type="button"
        title="Previous"
        aria-label="Previous"
        aria-disabled={!prev || undefined}
        onClick={prev}
        className={btn}
      >
        <ChevronLeft className="size-4" />
      </button>
      {keys && <Kbd>←</Kbd>}
      <span className="flex-none text-12 text-mute tabular-nums">{at}</span>
      {keys && <Kbd>→</Kbd>}
      <button
        type="button"
        title="Next"
        aria-label="Next"
        aria-disabled={!next || undefined}
        onClick={next}
        className={btn}
      >
        <ChevronRight className="size-4" />
      </button>
      <span
        title={it.name}
        className="min-w-0 flex-1 overflow-hidden text-12h font-medium text-ellipsis whitespace-nowrap phone:order-last phone:basis-full"
      >
        {it.name}
      </span>
      <span className="ml-auto flex flex-none items-center gap-2">
        {wideArg && (
          <Cmd
            cmd="bridge"
            args={{ route: wideArg }}
            size="md"
            icon={<ArrowUpRight className="size-4" />}
            label="Bridge"
            ariaLabel="Open in Bridge"
            title="Open this view in Bridge"
          />
        )}
        {!it.local && (
          <a
            href={fileHref(it.url)}
            target="_blank"
            rel="noreferrer"
            title="Open the raw file"
            aria-label="Open the raw file"
            className={btn}
          >
            <ExternalLink className="size-4" />
          </a>
        )}
        {onAnswers && (
          <button type="button" onClick={onAnswers} className={clsx(tool, 'border-line text-fg')}>
            Answers
            <Kbd>⏎</Kbd>
          </button>
        )}
        <button type="button" title="Close" aria-label="Close" onClick={onClose} className={btn}>
          <X className="size-4" />
        </button>
        {keys && <Kbd>Esc</Kbd>}
      </span>
    </div>
  )
}

function ViewerBody({ items, n, onStep, onClose, onEnter, wideArg, phone, side, onSide }: BodyProps) {
  const root = useRef<HTMLDivElement>(null)
  const [zoom, setZoom] = useState(false)
  const scroller = useRef<HTMLDivElement>(null)
  const img = useRef<HTMLImageElement>(null)
  const anchor = useRef<{ fx: number; fy: number; cx: number; cy: number } | null>(null)
  const panel = usePanel()
  const openKeys = useContext(KeyListContext)
  const it = items[n - 1]
  const set = setOf(items, n)
  const all = side && set.length > 1
  // Side by side shows a whole set, so a step there goes over the sets' first shots.
  const stops = items.map((_, i) => i + 1).filter(i => !side || setOf(items, i)[0] === i)
  const here = stops.indexOf(side ? set[0] : n)
  const prev = stops[here - 1]
  const next = stops[here + 1]
  const steps: Steps = {
    prev: prev === undefined ? undefined : () => onStep(prev),
    next: next === undefined ? undefined : () => onStep(next),
  }
  const zoomed = zoom && !all
  const swipe = useSwipe(zoomed, steps)

  useEffect(() => {
    const was = document.activeElement instanceof HTMLElement ? document.activeElement : null
    root.current?.focus()
    return () => was?.focus()
  }, [])

  const pinched = useSyncExternalStore(onViewport, isPinched)

  // Escape does what Close does, whatever holds the focus.
  const close = useEffectEvent(onClose)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      e.preventDefault()
      close()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  useLayoutEffect(() => {
    const a = anchor.current,
      sc = scroller.current,
      im = img.current
    anchor.current = null
    if (!a || !sc || !im) return
    sc.scrollLeft = a.fx * im.offsetWidth - a.cx
    sc.scrollTop = a.fy * im.offsetHeight - a.cy
  }, [zoom])

  if (!it) return null

  const at = `${n} / ${items.length}`
  const { views, widths } = picks(items, n)
  const tools = set.length > 1 || views.length > 1 || widths.length > 1
  const keys = tools && !panel && !phone

  const toggleZoom = (e: React.MouseEvent) => {
    e.stopPropagation()
    const sc = scroller.current?.getBoundingClientRect()
    const r = img.current?.getBoundingClientRect()
    if (!sc || !r || !img.current?.src) return
    const keyboard = e.detail === 0
    const x = keyboard ? r.left + r.width / 2 : e.clientX
    const y = keyboard ? r.top + r.height / 2 : e.clientY
    anchor.current = {
      fx: (x - r.left) / r.width,
      fy: (y - r.top) / r.height,
      cx: x - sc.left,
      cy: y - sc.top,
    }
    setZoom(!zoom)
  }

  // The keys of a set and its row; false for any other key.
  const own = (e: React.KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return false
    const it = items[n - 1]
    const digit = Number(/^(?:Digit|Numpad)([1-9])$/.exec(e.code)?.[1] ?? 0)
    if (e.code === 'Slash' && e.shiftKey && tools) openKeys()
    else if (digit && set.length > 1 && set[digit - 1]) onStep(set[digit - 1])
    else if (e.code === 'KeyS' && set.length > 1) onSide(!side)
    else if (e.code === 'KeyV' && views.length > 1) onStep(jump(items, n, { view: after(views, it.view ?? '') }))
    else if (e.code === 'KeyW' && widths.length > 1) onStep(jump(items, n, { width: after(widths, it.width ?? 0) }))
    else return false
    return true
  }

  const key = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') return
    e.stopPropagation()
    // A picker's menu is a portal: its keys are its own.
    if (!(e.target instanceof Node) || !e.currentTarget.contains(e.target)) return
    if (own(e)) e.preventDefault()
    else if (e.key === 'ArrowLeft' && prev) onStep(prev)
    else if (e.key === 'ArrowRight' && next) onStep(next)
    else if (e.key === 'Enter' && e.target === root.current && !e.repeat && onEnter) onEnter(n)
    else if (e.key === 'Tab') {
      const f = [
        ...(root.current?.querySelectorAll<HTMLElement>('a[href],button:not([disabled],[aria-disabled])') ?? []),
      ]
      if (!f.length) return e.preventDefault()
      const at = f.findIndex(x => x === document.activeElement)
      let to = at === f.length - 1 ? 0 : at + 1
      if (e.shiftKey) to = at <= 0 ? f.length - 1 : at - 1
      e.preventDefault()
      f[to].focus()
    } else return
    if (e.key !== 'Tab') e.preventDefault()
  }

  const bar = tools && (
    <Tools
      items={items}
      n={n}
      onStep={onStep}
      side={side}
      onSide={onSide}
      keys={keys}
      narrow={panel || !!phone}
      bottom={!!phone}
    />
  )

  const shown =
    it.kind === 'image' ? (
      <button type="button" onClick={toggleZoom} className="group contents">
        <FileImg
          ref={img}
          src={it.url}
          alt={it.name}
          wait={<Loading />}
          className={clsx(
            'rounded-md group-focus-visible:outline-2 group-focus-visible:outline-accent',
            zoom ? 'm-auto max-w-none cursor-zoom-out' : 'max-h-full max-w-full cursor-zoom-in object-contain',
          )}
        />
      </button>
    ) : (
      <div className="mx-auto flex min-h-24 w-full max-w-3xl rounded-lg border border-line bg-panel">
        {it.text === undefined ? <DocBody key={it.url} url={it.url} /> : <Doc text={it.text} />}
      </div>
    )

  return createPortal(
    <div role="presentation" onKeyDown={key} className="fixed inset-0 z-50">
      <div
        ref={root}
        role="dialog"
        aria-modal="true"
        aria-label={it.name}
        data-viewer={tools || undefined}
        tabIndex={-1}
        className="flex size-full flex-col bg-bg outline-none"
      >
        {phone ? (
          <PhoneHead name={it.name} at={at} onClose={onClose} />
        ) : (
          <DeskHead
            it={it}
            at={at}
            wideArg={wideArg}
            onClose={onClose}
            onAnswers={onEnter && (() => onEnter(n))}
            keys={keys}
            {...steps}
          />
        )}
        {!phone && bar}
        <div
          ref={scroller}
          role="presentation"
          {...swipe}
          onClick={e => {
            e.stopPropagation()
            if (e.target === e.currentTarget) onClose()
          }}
          className={clsx(
            'flex min-h-0 flex-1 overflow-auto',
            // A pinched page pans sideways only without these.
            !zoomed && !pinched && 'touch-pan-y touch-pinch-zoom',
            it.kind === 'image' ? !zoomed && !all && 'items-center justify-center' : 'items-start',
            (it.kind === 'doc' || !zoomed) && (panel ? 'p-2' : 'p-4'),
          )}
        >
          {all ? (
            <Side
              items={items}
              set={set}
              n={n}
              keys={keys}
              narrow={panel || !!phone}
              onOpen={m => {
                onSide(false)
                onStep(m)
              }}
            />
          ) : (
            shown
          )}
        </div>
        {phone && bar}
        {phone && <PhoneBar {...steps} />}
      </div>
    </div>,
    document.body,
  )
}
