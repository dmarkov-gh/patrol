import clsx from 'clsx'
import {
  Ban,
  CalendarClock,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  Circle,
  CircleCheck,
  CircleDashed,
  CirclePlay,
  ClipboardCheck,
  GitCommitHorizontal,
  GitMerge,
  Hand,
  Hourglass,
  ListChecks,
  ScrollText,
  Sparkle,
  Split,
  type LucideIcon,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { useFold } from '../lib/fold'
import {
  issueHref,
  itemHref,
  planFile,
  planGroups,
  planKey,
  splitItems,
  standsAt,
  usePlans,
  waitText,
  type Plan,
  type PlanEntry,
} from '../lib/plans'
import { memberOf } from '../lib/roster'
import { usePanel } from '../lib/route'
import { usePageClock } from '../lib/store'
import { Meta, Refs, ToneText, Wrap } from '../rows/parts'
import { Age, ageOf, spanText, Until } from '../ui/marks'
import { PageHead } from '../ui/page-head'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { ShowMore, useShown } from '../ui/windowed-list'
import { Face } from './member-face'
import { memberHref, plansHref } from './patrol/feature-pages'
import { GROUP_ICON, plansMeta } from './plan-mark'
import { STATE_TONE } from './steward/shared'

import type { Tone } from '../lib/types'

const ENTER = 'motion-safe:animate-[enter_.18s_ease-out]'
const OVER =
  "after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"

// The break between two plans; `WIDE_LINE` thins it back to a line in a wide list.
const BAND = 'border-t-8 border-t-[color-mix(in_srgb,var(--bg)_80%,#000)] shadow-[inset_0_1px_0_var(--line)]'
const WIDE_LINE =
  '@min-[600px]:border-t @min-[600px]:border-t-line @min-[600px]:shadow-none @min-[600px]:first:border-t-0'

const STATE_ICON: Record<string, LucideIcon> = {
  new: Sparkle,
  groomed: ClipboardCheck,
  waiting: Hourglass,
  working: CirclePlay,
  asking: Hand,
  open: Circle,
  landed: GitCommitHorizontal,
  done: CheckCheck,
  wontfix: Ban,
  merged: GitMerge,
  split: Split,
}

// The state of an item as the database has it, `closed` for one its file closes, `not filed yet` for one without an issue.
export function itemState(e: PlanEntry): { word: string; tone: Tone; icon: LucideIcon } {
  if (e.state)
    return {
      word: e.state === 'asking' ? 'asks you' : e.state,
      tone: STATE_TONE[e.state] ?? 'idle',
      icon: STATE_ICON[e.state] ?? Circle,
    }
  return e.done
    ? { word: 'closed', tone: 'done', icon: CircleCheck }
    : { word: 'not filed yet', tone: 'idle', icon: CircleDashed }
}

export function ItemState({ e }: { e: PlanEntry }) {
  const { word, tone, icon: Icon } = itemState(e)
  return (
    <ToneText tone={tone}>
      <Icon aria-hidden className="mr-1 inline size-3.5 align-[-2px]" />
      {word}
    </ToneText>
  )
}

// When a postponed plan starts, or that its file does not say.
export function StartLine({ p, links }: { p: Plan; links?: boolean }) {
  if (p.state !== 'postponed') return null
  const text = p.until ? `starts ${p.until}` : 'no start condition set'
  return (
    <span className="flex min-w-0 items-start gap-1 text-meta leading-snug text-mute">
      <CalendarClock aria-hidden className="mt-px size-3.5 flex-none" />
      <span className="min-w-0 break-words">{links ? <Refs text={text} /> : text}</span>
    </span>
  )
}

// What an item waits for; with `links` the user's wait leads to its ask and each issue to its page.
function Wait({ e, links }: { e: PlanEntry; links?: boolean }) {
  if (!e.wait) return null
  const { text, due, yours } = waitText(e.wait)
  const to = itemHref(e)
  if (yours && links && to)
    return (
      <a href={to} className="t-you tone relative z-10 underline phone:-my-2 phone:inline-block phone:py-2">
        {text}
      </a>
    )
  if (yours) return <ToneText tone="you">{text}</ToneText>
  return (
    <>
      {links ? <Refs text={text} /> : text}
      {due && <Due epoch={due} />}
    </>
  )
}

function Due({ epoch }: { epoch: number }) {
  const left = spanText(epoch - usePageClock())
  return (
    <>
      {left === 'now' ? ' ' : ' in '}
      <Until epoch={epoch} />
    </>
  )
}

const noteOf = (e: PlanEntry) => (e.wait ? waitText(e.wait).note : undefined)

// An item's issue, its wait and the note to it, or how the file closed it.
export function itemMeta(e: PlanEntry, links?: boolean): ReactNode[] {
  const note = noteOf(e) || e.closed
  return [
    e.issue &&
      (links ? (
        <a key="issue" href={issueHref(e.issue)} className="relative z-10 font-mono text-accent hover:underline">
          #{e.issue}
        </a>
      ) : (
        <span key="issue" className="font-mono text-accent">
          #{e.issue}
        </span>
      )),
    !!e.issue && e.wait && (
      <Wrap key="wait">
        <Wait e={e} links={links} />
      </Wrap>
    ),
    note && <Wrap key="note">{links ? <Refs text={note} /> : note}</Wrap>,
  ]
}

function Stall({ p }: { p: Plan }) {
  const now = usePageClock()
  if (p.state !== 'open')
    return (
      <>
        {p.state} <Age epoch={p.at} />
      </>
    )
  if (ageOf(p.at, now) === 'now') return 'progress just now'
  return (
    <>
      no progress <Age epoch={p.at} />
    </>
  )
}

export const planHead = (p: Plan): ReactNode[] => [
  `${p.closed} of ${p.total} closed`,
  p.state === 'open' && 'open',
  <Stall key="at" p={p} />,
]

// A plan on one row: its slug and owner, the goal, how many of its items are closed, its age without progress and what it
// waits for. `owner` draws the agent; `links` as in Wait.
export function PlanLine({ p, owner, links, lead }: { p: Plan; owner?: boolean; links?: boolean; lead?: ReactNode }) {
  const m = owner ? memberOf(p.agent) : undefined
  const at = p.state === 'open' ? standsAt(p) : undefined
  const note = at && noteOf(at)
  const waits = at?.wait && [
    owner && at.n,
    <Wrap key="wait">
      <Wait e={at} links={links} />
      {note && <span className="hidden @min-[600px]:inline"> · {note}</span>}
    </Wrap>,
  ]
  return (
    <span className="flex min-w-0 items-start gap-3 px-3 py-2">
      {lead}
      {m && (
        <span className="flex w-7 flex-none justify-center pt-0.5">
          <Face m={m} runs={0} size={28} />
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-2 gap-y-0.5 @min-[600px]:grid-cols-[auto_minmax(0,1fr)_auto]">
          <span className="flex min-w-0 items-baseline gap-2 @min-[600px]:max-w-72">
            <span className="min-w-0 truncate font-mono text-title font-medium" title={p.slug}>
              {p.slug}
            </span>
            {owner && <span className="flex-none text-12 text-mute">{p.agent}</span>}
          </span>
          <span className="order-2 text-12h text-mute tabular-nums @min-[600px]:order-3 @min-[600px]:col-start-3">
            {p.closed}/{p.total}
          </span>
          {p.goal && (
            <span
              title={p.goal}
              className="order-3 col-span-2 line-clamp-2 text-12h break-words @min-[600px]:order-2 @min-[600px]:col-span-1"
            >
              {p.goal}
            </span>
          )}
        </span>
        <span className="min-w-0 items-baseline gap-x-1.5 text-meta leading-snug text-mute @min-[600px]:flex">
          <span
            className={clsx(
              '@min-[600px]:order-last @min-[600px]:ml-auto @min-[600px]:flex-none',
              waits && "after:content-['_·_'] @min-[600px]:after:content-none",
            )}
          >
            <Stall p={p} />
          </span>
          {waits && (
            <span className="@min-[600px]:min-w-0 @min-[600px]:flex-1">
              <Meta items={waits} className="inline" />
            </span>
          )}
        </span>
        <StartLine p={p} links={links} />
      </span>
    </span>
  )
}

const PlanRow = ({ p }: { p: Plan }) => (
  <li className={clsx('relative min-w-0 first:border-t-0 first:shadow-none hover:bg-hover/60', BAND, WIDE_LINE, ENTER)}>
    <a data-list-row href={plansHref(p.agent, p.slug)} aria-label={`${p.slug}, ${p.agent}`} className={OVER} />
    <PlanLine p={p} owner links />
  </li>
)

export const Triangle = ({ open }: { open: boolean }) => (
  <ChevronRight
    aria-hidden
    className={clsx('size-3.5 flex-none text-faint motion-safe:transition-transform', open && 'rotate-90')}
  />
)

type FoldProps = {
  id: string
  label: string
  icon: LucideIcon
  band?: boolean
  thin?: boolean // the band is a line in a wide list
  children: ReactNode
}

function FoldButton({ id, label, icon: Icon, band, thin, children }: FoldProps) {
  const [open, setOpen] = useFold(id)
  return (
    <div
      className={band ? clsx(BAND, 'first:border-t-0 first:shadow-none', thin && WIDE_LINE) : 'border-t border-line'}
    >
      <button
        type="button"
        data-list-row
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="mx-3 my-2 flex min-h-9 w-fit cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-hover px-3.5 text-12 text-fg phone:min-h-11"
      >
        <Icon aria-hidden className="size-3.5 flex-none" />
        {label}
        <ChevronDown aria-hidden className={clsx('size-3.5 flex-none text-faint', open && 'rotate-180')} />
      </button>
      {open && <div className="border-t border-line">{children}</div>}
    </div>
  )
}

function Rows({ plans }: { plans: Plan[] }) {
  const { shown, hidden, more } = useShown(plans)
  return (
    <>
      <ul className="@container min-w-0">
        {shown.map(p => (
          <PlanRow key={planKey(p)} p={p} />
        ))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </>
  )
}

// Every agent's plans: the open ones, then the postponed and the closed behind their folds.
function PlansList({ plans, err }: { plans: Plan[] | null; err: string }) {
  if (!plans) return err ? <Empty>{err}</Empty> : <Skeleton />
  if (!plans.length) return <Empty>No agent has a plan.</Empty>
  const { open, postponed, closed } = planGroups(plans)
  return (
    <div className="@container min-w-0">
      {open.length ? <Rows plans={open} /> : <Empty compact>No open plan.</Empty>}
      {postponed.length > 0 && (
        <FoldButton id="plans:postponed" label={`Postponed ${postponed.length}`} icon={GROUP_ICON.postponed} band thin>
          <Rows plans={postponed} />
        </FoldButton>
      )}
      {closed.length > 0 && (
        <FoldButton id="plans:closed" label={`Closed ${closed.length}`} icon={GROUP_ICON.closed} band thin>
          <Rows plans={closed} />
        </FoldButton>
      )}
    </div>
  )
}

// The list alone, as Patrol's desk draws it.
export const DeskPlans = () => <PlansList {...usePlans()} />

const ItemRow = ({ e }: { e: PlanEntry }) => {
  const meta = itemMeta(e, true)
  return (
    <li className={clsx('relative flex min-w-0 gap-2 border-t border-line px-3 py-2 first:border-t-0', ENTER)}>
      <span className="w-6 flex-none font-mono text-12h text-mute tabular-nums">{e.n}</span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className={clsx('text-12h break-words @min-[600px]:pr-28', e.done && 'text-mute')}>{e.title}</span>
        <span className="min-w-0 text-meta leading-snug text-mute">
          <span
            className={clsx(
              '@min-[600px]:absolute @min-[600px]:top-2 @min-[600px]:right-3',
              meta.some(Boolean) && "after:content-['_·_'] @min-[600px]:after:content-none",
            )}
          >
            <ItemState e={e} />
          </span>
          <Meta items={meta} className="inline" />
        </span>
      </span>
    </li>
  )
}

// A plan's items in order, the closed ones it starts with behind `Earlier N closed`.
function PlanItems({ p }: { p: Plan }) {
  const { earlier, rest } = splitItems(p.items)
  const { shown, hidden, more } = useShown(rest)
  return (
    <>
      {earlier.length > 0 && (
        <FoldButton id={'plan:earlier:' + planKey(p)} label={`Earlier ${earlier.length} closed`} icon={CircleCheck}>
          <ol className="@container">
            {earlier.map(e => (
              <ItemRow key={e.n} e={e} />
            ))}
          </ol>
        </FoldButton>
      )}
      <ol className="@container border-t border-line">
        {shown.map(e => (
          <ItemRow key={e.n} e={e} />
        ))}
      </ol>
      <ShowMore hidden={hidden} onShow={more} />
      <a
        href={memberHref(p.agent, 'memory', planFile(p.slug))}
        className="flex min-h-9 items-center gap-1.5 border-t border-line px-3 text-12 text-mute hover:bg-hover/60 hover:text-fg phone:min-h-11"
      >
        <ScrollText className="size-3.5 flex-none text-faint" />
        <span className="min-w-0 truncate font-mono">{planFile(p.slug)}</span>
      </a>
    </>
  )
}

function PlanFold({ p, start }: { p: Plan; start: boolean }) {
  const [open, setOpen] = useState(start)
  return (
    <div className={clsx('@container first-of-type:border-t-0 first-of-type:shadow-none', BAND)}>
      <button
        type="button"
        data-list-row
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={clsx('block w-full cursor-pointer text-left hover:bg-hover/60', open && 'bg-hover')}
      >
        <PlanLine
          p={p}
          lead={
            <span className="flex h-5 flex-none items-center">
              <Triangle open={open} />
            </span>
          }
        />
      </button>
      {open && <PlanItems p={p} />}
    </div>
  )
}

// One agent's plans, each opening its items: `slug` names the one open at first, else the first open one is.
export function MemberPlans({ plans, slug }: { plans: Plan[]; slug?: string }) {
  const panel = usePanel()
  const { open, postponed, closed } = planGroups(plans)
  // Kept from the first draw: a poll that reorders the plans folds none.
  const [firstKey] = useState(() => {
    const p = plans.find(x => x.slug === slug) ?? open.at(0)
    return p && planKey(p)
  })
  const first = plans.find(p => planKey(p) === firstKey)
  const named = first && first.state !== 'open' ? first : undefined
  const folds = (list: Plan[]) =>
    list.filter(p => p !== named).map(p => <PlanFold key={planKey(p)} p={p} start={p === first} />)
  const group = (title: string, state: 'postponed' | 'closed', list: Plan[]) => {
    const rows = folds(list)
    if (!rows.length) return null
    return (
      <FoldButton
        id={`plans:${plans[0].agent}:${state}`}
        label={`${title} ${rows.length}`}
        icon={GROUP_ICON[state]}
        band
      >
        {rows}
      </FoldButton>
    )
  }
  const openRows = folds(open)
  return (
    <div className={clsx('max-w-[60rem] min-w-0', panel ? 'border-b border-line' : 'card overflow-hidden')}>
      {named && <PlanFold key={planKey(named)} p={named} start />}
      {openRows.length > 0 && (
        <div className={clsx(BAND, 'first:border-t-0 first:shadow-none')}>
          <h3 className="flex items-center gap-1.5 px-3 pt-2.5 pb-1.5 text-label tracking-wide text-mute uppercase">
            <GROUP_ICON.open aria-hidden className="size-3.5 flex-none" />
            Open
          </h3>
          {openRows}
        </div>
      )}
      {group('Postponed', 'postponed', postponed)}
      {group('Closed', 'closed', closed)}
    </div>
  )
}

function OnePlan({ plans, agent, slug }: { plans: Plan[] | null; agent: string; slug: string }) {
  const p = plans?.find(x => x.agent === agent && x.slug === slug)
  if (!p) return plans ? <Empty>No such plan</Empty> : <Skeleton />
  return (
    <>
      <div className="flex min-w-0 flex-col gap-1 px-3 pb-2">
        {p.goal && <p className="text-title break-words">{p.goal}</p>}
        <Meta
          items={[
            ...planHead(p),
            <a key="who" href={memberHref(p.agent, 'plans', p.slug)} className="text-accent hover:underline">
              {p.agent}
            </a>,
          ]}
        />
        <StartLine p={p} links />
      </div>
      <PlanItems p={p} />
    </>
  )
}

// The Plans page of Lookout and the phone: every agent's plans, or one of them whole.
export function PlansPage({ agent, slug }: { agent?: string; slug?: string }) {
  const panel = usePanel()
  const { plans, err } = usePlans()
  const one = agent && slug
  return (
    <div className="flex min-w-0 flex-col border-b border-line">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title={one ? slug : 'Plans'}
          icon={ListChecks}
          meta={!one && plans?.length ? <Meta items={plansMeta(plans, true)} /> : undefined}
        />
      </div>
      {one && !(err && !plans) ? (
        <OnePlan plans={plans} agent={agent} slug={slug} />
      ) : (
        <div className="border-t border-line">
          <PlansList plans={plans} err={err} />
        </div>
      )}
    </div>
  )
}
