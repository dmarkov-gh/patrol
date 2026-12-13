import clsx from 'clsx'
import { ChevronRight, FileText, FolderGit2, Play, Search } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import {
  Age,
  agentName,
  banterAnchor,
  ChatLaunch,
  ChatLine,
  CHATS_ANCHOR,
  ChatWRow,
  Cmd,
  Dot,
  Empty,
  href,
  Kbd,
  match,
  memberOf,
  mrAnchor,
  MRLine,
  mrRow,
  releaseAnchor,
  ReleaseLine,
  releaseRow,
  ResearchDoc,
  ResearchLine,
  rolloutAnchor,
  RolloutLine,
  rolloutRow,
  Section,
  setFold,
  TaskCardView as TaskCard,
  taskRow,
  unlinked,
  useAnchor,
  useAnchorFlash,
  useBoard,
  useCardBoard,
  usePanel,
  Widget,
  WRow,
  type CardMode,
} from '../../sdk'
import { Epics, OpenEpics } from './epics'

import type { Board, TaskGroup, TaskRow } from '../../sdk'

export const FILTER_ID = 'filter'
const LOOSE_SECTION = 'tasks-loose'
const JIRA_SECTION = 'tasks-jira'
const EPICS_SECTION = 'tasks-epics'

const CODER = 'coder'
const BRANCH = { label: 'Branch', placeholder: 'generated' }
const REPOS_TITLE = 'Write code with the coder on new worktrees of the picked repos; its /chat-done files a task'

// Why the repos chat cannot open: the coder's chat is open.
export function reposChatBlock(b: Pick<Board, 'sessions'>): string | undefined {
  return b.sessions.some(s => s.name === 'chat-agent-' + CODER)
    ? `The chat with ${agentName(CODER)} is open · close it first`
    : undefined
}

// The repos a repos chat picks from: the board's, patrol's own left out.
export const chatRepos = (b: Pick<Board, 'repos'>) => b.repos.filter(r => r !== 'patrol')

// The Tasks hero's Repos chat launch (`anchor`: hidden, opened from `⋯`): a plain function, so the kit lists no component for it.
export function reposChatButton(b: Board, open?: boolean, onOpenChange?: (open: boolean) => void, anchor?: boolean) {
  const block = reposChatBlock(b)
  return (
    <ChatLaunch
      open={open}
      onOpenChange={onOpenChange}
      anchor={anchor}
      cmd="repos-chat"
      icon={<FolderGit2 className="size-3.5" />}
      label="Repos chat"
      iconOnly
      launch={memberOf(CODER)?.chat}
      browser="none"
      browsers={['none', 'cmux']}
      repos={chatRepos(b)}
      name={BRANCH}
      title={block ?? REPOS_TITLE}
      inert={!!block}
    />
  )
}

// A wide card's page: the main page's route, then the card's view (and a Jira group's name).
export const cardRoute = (view: string, ...rest: string[]) => ['tasks', view, ...rest]

export function FilterInput({ q, setQ }: { q: string; setQ: (q: string) => void }) {
  return (
    <div className="relative max-w-60 min-w-20 flex-1">
      <Search className="absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-faint" />
      <input
        id={FILTER_ID}
        value={q}
        onChange={e => setQ(e.target.value)}
        placeholder="Filter…"
        aria-label="Filter"
        type="search"
        className="h-7 w-full rounded-lg border border-line bg-panel pr-10 pl-8 text-[13px] outline-none focus:border-accent/60"
      />
      <span className="absolute top-1/2 right-2 -translate-y-1/2">
        <Kbd>/</Kbd>
      </span>
    </div>
  )
}

function AlertsLine({ alerts }: { alerts: Board['alerts'] }) {
  const panel = usePanel()
  if (!alerts.length) return null
  return (
    <a
      href={href('patrol')}
      className={clsx(
        't-fail flex items-center gap-2 rounded-xl border border-fail/30 bg-fail/8 py-2 text-[13px] text-fg',
        panel ? 'mx-3 my-2 px-3' : 'px-4',
      )}
    >
      <Dot tone="fail" />
      <span className="min-w-0 flex-1 truncate">{alerts[0].text}</span>
      {alerts.length > 1 && <span className="flex-none text-faint">+{alerts.length - 1}</span>}
      <ChevronRight className="size-4 flex-none text-faint" />
    </a>
  )
}

const LOOSE = 'loose'
const IN_PROGRESS = 'In Progress'

const taskText = (t: TaskRow) => [t.key, t.summary, t.line, t.status, ...t.repos]

// The Jira groups other than In Progress, less the tasks a planner works on.
const jiraGroups = (all: TaskGroup[], keep: (t: TaskRow) => boolean) =>
  all
    .filter(g => g.name !== IN_PROGRESS && g.name !== 'Epics')
    .map(g => ({ ...g, tasks: g.tasks.filter(t => !t.planner && keep(t)) }))
    .filter(g => g.tasks.length)

// The tasks in work: In Progress and any other a planner runs on.
export function inWorkRows(b: Board): TaskRow[] {
  const all = b.groups.filter(g => g.name !== 'Epics')
  const progress = all.find(g => g.name === IN_PROGRESS)?.tasks ?? []
  return [...progress, ...all.flatMap(g => g.tasks).filter(t => t.planner && !progress.includes(t))]
}

export const everyTask = (b: Board) => b.groups.filter(g => g.name !== 'Epics').flatMap(g => g.tasks)

// The led epics: rows of the Epics group with an epic view.
export const ledEpicRows = (b: Board) => (b.groups.find(g => g.name === 'Epics')?.tasks ?? []).filter(t => !!t.epic)

const epicRows = (b: Board, keep: (t: TaskRow) => boolean) => ledEpicRows(b).filter(keep)

const openEpicRows = (b: Board, q: string) => (b.open_epics ?? []).filter(e => match(q, e.key, e.summary, e.status))

// A task key, LOOSE for a row without a task, '' for none.
function anchorOwner(b: Board, anchor: string): string {
  if (!anchor) return ''
  const loose = unlinked(b)
  if (
    loose.mrs.some(m => mrAnchor(m) === anchor) ||
    loose.rel.some(r => releaseAnchor(r) === anchor) ||
    loose.ro.some(r => rolloutAnchor(r) === anchor)
  )
    return LOOSE
  const owner = [
    ...b.mrs.filter(m => mrAnchor(m) === anchor),
    ...b.releases.filter(r => releaseAnchor(r) === anchor),
    ...b.rollouts.filter(r => rolloutAnchor(r) === anchor),
  ][0]
  return owner?.key ?? ''
}

// A landing anchor unfolds its section and task, clearing a filter that hides it.
function useLanding(b: Board | null, q: string, setQ: (q: string) => void) {
  const anchor = useAnchor()
  const owner = b ? anchorOwner(b, anchor) : ''
  const ownerGroup = b?.groups.find(
    g => g.name !== IN_PROGRESS && g.tasks.some(t => t.key === owner && !t.planner),
  )?.name
  const landed = useRef('')
  const land = useEffectEvent(() => {
    if (!b) return
    if (q && (anchor === CHATS_ANCHOR || owner || anchor.startsWith('tasks-g-'))) setQ('')
    if (anchor.startsWith('tasks-')) setFold(anchor, true)
    if (anchor === 'tasks-progress' || anchor.startsWith('tasks-g-')) setFold(JIRA_SECTION, true)
    if (!owner) return
    if (owner === LOOSE) setFold(LOOSE_SECTION, true)
    else {
      setFold(JIRA_SECTION, true)
      setFold('tasks-progress', true)
      if (ownerGroup) setFold('tasks-g-' + ownerGroup, true)
    }
  })
  const ready = !!b
  useEffect(() => {
    if (!anchor) landed.current = ''
    else if (ready && landed.current !== anchor) {
      landed.current = anchor
      land()
    }
  }, [anchor, ready])
  useAnchorFlash(undefined, ready && !banterAnchor(anchor))
}

export function ChatsSection({ q }: { q: string }) {
  const b = useBoard()
  const panel = usePanel()
  const chats = (b?.chats ?? []).filter(s => match(q, s.name, s.title))
  if (!chats.length) return null
  return (
    <Section id={CHATS_ANCHOR} title="Chats" count={chats.length} fixed={!panel}>
      {chats.map(s => (
        <ChatLine key={s.name} s={s} />
      ))}
    </Section>
  )
}

type CardProps = { q?: string; mode?: CardMode }

// The chats card: one-line rows, in the grid only while a chat exists.
export function ChatsCard({ q = '', mode = 'compact' }: CardProps) {
  const chats = (useCardBoard()?.chats ?? []).filter(s => match(q, s.name, s.title))
  if (!chats.length && mode === 'compact') return null
  return (
    <Widget
      id={CHATS_ANCHOR}
      title="Chats"
      count={chats.length}
      span={6}
      mode={mode}
      open={cardRoute('chats')}
      empty="No chat."
      items={chats.map(s => (
        <ChatWRow key={s.name} s={s} />
      ))}
    />
  )
}

export const ChatsWide = ({ q }: { q: string }) => <ChatsCard q={q} />

// Every task listed as before the board: research, one Jira block of the tasks in work with their MRs and the other
// Jira groups, each folded, and what is not linked to a task.
export function TaskLists({ q, setQ }: { q: string; setQ: (q: string) => void }) {
  const b = useBoard()
  const [armed, setArmed] = useState(false)
  useLanding(b, q, setQ)
  if (!b) return null
  const keep = (t: TaskRow) => match(q, ...taskText(t))
  const inWork = inWorkRows(b)
  const mine = inWork.filter(keep)
  const groups = jiraGroups(b.groups, keep)
  const epics = epicRows(b, keep)
  const openEpics = openEpicRows(b, q)
  const progress = b.groups.find(g => g.name === IN_PROGRESS)?.tasks ?? []
  const startKeys = progress.filter(t => t.can.begin).map(t => t.key)
  const startable = startKeys.length
  const reports = (b.research ?? []).filter(r => match(q, r.slug, r.title))
  const loose = unlinked(b)
  const looseMrs = loose.mrs.filter(m => match(q, m.name, m.title, m.key, m.badge))
  const looseRel = loose.rel.filter(r => match(q, r.name, r.title, r.key, r.tag))
  const looseRo = loose.ro.filter(r => match(q, r.service, r.env, r.ref, r.key, r.status))
  const looseCount = looseMrs.length + looseRel.length + looseRo.length
  const startAll = !q && startable > 0 && (
    <Cmd
      key={startKeys.join(',')}
      onArm={setArmed}
      cmd="start-all"
      start="tasks"
      icon={<Play className="size-3.5" />}
      label={`Start all (${startable})`}
      tone="accent"
      confirm={`Start planner for ${startable} ${startable === 1 ? 'task' : 'tasks'}?`}
    />
  )
  const shown = armed && startAll ? mine.filter(t => startKeys.includes(t.key)) : mine
  return (
    <>
      <AlertsLine alerts={b.alerts} />
      <Section
        id={JIRA_SECTION}
        title="Jira"
        count={epics.length + openEpics.length + mine.length + groups.reduce((n, g) => n + g.tasks.length, 0)}
      >
        <div className="pl-4">
          {epics.length > 0 && (
            <Section id={EPICS_SECTION} title="Epics" count={epics.length} className="last:border-b-0">
              <Epics rows={epics} />
            </Section>
          )}
          <OpenEpics rows={openEpics} />
          <Section
            id="tasks-progress"
            title="In progress"
            count={mine.length}
            right={startAll}
            className="last:border-b-0"
          >
            {mine.length ? (
              shown.map(t => <TaskCard key={t.key} t={t} b={b} />)
            ) : (
              <Empty>{q ? 'Nothing matches.' : 'No task in work.'}</Empty>
            )}
          </Section>
          {groups.map(g => (
            <Section
              key={g.name + !!q}
              id={'tasks-g-' + g.name + (q ? ':f' : '')}
              title={g.name}
              count={g.tasks.length}
              className="last:border-b-0"
            >
              {g.tasks.map(t => (
                <TaskCard key={t.key} t={t} b={b} />
              ))}
            </Section>
          ))}
        </div>
      </Section>
      {reports.length > 0 && (
        <Section id="tasks-research" title="Research reports" count={reports.length}>
          {reports.map(r => (
            <ResearchLine key={r.slug} r={r} />
          ))}
        </Section>
      )}
      {looseCount > 0 && (
        <Section id={LOOSE_SECTION} title="Not linked to a task" count={looseCount}>
          {looseMrs.map(m => (
            <MRLine key={m.url} m={m} />
          ))}
          {looseRel.map(r => (
            <ReleaseLine key={r.url} r={r} />
          ))}
          {looseRo.map(r => (
            <RolloutLine key={r.id} r={r} />
          ))}
        </Section>
      )}
    </>
  )
}

const keeps = (q: string) => (t: TaskRow) => match(q, ...taskText(t))

export function InProgressCard({ q = '', mode = 'compact' }: CardProps) {
  const b = useCardBoard()
  if (!b) return null
  const working = inWorkRows(b).filter(keeps(q))
  return (
    <Widget
      title="In progress"
      count={working.length}
      span={6}
      mode={mode}
      open={cardRoute('progress')}
      empty={q ? 'Nothing matches.' : 'No task in work.'}
      items={working.map(taskRow)}
    />
  )
}

export function ResearchCard({ q = '', mode = 'compact' }: CardProps) {
  const b = useCardBoard()
  const [reading, setReading] = useState<string | null>(null)
  if (!b) return null
  const reports = (b.research ?? []).filter(r => match(q, r.slug, r.title))
  const doc = reports.find(r => r.slug === reading)
  return (
    <>
      <Widget
        title="Research reports"
        count={reports.length}
        span={3}
        mode={mode}
        open={cardRoute('research')}
        empty="No report."
        items={reports.map(r => (
          <WRow
            key={r.slug}
            onOpen={() => setReading(r.slug)}
            lead={<FileText className="size-3.5 text-mute" />}
            refText={r.slug}
            title={r.title}
            right={<Age epoch={r.at} />}
            tip={r.title}
          />
        ))}
      />
      {doc && <ResearchDoc r={doc} onClose={() => setReading(null)} />}
    </>
  )
}

// One Jira group, by its name.
export function GroupCard({ name, q = '', mode = 'compact' }: CardProps & { name: string }) {
  const b = useCardBoard()
  if (!b) return null
  const tasks = jiraGroups(b.groups, keeps(q)).find(g => g.name === name)?.tasks ?? []
  return (
    <Widget
      title={name}
      count={tasks.length}
      span={3}
      mode={mode}
      open={cardRoute('group', name)}
      empty={q ? 'Nothing matches.' : 'No task.'}
      items={tasks.map(taskRow)}
    />
  )
}

export function LooseCard({ q = '', mode = 'compact' }: CardProps) {
  const b = useCardBoard()
  if (!b) return null
  const loose = unlinked(b)
  const mrs = loose.mrs.filter(m => match(q, m.name, m.title, m.key, m.badge))
  const rel = loose.rel.filter(r => match(q, r.name, r.title, r.key, r.tag))
  const ro = loose.ro.filter(r => match(q, r.service, r.env, r.ref, r.key, r.status))
  return (
    <Widget
      title="Not linked to a task"
      count={mrs.length + rel.length + ro.length}
      span={12}
      mode={mode}
      open={cardRoute('loose')}
      empty="Nothing unlinked."
      items={[...mrs.map(mrRow), ...rel.map(releaseRow), ...ro.map(rolloutRow)]}
    />
  )
}

const JIRA_ROWS = 5

// One Jira group in the Jira card: its name opening the group's page, its first rows, then `+N` to the rest.
function JiraColumn({ title, to, tasks, empty }: { title: string; to: string[]; tasks: TaskRow[]; empty?: string }) {
  const rest = tasks.length - JIRA_ROWS
  return (
    <div className="flex min-w-0 flex-col">
      <a
        href={href(...to)}
        className="flex h-8 items-center gap-2 px-3 text-[11px] font-semibold tracking-wide text-mute uppercase hover:text-fg"
      >
        <span className="min-w-0 truncate">{title}</span>
        <span className="text-[12px] font-normal tracking-normal text-faint normal-case tabular-nums">
          {tasks.length}
        </span>
      </a>
      {tasks.slice(0, JIRA_ROWS).map(taskRow)}
      {!tasks.length && <p className="px-3 py-1 text-[12.5px] text-faint">{empty}</p>}
      {rest > 0 && (
        <a href={href(...to)} className="px-3 py-1 text-[12px] text-mute hover:text-fg">
          +{rest} more
        </a>
      )}
    </div>
  )
}

// Every Jira task at wide in one card: In progress, then each Jira group, side by side as the width allows.
export function JiraCard({ q = '' }: { q?: string }) {
  const b = useCardBoard()
  if (!b) return null
  const working = inWorkRows(b).filter(keeps(q))
  const groups = jiraGroups(b.groups, keeps(q))
  const epics = epicRows(b, keeps(q))
  const openEpics = openEpicRows(b, q)
  const total = epics.length + openEpics.length + working.length + groups.reduce((n, g) => n + g.tasks.length, 0)
  return (
    <Widget id={JIRA_SECTION} title="Jira" count={total} span={12} short>
      {epics.length > 0 && (
        <div id={EPICS_SECTION} className="border-b border-line pb-1">
          <div className="flex h-8 items-center gap-2 px-3 text-[11px] font-semibold tracking-wide text-mute uppercase">
            Epics
            <span className="text-[12px] font-normal tracking-normal text-faint normal-case tabular-nums">
              {epics.length}
            </span>
          </div>
          <Epics rows={epics} />
        </div>
      )}
      <OpenEpics rows={openEpics} />
      <div className="grid gap-x-4 gap-y-2 py-1 @3xl:grid-cols-2 @6xl:grid-cols-3">
        <JiraColumn
          title="In progress"
          to={cardRoute('progress')}
          tasks={working}
          empty={q ? 'Nothing matches.' : 'No task in work.'}
        />
        {groups.map(g => (
          <JiraColumn key={g.name} title={g.name} to={cardRoute('group', g.name)} tasks={g.tasks} />
        ))}
      </div>
    </Widget>
  )
}

// The lists at wide: the Jira card, research and what is not linked to a task.
export function TaskListsWide({ q }: { q: string }) {
  return (
    <>
      <JiraCard q={q} />
      <ResearchCard q={q} />
      <LooseCard q={q} />
    </>
  )
}
