import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'

import { usePanel } from '../lib/route'
import { useFold } from '../lib/fold'
import { CardHead, FLASH } from './widget'

export const titleClass = (panel?: boolean) =>
  panel ? 'text-[11px] font-semibold tracking-wide text-mute uppercase' : 'text-[13px] font-semibold'

// A card, expanded at first in a wide tab; in a panel a flat list under a small heading, collapsed at first.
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
}: {
  id: string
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
  const panel = usePanel()
  if (overview && !panel)
    return (
      <section id={id} className={clsx(FLASH, 'card overflow-hidden', className)}>
        <CardHead title={title} count={count} right={right} open={page} />
        <div className="border-t border-line">{children}</div>
      </section>
    )
  const head = (
    <>
      <span className={clsx('flex-none', titleClass(panel))}>{title}</span>
      {count !== undefined && (
        <span
          className="min-w-0 truncate text-[12px] font-normal text-faint"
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
    <section id={id} className={clsx(FLASH, panel ? 'border-b border-line' : 'card overflow-hidden', className)}>
      <header
        className={clsx(
          'flex items-center gap-2 select-none',
          !fixed && 'hover:bg-hover/60',
          panel ? 'h-9 px-3' : 'h-11 px-4',
        )}
      >
        <h2 className="h-full min-w-0 flex-1">
          {fixed ? (
            <div className={clsx('flex h-full w-full items-center', panel ? 'gap-2' : 'gap-3')}>
              {!flush && <span className="w-4 flex-none" aria-hidden />}
              {head}
            </div>
          ) : (
            <button
              type="button"
              aria-expanded={open}
              onClick={() => setOpen(!open)}
              className={clsx('flex h-full w-full cursor-pointer items-center text-left', panel ? 'gap-2' : 'gap-3')}
            >
              <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
              {head}
            </button>
          )}
        </h2>
        <div className="flex items-center gap-1">{right}</div>
      </header>
      {open && <div className="border-t border-line">{children}</div>}
    </section>
  )
}

export const Empty = ({ children, compact }: { children: ReactNode; compact?: boolean }) => (
  <div className={compact ? 'px-3 py-2.5 text-[12px] text-faint' : 'px-4 py-6 text-center text-[13px] text-faint'}>
    {children}
  </div>
)
