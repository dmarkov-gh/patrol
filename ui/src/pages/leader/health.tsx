import clsx from 'clsx'
import { Fragment, useState } from 'react'

import { useBoardKey } from '../../lib/store'
import { Age } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { leaderCard } from './leader'

import type { BoardHealth as Health, HealthFigure, HealthFinding } from '../../api/web'
import type { DeskHealth } from '../../app/desk-shell'

// The rule whose findings show on their figure, not in the list.
const FIGURES = 'figures'
const CLOCK = /(?:,? since|, the first at) \d\d-\d\d \d\d:\d\d/g
const REF = /(#\d+)/

// The finding's head line and the lines under it, without clock times: the age stands beside them.
function linesOf(text: string): [string, string[]] {
  const [first, ...rest] = text.replace(CLOCK, '').split('\n')
  const head = first.replace(/:$/, '').replace("the user's", 'your')
  return [head.charAt(0).toUpperCase() + head.slice(1), rest.map(l => l.trim())]
}

function Refs({ text }: { text: string }) {
  return text.split(REF).map((part, n) => (
    <Fragment key={n}>
      {n % 2 ? (
        <a href={recordHref('item', part.slice(1))} className="font-mono text-accent hover:underline">
          {part}
        </a>
      ) : (
        <>{part}</>
      )}
    </Fragment>
  ))
}

const Since = ({ at }: { at: number }) => <Age epoch={at} className="flex-none text-time text-faint" />

function Figure({ f, since }: { f: HealthFigure; since?: number }) {
  return (
    <div className="min-w-0">
      <div className={clsx('text-title font-medium tabular-nums', f.off && 't-fail tone')}>{f.value || '—'}</div>
      <div className="text-meta text-mute">{f.label}</div>
      {f.usual && (
        <div className="text-time text-faint">
          usually {f.usual}
          {f.off && since !== undefined && (
            <>
              {' · above '}
              <Age epoch={since} />
            </>
          )}
        </div>
      )}
    </div>
  )
}

function Figures({ health }: { health: Health }) {
  const figures = health.figures ?? []
  if (!figures.some(f => f.usual))
    return (
      <p className="text-body text-mute">
        Too little data for figures yet: they need 10 items in the last 7 days and 3 weeks before.
      </p>
    )
  const since = (name: string) => health.findings?.find(f => f.rule === FIGURES && f.subject === name)?.since
  return (
    <div className="grid grid-cols-2 gap-x-4 gap-y-2 @lg:grid-cols-4">
      {figures.map(f => (
        <Figure key={f.name} f={f} since={since(f.name)} />
      ))}
    </div>
  )
}

const ROW = 'border-t border-line py-1.5 text-body'
const SUB = 'ml-1 border-l border-line pl-3 text-meta text-mute'
const MORE = 'cursor-pointer text-body text-accent hover:underline'

const PANEL_ROWS = 3
const PANEL_SUBS = 2

// `full` opens every line under the head.
function Finding({ f, full = false }: { f: HealthFinding; full?: boolean }) {
  const [open, setOpen] = useState(full)
  const [head, subs] = linesOf(f.text)
  const shown = open ? subs : subs.slice(0, PANEL_SUBS)
  return (
    <li className={ROW}>
      <div className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 break-words">
          <Refs text={head} />
        </span>
        <Since at={f.since} />
      </div>
      {!!subs.length && (
        <div className={SUB}>
          {shown.map((l, n) => (
            <div key={n} className={clsx(!open && 'truncate')} title={l}>
              <Refs text={l} />
            </div>
          ))}
          {subs.length > shown.length && (
            <button type="button" onClick={() => setOpen(true)} className={MORE}>
              +{subs.length - shown.length} more
            </button>
          )}
        </div>
      )}
    </li>
  )
}

const standing = (health: Health) => (health.findings ?? []).filter(f => f.rule !== FIGURES)

function Findings({ found, full }: { found: HealthFinding[]; full?: boolean }) {
  if (!found.length) return <div className={clsx(ROW, 'text-mute')}>Nothing stuck</div>
  return (
    <ul>
      {found.map(f => (
        <Finding key={f.rule + f.subject} f={f} full={full} />
      ))}
    </ul>
  )
}

// A leader's board figures beside their usual level and its standing findings, as a section of its page.
export function BoardHealth({ role }: { role: string }) {
  const health = useBoardKey(b => leaderCard(b, role).health)
  const [all, setAll] = useState(false)
  if (!health) return null
  const found = standing(health)
  const shown = all ? found : found.slice(0, PANEL_ROWS)
  return (
    <section aria-label="Health" className="border-b border-line px-3 py-3">
      <div className="mb-2 flex items-center gap-2">
        <h2 className="text-label tracking-wide text-mute uppercase">Health</h2>
        <span className="text-time text-faint">last 7 days</span>
      </div>
      <Figures health={health} />
      <div className="mt-2">
        <Findings found={shown} />
        {found.length > shown.length && (
          <button type="button" onClick={() => setAll(true)} className={MORE}>
            Show {found.length - shown.length} more
          </button>
        )}
      </div>
    </section>
  )
}

// The same for a leader's desk: the row over its list and what the record's column shows.
export function useDeskHealth(role: string): DeskHealth | undefined {
  const health = useBoardKey(b => leaderCard(b, role).health)
  if (!health) return undefined
  const found = standing(health)
  const off = health.figures?.find(f => f.off)
  return {
    standing: found.length,
    off: off && `${off.label} ${off.value} above usual`,
    body: (
      <>
        <Figures health={health} />
        <div className="mt-2">
          <Findings found={found} full />
        </div>
      </>
    ),
  }
}
