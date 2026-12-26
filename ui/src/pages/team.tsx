import clsx from 'clsx'
import { ChevronRight, LayoutGrid, List, PawPrint, Search } from 'lucide-react'
import { lazy, Suspense, useState, type ReactNode } from 'react'

import { getDeliveries } from '../lib/api'
import { usePoll } from '../lib/poll'
import { members, memberOf } from '../lib/roster'
import { usePanel } from '../lib/route'
import { useBoard, usePersistent } from '../lib/store'
import { ToneText } from '../rows/parts'
import { coatOf, Critter, messageMood } from '../scene/critter'
import { HeroStandIn } from '../scene/hero'
import { modeActs } from '../ui/mode-toggle'
import { PageHead } from '../ui/page-head'
import { Skeleton } from '../ui/skeleton'
import { ShowMore, useShown } from '../ui/windowed-list'
import { SecurityChecks } from '../features/security'
import { memberHref } from './patrol/feature-pages'
import { Face } from './member-face'
import {
  CRITTERS_VIEW,
  garageCount,
  groupOf,
  inboxCounts,
  OTHER_GROUP,
  ROLE_GROUPS,
  runsByMember,
  type CrittersView,
  type MemberRun,
} from './team-data'

import type { Member } from '../api/roster'
import type { ColumnRow } from '../ui/columns'

export type DirectoryMember = Member & { runs: MemberRun[]; inbox: number; garage: number }

// Stays lazy: the member page holds the raw design docs.
const MemberPage = lazy(() => import('./team-member').then(m => ({ default: m.MemberPage })))

const nickOf = (m: Member) => m.nick || m.title

const LINE = 'flex min-w-0 items-start gap-3 px-3 py-2.5'

const MemberLine = ({ m }: { m: DirectoryMember }) => (
  <a href={memberHref(m.role)} className={clsx(LINE, 'border-t border-line first:border-t-0 hover:bg-hover/70')}>
    <LineBody m={m} />
  </a>
)

function LineBody({ m }: { m: DirectoryMember }) {
  const doing = m.runs.map(r => r.text).join(' · ')
  const also = (m.roles ?? []).slice(1)
  return (
    <>
      <span className="flex w-10 flex-none justify-center pt-0.5">
        <Face m={m} runs={m.runs.length} size={36} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="min-w-0 truncate text-prose font-medium">{nickOf(m)}</span>
          {m.nick && <span className="flex-none text-12 text-mute">{m.role}</span>}
        </span>
        {doing ? (
          <ToneText tone="work">
            <span className="line-clamp-2 text-12">working · {doing}</span>
          </ToneText>
        ) : (
          <span className="line-clamp-2 text-12 text-mute">{m.what}</span>
        )}
        {(also.length > 0 || m.inbox > 0 || m.garage > 0) && (
          <span className="flex flex-wrap items-center gap-x-2 text-meta text-faint">
            {also.length > 0 && <span>also {also.join(', ')}</span>}
            {m.inbox > 0 && <span>{m.inbox} in inbox</span>}
            {m.garage > 0 && (
              <span title="Needs a look: failed jobs, stuck deliveries, disk past budget">
                <ToneText tone="fail">{m.garage} to look at</ToneText>
              </span>
            )}
          </span>
        )}
      </span>
      <ChevronRight className="mt-1 size-4 flex-none text-faint" />
    </>
  )
}

const matches = (m: Member, q: string) =>
  [m.nick, m.role, m.title, m.what, ...(m.roles ?? [])].join(' ').toLowerCase().includes(q.trim().toLowerCase())

const GROUPS = [...ROLE_GROUPS, [OTHER_GROUP, 'Other'] as const]

const GroupTitle = ({ title, n }: { title: string; n: number }) => (
  <div className="border-t border-line px-3 pt-2 pb-1 text-label font-semibold tracking-wide text-mute uppercase first:border-t-0">
    {title} <span className="font-normal text-faint">{n}</span>
  </div>
)

// The matching members in the directory's order as rows of a column, the first of a group under its title; in the
// gallery each is its critter and name.
export function memberRows(
  list: DirectoryMember[],
  q: string,
  view: CrittersView,
  draw: ReturnType<typeof useCoatDraw>,
): ColumnRow[] {
  const found = list.filter(m => matches(m, q))
  const row = (m: DirectoryMember) => ({ key: m.role, title: nickOf(m), href: memberHref(m.role) })
  if (view === 'gallery')
    return found.map(m => {
      const names = draw(m)
      return {
        ...row(m),
        line: (
          <span title={coatsTip(names)} className="flex min-w-0 flex-col items-center gap-1 p-3">
            <TileBody m={m} names={names} />
          </span>
        ),
      }
    })
  return GROUPS.flatMap(([key, title]) => {
    const ms = found.filter(m => groupOf(m) === key)
    return ms.map((m, n) => ({
      ...row(m),
      head: n === 0 && <GroupTitle title={title} n={ms.length} />,
      line: (
        <span className={LINE}>
          <LineBody m={m} />
        </span>
      ),
    }))
  })
}

// `desk`: the record's head on Patrol's desk holds the counts. `right` stands after them.
type SearchProps = {
  q: string
  onQ: (q: string) => void
  list: DirectoryMember[]
  desk?: boolean
  right?: ReactNode
}

export function MemberSearch({ q, onQ, list, desk, right }: SearchProps) {
  const working = list.filter(m => m.runs.length > 0).length
  return (
    <div data-find className="flex items-center gap-2 border-b border-line px-3 py-1.5">
      <Search className="size-3.5 text-faint" />
      <input
        value={q}
        onChange={e => onQ(e.target.value)}
        aria-label="Search members"
        placeholder="Name, role or topic"
        className="h-7 min-w-0 flex-1 bg-transparent text-12h outline-none"
      />
      {!desk && (
        <span className="flex-none text-meta text-faint tabular-nums">
          {working ? `${list.length} · ${working} working` : list.length}
        </span>
      )}
      {right}
    </div>
  )
}

function RoleGroup({ id, title, members: ms }: { id: string; title: string; members: DirectoryMember[] }) {
  const { shown, hidden, more } = useShown(ms, (m, a) => a === 'member-' + m.role)
  return (
    <section id={id} aria-label={title}>
      <GroupTitle title={title} n={ms.length} />
      {shown.map(m => (
        <MemberLine key={m.role} m={m} />
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </section>
  )
}

// Every member once, in the group of its first role; the query is the caller's when `q` and `onQ` are given.
export function TeamList({
  members: list,
  q: qProp,
  onQ,
  desk,
}: {
  members: DirectoryMember[]
  q?: string
  onQ?: (q: string) => void
  desk?: boolean
}) {
  const [own, setOwn] = useState('')
  const q = qProp ?? own
  const shown = list.filter(m => matches(m, q))
  return (
    <div className="flex min-w-0 flex-col">
      <MemberSearch q={q} onQ={onQ ?? setOwn} list={list} desk={desk} />
      {GROUPS.map(([key, title]) => {
        const ms = shown.filter(m => groupOf(m) === key)
        if (!ms.length) return null
        return <RoleGroup key={key} id={'critters-' + key} title={title} members={ms} />
      })}
      {shown.length === 0 && <div className="px-3 py-3 text-12h text-faint">Nobody matches.</div>}
    </div>
  )
}

// The variant a tile draws in front and, for a role of many coats, the one behind it.
type TileNames = [front: string, behind?: string]

// Each member's names, picked at random on first ask and then held.
function dealCoats() {
  const picks = new Map<string, number>()
  return (m: Member): TileNames => {
    const names = m.many ?? [m.name ?? m.role]
    let pick = picks.get(m.role)
    if (pick === undefined) picks.set(m.role, (pick = Math.random()))
    const at = Math.floor(pick * names.length)
    const front = names[at]
    const coat = coatOf(m.kind, front)
    const behind = [...names.slice(at + 1), ...names.slice(0, at)].find(n => coatOf(m.kind, n) !== coat)
    return [front, behind]
  }
}

// A new draw each time `open` turns true or false, held otherwise.
export function useCoatDraw(open: boolean) {
  const [held, setHeld] = useState(() => ({ open, draw: dealCoats() }))
  if (held.open !== open) setHeld({ open, draw: dealCoats() })
  return held.draw
}

const coatsTip = ([, behind]: TileNames) => (behind ? 'Comes in several coats' : undefined)

// Every member once, still; a role of many coats shows a second critter behind the first.
const MemberTile = ({ m, names }: { m: Member; names: TileNames }) => (
  <a
    href={memberHref(m.role)}
    title={coatsTip(names)}
    className="card flex min-w-0 flex-col items-center gap-1 p-3 hover:bg-hover/70"
  >
    <TileBody m={m} names={names} />
  </a>
)

function TileBody({ m, names: [front, behind] }: { m: Member; names: TileNames }) {
  const critter = (name: string, size: number) => (
    <Critter kind={m.kind} name={name} mood={messageMood(m.kind, 'rest')} size={size} />
  )
  return (
    <>
      <div data-still className="relative h-[87px] w-24">
        {behind && (
          <div aria-hidden className="absolute bottom-3 left-[42px]" data-behind={behind}>
            {critter(behind, 72)}
          </div>
        )}
        <div
          className={clsx('absolute', behind ? 'bottom-0 -left-[9px]' : 'inset-0 flex justify-center')}
          data-variant={front}
        >
          {critter(front, 96)}
        </div>
      </div>
      <span className="max-w-full truncate text-title font-medium">{nickOf(m)}</span>
      {m.nick && <span className="max-w-full truncate text-meta text-mute">{m.role}</span>}
    </>
  )
}

export function CrittersGallery({ members: list }: { members: Member[] }) {
  const draw = useCoatDraw(true)
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-3">
      {list.map(m => (
        <MemberTile key={m.role} m={m} names={draw(m)} />
      ))}
    </div>
  )
}

// The members, polled for their inbox and what needs a look.
export function useDirectory(): DirectoryMember[] {
  const b = useBoard()
  const { data } = usePoll('', (_k, signal) => getDeliveries({}, signal), 10000)
  const open = data ?? []
  const inbox = inboxCounts(open)
  const runs = runsByMember(b?.sessions ?? [], b?.areas ?? [])
  const cards = new Map((b?.areas ?? []).map(c => [c.area.agent, c]))
  return members().map((m): DirectoryMember => ({
    ...m,
    runs: runs.get(m.role) ?? [],
    inbox: inbox.get(m.role) ?? 0,
    garage: garageCount(m, cards.get(m.role), open, b?.disk ?? [], b?.features ?? []),
  }))
}

export function TeamMembers() {
  return <TeamList members={useDirectory()} />
}

// The Critters page: every member, as a gallery or a list. On Patrol's desk (`desk`) without its head and card: the
// record's head switches the view.
export function Critters({ desk }: { desk?: boolean }) {
  const panel = usePanel()
  const [stored, setView] = usePersistent<CrittersView>(CRITTERS_VIEW, 'list')
  const view: CrittersView = stored === 'gallery' ? 'gallery' : 'list'
  const list = useDirectory()
  const [q, setQ] = useState('')
  const shown = list.filter(m => matches(m, q))
  const nobody = shown.length === 0 && <div className="py-3 text-12h text-faint">Nobody matches.</div>
  if (desk && view === 'list') return <TeamList members={list} q={q} onQ={setQ} desk />
  if (desk)
    return (
      <>
        <MemberSearch q={q} onQ={setQ} list={list} desk />
        <div className="p-3">
          <CrittersGallery members={shown} />
          {nobody}
        </div>
      </>
    )
  return (
    <div className="flex min-w-0 flex-col">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title="Critters"
          icon={PawPrint}
          acts={modeActs<CrittersView>(view, setView, [
            ['list', <List key="list" className="size-3.5" />, 'List'],
            ['gallery', <LayoutGrid key="gallery" className="size-3.5" />, 'Gallery'],
          ])}
        />
      </div>
      {view === 'gallery' ? (
        <div data-sub-block="Gallery" className={clsx(panel && 'px-3')}>
          <div className="card mb-3 overflow-hidden">
            <MemberSearch q={q} onQ={setQ} list={list} />
          </div>
          <CrittersGallery members={shown} />
          {nobody}
        </div>
      ) : (
        <div data-sub-block="Critters" className={clsx(!panel && 'card overflow-hidden')}>
          <TeamList members={list} q={q} onQ={setQ} />
        </div>
      )}
    </div>
  )
}

// A member's page, or the own page of a panel the member holds.
export function Team({ role, part, file }: { role: string; part?: string; file?: string }) {
  useBoard()
  const panels = memberOf(role)?.panels
  if (part === 'security' && panels?.includes('security')) return <SecurityChecks />
  return (
    <Suspense
      fallback={
        <>
          {part !== 'security' && <HeroStandIn />}
          <Skeleton />
        </>
      }
    >
      <MemberPage role={role} part={part} file={file} />
    </Suspense>
  )
}
