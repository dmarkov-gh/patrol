import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { clockOf } from '../../lib/board'
import { UsagePanel, accountTone, strained } from './usage'

import type { AccountUsage } from '../../api/web'

const RESET = 1794323400

const account = (over: Partial<AccountUsage>): AccountUsage => ({
  profile: 'work',
  state: 'ok',
  threshold: 90,
  windows: [],
  ...over,
})

afterEach(cleanup)

describe('the usage panel', () => {
  it('draws a bar per window the account reports, and none for the one it lacks', () => {
    render(
      <UsagePanel
        accounts={[
          account({
            windows: [
              { name: 'five_hour', percent: 42, resets_at: RESET },
              { name: 'seven_day', percent: 91, resets_at: RESET + 3600 },
              { name: 'seven_day_overage_included', percent: 3 },
            ],
          }),
          account({ profile: 'patrol', windows: [{ name: 'seven_day', percent: 12 }] }),
        ]}
      />,
    )
    const bars = screen.getAllByRole('meter')
    expect(bars.map(b => b.getAttribute('aria-label'))).toEqual([
      'five_hour',
      'seven_day',
      'seven_day_overage_included',
      'seven_day',
    ])
    expect(screen.getByText('5h').getAttribute('title')).toBe('five_hour')
    expect(screen.getByText('Fable 7d').getAttribute('title')).toBe('seven_day_overage_included')
    expect(screen.getAllByText('7d')).toHaveLength(2)
    expect(bars.map(b => b.getAttribute('aria-valuenow'))).toEqual(['42', '91', '3', '12'])
    expect(bars.map(b => b.getAttribute('data-over'))).toEqual([null, 'true', null, null])
    expect(screen.getAllByText(/resets in/)).toHaveLength(2)
    expect(screen.queryByText(/Held by limit/)).toBeNull()
  })

  it('shows the account a profile is logged into beside its name', () => {
    render(
      <UsagePanel
        accounts={[
          account({ account: '3f2a9c1e-0000-4000-8000-000000000000' }),
          account({ profile: 'patrol', account: 'dir:/cfg/patrol' }),
        ]}
      />,
    )
    expect(screen.getByText('3f2a9c1e').getAttribute('title')).toBe('3f2a9c1e-0000-4000-8000-000000000000')
    const long = screen.getByText('dir:/cfg/patrol')
    expect(long.className).toContain('truncate')
    expect(long.getAttribute('title')).toBe('dir:/cfg/patrol')
  })

  it('reads a reset window as reset without a percent', () => {
    const windows = [{ name: 'five_hour', percent: 99, resets_at: RESET, reset: true }]
    render(<UsagePanel accounts={[account({ windows })]} />)
    const bar = screen.getByRole('meter')
    expect(bar.getAttribute('aria-valuenow')).toBe('0')
    expect(bar.getAttribute('data-over')).toBeNull()
    expect(bar.querySelector<HTMLElement>('span')?.style.width).toBe('0%')
    expect(screen.getByText('reset')).toBeTruthy()
    expect(screen.queryByText('99%')).toBeNull()
    expect(screen.queryByText(/resets in/)).toBeNull()
  })

  it('shows the age of a window not seen for over an hour', () => {
    const now = Math.floor(Date.now() / 1000)
    render(
      <UsagePanel
        accounts={[
          account({
            windows: [
              { name: 'five_hour', percent: 95, seen_at: now - 7200 },
              { name: 'seven_day', percent: 20, seen_at: now - 60 },
            ],
          }),
        ]}
      />,
    )
    expect(screen.getAllByText(/seen/)).toHaveLength(1)
    expect(screen.getByText(/seen/).textContent).toBe('seen 2h ago')
    expect(screen.getAllByRole('meter')[0]?.getAttribute('data-over')).toBe('true')
  })

  it('shows an unknown window name as it comes, truncated, with the name in its title', () => {
    const name = 'a_very_long_unknown_window_name'
    render(<UsagePanel accounts={[account({ windows: [{ name, percent: 10 }] })]} />)
    const label = screen.getByText(name)
    expect(label.className).toContain('truncate')
    expect(label.getAttribute('title')).toBe(name)
  })

  it('says a rejected account holds until its reset and what waits for it', () => {
    render(
      <UsagePanel
        accounts={[
          account({
            state: 'rejected',
            rejected_until: RESET,
            windows: [{ name: 'five_hour', percent: 100, resets_at: RESET, status: 'rejected' }],
            held: [
              { feature: 'tasks', steps: 2 },
              { feature: 'reviews', steps: 1 },
            ],
          }),
        ]}
      />,
    )
    expect(screen.getByText(`rejected · holds until ${clockOf(RESET)}`)).toBeTruthy()
    const section = screen.getByText('Held by limit').closest('section')
    if (!section) throw new Error('no Held by limit section')
    const held = within(section)
    expect(held.getByText(/Tasks/).parentElement?.textContent).toBe(`Tasks2 steps wait until ${clockOf(RESET)}`)
    expect(held.getByText(/Reviews/).parentElement?.textContent).toBe(`Reviews1 step waits until ${clockOf(RESET)}`)
    expect(held.getByText(/Issues/).parentElement?.textContent).toContain('nothing new starts')
  })

  it('names the account near its limit and an empty panel', () => {
    const { rerender } = render(
      <UsagePanel accounts={[account({ state: 'near', windows: [{ name: 'five_hour', percent: 93 }] })]} />,
    )
    expect(screen.getByText('near limit')).toBeTruthy()
    rerender(<UsagePanel accounts={[]} />)
    expect(screen.getByText(/No usage seen yet/)).toBeTruthy()
  })
})

describe('the account state', () => {
  it('counts only the accounts that are not ok, and tones them', () => {
    const list = [
      account({}),
      account({ profile: 'patrol', state: 'near' }),
      account({ profile: 'x', state: 'rejected' }),
    ]
    expect(strained(list).map(a => a.profile)).toEqual(['patrol', 'x'])
    expect(list.map(accountTone)).toEqual(['done', 'you', 'fail'])
  })
})
