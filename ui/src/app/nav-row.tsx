import clsx from 'clsx'
import { ChevronRight, Maximize, Minimize, type LucideIcon } from 'lucide-react'
import { type ReactNode } from 'react'

import { href, usePanel } from '../lib/route'
import { WideMark } from '../ui/marks'
import { openWideAt, plainClick, routePath, usePair } from './wide-link'

export function NavRow({
  to,
  anchor,
  icon: Icon,
  label,
  note,
  block,
}: {
  to: string[]
  anchor?: string
  icon: LucideIcon
  label: string
  note: ReactNode
  block?: boolean // a block the wide main page shows
}) {
  const panel = usePanel()
  const { paired, wideRoute } = usePair()
  const shown = paired && routePath(to) === wideRoute
  const collapses = shown && !!block
  const target = collapses ? to.slice(0, 1) : to
  const scrolls = paired && !!anchor && to.length === 1
  const tip = block ? 'Collapse ' + label : 'In the wide tab'
  return (
    <a
      href={href(...target) + (anchor ? '#' + anchor : '')}
      onClick={e => {
        if (!(collapses || scrolls) || e.defaultPrevented || !plainClick(e)) return
        e.preventDefault()
        openWideAt(target, anchor)
      }}
      aria-current={shown ? 'page' : undefined}
      title={shown ? tip : undefined}
      className={clsx(
        'relative flex min-w-0 items-center border-t border-line text-[13px] first:border-t-0 hover:bg-hover',
        panel ? 'gap-2 px-3 py-2' : 'gap-3 px-4 py-2.5',
        shown && 'bg-hover',
      )}
    >
      <Icon className="size-4 flex-none text-mute" />
      <span className="flex-none font-medium">{label}</span>
      <span className="min-w-0 flex-1 truncate text-right text-[12px] text-mute">{note}</span>
      {paired ? <PairedCue shown={shown} block={block} /> : <ChevronRight className="size-3.5 flex-none text-faint" />}
    </a>
  )
}

function PairedCue({ shown, block }: { shown: boolean; block?: boolean }) {
  if (!block)
    return (
      <>
        {shown && <span className="sr-only">in the wide tab</span>}
        <WideMark />
      </>
    )
  if (!shown)
    return <Maximize role="img" aria-label="expands in the wide tab" className="size-3 flex-none text-faint" />
  return (
    <>
      <span className="sr-only">expanded in the wide tab, a click collapses it</span>
      <Minimize aria-hidden className="size-3 flex-none text-faint" />
    </>
  )
}
