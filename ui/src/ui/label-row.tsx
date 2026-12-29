import type { ReactNode } from 'react'

import clsx from 'clsx'

type Props = { label: string; children: ReactNode; className?: string }

// A muted label beside its value; `className` gives the padding, text size and border.
export const LabelRow = ({ label, children, className }: Props) => (
  <div className={clsx('flex min-w-0 items-baseline gap-3', className)}>
    <span className="w-24 flex-none text-mute">{label}</span>
    <div className="min-w-0 flex-1 break-words">{children}</div>
  </div>
)
