import clsx from 'clsx'
import { useLayoutEffect, useRef, useState } from 'react'

import { GainMet, GainMissed, GainScant, GainWorse, type Expected, type Gain } from '../../api/tracker'
import { focusIn } from '../../app/desk-list'
import { Age } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { ShowMore, useShown } from '../../ui/windowed-list'
import { GainWord, gotWords, WORDS } from './health-gain'

const PANEL_ROWS = 3

function counters(list: Expected[]): string {
  const of = (verdict?: Gain) => list.filter(e => e.verdict === verdict).length
  return [
    [of(GainWorse), WORDS[GainWorse][0]],
    [of(GainMissed), WORDS[GainMissed][0]],
    [of(GainMet), WORDS[GainMet][0]],
    [of(), 'waiting'],
    [of(GainScant), WORDS[GainScant][0]],
  ]
    .filter(([n]) => n)
    .map(([n, word]) => `${n} ${word}`)
    .join(' · ')
}

function Row({ e, bare }: { e: Expected; bare: boolean }) {
  const body = (
    <>
      <span className="flex items-baseline gap-2">
        <span className={clsx('flex-none font-mono', e.gone ? 'text-mute' : 'text-accent')}>#{e.item}</span>
        <span className={clsx('min-w-0 flex-1', e.gone ? 'break-words' : 'truncate phone:whitespace-normal')}>
          {e.title}
        </span>
        <span className="flex-none text-time">
          <GainWord e={e} />
        </span>
      </span>
      <span className="flex items-baseline gap-2 text-meta text-mute">
        <span className="min-w-0 flex-1 break-words">
          {[!bare && e.label, `${e.from} → ${e.to}`, gotWords(e)].filter(Boolean).join(' · ')}
        </span>
        {!!e.settled && <Age epoch={e.settled} className="flex-none text-time text-faint" />}
      </span>
    </>
  )
  return (
    <li className="border-t border-line text-body">
      {e.gone ? (
        <div className="py-1.5">{body}</div>
      ) : (
        <a href={recordHref('item', e.item)} title={e.title} className="block rounded-md py-1.5 hover:bg-hover">
          {body}
        </a>
      )}
    </li>
  )
}

type ExpectedGainsProps = { list?: Expected[]; full?: boolean; bare?: boolean }

// The gains issues promised by Health figures with what came of them; `full` starts with a whole window, `bare` leaves out the figure.
export function ExpectedGains({ list = [], full = false, bare = false }: ExpectedGainsProps) {
  const head = full ? 0 : PANEL_ROWS
  const [open, setOpen] = useState(full)
  const rest = useShown(list.slice(head))
  const shown = [...list.slice(0, head), ...(open ? rest.shown : [])]
  const rows = useRef<HTMLUListElement>(null)
  const from = useRef(0)
  // The button may be gone, so the focus goes to the first new link.
  useLayoutEffect(() => {
    if (!from.current) return
    const added = [...(rows.current?.children ?? [])].slice(from.current)
    from.current = 0
    focusIn(added.map(li => li.querySelector<HTMLElement>('a')).find(a => !!a) ?? undefined)
  }, [shown.length])
  if (!list.length) return null
  const more = () => {
    from.current = shown.length
    if (open) rest.more()
    else setOpen(true)
  }
  return (
    <div className="mt-3">
      <div className="mb-1 flex flex-wrap items-baseline gap-x-2 border-t border-line pt-1">
        <h3 className="text-meta text-mute">Expected gains</h3>
        <span className="text-time text-faint">{counters(list)}</span>
      </div>
      <ul ref={rows}>
        {shown.map(e => (
          <Row key={e.item} e={e} bare={bare} />
        ))}
      </ul>
      <ShowMore hidden={list.length - shown.length} onShow={more} flush />
    </div>
  )
}
