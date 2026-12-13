import type { ReactNode } from 'react'

import clsx from 'clsx'

import { RowFrame } from '../../rows/parts'

export const Reason = ({ children }: { children: ReactNode }) => (
  <div className="t-fail tone text-[11.5px] leading-snug break-words">{children}</div>
)

export function PatrolRow({
  lead,
  title,
  titleClass,
  children,
  right,
  below,
  className,
  nowrap,
  id,
}: {
  nowrap?: boolean
  id?: string
  lead: ReactNode
  title: ReactNode
  titleClass?: string
  children?: ReactNode
  right?: ReactNode
  below?: ReactNode
  className?: string
}) {
  return (
    <RowFrame
      id={id}
      lead={lead}
      title={title}
      titleClass={titleClass}
      end={
        right && (
          <div className={clsx('flex whitespace-nowrap', nowrap ? 'flex-col items-end gap-1' : 'items-center gap-2')}>
            {right}
          </div>
        )
      }
      below={below}
      nowrap={nowrap}
      className={className}
    >
      {children}
    </RowFrame>
  )
}
