import type { ReactNode } from 'react'

import { RefreshCw } from 'lucide-react'
import { useEffect, useEffectEvent, useState } from 'react'
import { createPortal } from 'react-dom'

import { errorText } from '../lib/error'
import { useFold } from '../lib/fold'
import { usePanel } from '../lib/route'
import { Section } from './section'

import type { Diff } from '../lib/types'

type DiffSectionProps = {
  id: string
  title: string
  count?: ReactNode
  k: string // read again when it changes
  read: () => Promise<Diff>
  bare?: boolean // no fold around it: a desk's diff tab, read at once
  slot?: HTMLElement | null // where a bare one draws its reload button, null until it is drawn; its count is left out
  children: (diff: Diff) => ReactNode
}

// A diff read from its route once unfolded, with a reload button; the reason stands in its place when it cannot be read.
export function DiffSection({ id, title, count, k: rev, read, bare, slot, children }: DiffSectionProps) {
  const panel = usePanel()
  const [unfolded] = useFold(id)
  const open = !!bare || unfolded
  const [got, setGot] = useState<{ k: string; diff?: Diff; err?: string } | null>(null)
  const [n, setN] = useState(0)
  const k = [rev, n].join('\0')
  const load = useEffectEvent(read)
  useEffect(() => {
    if (!open) return
    let live = true
    load()
      .then(diff => live && setGot({ k, diff }))
      .catch((e: unknown) => live && setGot({ k, err: errorText(e) }))
    return () => {
      live = false
    }
  }, [open, k])
  const cur = got?.k === k ? got : null
  const reload = open && (
    <button
      type="button"
      onClick={() => setN(n + 1)}
      title="Reload"
      aria-label="Reload the diff"
      data-desk-aside
      className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover"
    >
      <RefreshCw className="size-3.5" />
    </button>
  )
  const body = (
    <>
      {cur?.err && <div className="text-body text-fail">{cur.err}</div>}
      {cur?.diff && children(cur.diff)}
      {!cur && <div className="shimmer h-4 w-2/3 rounded" />}
    </>
  )
  if (bare)
    return (
      <div className="flex min-w-0 flex-col gap-1">
        {slot === undefined && (
          <div className="flex items-center justify-between text-12 text-faint">
            <span>{count}</span>
            {reload}
          </div>
        )}
        {slot && createPortal(reload, slot)}
        {body}
      </div>
    )
  return (
    <Section id={id} title={title} count={count} right={reload}>
      <div className={panel ? 'px-3 py-2.5' : 'px-4 py-3'}>{body}</div>
    </Section>
  )
}
