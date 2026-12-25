import { Check, MessageSquare } from 'lucide-react'
import { useState } from 'react'

import {
  allTasks,
  Cmd,
  commentTask,
  Composer,
  FOREMAN,
  getTask,
  leaderCritter,
  Md,
  MoveBlock,
  plural,
  useHeld,
  useLoadedBoard,
  type Over,
} from '../../sdk'

import type { PartSpec, PendingDesign } from '../../sdk'

type DesignTask = NonNullable<PendingDesign['tasks']>[number]

const repoName = (p: PartSpec) => p.repo.split('/').at(-1) || p.repo

function Lines({ label, lines }: { label?: string; lines?: string[] }) {
  if (!lines?.length) return null
  return (
    <>
      {label && <div className="text-meta text-mute">{label}</div>}
      <ul className="ml-4 flex min-w-0 list-disc flex-col gap-1.5">
        {lines.map(x => (
          <li key={x} className="min-w-0">
            <Md className="text-body leading-relaxed">{x}</Md>
          </li>
        ))}
      </ul>
    </>
  )
}

const numbers = (ids: number[]) => ids.map(n => '#' + n).join(', ')

// whole: with every field an approval stores in the part, not only what it does.
function DesignPart({ p, whole }: { p: PartSpec; whole?: boolean }) {
  const meta = [repoName(p), p.size && 'size ' + p.size, p.after?.length && 'after ' + p.after.join(', ')]
  if (whole)
    meta.push(
      p.after_items?.length && 'after Next ' + numbers(p.after_items),
      p.team_review === false ? 'no team review' : undefined,
      p.instructions?.length && 'instructions ' + numbers(p.instructions),
      p.branch && 'branch ' + p.branch,
      p.host && 'test host ' + p.host,
      p.ui && 'released UI ' + p.ui,
    )
  return (
    <li className="flex min-w-0 flex-col gap-0.5">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        <span className="font-mono text-12 text-accent">{p.name}</span>
        <span className="min-w-0 text-title font-medium">{p.title}</span>
      </div>
      <div className="text-meta break-words text-mute">{meta.filter(Boolean).join(' · ')}</div>
      <Lines lines={p.items} />
      {whole && (
        <>
          <Lines label="Done when" lines={p.done_when} />
          <Lines label="Test" lines={p.test} />
        </>
      )}
    </li>
  )
}

function DesignTaskItem({ t }: { t: DesignTask }) {
  return (
    <li className="flex min-w-0 flex-col gap-0.5">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        <span className="font-mono text-12 text-accent">{t.name}</span>
        <span className="min-w-0 text-title font-medium">{t.summary}</span>
      </div>
      {!!t.after?.length && <div className="text-meta text-mute">after {t.after.join(', ')}</div>}
      <Md className="text-body leading-relaxed">{t.description}</Md>
    </li>
  )
}

// What approving does beyond filing the new parts; an epic's design has the planner create its tasks.
function effect(d: PendingDesign) {
  if (d.tasks?.length) return `creates ${plural(d.tasks.length, 'task')} in Jira with blocks links`
  return [
    d.file?.length && `files ${d.file.join(', ')}`,
    d.amend?.length && `amends ${d.amend.map(n => '#' + n).join(', ')}`,
    d.close?.length && `closes ${d.close.map(n => '#' + n).join(', ')}`,
  ]
    .filter(Boolean)
    .join(' · ')
}

function DesignList({ design, whole }: { design: PendingDesign; whole?: boolean }) {
  return (
    <ol className="flex flex-col gap-2">
      {design.tasks?.length
        ? design.tasks.map(t => <DesignTaskItem key={t.name} t={t} />)
        : design.parts.map(p => <DesignPart key={p.name} p={p} whole={whole} />)}
    </ol>
  )
}

// The whole split an approval takes: its parts with all their fields, or an epic's tasks, and what approving does.
export function DesignSplit({ design }: { design: PendingDesign }) {
  const what = effect(design)
  return (
    <div className="flex min-w-0 flex-col gap-2 text-fg">
      <DesignList design={design} whole />
      {what && <span className="text-meta text-mute">{what}</span>}
    </div>
  )
}

// Whether the planner took the task's notes and its run ended. patrol stores a note before the POST returns.
const noteDone =
  (taskKey: string): Over =>
  async b => {
    if (allTasks(b).find(t => t.key === taskKey)?.planner) return false
    const d = await getTask(taskKey)
    return !d.waiting && d.call !== 'running' && d.call !== 'waiting'
  }

// The planner's design waiting for the user's gate: its parts, Approve design and Request changes.
// bare: inside the task's one Your move block, without a ring of its own; unanchored: on a page of several tasks.
export function DesignBox({
  taskKey,
  design,
  bare,
  unanchored,
  locked,
  open: startOpen,
  onApproved,
  onSent,
}: {
  taskKey: string
  design: PendingDesign
  bare?: boolean
  unanchored?: boolean
  locked?: string // why Approve and Request changes are inert now
  open?: boolean // starts with the Request changes box open
  onApproved?: () => void
  onSent?: () => void
}) {
  const b = useLoadedBoard()
  const c = leaderCritter(b, FOREMAN)
  const what = effect(design)
  const key = JSON.stringify(design)
  // Stays busy after an ok approve until the design on screen changes or goes.
  const [approvedFor, setApprovedFor] = useState<string>()
  const approved = approvedFor === key
  // A sent note holds the design, across remounts, until the design changes or the planner is done with the note.
  const note = useHeld(`design-note:${taskKey}:${key}`)
  const sent = note.held
  const [openFor, setOpenFor] = useState(startOpen ? key : undefined)
  const open = openFor === key
  const tasks = design.tasks ?? []
  const epic = tasks.length > 0
  let waits: string | undefined
  if (approved) waits = epic ? 'Approved: the planner creates the tasks…' : 'Approved: filing parts…'
  else if (sent) waits = 'The note went to the planner'
  return (
    <MoveBlock
      id={unanchored ? undefined : 'task-design'}
      bare={bare}
      critter={c}
      nick="Design"
      head={`${epic ? plural(tasks.length, 'task') : plural(design.parts.length, 'part')} for your approval`}
      gap={2.5}
    >
      <DesignList design={design} />
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Cmd
          cmd="design-approve"
          args={{ task: taskKey }}
          icon={<Check className="size-3.5" />}
          label="Approve design"
          outward="Approve the design?"
          tone="you"
          outline
          size="md"
          inert={!!locked}
          busy={approved || sent}
          onDone={ok => {
            if (!ok) return
            setApprovedFor(key)
            onApproved?.()
          }}
          title={
            waits ??
            locked ??
            (epic
              ? 'Approve the design: the planner creates its tasks and blocks links in Jira'
              : 'Approve the design: patrol files its parts and runs them')
          }
        />
        <Cmd
          cmd=""
          icon={<MessageSquare className="size-3.5" />}
          label="Request changes"
          tone="you"
          outline
          size="md"
          inert={!!locked || !!waits}
          onPress={() => setOpenFor(open ? undefined : key)}
          title={waits ?? locked ?? 'Tell the planner what to change'}
        />
        {what && <span className="text-meta text-mute">{what}</span>}
      </div>
      {open && (
        <Composer
          bare
          draft={`task:${taskKey}:design`}
          label="Request changes"
          placeholder="What to change in the design"
          disabled={locked}
          onSend={async (text, files) => {
            const ok = await commentTask(taskKey, text, files)
            if (ok) {
              void note.send(() => Promise.resolve(true), undefined, noteDone(taskKey))
              setOpenFor(undefined)
              onSent?.()
            }
            return ok
          }}
        />
      )}
      {sent && <span className="text-meta text-mute">Sent to the planner · it reworks the design</span>}
    </MoveBlock>
  )
}
