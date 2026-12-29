import clsx from 'clsx'
import { Command as CmdIcon, Maximize2, Minimize2 } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { Fragment, useContext, useEffect, useEffectEvent, useRef, useState, type MouseEvent } from 'react'

import { run } from '../lib/api'
import { navMark, navTip, statusWhy, type Badge, type Link, type Status } from '../lib/board'
import { navBadge } from '../pages/leader/badge'
import { fullPhone } from '../lib/entry'
import { isBridgeTab, openWide, routePath, useNarrow } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { intakeOn } from '../pages/leader/leader'
import { Kbd } from '../ui/marks'
import { Changes } from './changes'
import { overlayOpen, typingIn } from './hooks'
import { NAV, navActive, navIcon, navLabel } from './nav'
import { NavFlashContext, NavIcon } from './nav-marks'

import type { Board, Tone } from '../lib/types'

const iconShell = 'rounded-lg hover:bg-hover cursor-pointer flex items-center justify-center flex-none'
const iconButton = 'size-8 ' + iconShell + ' text-mute hover:text-fg'

type Health = { b: Board | null; connected: boolean; stale: boolean; update?: string | null }

export function pillOf({ b, connected, stale, update }: Health): { tone: Tone; text: string } {
  if (update) return { tone: 'work', text: update }
  if (!connected) return { tone: 'fail', text: 'disconnected' }
  if (stale) return { tone: 'you', text: 'stale' }
  return { tone: b?.tone === 'accent' ? 'done' : (b?.tone ?? 'idle'), text: b?.state ?? '…' }
}

const STATUS_TONE: Record<Status, Tone> = { running: 'work', error: 'fail', paused: 'idle', waiting: 'you' }

export function StatusDot({
  b,
  id,
  link,
  className,
}: {
  b: Board | null
  id: string
  link?: Link
  className?: string
}) {
  const s = statusWhy(b, id, link)
  if (!s) return null
  return (
    <span
      role="img"
      aria-label={s.why}
      title={s.why}
      className={clsx('size-2 flex-none rounded-full bg-[var(--t)]', 't-' + STATUS_TONE[s.st], className)}
    />
  )
}

// A count on a solid tint ringed in the background colour; corner: outside the nav icon's top-right.
export function CountBadge({ bd, corner }: { bd: Badge; corner?: boolean }) {
  return (
    <span
      className={clsx(
        corner ? 'absolute -top-2.5 -right-2.5 flex h-3.5 min-w-3.5 px-1 text-9' : 'flex h-4.5 min-w-4.5 px-1 text-10',
        'items-center justify-center rounded-full font-semibold tabular-nums',
        corner && (bd.tone ? ['t-' + bd.tone, 'badge-t'] : 'bg-hover text-mute ring-2 ring-bg'),
        !corner && (bd.tone ? ['t-' + bd.tone, 'chip-t'] : 'bg-hover text-mute'),
      )}
    >
      {bd.n}
    </span>
  )
}

export function NavBadge({ b, id, corner }: { b: Board | null; id: string; corner?: boolean }) {
  const bd = navBadge(b, id)
  return bd && <CountBadge bd={bd} corner={corner} />
}

const intakeWhy = (on: boolean) => (on ? 'intake on' : 'intake paused')

// A leader's intake: `work` while it takes new work, `idle` while paused; corner: the nav icon's bottom-right.
export function IntakeMark({ on, corner }: { on: boolean; corner?: boolean }) {
  return (
    <span
      role="img"
      aria-label={intakeWhy(on)}
      title={intakeWhy(on)}
      className={clsx(
        'size-2 flex-none rounded-full bg-[var(--t)]',
        on ? 't-work' : 't-idle',
        corner && 'absolute -right-1.5 -bottom-1.5 ring-2 ring-bg',
      )}
    />
  )
}

export function IntakeDot({ b, leader, corner }: { b: Board | null; leader: string; corner?: boolean }) {
  return b && <IntakeMark on={intakeOn(b, leader)} corner={corner} />
}

type HeaderProps = {
  b: Board | null
  panel: boolean
  route: string[]
  link: Link
  onPalette: () => void
  flash?: Partial<Record<string, 'ok' | 'fail'>>
  still?: boolean
  bar?: boolean // the bare row that stands in a Bridge hero's band
  folded?: boolean // the hero is one row: the bar is as wide as its content
}

const PAGE_KEYS = 4

// Focus a mouse click leaves in the header keeps the opened desk from focusing its row.
function dropMouseFocus(e: MouseEvent<HTMLElement>) {
  if (e.detail) e.currentTarget.blur()
}

type Item = (typeof NAV)[number]

// The tip's lines without the leading label, joined for a screen reader.
function tipRest(tip: string, label: string): string {
  const [first = '', ...more] = tip.split('\n')
  return [first.replace(label, '').replace(/^ · /, ''), ...more].filter(Boolean).join('; ')
}

// A lost link turns Patrol into the unplug and leaves the other icons bare.
function iconLink(lost: boolean, unplugged: boolean): 'up' | 'lost' | 'stale' {
  if (!lost) return 'up'
  return unplugged ? 'lost' : 'stale'
}

// Also once the current label has grown: before that the link is narrower than it ends. In a hero only the row itself
// scrolls: scrollIntoView would move the page too.
function showCurrent(nav: HTMLElement | null, bar?: boolean) {
  const link = nav?.querySelector('[aria-current="page"]')
  if (!nav || !link) return
  if (!bar) return link.scrollIntoView({ inline: 'nearest', block: 'nearest' })
  const [at, view] = [link.getBoundingClientRect(), nav.getBoundingClientRect()]
  if (at.left < view.left) nav.scrollLeft += at.left - view.left
  else if (at.right > view.right) nav.scrollLeft += Math.min(at.right - view.right, at.left - view.left)
}

function NavLink({
  n,
  active,
  b,
  link,
  flash,
  digit,
  bar,
  onShown,
}: {
  n: Item
  active: string
  b: Board | null
  link: Link
  flash?: 'ok' | 'fail'
  digit?: number
  bar?: boolean
  onShown?: () => void
}) {
  const bd = navBadge(b, n.id)
  const current = active === n.id
  const label = navLabel(n)
  const tip = navTip(b, n.id, label, link)
  const lost = !link.connected
  const unplugged = lost && n.id === 'patrol'
  const Icon = navIcon(n, b)
  return (
    <a
      href={'#/' + n.id}
      aria-current={current ? 'page' : undefined}
      aria-label={[label, bd?.n, tipRest(tip, label)].filter(Boolean).join(', ')}
      title={tip}
      onClick={dropMouseFocus}
      className={clsx(
        'relative flex h-full items-center gap-1 text-body whitespace-nowrap transition-colors',
        bar ? 'px-3' : 'px-2 @3xl:px-3',
        bar && current ? 'min-w-14' : 'flex-none',
        'phone:h-[44px] phone:min-w-[44px] phone:justify-center phone:px-px',
        current ? 'font-medium text-fg' : 'text-mute hover:text-fg',
        lost && !unplugged && 'opacity-40',
      )}
    >
      {digit && (
        <span aria-hidden className="mr-0.5 inline-flex flex-none">
          <Kbd>{digit}</Kbd>
        </span>
      )}
      <span className="relative flex flex-none">
        <NavIcon icon={Icon} mark={navMark(b, n.id, flash)} link={iconLink(lost, unplugged)} />
        {n.leader && <NavBadge b={b} id={n.id} corner />}
      </span>
      <AnimatePresence initial={false}>
        {current && !fullPhone() && (
          <motion.span
            key="label"
            initial={{ opacity: 0, width: 0 }}
            animate={{ opacity: 1, width: 'auto' }}
            exit={{ opacity: 0, width: 0 }}
            transition={{ duration: 0.18, ease: 'easeOut' }}
            onAnimationComplete={onShown}
            className={clsx('overflow-hidden pl-0.5', bar && 'min-w-0 text-ellipsis')}
          >
            {label}
          </motion.span>
        )}
      </AnimatePresence>
      {current && (
        <motion.span
          layoutId="nav-underline"
          transition={{ duration: 0.18, ease: 'easeOut' }}
          className={clsx(
            'absolute h-0.5 rounded bg-accent',
            bar ? 'right-2.5 left-2.5' : 'right-1 left-1 @3xl:right-2.5 @3xl:left-2.5',
            fullPhone() ? 'top-[-6px]' : 'bottom-0',
          )}
        />
      )}
    </a>
  )
}

export function Header({ panel, route, b, link, onPalette, flash: forced, still, bar, folded }: HeaderProps) {
  const active = navActive(route)
  const live = useContext(NavFlashContext)
  const flash = forced ?? live
  const navRef = useRef<HTMLElement>(null)
  const [clipped, setClipped] = useState(false)
  useEffect(() => {
    if (!still) showCurrent(navRef.current, bar)
  }, [active, still, bar])
  const measured = useRef(false)
  useEffect(() => {
    const el = navRef.current
    if (!el) return
    const check = () => {
      const next = el.scrollLeft + el.clientWidth < el.scrollWidth - 1
      if (next === measured.current) return
      noteUpdate('Header')
      measured.current = next
      setClipped(next)
    }
    check()
    const ro = new ResizeObserver(check)
    ro.observe(el)
    el.addEventListener('scroll', check, { passive: true })
    return () => {
      ro.disconnect()
      el.removeEventListener('scroll', check)
    }
  }, [active, b])
  const phone = fullPhone()
  const bridgeTab = isBridgeTab()
  const narrow = useNarrow()
  const lookoutCap = !panel && !still
  const lookout = () => void run('lookout', { route: routePath(route) })
  const altZ = useEffectEvent((e: KeyboardEvent) => {
    if (e.code !== 'KeyZ' || !e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || e.repeat) return
    if (e.defaultPrevented || typingIn(document.activeElement) || overlayOpen()) return
    e.preventDefault()
    lookout()
  })
  const altZOn = lookoutCap && bridgeTab && !phone && !narrow
  useEffect(() => {
    if (!altZOn) return
    const heard = (e: KeyboardEvent) => altZ(e)
    addEventListener('keydown', heard)
    return () => removeEventListener('keydown', heard)
  }, [altZOn])
  return (
    <header
      data-page-bar={bar || undefined}
      data-own-keys={bar ? '' : undefined}
      className={clsx(
        !bar && 'glass border-line',
        !bar && (phone ? 'border-t pb-[max(0px,calc(var(--safe-bottom)-12px))]' : 'border-b pt-[var(--safe-top)]'),
        (still || bar) && 'relative',
        folded && 'w-max',
        !still && !bar && ['sticky z-20', phone ? 'bottom-0' : 'top-0'],
      )}
    >
      <div
        className={clsx(
          'flex items-center gap-1 phone:h-[56px] phone:gap-0.5 phone:px-[12px]',
          !bar && 'mx-auto',
          bar && 'h-12 pl-3',
          !bar && (panel ? 'h-11 px-2' : 'h-12 max-w-page pr-6 pl-3'),
        )}
      >
        <nav
          ref={navRef}
          className={clsx(
            'flex min-w-0 [scrollbar-width:none] items-center self-stretch overflow-x-auto pr-2',
            'phone:py-[6px] phone:pr-0',
            clipped && '[mask-image:linear-gradient(to_right,#000_calc(100%-0.75rem),transparent)]',
          )}
        >
          {NAV.map((n, i) => (
            <Fragment key={n.id}>
              <NavLink
                n={n}
                active={active}
                b={b}
                link={link}
                flash={flash[n.id]}
                digit={!panel && i < PAGE_KEYS ? i + 1 : undefined}
                bar={bar}
                onShown={() => !still && showCurrent(navRef.current, bar)}
              />
              {n.id === 'patrol' && (
                <span aria-hidden="true" className="flex h-full flex-none items-center px-1 phone:hidden">
                  <span className="size-1 rounded-full bg-faint" />
                </span>
              )}
            </Fragment>
          ))}
        </nav>
        <div className={clsx('flex flex-none items-center gap-1 self-stretch', !bar && 'ml-auto')}>
          <Changes b={b} caps={!panel} keys={!panel && !still} />
          {panel && (
            <button
              type="button"
              onClick={e => {
                dropMouseFocus(e)
                onPalette()
              }}
              title="Command palette (⌘K)"
              aria-label="Command palette (⌘K)"
              className="flex size-8 flex-none cursor-pointer items-center justify-center rounded-lg border border-line bg-panel text-mute hover:bg-hover"
            >
              <CmdIcon className="size-4" />
            </button>
          )}
          {!phone && bridgeTab && (
            <button
              type="button"
              onClick={lookout}
              title="Switch to Lookout"
              aria-label="Switch to Lookout"
              className={lookoutCap ? clsx(iconShell, 'h-8 gap-1 px-1.5 text-mute hover:text-fg') : iconButton}
            >
              {lookoutCap && <Kbd>⌥z</Kbd>}
              <Minimize2 className="size-5" />
            </button>
          )}
          {!phone && !bridgeTab && panel && (
            <button
              type="button"
              onClick={() => openWide(...route)}
              title="Switch to Bridge"
              aria-label="Switch to Bridge"
              className={iconButton}
            >
              <Maximize2 className="size-5" />
            </button>
          )}
        </div>
      </div>
    </header>
  )
}
