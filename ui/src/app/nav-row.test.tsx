import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { GarageNav } from '../features/errors'
import { ActivityNav, EngineNav, RuntimeNav } from '../features/app'
import { PairContext } from './wide-link'

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getDeliveries: () => new Promise(() => {}),
  getSubscriptions: () => new Promise(() => {}),
}))

afterEach(cleanup)

const current = (wideRoute: string) => {
  const b = testBoard()
  render(
    <PairContext.Provider value={{ paired: true, wideRoute }}>
      <GarageNav b={b} />
      <EngineNav b={b} />
      <RuntimeNav />
      <ActivityNav />
    </PairContext.Provider>,
  )
  return screen.getAllByRole('link').map(a => a.getAttribute('aria-current') === 'page')
}

describe('paired Patrol block rows', () => {
  it('open each block on its own wide page', () => {
    current('')
    expect(screen.getAllByRole('link').map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/garage',
      '#/patrol/engine',
      '#/patrol/runtime',
      '#/patrol/feature/bus/deliveries',
      '#/patrol/feature/bus/subscriptions',
      '#/patrol/feature/events/events',
    ])
  })

  it('mark only the page the wide tab shows', () => {
    const only = (i: number) => Array.from({ length: 6 }, (_, n) => n === i)
    const shown = [
      'patrol/garage',
      'patrol/engine',
      'patrol/runtime',
      'patrol/feature/bus/deliveries',
      'patrol/feature/bus/subscriptions',
      'patrol/feature/events/events',
    ]
    shown.forEach((route, i) => {
      expect(current(route)).toEqual(only(i))
      // a shown block row (the first three) collapses back to Patrol
      const link = screen.getAllByRole('link')[i]
      expect(link.getAttribute('href')).toBe(i < 3 ? '#/patrol' : '#/' + route)
      cleanup()
    })
  })

  it('mark none on the Patrol overview', () => {
    expect(current('patrol')).toEqual([false, false, false, false, false, false])
  })
})
