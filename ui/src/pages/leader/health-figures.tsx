import type { ReactNode } from 'react'

import clsx from 'clsx'
import { lazy, Suspense, useLayoutEffect, useRef, useState } from 'react'

import { focusIn } from '../../app/desk-list'
import { Age } from '../../ui/marks'

import type { BoardHealth, HealthFigure } from '../../api/web'

const FigureWeeks = lazy(() => import('./health-weeks').then(m => ({ default: m.FigureWeeks })))

// The rule whose findings show on their figure, not in the list.
export const FIGURES = 'figures'
export const MORE = 'min-h-6 cursor-pointer text-left text-body text-accent hover:underline phone:min-h-11'

// The figures of landed issues, each by its name without the group's suffix.
const SECTIONS: [title: string, names: string[]][] = [
  ['Faster', ['own-time', 'code-rounds']],
  ['Cheaper · tokens per issue', ['tokens-s', 'tokens-m', 'tokens-l']],
  ['Cleaner · no blocker or should', ['first-design', 'first-review']],
  ['Easier · per issue', ['questions', 'reworks']],
]
const GROUPS = ['-ui', '-no-ui']
const COLS =
  'grid grid-cols-[minmax(0,1fr)_7rem_7rem] gap-x-2 @xl:grid-cols-[minmax(0,1fr)_15.5rem_15.5rem] @xl:items-baseline'

export const groupWord = (f: HealthFigure) => (f.group === 'UI' ? 'with UI' : f.group)
const rowWord = (f: HealthFigure) => (f.size ? `size ${f.size}` : f.label)
export const usualWord = (f: HealthFigure) => {
  if (!f.value) return 'none this week'
  return f.usual ? `usually ${f.usual}` : 'no usual yet'
}
const markWord = (f: HealthFigure) => (f.off && 'worse') || (f.better && 'better') || ''

// The figures in the order Health draws them.
export function drawnOrder(figures: HealthFigure[]): HealthFigure[] {
  const names = SECTIONS.flatMap(([, rows]) => rows.flatMap(row => GROUPS.map(g => row + g)))
  const grouped = names.flatMap(name => figures.filter(f => f.name === name))
  return [...grouped, ...figures.filter(f => !grouped.includes(f))]
}

export const figurePhrase = (f: HealthFigure) =>
  [f.label, f.size, groupWord(f), f.value, markWord(f)].filter(Boolean).join(' ')

export function Value({ f }: { f: HealthFigure }) {
  return (
    <span className="flex items-baseline gap-1.5">
      <span className={clsx('text-title font-medium tabular-nums', f.off && 't-fail tone', !f.value && 'text-faint')}>
        {f.value || '—'}
      </span>
      {markWord(f) && <span className={clsx('tone text-time', f.off ? 't-fail' : 't-done')}>{markWord(f)}</span>}
    </span>
  )
}

const PRESS = 'min-w-0 cursor-pointer rounded-md px-1 py-0.5 text-left hover:bg-hover phone:min-h-11'

type CellProps = { f: HealthFigure; onOpen: (name: string) => void }

const spoken = (f: HealthFigure) =>
  [rowWord(f), groupWord(f), f.value, markWord(f), usualWord(f)].filter(Boolean).join(' ')

const Cell = ({ f, onOpen }: CellProps) => (
  <button
    type="button"
    data-figure={f.name}
    aria-label={spoken(f)}
    onClick={() => onOpen(f.name)}
    className={clsx(PRESS, 'group @xl:grid @xl:grid-cols-2 @xl:items-baseline')}
  >
    <Value f={f} />
    <span className="block text-time text-faint tabular-nums">
      {usualWord(f)}
      <span className="ml-1 hidden text-accent in-data-key-cue:@xl:group-focus-visible:inline">⏎</span>
    </span>
  </button>
)

function Sections({ figures, onOpen }: { figures: HealthFigure[]; onOpen: (name: string) => void }) {
  const find = (name: string) => figures.find(f => f.name === name)
  return (
    <div className="mb-3">
      <div className={clsx(COLS, 'text-label tracking-wide text-mute uppercase')}>
        <span />
        <span className="px-1">With UI</span>
        <span className="px-1">No UI</span>
      </div>
      {SECTIONS.map(([title, names]) => {
        const rows = names.flatMap(name => {
          const cells = GROUPS.map(g => find(name + g))
          const some = cells.find(Boolean)
          return some ? [{ name, label: rowWord(some), cells }] : []
        })
        if (!rows.length) return null
        return (
          <div key={title} className="mt-1 border-t border-line pt-1">
            <h3 className="text-meta text-mute">{title}</h3>
            {rows.map(({ name, label, cells }) => (
              <div key={name} className={COLS}>
                <span className="py-0.5 pl-2 text-body">{label}</span>
                {cells.map((f, n) =>
                  f ? (
                    <Cell key={f.name} f={f} onOpen={onOpen} />
                  ) : (
                    <span key={GROUPS[n]} className="px-1 py-0.5 text-time text-faint">
                      {name === 'first-design' ? 'no design' : 'none yet'}
                    </span>
                  ),
                )}
              </div>
            ))}
          </div>
        )
      })}
    </div>
  )
}

const Figure = ({ f, since, onOpen }: CellProps & { since?: number }) => (
  <button type="button" data-figure={f.name} onClick={() => onOpen(f.name)} className={clsx(PRESS, '-ml-1')}>
    <Value f={f} />
    <span className="block text-meta text-mute">{f.label}</span>
    <span className="block text-time text-faint">
      {usualWord(f)}
      {f.off && since !== undefined && (
        <>
          {' · above '}
          <Age epoch={since} />
        </>
      )}
    </span>
  </button>
)

const sinceOf = (health: BoardHealth, name: string) =>
  health.findings?.find(f => f.rule === FIGURES && f.subject === name)?.since

function Figures({ health, onOpen }: { health: BoardHealth; onOpen: (name: string) => void }) {
  const figures = health.figures ?? []
  if (!figures.some(f => f.value))
    return <p className="text-body text-mute">Too little data for figures yet: nothing to count in the last 7 days.</p>
  const grouped = figures.filter(f => f.group)
  const whole = figures.filter(f => !f.group)
  return (
    <>
      {!!grouped.length && <Sections figures={grouped} onOpen={onOpen} />}
      {!!grouped.length && !!whole.length && (
        <h3 className="mb-1 border-t border-line pt-1 text-meta text-mute">All issues</h3>
      )}
      <div className="grid grid-cols-2 items-start gap-x-2 gap-y-2 @lg:grid-cols-4">
        {whole.map(f => (
          <Figure key={f.name} f={f} since={sinceOf(health, f.name)} onOpen={onOpen} />
        ))}
      </div>
    </>
  )
}

export const WeeksShimmer = () => (
  <div className="shimmer h-4 w-2/3 rounded" role="status" aria-label="Loading the weeks" />
)

// The figures of a leader's Health, or the one that is open in their place; `back` closes it.
export function useFigures(role: string, health?: BoardHealth): { body: ReactNode; back?: () => void } {
  const [name, setName] = useState<string>()
  const left = useRef<string>(undefined)
  const box = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (name || !left.current) return
    focusIn(box.current?.querySelector<HTMLElement>(`[data-figure="${left.current}"]`) ?? undefined)
    left.current = undefined
  }, [name])
  if (!health) return { body: null }
  const f = health.figures?.find(x => x.name === name)
  const back = () => {
    left.current = name
    setName(undefined)
  }
  return {
    back: f && back,
    body: (
      <div ref={box}>
        {f ? (
          <Suspense fallback={<WeeksShimmer />}>
            <FigureWeeks key={f.name} role={role} f={f} since={sinceOf(health, f.name)} onBack={back} />
          </Suspense>
        ) : (
          <Figures health={health} onOpen={setName} />
        )}
      </div>
    ),
  }
}
