import clsx from 'clsx'
import { useEffect, useState, type ReactNode } from 'react'

import { getCheckRuns } from '../../lib/api'
import { errorText } from '../../lib/error'
import { ToneText } from '../../rows/parts'
import { Age, Dot } from '../../ui/marks'

import type { CheckRun, CheckRunPage } from '../../api/web'
import type { Tone } from '../../lib/types'

const TONE: Record<string, Tone> = { up: 'done', down: 'fail' }

// FIRST is the attempts shown at first; Show more shows the loaded rest, up to STEP, else reads the next page.
const FIRST = 10
const STEP = 20

// A state change gets a dot and its word in the state's tone; a plain attempt is muted.
function RunRow({ r }: { r: CheckRun }) {
  const tone = TONE[r.state] ?? 'idle'
  return (
    <li className="grid min-w-0 grid-cols-[2.5rem_0.75rem_3rem_1fr] items-baseline gap-x-2 py-0.5 text-[12px]">
      <Age epoch={r.at} className="text-[11px] text-faint tabular-nums" />
      <span className="flex justify-center text-faint">
        {r.changed ? <Dot tone={tone} title="state changed" /> : '·'}
      </span>
      {r.changed ? (
        <span className="font-semibold">
          <ToneText tone={tone}>{r.state}</ToneText>
        </span>
      ) : (
        <span className="text-mute">{r.state}</span>
      )}
      <span className={clsx('min-w-0 break-words', r.changed ? 'text-fg' : 'text-mute')}>{r.output}</span>
    </li>
  )
}

// A check's attempts, newest first, read when it mounts; `Show more N` shows the rest.
export function CheckRuns({
  check,
  load,
}: {
  check: string
  load?: (before: number, signal?: AbortSignal) => Promise<CheckRunPage>
}): ReactNode {
  const [page, setPage] = useState<CheckRunPage>()
  const [shown, setShown] = useState(FIRST)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => {
    const ac = new AbortController()
    const first = load ? load(0, ac.signal) : getCheckRuns(check, 0, ac.signal)
    first.then(setPage, (e: unknown) => {
      if (!ac.signal.aborted) setErr(errorText(e))
    })
    return () => ac.abort()
  }, [check, load])
  const runs = page?.runs ?? []
  const visible = runs.slice(0, shown)
  const hidden = (page?.total ?? 0) - visible.length
  const more = () => {
    if (runs.length > shown) {
      setShown(Math.min(runs.length, shown + STEP))
      return
    }
    const next = shown + STEP
    setBusy(true)
    setErr('')
    const before = runs[runs.length - 1]?.id ?? 0
    ;(load ? load(before) : getCheckRuns(check, before)).then(
      got => {
        setPage({ runs: [...runs, ...got.runs], total: got.runs.length ? got.total : runs.length })
        setShown(next)
        setBusy(false)
      },
      (e: unknown) => {
        setErr(errorText(e))
        setBusy(false)
      },
    )
  }
  return (
    <div className="mt-1 min-w-0 border-t border-line pt-1.5">
      <div className="text-[11px] font-medium tracking-wide text-mute uppercase">History</div>
      {err && <div className="text-[12px] text-fail">{err}</div>}
      {page && !runs.length && <div className="text-[12px] text-mute">no attempts yet</div>}
      {visible.length > 0 && (
        <ul className="mt-1 flex flex-col">
          {visible.map(r => (
            <RunRow key={r.id} r={r} />
          ))}
        </ul>
      )}
      {hidden > 0 && (
        <button
          type="button"
          disabled={busy}
          onClick={more}
          className="mt-1 cursor-pointer text-[12px] text-mute hover:text-fg disabled:cursor-default disabled:opacity-60"
        >
          Show more {hidden}
        </button>
      )}
    </div>
  )
}
