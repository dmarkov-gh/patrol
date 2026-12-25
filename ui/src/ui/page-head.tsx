import clsx from 'clsx'
import { ArrowLeft, type LucideIcon } from 'lucide-react'
import {
  createContext,
  Fragment,
  type MouseEvent,
  type ReactNode,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'

import { hasCost, type Totals } from '../lib/cards'
import { href, usePanel } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { InfoChip } from './cost-chip'
import { type ActList, Actions, type MenuItem } from './menu'

// `icon` is the icon of the page the crumb links to; it shows beside the text; all crumbs but the last shrink to it when the head overflows.
export type Crumb = { label: string; to: string[]; anchor?: string; icon?: LucideIcon }

// The ancestors of the routed page, outermost first; the app shell sets it from the route.
export const CrumbsContext = createContext<Crumb[]>([])

const NO_MENU: MenuItem[] = []

// The page-level items of the head's `⋯` (the pin item), set by the app shell from the route.
export const PageMenuContext = createContext<MenuItem[]>(NO_MENU)

// The Bridge shell's: takes every action of the page's head. Null in Lookout and the UI kit.
export const HeadActsContext = createContext<((acts: ActList) => void) | null>(null)

type PageHeadProps = {
  title: ReactNode
  crumbs?: Crumb[]
  right?: ReactNode
  acts?: ActList // buttons of the head, each repeated first in `⋯`, before the page-level items
  menu?: false // skip the page-level items: the page draws them elsewhere
  onMenuClose?: (e: Event) => void
  meta?: ReactNode
  wrap?: boolean
  icon?: LucideIcon
  lead?: ReactNode
  stack?: boolean // crumbs, lead and right on line 1, the whole title on line 2, meta as wrapping chips on line 3
  fit?: boolean // with stack: line 1 never wraps, the crumbs truncate to fit `lead` and `right`
}

// Levels from which a panel folds the middle ones: three fit the 430 width.
const FOLD_AT = 4

const crumbHref = (c: Crumb) => href(...c.to) + (c.anchor ? '#' + c.anchor : '')

// Back steps to the previous app entry; without one, or with one `to` turns down by its hash, it follows the link to
// the parent.
export function goBack(to?: (hash: string) => boolean): boolean {
  if (typeof NavigateEvent === 'undefined' || !navigation.canGoBack) return false
  const cur = navigation.currentEntry
  const prev = cur && navigation.entries()[cur.index - 1]
  if (!prev?.url) return false
  const url = new URL(prev.url)
  if (url.origin !== location.origin || url.pathname !== location.pathname) return false
  if (to && !to(url.hash)) return false
  history.back()
  return true
}

function backClick(e: MouseEvent<HTMLAnchorElement>) {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
  if (goBack()) e.preventDefault()
}

function CrumbRow({ chain, panel, compact, fit }: { chain: Crumb[]; panel: boolean; compact: boolean; fit?: boolean }) {
  const fold = panel && chain.length >= FOLD_AT
  const shown = fold ? [chain[0], chain[chain.length - 1]] : chain
  const hidden = chain
    .slice(1, -1)
    .map(m => m.label)
    .join(' › ')
  return (
    <nav aria-label="Breadcrumbs" className="flex min-w-0 items-center gap-1 text-body text-mute">
      {shown.map((c, i) => {
        const last = i === shown.length - 1
        const Icon = c.icon
        return (
          <Fragment key={i}>
            {i > 0 && <span aria-hidden="true">›</span>}
            {fold && i === 1 && (
              <>
                <span title={hidden}>…</span>
                <span aria-hidden="true">›</span>
              </>
            )}
            {Icon && compact && !last ? (
              <a href={crumbHref(c)} title={c.label} aria-label={c.label} className="flex-none hover:text-fg">
                <Icon className="size-3.5" />
              </a>
            ) : (
              <a
                href={crumbHref(c)}
                className={clsx(
                  'group inline-flex items-center gap-1 hover:text-fg',
                  last || fit ? 'min-w-0' : 'flex-none',
                )}
              >
                {Icon && <Icon className="size-3.5 flex-none" />}
                <span className={clsx('group-hover:underline', last || fit ? 'truncate' : 'whitespace-nowrap')}>
                  {c.label}
                </span>
              </a>
            )}
          </Fragment>
        )
      })}
      <span aria-hidden="true">›</span>
    </nav>
  )
}

function BackLink({ to }: { to: Crumb }) {
  return (
    <a
      href={crumbHref(to)}
      onClick={backClick}
      title="Back"
      aria-label="Back"
      className="flex size-6 flex-none items-center justify-center rounded-md text-mute hover:bg-hover hover:text-fg"
    >
      <ArrowLeft className="size-3.5" />
    </a>
  )
}

// The head's chips line, flat or stacked: each truthy item as a chip.
export function HeadChips({ items }: { items: ReactNode[] }) {
  return (
    <>
      {items.filter(Boolean).map((x, n) => (
        <span key={n} className="inline-flex max-w-full items-center rounded-md bg-hover px-2 py-0.5 break-words">
          {x}
        </span>
      ))}
    </>
  )
}

const CHIP_GAP = 6
const INFO_ICON_W = 24

const chipClass = 'inline-flex flex-none items-center rounded-md bg-hover px-2 py-0.5 whitespace-nowrap'

// One nowrap chips line: `keep` chips stay; of `items` the leading ones that fit stay and the rest go to the info panel.
export function ChipLine({
  keep,
  items,
  stats,
  now,
}: {
  keep?: ReactNode[]
  items: ReactNode[]
  stats?: Totals
  now: number
}) {
  const kept = (keep ?? []).filter(Boolean)
  const list = items.filter(Boolean)
  const totals = hasCost(stats)
  const line = useRef<HTMLDivElement>(null)
  const [shown, setShown] = useState(list.length)
  const measured = useRef(list.length)
  const measure = () => {
    const el = line.current
    if (!el) return
    const width = (c: Element) => (c instanceof HTMLElement ? c.offsetWidth : 0)
    const keptW = Array.from(el.querySelectorAll('[data-keep]')).map(width)
    const itemW = Array.from(el.querySelectorAll('[data-item]')).map(width)
    const info = el.querySelector('[data-info]')
    const trigger = info ? width(info) : INFO_ICON_W
    const upto = (k: number) => [...keptW, ...itemW.slice(0, k)].reduce((s, w) => s + w + CHIP_GAP, -CHIP_GAP)
    const room = el.clientWidth
    let k = itemW.length
    if (upto(k) + (totals ? CHIP_GAP + trigger : 0) > room) {
      k = 0
      while (k < itemW.length && upto(k + 1) + CHIP_GAP + trigger <= room) k++
    }
    if (k !== measured.current) noteUpdate('ChipLine')
    measured.current = k
    setShown(k)
  }
  useLayoutEffect(measure)
  useLayoutEffect(() => {
    const el = line.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  })
  const cut = Math.min(shown, list.length)
  const chip = (x: ReactNode, key: string, attr: Record<string, boolean>, hidden = false) => (
    <span
      key={key}
      {...attr}
      aria-hidden={hidden || undefined}
      className={clsx(chipClass, hidden && 'pointer-events-none invisible absolute')}
    >
      {x}
    </span>
  )
  return (
    <div
      ref={line}
      data-testid="chip-line"
      className="relative flex w-full min-w-0 flex-nowrap items-center gap-1.5 overflow-hidden text-meta text-mute"
    >
      {kept.map((x, n) => chip(x, 'k' + n, { 'data-keep': true }))}
      {list.map((x, n) => chip(x, 'i' + n, { 'data-item': true }, n >= cut))}
      {(totals || cut < list.length) && (
        <div data-info className="ml-auto flex flex-none items-center">
          <InfoChip
            stats={stats}
            now={now}
            rest={list.slice(cut).map((x, n) => (
              <span key={n} className={chipClass}>
                {x}
              </span>
            ))}
          />
        </div>
      )}
    </div>
  )
}

// Whether the head's first line is too narrow: it scrolls, its title is cut, or its stacked children wrap.
function overflows(line: HTMLElement, stack?: boolean, wrap?: boolean): boolean {
  if (line.scrollWidth > line.clientWidth) return true
  if (stack) {
    const [first, ...rest] = Array.from(line.children).filter(c => c instanceof HTMLElement)
    // Children are centred on the row, so their tops differ; a wrapped one starts below the first's bottom.
    return !!first && first.offsetHeight > 0 && rest.some(c => c.offsetTop >= first.offsetTop + first.offsetHeight)
  }
  const h1 = line.querySelector('h1')
  return !!h1 && (h1.scrollWidth > h1.clientWidth || (!!wrap && h1.scrollHeight > h1.clientHeight))
}

// True while the head's first line overflows; once set it holds until the line grows past its width at overflow.
function useOverflow(on: boolean, stack?: boolean, wrap?: boolean) {
  const ref = useRef<HTMLDivElement>(null)
  const [over, setOver] = useState(false)
  const limit = useRef(0)
  const measured = useRef(false)
  const measure = () => {
    const el = ref.current
    if (!el || !on) return
    const width = el.clientWidth
    const full = overflows(el, stack, wrap)
    if (full) limit.current = width
    const next = full || (measured.current && width <= limit.current)
    if (next !== measured.current) noteUpdate('PageHead.useOverflow')
    measured.current = next
    setOver(next)
  }
  useLayoutEffect(measure)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || !on || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    for (const c of Array.from(el.children)) ro.observe(c)
    return () => ro.disconnect()
  })
  return [ref, over && on] as const
}

export function PageHead({
  title,
  crumbs,
  right,
  acts,
  menu,
  onMenuClose,
  meta,
  wrap,
  icon: Icon,
  lead,
  stack,
  fit,
}: PageHeadProps) {
  const inherited = useContext(CrumbsContext)
  const pageMenu = useContext(PageMenuContext)
  const panel = usePanel()
  const items = menu === false ? NO_MENU : pageMenu
  const all = [...(acts ?? []), ...items]
  const report = useContext(HeadActsContext)
  useEffect(() => report?.(all))
  useEffect(() => () => report?.([]), [report])
  const tools = (right || all.some(Boolean)) && (
    <>
      {right}
      <Actions acts={all} spacer={false} onMenuClose={onMenuClose} />
    </>
  )
  const chain = crumbs ?? inherited
  const parent = chain[chain.length - 1]
  const line = chain.length > 0
  const [lineRef, compact] = useOverflow(line && chain.some(c => c.icon), stack, wrap)
  if (stack)
    return (
      <div data-page-head className="flex min-w-0 flex-col gap-1.5 pb-2">
        <div
          ref={lineRef}
          className={clsx('flex min-h-8 min-w-0 items-center gap-x-2 gap-y-1', fit ? 'flex-nowrap' : 'flex-wrap')}
        >
          <div className="flex min-w-0 items-center gap-1.5">
            {parent && panel && <BackLink to={parent} />}
            {line && <CrumbRow chain={chain} panel={panel} compact={compact} fit={fit} />}
            {lead}
          </div>
          {tools && (
            <div
              data-key-acts
              className={clsx('ml-auto flex items-center justify-end gap-1.5', fit ? 'flex-none' : 'min-w-0 flex-wrap')}
            >
              {tools}
            </div>
          )}
        </div>
        <h1 className="min-w-0 text-15 leading-snug font-semibold tracking-tight break-words">{title}</h1>
        {meta && <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-meta text-mute">{meta}</div>}
      </div>
    )
  return (
    <div data-page-head className="flex min-w-0 flex-col gap-1.5 pb-2">
      <div className="flex min-h-8 min-w-0 items-center gap-1.5">
        <div
          ref={lineRef}
          className={clsx('flex min-w-0 flex-1 items-center gap-x-1.5 gap-y-0.5', !line && 'flex-wrap')}
        >
          {parent && panel && <BackLink to={parent} />}
          {line && <CrumbRow chain={chain} panel={panel} compact={compact} />}
          {lead}
          {!lead && Icon && <Icon className="size-4 flex-none text-faint" />}
          <h1
            className={clsx(
              'max-w-full min-w-0 text-15 font-semibold tracking-tight',
              wrap ? 'line-clamp-2' : 'truncate',
            )}
          >
            {title}
          </h1>
        </div>
        {tools && (
          <div data-key-acts className="flex flex-none items-center gap-1.5">
            {tools}
          </div>
        )}
      </div>
      {meta && <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-meta text-mute">{meta}</div>}
    </div>
  )
}
