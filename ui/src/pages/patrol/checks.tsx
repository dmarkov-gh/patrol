import clsx from 'clsx'
import { ChevronDown, Play } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { span } from '../../lib/cards'
import { Cmd } from '../../ui/cmd'
import { Dot, RowAge } from '../../ui/marks'
import { Meta, ToneText } from '../../rows/parts'
import { CheckRuns } from './check-runs'
import { PatrolRow, Reason } from './row'

import type { CheckRow, CheckRunPage, FeatureRow } from '../../api/web'
import type { Board, Tone } from '../../lib/types'

const TONE: Record<string, Tone> = { up: 'done', down: 'fail' }

const stateWord = (c: CheckRow) => (c.resting ? 'resting' : c.state)

const stateAge = (c: CheckRow) => (c.resting ? c.resting : c.since)

export const checkTone = (c: CheckRow): Tone => (c.resting ? 'idle' : (TONE[c.state] ?? 'idle'))

// A resting check is no failure: it is counted apart from the checks that run.
export function checkCount(checks: CheckRow[]) {
  const running = checks.filter(c => !c.resting)
  const n = (state: string) => running.filter(c => c.state === state).length
  const resting = checks.length - running.length
  const bad = [n('down') && n('down') + ' down', n('unknown') && n('unknown') + ' unknown'].filter(Boolean)
  const up = !bad.length && running.length > 0 && running.length + ' up'
  return [...bad, up, resting && resting + ' resting'].filter(Boolean).join(' · ')
}

// A feature is ready, asleep (its power stopped it on purpose), held (live, not ready: it finishes what it holds) or not live (its jobs stop too).
function featureKind(f: FeatureRow) {
  if (f.off_by) return f.new ? 'new' : 'off'
  if (f.asleep) return 'asleep'
  if (f.ready) return 'ready'
  return f.live ? 'held' : 'down'
}

const FEATURE: Record<ReturnType<typeof featureKind>, { word: string; tone: Tone; does: string }> = {
  ready: { word: 'live', tone: 'done', does: '' },
  off: { word: 'turned off', tone: 'idle', does: 'takes nothing new · its jobs stop · you turned it off' },
  new: { word: 'new', tone: 'idle', does: 'takes nothing new · its jobs stop · waits to be turned on' },
  asleep: { word: 'asleep', tone: 'idle', does: 'takes nothing new · wakes on need' },
  held: { word: 'not ready', tone: 'idle', does: 'takes nothing new · finishes what it holds' },
  down: { word: 'not live', tone: 'fail', does: 'takes nothing new · its jobs stop' },
}

const UNLOCKED: Record<string, string> = { locked: 'locked', lid: 'lid closed', console: 'not on console' }

// The word of a feature that is not live: a down `os` is named by its `unlocked` check's output.
export function downWord(f: FeatureRow, checks: CheckRow[]) {
  const c = f.name === 'os' && f.holder === 'unlocked' ? checks.find(k => k.name === f.holder) : undefined
  return (c?.state === 'down' && UNLOCKED[c.output ?? '']) || FEATURE.down.word
}

export const featureWord = (f: FeatureRow, checks: CheckRow[]) => {
  const kind = featureKind(f)
  return kind === 'down' ? downWord(f, checks) : FEATURE[kind].word
}

export const featureTone = (f: FeatureRow): Tone => FEATURE[featureKind(f)].tone

// The feature's state word, role and how long it is in the state.
export const featureMeta = (f: FeatureRow, b: Board): ReactNode[] => [
  <ToneText key="w" tone={f.ready ? undefined : featureTone(f)}>
    {featureWord(f, b.checks ?? [])}
  </ToneText>,
  f.role ? f.role + ' · ' + f.name : null,
  f.since ? <RowAge key="a" ts={f.since} /> : null,
]

export const featureDoes = (f: FeatureRow) => FEATURE[featureKind(f)].does

// The check holding a feature back, with its state: "work-net down".
export function holderOf(f: FeatureRow, checks: CheckRow[]) {
  if (f.off_by && f.new) return f.off_by === f.name ? 'waits to be turned on' : f.off_by + ' is new'
  if (f.off_by) return f.off_by === f.name ? 'by you' : 'you turned off ' + f.off_by
  const c = checks.find(k => k.name === f.holder)
  if (!f.holder) return ''
  return c ? f.holder + ' ' + c.state : f.holder
}

// The last attempt's age: `tried now`, `tried 5m`.
const Tried = ({ at }: { at: number }) => (
  <span>
    tried <RowAge ts={at} className="text-time text-faint" />
  </span>
)

// A check's line: its period, last attempt, output and features, Run now labelled for a check patrol runs; `iconRun` is a
// feature page's, Run now as an icon alone. The chevron opens its History; `load` and `defaultOpen` serve the kit and tests.
export function CheckLine({
  c,
  iconRun = false,
  defaultOpen = false,
  load,
}: {
  c: CheckRow
  iconRun?: boolean
  defaultOpen?: boolean
  load?: (before: number, signal?: AbortSignal) => Promise<CheckRunPage>
}) {
  const [open, setOpen] = useState(defaultOpen)
  const down = c.state === 'down'
  const features = c.features ?? []
  const when = [!!c.every && 'every ' + span(c.every), !!c.at && <Tried key="tried" at={c.at} />]
  return (
    <PatrolRow
      lead={<Dot tone={checkTone(c)} />}
      title={c.name}
      right={
        <>
          <span className="text-meta text-mute tabular-nums">
            <ToneText tone={c.state === 'up' && !c.resting ? undefined : checkTone(c)}>{stateWord(c)}</ToneText>
            {stateAge(c) ? ' · ' : ''}
            <RowAge ts={stateAge(c)} className="text-time text-faint" />
          </span>
          {c.every ? (
            <Cmd
              cmd="check-run"
              args={{ name: c.name }}
              track={false}
              {...(iconRun
                ? { icon: <Play className="size-3.5" />, title: 'Run now' }
                : { label: 'Run now', title: 'Run ' + c.name + ' now' })}
            />
          ) : null}
          <button
            type="button"
            aria-expanded={open}
            title="History"
            aria-label={'History of ' + c.name}
            onClick={() => setOpen(!open)}
            className="relative cursor-pointer rounded p-0.5 text-mute hover:text-fg"
          >
            <ChevronDown className={clsx('size-3.5 transition-transform', open && 'rotate-180')} />
          </button>
        </>
      }
      below={
        open && (
          <div className="w-full">
            <CheckRuns check={c.name} load={load} />
          </div>
        )
      }
    >
      <Meta
        items={[
          <span key="what" className="font-mono">
            {c.target || c.type}
          </span>,
          ...(iconRun ? [] : when),
          !iconRun && features.length > 0 && 'needed by ' + features.join(', '),
          !iconRun && !features.length && (
            <ToneText key="free" tone="claude">
              no feature needs it
            </ToneText>
          ),
        ]}
      />
      {iconRun && <Meta items={when} />}
      {c.output &&
        !c.resting &&
        (down ? (
          <Reason>{c.output}</Reason>
        ) : (
          <div className="text-meta leading-snug break-words text-mute">{c.output}</div>
        ))}
    </PatrolRow>
  )
}
