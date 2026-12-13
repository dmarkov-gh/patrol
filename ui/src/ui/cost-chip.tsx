import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { ChevronDown, Info } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import { totalsBrief, totalsRows, type Totals, type TotalsRow } from '../lib/cards'

const CLOSE_DELAY = 150

// The labelled rows of a cost: label and value, the hint under them.
export function CostPanel({ rows }: { rows: TotalsRow[] }) {
  return (
    <dl className="m-0 flex flex-col gap-2.5 text-[12px]">
      {rows.map(r => (
        <div key={r.label} className="flex flex-col gap-0.5">
          <div className="flex items-baseline justify-between gap-3">
            <dt className="font-medium text-fg">{r.label}</dt>
            <dd className="m-0 font-mono text-fg">{r.value}</dd>
          </div>
          <div className="text-[11.5px] leading-snug text-mute">{r.hint}</div>
        </div>
      ))}
    </dl>
  )
}

// A trigger whose panel opens on hover, click and Enter and closes shortly after the pointer leaves.
function Dropdown({
  label,
  panelLabel,
  face,
  className,
  children,
}: {
  label: string
  panelLabel: string
  face: ReactNode
  className?: string
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [column, setColumn] = useState<Element>()
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => () => clearTimeout(timer.current), [])
  const show = () => {
    clearTimeout(timer.current)
    setColumn(trigger.current?.closest('.\\@container') ?? undefined)
    setOpen(true)
  }
  const hide = () => {
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setOpen(false), CLOSE_DELAY)
  }
  return (
    <DM.Root modal={false} open={open} onOpenChange={o => (o ? show() : setOpen(false))}>
      <DM.Trigger asChild>
        <button
          ref={trigger}
          type="button"
          aria-label={label}
          onPointerEnter={show}
          onPointerLeave={hide}
          onPointerDown={e => e.preventDefault()}
          onClick={e => {
            e.stopPropagation()
            show()
          }}
          className={clsx(
            'inline-flex max-w-full cursor-pointer items-center gap-1 whitespace-nowrap transition-colors select-none hover:text-fg data-[state=open]:text-fg',
            className,
          )}
        >
          {face}
        </button>
      </DM.Trigger>
      <DM.Portal>
        <DM.Content
          align="start"
          sideOffset={8}
          collisionPadding={8}
          collisionBoundary={column}
          aria-label={panelLabel}
          onPointerEnter={show}
          onPointerLeave={hide}
          onClick={e => e.stopPropagation()}
          className="z-50 w-[min(26rem,var(--radix-dropdown-menu-content-available-width,100vw))] rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20 data-[state=open]:animate-[pop_.12s_ease-out]"
        >
          {children}
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

const briefOf = (stats: Totals | undefined, rows: TotalsRow[]) =>
  totalsBrief(stats) || (rows[0] ? `${rows[0].label} ${rows[0].value}` : '')

// Tokens and minutes as the text of a chip the caller draws; the panel opens on hover, click and Enter.
export function CostChip({ stats, now }: { stats?: Totals; now: number }) {
  const rows = totalsRows(stats, now)
  const text = briefOf(stats, rows)
  if (!text) return null
  return (
    <Dropdown
      label={`Usage: ${text}`}
      panelLabel="Usage"
      face={
        <>
          {text}
          <ChevronDown className="size-3 text-faint" />
        </>
      }
    >
      <CostPanel rows={rows} />
    </Dropdown>
  )
}

// A head's info trigger: the muted totals text, else an info icon. Its panel holds the chips that did not fit, then the totals.
export function InfoChip({ stats, now, rest }: { stats?: Totals; now: number; rest?: ReactNode[] }) {
  const rows = totalsRows(stats, now)
  const text = briefOf(stats, rows)
  const chips = (rest ?? []).filter(Boolean)
  if (!chips.length && !rows.length) return null
  return (
    <Dropdown
      label={text ? `Usage: ${text}` : 'Details'}
      panelLabel="Details"
      className={text ? undefined : 'size-6 justify-center rounded-md hover:bg-hover'}
      face={
        text ? (
          <>
            {text}
            <ChevronDown className="size-3 text-faint" />
          </>
        ) : (
          <Info className="size-3.5" />
        )
      }
    >
      <div className="flex flex-col gap-3">
        {chips.length > 0 && <div className="flex flex-wrap items-center gap-1.5 text-[11.5px] text-mute">{chips}</div>}
        {rows.length > 0 && <CostPanel rows={rows} />}
      </div>
    </Dropdown>
  )
}
