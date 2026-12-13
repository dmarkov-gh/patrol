import clsx from 'clsx'
import { Command as CmdIcon, Maximize2 } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { Fragment, useContext, useEffect, useRef, useState } from 'react'

import { run } from '../lib/api'
import { navMark, navTip, statusWhy, type Badge, type Link, type Status } from '../lib/board'
import { navBadge } from '../pages/leader/badge'
import { openWide } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { intakeOn } from '../pages/leader/leader'
import { Changes } from './changes'
import { NAV, navActive, navIcon, navLabel } from './nav'
import { NavFlashContext, NavIcon } from './nav-marks'
import { routePath, usePair } from './wide-link'

import type { Board, Tone } from '../lib/types'

const iconShape = 'size-8 rounded-lg hover:bg-hover cursor-pointer flex items-center justify-center flex-none'
const iconButton = iconShape + ' text-mute hover:text-fg'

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
        corner
          ? 'absolute -top-2.5 -right-2.5 flex h-3.5 min-w-3.5 px-1 text-[9px]'
          : 'flex h-4.5 min-w-4.5 px-1 text-[10px]',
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

function NavLink({
  n,
  active,
  b,
  link,
  route,
  flash,
}: {
  n: Item
  active: string
  b: Board | null
  link: Link
  route: string[]
  flash?: 'ok' | 'fail'
}) {
  const { paired } = usePair()
  // A tap on the section the panel is on changes no hash; paired, it returns the wide tab to the section's overview.
  const tap = () => {
    if (paired && routePath(route) === n.id) openWide(n.id)
  }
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
      onClick={tap}
      aria-current={current ? 'page' : undefined}
      aria-label={[label, bd?.n, tipRest(tip, label)].filter(Boolean).join(', ')}
      title={tip}
      className={clsx(
        'relative flex h-full flex-none items-center gap-1 px-2 text-[13px] whitespace-nowrap transition-colors @3xl:px-3',
        current ? 'font-medium text-fg' : 'text-mute hover:text-fg',
        lost && !unplugged && 'opacity-40',
      )}
    >
      <span className="relative flex flex-none">
        <NavIcon icon={Icon} mark={navMark(b, n.id, flash)} link={iconLink(lost, unplugged)} />
        {n.leader && <NavBadge b={b} id={n.id} corner />}
      </span>
      <AnimatePresence initial={false}>
        {current && (
          <motion.span
            key="label"
            initial={{ opacity: 0, width: 0 }}
            animate={{ opacity: 1, width: 'auto' }}
            exit={{ opacity: 0, width: 0 }}
            transition={{ duration: 0.18, ease: 'easeOut' }}
            className="overflow-hidden pl-0.5"
          >
            {label}
          </motion.span>
        )}
      </AnimatePresence>
      {current && (
        <motion.span
          layoutId="nav-underline"
          transition={{ duration: 0.18, ease: 'easeOut' }}
          className="absolute right-1 bottom-0 left-1 h-0.5 rounded bg-accent @3xl:right-2.5 @3xl:left-2.5"
        />
      )}
    </a>
  )
}

export function Header({ panel, route, b, link, onPalette, flash: forced, still }: HeaderProps) {
  const active = navActive(route)
  const live = useContext(NavFlashContext)
  const flash = forced ?? live
  const { paired } = usePair()
  const navRef = useRef<HTMLElement>(null)
  const [clipped, setClipped] = useState(false)
  useEffect(() => {
    if (still) return
    navRef.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ inline: 'nearest', block: 'nearest' })
  }, [active, still])
  const measured = useRef(false)
  useEffect(() => {
    const el = navRef.current
    if (!el) return
    const check = () => {
      const next = el.scrollWidth > el.clientWidth
      if (next === measured.current) return
      noteUpdate('Header')
      measured.current = next
      setClipped(next)
    }
    check()
    const ro = new ResizeObserver(check)
    ro.observe(el)
    return () => ro.disconnect()
  }, [active, b])
  return (
    <header className={clsx('glass border-b border-line', still ? 'relative' : 'sticky top-0 z-20')}>
      <div
        className={clsx('mx-auto flex items-center gap-1', panel ? 'h-11 px-2' : 'h-12 max-w-[96rem] px-3 @3xl:px-6')}
      >
        <nav
          ref={navRef}
          className={clsx(
            'flex min-w-0 [scrollbar-width:none] items-center self-stretch overflow-x-auto pr-2',
            clipped && '[mask-image:linear-gradient(to_right,#000_calc(100%-0.75rem),transparent)]',
            !panel && 'ml-2',
          )}
        >
          {NAV.map(n => (
            <Fragment key={n.id}>
              <NavLink n={n} active={active} b={b} link={link} route={route} flash={flash[n.id]} />
              {n.id === 'patrol' && (
                <span aria-hidden="true" className="flex h-full flex-none items-center px-1">
                  <span className="size-1 rounded-full bg-faint" />
                </span>
              )}
            </Fragment>
          ))}
        </nav>
        <div className="ml-auto flex flex-none items-center gap-1 self-stretch">
          <Changes b={b} />
          <button
            type="button"
            onClick={onPalette}
            title="Command palette (⌘K)"
            aria-label="Command palette (⌘K)"
            className="flex size-8 flex-none cursor-pointer items-center justify-center rounded-lg border border-line bg-panel text-mute hover:bg-hover"
          >
            <CmdIcon className="size-4" />
          </button>
          {panel && (
            <button
              type="button"
              onClick={() => (paired ? void run('wide-close') : openWide(...route))}
              aria-pressed={paired}
              title={paired ? 'Wide mode on: close the wide tabs' : 'Wide mode: open pages as wide tabs'}
              aria-label="Wide mode"
              className={paired ? clsx(iconShape, 'bg-accent/10 text-accent') : iconButton}
            >
              <Maximize2 className="size-5" />
            </button>
          )}
        </div>
      </div>
    </header>
  )
}
