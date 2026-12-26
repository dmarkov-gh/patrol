import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { PlanMark } from './plan-mark'
import { MemberPlans, PlansPage } from './plans'

import type { Plan } from '../lib/plans'

const hold = vi.hoisted((): { plans: Plan[] } => ({ plans: [] }))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getPlans: () => Promise.resolve(hold.plans),
}))

const NOW = Math.floor(Date.now() / 1000)

const plan = (slug: string, over: Partial<Plan> = {}): Plan => ({
  agent: 'guard',
  slug,
  state: 'open',
  closed: 0,
  total: 1,
  at: NOW - 86400,
  items: [],
  ...over,
})

const POND = plan('pond', {
  total: 3,
  items: [
    { n: '1', title: 'Count the fish', issue: 41, state: 'asking', wait: { kind: 'user', ask: 7 } },
    {
      n: '2',
      title: 'Clean the reeds',
      issue: 42,
      state: 'landed',
      wait: { kind: 'check', text: 'check', due: NOW + 7230 },
    },
    { n: '3', title: 'Fill it', wait: { kind: 'unfiled' } },
  ],
})

const open = (slug?: string) =>
  render(
    <PanelContext.Provider value={true}>
      <PlansPage agent={slug && 'guard'} slug={slug} />
    </PanelContext.Provider>,
  )
const row = (title: string) => screen.getByText(title).closest('li')

beforeEach(() => localStorage.clear())
afterEach(cleanup)

it('shows what each item waits for, the user’s wait as a link to its ask', async () => {
  hold.plans = [POND]
  open('pond')
  const ask = await screen.findByRole('link', { name: 'waits for your answer' })
  expect(ask.getAttribute('href')).toBe('#/issues/issue/41#steward-move')
  expect(row('Clean the reeds')?.textContent).toMatch(/#42.*check in 2h/)
  expect(row('Fill it')?.textContent).toContain('not filed yet')
  expect(row('Fill it')?.querySelector('a')).toBeNull()
})

it('says a check is due now once its time has come', async () => {
  hold.plans = [
    plan('pond', {
      items: [{ n: '1', title: 'Fill it', issue: 42, wait: { kind: 'check', text: 'check', due: NOW - 60 } }],
    }),
  ]
  open('pond')
  await screen.findByText('Fill it')
  expect(row('Fill it')?.textContent).toMatch(/check now/)
})

it('keeps the plan an agent’s page opened on open when a poll reorders the plans', () => {
  const [a, b] = ['pond', 'reeds'].map(x => plan(x, { items: [{ n: '1', title: 'Work on ' + x }] }))
  const { rerender } = render(<MemberPlans plans={[a, b]} />)
  const shown = () => [!!screen.queryByText('Work on pond'), !!screen.queryByText('Work on reeds')]
  expect(shown()).toEqual([true, false])
  rerender(<MemberPlans plans={[b, a]} />)
  expect(shown()).toEqual([true, false])
})

it('keeps the postponed and the closed plans folded until opened', async () => {
  hold.plans = [POND, plan('reeds', { state: 'postponed' }), plan('ducks', { state: 'closed' })]
  open()
  const shown = () => screen.queryAllByRole('link', { name: /, guard$/ }).map(a => a.getAttribute('href'))
  await waitFor(() => expect(shown()).toEqual(['#/patrol/plans/guard/pond']))
  fireEvent.click(screen.getByRole('button', { name: 'Postponed 1' }))
  fireEvent.click(screen.getByRole('button', { name: 'Closed 1' }))
  expect(shown()).toEqual(['pond', 'reeds', 'ducks'].map(x => '#/patrol/plans/guard/' + x))
})

it('says when a postponed plan starts, or that its file does not', () => {
  const later = (slug: string, until?: string) => plan(slug, { state: 'postponed', until })
  render(<MemberPlans plans={[later('reeds', 'when #12 lands'), later('ducks')]} slug="reeds" />)
  fireEvent.click(screen.getByRole('button', { name: 'Postponed 1' }))
  const of = (slug: string) => screen.getByText(slug).closest('button')?.textContent
  expect(of('reeds')).toContain('when #12 lands')
  expect(of('ducks')).toContain('no start condition set')
})

it('says so when no agent has a plan', async () => {
  hold.plans = []
  open()
  expect(await screen.findByText('No agent has a plan.')).toBeTruthy()
})

it('marks an issue of a plan with its item and leaves any other bare', () => {
  const of = (source: string, plan?: string) => ({ source, flow: { plan } })
  const { container, rerender } = render(<PlanMark i={of('area:guard', 'pond 3')} />)
  expect(container.querySelector('a')?.getAttribute('href')).toBe('#/patrol/critters/guard/plans/pond')
  expect(container.textContent).toBe('plan pond · 3')
  rerender(<PlanMark i={of('area:guard')} />)
  expect(container.innerHTML).toBe('')
})
