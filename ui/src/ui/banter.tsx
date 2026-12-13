import type { ReactNode } from 'react'

import clsx from 'clsx'

import { usePanel } from '../lib/route'
import { Empty, Section } from './section'

// The Banter section of a detail page: the one `composer` on top, then the feed's rows, the newest first.
export function Banter({
  id,
  count,
  composer,
  loading,
  error,
  empty,
  more,
  children,
}: {
  id: string
  count: number
  composer?: ReactNode
  loading?: string // the label of the shimmer line while the rows load
  error?: ReactNode
  empty: string
  more?: ReactNode // the window's Show more, the last row
  children?: ReactNode
}) {
  const panel = usePanel()
  const pad = clsx('py-2.5', panel ? 'px-3' : 'px-4')
  return (
    <Section id={id} title="Banter" count={count}>
      {composer}
      {loading && (
        <div className={pad}>
          <div className="shimmer h-4 w-2/3 rounded" role="status" aria-label={loading} />
        </div>
      )}
      {error && <div className={clsx(pad, 'text-[13px] text-fail')}>{error}</div>}
      {count > 0 && children ? <ol className={clsx(pad, 'flex flex-col gap-4')}>{children}</ol> : null}
      {more}
      {count === 0 && !loading && <Empty>{empty}</Empty>}
    </Section>
  )
}
