import clsx from 'clsx'
import { useLayoutEffect, useRef, useState } from 'react'

import { focusIn } from '../../app/desk-list'
import { getHealthFigure } from '../../lib/api'
import { usePoll } from '../../lib/poll'
import { Age } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { Empty } from '../../ui/section'
import { ExpectedGains } from './health-expected'
import { groupWord, MORE, usualWord, Value, WeeksShimmer } from './health-figures'
import { counted, nounOf } from './health-gain'

import type { HealthFigure, HealthWeek } from '../../api/web'

const POLL_MS = 60_000
const ITEMS = 5 // of a week, before its first Show more
const MORE_ITEMS = 20

const day = (at: number) => new Date(at * 1000).toLocaleDateString([], { timeZone: 'UTC' })
const weekWord = (back: number) => (back ? `${counted(back, 'week')} before` : 'last 7 days')

const WEEK =
  'grid w-full grid-cols-[1rem_minmax(0,1fr)_4rem_5rem] items-baseline gap-x-1 px-1 py-1.5 text-left text-body'

function Items({ w, noun, bugs }: { w: HealthWeek; noun: string; bugs: boolean }) {
  const [count, setCount] = useState(ITEMS)
  const list = useRef<HTMLDivElement>(null)
  const from = useRef(0)
  // The button may be gone, so the focus goes to the first new row.
  useLayoutEffect(() => {
    if (from.current) focusIn(list.current?.querySelectorAll<HTMLElement>('a')[from.current])
  }, [count])
  const items = w.items ?? []
  const hidden = items.length - count
  const more = () => {
    from.current = count
    setCount(count + MORE_ITEMS)
  }
  return (
    <div ref={list} className="mb-1 ml-1 border-l border-line pl-3">
      {items.slice(0, count).map(it => (
        <a
          key={it.id}
          href={recordHref('item', it.id)}
          title={it.title}
          className="grid grid-cols-[3.5rem_minmax(0,1fr)_auto] items-baseline gap-x-2 py-1 text-body hover:bg-hover phone:min-h-11"
        >
          <span className="font-mono text-accent">#{it.id}</span>
          <span className="truncate phone:whitespace-normal">{it.title}</span>
          <span className="text-time text-mute tabular-nums">{it.value}</span>
        </a>
      ))}
      {bugs && !items.length && !w.gone && (
        <Empty compact>
          {w.value?.startsWith('0 of ') ? 'No bug brought' : 'Its bugs are no longer listed; the week keeps its number'}
        </Empty>
      )}
      {hidden > 0 && (
        <button type="button" onClick={more} className={MORE}>
          Show {Math.min(hidden, MORE_ITEMS)} more
        </button>
      )}
      {!!w.gone && (
        <p className="py-1 text-meta text-mute">
          {counted(w.gone, noun)} {w.gone === 1 ? 'is' : 'are'} deleted; the week keeps its number
        </p>
      )}
    </div>
  )
}

function Week({ w, back, noun, bugs }: { w: HealthWeek; back: number; noun: string; bugs: boolean }) {
  const [open, setOpen] = useState(back === 0)
  // A week of bugs says its landed count in its value.
  const count = bugs ? '' : counted(w.n, noun)
  const cells = (
    <>
      <span title={`${day(w.from)} – ${day(w.to - 1)}`}>
        {weekWord(back)}
        {!!w.n && (
          <span
            aria-hidden="true"
            className="ml-2 hidden text-time text-accent in-data-key-cue:group-focus-visible:inline"
          >
            ⏎ {open ? 'fold' : 'unfold'}
          </span>
        )}
      </span>
      <span className={clsx('text-right font-medium tabular-nums', !w.value && 'text-faint')}>{w.value || '—'}</span>
      <span className="text-right text-time text-faint tabular-nums">{w.n ? count : 'none'}</span>
    </>
  )
  if (!w.n)
    return (
      <div className={clsx(WEEK, 'border-t border-line')}>
        <span />
        {cells}
      </div>
    )
  return (
    <div className="border-t border-line">
      <button
        type="button"
        data-week
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={clsx(WEEK, 'group cursor-pointer rounded-md hover:bg-hover phone:min-h-11')}
      >
        <span aria-hidden="true" className="text-faint">
          {open ? '▾' : '▸'}
        </span>
        {cells}
      </button>
      {open && <Items w={w} noun={noun} bugs={bugs} />}
    </div>
  )
}

// In Bridge the record's column alone scrolls: scrollIntoView would move the page and hide the column's title.
function toStart(box: HTMLElement) {
  const pane = box.closest('[data-desk-detail]')
  if (pane) pane.scrollTop = 0
  else (box.closest('section[aria-label="Health"]') ?? box).scrollIntoView({ block: 'start' })
}

type FigureWeeksProps = { role: string; f: HealthFigure; since?: number; onBack: () => void }

// An open figure: its weeks, each with the items behind it.
export function FigureWeeks({ role, f, since, onBack }: FigureWeeksProps) {
  const { data, err, reload } = usePoll(f.name, (name, signal) => getHealthFigure(role, name, signal), POLL_MS)
  const box = useRef<HTMLDivElement>(null)
  const loaded = !!data
  // The first week once drawn, the way back till then, in sight from the start of Health; never away from what the user
  // picked meanwhile.
  useLayoutEffect(() => {
    const el = box.current
    const back = el?.querySelector<HTMLElement>('[data-back]')
    if (!el || !back) return
    const active = document.activeElement
    if (loaded && active !== back && active !== document.body) return
    focusIn(el.querySelector<HTMLElement>('[data-week]') ?? back)
    toStart(el)
  }, [loaded])
  const title = [f.label, f.size && `size ${f.size}`, groupWord(f)].filter(Boolean).join(' · ')
  const weeks = data?.weeks ?? []
  return (
    <div ref={box}>
      <div className="mb-2 flex items-baseline gap-2">
        <button type="button" data-back onClick={onBack} className={clsx(MORE, 'flex-none rounded-md')}>
          ‹ Health
          <span aria-hidden="true" className="hidden font-mono text-time text-faint in-data-key-cue:inline">
            {' '}
            esc
          </span>
        </button>
        <h3 className="min-w-0 flex-1 text-title font-medium first-letter:uppercase">{title}</h3>
      </div>
      <div className="mb-2 flex flex-wrap items-baseline gap-x-2">
        <Value f={f} />
        <span className="text-time text-faint">
          {usualWord(f)} · {f.more ? 'more' : 'less'} is better
          {f.off && since !== undefined && (
            <>
              {' · worse for '}
              <Age epoch={since} />
            </>
          )}
        </span>
      </div>
      {err && (
        <p className="py-1.5 text-body">
          <span className="t-fail tone">{err}</span>{' '}
          <button type="button" onClick={reload} className={MORE}>
            Try again
          </button>
        </p>
      )}
      {!data && !err && <WeeksShimmer />}
      {data && !weeks.length && <p className="text-body text-mute">No week is stored yet.</p>}
      {weeks.map((w, n) => (
        <Week key={w.from} w={w} back={n} noun={nounOf(role, f.name)} bugs={f.name === 'bugs'} />
      ))}
      <ExpectedGains list={data?.expected} full bare />
    </div>
  )
}
