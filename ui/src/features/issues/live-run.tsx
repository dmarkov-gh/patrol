import clsx from 'clsx'
import { useCallback } from 'react'

import {
  Age,
  callOrder,
  callTitle,
  closed,
  Critter,
  doersOf,
  getCalls,
  headBtn,
  href,
  roleInfo,
  sessionCritter,
  ShowMore,
  stepOf,
  usePanel,
  useLoadedBoard,
  useTick,
  useWindow,
} from '../../sdk'

import type { Board, CallPage, CallRow, IssueRow, ReadWindow, SessionRow, StepHead } from '../../sdk'

const POLL_MS = 3000
const SHORT = 5

export const openStep = (i: IssueRow) => i.flow?.trail?.findLast(x => !x.ended)

// The step at work on the issue and the session running it.
export function liveRunOf(b: Board, i: IssueRow): { step: StepHead; session: string } | undefined {
  const step = openStep(i)
  const s = doersOf(b, i.id)[0]
  return !closed(i) && step && s ? { step, session: s.name } : undefined
}

type Size = { long?: boolean; short?: boolean }

// The issue's step at work: how long it runs and the session's calls, newest first; `long` is the run's own list,
// `short` the 2 newest.
export function LiveRun({ i, long, short }: { i: IssueRow } & Size) {
  const b = useLoadedBoard()
  const run = liveRunOf(b, i)
  const s = doersOf(b, i.id)[0]
  return run && <Live key={run.session + run.step.id} issue={i.id} step={run.step} s={s} long={long} short={short} />
}

function Live({ issue, step, s, long, short }: { issue: number; step: StepHead; s: SessionRow } & Size) {
  const panel = usePanel()
  const query = String(new URLSearchParams({ session: s.name, from: String(step.started) }))
  const read = useCallback<ReadWindow<CallRow, CallPage>>((before, signal) => getCalls(query, before, signal), [query])
  const win = useWindow<CallRow, CallPage>({ scope: query, stamp: useTick(POLL_MS), read, order: callOrder })
  const bare = !!win.first?.bare
  const rows = long ? win.entries : win.entries.slice(0, short ? 2 : SHORT)
  const role = stepOf(s)?.role ?? ''
  const { kind, name } = sessionCritter(s)
  // A running groom has no banter row to link in Lookout.
  const link = !long && !(panel && step.step === 'groom')
  const to = panel
    ? href('issues', 'issue', String(issue)) + '#step-' + step.id
    : href('issues', 'issue', String(issue), 'now', 'run', String(step.id))
  return (
    <div data-live-run className="flex min-w-0 flex-col gap-1.5">
      {!long && (
        <div className="flex min-w-0 items-center gap-2 text-12h">
          {!panel && <Critter kind={kind} name={name} mood={s.busy ? 'busy' : 'idle'} size={24} />}
          <span className="flex-none font-medium">{roleInfo(role)?.label || role}</span>
          <span className="min-w-0 truncate text-mute">
            {step.step}
            {step.round > 1 && ` · round ${step.round}`}
            {' · '}
            <Age epoch={step.started} />
          </span>
          {link && (
            <a
              href={to}
              data-desk-into
              className={clsx(
                headBtn,
                'ml-auto flex-none border-line hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent phone:min-h-[44px]',
              )}
            >
              Open run
            </a>
          )}
        </div>
      )}
      {win.err && <p className="text-12h break-words text-fail">Calls did not load: {win.err}</p>}
      {/* A box of one height, where rows do not wrap: a new call moves nothing below it. */}
      <div
        className={clsx(
          'min-w-0 border-t border-line',
          !long && 'overflow-hidden phone:h-auto',
          !long && (short ? 'h-16 phone:min-h-16' : 'h-40 phone:min-h-40'),
        )}
      >
        {win.ready && !rows.length && !win.err && (
          <p className="py-1.5 text-12h text-mute">Step started, no action yet</p>
        )}
        <ul className="min-w-0">
          {rows.map((c, n) => (
            <Call key={c.id} c={c} bare={bare} now={n === 0} />
          ))}
        </ul>
      </div>
      {long && <ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} flush />}
    </div>
  )
}

function Call({ c, bare, now }: { c: CallRow; bare: boolean; now: boolean }) {
  const title = callTitle(c, bare)
  return (
    <li className="flex min-h-8 min-w-0 items-center gap-2 border-b border-line py-1 text-12 motion-safe:animate-[enter_.18s_ease-out]">
      <span aria-hidden className={clsx('size-1.5 flex-none rounded-full', now && 'bg-accent')} />
      <span
        title={title}
        aria-current={now || undefined}
        className={clsx('min-w-0 flex-1 truncate font-mono', now ? 'font-semibold' : 'text-mute')}
      >
        {title}
      </span>
      {(c.status === 'failed' || c.status === 'denied') && <span className="tone t-fail flex-none">{c.status}</span>}
      <Age epoch={c.at} className="flex-none text-time text-faint" />
    </li>
  )
}
