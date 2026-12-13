import clsx from 'clsx'
import { ChevronRight, type LucideIcon } from 'lucide-react'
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
}: {
  to: string[]
  anchor?: string
  icon: LucideIcon
  label: string
  note: ReactNode
}) {
  const panel = usePanel()
  const { paired, wideRoute } = usePair()
  const shown = paired && routePath(to) === wideRoute
  const toBlock = paired && !!anchor && to.length === 1
  return (
    <a
      href={href(...to) + (anchor ? '#' + anchor : '')}
      onClick={e => {
        if (!toBlock || e.defaultPrevented || !plainClick(e)) return
        e.preventDefault()
        openWideAt(to, anchor)
      }}
      aria-current={shown ? 'page' : undefined}
      title={shown ? 'In the wide tab' : undefined}
      className={clsx(
        'relative flex min-w-0 items-center border-t border-line text-[13px] first:border-t-0 hover:bg-hover',
        panel ? 'gap-2 px-3 py-2' : 'gap-3 px-4 py-2.5',
        shown && 'bg-hover',
      )}
    >
      <Icon className="size-4 flex-none text-mute" />
      <span className="flex-none font-medium">{label}</span>
      <span className="min-w-0 flex-1 truncate text-right text-[12px] text-mute">{note}</span>
      {paired ? (
        <>
          {shown && <span className="sr-only">in the wide tab</span>}
          <WideMark />
        </>
      ) : (
        <ChevronRight className="size-3.5 flex-none text-faint" />
      )}
    </a>
  )
}
