import clsx from 'clsx'
import { createContext, useContext, useEffect, useRef, useState, type ComponentProps, type ReactNode } from 'react'

import { useAnchor, usePanel } from '../../lib/route'
import { Meta } from '../../rows/parts'
import { Section } from '../../ui/section'
import { itemId, type GroupId } from '../../features/page'
import { Dry } from './dry'
import { themeVar } from './theme-vars'

export type ThemeFilter = 'dark' | 'light'
export type MotionFilter = 'on' | 'off'

export const themesOf = (f: ThemeFilter): ('dark' | 'light')[] => [f]

// What a column of the kit shows: the group, the one item picked (none: all) and whether it owns the items' anchors.
export const KitColumn = createContext<{ group: GroupId; item?: string; ids: boolean }>({
  group: 'colours',
  ids: false,
})

const LAZY_MIN = 96

function scroller(el: HTMLElement): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p
  return null
}

// Draws its children once they near the viewport (a screen ahead), then keeps them; at once when `eager`.
function Lazy({ eager, children }: { eager: boolean; children: ReactNode }) {
  const [seen, setSeen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  if (eager && !seen) setSeen(true)
  const show = seen || eager || typeof IntersectionObserver === 'undefined'
  useEffect(() => {
    const el = ref.current
    if (show || !el) return
    const io = new IntersectionObserver(([e]) => e?.isIntersecting && setSeen(true), {
      root: scroller(el),
      rootMargin: '100% 0px',
    })
    io.observe(el)
    return () => io.disconnect()
  }, [show])
  return show ? children : <div ref={ref} style={{ minHeight: LAZY_MIN }} />
}

// One catalogue entry: its component or token name and what it is for.
export function Item({
  name,
  note,
  lead,
  right,
  children,
}: {
  name: string
  note: string
  lead?: ReactNode
  right?: ReactNode
  children?: ReactNode
}) {
  const panel = usePanel()
  const col = useContext(KitColumn)
  const anchor = useAnchor()
  if (col.item && col.item !== name) return null
  return (
    <div
      id={col.ids ? itemId(col.group, name) : undefined}
      data-kit-item={name}
      className={clsx(
        'border-t border-line transition-colors first:border-t-0 data-[flash]:bg-accent/10 motion-reduce:transition-none',
        panel ? 'px-3 py-2' : 'px-4 py-2.5',
      )}
    >
      <div className={clsx('flex flex-wrap items-start gap-y-1.5', panel ? 'gap-x-2' : 'gap-x-3')}>
        {lead && <div className="mt-0.5 flex size-5 flex-none items-center justify-center">{lead}</div>}
        <div className="min-w-0 flex-1 basis-40">
          <div className="font-mono text-[13px] leading-snug font-medium break-words">{name}</div>
          <Meta items={[note]} />
        </div>
        {right && (
          <div className="ml-auto flex flex-none flex-wrap items-center justify-end gap-1.5">
            <Dry>{right}</Dry>
          </div>
        )}
      </div>
      {children && (
        <Lazy eager={!!col.item || anchor === itemId(col.group, name)}>
          <div className={clsx('mt-2 flex min-w-0 flex-col gap-2', lead && (panel ? 'pl-7' : 'pl-8'))}>
            <Dry>{children}</Dry>
          </div>
        </Lazy>
      )}
    </div>
  )
}

// A stage that paints one theme's surface with that theme's own colours, whatever the page theme is.
export function ThemeCell({
  theme,
  children,
  className,
}: {
  theme: 'dark' | 'light'
  children: ReactNode
  className?: string
}) {
  return (
    <div
      data-kit-theme={theme}
      className={clsx('rounded-lg border border-line', className)}
      style={{ background: themeVar(theme, 'panel'), color: themeVar(theme, 'fg') }}
    >
      {children}
    </div>
  )
}

export const Caption = ({ children }: { children: ReactNode }) => (
  <span className="text-[11px] text-faint">{children}</span>
)

// A kit section of the named items: gone when the item picked is not among them, else counting what it shows.
export function KitSection({ names, ...props }: Omit<ComponentProps<typeof Section>, 'count'> & { names: string[] }) {
  const { item } = useContext(KitColumn)
  if (item && !names.includes(item)) return null
  return <Section {...props} count={item ? 1 : names.length} />
}
