import clsx from 'clsx'
import { Ban, ChevronRight, Play, Stamp, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { ActLine, Cmd, Dot, href, Meta, ShowMore, ToneText, useAvailable, useFold, usePanel, useShown } from '../../sdk'

import type { OpenEpic, TaskRow, Tone } from '../../sdk'

export type EpicChildRow = NonNullable<TaskRow['epic']>['children'][number]

// A led epic waits on the user's Release once patrol offers it.
const releasable = (t: TaskRow) => !!t.can.release

// Every child is done, yet something holds the release.
const held = (t: TaskRow) => !!t.hold?.length && !!t.epic?.total && t.epic.done === t.epic.total

// The epic's state word: release, a line that waits on the user, release held, else its line while it is not idle.
export function epicState(t: TaskRow): { text: string; tone: Tone; title?: string } | undefined {
  if (releasable(t)) return { text: 'release', tone: 'you' }
  if (held(t) && t.tone !== 'you') return { text: 'release held', tone: 'idle', title: t.hold?.join('\n') }
  if (t.tone !== 'idle') return { text: t.line, tone: t.tone }
  return undefined
}

export function rank(t: TaskRow) {
  if (releasable(t)) return 0
  return t.tone === 'you' ? 1 : 2
}

function Progress({ done, total }: { done: number; total: number }) {
  const pct = total ? Math.round((done / total) * 100) : 0
  return (
    <span className="flex flex-none items-center gap-2" title={`${done} of ${total} tasks done`}>
      <span className="h-1 w-10 overflow-hidden rounded-full bg-line" aria-hidden>
        <span className="block h-full rounded-full bg-done" style={{ width: pct + '%' }} />
      </span>
      <span className="text-12 text-mute tabular-nums">
        {done}/{total}
      </span>
    </span>
  )
}

// A child opens its task page when it has a card, else its Jira issue.
const childLink = (c: EpicChildRow) => (c.card ? href('task', c.key) : c.url)

function Assignee({ c }: { c: EpicChildRow }) {
  if (!c.assignee)
    return <span className="rounded border border-dashed border-line px-1 text-meta text-mute">nobody</span>
  return <span className="text-meta text-fg">{c.mine ? 'you' : c.assignee}</span>
}

function BlockerKey({ k, all }: { k: string; all: EpicChildRow[] }) {
  const c = all.find(x => x.key === k)
  const to = c && childLink(c)
  return to ? (
    <a href={to} className="font-mono text-accent">
      {k}
    </a>
  ) : (
    <span className="font-mono">{k}</span>
  )
}

function ChildKey({ c }: { c: EpicChildRow }) {
  const to = childLink(c)
  return to ? (
    <a data-list-row href={to} className="font-mono text-accent">
      {c.key}
      {!c.card && ' ↗'}
    </a>
  ) : (
    <span className="font-mono">{c.key}</span>
  )
}

function BlockedBy({ c, all }: { c: EpicChildRow; all: EpicChildRow[] }) {
  return (
    <span>
      blocked by{' '}
      {c.blocked_by.map((k, n) => (
        <span key={k}>
          {n > 0 && ', '}
          <BlockerKey k={k} all={all} />
        </span>
      ))}
    </span>
  )
}

// A child: two lines in the panel, one line of columns (key, summary, blockers, status, assignee) at wide.
function ChildLine({ c, all }: { c: EpicChildRow; all: EpicChildRow[] }) {
  const panel = usePanel()
  const blocked = c.blocked_by.length > 0
  const tone: Tone = c.working ? 'work' : 'idle'
  const mark = (
    <span className={clsx('flex size-3 flex-none items-center justify-center', panel && 'mt-1.5')}>
      {blocked ? <Ban className="size-3 text-faint" aria-label="blocked" /> : <Dot tone={tone} title={c.status} />}
    </span>
  )
  const summary = (
    <span className="min-w-0 flex-1 truncate text-title font-medium" title={c.summary}>
      {c.summary}
    </span>
  )
  const muted = (blocked || c.done) && 'text-mute'
  if (!panel)
    return (
      <li className={clsx('flex min-h-8 min-w-0 items-center gap-3 border-t border-line px-4 py-1', muted)}>
        {mark}
        <span className="w-24 flex-none text-12h">
          <ChildKey c={c} />
        </span>
        {summary}
        {blocked && (
          <span className="flex-none text-12 text-mute">
            <BlockedBy c={c} all={all} />
          </span>
        )}
        <span className="w-24 flex-none truncate text-12">
          <ToneText tone={tone}>{c.status}</ToneText>
        </span>
        <span className="flex w-20 flex-none justify-end">
          <Assignee c={c} />
        </span>
      </li>
    )
  return (
    <li className={clsx('flex min-w-0 items-start gap-2 border-t border-line px-3 py-1.5', muted)}>
      {mark}
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-baseline gap-2">
          {summary}
          <Assignee c={c} />
        </div>
        <Meta
          items={[
            <ToneText key="s" tone={tone}>
              {c.status}
            </ToneText>,
            <ChildKey key="k" c={c} />,
            blocked && <BlockedBy key="b" c={c} all={all} />,
          ]}
        />
      </div>
    </li>
  )
}

// An epic's tasks: the open ones, then Done folded under its count.
export function EpicTasks({ t }: { t: TaskRow }) {
  const [doneOpen, setDoneOpen] = useState(false)
  const children = t.epic?.children ?? []
  const left = children.filter(c => !c.done)
  const done = children.filter(c => c.done)
  const { shown, hidden, more } = useShown(left)
  return (
    <ul>
      {shown.map(c => (
        <ChildLine key={c.key} c={c} all={children} />
      ))}
      {hidden > 0 && (
        <li className="border-t border-line">
          <ShowMore hidden={hidden} onShow={more} />
        </li>
      )}
      {done.length > 0 && (
        <li className="border-t border-line">
          <button
            type="button"
            aria-expanded={doneOpen}
            onClick={() => setDoneOpen(!doneOpen)}
            className="flex w-full cursor-pointer items-center gap-1 px-3 py-1.5 text-left text-12 text-mute hover:text-fg"
          >
            <ChevronRight className={clsx('size-3.5 transition-transform', doneOpen && 'rotate-90')} />
            Done {done.length}
          </button>
          {doneOpen && (
            <ul>
              {done.map(c => (
                <ChildLine key={c.key} c={c} all={children} />
              ))}
            </ul>
          )}
        </li>
      )}
      {!children.length && <li className="border-t border-line px-3 py-1.5 text-12 text-faint">No task yet.</li>}
    </ul>
  )
}

export const EpicProgress = ({ t }: { t: TaskRow }) => <Progress done={t.epic?.done ?? 0} total={t.epic?.total ?? 0} />

function EpicLine({ t }: { t: TaskRow }) {
  const [open, setOpen] = useState(false)
  const panel = usePanel()
  // In the panel the buttons take their own line, where Release says what the state word would.
  const state = panel && releasable(t) ? undefined : epicState(t)
  const acts = (t.can.release || t.can.purge) && (
    <>
      {t.can.release && (
        <Cmd
          cmd="release"
          args={{ task: t.key }}
          icon={<Stamp className="size-3.5" />}
          label="Release"
          tone="done"
          confirm="Move to Released and purge?"
          title="Move to Released and purge"
        />
      )}
      {t.can.purge && (
        <Cmd
          cmd="purge"
          args={{ task: t.key }}
          icon={<Trash2 className="size-3.5" />}
          label="Purge"
          tone="fail"
          confirm="Purge everything of it?"
        />
      )}
    </>
  )
  return (
    <div className="border-t border-line first:border-t-0">
      <div className={clsx('flex min-h-9 min-w-0 items-center gap-2', panel ? 'px-3' : 'px-4')}>
        <button
          type="button"
          aria-expanded={open}
          aria-label={`${t.key}: its tasks`}
          title={open ? 'Fold its tasks' : 'Show its tasks'}
          onClick={() => setOpen(!open)}
          className="flex size-6 flex-none cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg"
        >
          <ChevronRight className={clsx('size-4 transition-transform', open && 'rotate-90')} />
        </button>
        <a href={href('task', t.key)} className="flex-none font-mono text-12h text-accent">
          {t.key}
        </a>
        <a data-list-row href={href('task', t.key)} className="min-w-0 flex-1 truncate text-body" title={t.summary}>
          {t.summary}
        </a>
        {!panel && acts}
        {state && (
          <span className="flex-none text-meta" title={state.title}>
            <ToneText tone={state.tone}>{state.text}</ToneText>
          </span>
        )}
        <EpicProgress t={t} />
      </div>
      <div className={panel ? 'pr-3 pl-11' : 'pr-4 pl-12'}>
        {panel && acts && <div className="flex flex-wrap items-center gap-2 pb-1.5">{acts}</div>}
        <ActLine act={t.act} />
      </div>
      {open && (
        <div className="ml-4 border-l border-line">
          <EpicTasks t={t} />
        </div>
      )}
    </div>
  )
}

export const TAKE_CONFIRM =
  'Starts a planner: it writes the epic card and reads its tasks. Tasks are created in Jira only after you approve the design.'

// An epic not taken: two lines in the panel, one line of columns at wide; armed, it says what the start does.
function OpenEpicLine({ e }: { e: OpenEpic }) {
  const panel = usePanel()
  const [armed, setArmed] = useState(false)
  const starts = useAvailable('tasks')
  const why = e.why ?? starts.reason
  const key = e.url ? (
    <a href={e.url} target="_blank" rel="noopener noreferrer" className="font-mono text-accent">
      {e.key} ↗
    </a>
  ) : (
    <span className="font-mono">{e.key}</span>
  )
  const take = (
    <Cmd
      cmd="start"
      args={{ task: e.key }}
      start="tasks"
      icon={<Play className="size-3.5" />}
      label="Take into work"
      tone="accent"
      outline
      inert={!e.can.start}
      title={why}
      confirm={TAKE_CONFIRM}
      onArm={setArmed}
    />
  )
  return (
    <li className={clsx('border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}>
      <div className={clsx('flex min-w-0 items-center', panel ? 'gap-2 pl-6' : 'gap-2 pl-8')}>
        {panel ? (
          <div className="min-w-0 flex-1">
            <div className="line-clamp-2 text-title font-medium" title={e.summary}>
              {e.summary}
            </div>
            <Meta items={[<span key="k">{key}</span>, e.status]} />
          </div>
        ) : (
          <>
            <span className="w-24 flex-none text-12h">{key}</span>
            <span className="min-w-0 flex-1 truncate text-body" title={e.summary}>
              {e.summary}
            </span>
            <span className="w-24 flex-none truncate text-12 text-mute">{e.status}</span>
          </>
        )}
        {take}
      </div>
      <div className={panel ? 'pl-6' : 'pl-8'}>
        {why && <p className="mt-1 text-12 break-words text-mute">{why}</p>}
        {armed && <p className="mt-1 text-12 text-mute">{TAKE_CONFIRM}</p>}
        <ActLine act={e.act} />
      </div>
    </li>
  )
}

// The epics not taken, folded to one line with their count.
export function OpenEpics({ rows }: { rows: OpenEpic[] }) {
  const [open, setOpen] = useFold('tasks-epics-open')
  const panel = usePanel()
  const { shown, hidden, more } = useShown(rows)
  if (!rows.length) return null
  return (
    <div id="tasks-epics-open" className="border-b border-line">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={clsx(
          'flex w-full cursor-pointer items-center gap-2 text-left text-label font-semibold tracking-wide text-mute uppercase hover:bg-hover/60',
          'h-9',
          panel ? 'px-3' : 'px-4',
        )}
      >
        <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
        Epics not taken
        <span className="text-12 font-normal tracking-normal text-faint normal-case tabular-nums">{rows.length}</span>
      </button>
      {open && (
        <ul className="border-t border-line">
          {shown.map(e => (
            <OpenEpicLine key={e.key} e={e} />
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

// The led epics, one folded line each with its progress and, when allowed, Release and Purge; a click opens its tasks,
// which carry no buttons.
export function Epics({ rows }: { rows: TaskRow[] }) {
  const sorted = [...rows].sort((a, b) => rank(a) - rank(b))
  return (
    <>
      {sorted.map(t => (
        <EpicLine key={t.key} t={t} />
      ))}
    </>
  )
}
