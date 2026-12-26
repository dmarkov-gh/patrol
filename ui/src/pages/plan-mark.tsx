import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Archive, CirclePause, ListChecks, type LucideIcon } from 'lucide-react'

import { planCounts, type Plan } from '../lib/plans'
import { ToneText } from '../rows/parts'
import { memberHref } from './patrol/feature-pages'

import type { IssueRow } from '../lib/types'

export const GROUP_ICON: Record<'open' | 'postponed' | 'closed', LucideIcon> = {
  open: ListChecks,
  postponed: CirclePause,
  closed: Archive,
}

// How many plans are open, with `order` how they are sorted, and how many wait for the user; `bare` for a row that
// has the open group's icon itself.
export function plansMeta(plans: Plan[], order?: boolean, bare?: boolean): ReactNode[] {
  const { open, yours } = planCounts(plans)
  return [
    <span key="open">
      {!bare && <GROUP_ICON.open aria-hidden className="mr-1 inline size-3.5 align-[-2px]" />}
      {`${open} open`}
    </span>,
    order && open > 1 && 'longest without progress first',
    yours > 0 && (
      <ToneText key="yours" tone="you">
        {yours} {yours === 1 ? 'waits' : 'wait'} for you
      </ToneText>
    ),
  ].filter(Boolean)
}

type Marked = Pick<IssueRow, 'source'> & { flow?: Pick<NonNullable<IssueRow['flow']>, 'plan'> }

// The plan an issue is an item of, by its owner; none for an issue no plan holds.
export function planOfIssue(i: Marked) {
  const ref = i.flow?.plan
  if (!ref || !i.source.startsWith('area:')) return undefined
  const [slug, n = ''] = ref.split(' ')
  return { slug, n, href: memberHref(i.source.slice('area:'.length), 'plans', slug) }
}

// An issue's plan and the number of its item, `plan slug · N`, linking the plan; `plain` is its text on a row that is
// itself a button. A long slug is cut before the number.
export function PlanMark({ i, plain }: { i: Marked; plain?: boolean }) {
  const plan = planOfIssue(i)
  if (!plan) return null
  const box = 'inline-flex max-w-52 flex-none items-baseline gap-1 text-meta whitespace-nowrap text-accent'
  const title = `item ${plan.n} of the plan ${plan.slug}`
  // Not `truncate`: the phone rule in index.css wraps it.
  const words = (
    <>
      <span className="flex-none">plan</span>{' '}
      <span className="min-w-0 overflow-hidden text-ellipsis whitespace-nowrap">{plan.slug}</span>{' '}
      <span className="flex-none tabular-nums">· {plan.n}</span>
    </>
  )
  if (plain)
    return (
      <span title={title} className={box}>
        {words}
      </span>
    )
  return (
    <a href={plan.href} title={title} className={clsx(box, 'relative z-10 hover:underline')}>
      {words}
    </a>
  )
}
