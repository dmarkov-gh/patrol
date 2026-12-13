import clsx from 'clsx'
import { ChevronRight, LayoutGrid, List, PawPrint, Search } from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { lazy, Suspense, useEffect, useState } from 'react'

import { getDeliveries } from '../lib/api'
import { usePoll } from '../lib/poll'
import { members, memberOf } from '../lib/roster'
import { usePanel } from '../lib/route'
import { useBoard, usePersistent } from '../lib/store'
import { ToneText } from '../rows/parts'
import { Critter, messageMood } from '../scene/critter'
import { modeActs } from '../ui/mode-toggle'
import { PageHead } from '../ui/page-head'
import { Skeleton } from '../ui/skeleton'
import { ShowMore, useShown } from '../ui/windowed-list'
import { SecurityChecks } from '../features/security'
import { memberHref } from './patrol/feature-pages'
import { Face } from './member-face'
import { garageCount, groupOf, inboxCounts, OTHER_GROUP, ROLE_GROUPS, runsByMember, type MemberRun } from './team-data'

import type { Member } from '../api/roster'

export type DirectoryMember = Member & { runs: MemberRun[]; inbox: number; garage: number }

type View = 'list' | 'gallery'

// Stays lazy: the member page holds the raw design docs.
const MemberPage = lazy(() => import('./team-member').then(m => ({ default: m.MemberPage })))

const nickOf = (m: Member) => m.nick || m.title

function MemberLine({ m }: { m: DirectoryMember }) {
  const doing = m.runs.map(r => r.text).join(' · ')
  const also = (m.roles ?? []).slice(1)
  return (
    <a
      href={memberHref(m.role)}
      className="flex min-w-0 items-start gap-3 border-t border-line px-3 py-2.5 first:border-t-0 hover:bg-hover/70"
    >
      <span className="flex w-10 flex-none justify-center pt-0.5">
        <Face m={m} runs={m.runs.length} size={36} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="min-w-0 truncate text-[13.5px] font-medium">{nickOf(m)}</span>
          {m.nick && <span className="flex-none text-[12px] text-mute">{m.role}</span>}
        </span>
        {doing ? (
          <ToneText tone="work">
            <span className="line-clamp-2 text-[12px]">working · {doing}</span>
          </ToneText>
        ) : (
          <span className="line-clamp-2 text-[12px] text-mute">{m.what}</span>
        )}
        {(also.length > 0 || m.inbox > 0 || m.garage > 0) && (
          <span className="flex flex-wrap items-center gap-x-2 text-[11.5px] text-faint">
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
    </a>
  )
}

const matches = (m: Member, q: string) =>
  [m.nick, m.role, m.title, m.what, ...(m.roles ?? [])].join(' ').toLowerCase().includes(q.trim().toLowerCase())

function MemberSearch({ q, onQ, list }: { q: string; onQ: (q: string) => void; list: DirectoryMember[] }) {
  const working = list.filter(m => m.runs.length > 0).length
  return (
    <div className="flex items-center gap-2 border-b border-line px-3 py-1.5">
      <Search className="size-3.5 text-faint" />
      <input
        value={q}
        onChange={e => onQ(e.target.value)}
        aria-label="Search members"
        placeholder="Name, role or topic"
        className="h-7 flex-1 bg-transparent text-[12.5px] outline-none"
      />
      <span className="text-[11.5px] text-faint tabular-nums">
        {working ? `${list.length} · ${working} working` : list.length}
      </span>
    </div>
  )
}

function RoleGroup({ title, members: ms }: { title: string; members: DirectoryMember[] }) {
  const { shown, hidden, more } = useShown(ms, (m, a) => a === 'member-' + m.role)
  return (
    <section aria-label={title}>
      <div className="border-t border-line px-3 pt-2 pb-1 text-[11px] font-semibold tracking-wide text-mute uppercase first:border-t-0">
        {title} <span className="font-normal text-faint">{ms.length}</span>
      </div>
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
}: {
  members: DirectoryMember[]
  q?: string
  onQ?: (q: string) => void
}) {
  const [own, setOwn] = useState('')
  const q = qProp ?? own
  const shown = list.filter(m => matches(m, q))
  const groups = [...ROLE_GROUPS, [OTHER_GROUP, 'Other'] as const]
  return (
    <div className="flex min-w-0 flex-col">
      <MemberSearch q={q} onQ={onQ ?? setOwn} list={list} />
      {groups.map(([key, title]) => {
        const ms = shown.filter(m => groupOf(m) === key)
        if (!ms.length) return null
        return <RoleGroup key={key} title={title} members={ms} />
      })}
      {shown.length === 0 && <div className="px-3 py-3 text-[12.5px] text-faint">Nobody matches.</div>}
    </div>
  )
}

const SWAP_MS = 4000
const BEAT_EVERY_MS = 7000
const BEAT_MS = 1500

// Every member once, at rest with an idle beat now and then; a member of many swaps variants in a fixed box.
function MemberTile({ m }: { m: Member }) {
  const names = m.many ?? [m.name ?? m.role]
  const calm = useReducedMotion()
  const [i, setI] = useState(0)
  const [beat, setBeat] = useState(false)
  useEffect(() => {
    if (calm) return
    let off: ReturnType<typeof setTimeout> | undefined
    const t = setInterval(() => {
      setBeat(true)
      off = setTimeout(() => setBeat(false), BEAT_MS)
    }, BEAT_EVERY_MS)
    return () => {
      clearInterval(t)
      clearTimeout(off)
    }
  }, [calm])
  useEffect(() => {
    if (calm || names.length < 2) return
    const t = setInterval(() => setI(n => n + 1), SWAP_MS)
    return () => clearInterval(t)
  }, [calm, names.length])
  const name = names[i % names.length]
  const critter = (
    <Critter kind={m.kind} name={name} mood={messageMood(m.kind, 'rest')} tone={beat ? 'idle' : undefined} size={96} />
  )
  return (
    <a href={memberHref(m.role)} className="card flex min-w-0 flex-col items-center gap-1 p-3 hover:bg-hover/70">
      <div className="relative h-[87px] w-24">
        {calm || names.length < 2 ? (
          <div className="absolute inset-0 flex justify-center" data-variant={name}>
            {critter}
          </div>
        ) : (
          <AnimatePresence initial={false}>
            <motion.div
              key={name}
              data-variant={name}
              className="absolute inset-0 flex justify-center"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{ duration: 0.6 }}
            >
              {critter}
            </motion.div>
          </AnimatePresence>
        )}
      </div>
      <span className="max-w-full truncate text-[13px] font-medium">{nickOf(m)}</span>
      {m.nick && <span className="max-w-full truncate text-[11.5px] text-mute">{m.role}</span>}
    </a>
  )
}

export function CrittersGallery({ members: list }: { members: Member[] }) {
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-3">
      {list.map(m => (
        <MemberTile key={m.role} m={m} />
      ))}
    </div>
  )
}

// The members, polled for their inbox and what needs a look.
function useDirectory(): DirectoryMember[] {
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

// The Critters page: every member, as a gallery or a list.
export function Critters() {
  const panel = usePanel()
  const [stored, setView] = usePersistent<View>('critters:view', 'list')
  const view: View = stored === 'gallery' ? 'gallery' : 'list'
  const list = useDirectory()
  const [q, setQ] = useState('')
  const shown = list.filter(m => matches(m, q))
  return (
    <div className="flex min-w-0 flex-col">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title="Critters"
          icon={PawPrint}
          acts={modeActs<View>(view, setView, [
            ['list', <List key="list" className="size-3.5" />, 'List'],
            ['gallery', <LayoutGrid key="gallery" className="size-3.5" />, 'Gallery'],
          ])}
        />
      </div>
      {view === 'gallery' ? (
        <div className={clsx(panel && 'px-3')}>
          <div className="card mb-3 overflow-hidden">
            <MemberSearch q={q} onQ={setQ} list={list} />
          </div>
          <CrittersGallery members={shown} />
          {shown.length === 0 && <div className="py-3 text-[12.5px] text-faint">Nobody matches.</div>}
        </div>
      ) : (
        <div className={clsx(!panel && 'card overflow-hidden')}>
          <TeamList members={list} q={q} onQ={setQ} />
        </div>
      )}
    </div>
  )
}

// A member's page, or the own page of a panel the member holds.
export function Team({ role, part }: { role: string; part?: string }) {
  useBoard()
  const panels = memberOf(role)?.panels
  if (part === 'security' && panels?.includes('security')) return <SecurityChecks />
  return (
    <Suspense fallback={<Skeleton />}>
      <MemberPage role={role} part={part} />
    </Suspense>
  )
}
