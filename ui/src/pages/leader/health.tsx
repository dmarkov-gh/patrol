import clsx from 'clsx'
import { Fragment, lazy, Suspense, useState } from 'react'

import { HealthMarks } from '../../app/desk-record'
import { useBoardKey } from '../../lib/store'
import { Age } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { Section } from '../../ui/section'
import { drawnOrder, figurePhrase, FIGURES, MORE, useFigures } from './health-figures'
import { leaderCard } from './leader'

import type { BoardHealth as Health, HealthFinding } from '../../api/web'
import type { DeskHealth } from '../../app/desk-record'

const ExpectedGains = lazy(() => import('./health-expected').then(m => ({ default: m.ExpectedGains })))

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

const ROW = 'border-t border-line py-1.5 text-body'
const SUB = 'ml-1 border-l border-line pl-3 text-meta text-mute'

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

function Gains({ health, full }: { health: Health; full?: boolean }) {
  if (!health.expected?.length) return null
  return (
    <Suspense
      fallback={
        <div className="shimmer mt-3 h-4 w-2/3 rounded" role="status" aria-label="Loading the expected gains" />
      }
    >
      <ExpectedGains list={health.expected} full={full} />
    </Suspense>
  )
}

// The head line of a folded Health: what stands, the first figure worse than usual and the ones better.
function healthSummary(health: Health): { standing: number; off?: string; better?: string } {
  const figures = drawnOrder(health.figures ?? [])
  const off = figures.find(f => f.off)
  const better = figures.filter(f => f.better)
  const firstBetter = better.length ? figurePhrase(better[0]) : undefined
  return {
    standing: standing(health).length,
    off: off && figurePhrase(off),
    better: off && better.length ? `${better.length} better` : firstBetter,
  }
}

function Summary({ health }: { health: Health }) {
  const { standing, off, better } = healthSummary(health)
  return (
    <span className="phone:whitespace-normal">
      {standing} standing · <HealthMarks off={off} better={better} />
    </span>
  )
}

// A leader's board figures beside their usual level and its standing findings, as a section of its page.
export function BoardHealth({ role }: { role: string }) {
  const health = useBoardKey(b => leaderCard(b, role).health)
  const [all, setAll] = useState(false)
  const { body, back } = useFigures(role, health)
  if (!health) return null
  const found = standing(health)
  const shown = all ? found : found.slice(0, PANEL_ROWS)
  if (back)
    return (
      <section aria-label="Health" className="border-b border-line px-3 py-3">
        {body}
      </section>
    )
  return (
    <Section id={`health-${role}`} label="Health" title="Health" count={<Summary health={health} />}>
      <div className="px-3 py-3">
        {body}
        <div className="mt-2">
          <Findings found={shown} />
          {found.length > shown.length && (
            <button type="button" onClick={() => setAll(true)} className={MORE}>
              Show {found.length - shown.length} more
            </button>
          )}
        </div>
        <Gains health={health} />
      </div>
    </Section>
  )
}

// The same for a leader's desk: the row over its list and what the record's column shows.
export function useDeskHealth(role: string): DeskHealth | undefined {
  const health = useBoardKey(b => leaderCard(b, role).health)
  const { body, back } = useFigures(role, health)
  if (!health) return undefined
  const found = standing(health)
  return {
    ...healthSummary(health),
    back,
    body: (
      <>
        {body}
        {!back && (
          <>
            <div className="mt-2">
              <Findings found={found} full />
            </div>
            <Gains health={health} full />
          </>
        )}
      </>
    ),
  }
}
