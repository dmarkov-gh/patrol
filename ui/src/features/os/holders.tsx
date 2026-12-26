import { useState } from 'react'
import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'

import { Age, ShowMore, useShown } from '../../sdk'
import { causeOf } from '../../sdk/patrol'

import type { AwakeHolder, AwakeView } from '../../sdk'

const KIND_WORDS: Record<string, string> = {
  PreventSystemSleep: 'system sleep',
  PreventUserIdleSystemSleep: 'idle sleep',
  PreventUserIdleDisplaySleep: 'display sleep',
}

const kindWords = (kinds: string[]) => [...new Set(kinds)].map(k => KIND_WORDS[k] ?? k).join(' · ')

function Cause({ label, holders }: { label: string; holders: AwakeHolder[] }) {
  const [open, setOpen] = useState(false)
  const since = Math.min(...holders.flatMap(h => (h.since ? [h.since] : [])))
  const count = holders.length > 1 || holders[0].cause === 'patrol' ? ` · ${holders.length}` : ''
  const { shown, hidden, more } = useShown(holders, undefined, 10)
  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex w-full cursor-pointer items-start gap-2 py-1 text-left text-12h hover:bg-hover/70 phone:min-h-11 phone:items-center"
      >
        <ChevronRight
          className={clsx('mt-0.5 size-3.5 flex-none text-faint transition-transform', open && 'rotate-90')}
          aria-hidden
        />
        <span className="min-w-0 flex-1 break-words">
          {label + count}
          <span className="text-mute"> · {kindWords(holders.flatMap(h => h.kinds))}</span>
        </span>
        {Number.isFinite(since) && <Age epoch={since} className="flex-none text-faint" />}
      </button>
      {open && (
        <ul className="ml-1.5 border-l border-line pl-3 text-meta text-mute">
          {shown.map(h => (
            <li key={h.pid} className="py-0.5 break-words">
              <span className="font-mono">pid {h.pid}</span> · {h.process} · {kindWords(h.kinds)}
              {h.name ? ` · "${h.name}"` : ''}
            </li>
          ))}
          {hidden > 0 && (
            <li>
              <ShowMore hidden={hidden} onShow={more} flush />
            </li>
          )}
        </ul>
      )}
    </li>
  )
}

// What keeps the Mac awake, one row a cause, each opening to its processes.
export function Holders({ view }: { view: AwakeView | undefined }) {
  if (!view?.at) return <p className="text-12h text-mute">no reading yet</p>
  const causes = new Map<string, AwakeHolder[]>()
  for (const h of view.holders ?? []) {
    const label = causeOf(h)
    causes.set(label, [...(causes.get(label) ?? []), h])
  }
  if (!causes.size) return null
  return (
    <ul aria-label="Keeps the Mac awake" className="flex min-w-0 flex-col">
      {[...causes].map(([label, holders]) => (
        <Cause key={label} label={label} holders={holders} />
      ))}
    </ul>
  )
}
