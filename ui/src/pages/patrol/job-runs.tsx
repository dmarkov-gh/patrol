import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { getJobRuns } from '../../lib/api'
import { errorText } from '../../lib/error'
import { ToneText } from '../../rows/parts'
import { Age } from '../../ui/marks'
import { RecordLink, recordHref } from '../../ui/record-link'
import { RecordPeek } from '../../ui/record-links'
import { JOB_TONE, jobState } from '../areas/areas'

import type { Page, Run } from '../../api/jobrun'

const tookOf = (r: Run) => {
  const s = Math.max(0, r.ended - r.started)
  if (s < 60) return s + 's'
  if (s < 3600) return Math.floor(s / 60) + 'm ' + (s % 60) + 's'
  return Math.floor(s / 3600) + 'h ' + Math.floor((s % 3600) / 60) + 'm'
}

const FOLD = 'inline-flex cursor-pointer list-none items-center gap-1 text-[11.5px] text-mute select-none hover:text-fg'

function RunRow({ r }: { r: Run }) {
  const state = jobState(r)
  return (
    <li className="min-w-0 border-t border-line py-1 first:border-t-0">
      <div className="flex min-w-0 items-center gap-2 text-[12px]">
        <ToneText tone={JOB_TONE[state]}>{state}</ToneText>
        {(state === 'failed' || state === 'finding') && <span className="text-mute">exit {r.exit}</span>}
        {r.ended > 0 && <span className="text-mute tabular-nums">{tookOf(r)}</span>}
        <Age epoch={r.started} className="text-[11px] text-faint" />
        {state === 'ok' && r.output && <span className="min-w-0 truncate text-mute">{r.output}</span>}
        <span className="ml-auto flex flex-none items-center gap-2">
          {!!r.area_run && <RecordLink kind="run" id={r.area_run} href={recordHref('area_run', r.area_run)} bare />}
          <RecordLink
            kind="job_run"
            id={r.id}
            href={recordHref('job_run', r.id)}
            bare
            card={<RecordPeek table="job_run" id={String(r.id)} />}
          />
        </span>
      </div>
    </li>
  )
}

// A job's finished runs, newest first, read when the fold first opens; `Show more N` reads the rest, 20 at a time.
export function JobRuns({
  job,
  load,
  defaultOpen = false,
}: {
  job: string
  load?: (before: number, signal?: AbortSignal) => Promise<Page>
  defaultOpen?: boolean
}): ReactNode {
  const [open, setOpen] = useState(defaultOpen)
  const [page, setPage] = useState<Page>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const read = (before: number) => (load ? load(before) : getJobRuns(job, before))
  useEffect(() => {
    if (!open || page) return
    const ac = new AbortController()
    const first = load ? load(0, ac.signal) : getJobRuns(job, 0, ac.signal)
    first.then(setPage, (e: unknown) => {
      if (!ac.signal.aborted) setErr(errorText(e))
    })
    return () => ac.abort()
  }, [open, page, job, load])
  const runs = page?.runs ?? []
  const hidden = (page?.total ?? 0) - runs.length
  const more = () => {
    setBusy(true)
    setErr('')
    read(runs[runs.length - 1]?.id ?? 0).then(
      next => {
        setPage({ runs: [...runs, ...next.runs], total: next.runs.length ? next.total : runs.length })
        setBusy(false)
      },
      (e: unknown) => {
        setErr(errorText(e))
        setBusy(false)
      },
    )
  }
  return (
    <div className="mt-1 min-w-0">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className={FOLD}>
        <ChevronRight className={clsx('size-3 transition-transform', open && 'rotate-90')} />
        History
      </button>
      {open && (
        <div className="mt-1 pl-4">
          {err && <div className="text-[12px] text-fail">{err}</div>}
          {page && !runs.length && <div className="text-[12px] text-mute">no runs yet</div>}
          {runs.length > 0 && (
            <ul className="flex flex-col">
              {runs.map(r => (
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
      )}
    </div>
  )
}
