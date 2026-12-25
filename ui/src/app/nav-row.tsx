import clsx from 'clsx'
import { ChevronRight, type LucideIcon } from 'lucide-react'
import { type ReactNode } from 'react'

import { href, usePanel } from '../lib/route'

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
  return (
    <a
      data-list-row
      data-key-row
      href={href(...to) + (anchor ? '#' + anchor : '')}
      className={clsx(
        'relative flex min-w-0 items-center border-t border-line text-body first:border-t-0 hover:bg-hover',
        panel ? 'gap-2 px-3 py-2' : 'gap-3 px-4 py-2.5',
      )}
    >
      <Icon className="size-4 flex-none text-mute" />
      <span className="flex-none font-medium">{label}</span>
      <span className="min-w-0 flex-1 truncate text-right text-12 text-mute">{note}</span>
      <ChevronRight className="size-3.5 flex-none text-faint" />
    </a>
  )
}
