import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'

import { Age, Dot, href, ShowMore, useFold, usePanel, useShown } from '../../sdk'

import type { TaskQueueRow } from '../../sdk'

const link = 'font-mono text-accent'

function Key({ r }: { r: TaskQueueRow }) {
  if (r.card)
    return (
      <a href={href('task', r.key)} className={link}>
        {r.key}
      </a>
    )
  return r.url ? (
    <a href={r.url} target="_blank" rel="noopener noreferrer" className={link}>
      {r.key} ↗
    </a>
  ) : (
    <span className="font-mono">{r.key}</span>
  )
}

const epicTitle = (e: NonNullable<TaskQueueRow['in_epic']>) => (e.title ? `${e.key} ${e.title}` : e.key)

function EpicKey({ e }: { e: NonNullable<TaskQueueRow['in_epic']> }) {
  const title = epicTitle(e)
  if (e.led)
    return (
      <a href={href('task', e.key)} className={link} title={title}>
        {e.key}
      </a>
    )
  return e.url ? (
    <a href={e.url} target="_blank" rel="noopener noreferrer" className={link} title={title}>
      {e.key} ↗
    </a>
  ) : (
    <span className="font-mono">{e.key}</span>
  )
}

const EpicRef = ({ e }: { e: NonNullable<TaskQueueRow['in_epic']> }) => (
  <>
    in <EpicKey e={e} />
  </>
)

const UpdatedAge = ({ epoch }: { epoch: number }) => (
  <>
    upd <Age epoch={epoch} />
  </>
)

// A queued task: the title on one line, then one line of priority, key, status, epic, age by created and last update.
function QueueLine({ r }: { r: TaskQueueRow }) {
  const panel = usePanel()
  // Status and epic shrink with an ellipsis; priority, key and the ages stay whole.
  const meta: { node: ReactNode; shrink?: boolean; title?: string }[] = [
    { node: r.priority || 'No priority' },
    { node: <Key r={r} /> },
    { node: r.status, shrink: true, title: r.status },
  ]
  if (r.in_epic) meta.push({ node: <EpicRef e={r.in_epic} />, shrink: true, title: epicTitle(r.in_epic) })
  if (r.created) meta.push({ node: <Age epoch={r.created} /> })
  if (r.updated) meta.push({ node: <UpdatedAge epoch={r.updated} /> })
  return (
    <li
      className={clsx(
        'flex min-w-0 items-start gap-2 border-t border-line py-1.5 first:border-t-0',
        panel ? 'px-3' : 'px-4',
      )}
    >
      <span className="mt-1.5 flex size-3 flex-none items-center justify-center">
        <Dot tone="idle" title={r.priority || 'No priority'} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="truncate text-[13px] font-medium" title={r.summary}>
          {r.summary}
        </div>
        <div className="flex min-w-0 items-baseline gap-x-1.5 overflow-hidden text-[11.5px] whitespace-nowrap text-mute">
          {meta.map((x, n) => (
            <span key={n} title={x.title} className={clsx(x.shrink ? 'min-w-0 truncate' : 'flex-none')}>
              {n > 0 && '· '}
              {x.node}
            </span>
          ))}
        </div>
      </div>
    </li>
  )
}

// The open tasks of the user's cache, folded to one line with their count; highest priority first, then the older.
export function Queue({ rows }: { rows: TaskQueueRow[] }) {
  const [open, setOpen] = useFold('tasks-queue-open', false)
  const panel = usePanel()
  const { shown, hidden, more } = useShown(rows)
  if (!rows.length) return null
  return (
    <div id="tasks-queue" className="border-b border-line last:border-b-0">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={clsx(
          'flex h-9 w-full cursor-pointer items-center gap-2 text-left text-[11px] font-semibold tracking-wide text-mute uppercase hover:bg-hover/60',
          panel ? 'px-3' : 'px-4',
        )}
      >
        <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
        Queue
        <span className="text-[12px] font-normal tracking-normal text-faint normal-case tabular-nums">
          {rows.length}
        </span>
      </button>
      {open && (
        <ul className="border-t border-line">
          {shown.map(r => (
            <QueueLine key={r.key} r={r} />
          ))}
          {hidden > 0 && (
            <li className="border-t border-line">
              <ShowMore hidden={hidden} onShow={more} />
            </li>
          )}
        </ul>
      )}
    </div>
  )
}
