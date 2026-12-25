import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ArrowUpRight, Maximize, Minimize } from 'lucide-react'
import { useState } from 'react'

import { href, usePanel } from '../lib/route'
import { Dot } from './marks'

import type { Tone } from '../lib/types'

// `compact` is the card in a wide grid, `full` the same card on its own page.
export type CardMode = 'compact' | 'full'

const CAP = 5
const REF = 'font-mono text-meta text-mute'

// Columns of 12 a card asks for at each width; cards of a row then grow to its end, so no row leaves a hole.
const SPAN = {
  3: '[--span:12] @3xl:[--span:6] @7xl:[--span:3]',
  4: '[--span:12] @3xl:[--span:6] @7xl:[--span:4]',
  '4f': '[--span:12] @7xl:[--span:4]',
  5: '[--span:12] @3xl:[--span:6] @7xl:[--span:5]',
  6: '[--span:12] @7xl:[--span:6]',
  8: '[--span:12] @3xl:[--span:6] @7xl:[--span:8]',
  12: '[--span:12]',
}

type WidgetSpan = keyof typeof SPAN

const HEIGHT = {
  plain: 'h-[15.5rem]',
  tall: 'h-[24rem]',
}

// `stretch` makes the cards of a row one height.
export const WideGrid = ({ children, stretch }: { children: ReactNode; stretch?: boolean }) => (
  <div className={clsx('flex flex-wrap content-start gap-4', stretch ? 'items-stretch' : 'items-start')}>
    {children}
  </div>
)

// The first `cap` rows of `list`, `pinned` rows past them taking the last places; `footer` toggles `+N · All` / `Fewer`.
function useFold<T>(list: T[], pinned: T[] = [], pad = 'px-3', cap = CAP) {
  const [expanded, setExpanded] = useState(false)
  let shown = list
  if (!expanded && list.length > cap) {
    shown = list.slice(0, cap)
    const hidden = pinned.filter(p => list.includes(p) && !shown.includes(p))
    hidden.forEach((p, i) => {
      const slot = shown.findLastIndex(s => !pinned.includes(s))
      if (slot >= 0 && i < cap) shown[slot] = p
    })
  }
  const footer =
    list.length > (expanded ? CAP : cap) ? (
      <button
        type="button"
        onClick={() => setExpanded(!expanded)}
        className={clsx(
          'flex h-8 w-full flex-none cursor-pointer items-center border-t border-line text-12 text-mute hover:bg-hover hover:text-fg',
          pad,
        )}
      >
        {expanded ? 'Fewer' : `+${list.length - cap} · All`}
      </button>
    ) : null
  return { shown, expanded, footer }
}

export const FLASH = 'transition-shadow data-[flash]:ring-2 data-[flash]:ring-accent/40 motion-reduce:transition-none'

const HEAD_LINK =
  'inline-flex size-6 flex-none items-center justify-center rounded-md text-mute hover:bg-hover hover:text-fg'

// The icon at the right end of a card's head: the card on its own page, or with `expand` the block over the whole area.
export function OpenLink({
  to,
  label,
  anchor,
  expand,
}: {
  to: string[]
  label: string
  anchor?: string
  expand?: boolean
}) {
  const text = 'Open ' + label
  const Icon = expand ? Maximize : ArrowUpRight
  return (
    <a
      href={href(...to) + (anchor ? '#' + anchor : '')}
      aria-label={text}
      title={text}
      className={HEAD_LINK}
      data-block-open
    >
      <Icon className="size-3.5" />
    </a>
  )
}

// The head icon of an expanded block, back to the page it stands on.
export function CollapseLink({ to, label }: { to: string[]; label: string }) {
  const text = 'Collapse ' + label
  return (
    <a href={href(...to)} aria-label={text} title={text} className={HEAD_LINK}>
      <Minimize className="size-3.5" />
    </a>
  )
}

// A text link at the foot of a card that holds more than it shows, to the same page as its OpenLink.
export function SeeAll({ to, count }: { to: string[]; count?: number }) {
  return (
    <a
      href={href(...to)}
      className="flex h-8 w-full flex-none items-center border-t border-line px-3 text-12 text-accent hover:bg-hover"
    >
      {count === undefined ? 'See all →' : `See all ${count} →`}
    </a>
  )
}

export function CardHead({
  title,
  count,
  right,
  open,
  expand,
  collapse,
  wrap,
}: {
  title: ReactNode
  count?: ReactNode
  right?: ReactNode
  open?: string[]
  expand?: boolean
  collapse?: string[]
  wrap?: boolean // the controls go to a second line instead of squeezing
}) {
  const label = typeof title === 'string' ? title : 'card'
  return (
    <header className={clsx('flex flex-none items-center gap-2 px-3', wrap ? 'min-h-9 flex-wrap py-1' : 'h-9')}>
      <h2 className="min-w-0 truncate text-12h font-semibold">{title}</h2>
      {count !== undefined && <span className="text-12 text-faint">{count}</span>}
      <span className={clsx('ml-auto flex items-center gap-1', wrap && 'flex-wrap')}>
        {right}
        {collapse && <CollapseLink to={collapse} label={label} />}
        {open && <OpenLink to={open} label={label} expand={expand} />}
      </span>
    </header>
  )
}

// A wide card that takes its content's height and shrinks to scroll; for a column or pair of cards beside each other.
export function Pane({
  title,
  count,
  right,
  open,
  className,
  wrap,
  children,
}: {
  title: ReactNode
  count?: ReactNode
  right?: ReactNode
  open?: string[]
  className?: string
  wrap?: boolean
  children: ReactNode
}) {
  return (
    <section className={clsx('card flex min-h-0 min-w-0 flex-col overflow-hidden', className)}>
      <CardHead title={title} count={count} right={right} open={open} wrap={wrap} />
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto border-t border-line">{children}</div>
    </section>
  )
}

// A wide card, 15.5rem high (24rem with `tall`, its content's height with `short`): `items` past CAP fold behind `+N · All`; `full` spans the row with every item, and with `collapse` is a block alone over the area, flat in a panel.
export function Widget({
  id,
  title,
  count,
  right,
  span = 4,
  items,
  empty,
  children,
  tall,
  short,
  open,
  expand,
  collapse,
  mode = 'compact',
  seeAll,
}: {
  id?: string
  title: ReactNode
  count?: ReactNode
  right?: ReactNode
  span?: WidgetSpan
  items?: ReactNode[]
  empty?: string
  children?: ReactNode
  tall?: boolean
  short?: boolean
  open?: string[]
  expand?: boolean
  collapse?: string[]
  mode?: CardMode
  seeAll?: string[]
}) {
  const list = items ?? []
  const full = mode === 'full'
  const panel = usePanel()
  const alone = full && !!collapse
  const { shown, expanded, footer } = useFold(list, [], 'px-3', full ? Infinity : CAP)
  const all = expanded || full
  return (
    <section
      id={id}
      data-sub-block={typeof title === 'string' ? title : 'Card'}
      className={clsx(
        FLASH,
        'flex min-w-0 flex-col overflow-hidden',
        alone && panel ? 'border-b border-line' : 'card',
        alone
          ? 'shrink-0 grow motion-safe:animate-[expand_.18s_cubic-bezier(.2,.8,.2,1)]'
          : ['grow basis-[calc((100%_+_1rem)*var(--span)/12_-_1rem)]', all ? SPAN[12] : SPAN[span]],
        !all && !short && HEIGHT[tall ? 'tall' : 'plain'],
      )}
    >
      <CardHead
        title={title}
        count={count}
        right={right}
        open={full ? undefined : open}
        expand={expand}
        collapse={full ? collapse : undefined}
      />
      <div className="flex min-h-0 flex-1 flex-col border-t border-line">
        {children}
        {shown}
        {items && !list.length && <p className="px-3 py-4 text-12h text-faint">{empty ?? 'Nothing here.'}</p>}
      </div>
      {footer}
      {!full && seeAll && <SeeAll to={seeAll} />}
    </section>
  )
}

// One line of a widget: a tone dot or icon, a mono ref, the title cut to one line and its state at the right.
export function WRow({
  id,
  to,
  onOpen,
  tone,
  lead,
  refText,
  refShrink,
  title,
  right,
  acts,
  tip,
  active,
}: {
  id?: string
  to?: string
  onOpen?: () => void
  active?: boolean
  tone?: Tone
  lead?: ReactNode
  refText?: ReactNode
  refShrink?: boolean // the ref gives way to a title that would be cut to nothing
  title: ReactNode
  right?: ReactNode
  acts?: ReactNode // buttons beside the row's link, never inside it
  tip?: string
}) {
  const row = clsx(
    'flex h-[34px] w-full min-w-0 flex-none items-center gap-2 text-left text-12h transition-colors hover:bg-hover data-[flash]:bg-accent/10 motion-reduce:transition-none',
    'px-3',
    active && 'bg-accent/10 shadow-[inset_2px_0_0_0] shadow-accent',
  )
  const cls = acts ? 'flex h-full min-w-0 flex-1 items-center gap-2 text-left' : row
  const body = (
    <>
      <span className="flex size-4 flex-none items-center justify-center">{lead ?? (tone && <Dot tone={tone} />)}</span>
      {refText && (
        <span className={clsx(REF, refShrink ? 'max-w-[40%] min-w-0 truncate' : 'flex-none')}>{refText}</span>
      )}
      <span className={clsx('flex-1 truncate', refShrink ? 'min-w-[8rem]' : 'min-w-0')}>{title}</span>
      {right && <span className="flex-none text-meta whitespace-nowrap">{right}</span>}
    </>
  )
  const rowId = acts ? undefined : id
  let main: ReactNode
  if (!to && !onOpen)
    main = (
      <div id={rowId} title={tip} className={cls}>
        {body}
      </div>
    )
  else if (!to)
    main = (
      <button
        data-list-row
        id={rowId}
        type="button"
        title={tip}
        onClick={onOpen}
        className={clsx(cls, 'cursor-pointer')}
      >
        {body}
      </button>
    )
  else {
    const external = !to.startsWith('#')
    main = (
      <a
        data-list-row
        id={rowId}
        href={to}
        title={tip}
        target={external ? '_blank' : undefined}
        rel={external ? 'noreferrer' : undefined}
        className={cls}
      >
        {body}
      </a>
    )
  }
  if (!acts) return main
  return (
    <div id={id} className={row}>
      {main}
      <div className="flex flex-none items-center gap-1.5">{acts}</div>
    </div>
  )
}
