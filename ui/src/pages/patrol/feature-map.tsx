import clsx from 'clsx'
import {
  Activity,
  Blocks,
  Boxes,
  Bug,
  Compass,
  Container,
  Cpu,
  Database,
  FileDiff,
  FileText,
  FolderGit2,
  Gauge,
  GitMerge,
  Hand,
  HardHat,
  KeyRound,
  Laptop,
  LayoutDashboard,
  MessageSquareText,
  Network,
  Package,
  PanelsTopLeft,
  Pause,
  Pin,
  PowerOff,
  Puzzle,
  Rocket,
  ScanEye,
  ScrollText,
  Search,
  Send,
  ShieldCheck,
  Ship,
  Smartphone,
  Sparkles,
  Terminal,
  Ticket,
  Users,
  Wifi,
  X,
  type LucideIcon,
} from 'lucide-react'
import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { jobDown } from '../../lib/board'
import { memberOf } from '../../lib/roster'
import { href, usePanel } from '../../lib/route'
import { Critter } from '../../scene/critter'
import { RowAge } from '../../ui/marks'
import { Empty } from '../../ui/section'
import { ToneText } from '../../rows/parts'
import { checkTone, downWord, featureTone, featureWord, holderOf } from './checks'
import { ENGINE_ROUTE } from './feature-pages'
import { featureTree } from './features'

import type { PowerUnit } from '../../api/docker'
import type { Icon } from '../../api/icon'
import type { CheckRow, FeatureRow } from '../../api/web'
import type { Board, Job, Tone } from '../../lib/types'

// The main features, listed first and wrapped in gold.
const MAIN_FEATURES = ['app', 'page']

// The lucide icon of each Icon name; tsc refuses a missing or extra one. An unknown name at run time draws Blocks.
const FEATURE_ICON_SET: Record<Icon, LucideIcon> = {
  Activity,
  Boxes,
  Bug,
  Compass,
  Container,
  Cpu,
  Database,
  FileDiff,
  FileText,
  FolderGit2,
  Gauge,
  GitMerge,
  HardHat,
  KeyRound,
  Laptop,
  LayoutDashboard,
  MessageSquareText,
  Network,
  Package,
  PanelsTopLeft,
  Pin,
  Puzzle,
  Rocket,
  ScanEye,
  ScrollText,
  Send,
  ShieldCheck,
  Ship,
  Smartphone,
  Sparkles,
  Terminal,
  Ticket,
  Users,
  Wifi,
}

const ICON_BY_NAME: Record<string, LucideIcon> = FEATURE_ICON_SET

type Named = { icon?: string }

export const featureIcon = (f?: Named): LucideIcon =>
  (f?.icon && Object.hasOwn(ICON_BY_NAME, f.icon) ? ICON_BY_NAME[f.icon] : undefined) ?? Blocks

export function FeatureIcon({ f, className }: { f?: Named; className?: string }) {
  const name = f?.icon ?? ''
  const Glyph = (Object.hasOwn(ICON_BY_NAME, name) ? ICON_BY_NAME[name] : undefined) ?? Blocks
  return <Glyph className={className} />
}

type Crew = { lead?: string; expert?: string; team: string[] }

// Who works in a feature: its lead and its expert, drawn apart, and the roles of its team, as the board names them.
const featureCrew = (f: FeatureRow): Crew => ({ lead: f.lead, expert: f.expert, team: f.team ?? [] })

export type FeatureRole = 'lead' | 'expert' | 'team'

function rolesIn(c: Crew, role: string): FeatureRole[] {
  const roles: FeatureRole[] = []
  if (c.lead === role) roles.push('lead')
  if (c.expert === role) roles.push('expert')
  if (c.team.includes(role)) roles.push('team')
  return roles
}

// The features a member works in, each with its roles there: lead, expert, team, in that order.
export const memberFeatures = (role: string, features: FeatureRow[]): { f: FeatureRow; roles: FeatureRole[] }[] =>
  features.flatMap(f => {
    const roles = rolesIn(featureCrew(f), role)
    return roles.length ? [{ f, roles }] : []
  })

// The members of a feature, each once: lead, expert, then the team, with the roles each holds there.
export function featureMembers(f: FeatureRow): { role: string; roles: FeatureRole[] }[] {
  const c = featureCrew(f)
  const all = [c.lead, c.expert, ...c.team].filter((r): r is string => !!r)
  return [...new Set(all)].map(role => ({ role, roles: rolesIn(c, role) }))
}

export type Gate = { word: string; tone: Tone; tip: string }

function offTip(f: FeatureRow) {
  if (!f.new) return 'you turned it off'
  return (f.off_by === f.name ? 'it' : f.off_by) + ' is new and waits to be turned on'
}

function liveGate(f: FeatureRow, checks: CheckRow[]): Gate {
  if (f.off_by) return { word: 'off', tone: 'idle', tip: `off: ${offTip(f)}, its jobs stop` }
  if (f.live) return { word: 'live', tone: 'done', tip: 'live: its jobs run' }
  const word = downWord(f, checks)
  return { word, tone: 'fail', tip: word + ': its jobs stop' }
}

function readyGate(f: FeatureRow): Gate {
  if (f.off_by) return { word: 'no work', tone: 'idle', tip: `no work: ${offTip(f)}, it takes nothing new` }
  if (f.ready) return { word: 'ready', tone: 'done', tip: 'ready: takes new work' }
  if (f.asleep) return { word: 'asleep', tone: 'idle', tip: 'asleep: takes nothing new' }
  return { word: 'not ready', tone: 'fail', tip: 'not ready: takes nothing new' }
}

function powerGate(f: FeatureRow, u: PowerUnit): Gate {
  let word = u.managed && u.on ? 'auto' : 'by hand'
  if (u.switch) word = u.on ? 'on' : 'off'
  if (u.moving) return { word, tone: 'work', tip: 'power ' + word + ' · ' + u.moving }
  if (f.asleep) return { word, tone: 'idle', tip: 'power ' + word + ' · asleep' }
  return f.ready
    ? { word, tone: 'done', tip: 'power ' + word + ' · up' }
    : { word, tone: 'fail', tip: 'power ' + word + ' · down' }
}

// What gates a feature: live, ready and, with power, how patrol runs it.
function featureGates(f: FeatureRow, b: Board): Gate[] {
  const u = b.power?.units.find(x => x.name === f.name)
  return [liveGate(f, b.checks ?? []), readyGate(f), ...(u ? [powerGate(f, u)] : [])]
}

export function Gates({ f, b }: { f: FeatureRow; b: Board }) {
  return (
    <span className="flex items-center gap-2 text-10h text-faint">
      {featureGates(f, b).map(g => (
        <span key={g.word} title={g.tip} className="inline-flex items-center gap-1">
          <Pip tone={g.tone} />
          {g.word}
        </span>
      ))}
    </span>
  )
}

const featureChecks = (f: FeatureRow, b: Board): CheckRow[] => {
  const names = [...(f.live_checks ?? []), ...(f.ready_checks ?? [])]
  return (b.checks ?? []).filter(c => names.includes(c.name))
}

export const featureJobs = (f: FeatureRow, b: Board): Job[] =>
  [...b.jobs, ...(b.other_jobs ?? [])].filter(j => f.jobs?.includes(j.name))

export function jobTone(j: Job): Tone {
  if (jobDown(j)) return 'fail'
  if (j.state === 'running') return 'work'
  return j.paused ? 'idle' : 'done'
}

export const featureHref = (name: string) => href('patrol', 'feature', name)

function TeamFaces({ roles, size = 20 }: { roles: string[]; size?: number }) {
  return (
    <span className="flex items-center -space-x-1.5">
      {roles.map(r => {
        const m = memberOf(r)
        return (
          <span key={r} title={m?.nick ?? r} className="flex">
            <Critter kind={m?.kind ?? r} name={m?.name ?? r} mood="rest" size={size} />
          </span>
        )
      })}
    </span>
  )
}

function Pip({ tone }: { tone: Tone }) {
  return (
    <span
      className={clsx(
        't-' + tone,
        'block size-1.5 flex-none rounded-full bg-[var(--t)]',
        tone === 'work' && 'motion-safe:animate-pulse',
      )}
    />
  )
}

const PIPS_MOST = 5
const PIP_RANK: Partial<Record<Tone, number>> = { fail: 0, work: 1 }
const pipRank = (t: Tone) => PIP_RANK[t] ?? 2

// A row of tiny marks, one per check or job, toned by its state; past `most` the worst stay and `+N` counts the rest.
function Pips({ label, tones, most = PIPS_MOST }: { label: string; tones: Tone[]; most?: number }) {
  if (!tones.length) return null
  const shown = tones
    .map((t, i) => ({ t, i }))
    .sort((a, b) => pipRank(a.t) - pipRank(b.t) || a.i - b.i)
    .slice(0, most)
  return (
    <span className="inline-flex flex-none items-center gap-1 text-10 text-faint">
      {label}
      <span className="flex gap-0.5">
        {shown.map(({ t, i }) => (
          <Pip key={i} tone={t} />
        ))}
      </span>
      {tones.length > shown.length && '+' + (tones.length - shown.length)}
    </span>
  )
}

function featureMark(f: FeatureRow): 'main' | 'core' | 'provider' | 'custom' | undefined {
  if (MAIN_FEATURES.includes(f.name)) return 'main'
  return f.class === 'core' || f.class === 'provider' || f.class === 'custom' ? f.class : undefined
}

// The tone of an icon: the state's when off, else gold for a main feature, white for a core one.
function inkOf(f: FeatureRow, main: boolean, mark?: string): string {
  if (!f.ready) return 'text-[var(--t)]'
  if (main) return 'text-gold'
  return mark === 'core' ? 'text-fg' : 'text-mute'
}

function FeatureCard({ f, b }: { f: FeatureRow; b: Board }) {
  const tone = featureTone(f)
  const checks = featureChecks(f, b)
  const jobs = featureJobs(f, b)
  const crew = featureCrew(f)
  const why = holderOf(f, b.checks ?? [])
  const shown = crew.team.slice(0, 3)
  const main = MAIN_FEATURES.includes(f.name)
  const mark = featureMark(f)
  return (
    <a
      data-list-row
      href={featureHref(f.name)}
      title={f.what}
      data-main={main || undefined}
      data-class={mark}
      className={clsx(
        't-' + tone,
        'relative flex min-w-0 flex-col gap-1.5 rounded-xl border bg-raised p-2.5 hover:bg-hover',
        f.ready ? 'border-line' : 'border-[color-mix(in_oklab,var(--t)_45%,transparent)]',
      )}
    >
      <span className="flex min-w-0 items-center gap-2">
        <FeatureIcon f={f} className={clsx('size-4 flex-none', inkOf(f, main, mark))} />
        <span
          className={clsx(
            'min-w-0 flex-1 truncate text-body',
            main ? 'text-gold' : 'text-fg',
            main || mark === 'core' ? 'font-semibold' : 'font-medium',
            mark === 'custom' && 'italic',
          )}
        >
          {f.name}
        </span>
        {crew.expert && crew.expert === crew.lead ? (
          <span title={'lead · expert · ' + (memberOf(crew.lead)?.nick ?? crew.lead)} className="flex">
            <TeamFaces roles={[crew.lead]} size={22} />
          </span>
        ) : (
          <>
            {crew.expert && (
              <span title={'expert · ' + (memberOf(crew.expert)?.nick ?? crew.expert)} className="flex">
                <TeamFaces roles={[crew.expert]} size={22} />
              </span>
            )}
            {crew.lead && (
              <span title={'lead · ' + (memberOf(crew.lead)?.nick ?? crew.lead)} className="flex">
                <TeamFaces roles={[crew.lead]} size={22} />
              </span>
            )}
          </>
        )}
      </span>
      <span className="truncate text-time text-mute tabular-nums">
        <ToneText tone={f.ready ? undefined : tone}>{featureWord(f, b.checks ?? [])}</ToneText>
        {mark === 'provider' && f.role && <span className="text-faint"> · {f.role}</span>}
        {f.since ? ' · ' : ''}
        <RowAge ts={f.since} className="text-faint" />
        {why && <span className="text-faint"> · {why}</span>}
      </span>
      <Gates f={f} b={b} />
      <span className="flex min-h-4 min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
        <Pips label="checks" tones={checks.map(checkTone)} />
        <Pips label="jobs" tones={jobs.map(jobTone)} />
        {shown.length > 0 && (
          <span className="ml-auto flex flex-none items-center gap-1 text-10 text-faint">
            <TeamFaces roles={shown} size={14} />
            {crew.team.length > shown.length && '+' + (crew.team.length - shown.length)}
          </span>
        )}
      </span>
    </a>
  )
}

const mainFirst = (rows: FeatureRow[]) => MAIN_FEATURES.flatMap(n => rows.filter(f => f.name === n))

// A query is in the feature's name, what, state word, or the nick or role of its lead or expert; an empty one matches all.
export function featureMatches(f: FeatureRow, b: Board, q: string): boolean {
  const needle = q.trim().toLowerCase()
  if (!needle) return true
  const crew = [f.lead, f.expert].flatMap(r => (r ? [r, memberOf(r)?.nick ?? ''] : []))
  return [f.name, f.what, featureWord(f, b.checks ?? []), ...crew].join(' ').toLowerCase().includes(needle)
}

// The main features, then the off ones, then the cascade's order.
export const cardOrder = (features: FeatureRow[]) => {
  const rows = featureTree(features).map(x => x.f)
  const rest = rows.filter(f => !MAIN_FEATURES.includes(f.name))
  return [...mainFirst(rows), ...rest.filter(f => !f.ready), ...rest.filter(f => f.ready)]
}

export function FeatureCards({ b, q = '' }: { b: Board; q?: string }) {
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-1.5 p-2">
      {cardOrder(b.features ?? [])
        .filter(f => featureMatches(f, b, q))
        .map(f => (
          <FeatureCard key={f.name} f={f} b={b} />
        ))}
    </div>
  )
}

const PICKS_MOST = 4

const isFailed = (f: FeatureRow) => !f.ready && !f.asleep && !f.off_by

// A held feature is red here, on the scheme and on the desk, though featureTone is idle for it.
export const markTone = (f: FeatureRow): Tone => (isFailed(f) ? 'fail' : featureTone(f))

function FeaturePick({ f, checks }: { f: FeatureRow; checks: CheckRow[] }) {
  const main = MAIN_FEATURES.includes(f.name)
  return (
    <a
      href={featureHref(f.name)}
      title={f.what}
      className={clsx(
        't-' + markTone(f),
        'flex min-w-0 items-center gap-2 rounded-lg border bg-raised px-2.5 hover:bg-hover',
        f.ready ? 'border-line' : 'border-[color-mix(in_oklab,var(--t)_45%,transparent)]',
      )}
    >
      <FeatureIcon f={f} className={clsx('size-4 flex-none', inkOf(f, main, featureMark(f)))} />
      <span className="min-w-0 leading-tight">
        <span className={clsx('block truncate text-title font-medium', main ? 'text-gold' : 'text-fg')}>{f.name}</span>
        <span className={clsx('block truncate text-time', f.ready ? 'text-mute' : 'text-[var(--t)]')}>
          {featureWord(f, checks)}
        </span>
      </span>
    </a>
  )
}

// A search by name over at most four feature tiles; the link below counts the rest.
export function FeaturePicks({ b }: { b: Board }): ReactNode {
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const found = cardOrder(b.features ?? []).filter(f => f.name.toLowerCase().includes(needle))
  const more = found.length - PICKS_MOST
  return (
    <>
      <div className="border-t border-line px-2 py-1.5">
        <label className="flex h-7 items-center gap-2 rounded-md border border-line bg-bg px-2 focus-within:border-accent/60">
          <Search className="size-3.5 flex-none text-faint" aria-hidden />
          <input
            value={q}
            onChange={e => setQ(e.target.value)}
            aria-label="Search features"
            data-page-search
            placeholder="Find a feature"
            className="min-w-0 flex-1 bg-transparent text-12 outline-none placeholder:text-faint"
          />
        </label>
      </div>
      <div className="@container px-2">
        <div className="grid min-h-[6.375rem] auto-rows-[3rem] grid-cols-2 content-start gap-1.5 @2xl:min-h-[3rem] @2xl:grid-cols-4">
          {found.slice(0, PICKS_MOST).map(f => (
            <FeaturePick key={f.name} f={f} checks={b.checks ?? []} />
          ))}
          {found.length === 0 && (
            <div className="col-span-full">
              <Empty compact>Nothing matches.</Empty>
            </div>
          )}
        </div>
      </div>
      <a
        href={href(...ENGINE_ROUTE)}
        className="block w-fit px-2 py-1.5 text-12 text-accent tabular-nums hover:underline"
      >
        {more > 0 ? `See all +${more} →` : 'See all →'}
      </a>
    </>
  )
}

export type Link = {
  from: string
  to: string
  tone?: Tone
  asleep?: boolean
  kind?: 'parent'
  role?: string
  added?: boolean
}

// A feature's parent is its `parent` field, else the feature named before the slash of `parent/NAME`, when that exists.
function parentOf(name: string, features: FeatureRow[]): string | undefined {
  const own = features.find(f => f.name === name)?.parent
  if (own && own !== name && features.some(f => f.name === own)) return own
  const i = name.indexOf('/')
  if (i < 0) return undefined
  const parent = name.slice(0, i)
  return features.some(f => f.name === parent) ? parent : undefined
}

// The top of a feature's parent chain; a feature with no parent is its own.
export function rootOf(name: string, features: FeatureRow[]): string {
  let cur = name
  for (let p = parentOf(cur, features), n = 0; p && n < features.length; p = parentOf(cur, features), n++) cur = p
  return cur
}

// A link takes the state of its source, the need.
const sourceState = (f?: FeatureRow): Pick<Link, 'tone' | 'asleep'> => {
  if (!f || f.ready) return {}
  return f.asleep || f.off_by ? { tone: 'idle', asleep: true } : { tone: 'fail' }
}

// The needs among known features without those a longer path already implies (a need through a role or added by the
// site stays), then a parent link per sub-feature.
export function schemeLinks(features: FeatureRow[]): Link[] {
  const byName = new Map(features.map(f => [f.name, f]))
  const needsOf = (name: string) => {
    const parent = parentOf(name, features)
    return [...new Set((byName.get(name)?.needs ?? []).filter(n => byName.has(n) && n !== parent))]
  }
  const stepsOf = (name: string) => {
    const parent = parentOf(name, features)
    return parent ? [...needsOf(name), parent] : needsOf(name)
  }
  const reaches = (from: string, target: string): boolean => {
    const seen = new Set<string>()
    const stack = [from]
    for (let cur = stack.pop(); cur !== undefined; cur = stack.pop()) {
      if (cur === target) return true
      if (seen.has(cur)) continue
      seen.add(cur)
      stack.push(...stepsOf(cur))
    }
    return false
  }
  const needs = features.flatMap(f => {
    const own = needsOf(f.name)
    return own
      .filter(n => !own.some(m => m !== n && reaches(m, n)) || f.need_roles?.[n] || f.needs_added?.includes(n))
      .map(n => ({
        from: n,
        to: f.name,
        ...sourceState(byName.get(n)),
        ...(f.need_roles?.[n] ? { role: f.need_roles[n] } : {}),
        ...(f.needs_added?.includes(n) ? { added: true } : {}),
      }))
  })
  const parents = features.flatMap(f => {
    const parent = parentOf(f.name, features)
    return parent ? [{ from: parent, to: f.name, kind: 'parent' as const, ...sourceState(byName.get(parent)) }] : []
  })
  return [...needs, ...parents]
}

// Every link above `name` up to the roots, and every link below it down to the last dependant.
export function chainOf(links: Link[], name: string): { up: Link[]; down: Link[] } {
  const walk = (near: 'from' | 'to', far: 'from' | 'to') => {
    const found: Link[] = []
    const seen = new Set([name])
    const stack = [name]
    for (let cur = stack.pop(); cur !== undefined; cur = stack.pop()) {
      for (const l of links) {
        if (l[near] !== cur) continue
        found.push(l)
        if (seen.has(l[far])) continue
        seen.add(l[far])
        stack.push(l[far])
      }
    }
    return found
  }
  return { up: walk('to', 'from'), down: walk('from', 'to') }
}

type Chain = 'up' | 'down'

// The traces of a lit chain, each with its direction, in paint order: down, then up, the red ones last. A parent link
// takes every sibling tie between the parent and the child, so the line has no gap.
function litTraces(traces: Trace[], placed: Placed[], chain: { up: Link[]; down: Link[] }) {
  const at = new Map(placed.map(p => [p.name, p]))
  const covers = (l: Link, t: Trace) => {
    if (l.kind !== t.kind || l.from !== t.from) return false
    if (l.kind !== 'parent' || l.to === t.to) return l.to === t.to
    const a = at.get(l.from)
    const z = at.get(l.to)
    if (!a || !z || at.get(t.to)?.row !== z.row) return false
    return t.points[0][0] >= Math.min(a.x, z.x) && t.points[1][0] <= Math.max(a.x + a.w, z.x + z.w)
  }
  const rank = (x: { t: Trace; way: Chain }) => {
    if (x.way === 'down') return 0
    return x.t.tone === 'fail' ? 2 : 1
  }
  const wayOf = (t: Trace): Chain | undefined => {
    if (chain.up.some(l => covers(l, t))) return 'up'
    return chain.down.some(l => covers(l, t)) ? 'down' : undefined
  }
  return traces
    .flatMap(t => {
      const way = wayOf(t)
      return way ? [{ t, way }] : []
    })
    .sort((a, b) => rank(a) - rank(b))
}

const spread = (rows: FeatureRow[][]) => {
  const pos = new Map<string, number>()
  const rowOf = new Map<string, number>()
  rows.forEach((row, r) =>
    row.forEach((f, i) => {
      pos.set(f.name, (i + 0.5) / row.length)
      rowOf.set(f.name, r)
    }),
  )
  return { pos, rowOf }
}

// Pairs of links between the same two rows whose ends swap order.
export function crossings(rows: FeatureRow[][], links: Link[]): number {
  const { pos, rowOf } = spread(rows)
  const own = links.filter(l => l.kind !== 'parent' && pos.has(l.from) && pos.has(l.to))
  let n = 0
  for (let i = 0; i < own.length; i++) {
    for (let j = i + 1; j < own.length; j++) {
      const a = own[i]
      const z = own[j]
      if (rowOf.get(a.from) !== rowOf.get(z.from) || rowOf.get(a.to) !== rowOf.get(z.to)) continue
      const d = ((pos.get(a.from) ?? 0) - (pos.get(z.from) ?? 0)) * ((pos.get(a.to) ?? 0) - (pos.get(z.to) ?? 0))
      if (d < 0) n++
    }
  }
  return n
}

// A tree in order: the parent, then each child followed by its own sub-features, children by `k`.
function inTree(group: FeatureRow[], top: string, all: FeatureRow[], k: (f: FeatureRow) => number): FeatureRow[] {
  const walk = (f: FeatureRow): FeatureRow[] => [
    f,
    ...group
      .filter(c => c.name !== f.name && parentOf(c.name, all) === f.name)
      .sort((a, b) => k(a) - k(b))
      .flatMap(walk),
  ]
  const head = group.find(f => f.name === top)
  return head ? walk(head) : group
}

// Barycenter sweeps down and up: a node (a parent with its sub-features as one group) goes to its linked nodes' mean place.
export function orderRows(rows: FeatureRow[][], links: Link[], sweeps = 4): FeatureRow[][] {
  const cur = rows.map(r => [...r])
  const all = rows.flat()
  const needs = links.filter(l => l.kind !== 'parent')
  const sweep = (down: boolean) => {
    const { pos } = spread(cur)
    const order = cur.map((_, i) => i)
    if (!down) order.reverse()
    for (const r of order) {
      const row = cur[r]
      const key = new Map<string, number>()
      for (const f of row) {
        const near = needs
          .filter(l => (down ? l.to : l.from) === f.name)
          .map(l => pos.get(down ? l.from : l.to))
          .filter((p): p is number => p !== undefined)
        key.set(f.name, near.length ? near.reduce((s, p) => s + p, 0) / near.length : (pos.get(f.name) ?? 0))
      }
      const k = (f: FeatureRow) => key.get(f.name) ?? 0
      const inRow = new Set(row.map(f => f.name))
      const head = (f: FeatureRow) => {
        const top = rootOf(f.name, all)
        return inRow.has(top) ? top : f.name
      }
      const groups = new Map<string, FeatureRow[]>()
      for (const f of row) groups.set(head(f), [...(groups.get(head(f)) ?? []), f])
      const mean = (g: FeatureRow[]) => g.reduce((s, f) => s + k(f), 0) / g.length
      cur[r] = [...groups.entries()]
        .map(([name, g]) => ({ m: mean(g), g: inTree(g, name, all, k) }))
        .sort((a, b) => a.m - b.m)
        .flatMap(x => x.g)
      cur[r].forEach((f, i) => pos.set(f.name, (i + 0.5) / cur[r].length))
    }
  }
  for (let i = 0; i < sweeps; i++) {
    sweep(true)
    sweep(false)
  }
  return cur
}

// Each tree's row: one below the lowest need of any member, so every link runs downward; a sub-feature stands in its
// parent's tree.
export function layers(features: FeatureRow[]): FeatureRow[][] {
  const byName = new Map(features.map(f => [f.name, f]))
  const top = new Map(features.map(f => [f.name, rootOf(f.name, features)]))
  const depth = new Map<string, number>()
  const walk = (root: string, path: string[]): number => {
    const known = depth.get(root)
    if (known !== undefined) return known
    const needs = features
      .filter(f => top.get(f.name) === root)
      .flatMap(f => f.needs ?? [])
      .filter(n => byName.has(n))
      .map(n => top.get(n) ?? n)
      .filter(n => n !== root && !path.includes(n))
    const d = Math.max(-1, ...needs.map(n => walk(n, [...path, root]))) + 1
    depth.set(root, d)
    return d
  }
  features.forEach(f => walk(top.get(f.name) ?? f.name, []))
  const rows: FeatureRow[][] = []
  for (const f of features) (rows[depth.get(top.get(f.name) ?? f.name) ?? 0] ??= []).push(f)
  return rows.filter(Boolean)
}

type SchemeProps = {
  b: Board
  icons?: boolean
  q?: string
  row?: (f: FeatureRow) => { 'data-desk-row': string; 'aria-current'?: true } | undefined // a node as a desk's row
  picked?: string // what the readout shows while nothing is lit
}

// The room a desk's scheme keeps on both sides of the board.
const INSET = 12

// The cascade as icons, one row per depth, each tied to the features it needs; `q` dims the ones it does not match.
export function FeatureScheme({ b, icons, q = '', row, picked }: SchemeProps) {
  const features = b.features ?? []
  const links = schemeLinks(features)
  const [lit, setLit] = useState<string | null>(null)
  const panel = usePanel()
  const iconsOnly = icons ?? panel
  const chain = lit ? chainOf(links, lit) : { up: [], down: [] }
  const linked = new Set([...chain.up, ...chain.down].flatMap(l => [l.from, l.to]))
  const box = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(FALLBACK_WIDTH)
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const read = () => setWidth(el.clientWidth || FALLBACK_WIDTH)
    read()
    const ro = new ResizeObserver(read)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const inset = row ? INSET : 0
  const { placed, traces, boxes, height } = useMemo(() => {
    const fs = b.features ?? []
    const ls = schemeLinks(fs)
    const pl = placeChips(orderRows(layers(fs), ls), width - 2 * inset, ls, { icons: iconsOnly }).map(p => ({
      ...p,
      x: p.x + inset,
    }))
    const tr = routeTraces(pl, ls)
    const fr = frames(pl, fs)
    const bottom = Math.max(0, ...pl.map(p => p.y + p.h), ...tr.flatMap(t => t.points.map(p => p[1])))
    return { placed: pl, traces: tr, boxes: fr, height: bottom + BOARD_PAD }
  }, [b.features, width, iconsOnly, inset])
  const byName = new Map(features.map(f => [f.name, f]))
  const read = lit ?? picked
  return (
    <div className="flex flex-col gap-2 px-2 py-3">
      <SchemeReadout f={read ? byName.get(read) : undefined} b={b} />
      <div ref={box} className="scheme-board relative" style={{ height }}>
        {boxes.map(fr => (
          <span
            key={fr.parent}
            data-frame={fr.parent}
            data-lit={(lit !== null && fr.members.includes(lit)) || undefined}
            aria-hidden
            className="pointer-events-none absolute rounded-lg border border-line data-[lit]:border-accent data-[lit]:shadow-[0_0_8px_var(--accent)]"
            style={{ left: fr.x, top: fr.y, width: fr.w, height: fr.h }}
          />
        ))}
        <svg className="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden>
          {traces
            .filter(t => t.kind === 'parent')
            .map(t => (
              <g key={'tie:' + t.from + '>' + t.to} data-tie={t.from + '>' + t.to} className="fill-faint stroke-faint">
                <path d={pathOf(t)} className="fill-none" strokeWidth={1.5} />
                <polygon points={arrowOf(t)} />
              </g>
            ))}
          {litTraces(traces, placed, chain).map(({ t, way }) => {
            const [sx, sy] = t.points[0]
            const [ex, ey] = t.points[t.points.length - 1]
            return (
              <g key={t.from + '>' + t.to}>
                <path
                  d={pathOf(t)}
                  data-chain={way}
                  data-link={t.from + '>' + t.to}
                  className={clsx('fill-none', litPaint(t, way, 'stroke'))}
                  data-kind={t.kind}
                  data-added={t.added || undefined}
                  strokeWidth={2}
                  strokeDasharray={dashOf(t, way)}
                />
                {(t.kind === 'parent'
                  ? []
                  : [
                      [sx, sy],
                      [ex, ey],
                    ]
                ).map(([cx, cy], i) => (
                  <circle key={i} cx={cx} cy={cy} r={2.5} className={litPaint(t, way, 'fill')} />
                ))}
                {t.role && <RoleMark t={t} />}
              </g>
            )
          })}
        </svg>
        {placed.map(p => {
          const f = byName.get(p.name)
          return f ? (
            <SchemeNode
              key={p.name}
              f={f}
              at={p}
              lit={lit === p.name}
              dim={lit === null ? !featureMatches(f, b, q) : lit !== p.name && !linked.has(p.name)}
              onLight={setLit}
              icons={iconsOnly}
              row={row?.(f)}
            />
          ) : null
        })}
      </div>
    </div>
  )
}

export type Frame = { parent: string; members: string[]; x: number; y: number; w: number; h: number }

// A frame around each parent and its tree when the tree stands whole on one row; a nested tree's frame sits inside
// its parent's, and a tree split over rows has none.
export function frames(placed: Placed[], features: FeatureRow[]): Frame[] {
  const at = new Map(placed.map(p => [p.name, p]))
  const subs = (name: string): string[] =>
    features.filter(f => parentOf(f.name, features) === name).flatMap(f => [f.name, ...subs(f.name)])
  const height = (name: string): number =>
    Math.max(0, ...features.filter(f => parentOf(f.name, features) === name).map(f => 1 + height(f.name)))
  return features.flatMap(f => {
    const members = [f.name, ...subs(f.name)]
    const boxes = members.map(n => at.get(n))
    const treeRows = new Set(
      features.filter(x => rootOf(x.name, features) === rootOf(f.name, features)).map(x => at.get(x.name)?.row),
    )
    if (members.length < 2 || treeRows.size > 1 || boxes.some(p => !p)) return []
    const pad = 2 + 2 * height(f.name)
    const ps = boxes.filter((p): p is Placed => !!p)
    const x = Math.min(...ps.map(p => p.x)) - pad
    const y = Math.min(...ps.map(p => p.y)) - pad
    const w = Math.max(...ps.map(p => p.x + p.w)) + pad - x
    const h = Math.max(...ps.map(p => p.y + p.h)) + pad - y
    return [{ parent: f.name, members, x, y, w, h }]
  })
}

const pathOf = (t: Trace) => t.points.map((p, i) => (i ? 'L' : 'M') + p[0] + ',' + p[1]).join(' ')

// A triangle on the end of a trace, pointing the way its last segment runs.
function arrowOf(t: Trace): string {
  const [x, y] = t.points[t.points.length - 1]
  const [px, py] = t.points[t.points.length - 2]
  const [dx, dy] = [Math.sign(x - px), Math.sign(y - py)]
  return [
    [x, y],
    [x - 6 * dx - 3 * dy, y - 6 * dy + 3 * dx],
    [x - 6 * dx + 3 * dy, y - 6 * dy - 3 * dx],
  ]
    .map(p => p.join(','))
    .join(' ')
}

// The role of a need, written over the longest horizontal run of its trace.
function RoleMark({ t }: { t: Trace }) {
  const runs = t.points.slice(1).map((p, i) => ({ a: t.points[i], z: p }))
  const best = runs
    .filter(r => r.a[1] === r.z[1])
    .sort((p, q) => Math.abs(q.z[0] - q.a[0]) - Math.abs(p.z[0] - p.a[0]))[0]
  if (!best) return null
  return (
    <text
      data-role-mark={t.role}
      x={(best.a[0] + best.z[0]) / 2}
      y={best.a[1] - 3}
      textAnchor="middle"
      fontSize={9}
      className="fill-fg"
      stroke="var(--panel)"
      strokeWidth={3}
      paintOrder="stroke"
    >
      {t.role}
    </text>
  )
}

const CHAIN_PAINT = {
  stroke: { up: 'stroke-[var(--t)]', down: 'stroke-accent' },
  fill: { up: 'fill-[var(--t)]', down: 'fill-accent' },
}
const litPaint = (t: Trace, way: Chain, paint: 'stroke' | 'fill') =>
  clsx(way === 'up' && 't-' + (t.tone ?? 'done'), CHAIN_PAINT[paint][way])
const dashOf = (t: Trace, way: Chain) => {
  if (t.added) return '6 3'
  return way === 'up' && t.asleep ? '1 3' : undefined
}

export type Placed = { name: string; x: number; y: number; row: number; w: number; h: number }
export type Trace = {
  from: string
  to: string
  tone?: Tone
  asleep?: boolean
  kind?: 'parent'
  role?: string
  added?: boolean
  points: [number, number][]
}

const ICON_W = 44
const ICON_H = 44
const ICON_PER = 4
export const ICON_GAP = 22
const CHIP_H = 58
const CHIP_W = 76
const CHIP_W_WIDE = 96
const WIDE_FROM = 720
const MARGIN = 32
const MIN_GAP = 12
// The gap under a row: one lane in its middle, a dot interval (14px) of the board from the chips above and below.
const CLEAR = 14
const CHANNEL = 2 * CLEAR
const CORRIDOR_PITCH = 5
const BOARD_PAD = 10
const FALLBACK_WIDTH = 640

// The channels (gaps under rows) a link runs in: its source row's and, when far, the one above its target.
function channelsOf(a: number, b: number): number[] {
  if (b > a) return b - 1 === a ? [a] : [a, b - 1]
  return a === b ? [a] : [a, b]
}

// Each ordered row is packed into sub-rows that fit the width less the side margins; a chip sits free in its
// sub-row near the mean of its linked chips above, and every gap under a row is CHANNEL tall.
export function placeChips(
  rows: FeatureRow[][],
  width: number,
  links: Link[] = [],
  opts: { icons?: boolean } = {},
): Placed[] {
  const icons = !!opts.icons
  const named = width >= WIDE_FROM ? CHIP_W_WIDE : CHIP_W
  const w = icons ? ICON_W : named
  const h = icons ? ICON_H : CHIP_H
  const gap = icons ? ICON_GAP : MIN_GAP
  const fit = Math.max(1, Math.floor((width - 2 * MARGIN + gap) / (w + gap)))
  const per = icons ? Math.min(ICON_PER, fit) : fit
  const subs: string[][] = []
  const all = rows.flat()
  for (const row of rows) {
    const size = Math.ceil(row.length / Math.ceil(row.length / per))
    const groups: string[][] = []
    for (const f of row) {
      const last = groups[groups.length - 1]
      if (parentOf(f.name, all) && last && rootOf(last[0], all) === rootOf(f.name, all)) last.push(f.name)
      else groups.push([f.name])
    }
    let line: string[] = []
    for (const g of groups) {
      if (line.length && line.length + g.length > Math.max(size, Math.min(g.length, per))) {
        subs.push(line)
        line = []
      }
      line.push(...g)
      while (line.length > per) subs.push(line.splice(0, per))
    }
    if (line.length) subs.push(line)
  }
  const rowOf = new Map<string, number>()
  subs.forEach((s, r) => s.forEach(n => rowOf.set(n, r)))
  const near = new Map<string, string[]>()
  for (const l of links.filter(x => x.kind !== 'parent')) {
    const a = rowOf.get(l.from)
    const b = rowOf.get(l.to)
    if (a === undefined || b === undefined) continue
    near.set(l.from, [...(near.get(l.from) ?? []), l.to])
    near.set(l.to, [...(near.get(l.to) ?? []), l.from])
  }
  const centre = new Map<string, number>()
  const avail = width - 2 * MARGIN
  const out: Placed[] = []
  let y = BOARD_PAD
  subs.forEach((names, r) => {
    const xs = names.map((n, i) => {
      const c = (near.get(n) ?? []).map(m => centre.get(m)).filter((v): v is number => v !== undefined)
      const mid = c.length ? c.reduce((s, v) => s + v, 0) / c.length : MARGIN + ((i + 0.5) * avail) / names.length
      return mid - w / 2
    })
    for (let i = 0; i < xs.length; i++) xs[i] = Math.max(xs[i], MARGIN, i ? xs[i - 1] + w + gap : 0)
    for (let i = xs.length - 1; i >= 0; i--) {
      xs[i] = Math.min(xs[i], i < xs.length - 1 ? xs[i + 1] - w - gap : width - MARGIN - w)
    }
    names.forEach((name, i) => {
      out.push({ name, x: xs[i], y, row: r, w, h })
      centre.set(name, xs[i] + w / 2)
    })
    y += h + CHANNEL
  })
  return out
}

type Pin = { t: number; chip: Placed; face: 'top' | 'bottom'; key: number; x: number }

// Orthogonal traces: source bottom, the lane in the middle of the channel under its row, target top; a far link rides
// a corridor CLEAR outside the chips at its own x, and a link that does not go down enters the target bottom. A tree
// drawn in one frame has no parent trace; the pairs of a tree split over rows have one each, with an arrow.
export function routeTraces(placed: Placed[], allLinks: Link[]): Trace[] {
  const byName = new Map(placed.map(p => [p.name, p]))
  const ties = allLinks.filter(l => l.kind === 'parent' && splitTree(l, allLinks, byName))
  const links = [
    ...allLinks.filter(l => l.kind !== 'parent'),
    ...ties.filter(l => byName.get(l.from)?.row !== byName.get(l.to)?.row),
  ]
  return [...routeNeeds(placed, links, byName), ...parentTraces(placed, ties)]
}

// Whether the tree a parent link belongs to stands on more than one row.
function splitTree(link: Link, links: Link[], byName: Map<string, Placed>): boolean {
  const up = new Map(links.filter(l => l.kind === 'parent').map(l => [l.to, l.from]))
  const top = (n: string) => {
    let cur = n
    for (let p = up.get(cur); p && p !== n; p = up.get(cur)) cur = p
    return cur
  }
  const root = top(link.to)
  const rows = new Set([...up.keys(), root].filter(n => top(n) === root).map(n => byName.get(n)?.row))
  return rows.size > 1
}

// A parent link of one row is a short line between side-by-side chips, from the neighbour nearer the parent.
function parentTraces(placed: Placed[], links: Link[]): Trace[] {
  const byName = new Map(placed.map(p => [p.name, p]))
  return links.flatMap(l => {
    const a = byName.get(l.from)
    const z = byName.get(l.to)
    if (!a || !z || a.row !== z.row) return []
    const between = placed.filter(
      p => p.row === z.row && p.name !== z.name && Math.min(a.x, z.x) <= p.x && p.x <= Math.max(a.x, z.x),
    )
    const from = between.sort((p, q) => Math.abs(p.x - z.x) - Math.abs(q.x - z.x))[0] ?? a
    const [left, right] = from.x < z.x ? [from, z] : [z, from]
    const y = z.y + z.h / 2
    const points: [number, number][] =
      from.x < z.x
        ? [
            [left.x + left.w, y],
            [right.x, y],
          ]
        : [
            [right.x, y],
            [left.x + left.w, y],
          ]
    return [{ from: l.from, to: l.to, tone: l.tone, asleep: l.asleep, kind: 'parent' as const, points }]
  })
}

function routeNeeds(placed: Placed[], links: Link[], byName: Map<string, Placed>): Trace[] {
  const rowBottom = new Map(placed.map(p => [p.row, p.y + p.h]))
  const ts = links.flatMap(l => {
    const s = byName.get(l.from)
    const d = byName.get(l.to)
    return s && d ? [{ link: l, s, d, far: d.row > s.row + 1 || d.row < s.row, cx: 0 }] : []
  })
  if (!ts.length) return []
  const left = Math.min(...placed.map(p => p.x))
  const right = Math.max(...placed.map(p => p.x + p.w))
  const centre = (p: Placed) => p.x + p.w / 2
  for (const toLeft of [true, false]) {
    const side = ts
      .filter(t => t.far && (centre(t.s) + centre(t.d)) / 2 < (left + right) / 2 === toLeft)
      .sort((a, b) => a.s.row - b.s.row || a.d.row - b.d.row)
    const pitch = side.length > 1 ? Math.min(CORRIDOR_PITCH, 16 / (side.length - 1)) : 0
    side.forEach((t, k) => (t.cx = toLeft ? left - CLEAR - k * pitch : right + CLEAR + k * pitch))
  }

  const pins: Pin[] = []
  const srcPin: Pin[] = []
  const dstPin: Pin[] = []
  ts.forEach((t, i) => {
    srcPin[i] = { t: i, chip: t.s, face: 'bottom', key: t.far ? t.cx : centre(t.d), x: 0 }
    dstPin[i] = { t: i, chip: t.d, face: t.d.row > t.s.row ? 'top' : 'bottom', key: t.far ? t.cx : centre(t.s), x: 0 }
    pins.push(srcPin[i], dstPin[i])
  })
  const faces = new Map<string, Pin[]>()
  for (const p of pins) faces.set(p.chip.name + p.face, [...(faces.get(p.chip.name + p.face) ?? []), p])
  for (const g of faces.values()) {
    g.sort((a, b) => a.key - b.key).forEach((p, j) => (p.x = p.chip.x + (p.chip.w * (j + 1)) / (g.length + 1)))
  }
  const byChannel = new Map<number, Pin[]>()
  for (const p of pins) {
    const c = p.face === 'bottom' ? p.chip.row : p.chip.row - 1
    byChannel.set(c, [...(byChannel.get(c) ?? []), p])
  }
  for (const g of byChannel.values()) {
    const done: Pin[] = []
    for (const p of g.sort((a, b) => a.chip.x - b.chip.x || a.key - b.key)) {
      const x0 = p.x
      for (const dx of [0, 3, -3, 6, -6, 9, -9]) {
        const x = x0 + dx
        if (x < p.chip.x + 3 || x > p.chip.x + p.chip.w - 3) continue
        if (done.some(q => q.t !== p.t && Math.abs(q.x - x) < 2)) continue
        p.x = x
        break
      }
      done.push(p)
    }
  }

  const laneY = (row: number) => (rowBottom.get(row) ?? 0) + CLEAR

  return ts.map((t, i) => {
    const sx = srcPin[i].x
    const dx = dstPin[i].x
    const sy = t.s.y + t.s.h
    const ty = dstPin[i].face === 'top' ? t.d.y : t.d.y + t.d.h
    const [c0, c1] = channelsOf(t.s.row, t.d.row)
    const y0 = laneY(c0)
    const y1 = laneY(c1 ?? c0)
    const pts: [number, number][] = t.far
      ? [
          [sx, sy],
          [sx, y0],
          [t.cx, y0],
          [t.cx, y1],
          [dx, y1],
          [dx, ty],
        ]
      : [
          [sx, sy],
          [sx, y0],
          [dx, y0],
          [dx, ty],
        ]
    const points = pts.filter((p, k) => !k || p[0] !== pts[k - 1][0] || p[1] !== pts[k - 1][1])
    const { from, to, tone, asleep, kind, role, added } = t.link
    return { from, to, tone, asleep, kind, role, added, points }
  })
}

function CornerMark({ f, root }: { f: FeatureRow; root: boolean }) {
  if (root) {
    return (
      <span
        data-root-mark
        aria-hidden
        className="absolute -top-1.5 -right-1.5 flex size-3.5 items-center justify-center rounded-full bg-[var(--t)] text-10 leading-none font-bold text-bg ring-2 ring-panel"
      >
        !
      </span>
    )
  }
  if ((f.asleep || f.off_by) && !f.ready) {
    return (
      <span
        data-asleep={!f.off_by || undefined}
        data-off={!!f.off_by || undefined}
        title={readyGate(f).tip}
        className="absolute -top-1 -right-1 flex size-3.5 items-center justify-center rounded-full bg-raised text-[var(--t)] ring-2 ring-panel"
      >
        <PowerOff className="size-2.5" aria-hidden />
      </span>
    )
  }
  return (
    <span
      data-dot
      aria-hidden
      className="absolute -top-0.5 -right-0.5 size-2 rounded-full bg-[var(--t)] ring-2 ring-panel"
    />
  )
}

function SchemeNode({
  f,
  at,
  lit,
  dim,
  onLight,
  icons,
  row,
}: {
  f: FeatureRow
  at: Placed
  lit: boolean
  dim: boolean
  onLight: (name: string | null) => void
  icons: boolean
  row?: ReturnType<NonNullable<SchemeProps['row']>>
}) {
  const failed = isFailed(f)
  const own = [...(f.live_checks ?? []), ...(f.ready_checks ?? [])]
  const failedAs = f.holder && own.includes(f.holder) ? 'root' : 'cascade'
  const failure = failed ? failedAs : undefined
  const tone = markTone(f)
  const main = MAIN_FEATURES.includes(f.name)
  const mark = featureMark(f)
  const ink = inkOf(f, main, mark)
  return (
    <span className="absolute block" style={{ left: at.x, top: at.y, width: at.w, height: at.h }}>
      <a
        data-list-row
        href={featureHref(f.name)}
        aria-label={f.name}
        data-node={f.name}
        data-main={main || undefined}
        data-class={mark}
        data-lit={lit || undefined}
        data-failure={failure}
        data-row={at.row}
        onMouseEnter={() => onLight(f.name)}
        onMouseLeave={() => onLight(null)}
        onFocus={() => onLight(f.name)}
        onBlur={() => onLight(null)}
        className={clsx('group relative block size-full transition-opacity', dim && 'opacity-40')}
        {...row}
      >
        <span
          className={clsx(
            't-' + tone,
            'chip-body relative flex size-full flex-col items-center justify-center rounded-md border bg-raised px-1 group-hover:bg-hover',
            'group-aria-[current=true]:bg-accent/15 group-aria-[current=true]:outline-2 group-aria-[current=true]:outline-accent',
            lit && 'bg-hover shadow-[0_0_12px_var(--accent)] motion-safe:animate-[chip-pulse_1s_ease-in-out_infinite]',
            f.ready ? 'border-line' : 'border-[var(--t)]',
            failure === 'cascade' && 'border-dashed',
            !icons && 'gap-0.5',
            ink,
          )}
        >
          <FeatureIcon f={f} className={clsx('size-4 flex-none', failure === 'cascade' && 'opacity-45')} />
          {!icons && (
            <span
              className={clsx(
                'max-w-full truncate text-10h leading-tight',
                (main || mark === 'core') && 'font-semibold',
                mark === 'custom' && 'italic',
              )}
            >
              {f.name}
            </span>
          )}
          <CornerMark f={f} root={failure === 'root'} />
          <StateMarks f={f} failed={failed} />
        </span>
      </a>
    </span>
  )
}

// Held (live, not ready) and down (not live) differ in shape; a running feature has a second, pulsing dot; a feature
// that waits for a hand shows one only while it is not ready.
function StateMarks({ f, failed }: { f: FeatureRow; failed: boolean }) {
  return (
    <>
      {failed && (
        <span
          data-held={f.live || undefined}
          data-down={!f.live || undefined}
          aria-hidden
          className="absolute -right-1 -bottom-1 flex size-3.5 items-center justify-center rounded-full bg-raised text-[var(--t)] ring-2 ring-panel"
        >
          {f.live ? <Pause className="size-2.5" /> : <X className="size-2.5" />}
        </span>
      )}
      {!!f.now?.length && (
        <span
          data-now
          title={f.now.join(', ')}
          aria-hidden
          className="absolute -top-0.5 -left-0.5 size-2 rounded-full bg-accent ring-2 ring-panel motion-safe:animate-pulse"
        />
      )}
      {f.hand && !f.ready && <Hand data-hand aria-hidden className="absolute bottom-0.5 left-0.5 size-2.5 text-mute" />}
    </>
  )
}

// The line above the board, of constant height: the lit chip's text, else a summary of what is not ready.
function SchemeReadout({ f, b }: { f: FeatureRow | undefined; b: Board }) {
  const who = (role: string) => memberOf(role)?.nick ?? role
  let body: ReactNode
  if (f) {
    const kind = MAIN_FEATURES.includes(f.name) ? 'main' : (f.class ?? 'feature')
    const why = f.ready ? '' : holderOf(f, b.checks ?? [])
    body = (
      <>
        <span className="font-medium text-fg">{f.name}</span>
        <span className="text-faint">
          {' · '}
          {kind}
          {f.role ? ' · ' + f.role : ''}
          {' · '}
        </span>
        <ToneText tone={f.ready ? undefined : featureTone(f)}>{featureWord(f, b.checks ?? [])}</ToneText>
        {why && <span className="text-faint"> · {why}</span>}
        {f.what && <span className="text-fg"> · {f.what}</span>}
        {(f.lead || f.expert) && (
          <span className="text-faint">
            {' · '}
            {f.lead && 'lead · ' + who(f.lead)}
            {f.lead && f.expert ? ' · ' : ''}
            {f.expert && 'expert · ' + who(f.expert)}
          </span>
        )}
      </>
    )
  } else {
    const bad = (b.features ?? []).filter(x => !x.ready && !x.asleep && !x.off_by)
    const named = bad.map(x => {
      const why = holderOf(x, b.checks ?? [])
      return why ? `${x.name} (${why})` : x.name
    })
    body = bad.length ? (
      <>
        <ToneText tone="fail">{bad.length + ' not ready'}</ToneText>
        <span className="text-faint"> · {named.join(', ')}</span>
      </>
    ) : (
      <span className="text-faint">All features ready</span>
    )
  }
  return (
    <p data-readout={f?.name ?? 'summary'} className="line-clamp-2 h-8 px-0.5 text-time leading-4 text-mute">
      {body}
    </p>
  )
}
