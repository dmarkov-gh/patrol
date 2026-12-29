import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ChevronRight, Search } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import { keepFrame } from '../app/blocks'
import { pickStop } from '../app/desk-shell'
import { edge, noAction, whyOff } from '../app/key-echo'
import { carryPinOrigin } from '../app/pin-return'
import { run as send } from '../lib/api'
import { kilo, span } from '../lib/cards'
import { routeOf, splitHash } from '../lib/hash'
import { agentName, roleName } from '../lib/names'
import { goHash, href, useShortWindow } from '../lib/route'
import { usePersistent } from '../lib/store'
import { ToneText } from '../rows/parts'
import { HERO_FOLD } from '../scene/hero'
import { armedTone, Cmd, useArm } from '../ui/cmd'
import { CopyText } from '../ui/copy-text'
import { stepFile } from '../ui/desk-keys'
import { Age, Dot } from '../ui/marks'
import { goBack } from '../ui/page-head'

import type { StepHead } from '../api/tracker'
import type { Tone } from '../lib/types'
import type { ColumnKey, ColumnRow } from '../ui/columns'
import type { DeskAct } from '../ui/desk'

export const HOME = { label: 'home', href: href('patrol') }

export const RowLine = ({ title, count, mark }: { title: string; count?: number; mark?: ReactNode }) => (
  <span className="flex h-7 items-center gap-2 px-3">
    <span className="min-w-0 flex-1 truncate">{title}</span>
    <span className="flex-none text-12 text-mute tabular-nums">{count || undefined}</span>
    <span className="flex w-4 flex-none justify-center text-faint">{mark}</span>
  </span>
)

export const Group = ({ title, count, line }: { title: string; count?: number; line?: boolean }) => (
  <h3 className={clsx('px-3 pt-2 pb-1 text-label tracking-wide text-mute uppercase', line && 'border-t border-line')}>
    {title}
    {count !== undefined && ' ' + count}
  </h3>
)

type FindProps = { q: string; setQ: (q: string) => void; label: string; placeholder: string }

// The search of a list column, which `/` focuses.
export const FindField = ({ q, setQ, label, placeholder }: FindProps) => (
  <div data-find className="flex items-center gap-2 px-3 py-1.5">
    <Search className="size-3.5 text-faint" />
    <input
      value={q}
      onChange={e => setQ(e.target.value)}
      aria-label={label}
      placeholder={placeholder}
      className="h-7 min-w-0 flex-1 bg-transparent text-12h outline-none"
    />
  </div>
)

type TitleProps = {
  children: ReactNode
  meta?: ReactNode
  slot?: (el: HTMLElement | null) => void
  // For a head that pads itself.
  bare?: boolean
  // The name truncates and the meta stays whole.
  cut?: boolean
}

export const Title = ({ children, meta, slot, bare, cut }: TitleProps) => (
  <div className={clsx('flex min-w-0 items-center gap-2', !bare && 'px-3 py-2')}>
    <h2
      title={cut && typeof children === 'string' ? children : undefined}
      className={clsx('text-prose font-medium', cut ? 'min-w-0 truncate' : 'flex-none')}
    >
      {children}
    </h2>
    <span className={clsx('text-mute', cut ? 'flex-none text-12' : 'min-w-0 truncate')}>{meta}</span>
    {slot && <span ref={slot} className="ml-auto flex flex-none items-center gap-2" />}
  </div>
)

type FailedProps = { children: string; reload: () => void; reading?: boolean; flush?: boolean }

export const Failed = ({ children, reload, reading, flush }: FailedProps) => (
  <p role={reading ? undefined : 'alert'} className={clsx('flex items-center gap-2 py-2 text-12h', !flush && 'px-3')}>
    <span className="grid min-w-0 items-center">
      <span className={clsx('col-start-1 row-start-1 min-w-0 break-words text-fail', reading && 'invisible')}>
        {children}
      </span>
      {reading && (
        <span role="status" className="col-start-1 row-start-1 text-mute">
          Reading…
        </span>
      )}
    </span>
    <Cmd cmd="" label="Retry" onPress={reload} busy={reading} className="flex-none" local />
  </p>
)

type LineProps = { title: string; tone?: Tone; mute?: string; cap?: ReactNode; end?: ReactNode }

export const Line = ({ title, tone, mute, cap, end }: LineProps) => (
  <span className="flex h-7 items-center gap-2 px-3">
    {tone && <Dot tone={tone} />}
    <span className="min-w-0 flex-1 truncate">
      {title}
      {mute && <span className="text-mute"> {mute}</span>}
      {cap && <span className="ml-1.5">{cap}</span>}
    </span>
    <span className="flex-none text-12 text-mute tabular-nums">{end}</span>
    <span className="flex w-4 flex-none justify-center text-faint">
      <ChevronRight className="size-3.5" />
    </span>
  </span>
)

// The action a your-move block asks for: one that leaves patrol or takes a second press, else its first button.
export const mainOf = (id: string) => [
  `#${id} :is([data-main-act], [data-outward])`,
  `#${id} button[data-page-act]:not(.t-fail)`,
  `#${id} button:not(.t-fail)`,
]

export const dotted = (words: (string | false | undefined)[]) => words.filter(Boolean).join(' · ')

const FAILED = new Set(['failed', 'blocked', 'lost'])

function runTone(s: StepHead): Tone {
  if (!s.ended) return 'work'
  if (FAILED.has(s.result ?? '')) return 'fail'
  if (s.result === 'question') return 'you'
  return s.result === 'stopped' ? 'idle' : 'done'
}

const minutesOf = (runs: StepHead[]) => {
  const all = runs.reduce((sum, s) => sum + (s.minutes ?? 0), 0)
  return all > 0 ? span(all * 60) : ''
}

export const turnOf = (s: StepHead) => [s.attempt > 1 && `attempt ${s.attempt}`, s.round > 1 && `round ${s.round}`]

export const runs = (n: number) => `${n} ${n === 1 ? 'run' : 'runs'}`

// The runs of each step in the order the steps first ran, a step's oldest run first.
export function stepsOf(trail?: StepHead[]): Map<string, StepHead[]> {
  const steps = new Map<string, StepHead[]>()
  for (const s of trail ?? []) steps.set(s.step, [...(steps.get(s.step) ?? []), s])
  return steps
}

export const stepKey = (name: string) => 'step:' + name
export const runKey = (id: number | string) => 'run:' + id

// The row of a step with its runs; `asks` marks the step whose question is open.
export function stepRow(name: string, all: StepHead[], to: string, asks: boolean): ColumnRow {
  const last = all[all.length - 1]
  return {
    key: stepKey(name),
    title: name,
    href: to,
    line: (
      <Line
        title={name}
        tone={asks ? 'you' : runTone(last)}
        end={asks ? <ToneText tone="you">asks you</ToneText> : dotted([runs(all.length), minutesOf(all)])}
      />
    ),
  }
}

export const runName = (all: StepHead[], s: StepHead) => `run ${all.indexOf(s) + 1}`

// The runs of one step, the newest first.
export const runRows = (all: StepHead[], hrefOf: (id: string) => string): ColumnRow[] =>
  all.toReversed().map((s, n) => ({
    key: runKey(s.id),
    title: runName(all, s),
    href: hrefOf(String(s.id)),
    head: n === 0 && <Group title="Runs" />,
    line: (
      <Line
        title={runName(all, s)}
        tone={runTone(s)}
        mute={dotted([...turnOf(s), s.ended ? s.result : 'running', agentName(s.role), s.model])}
        end={
          <>
            <Age epoch={s.ended || s.started} />
            {!!s.minutes && ` · ${minutesOf([s])}`}
          </>
        }
      />
    ),
  }))

// Who ran the step, on what, how it ended and what it took.
export function runMeta(s: StepHead): string {
  const agent = agentName(s.role)
  return dotted([
    roleName(s.role),
    agent !== roleName(s.role) && agent,
    s.model,
    s.ended ? s.result : 'running',
    minutesOf([s]),
    !!s.tokens && `${kilo(s.tokens)} tokens`,
  ])
}

export const noReport = (s: StepHead) => (s.ended ? 'It left no report.' : 'The report comes once it ends.')

export const RunSession = ({ session }: { session?: string }) =>
  session && (
    <div className="flex min-w-0 items-center gap-2 px-3 pb-3 text-12 text-mute">
      <span className="min-w-0 truncate">session {session}</span>
      <CopyText text={session} />
    </div>
  )

export const Loading = ({ label }: { label: string }) => (
  <div className="px-3 py-2.5">
    <div className="shimmer h-4 w-2/3 rounded" role="status" aria-label={label} />
  </div>
)

// Gives the keys back to the column that has them once a closed field left the focus nowhere.
export const focusColumn = () =>
  requestAnimationFrame(() => {
    if (document.activeElement !== document.body) return
    const to = document.querySelector<HTMLElement>('[data-desk-detail]:has([data-on]), [data-column-row][aria-current]')
    to?.focus({ preventScroll: true })
  })

type Halt = { label: string; cmd?: string; confirm?: string; run: () => void }

// The first enabled of `acts` that `halts` name by command or label, as on the desk.
export function haltOf(acts: DeskAct[], halts: string[]): Halt | undefined {
  const on = acts.filter(a => !a.disabled)
  const a = halts.map(id => on.find(x => x.cmd === id || x.label === id)).find(Boolean)
  if (!a) return undefined
  const run = () => {
    if (a.onSelect) a.onSelect()
    else if (a.cmd) void send(a.cmd, a.args)
  }
  return { label: a.label, cmd: a.cmd, confirm: a.confirm ?? a.label + '?', run }
}

// `x`: what stops the item `of`, on the second press; without a `halt` or with `off`, the reason it is held, nothing runs.
export function useStopKey(of: number | string | undefined, halt?: Halt, off?: string): ColumnKey {
  const { armed, arm, disarm } = useArm()
  const [on, setOn] = useState('')
  const what = `${of}:${halt?.label}`
  const waits = armed && !off && !!halt && on === what
  return {
    letter: 'x',
    label: 'stop',
    wait: waits ? { confirm: halt.confirm ?? 'Stop?', drop: disarm } : undefined,
    run: () => {
      if (of === undefined || !halt) return 'Nothing to stop'
      if (off) return off
      if (!waits) {
        // A page's own halt names no command: it stops the run.
        if (pickStop(halt.cmd ?? 'item-stop')) return
        setOn(what)
        return arm()
      }
      disarm()
      halt.run()
    },
  }
}

const step = (d: 1 | -1) => () => {
  const pane = document.querySelector<HTMLElement>('[data-desk-detail]')
  if (!pane || !stepFile(pane, d)) edge(document.activeElement)
}

export const FILE_KEYS: ColumnKey[] = [
  { letter: ',', cap: ', .', label: 'file', hint: true, run: step(-1) },
  { letter: '.', label: 'next file', run: step(1) },
]

export const HELD_ROW = '[data-column] [data-act-row]'

// Presses the drawn button of `letter`, arming one that asks for a second press; answers why it cannot, or what that
// press confirms.
export function pressCap(letter: string, act: DeskAct, column: string, idle?: string) {
  // The focused row's button, else the first drawn; with `idle` a focused row lacking it answers that instead.
  const press = `[data-press="${letter}"] button`
  const held = document.activeElement?.closest(HELD_ROW)
  const own = held?.querySelector<HTMLElement>(press)
  if (idle && held && !own) return idle
  const button = own ?? document.querySelector<HTMLElement>(`[data-column] ${press}`)
  if (!button) return `${act.label} from the ${column} column`
  if (button.getAttribute('aria-disabled')) return whyOff(button)
  const asks = act.confirm && button.dataset.armed === undefined
  const what = (idle && button.title) || act.confirm
  button.click()
  return asks ? { text: `${what}: ${letter} again`, tone: armedTone(act.tone, act.safe) } : undefined
}

// Esc to a column whose address is the previous history entry goes back to that entry, unless its anchor opens another.
export function goColumn(next: string, back?: boolean) {
  const same = (hash: string) => !splitHash(hash)[1] && routeOf(hash).join('/') === routeOf(next).join('/')
  if (back && goBack(same)) return
  carryPinOrigin(next, () => goHash(next))
}

const searchBox = () => document.querySelector<HTMLInputElement>('[data-desk] [data-find] input')

// Goes from the opened row `id` back to the search of the list at `list`.
export function useSearchBack(list: string, id?: string) {
  const searching = useRef(false)
  const landed = useEffectEvent(() => {
    if (searching.current && !id) {
      searchBox()?.focus()
      searchBox()?.select()
    }
    searching.current = false
  })
  useEffect(() => landed(), [id])
  return () => {
    searching.current = true
    goColumn(list, true)
  }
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
