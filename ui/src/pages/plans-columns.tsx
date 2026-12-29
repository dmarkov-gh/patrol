import type { ReactNode } from 'react'

import { CircleCheck, FileText, LayoutGrid, type LucideIcon } from 'lucide-react'

import { unavailable } from '../app/key-echo'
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
  type Plan,
  type PlanEntry,
} from '../lib/plans'
import { goHash } from '../lib/route'
import { useHealth } from '../lib/store'
import { Meta } from '../rows/parts'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnPicks, type ColumnRow } from '../ui/columns'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { goColumn, HOME, useFoldKey } from './columns-parts'
import { memberHref, plansHref } from './patrol/feature-pages'
import { GROUP_ICON, plansMeta } from './plan-mark'
import { itemMeta, ItemState, planHead, PlanLine, StartLine, Triangle } from './plans'

import type { DeskAct } from '../ui/desk'

const ITEMS_REM = 36
const ITEMS_MIN_REM = 28 // fits beside the agent and the plans list at 1280px
const EARLIER = 'earlier'
const FOLDS = ['postponed', 'closed'] as const
const NOT_FILED = 'Not filed yet: no issue to open'
const i = 'size-3.5'

type Fold = { key: string; title: string; icon: LucideIcon; open: boolean; href: string; flip: () => void }

const foldRow = ({ key, title, icon: Icon, open, href, flip }: Fold): ColumnRow => ({
  key,
  title,
  href,
  label: open ? 'fold' : 'unfold',
  away: flip,
  line: (
    <span className="flex h-8 items-center gap-1.5 border-b border-line px-3 text-12 text-mute">
      <Triangle open={open} />
      <Icon aria-hidden className="size-3.5 flex-none" />
      {title}
    </span>
  ),
})

function ItemLine({ e }: { e: PlanEntry }) {
  return (
    <span className="flex min-w-0 gap-2 border-b border-line px-3 py-2">
      <span className="w-7 flex-none text-mute tabular-nums">{e.n}</span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span title={e.title} className={e.done ? 'line-clamp-2 break-words text-mute' : 'line-clamp-2 break-words'}>
          {e.title}
        </span>
        <Meta items={itemMeta(e)} />
      </span>
      <span className="flex-none text-12">
        <ItemState e={e} />
      </span>
    </span>
  )
}

const openItem = (e: PlanEntry) => {
  const to = itemHref(e)
  if (to) goHash(to)
  else unavailable(NOT_FILED, 'idle')
}

const enterWord = (e: PlanEntry) => {
  if (e.wait?.ask) return 'answer'
  return e.issue ? 'open issue' : 'not filed yet'
}

const itemRow = (e: PlanEntry, href: string): ColumnRow => ({
  key: e.n,
  title: e.title,
  href,
  label: enterWord(e),
  away: () => openItem(e),
  line: <ItemLine e={e} />,
})

const Note = ({ children }: { children: ReactNode }) => (
  <div className="flex min-w-0 flex-col gap-1.5 px-3 py-2.5">{children}</div>
)

function ItemBody({ e }: { e: PlanEntry }) {
  return (
    <Note>
      <p className="text-prose break-words">{e.title}</p>
      <Meta items={[<ItemState key="state" e={e} />, ...itemMeta(e, true)]} />
    </Note>
  )
}

type PlanColumnsProps = {
  id: string // of the list's column
  title: string
  href: string
  rem?: number
  shares?: boolean
  head?: ReactNode
  plans: Plan[] | null
  err: string
  owner?: boolean // the rows name the agent
  at?: string // the plan the address names, by its planKey
  picks: ColumnPicks
  hrefOf: (p: Plan) => string
  keys: ColumnKey[] // of every column
}

// The columns of plans: their list, the picked plan's items and, once the address names the plan, the picked item.
// `picks` has the row a plan opens on, the item it stands at.
export function usePlanColumns(c: PlanColumnsProps): { columns: Column[]; picks: ColumnPicks } {
  const plans = c.plans ?? []
  const groups = planGroups(plans)
  const named = plans.find(p => planKey(p) === c.at)
  const [postponed, setPostponed] = useFold('plans:postponed')
  const [closed, setClosed] = useFold('plans:closed')
  const folds = { postponed: [postponed, setPostponed] as const, closed: [closed, setClosed] as const }

  const planRow = (p: Plan): ColumnRow => ({
    key: planKey(p),
    title: p.slug,
    href: c.hrefOf(p),
    line: (
      <span className="@container block border-b border-line">
        <PlanLine p={p} owner={c.owner} />
      </span>
    ),
  })
  const rows: ColumnRow[] = groups.open.map(planRow)
  for (const state of FOLDS) {
    const list = groups[state]
    if (!list.length) continue
    const [kept, setKept] = folds[state]
    const open = kept || named?.state === state
    const title = `${state === 'closed' ? 'Closed' : 'Postponed'} ${list.length}`
    const flipGroup = () => setKept(!open)
    rows.push(foldRow({ key: 'fold:' + state, title, icon: GROUP_ICON[state], open, href: c.href, flip: flipGroup }))
    if (open) rows.push(...list.map(planRow))
  }
  const key = c.at ?? (rows.find(r => r.key === c.picks[c.id]) ?? rows.at(0))?.key
  const plan = plans.find(p => planKey(p) === key)
  const itemsId = 'items:' + key

  const { earlier, rest } = splitItems(plan?.items ?? [])
  const [earlierOpen, setEarlierOpen] = useFold('plan:earlier:' + key)
  const itemAt = c.picks[itemsId] ?? (plan && standsAt(plan)?.n)
  const unfolded = earlierOpen || earlier.some(e => e.n === itemAt)

  const none = c.plans || c.err ? <Empty>{c.err || 'No agent has a plan.'}</Empty> : <Skeleton />
  const list: Column = {
    id: c.id,
    name: 'plans',
    title: c.title,
    href: c.href,
    rem: c.rem,
    shares: c.shares,
    head: c.head,
    rows: rows.length ? rows : undefined,
    body: rows.length ? undefined : none,
    keys: c.keys,
    loading: !c.plans && !c.err,
  }
  if (!rows.length) return { columns: [list], picks: {} }
  if (!plan) {
    const gone = c.at ? 'No such plan' : 'Enter shows or hides these plans.'
    return {
      columns: [
        list,
        { id: itemsId, name: 'plan', title: 'Plan', href: c.href, min: ITEMS_MIN_REM, body: <Empty>{gone}</Empty> },
      ],
      picks: {},
    }
  }

  const href = c.hrefOf(plan)
  const item = plan.items.find(e => e.n === itemAt)
  const flip = () => setEarlierOpen(!unfolded)
  const issue = item?.issue
  const openIssue: DeskAct[] = issue
    ? [{ label: 'Open issue', icon: <LayoutGrid className={i} />, href: issueHref(issue) }]
    : []
  const items: Column = {
    id: itemsId,
    name: plan.slug,
    title: plan.slug,
    href,
    rem: ITEMS_REM,
    min: ITEMS_MIN_REM,
    head: (
      <div className="flex min-w-0 flex-col gap-0.5 px-3 py-2">
        <div className="flex min-w-0 items-baseline gap-3">
          <h2 className="min-w-0 flex-1 truncate font-medium">{plan.slug}</h2>
          <span className="flex-none text-12 text-mute">{plan.agent}</span>
        </div>
        {plan.goal && <p className="text-12h break-words">{plan.goal}</p>}
        <Meta items={planHead(plan)} />
        <StartLine p={plan} links />
      </div>
    ),
    rows: [
      ...(earlier.length
        ? [
            foldRow({
              key: EARLIER,
              title: `Earlier ${earlier.length} closed`,
              icon: CircleCheck,
              open: unfolded,
              href,
              flip,
            }),
          ]
        : []),
      ...(unfolded ? earlier : []).map(e => itemRow(e, href)),
      ...rest.map(e => itemRow(e, href)),
    ],
    keys: c.keys,
    acts: [
      ...openIssue,
      {
        label: 'Open ' + planFile(plan.slug),
        icon: <FileText className={i} />,
        href: memberHref(plan.agent, 'memory', planFile(plan.slug)),
      },
    ],
  }
  const picks = { [itemsId]: itemAt }
  if (!c.at) return { columns: [list, items], picks }
  const shown: Column = {
    id: `item:${key}:${itemAt}`,
    name: 'item',
    title: item ? 'Item ' + item.n : 'Items',
    href: '',
    body: item ? <ItemBody e={item} /> : <Empty>{earlier.length} closed items</Empty>,
  }
  return { columns: [list, items, shown], picks }
}

const LIST = 'plans'

// Every agent's plans, a plan's items and the picked item as columns under Patrol's hero; `route` is what follows the
// Plans page's own.
export function PlansColumns({ route: [agent, slug] }: { route: string[] }) {
  const { gone } = useHealth()
  const { plans, err } = usePlans()
  const at = agent && slug ? agent + '/' + slug : undefined
  const { picks, pick, hold } = useColumnPicks({ [LIST]: at })
  const fold = useFoldKey()
  const { columns, picks: opens } = usePlanColumns({
    id: LIST,
    title: 'Plans',
    href: plansHref(),
    rem: 30,
    head: !!plans?.length && (
      <div className="px-3 py-2">
        <Meta items={plansMeta(plans, true)} />
      </div>
    ),
    plans,
    err,
    owner: true,
    at,
    picks,
    hrefOf: p => plansHref(p.agent, p.slug),
    keys: [fold],
  })
  return (
    <Columns
      columns={columns}
      at={Math.min(at ? 1 : 0, columns.length - 1)}
      home={HOME}
      picks={{ ...picks, ...opens }}
      onPick={pick}
      onShow={hold}
      onGo={goColumn}
      keys={!gone}
    />
  )
}
