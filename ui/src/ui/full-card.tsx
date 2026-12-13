import { createContext, useContext, useEffect, useMemo, useRef, type ReactNode } from 'react'

import { getCard, isDry, type CardName } from '../lib/api'
import { usePoll } from '../lib/poll'
import { normalize, useBoard } from '../lib/store'
import { PageHead } from './page-head'
import { Empty } from './section'
import { Skeleton } from './skeleton'
import { WideGrid } from './widget'

import type { Board } from '../lib/types'

const POLL_MS = 10000

const CardBoard = createContext<Board | null | undefined>(undefined)

// The board a card reads: on its full page the live board with the keys the page fetched over it.
export function useCardBoard(): Board | null {
  const over = useContext(CardBoard)
  const live = useBoard()
  return over === undefined ? live : over
}

// The frame of a card's page: its PageHead over the body.
export const FullPage = ({ title, children }: { title: string; children: ReactNode }) => (
  <div className="flex min-w-0 flex-col">
    <PageHead title={title} />
    {children}
  </div>
)

// A card's full page, or without `title` its body alone: a Skeleton until its request answers, then the card, fetched again when a key moves on the live board.
export function FullCard({ name, title, children }: { name: CardName; title?: string; children: ReactNode }) {
  const live = useBoard()
  const { data, err, reload } = usePoll(name, getCard, POLL_MS)
  const seen = useRef<unknown[] | null>(null)
  useEffect(() => {
    const now = data ? Object.keys(data).map(k => (live ? Reflect.get(live, k) : undefined)) : null
    const before = seen.current
    seen.current = now
    if (now && before && now.some((v, i) => v !== before[i])) reload()
  })
  const fetched = useMemo(() => (live && data ? normalize({ ...live, ...data }) : null), [live, data])
  const board = isDry() ? live : fetched
  const body = board ? (
    <CardBoard.Provider value={board}>{title ? <WideGrid>{children}</WideGrid> : children}</CardBoard.Provider>
  ) : (
    <>
      <Skeleton failed={!!err} />
      {err && <Empty compact>{err}</Empty>}
    </>
  )
  return title ? <FullPage title={title}>{body}</FullPage> : body
}
