import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { createContext, useContext, type ReactNode } from 'react'

import { usePanel } from '../lib/route'
import { useFold } from '../lib/fold'
import { CardHead, FLASH, OpenLink } from './widget'

export const titleClass = (panel?: boolean) =>
  panel ? 'text-label font-semibold tracking-wide text-mute uppercase' : 'text-body font-semibold'

// Set by PageBody: the Sections inside draw Lookout's flat form in Bridge too.
export const FlatBlocks = createContext(false)

// A card, collapsed at first; in a panel or a PageBody a flat block under a small heading. Its head takes ⇧J/⇧K
// (`data-block-head`), its open link `o`.
export function Section({
  id,
  title,
  count,
  right,
  children,
  fixed,
  flush,
  overview,
  open: page,
  className,
  label,
}: {
  id: string
  label?: string // the <section>'s accessible name, which makes it a region
  title: ReactNode
  count?: ReactNode
  right?: ReactNode
  children: ReactNode
  fixed?: boolean
  flush?: boolean // a fixed section's title starts at the card's edge padding, over rows that start there
  overview?: boolean // a card on a wide main page: the Widget head, always open
  open?: string[] // an overview card's page, as the head's open icon
  className?: string
}) {
  const [saved, setOpen] = useFold(id)
  const open = fixed || saved
  const lookout = usePanel()
  const flat = useContext(FlatBlocks)
  const panel = lookout || flat
  if (overview && !panel)
    return (
      <section id={id} data-block-root className={clsx(FLASH, 'card overflow-hidden', className)}>
        <CardHead title={title} count={count} right={right} open={page} />
        <div className="border-t border-line">{children}</div>
      </section>
    )
  const link = overview && !lookout && page && typeof title === 'string' && <OpenLink to={page} label={title} />
  const head = (
    <>
      <span className={clsx('flex-none', titleClass(panel))}>{title}</span>
      {count !== undefined && (
        <span
          className="min-w-0 truncate text-12 font-normal text-faint"
          title={typeof count === 'string' ? count : undefined}
          ref={el => {
            if (el && typeof count !== 'string') el.title = el.textContent ?? ''
          }}
        >
          {count}
        </span>
      )}
    </>
  )
  return (
    <section
      id={id}
      aria-label={label}
      data-block-root
      className={clsx(FLASH, panel ? 'border-b border-line' : 'card overflow-hidden', className)}
    >
      <header
        data-select-row
        className={clsx(
          'flex items-center gap-2 select-none',
          !fixed && 'hover:bg-hover/60',
          panel ? 'h-9 px-3' : 'h-11 px-4',
        )}
      >
        <h2 className="h-full min-w-0 flex-1">
          {fixed ? (
            <div
              data-block-head
              data-select
              tabIndex={-1}
              className={clsx('flex h-full w-full items-center', panel ? 'gap-2' : 'gap-3')}
            >
              {!flush && <span className="w-4 flex-none" aria-hidden />}
              {head}
            </div>
          ) : (
            <button
              type="button"
              data-block-head
              data-select
              aria-expanded={open}
              onClick={() => setOpen(!open)}
              className={clsx('flex h-full w-full cursor-pointer items-center text-left', panel ? 'gap-2' : 'gap-3')}
            >
              <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
              {head}
            </button>
          )}
        </h2>
        <div className="flex items-center gap-1">
          {right}
          {link}
        </div>
      </header>
      {open && <div className="border-t border-line">{children}</div>}
    </section>
  )
}

export const Empty = ({ children, compact }: { children: ReactNode; compact?: boolean }) => (
  <div className={compact ? 'px-3 py-2.5 text-12 text-faint' : 'px-4 py-6 text-center text-body text-faint'}>
    {children}
  </div>
)
