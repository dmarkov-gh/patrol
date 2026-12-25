import type { ReactNode } from 'react'

import { keepFrame } from '../app/blocks'
import { noAction } from '../app/key-echo'
import { routeOf } from '../lib/hash'
import { goHash, href, useShortWindow } from '../lib/route'
import { usePersistent } from '../lib/store'
import { HERO_FOLD } from '../scene/hero'
import { goBack } from '../ui/page-head'

import type { ColumnKey } from '../ui/columns'

export const HOME = { label: 'home', href: href('patrol') }

export const RowLine = ({ title, count, mark }: { title: string; count?: number; mark?: ReactNode }) => (
  <span className="flex h-7 items-center gap-2 px-3">
    <span className="min-w-0 flex-1 truncate">{title}</span>
    <span className="flex-none text-12 text-mute tabular-nums">{count || undefined}</span>
    <span className="flex w-4 flex-none justify-center text-faint">{mark}</span>
  </span>
)

// Esc to a column whose address is the previous history entry goes back to that entry.
export function goColumn(next: string, back?: boolean) {
  if (back && goBack(hash => routeOf(hash).join('/') === routeOf(next).join('/'))) return
  goHash(next)
}

// `z`: folds the hero over the columns, which a short window keeps folded.
export function useFoldKey(): ColumnKey {
  const [folded, setFolded] = usePersistent(HERO_FOLD, false)
  const short = useShortWindow()
  return {
    letter: 'z',
    label: 'fold',
    run: () => {
      if (short) noAction()
      else keepFrame(() => setFolded(!folded))
    },
  }
}
