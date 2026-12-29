import type { KeyboardEvent, ReactNode } from 'react'

import clsx from 'clsx'
import { Hand } from 'lucide-react'
import { useReducedMotion } from 'motion/react'
import { createContext, useContext, useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal, flushSync } from 'react-dom'

import { composing, keyHintsOn, PaletteContext, useKeptScroll } from '../app/hooks'
import { run } from '../lib/api'
import { match } from '../lib/board'
import { fullPhone } from '../lib/entry'
import { usePanel, useWindowWidth } from '../lib/route'
import { shownRows } from '../lib/rows'
import { useAvailable, usePageClock } from '../lib/store'
import { copyToClipboard } from './clipboard'
import { armedTone, useArm } from './cmd'
import { DeskRecordRows, deskLevelOf, FOCUSABLE } from './desk-keys'
import { formStart } from './form-keys'
import { useUnseen } from './held'
import { KeyCue } from './key-cue'
import { Age, Kbd, Until } from './marks'
import { BottomFade, TopFade, useEdges } from './scroll-fade'
import { ShowMore } from './windowed-list'

import type { PageBlock } from '../app/blocks'
import type { KeyAnswer } from '../app/key-echo'
import type { Tone } from '../lib/types'
import type { MenuItem } from './menu'

export { useUnseen }

const toneOf = (tone?: Tone) => tone && ['t-' + tone, 'tone']

const STRIP_WIDTH = 32
const SLIDE_MS = 160

// The desk record's width in rem on a page `strip` rem wide: what the list's clamp below and the gap leave.
export const deskRecordRem = (strip: number) => strip - Math.min(42, Math.max(34, strip - 57.5)) - 0.75

// A page's keyboard desk: a list on the left, the picked record on the right, the focused block's keys always in view.
// It fills the page's rest under the hero, never lower than 18rem: a taller hero shrinks and scrolls inside its box.
export function DeskFrame({
  label,
  tabs,
  list,
  detail,
  footer,
  keep,
  onList,
  onDetail,
  onBack,
  away,
  strip,
}: {
  label: string
  strip?: ReactNode // stands in the list's place, which stays mounted but unseen, and gives the record the rest
  keep?: string // keeps the list's scroll per history entry under this key
  tabs: ReactNode
  list: ReactNode
  detail: ReactNode
  footer: ReactNode
  onList?: () => void
  onDetail?: () => void
  onBack?: () => void // Esc in a field of the record, unless the field took it
  away?: boolean // another block has the keys, so the marked pane goes quiet
}) {
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return
    if (!(e.target instanceof HTMLElement) || !e.target.matches('input, textarea, select')) return
    const level = deskLevelOf(e.target)
    if (level) {
      e.preventDefault()
      if (!e.repeat && !composing(e.nativeEvent)) level.escape()
      return
    }
    if (!onBack) return
    e.preventDefault()
    e.target.blur()
    onBack()
  }
  const box = useKeptScroll(keep)
  const column = useRef<HTMLDivElement>(null)
  const record = useRef<HTMLDivElement>(null)
  const calm = useReducedMotion()
  const wide = !!strip
  const drawnWide = useRef(wide)
  // The record slides from its old place.
  const slide = useEffectEvent(() => {
    if (drawnWide.current === wide) return
    drawnWide.current = wide
    const d = (column.current?.offsetWidth ?? 0) - STRIP_WIDTH
    if (calm || d <= 0) return
    record.current?.animate?.([{ transform: `translateX(${wide ? d : -d}px)` }, { transform: 'none' }], {
      duration: SLIDE_MS,
      easing: 'ease-out',
    })
  })
  useLayoutEffect(() => slide(), [wide])
  return (
    <section
      aria-label={label}
      data-desk
      data-away={away || undefined}
      className="flex min-h-72 min-w-0 flex-1 flex-col gap-2 overflow-x-clip bg-bg px-3 pt-3 font-mono text-body"
    >
      <div className="relative flex min-h-0 flex-1 gap-3">
        {strip && <div className="flex flex-none pt-2.5 pb-1">{strip}</div>}
        <div
          ref={column}
          data-page-block={wide ? undefined : 'list'}
          inert={wide}
          onFocus={onList}
          className={clsx(
            'flex w-[clamp(34rem,100%-57.5rem,42rem)] flex-none flex-col gap-2',
            wide && 'invisible absolute inset-y-0 left-0',
          )}
        >
          {tabs}
          <div ref={box} className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pt-2.5 pb-1">
            {list}
          </div>
        </div>
        <div
          ref={record}
          data-desk-detail
          role="presentation"
          tabIndex={-1}
          onFocus={onDetail}
          onKeyDown={onKeyDown}
          className="flex min-w-0 flex-1 flex-col gap-4 overflow-y-auto bg-bg pt-2.5 pb-1 outline-none [container:detail/size]"
        >
          {detail}
        </div>
      </div>
      {footer}
    </section>
  )
}

// The highlight of a key shown on its control.
const LIT =
  '[&>kbd]:border-accent/60 [&>kbd]:bg-linear-to-br [&>kbd]:from-accent/10 [&>kbd]:via-accent/35 [&>kbd]:to-accent/10 [&>kbd]:text-accent'

const NARROW_CAP =
  '[@container_detail_(max-width:28rem)]:[&>kbd]:h-4 [@container_detail_(max-width:28rem)]:[&>kbd]:px-[3px]'
const NARROW_TAB = '[@container_detail_(max-width:28rem)]:gap-1 [@container_detail_(max-width:28rem)]:px-0.5'

// A key's cap on its control, smaller in a narrow record.
export const recordKey = (keys: string) =>
  keyHintsOn() && (
    <span aria-hidden data-cap className={clsx('inline-flex flex-none', NARROW_CAP, LIT)}>
      <Kbd>{keys}</Kbd>
    </span>
  )

// The key that stops what the controls under it run; set around a desk record's head.
export const HaltCap = createContext<string | undefined>(undefined)

// A control of an icon and its key.
export function DeskKeyButton({
  keys,
  label,
  icon,
  pressed,
  onPress,
}: {
  keys: string
  label: string
  icon: ReactNode
  pressed?: boolean
  onPress: () => void
}) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      aria-pressed={pressed}
      onClick={onPress}
      className={clsx(
        'inline-flex h-6 cursor-pointer items-center gap-1 rounded px-1 text-mute hover:bg-hover hover:text-fg',
        pressed && 'bg-hover text-fg',
      )}
    >
      {icon}
      {recordKey(keys)}
    </button>
  )
}

// A count inside the tab; `label` says it in words.
export type DeskTabMark = { count: number; tone: Tone; label: string }

// hot: the count waits for the user; `tone` colours it instead.
export type DeskTab = {
  id: string
  label: string
  count?: number
  hot?: boolean
  tone?: Tone
  mark?: DeskTabMark
  badge?: string // a gilt mark beside the label
  keys?: string
  modes?: {
    items: { id: string; label: string; count?: number }[]
    value: string
    key: string
    onPick: (id: string) => void
  }
}

// The indexes of the tabs `room` has no place for beside `more`, the `+N` button; those of `stays` are never among them.
export function fitTabs(widths: number[], room: number, more: number, stays: number[]): number[] {
  if (room <= 0 || widths.reduce((sum, w) => sum + w, 0) <= room) return []
  let used = stays.reduce((sum, n) => sum + (widths[n] ?? 0), more)
  const hidden: number[] = []
  widths.forEach((w, n) => {
    if (stays.includes(n)) return
    if (!hidden.length && used + w <= room) used += w
    else hidden.push(n)
  })
  return hidden
}

const STRIP_GAP = 2

// `overflow`: one line, the tabs that do not fit listed behind `+N`, never the active one or one with its own key.
export function DeskTabs({
  label,
  tabs,
  value,
  onPick,
  right,
  turnKeys,
  overflow,
  modesRight,
}: {
  label: string
  tabs: DeskTab[]
  value: string
  onPick: (id: string) => void
  right?: ReactNode
  modesRight?: ReactNode
  turnKeys?: [previous: string, next: string]
  overflow?: boolean
}) {
  const box = useRef<HTMLDivElement>(null)
  const [hidden, setHidden] = useState<number[]>([])
  const [menu, setMenu] = useState<DOMRect>()
  const stays = tabs.flatMap((t, n) => (t.id === value || t.keys ? [n] : [])).join(' ')
  const sizes = tabs.map(t => `${t.id}:${t.count ?? ''}:${t.badge ?? ''}:${t.mark?.count ?? ''}`).join(' ')
  useLayoutEffect(() => {
    const el = box.current
    if (!overflow || !el) return
    const drawn = [...el.querySelectorAll<HTMLElement>('[data-tab]')]
    const widthOf = (part: string) => {
      const at = el.querySelector<HTMLElement>(part)
      return at ? at.offsetWidth + STRIP_GAP : 0
    }
    const measure = () => {
      const room = el.clientWidth && el.clientWidth - widthOf('[data-turn]') + STRIP_GAP
      const widths = drawn.map(t => t.offsetWidth + STRIP_GAP)
      const next = fitTabs(widths, room, widthOf('[data-more]'), stays.split(' ').map(Number))
      setHidden(was => (was.join() === next.join() ? was : next))
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    drawn.forEach(t => ro.observe(t))
    return () => ro.disconnect()
  }, [overflow, sizes, stays])
  const group = (
    <div
      role="group"
      aria-label={label}
      className={clsx('flex min-w-0 items-center gap-0.5', !overflow && 'flex-wrap')}
    >
      {tabs.map((t, n) => (
        <DeskTabItem
          key={t.id}
          tab={t}
          on={t.id === value}
          strip={overflow}
          away={hidden.includes(n)}
          onPick={() => onPick(t.id)}
        />
      ))}
    </div>
  )
  const turn = turnKeys && recordKey(turnKeys.join(' '))
  const away = tabs.filter((_, n) => hidden.includes(n))
  const tones = away.map(t => (t.count ? countTone(t) : undefined) ?? t.mark?.tone)
  const awayTone = tones.includes('you') ? 'you' : tones.find(Boolean)
  const current = tabs.find(t => t.id === value)
  const modes = current?.modes
  const strip = (
    <div className={clsx('flex min-h-7 flex-none items-center', overflow ? 'min-w-0 gap-x-0.5' : 'flex-wrap gap-x-1')}>
      {overflow ? (
        <div ref={box} className="relative flex min-w-0 flex-1 items-center gap-0.5">
          {group}
          <button
            type="button"
            data-more
            data-more-views={hidden.length ? '' : undefined}
            inert={!hidden.length}
            title="Views that do not fit"
            aria-haspopup="menu"
            onClick={e => setMenu(e.currentTarget.getBoundingClientRect())}
            className={clsx(
              'inline-flex h-6 flex-none cursor-pointer items-center gap-1 rounded px-1 text-12h text-mute hover:bg-hover hover:text-fg',
              !hidden.length && 'invisible absolute top-0 left-0',
            )}
          >
            <span className={clsx('tabular-nums', toneOf(awayTone))}>+{hidden.length}</span>
            {recordKey('=')}
          </button>
          {turn && (
            <span data-turn className="inline-flex flex-none">
              {turn}
            </span>
          )}
        </div>
      ) : (
        <>
          {group}
          {turn}
        </>
      )}
      {right && <div className={clsx('ml-auto flex items-center', !overflow && 'gap-1')}>{right}</div>}
      {menu && hidden.length > 0 && (
        <DeskMenu
          title="Views"
          near={menu}
          inset={0}
          items={away.map((t, n) => ({
            label: t.count === undefined ? t.label : `${t.label} ${t.count}`,
            tone: tones[n],
            onSelect: () => onPick(t.id),
          }))}
          onClose={() => setMenu(undefined)}
        />
      )}
    </div>
  )
  // A fragment around the strip in both cases: it stays mounted, so its measuring holds.
  const parts = (
    <>
      {strip}
      {current && modes && (
        <div className="-mt-1 flex h-6 flex-none items-center gap-0.5">
          <div role="group" aria-label={`${current.label} modes`} className="flex items-center gap-0.5">
            {modes.items.map(m => {
              const picked = m.id === modes.value
              return (
                <button
                  key={m.id}
                  type="button"
                  aria-label={m.label}
                  aria-pressed={picked}
                  onClick={() => modes.onPick(m.id)}
                  className={clsx(
                    'inline-flex h-6 cursor-pointer items-center gap-1.5 rounded px-1.5 text-12h whitespace-nowrap',
                    picked ? 'bg-hover text-fg' : 'text-mute hover:text-fg',
                  )}
                >
                  {m.label}
                  {m.count !== undefined && <span className="text-faint tabular-nums">{m.count}</span>}
                </button>
              )
            })}
          </div>
          {recordKey(modes.key)}
          {modesRight && <div className="ml-auto flex items-center">{modesRight}</div>}
        </div>
      )}
    </>
  )
  // Overflowing tabs head a desk's list column, whose first block they are.
  if (!overflow) return parts
  return (
    <div data-list-block="tabs" className="flex flex-none flex-col gap-2">
      {parts}
    </div>
  )
}

const countTone = (t: DeskTab): Tone | undefined => t.tone ?? (t.hot ? 'you' : undefined)

function DeskTabItem({
  tab,
  on,
  strip,
  away,
  onPick,
}: {
  tab: DeskTab
  on: boolean
  strip?: boolean
  away: boolean // behind `+N`: still drawn, to be measured
  onPick: () => void
}) {
  const { label, count, keys, mark, badge } = tab
  return (
    <button
      type="button"
      data-tab
      inert={away}
      aria-pressed={on}
      onClick={onPick}
      className={clsx(
        'inline-flex h-6 cursor-pointer items-center gap-1.5 rounded text-12h transition-colors motion-reduce:transition-none',
        strip ? 'flex-none px-1.5 whitespace-nowrap' : 'max-w-full px-2',
        on ? 'bg-accent/15 text-accent' : 'text-mute hover:text-fg',
        keys && NARROW_TAB,
        away ? 'invisible absolute top-0 left-0' : 'relative',
      )}
    >
      {keys && recordKey(keys)}
      <span className="truncate">{label}</span>
      {count !== undefined && (
        <span className={clsx('tabular-nums', toneOf(countTone(tab)) ?? 'text-faint')}>{count}</span>
      )}
      {badge && (
        <span className="flex h-3.5 flex-none items-center rounded-full border border-[var(--gilt)] bg-[var(--gilt)]/10 px-1 text-9 font-semibold text-[var(--gilt)]">
          {badge}
        </span>
      )}
      {mark && (
        <span
          role="img"
          aria-label={mark.label}
          title={mark.label}
          className={clsx(
            `t-${mark.tone}`,
            'badge-t flex h-3.5 min-w-3.5 flex-none items-center justify-center rounded-full px-1 text-9 font-semibold tabular-nums',
          )}
        >
          {mark.count}
        </span>
      )}
    </button>
  )
}

// A button that shows its key: `tone` tints the label.
export function DeskButton({
  keys,
  label,
  tone,
  pressed,
  title,
  className,
  quiet,
  armed,
  onPress,
}: {
  keys: string
  label: ReactNode
  tone?: Tone
  pressed?: boolean
  title?: string
  className?: string
  quiet?: boolean // a footer's hint, its cap unlit
  armed?: boolean // its second press waits, in `tone`
  onPress?: () => void // none: a key that is only named
}) {
  const cls = clsx(
    'inline-flex h-6 min-w-0 items-center gap-1.5 rounded px-1',
    toneOf(tone),
    armed && 'armed',
    className,
  )
  const body = (
    <>
      <span className={clsx('inline-flex flex-none', onPress && !quiet && LIT)}>
        <Kbd>{keys}</Kbd>
      </span>
      <span className="min-w-0 truncate">{label}</span>
    </>
  )
  const tip = title ?? (typeof label === 'string' ? label : undefined)
  if (!onPress)
    return (
      <span title={tip} className={cls}>
        {body}
      </span>
    )
  return (
    <button
      type="button"
      title={tip}
      aria-pressed={pressed}
      data-armed={armed ? armedTone(tone) : undefined}
      onClick={onPress}
      className={clsx(cls, 'cursor-pointer hover:bg-hover hover:text-fg')}
    >
      {body}
    </button>
  )
}

// The unfolded lengths of a desk's list panes by id, and the pane whose Show more is picked.
export const DeskFolds = createContext<{
  limits: Record<string, number>
  setLimit: (pane: string, n: number) => void
  picked?: string
  hot: boolean
} | null>(null)

// A pane with its title in its top border. `rows` past the window fold behind Show more; the one at `reveal` always
// shows. `block` makes it a page block; `ownKeys` are the codes it keeps from the desk; `paper` draws it as a sheet.
export function DeskPane({
  id,
  block,
  ownKeys,
  title,
  tip,
  tone,
  count,
  right,
  on,
  rows,
  reveal = -1,
  empty,
  className,
  paper,
  paneId,
  jumpCap,
  children,
}: {
  paneId?: string
  jumpCap?: '⇧J' | '⇧K' // the key that jumps here
  id?: string
  block?: PageBlock
  ownKeys?: string
  title: ReactNode
  tip?: string // the title in full, shown when it is cut
  tone?: Tone
  count?: ReactNode
  right?: ReactNode
  on?: boolean
  rows?: ReactNode[]
  reveal?: number
  empty?: string
  className?: string
  paper?: boolean
  children?: ReactNode
}) {
  const folds = useContext(DeskFolds)
  const held = folds && paneId ? { ...folds, paneId } : undefined
  const [own, setOwn] = useState(shownRows)
  const limit = held ? (held.limits[held.paneId] ?? shownRows()) : own
  const shown = rows?.slice(0, Math.max(limit, reveal + 1)) ?? []
  const hidden = (rows?.length ?? 0) - shown.length
  const list = useRef<HTMLUListElement>(null)
  // A revealed row stays drawn once the pick leaves it.
  useLayoutEffect(() => {
    if (held && reveal >= limit) held.setLimit(held.paneId, reveal + 1)
  })
  const more = () => {
    const from = shown.length
    if (!held) return setOwn(from + shownRows())
    flushSync(() => held.setLimit(held.paneId, from + shownRows()))
    list.current?.querySelectorAll<HTMLElement>('[data-desk-row]')[from]?.click()
  }
  const cap = jumpCap && recordKey(jumpCap)
  return (
    <section
      id={id}
      data-page-block={block}
      data-list-block={block ? undefined : 'group'}
      data-own-keys={ownKeys}
      data-on={on || undefined}
      className={clsx(
        'relative flex min-w-0 flex-col rounded-lg border pt-3 transition-colors duration-150 data-[flash]:border-accent motion-reduce:transition-none',
        paper && ['paper', on && 'border-accent in-data-away:border-accent/35'],
        !paper &&
          (on ? 'border-accent bg-accent/5 in-data-away:border-accent/35 in-data-away:bg-transparent' : 'border-line'),
        className ?? 'flex-none',
      )}
    >
      <div className="absolute inset-x-3 -top-3 flex h-6 items-center justify-between gap-3 text-12">
        <h2 className="flex min-w-0 items-center gap-2 bg-bg px-1.5">
          <span className={clsx('min-w-0 truncate', toneOf(tone))} title={tip}>
            {title}
          </span>
          {count !== undefined && <span className="flex-none text-faint tabular-nums">{count}</span>}
        </h2>
        {(cap || right) && (
          <div data-desk-skip data-desk-tabs className="flex flex-none items-center gap-1 bg-bg px-1">
            {cap}
            {right}
          </div>
        )}
      </div>
      {rows && (
        <ul ref={list} className="pb-1.5">
          {shown}
          {!rows.length && <li className="px-3 pb-1 text-12h text-faint">{empty ?? 'Nothing here.'}</li>}
        </ul>
      )}
      {hidden > 0 && (
        <ShowMore
          hidden={hidden}
          onShow={more}
          rowKey={held && `more:${held.paneId}`}
          on={held && held.picked === held.paneId}
          hot={held?.hot}
        />
      )}
      {children}
    </section>
  )
}

export type DeskFeedProps = { open: boolean; onToggle: () => void }

// The live feed of a record; `open` gives it the record's room, closed it is its head alone.
export function DeskFeedPane({
  count,
  open,
  onToggle,
  children,
}: DeskFeedProps & { count?: number; children: ReactNode }) {
  return (
    <DeskPane
      block="activity"
      ownKeys="Escape"
      title="Activity"
      count={count}
      right={<DeskButton keys="v" label={open ? 'less' : 'more'} pressed={open} onPress={onToggle} />}
      className={open ? 'min-h-28 flex-1 [@container_detail_(min-height:42rem)]:min-h-52' : 'flex-none'}
    >
      {open && (
        <div data-desk-body className="min-h-0 flex-1 overflow-y-auto rounded-b-lg">
          <DeskRecordRows.Provider value={null}>{children}</DeskRecordRows.Provider>
        </div>
      )}
    </DeskPane>
  )
}

// `in 5m`, or `now` under a minute.
export function Ahead({ epoch }: { epoch: number }) {
  const now = usePageClock()
  return (
    <>
      {epoch - now >= 60 && 'in '}
      <Until epoch={epoch} />
    </>
  )
}

// False until a desk's first frame: a row that arrives after it fades in.
export const DeskDrawn = createContext(true)

// One line of a pane: its ref, title, mark, state word and age. The title gives way first, down to 12
// letters, then the mark and the state. `on` is the picked row, `hot` while its block has focus.
export function DeskRow({
  rowKey,
  id,
  refText,
  title,
  mark,
  state,
  tone,
  at,
  due,
  log,
  live,
  on,
  hot,
  indent,
  dim,
  onPick,
  onMenu,
}: {
  rowKey?: string // of a row the desk's arrows pick
  id?: string
  refText: string
  title: string
  mark?: ReactNode
  state: string
  tone: Tone
  at?: number
  due?: number // a future time in place of the age
  log?: boolean // the ref is the row's type, and `due` reads `in …`
  live?: boolean // `state` depends on when the page is read
  on?: boolean
  hot?: boolean
  indent?: boolean
  dim?: boolean
  onPick: () => void
  onMenu?: () => void
}) {
  const drawn = useContext(DeskDrawn)
  const [fades] = useState(drawn)
  const Left = log ? Ahead : Until
  return (
    // A group's first row scrolls into sight with the pane's title over it.
    <li className={clsx('@container/row first:*:scroll-mt-7', fades && 'motion-safe:animate-[enter_.18s_ease-out]')}>
      <button
        type="button"
        id={id}
        data-list-row
        data-desk-row={rowKey}
        aria-current={on || undefined}
        title={on ? undefined : `${refText} ${title}`.trim()}
        data-tip-side
        onClick={onPick}
        onContextMenu={e => {
          if (!onMenu) return
          e.preventDefault()
          onMenu()
        }}
        className={clsx(
          'flex h-7 w-full cursor-pointer scroll-mb-16 items-center gap-2 px-3 text-left transition-colors duration-100 outline-none focus-visible:outline-none data-[flash]:bg-accent/25 motion-reduce:transition-none',
          indent && 'pl-7',
          on && (hot ? 'bg-accent/15' : 'bg-hover'),
          !on && 'hover:bg-hover/60',
        )}
      >
        <span
          data-tip-part
          className={clsx(
            'max-w-[40%] flex-none truncate text-12h empty:hidden',
            on || log ? 'text-accent' : 'text-mute',
          )}
        >
          {refText}
        </span>
        <span data-tip-part className={clsx('min-w-[12ch] flex-1 truncate', dim && !on && 'text-mute')}>
          {title}
        </span>
        {mark}
        {state && (
          <span className={clsx('min-w-0 truncate text-12', toneOf(tone))} title={state} data-live={live || undefined}>
            {state}
          </span>
        )}
        <span className={clsx('flex-none text-right text-time whitespace-nowrap text-faint', log ? 'w-11' : 'w-8')}>
          {due ? <Left epoch={due} /> : at && <Age epoch={at} />}
        </span>
      </button>
    </li>
  )
}

// A share as a bar: done, then in work, of the total; a narrow row keeps the numbers alone.
export function DeskMeter({ done, work = 0, total }: { done: number; work?: number; total: number }) {
  const pct = (n: number) => ({ width: `${total ? (n / total) * 100 : 0}%` })
  return (
    <span className="flex flex-none items-center gap-1.5" title={`${done} of ${total} tasks done`}>
      <span aria-hidden className="flex h-1.5 w-12 overflow-hidden rounded-[1px] bg-line @max-md/row:hidden">
        <span className="bg-done" style={pct(done)} />
        <span className="bg-work" style={pct(work)} />
      </span>
      <span className="text-12 text-mute tabular-nums">
        {done}/{total}
      </span>
    </span>
  )
}

// keep: the hint gives no width to the others; without `onPress` it is plain text; `beside`: Enter opens beside the
// picked element, else it acts or leaves the page.
export type DeskHint = {
  keys: string
  label: string
  tone?: Tone
  keep?: boolean
  beside?: boolean
  onPress?: () => void
}

const FOCUS: FocusOptions = { preventScroll: true }

// The desk's find field: ↑↓ move the pick, Enter keeps the words, Esc drops them.
function DeskFind({ id, value, onChange, onStep, onClose }: DeskFindProps) {
  const field = useRef<HTMLInputElement>(null)
  useEffect(() => field.current?.focus(FOCUS), [])
  return (
    <label className="flex min-w-0 flex-1 items-center gap-1.5 text-body text-fg">
      <span aria-hidden className="text-accent">
        /
      </span>
      <input
        ref={field}
        id={id}
        value={value}
        aria-label="Filter"
        placeholder="find in every view"
        spellCheck={false}
        autoComplete="off"
        onChange={e => onChange(e.target.value)}
        onKeyDown={e => {
          const arrow = e.key === 'ArrowDown' || e.key === 'ArrowUp'
          if (arrow && !(e.shiftKey || e.metaKey || e.ctrlKey || e.altKey)) {
            e.preventDefault()
            return onStep(e.key === 'ArrowDown' ? 1 : -1)
          }
          if (e.key !== 'Enter' && e.key !== 'Escape') return
          e.preventDefault()
          if (e.key === 'Escape') onChange('')
          onClose()
        }}
        className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint"
      />
    </label>
  )
}

type DeskFindProps = {
  id?: string
  value: string
  onChange: (v: string) => void
  onStep: (d: 1 | -1) => void
  onClose: () => void
}

const ENTER_CAP = '⏎'

// Beside a message on the one line Enter's label gives way after the message and the unkept hints.
function fitOf({ keys, keep }: DeskHint): string {
  if (!keep) return 'min-w-10 shrink-[999]'
  return keys === ENTER_CAP ? 'min-w-16 shrink' : 'shrink-0'
}

const Hint = ({ hint, said = false }: { hint: DeskHint; said?: boolean }) => (
  <DeskButton
    keys={hint.keys}
    label={hint.label}
    tone={hint.tone}
    className={clsx('max-w-full !gap-1 !px-0.5', said && fitOf(hint))}
    onPress={hint.onPress}
    quiet
  />
)

// What waits for the user: its count or the place in the walk, `y` for the next one, and `before` for ⇧Y.
export type DeskMark = {
  label: string
  title: string
  onPress?: () => void // none: nothing waits
  before?: { title: string; onPress: () => void }
}

const MARK_BUTTON = 'inline-flex h-6 cursor-pointer items-center gap-1 rounded hover:bg-hover'

// Its width holds the longest place, so nothing beside it moves.
function Mark({ label, title, onPress, before }: DeskMark) {
  return (
    <div className="flex h-6 w-36 flex-none items-center justify-end gap-1">
      {before && (
        <button
          type="button"
          title={before.title}
          aria-label={before.title}
          onClick={before.onPress}
          className={MARK_BUTTON}
        >
          <Kbd>⇧Y</Kbd>
        </button>
      )}
      <button
        type="button"
        title={title}
        aria-label={`${title}: ${label}`}
        disabled={!onPress}
        onClick={onPress}
        className={clsx(onPress ? MARK_BUTTON : 'inline-flex h-6 items-center gap-1')}
      >
        <span className={clsx('inline-flex', !onPress && 'opacity-50')}>
          <Kbd>y</Kbd>
        </span>
        <span className={clsx('inline-flex items-center gap-1 tabular-nums', toneOf(onPress && 'you'))}>
          <Hand aria-hidden className="size-3.5" />
          {label}
        </span>
      </button>
    </div>
  )
}

const PILL = 'armed rounded px-1.5 font-semibold'

// The page's last line, kept at the bottom of the window: the focused block, its keys, what the last action did, then
// Esc and what waits for the user. A message leaves only the kept keys, on one line. `echo`, the answer to a key, lies
// over the block and its keys, which keep their room, with the list of the keys beside it and `again`, the second press
// a key waits for.
export function DeskFooter({
  block,
  keys,
  say,
  again,
  againTone = 'fail',
  find,
  mark,
  echo,
  onKeys,
}: {
  block: string
  keys: DeskHint[]
  say?: { text: string; tone: Tone }
  again?: string
  againTone?: Tone // of the press that waits
  find?: DeskFindProps
  mark?: DeskMark
  echo?: KeyAnswer
  onKeys?: () => void
}) {
  const esc = !find && keys.find(k => k.keys === 'esc')
  const shown = keys.filter(k => k !== esc && (!say || k.keep))
  const said = echo ?? say
  const tone = echo?.tone === 'idle' ? 'text-fg' : toneOf(said?.tone)
  const waits = !!again && said?.text === again
  const wide = keys.find(k => k.keys === 'o')?.label
  const openPalette = useContext(PaletteContext)
  return (
    <footer className="sticky bottom-0 z-10 flex min-h-8 flex-none items-end gap-x-0.5 border-t border-line bg-bg py-1 text-12 text-mute">
      <KeyCue
        enter={find ? undefined : keys.find(k => k.keys === ENTER_CAP)}
        space={!find && keys.some(k => k.keys === 'space')}
        wide={!find && (wide === 'widen' || wide === 'fold back') ? wide : undefined}
      />
      <div className={clsx('relative flex min-h-6 min-w-0 flex-1 items-center gap-x-0.5', !say && 'flex-wrap')}>
        <span
          title={block}
          className="mr-1 max-w-[min(100%,32ch)] flex-none truncate rounded bg-accent px-1.5 text-[var(--on-accent)]"
        >
          {block}
        </span>
        {find ? (
          <>
            <DeskFind {...find} />
            <Hint hint={{ keys: '↑↓', label: 'move', onPress: () => find.onStep(1) }} />
          </>
        ) : (
          shown.map(k => <Hint key={k.keys + k.label} hint={k} said={!!say} />)
        )}
        <div data-echo={echo && ''} className={echo ? 'absolute inset-0 flex items-center gap-1.5 bg-bg' : 'contents'}>
          {echo?.key && (
            <span key={echo.id} className="inline-flex flex-none [&>kbd]:border-fg [&>kbd]:text-fg">
              <Kbd>{echo.key}</Kbd>
            </span>
          )}
          <span
            key="said"
            role="status"
            title={said?.text}
            className={clsx(
              'min-w-0 truncate',
              !echo && 'ml-auto',
              !echo && say && !waits && 'flex-[0_999_auto] text-right',
              tone,
              waits && [PILL, 'flex-none'],
            )}
          >
            {said?.text}
          </span>
          {echo && onKeys && (
            <span key="keys" className="flex-none">
              <Hint hint={{ keys: '?', label: 'keys', onPress: onKeys }} />
            </span>
          )}
          {echo && again && (
            <span key="again" className={clsx('ml-auto flex-none', toneOf(againTone), PILL)}>
              {again}
            </span>
          )}
        </div>
      </div>
      {esc && (
        <div className="flex-none">
          <Hint hint={esc} />
        </div>
      )}
      {openPalette && (
        <div className="flex-none">
          <Hint hint={{ keys: '⌘K', label: 'commands', onPress: openPalette }} />
        </div>
      )}
      {mark && <Mark {...mark} />}
    </footer>
  )
}

const LETTER = /[a-z]/

// The key a letter, a digit or `:` names.
const codeOf = (l: string) => (l === ':' ? 'Semicolon' : (/\d/.test(l) ? 'Digit' : 'Key') + l.toUpperCase())

// An action with the letter, or the digit, its key has on the desk; `loading`: disabled only until its data arrives;
// `first`: its menu opens on it.
export type DeskAct = MenuItem & { letter?: string; loading?: boolean; first?: boolean }

// A letter for each item: the one it names, else the first free one of its label. `kept` letters and `o`, which only
// widens, go only to who names them.
function lettersOf(items: DeskAct[], kept: string): string[] {
  const used = new Set(kept + 'o')
  return items.map(it => {
    if (it.letter) return it.letter
    const own = [...it.label.toLowerCase()].find(c => LETTER.test(c) && !used.has(c)) ?? ''
    used.add(own)
    return own
  })
}

// What Enter does in a menu: the picked item, or its confirm once armed.
export type DeskEnter = { label: string; armed: boolean; tone?: Tone }

function DeskMenuRow({
  it,
  on,
  letter,
  wrap,
  onHover,
  onClose,
  onBlocked,
  onEnter,
}: {
  it: MenuItem
  on: boolean
  letter: string
  wrap: boolean
  onHover: () => void
  onClose: () => void
  onBlocked?: (why: string) => void
  onEnter?: (now?: DeskEnter) => void
}) {
  const whyId = useId()
  const confirm = it.confirm ?? it.outward
  const { armed, needs, arm, disarm } = useArm(confirm)
  const can = useAvailable(it.start)
  const pointer = fullPhone() ? 'tap again' : 'click again'
  const panel = usePanel()
  const narrow = useWindowWidth() < 480
  const again = panel ? pointer : '⏎ again'
  const striped = !panel && armed
  const reset = useEffectEvent(disarm)
  useEffect(() => {
    if (!on) reset()
  }, [on])
  // A second press never confirms a text the first did not show.
  useEffect(() => {
    reset()
  }, [confirm])
  const sends = it.sends || (!!it.cmd && !it.onSelect && it.copy === undefined)
  const off = it.disabled ?? (sends && !can.ok ? can.reason : undefined)
  const label = armed ? (confirm ?? it.label) : it.label
  const tone = armed ? armedTone(it.tone, it.safe) : it.tone
  const report = useEffectEvent((now?: DeskEnter) => onEnter?.(now))
  useEffect(() => {
    if (on) report(off ? undefined : { label, armed, tone: armed ? tone : undefined })
  }, [on, off, label, armed, tone])
  const cls = clsx(
    'flex w-full gap-2.5 px-3 text-left text-12h outline-none phone:h-auto phone:min-h-11 phone:py-1 [&>svg]:flex-none',
    '[&_[data-cap]]:hidden', // the item shows its own letter
    wrap || off ? 'items-start' : 'items-center',
    wrap && 'leading-5',
    armed || off || wrap ? 'min-h-7 py-1' : 'h-7',
    off ? 'cursor-not-allowed' : 'cursor-pointer',
    toneOf(tone),
    on && !armed && 'bg-accent/15',
    armed && 'bg-[var(--t)] !text-[var(--on-t)]',
    striped && 'armed',
  )
  const body = (
    <>
      {letter && !narrow && (
        <span className={clsx('inline-flex flex-none phone:hidden', off && '-mt-px opacity-60')}>
          <Kbd>{letter}</Kbd>
        </span>
      )}
      {off ? <span className="contents *:mt-0.5 *:flex-none *:opacity-60">{it.icon}</span> : it.icon}
      <span className="min-w-0 flex-1">
        <span className={clsx('block', wrap && 'break-words', !armed && !wrap && 'truncate', off && 'opacity-60')}>
          {label}
        </span>
        {off && (
          <span id={whyId} className="block text-meta break-words whitespace-normal text-mute">
            {off}
          </span>
        )}
      </span>
      {armed && <span className="flex-none">{again}</span>}
      {it.checked && <span className="flex-none text-done">✓</span>}
    </>
  )
  if (it.href)
    return (
      <a
        role="menuitem"
        tabIndex={-1}
        href={it.href}
        target={it.href.startsWith('#') ? undefined : '_blank'}
        rel="noopener noreferrer"
        onMouseMove={onHover}
        onClick={onClose}
        className={cls}
      >
        {body}
      </a>
    )
  const resting = off ? it.label : undefined
  const press = () => {
    if (off) return onBlocked?.(off)
    if (needs) return arm()
    onClose()
    if (it.copy !== undefined) void copyToClipboard(it.copy, () => {})
    else if (it.onSelect) it.onSelect()
    else if (it.cmd) void run(it.cmd, it.args)
  }
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      title={off ? undefined : it.title}
      aria-disabled={!!off || undefined}
      aria-label={armed ? `${it.label}: ${confirm ?? ''}` : resting}
      aria-describedby={off ? whyId : undefined}
      onMouseMove={onHover}
      onClick={press}
      className={cls}
    >
      {body}
    </button>
  )
}

const MENU_GAP = 4
const MENU_WIDTH = 320
const MENU_INSET = 96

// Beside `near`, `inset` right of its left edge: below it in the top half of the window, else above.
function placeOf(near?: DOMRect, inset = MENU_INSET) {
  if (!near) return { left: 12, bottom: 44 }
  const left = Math.max(8, Math.min(near.left + inset, innerWidth - MENU_WIDTH - 8))
  return near.bottom < innerHeight / 2
    ? { left, top: near.bottom + MENU_GAP }
    : { left, bottom: innerHeight - near.top + MENU_GAP }
}

const ASK_WIDTH = 440
const ASK_GAP = 8
const FOOTER = 44

type Place = { left: number; top?: number; bottom?: number; width: number }

// A menu with a body stands right of `near`, level with it, else below or above it from the same left edge.
function askPlaceOf(near?: DOMRect): Place {
  const width = Math.min(ASK_WIDTH, innerWidth - 2 * ASK_GAP)
  if (!near) return { left: 12, bottom: FOOTER, width }
  const left = near.right + ASK_GAP
  if (left + width <= innerWidth - ASK_GAP) return { left, top: near.top - MENU_GAP, width }
  const top = near.bottom + MENU_GAP
  const start = Math.max(ASK_GAP, Math.min(near.left, innerWidth - width - ASK_GAP))
  return near.bottom < innerHeight / 2
    ? { left: start, top, width }
    : { left: start, bottom: innerHeight - near.top + MENU_GAP, width }
}

// A part of a menu or a sheet that scrolls, its hidden edges faded; `className` sizes the box, `inner` pads its content.
export function FadeBox({
  id,
  className,
  inner,
  children,
}: {
  id?: string
  className: string
  inner: string
  children: ReactNode
}) {
  const { ref, top, bottom } = useEdges()
  return (
    <div id={id} ref={ref} data-fade-box className={clsx('scroll-py-8 overflow-y-auto', className)}>
      <TopFade show={top} />
      <div className={inner}>{children}</div>
      <BottomFade show={bottom} />
    </div>
  )
}

// PageUp and PageDown go to the first FadeBox with more to show that way.
function pageBox(root: HTMLElement | null, d: 1 | -1) {
  for (const box of root?.querySelectorAll('[data-fade-box]') ?? []) {
    const was = box.scrollTop
    box.scrollTop += d * Math.max(40, Math.round(box.clientHeight * 0.8))
    if (box.scrollTop !== was) return
  }
}

const FLOAT =
  'fixed z-50 flex max-h-[60vh] flex-col rounded-lg border border-accent/70 bg-panel font-mono shadow-xl shadow-black/40 outline-none motion-safe:animate-[pop_.12s_ease-out]'

export type DeskFacts = [string, ReactNode][]

function FloatHead({ title, meta, facts }: { title: string; meta?: ReactNode; facts?: DeskFacts }) {
  return (
    <>
      <div className={clsx('flex-none truncate px-3 pt-2 text-12 text-accent', !meta && 'pb-1.5')}>{title}</div>
      {meta && <div className="flex-none px-3 pb-1.5">{meta}</div>}
      {!!facts?.length && (
        <dl className="grid flex-none grid-cols-[4.5rem_minmax(0,1fr)] gap-x-3 gap-y-0.5 border-t border-line px-3 py-2 text-12h">
          {facts.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-faint">{label}</dt>
              <dd className="truncate">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </>
  )
}

type FloatProps = { title: string; near?: DOMRect; inset?: number }

// The facts of what is at `near`, beside it: the frame of a DeskMenu with no actions, which takes no focus.
export function DeskCard({ title, facts, near, inset }: FloatProps & { facts: DeskFacts }) {
  const root = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = root.current
    if (!el || !near) return
    const r = el.getBoundingClientRect()
    const above = r.bottom <= near.top + 1
    // A card beside what it tells of has no tail.
    el.toggleAttribute('data-peek', above || r.top >= near.bottom - 1)
    el.toggleAttribute('data-above', above)
    el.style.setProperty('--tail', `${Math.min(r.width - 16, Math.max(16, near.left + near.width / 2 - r.left))}px`)
  })
  return createPortal(
    <div
      ref={root}
      role="tooltip"
      style={{ ...placeOf(near, inset), width: MENU_WIDTH }}
      className={clsx(FLOAT, 'pointer-events-none')}
    >
      <FloatHead title={title} facts={facts} />
    </div>,
    document.body,
  )
}

// The actions of a row beside it, or with `search` every command over the desk's footer. It holds the focus while open:
// arrows move, Enter runs (in Lookout Space too), a letter runs its item, Esc closes; an item with a confirm asks for a
// second press.
export function DeskMenu({
  title,
  items,
  meta,
  facts,
  body,
  near,
  inset,
  kept = '',
  search,
  fresh,
  onClose,
  onBlocked,
  onEnter,
}: FloatProps & {
  items: (DeskAct | false | '' | undefined | null)[]
  meta?: ReactNode // a line under the title
  facts?: DeskFacts
  body?: ReactNode // the question the items answer, never cut: PageUp and PageDown scroll it, and the items wrap
  kept?: string // the letters of the desk's own keys
  search?: boolean
  fresh?: boolean // a question no key of the user opened: its letters wait as Enter does
  onClose: () => void
  onBlocked?: (why: string) => void // a press on a disabled item, which keeps the menu open
  onEnter?: (now?: DeskEnter) => void // hears what Enter does, nothing on a disabled item
}) {
  const root = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<{ n: number; letter?: string }>() // where the user moved
  const [q, setQ] = useState('')
  const panel = usePanel()
  const list = items.filter((x): x is DeskAct => !!x && match(q, x.label))
  const letters = search ? [] : lettersOf(list, kept)
  // Until then the menu stands on its `first` item, else a question's on the first answer that can be given, or will be
  // once loaded.
  const named = list.findIndex(x => x.first)
  const first = body && named < 0 ? list.findIndex(x => !x.disabled || x.loading) : named
  // An answer of a question stays picked by its letter when an item above it comes or goes.
  const moved = at?.letter ? list.findIndex(x => x.letter === at.letter) : -1
  const cur = Math.min(moved < 0 ? (at?.n ?? Math.max(0, first)) : moved, list.length - 1)
  const move = (n: number) => setAt({ n, letter: body ? list[n]?.letter : undefined })
  const close = useEffectEvent(onClose)
  const bodyId = useId()
  const place: Place = body ? askPlaceOf(near) : { ...placeOf(near, inset), width: MENU_WIDTH }
  // Keeps a tall question between the window's top and the desk's footer.
  const fit = useEffectEvent((box: HTMLElement) => {
    if (!body) return
    const most = innerHeight - box.offsetHeight
    if (place.top !== undefined) box.style.top = Math.max(ASK_GAP, Math.min(place.top, most - FOOTER)) + 'px'
    else if (place.bottom !== undefined)
      box.style.bottom = Math.max(ASK_GAP, Math.min(place.bottom, most - ASK_GAP)) + 'px'
  })
  useLayoutEffect(() => {
    if (root.current) fit(root.current)
  }, [])
  const unseen = useUnseen(!!body)
  useEffect(() => {
    const was = document.activeElement
    const box = root.current
    ;(box?.querySelector('input') ?? box)?.focus(FOCUS)
    const away = (e: PointerEvent) => {
      if (e.target instanceof Node && !box?.contains(e.target)) close()
    }
    document.addEventListener('pointerdown', away)
    return () => {
      document.removeEventListener('pointerdown', away)
      if (was instanceof HTMLElement) was.focus(FOCUS)
    }
  }, [])
  const press = (n: number) => root.current?.querySelectorAll<HTMLElement>('[role="menuitem"]')[n]?.click()
  const step = (d: number) => {
    const next = (cur + d + list.length) % list.length
    unseen.seen()
    move(next)
    root.current?.querySelectorAll('[role="menuitem"]')[next]?.scrollIntoView({ block: 'nearest' })
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return
    const own = letters.findIndex(l => l && e.code === codeOf(l))
    const space = !search && e.code === 'Space'
    // In Bridge Space runs no item.
    if (space && !panel) return e.preventDefault()
    const enter = e.key === 'Enter' || space
    // A held key never confirms what its first press armed.
    if (e.repeat && (enter || own >= 0)) return e.preventDefault()
    if (e.key === 'Escape') onClose()
    else if (e.key === 'ArrowDown' && list.length) step(1)
    else if (e.key === 'ArrowUp' && list.length) step(-1)
    else if (body && (e.key === 'PageDown' || e.key === 'PageUp')) pageBox(root.current, e.key === 'PageDown' ? 1 : -1)
    else if (enter) {
      if (!unseen.held()) press(cur)
    } else if (own >= 0) {
      if (!fresh || !unseen.held()) {
        move(own)
        press(own)
      }
    } else if (e.key !== 'Tab') return
    e.preventDefault()
  }
  return createPortal(
    <div
      ref={root}
      role="menu"
      data-ask-menu={body ? '' : undefined}
      aria-label={title}
      aria-describedby={body ? bodyId : undefined}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      style={place}
      className={FLOAT}
    >
      <FloatHead title={title} meta={meta} facts={facts} />
      {body && (
        <FadeBox id={bodyId} className="min-h-16 shrink-[999] border-t border-line" inner="px-3 py-2.5 text-body">
          {body}
        </FadeBox>
      )}
      <div
        className={clsx(
          'min-h-0 overflow-y-auto border-t border-line',
          body ? 'flex-initial' : 'flex-1',
          (list.length > 0 || search) && 'py-1',
        )}
      >
        {list.map((it, n) => (
          <DeskMenuRow
            key={it.label + String(n)}
            it={it}
            on={n === cur}
            letter={letters[n] ?? ''}
            wrap={!!body}
            onHover={() => move(n)}
            onClose={onClose}
            onBlocked={onBlocked}
            onEnter={onEnter}
          />
        ))}
        {search && !list.length && <p className="px-3 py-1 text-12h text-faint">No such command.</p>}
      </div>
      {search && (
        <label className="flex flex-none items-center gap-1.5 border-t border-line px-3 py-1.5 text-body">
          <span aria-hidden className="text-accent">
            :
          </span>
          <input
            value={q}
            aria-label="Command"
            placeholder="command"
            spellCheck={false}
            autoComplete="off"
            onChange={e => {
              setQ(e.target.value)
              move(0)
            }}
            className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint"
          />
        </label>
      )}
    </div>,
    document.body,
  )
}

// Moved by hand: WebKit's Tab skips buttons and leaves the dialog.
function tabWithin(box: HTMLElement, d: 1 | -1) {
  const all = [...box.querySelectorAll<HTMLElement>(FOCUSABLE)]
  const at = all.findIndex(e => e === document.activeElement)
  const from = at < 0 && d < 0 ? 0 : at
  for (let n = 1; n <= all.length; n++) {
    const next = all.at((from + d * n) % all.length)
    next?.focus()
    if (document.activeElement === next) return
  }
}

// A desk's form over the page, which holds the focus while open; Esc closes it unless something inside took the key.
export function DeskDialog({
  label,
  sheet,
  onClose,
  children,
}: {
  label: string
  sheet?: boolean // a column along the window's bottom whose FadeBoxes scroll; no field takes the focus, so a phone's keyboard keeps closed
  onClose: () => void
  children: ReactNode
}) {
  const root = useRef<HTMLDivElement>(null)
  const start = useEffectEvent((box: HTMLElement) => {
    if (sheet) return box
    const form = box.querySelector<HTMLElement>('[data-form-keys]')
    return (form ? formStart(form) : box.querySelector<HTMLElement>('textarea, [data-autofocus]')) ?? box
  })
  useEffect(() => {
    const was = document.activeElement
    const box = root.current
    if (box) start(box).focus(FOCUS)
    return () => {
      if (was instanceof HTMLElement) was.focus(FOCUS)
    }
  }, [])
  return createPortal(
    <div
      role="presentation"
      className="fixed inset-0 z-40 bg-black/30"
      onPointerDown={e => {
        if (e.target === e.currentTarget) onClose()
      }}
      onKeyDown={e => {
        const paged = sheet && (e.key === 'PageDown' || e.key === 'PageUp')
        if ((e.key !== 'Escape' && e.key !== 'Tab' && !paged) || e.defaultPrevented) return
        if (!(e.target instanceof Node) || !root.current?.contains(e.target)) return
        e.preventDefault()
        if (paged) pageBox(root.current, e.key === 'PageDown' ? 1 : -1)
        else if (e.key === 'Tab') tabWithin(root.current, e.shiftKey ? -1 : 1)
        else if (sheet || !(e.repeat || composing(e.nativeEvent))) onClose()
      }}
    >
      <div
        ref={root}
        role="dialog"
        aria-modal="true"
        aria-label={label}
        tabIndex={-1}
        className={clsx(
          'border-accent/70 bg-panel text-body shadow-xl shadow-black/40 outline-none',
          sheet
            ? 'absolute inset-x-0 bottom-0 flex max-h-[85dvh] flex-col overflow-hidden border-t pb-[var(--safe-bottom)] font-sans motion-safe:animate-[enter_.18s_ease-out]'
            : 'mx-auto mt-28 max-h-[calc(100vh-8rem)] w-[min(44rem,calc(100vw-1.5rem))] overflow-y-auto rounded-lg border font-mono has-[[data-form-keys]]:scroll-pb-12 motion-safe:animate-[pop_.12s_ease-out]',
        )}
      >
        {children}
      </div>
    </div>,
    document.body,
  )
}
