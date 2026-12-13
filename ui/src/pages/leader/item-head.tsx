import { type ReactNode } from 'react'

import { type ActList } from '../../ui/menu'
import { ChipLine, PageHead, type Crumb } from '../../ui/page-head'

import type { Totals } from '../../lib/cards'

// An item page's head: crumbs and buttons, the whole title, one line of chips, the stepper with its facts.
export function ItemHead({
  crumbs,
  lead,
  title,
  actions,
  onMenuClose,
  keep,
  chips,
  stats,
  now,
  stepper,
  status,
  texts,
}: {
  crumbs?: Crumb[]
  lead?: ReactNode
  title: ReactNode
  // Line 1's buttons (the acts with a `button`), then `⋯` with every act.
  actions: ActList
  onMenuClose?: (e: Event) => void
  // Chips the user acts on: always on the line.
  keep?: ReactNode[]
  // The other chips: those that do not fit move into the info popover.
  chips: ReactNode[]
  stats?: Totals
  now: number
  stepper?: ReactNode
  // Facts under the stepper, joined by ' · '.
  status?: (string | false | undefined)[]
  // A line of links to the item's texts, under the facts.
  texts?: ReactNode
}) {
  const facts = (status ?? []).filter(Boolean)
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <PageHead
        stack
        fit
        crumbs={crumbs}
        lead={lead}
        title={title}
        acts={actions}
        onMenuClose={onMenuClose}
        meta={<ChipLine keep={keep} items={chips} stats={stats} now={now} />}
      />
      {(stepper || facts.length > 0 || texts) && (
        <div className="flex min-w-0 flex-col gap-1.5" data-testid="head-stepper">
          {stepper}
          {facts.length > 0 && <div className="min-w-0 text-[11.5px] break-words text-mute">{facts.join(' · ')}</div>}
          {texts}
        </div>
      )}
    </div>
  )
}
