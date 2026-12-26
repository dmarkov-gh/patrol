import { Fragment, useEffect, useState, type ReactNode } from 'react'
import clsx from 'clsx'
import { ArrowUpRight, ChevronRight, Power, RefreshCw, type LucideIcon } from 'lucide-react'

import { StateWaiting, WaitFeature } from '../../api/tracker'
import { useAnchorFlash } from '../../app/hooks'
import { sessionPage } from '../../crew/families'
import { getFeatureSessions, MAC_ONLY, phoneWhy } from '../../lib/api'
import { span } from '../../lib/cards'
import { fullPhone, onTailnet } from '../../lib/entry'
import { MAC_ANCHOR } from '../../lib/holders'
import { memberOf } from '../../lib/roster'
import { href, openKit, useAnchor, usePanel } from '../../lib/route'
import { setPersistent, useAvailable, useBoard, usePersistent } from '../../lib/store'
import { featureOf, TargetCard } from '../../features/prompts'
import { isBehind, PluginVersions } from '../../features/plugins'
import { Cmd, useAction } from '../../ui/cmd'
import { clockTime, Dot, fullDate, RowAge } from '../../ui/marks'
import { HeadChips, PageHead } from '../../ui/page-head'
import { Peek } from '../../ui/peek'
import { Empty } from '../../ui/section'
import { Switch } from '../../ui/switch'
import { TabStrip, type TabItem } from '../../ui/tab-strip'
import { ShowMore, useShown } from '../../ui/windowed-list'
import { ToneText } from '../../rows/parts'
import { Account } from '../areas/usage'
import { CheckLine, featureDoes, featureMeta, featureTone, featureWord, holderOf } from './checks'
import { checkAnchor, configAnchor } from './anchors'
import { KIT_PAGE } from '../../features/page'
import { NAV } from '../../app/nav'
import { ControlsTable } from '../../features/issues'
import { featureCatalog, PinCatalog, SidebarEntries, sidebarPins } from '../../features/pins'
import { MemberActions } from '../member-actions'
import { Face } from '../member-face'
import { runsByMember, type MemberRun } from '../team-data'
import { Cleanup } from './cleanup'
import { Load } from '../../features/machine'
import { Mac } from '../../features/os'
import { ConfirmLine, DesktopBlock, ForgetDevice, LANBlock, PushBlock, TailnetBlock } from '../../features/remote'
import { Disk, Tables } from '../../features/store'
import { DbBlocks } from '../../features/db'
import { PowerPanel } from '../../features/docker'
import { GarageWidget } from '../../features/errors'
import { ErrLine, EventRows, failure, useJournalPages, type JournalPages } from './feature-events'
import {
  FeatureIcon,
  featureHref,
  featureIcon,
  featureJobs,
  featureMembers,
  Gates,
  jobTone,
  memberFeatures,
  type FeatureRole,
} from './feature-map'
import {
  FEATURE_PAGES,
  featureLabel,
  INLINE_PAGES,
  memberHref,
  PAGE_LABELS,
  PAGE_META,
  pageRoute,
} from './feature-pages'
import { JobLine } from './jobs'
import { hasLocalPage, LocalPage } from './local-page'
import { partTo } from '../task/part-route'

import type { Event } from '../../api/journal'
import type { Member } from '../../api/roster'
import type { CheckRow, EndedRow, FeatureRow } from '../../api/web'
import type { Board, InstructionTarget, Job, Tone } from '../../lib/types'
import type { DeskAct } from '../../ui/desk'

export const jobAnchor = (name: string) => 'job-' + name.replace(/\W+/g, '-')

const WORD_TONE: Record<string, Tone> = { live: 'idle', off: 'fail', asleep: 'idle' }

export function Block({
  id,
  title,
  count,
  right,
  children,
}: {
  id?: string
  title: string
  count?: number
  right?: ReactNode
  children: ReactNode
}) {
  const panel = usePanel()
  return (
    <section
      id={id}
      data-sub-block={title}
      aria-label={title}
      className={clsx('flex min-w-0 flex-col', !panel && 'card overflow-hidden')}
    >
      <h2 className="border-b border-line px-3 pt-3 pb-1.5 text-label font-semibold tracking-wide text-mute uppercase">
        {title}
        {count !== undefined && <span className="ml-2 normal-case tabular-nums">{count}</span>}
        {right && <span className="float-right font-normal tracking-normal normal-case">{right}</span>}
      </h2>
      {children}
    </section>
  )
}

function FeatureChip({ f, role }: { f: FeatureRow; role?: string }) {
  return (
    <a
      href={featureHref(f.name)}
      className="inline-flex h-7 items-center gap-1.5 rounded-lg border border-line bg-raised px-2 text-12 hover:bg-hover"
    >
      <Dot tone={featureTone(f)} />
      <FeatureIcon f={f} className="size-3.5 text-mute" />
      {role ? `${role} (${f.name})` : f.name}
    </a>
  )
}

function Chips({
  label,
  rows,
  roles,
  added,
  owner,
}: {
  label: string
  rows: FeatureRow[]
  roles?: Record<string, string>
  added?: string[]
  owner?: string
}) {
  return (
    <div className="flex min-w-0 items-start gap-3 border-b border-line px-3 py-2 text-body last:border-b-0">
      <div className="w-20 flex-none pt-1 text-mute">{label}</div>
      <div className="flex min-w-0 flex-1 flex-wrap gap-1.5">
        {rows.map(f => (
          <span key={f.name} className="inline-flex items-center gap-1.5">
            <FeatureChip f={f} role={roles?.[f.name]} />
            {owner && added?.includes(f.name) && (
              <a
                href={href(...pageRoute('config')) + '#' + configAnchor(owner, 'needs')}
                className="text-time text-faint hover:text-accent"
              >
                from config.yml
              </a>
            )}
          </span>
        ))}
      </div>
    </div>
  )
}

const ROLE_WORD: Record<FeatureRole, string> = { lead: 'lead', expert: 'expert', team: 'agent' }

const seatAnchor = (agent: string) => 'seat-' + agent

// What the member does here, a job or seat duty linking its row; a member with no duty reads its roles.
function Duties({ role, roles, f, b }: { role: string; roles: FeatureRole[]; f: FeatureRow; b: Board }) {
  const duties = (f.duties ?? []).filter(d => d.agent === role)
  if (!duties.length) return <span>{roles.map(r => ROLE_WORD[r]).join(' · ')}</span>
  const jobs = featureJobs(f, b)
  return (
    <span className="min-w-0">
      {duties.map((d, i) => {
        let anchor = d.seat ? seatAnchor(d.agent) : undefined
        if (d.job && jobs.some(j => j.name === d.job)) anchor = jobAnchor(d.job)
        return (
          <Fragment key={d.text}>
            {i > 0 && ' '}
            <span className="whitespace-nowrap">
              {anchor ? (
                <a
                  href={featureHref(f.name) + '#' + anchor}
                  className="relative z-10 text-accent after:absolute after:inset-x-0 after:-inset-y-1.5 hover:underline"
                >
                  {d.text}
                </a>
              ) : (
                d.text
              )}
              {i < duties.length - 1 && ' ·'}
            </span>
          </Fragment>
        )
      })}
    </span>
  )
}

// A member of the feature: its critter, nick and duties here, what it does, the other features it works in and its actions.
function CrewMember({
  role,
  roles,
  f,
  b,
  runs,
}: {
  role: string
  roles: FeatureRole[]
  f: FeatureRow
  b: Board
  runs: MemberRun[]
}) {
  const known = memberOf(role)
  const m: Member = known ?? { role, kind: role, title: role, what: '' }
  const also = memberFeatures(role, b.features ?? []).filter(x => x.f.name !== f.name)
  const doing = runs.map(r => r.text).join(' · ')
  return (
    <div className="flex flex-col gap-1.5 border-t border-line px-3 py-2 first:border-t-0">
      <div className="relative flex min-w-0 items-start gap-2.5">
        <span className="flex w-9 flex-none justify-center">
          <Face m={m} runs={runs.length} size={32} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-meta text-mute">
            <a
              data-list-row
              href={memberHref(role)}
              className="max-w-full truncate text-title font-medium text-fg after:absolute after:inset-0 hover:text-accent"
            >
              {m.nick || m.title}
            </a>
            <Duties role={role} roles={roles} f={f} b={b} />
          </span>
          {doing ? (
            <ToneText tone="work">
              <span className="line-clamp-1 text-meta">working · {doing}</span>
            </ToneText>
          ) : (
            <span className="line-clamp-1 text-meta text-mute">{m.what}</span>
          )}
        </span>
      </div>
      {(known || also.length > 0) && (
        <div className="flex flex-wrap items-center gap-2 pl-[2.875rem]">
          {known && <MemberActions m={m} card={b.areas?.find(c => c.area.agent === role)} iconOnly history />}
          {also.length > 0 && (
            <span className="ml-auto flex flex-wrap items-center justify-end gap-2">
              {also.map(x => (
                <Peek
                  key={x.f.name}
                  card={
                    <span className="block">
                      <span className="block font-medium">{x.f.name}</span>
                      <span className="block text-mute">{x.roles.join(' · ')}</span>
                    </span>
                  }
                  align="right"
                >
                  <a
                    href={featureHref(x.f.name)}
                    aria-label={[x.f.name, ...x.roles].join(' · ')}
                    className={clsx('hover:text-fg', x.roles.includes('lead') ? 'text-accent' : 'text-mute')}
                  >
                    <FeatureIcon f={x.f} className="size-4" />
                  </a>
                </Peek>
              ))}
            </span>
          )}
        </div>
      )}
    </div>
  )
}

// `shown` are the names another group already gives an anchor.
function CheckGroup({ title, names, b, shown = [] }: { title: string; names: string[]; b: Board; shown?: string[] }) {
  const rows = names.flatMap(n => (b.checks ?? []).filter((c: CheckRow) => c.name === n))
  const win = useShown(rows, (c, a) => !shown.includes(c.name) && a === checkAnchor(c.name))
  if (!rows.length) return null
  return (
    <Block title={title} count={rows.length}>
      {win.shown.map(c => (
        <div
          key={c.name}
          id={shown.includes(c.name) ? undefined : checkAnchor(c.name)}
          className="border-t border-line first:border-t-0"
        >
          <CheckLine c={c} iconRun />
        </div>
      ))}
      <ShowMore hidden={win.hidden} onShow={win.more} />
    </Block>
  )
}

export const failingFirst = (jobs: Job[]) =>
  [...jobs].sort((x, y) => +(jobTone(y) === 'fail') - +(jobTone(x) === 'fail'))

function FeatureJobs({ jobs, b }: { jobs: Job[]; b: Board }) {
  const { shown, hidden, more } = useShown(failingFirst(jobs), (j, a) => a === jobAnchor(j.name))
  return (
    <Block title="Jobs" count={jobs.length}>
      {shown.map(j => (
        <div key={j.name} id={jobAnchor(j.name)} className="border-t border-line first:border-t-0">
          <JobLine j={j} areas={b.areas} />
        </div>
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </Block>
  )
}

type Move = { from: string; to: string; check: string }

function moveOf(e: Event): Move {
  const p: Record<string, unknown> = typeof e.payload === 'object' && e.payload ? { ...e.payload } : {}
  const word = (k: string) => {
    const v = p[k]
    return typeof v === 'string' ? v : ''
  }
  return { from: word('from'), to: word('to'), check: word('check') }
}

// The feature's last transitions, newest first; `events` come oldest first, as the journal gives them.
function History({
  f,
  b,
  events,
  pages,
}: {
  f: FeatureRow
  b: Board
  events: Event[] | undefined
  pages?: JournalPages
}) {
  const linked = new Set(
    [...(f.live_checks ?? []), ...(f.ready_checks ?? [])].filter(n => b.checks?.some(c => c.name === n)),
  )
  const more = !!pages?.more
  const err = pages?.err
  const rows = (events ?? []).map((e, i, all) => {
    const m = moveOf(e)
    // The first event of a feature that came from `ready`, with no older page, is the first start's, not a transition.
    const first = i === 0 && m.from === 'ready' && !more
    const next = all[i + 1]
    const lasted = next ? (first ? 'at least ' : '') + span(next.at - e.at) : 'since'
    return (
      <div key={e.seq} className="flex items-center gap-3 border-t border-line px-3 py-2 text-body first:border-t-0">
        <span className="min-w-40 flex-none text-mute tabular-nums" title={fullDate(e.at)}>
          {first && 'since at least '}
          {clockTime(e.at)} · <RowAge ts={e.at} className="text-faint" />
        </span>
        <span className="w-14 flex-none">
          <ToneText tone={WORD_TONE[m.to]}>{m.to}</ToneText>
        </span>
        <span className="min-w-0 flex-1 truncate">
          {linked.has(m.check) ? (
            <a href={featureHref(f.name) + '#' + checkAnchor(m.check)} className="hover:text-accent">
              {m.check}
            </a>
          ) : (
            m.check || <span className="text-faint">—</span>
          )}
        </span>
        <span className="flex-none text-mute tabular-nums">{lasted}</span>
      </div>
    )
  })
  return (
    <Block title="History" count={events?.length}>
      {err && <ErrLine err={err} />}
      {events && !events.length && !err && <Empty compact>No transitions recorded.</Empty>}
      {rows.reverse()}
      <ShowMore hidden={more ? true : 0} busy={!!pages?.busy} onShow={() => pages?.older()} />
    </Block>
  )
}

type LoadedEnded = { name: string; rows: EndedRow[]; err?: string }

// The values of the feature's settings, each linking its row of the Config page.
function Settings({ f }: { f: FeatureRow }) {
  const { shown, hidden, more } = useShown(f.settings ?? [])
  if (!f.settings?.length) return null
  return (
    <Block title="Settings" count={f.settings.length}>
      {shown.map(s => (
        <a
          key={s.key}
          href={href(...pageRoute('config')) + '#' + configAnchor(f.name, s.key)}
          className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body first:border-t-0 hover:bg-hover"
        >
          <span className="flex-none font-mono text-accent">{s.key}</span>
          <span className="min-w-0 flex-1 truncate text-right font-mono" title={s.value}>
            {s.value}
          </span>
        </a>
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </Block>
  )
}

// The kinds the feature publishes with their last journal events, and the standing subscriptions it holds.
function FeatureEvents({ f, events }: { f: FeatureRow; events?: Event[] }) {
  if (!f.publishes?.length && !f.hears?.length) return null
  return (
    <Block title="Events" count={f.publishes?.length}>
      <EventRows f={f} events={events} />
      {!!f.hears?.length && (
        <>
          <GroupLabel>Hears</GroupLabel>
          {f.hears.map(h => (
            <div
              key={h.kind + ' ' + h.by}
              className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body"
            >
              <span className="flex-none font-mono">{h.kind}</span>
              <span className="min-w-0 flex-1 truncate text-mute">
                {h.by === HEAR_AGENTS ? 'agents with jobs' : h.by}
              </span>
              {!!h.match?.length && (
                <span className="flex-none font-mono text-meta text-faint">{h.match.join(' ')}</span>
              )}
            </div>
          ))}
        </>
      )}
    </Block>
  )
}

// A grantee: a seat `seat:agent@feature` links the agent's page, any other reads as written.
function Grantee({ to }: { to: string }) {
  const seat = to.startsWith('seat:') ? to.slice(5) : ''
  if (!seat) return <span>{to}</span>
  return (
    <a href={memberHref(seat.split('@')[0])} className="text-accent hover:underline">
      {seat}
    </a>
  )
}

// Who may do what in the feature: its grants with their grantees, the seats it hires and its controls table.
// The entity lists a feature's manifest declares besides its jobs and checks tabs.
function declared(f: FeatureRow): [string, string[]][] {
  const lists: [string, string[] | undefined][] = [
    ['Checks', f.checks],
    ['Commands', f.commands],
    ['Subscriptions', f.subscriptions],
  ]
  return lists.filter((l): l is [string, string[]] => !!l[1]?.length)
}

function FeatureDeclared({ f }: { f: FeatureRow }) {
  return (
    <>
      {!!f.capabilities?.length && (
        <Block title="Capabilities" count={f.capabilities.length}>
          {f.capabilities.map(c => (
            <div
              key={c.name}
              className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body first:border-t-0"
            >
              <span className="font-mono">{c.name}</span>
              {c.dangerous && <span className="text-time text-mute">needs a config grant</span>}
              {!c.granted && <span className="text-time text-fail">not granted: features.{f.name}.allow</span>}
            </div>
          ))}
        </Block>
      )}
      {declared(f).map(([title, names]) => (
        <Block key={title} title={title} count={names.length}>
          <div className="flex min-w-0 flex-wrap gap-1.5 px-3 py-2 font-mono text-meta">
            {names.map(n => (
              <span key={n} className="rounded-md border border-line bg-raised px-1.5 py-0.5">
                {n}
              </span>
            ))}
          </div>
        </Block>
      ))}
    </>
  )
}

function FeatureAccess({ f }: { f: FeatureRow }) {
  const grants = useShown(f.grants ?? [])
  const seats = useShown(f.seats ?? [], (s, a) => a === seatAnchor(s.agent))
  const controls = useShown(f.controls ?? [])
  const nGrants = f.grants?.length ?? 0
  const nSeats = f.seats?.length ?? 0
  return (
    <>
      <FeatureDeclared f={f} />
      {(nGrants > 0 || nSeats > 0) && (
        <Block title="Who may do what" count={nGrants || undefined}>
          {grants.shown.map(g => (
            <div
              key={g.verb}
              className="flex min-w-0 flex-col gap-0.5 border-t border-line px-3 py-2 text-body first:border-t-0"
            >
              <div className="font-mono">
                {g.verb}
                {g.group && <span className="ml-2 font-sans text-time text-mute">group</span>}
              </div>
              <div className="flex flex-wrap gap-x-3 font-mono text-meta text-mute">
                {(g.to ?? []).map(to => (
                  <Grantee key={to} to={to} />
                ))}
              </div>
            </div>
          ))}
          <ShowMore hidden={grants.hidden} onShow={grants.more} />
          {nSeats > 0 && <GroupLabel>Seats · {nSeats}</GroupLabel>}
          {seats.shown.map(s => (
            <div
              key={s.agent}
              id={seatAnchor(s.agent)}
              className="flex min-w-0 flex-col gap-0.5 border-t border-line px-3 py-2 text-body first:border-t-0"
            >
              <div className="flex items-baseline gap-3">
                <a href={memberHref(s.agent)} className="font-mono text-accent hover:underline">
                  {s.agent}
                </a>
              </div>
              {!!s.verbs?.length && (
                <details>
                  <summary className="cursor-pointer text-meta text-mute">{s.verbs.length} verbs</summary>
                  <div className="font-mono text-meta break-words text-faint">{s.verbs.join(' · ')}</div>
                </details>
              )}
            </div>
          ))}
          <ShowMore hidden={seats.hidden} onShow={seats.more} />
        </Block>
      )}
      {!!f.controls?.length && (
        <Block title="Controls" count={f.controls.length}>
          <ControlsTable rows={controls.shown} />
          <ShowMore hidden={controls.hidden} onShow={controls.more} />
        </Block>
      )}
    </>
  )
}

// The hearer of a subscription every area agent with jobs holds.
const HEAR_AGENTS = 'agents'

function GroupLabel({ children }: { children: ReactNode }) {
  return (
    <div className="border-t border-line px-3 pt-2 pb-1 text-label font-semibold tracking-wide text-mute uppercase first:border-t-0">
      {children}
    </div>
  )
}

// A name of f.now with its kind on the right: a session links its page, a job of the feature its row; else plain text.
function NowRow({ f, b, name }: { f: FeatureRow; b: Board; name: string }) {
  const s = b.sessions.find(x => x.name === name)
  const isJob = !s && featureJobs(f, b).some(j => j.name === name)
  const jobTo = isJob ? featureHref(f.name) + '#' + jobAnchor(name) : undefined
  const to = s ? sessionPage(s, b.rollouts) : jobTo
  const cls = 'min-w-0 flex-1 truncate font-mono'
  return (
    <div className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body first:border-t-0">
      {to ? (
        <a href={to} className={clsx(cls, 'text-accent hover:underline')}>
          {name}
        </a>
      ) : (
        <span className={cls}>{name}</span>
      )}
      {(s || isJob) && <span className="flex-none text-time text-mute">{s ? s.kind : 'job'}</span>}
    </div>
  )
}

// The feature's sessions of the last day and the fetch's failure; `ended` replaces the fetch.
export function useFeatureSessions(
  name: string,
  ended?: EndedRow[],
): { ended: EndedRow[]; err?: string; loading?: boolean } {
  const [loaded, setLoaded] = useState<LoadedEnded>()
  useEffect(() => {
    if (ended) return
    const ac = new AbortController()
    getFeatureSessions(name, ac.signal).then(
      rows => setLoaded({ name, rows: rows ?? [] }),
      (e: unknown) => {
        if (!ac.signal.aborted) setLoaded({ name, rows: [], err: failure(e) })
      },
    )
    return () => ac.abort()
  }, [name, ended])
  if (ended) return { ended }
  const mine = loaded?.name === name ? loaded : undefined
  return { ended: mine?.rows ?? [], err: mine?.err, loading: !mine }
}

// Every member of the feature, then what runs for it now and the sessions of the last day.
export function FeatureCrew({ f, b, ended = [], err }: { f: FeatureRow; b: Board; ended?: EndedRow[]; err?: string }) {
  const last = useShown(ended)
  const now = f.now ?? []
  const crew = featureMembers(f)
  if (!crew.length && !now.length && !ended.length && !err) return null
  const runs = runsByMember(b.sessions, b.areas ?? [])
  return (
    <Block title="Crew" count={crew.length || undefined}>
      {crew.map(({ role, roles }) => (
        <CrewMember key={role} role={role} roles={roles} f={f} b={b} runs={runs.get(role) ?? []} />
      ))}
      {now.length > 0 && (
        <div className={clsx(crew.length > 0 && 'border-t border-line')}>
          <GroupLabel>Now · {now.length}</GroupLabel>
          {now.map(n => (
            <NowRow key={n} f={f} b={b} name={n} />
          ))}
        </div>
      )}
      {err && <ErrLine err={err} />}
      {ended.length > 0 && (
        <div className="border-t border-line first:border-t-0">
          <GroupLabel>Recent · {ended.length}</GroupLabel>
          {last.shown.map(r => (
            <div
              key={r.name + ':' + r.at}
              className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body first:border-t-0"
            >
              <span className="min-w-0 flex-1 truncate font-mono">{r.name}</span>
              <span className="flex-none text-mute">{r.kind}</span>
              {(r.task || r.item) && <span className="flex-none text-mute">{r.task || r.item}</span>}
              <RowAge ts={r.at} className="flex-none text-time text-faint tabular-nums" />
            </div>
          ))}
          <ShowMore hidden={last.hidden} onShow={last.more} />
        </div>
      )}
    </Block>
  )
}

// Pages drawn as a block of the feature page, by page id.
const INLINE_BLOCKS: Record<string, (b: Board) => ReactNode> = {
  disk: b => (
    <>
      <Disk rows={b.disk ?? []} />
      <Cleanup rows={b.cleanup ?? []} reset={b.reset} />
    </>
  ),
  tables: () => <Tables />,
  load: b => <Load view={b.machine} />,
  tailnet: b => <TailnetBlock view={b.remote} />,
  lan: b => <LANBlock view={b.remote} />,
  desktop: b => <DesktopBlock view={b.remote} />,
  garage: b => <GarageWidget b={b} mode="full" />,
}

const inCmux = () => new URLSearchParams(location.search).get('in') === 'cmux'

type PageLink = { id: string; label: string; meta: string; icon: LucideIcon; route: string[] }

// The UI kit page has no header, so its row opens it apart from the panel.
const APART_PAGES = new Set([KIT_PAGE])

function PageRow({ page: { id, label, meta, icon: Icon, route } }: { page: PageLink }) {
  const apart = APART_PAGES.has(id)
  return (
    <a
      href={href(...route)}
      target={apart && !inCmux() ? '_blank' : undefined}
      onClick={e => {
        if (!apart || !inCmux()) return
        e.preventDefault()
        openKit(...route)
      }}
      className="flex min-w-0 items-center gap-2.5 border-t border-line px-3 py-2 first:border-t-0 hover:bg-hover"
    >
      <Icon className="size-4 flex-none text-mute" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-body">{label}</span>
        <span className="block truncate text-meta text-mute">{meta}</span>
      </span>
      {apart ? (
        <ArrowUpRight className="size-3.5 flex-none text-faint" />
      ) : (
        <ChevronRight className="size-3.5 flex-none text-faint" />
      )}
    </a>
  )
}

// The pages the feature owns: those with a route as rows, the section page first; the inline ones drawn in a tab of their own.
function ownedPages(f: FeatureRow) {
  const owned = (f.pages ?? []).filter(p => FEATURE_PAGES[p] === f.name)
  const section = NAV.find(n => n.id === f.route)
  const rows: PageLink[] = owned
    .filter(p => !INLINE_PAGES.has(p) && PAGE_META[p])
    .map(p => ({ id: p, label: PAGE_LABELS[p], ...PAGE_META[p], route: pageRoute(p) }))
  if (section) rows.unshift({ ...section, route: [section.id] })
  return {
    rows,
    inline: owned.filter(p => INLINE_PAGES.has(p) && INLINE_BLOCKS[p]),
  }
}

function PageRows({ rows }: { rows: PageLink[] }) {
  return (
    <Block title="Pages" count={rows.length}>
      {rows.map(p => (
        <PageRow key={p.id} page={p} />
      ))}
    </Block>
  )
}

// The parts waiting on the feature and, for a feature with a usage check, its account with the steps a rejected limit holds.
function FeatureHolds({ b, f }: { b: Board; f: FeatureRow }) {
  const parts = (b.tasks ?? []).flatMap(t =>
    t.parts
      .filter(p => p.state === StateWaiting && p.waiting.reason === WaitFeature && p.waiting.ref === f.name)
      .map(part => ({ task: t.key, part })),
  )
  const account = f.profile ? b.accounts?.find(a => a.profile === f.profile) : undefined
  if (!parts.length && !f.profile) return null
  const steps = account?.state === 'rejected' ? (account.held?.find(h => h.feature === f.name)?.steps ?? 0) : 0
  return (
    <Block title="Holds">
      {parts.length > 0 && (
        <div>
          <div className="px-3 pt-2 text-meta text-mute">Parts waiting · {parts.length}</div>
          {parts.map(({ task, part }) => (
            <a
              key={part.id}
              href={partTo(task, part)}
              className="flex min-w-0 items-baseline gap-2 px-3 py-1.5 text-body hover:bg-hover"
            >
              <span className="flex-none font-mono text-mute">{task}</span>
              <span className="min-w-0 flex-1 truncate">{part.title}</span>
            </a>
          ))}
        </div>
      )}
      {account && (
        <div className="border-t border-line first:border-t-0">
          <Account a={account} />
          <div className="flex items-center gap-2 px-3 pb-2 text-12">
            {steps > 0 && (
              <span className="t-fail tone">
                {steps} {steps === 1 ? 'step waits' : 'steps wait'}
              </span>
            )}
            <a href={memberHref('treasurer', 'usage')} className="text-accent hover:underline">
              Usage
            </a>
          </div>
        </div>
      )}
    </Block>
  )
}

export type FeatureTab = { id: string; label: string; count?: number; body: ReactNode }

type Feed = { transitions?: Event[]; history?: JournalPages; events?: Event[]; ended?: EndedRow[]; err?: string }

// The instruction targets the feature declares, each linking to Instructions filtered to it.
function FeatureTargets({ targets }: { targets: InstructionTarget[] }) {
  return (
    <ul className="flex flex-col gap-3">
      {targets.map(t => (
        <li key={t.id} className="card flex flex-col gap-1.5 px-4 py-3">
          <div className="flex items-center gap-2">
            <span className="text-title font-medium">{t.title}</span>
            <span className="font-mono text-meta text-faint">{t.id}</span>
            <a
              href={href('patrol', 'instructions')}
              onClick={() => setPersistent('patrol:instructions:target-id', t.id)}
              className="ml-auto text-12 text-accent hover:underline"
            >
              Instructions
            </a>
          </div>
          <TargetCard target={t} />
        </li>
      ))}
    </ul>
  )
}

// The feature's lists in tab order: Plugins (of the plugins feature), Crew,Checks, Jobs, Access, Pages (over one), Pins, Sidebar, History, Targets, Events, Settings, inline pages.
export function featureTabs(f: FeatureRow, b: Board, jobs: Job[], feed: Feed = {}): FeatureTab[] {
  const tabs: FeatureTab[] = []
  if (f.name === 'plugins') {
    const list = b.plugins ?? []
    tabs.push({
      id: 'plugins',
      label: 'Plugins',
      count: new Set(list.map(p => p.marketplace + '/' + p.plugin)).size,
      body: <PluginVersions list={list} off={!!f.off_by} />,
    })
  }
  const crew = featureMembers(f).length
  const running = f.now?.some(n => b.sessions.some(s => s.name === n))
  if (crew || running || feed.ended?.length || feed.err)
    tabs.push({
      id: 'crew',
      label: 'Crew',
      count: crew || undefined,
      body: <FeatureCrew f={f} b={b} ended={feed.ended} err={feed.err} />,
    })
  const named = [...(f.live_checks ?? []), ...(f.ready_checks ?? [])]
  const checks = new Set(named.filter(n => b.checks?.some(c => c.name === n)))
  if (checks.size)
    tabs.push({
      id: 'checks',
      label: 'Checks',
      count: checks.size,
      body: (
        <>
          <CheckGroup title="Live checks" names={f.live_checks ?? []} b={b} />
          <CheckGroup title="Ready checks" names={f.ready_checks ?? []} b={b} shown={f.live_checks} />
        </>
      ),
    })
  if (jobs.length)
    tabs.push({
      id: 'jobs',
      label: 'Jobs',
      count: jobs.length,
      body: <FeatureJobs jobs={jobs} b={b} />,
    })
  if (f.grants?.length || f.seats?.length || f.controls?.length || f.capabilities?.length || declared(f).length)
    tabs.push({
      id: 'access',
      label: 'Access',
      count: f.grants?.length || f.capabilities?.length || undefined,
      body: <FeatureAccess f={f} />,
    })
  const { rows, inline } = ownedPages(f)
  if (rows.length > 1) tabs.push({ id: 'pages', label: 'Pages', count: rows.length, body: <PageRows rows={rows} /> })
  const catalog = featureCatalog(f.name, b)
  tabs.push({ id: 'pins', label: 'Pins', count: catalog.length || undefined, body: <PinCatalog pins={catalog} /> })
  const entries = sidebarPins(f.name, b)
  tabs.push({
    id: 'sidebar',
    label: 'Sidebar',
    count: entries.length || undefined,
    body: (
      <Fragment key={f.name}>
        {f.sidebar && <BlockSwitch f={f} />}
        <SidebarEntries pins={entries} />
      </Fragment>
    ),
  })
  tabs.push({
    id: 'history',
    label: 'History',
    body: <History f={f} b={b} events={feed.transitions} pages={feed.history} />,
  })
  const targets = (b.instruction_targets ?? []).filter(t => featureOf(t.id) === f.name)
  if (targets.length)
    tabs.push({ id: 'targets', label: 'Targets', count: targets.length, body: <FeatureTargets targets={targets} /> })
  if (f.publishes?.length || f.hears?.length)
    tabs.push({
      id: 'events',
      label: 'Events',
      count: f.publishes?.length,
      body: <FeatureEvents f={f} events={feed.events} />,
    })
  if (f.settings?.length)
    tabs.push({ id: 'settings', label: 'Settings', count: f.settings.length, body: <Settings f={f} /> })
  for (const p of inline)
    tabs.push({
      id: 'page-' + p,
      label: PAGE_LABELS[p] ?? featureLabel(p),
      body: <div id={'page-' + p}>{INLINE_BLOCKS[p](b)}</div>,
    })
  return tabs
}

export function anchorTab(anchor: string) {
  if (anchor.startsWith('check-')) return 'checks'
  if (anchor.startsWith('job-')) return 'jobs'
  if (anchor.startsWith('seat-')) return 'access'
  if (anchor.startsWith('page-')) return anchor
}

// The tab strip and the picked tab's body; the pick is kept per feature and an anchor into a tab opens it first.
function FeatureTabs({ f, b, jobs, feed }: { f: FeatureRow; b: Board; jobs: Job[]; feed: Feed }) {
  const sessions = useFeatureSessions(f.name, feed.ended)
  const tabs = featureTabs(f, b, jobs, { ...feed, ...sessions })
  const [stored, setStored] = usePersistent('feature:tab:' + f.name, 'crew')
  const picked = tabs.some(t => t.id === stored) ? stored : tabs[0]?.id
  const ofAnchor = (a: string) => {
    const id = anchorTab(a)
    return id && tabs.some(t => t.id === id) ? id : undefined
  }
  const anchor = useAnchor()
  const want = anchor ? ofAnchor(anchor) : undefined
  useAnchorFlash(undefined, !want || want === picked)
  const body = tabs.find(t => t.id === picked)?.body
  return (
    <>
      <TabStrip
        tabs={tabs.map<TabItem>(({ id, label, count }) => ({ id, label, count }))}
        value={picked}
        onChange={setStored}
        label="Feature"
        onAnchor={ofAnchor}
      />
      {body}
    </>
  )
}

// The features that need `name`, through their needs too.
export function dependantsOf(features: FeatureRow[], name: string): string[] {
  const out = new Set<string>()
  const walk = (n: string) => {
    for (const x of features) {
      if (!x.needs?.includes(n) || out.has(x.name)) continue
      out.add(x.name)
      walk(x.name)
    }
  }
  walk(name)
  return [...out]
}

// Turning remote off shuts the phone's own entry, which only the Mac turns back on.
const macOnly = (name: string) => name === 'remote' && onTailnet()

const offConfirm = (name: string, held: string[]) =>
  held.length ? 'Turn off ' + name + ' and hold ' + held.join(', ') : 'Turn off ' + name

const updates = (f: FeatureRow, b: Board) => f.name === 'plugins' && !f.off_by && !!b.plugins?.some(isBehind)

// The switch of the feature and the plugins' update in a desk's menu.
export function featureActs(f: FeatureRow, b: Board): DeskAct[] {
  const icon = <Power className="size-3.5" />
  const acts: DeskAct[] = []
  if (f.off_by === f.name)
    acts.push({ label: 'Turn on ' + f.name, letter: 'x', icon, cmd: 'feature', args: { state: 'on', name: f.name } })
  else if (!f.off_by && f.switch)
    acts.push({
      label: 'Turn off ' + f.name,
      letter: 'x',
      icon,
      cmd: 'feature',
      args: { state: 'off', name: f.name },
      confirm: offConfirm(f.name, dependantsOf(b.features ?? [], f.name)),
      disabled: macOnly(f.name) ? MAC_ONLY : undefined,
    })
  if (updates(f, b))
    acts.push({
      label: 'Update the marketplaces',
      letter: 'p',
      icon: <RefreshCw className="size-3.5" />,
      cmd: 'plugins',
    })
  return acts
}

// With a `cue` the button is the one the `p` key of the columns presses.
export const PluginsUpdate = ({ f, b, cue }: { f: FeatureRow; b: Board; cue?: ReactNode }) => {
  if (!updates(f, b)) return null
  const button = <Cmd cmd="plugins" label="Update" cue={cue} title="Update the marketplaces" />
  // `cue` is false where key hints are hidden; the key still presses.
  return cue === undefined ? button : <span data-press="p">{button}</span>
}

type OnArm = (armed: boolean) => void

export function TurnOff({
  name,
  held,
  track,
  cue,
  onArm,
}: {
  name: string
  held: string[]
  track?: boolean
  cue?: ReactNode
  onArm?: OnArm
}) {
  const [armed, setArmed] = useState(false)
  const mac = macOnly(name)
  return (
    <Cmd
      cmd="feature"
      track={track}
      args={{ state: 'off', name }}
      inert={mac}
      title={mac ? MAC_ONLY : undefined}
      label={armed ? 'Confirm' : 'Turn off'}
      cue={cue}
      confirm={offConfirm(name, held)}
      onArm={on => {
        setArmed(on)
        onArm?.(on)
      }}
      className={clsx(cue ? 'w-27' : 'w-18', 'flex-none justify-center')}
    />
  )
}

function SwitchRow({ f, held, lead, onArm }: { f: FeatureRow; held: string[]; lead: ReactNode; onArm?: OnArm }) {
  const by = f.off_by && f.off_by !== f.name ? f.off_by : undefined
  let note: ReactNode = held.length > 0 && <span data-holds>holds {held.join(', ')}</span>
  if (by) note = 'off: you turned off ' + by
  else if (f.off_by) note = <>turned off by you{held.length > 0 && ' · holds ' + held.join(', ')}</>
  // The board keys a `feature` command by its state, so a tracked row would spin with every other one.
  return (
    <div className="flex min-w-0 items-center gap-2 border-t border-line px-3 py-2 first:border-t-0">
      <div className="min-w-0 flex-1">
        {lead}
        {note && <div className="text-meta text-mute">{note}</div>}
      </div>
      {!by && f.off_by && <Cmd cmd="feature" args={{ state: 'on', name: f.name }} label="Turn on" track={false} />}
      {!f.off_by && f.switch && <TurnOff name={f.name} held={held} track={false} onArm={onArm} />}
    </div>
  )
}

// Shows or hides the feature's block in the cmux sidebar; its jobs and page go on.
function BlockSwitch({ f }: { f: FeatureRow }) {
  const shown = f.sidebar !== 'hidden'
  // The board keys a `feature` command by its state, so a tracked switch would spin with every other one.
  const { busy, fire } = useAction('feature', { state: shown ? 'hide' : 'show', name: f.name }, { track: false })
  const [want, setWant] = useState(shown)
  const { ok, reason } = useAvailable()
  const why = reason ?? phoneWhy('feature')
  return (
    <div className="flex items-center gap-2 border-b border-line px-3 py-2 text-body">
      <span className="min-w-0 flex-1 truncate">Show the {f.name} block</span>
      <Switch
        small
        label={`Show the ${f.name} block`}
        on={busy ? want : shown}
        disabled={!ok || !!why}
        title={why ?? (shown ? 'Hide from sidebar' : 'Show in sidebar')}
        onChange={next => {
          if (busy) return
          setWant(next)
          void fire()
        }}
      />
    </div>
  )
}

// The user's off switch: the feature off with what needs it, named before any click, or on again; `lead` makes it a list
// row, whose armed Turn off `onArm` hears.
export function FeatureSwitch({
  f,
  features,
  lead,
  onArm,
}: {
  f: FeatureRow
  features: FeatureRow[]
  lead?: ReactNode
  onArm?: OnArm
}) {
  if (lead) return <SwitchRow f={f} held={dependantsOf(features, f.name)} lead={lead} onArm={onArm} />
  if (f.off_by && f.off_by !== f.name)
    return (
      <div className="t-idle mb-2 flex flex-wrap items-center gap-2 rounded-lg border border-[var(--t)]/40 px-3 py-2 text-12h text-mute">
        <span className="flex-1">
          Off because you turned off{' '}
          <a href={featureHref(f.off_by)} className="text-fg hover:underline">
            {f.off_by}
          </a>
        </span>
      </div>
    )
  if (f.off_by)
    return (
      <div className="t-idle mb-2 flex flex-wrap items-center gap-2 rounded-lg border border-[var(--t)]/40 px-3 py-2 text-12h text-mute">
        <span className="flex-1">
          Turned off by you
          {dependantsOf(features, f.name).length > 0 && ' · holds ' + dependantsOf(features, f.name).join(', ')}
        </span>
        <Cmd cmd="feature" args={{ state: 'on', name: f.name }} label="Turn on" />
      </div>
    )
  if (!f.switch) return null
  const held = dependantsOf(features, f.name)
  return (
    <div className="mb-2 flex flex-wrap items-center gap-2 text-12h text-mute">
      <TurnOff name={f.name} held={held} />
      {held.length > 0 && <span data-holds>Turning it off holds {held.join(', ')}</span>}
    </div>
  )
}

export const ErrorsGo = () => (
  <>
    Errors go to{' '}
    <a href={memberHref('mechanic')} className="text-accent hover:underline">
      mechanic
    </a>
  </>
)

// What holds a feature that is not ready and what waits for it.
export function NotReady({ f, b }: { f: FeatureRow; b: Board }) {
  if (f.ready || f.off_by) return null
  return (
    <div className={clsx('t-' + featureTone(f), 'rounded-lg border border-[var(--t)]/40 px-3 py-2 text-12h')}>
      <span className="text-[var(--t)]">{holderOf(f, b.checks ?? []) || featureWord(f, b.checks ?? [])}</span>
      <span className="text-mute"> · {featureDoes(f)}</span>
    </div>
  )
}

// Whether FeatureBlocks draws anything: one term per block of it.
export function hasFeatureBlocks(f: FeatureRow, b: Board): boolean {
  const features = b.features ?? []
  return (
    (f.name === 'remote' && fullPhone()) ||
    f.name === 'os' ||
    features.some(
      x => f.needs?.includes(x.name) || f.needed_by?.includes(x.name) || x.parent === f.name || x.name === f.parent,
    ) ||
    (f.name === 'db' && !!b.db_queries) ||
    !!f.profile ||
    (b.tasks ?? []).some(t =>
      t.parts.some(p => p.state === StateWaiting && p.waiting.reason === WaitFeature && p.waiting.ref === f.name),
    ) ||
    ownedPages(f).rows.length === 1 ||
    hasLocalPage(f, b) ||
    !!b.power?.units.some(u => u.name === f.name)
  )
}

// The feature's blocks beside its tabs: this phone, the Mac, its cascade, sub-features, holds, its one page and power.
export function FeatureBlocks({ f, b }: { f: FeatureRow; b: Board }) {
  const features = b.features ?? []
  const needs = features.filter(x => f.needs?.includes(x.name))
  const subs = features.filter(x => x.parent === f.name)
  const neededBy = features.filter(x => f.needed_by?.includes(x.name) && x.parent !== f.name)
  const parent = features.find(x => x.name === f.parent)
  const pages = ownedPages(f)
  return (
    <>
      {f.name === 'remote' && fullPhone() && (
        <Block title="This phone">
          {/* On the LAN PushBlock draws nothing, and the next one's border would double the title's. */}
          <div className="[&>:first-child]:border-t-0">
            <PushBlock />
            <ForgetDevice>
              <ConfirmLine />
            </ForgetDevice>
          </div>
        </Block>
      )}
      {f.name === 'os' && (
        <Block id={MAC_ANCHOR} title="Mac">
          <Mac view={b.awake} waits={dependantsOf(features, f.name)} />
        </Block>
      )}
      {(parent || needs.length > 0 || neededBy.length > 0) && (
        <Block title="Cascade">
          {parent && <Chips label="Parent" rows={[parent]} />}
          {needs.length > 0 && (
            <Chips label="Needs" rows={needs} roles={f.need_roles} added={f.needs_added} owner={f.name} />
          )}
          {neededBy.length > 0 && <Chips label="Needed by" rows={neededBy} />}
        </Block>
      )}
      {subs.length > 0 && (
        <Block title="Sub-features" count={subs.length}>
          {subs.map(s => {
            const why = holderOf(s, b.checks ?? [])
            return (
              <a
                key={s.name}
                href={featureHref(s.name)}
                className="flex min-w-0 items-center gap-2 border-b border-line px-3 py-2 text-body last:border-b-0 hover:bg-hover"
              >
                <Dot tone={featureTone(s)} />
                <FeatureIcon f={s} className="size-3.5 flex-none text-mute" />
                <span className="truncate">{s.name}</span>
                <span className="text-mute">{featureWord(s, b.checks ?? [])}</span>
                {why && <span className="truncate text-faint">{why}</span>}
              </a>
            )
          })}
        </Block>
      )}
      {f.name === 'db' && b.db_queries && <DbBlocks view={b.db_queries} Block={Block} />}
      <FeatureHolds b={b} f={f} />
      {pages.rows.length === 1 && <PageRows rows={pages.rows} />}
      <LocalPage f={f} b={b} />
      {b.power?.units.some(u => u.name === f.name) && (
        <Block title="Power">
          <PowerPanel b={b} name={f.name} />
        </Block>
      )}
    </>
  )
}

// One feature: its state, cascade, holds and power on the page, and its lists in tabs; `transitions`, `events` and `ended` replace the fetches.
export function FeaturePage({
  name,
  transitions,
  events,
  ended,
}: {
  name: string
  transitions?: Event[]
  events?: Event[]
  ended?: EndedRow[]
}) {
  const b = useBoard()
  const panel = usePanel()
  const features = b?.features ?? []
  const f = features.find(x => x.name === name)
  const history = useJournalPages(
    transitions ? undefined : new URLSearchParams({ kind: 'feature.state', feature: name }).toString(),
  )
  if (!b || !f)
    return (
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead title={name} icon={featureIcon(f)} />
        <Empty>No such feature.</Empty>
      </div>
    )
  const tone = featureTone(f)
  const jobs = featureJobs(f, b)
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title={f.name}
          lead={
            <FeatureIcon
              f={f}
              className={clsx('t-' + tone, 'size-4 flex-none', f.ready ? 'text-faint' : 'text-[var(--t)]')}
            />
          }
          meta={<HeadChips items={featureMeta(f, b)} />}
          right={updates(f, b) && <PluginsUpdate f={f} b={b} />}
        />
        {f.what && <p className="pb-2 text-12h text-mute">{f.what}</p>}
        {!f.expert && (
          <p className="pb-2 text-12h text-mute">
            <ErrorsGo />
          </p>
        )}
        <div data-sub-block="State">
          <div className="pb-2">
            <Gates f={f} b={b} />
          </div>
          <FeatureSwitch f={f} features={features} />
        </div>
        <NotReady f={f} b={b} />
      </div>
      <FeatureBlocks f={f} b={b} />
      <FeatureTabs
        f={f}
        b={b}
        jobs={jobs}
        feed={{ transitions: transitions ?? history.events, history: transitions ? undefined : history, events, ended }}
      />
    </div>
  )
}
