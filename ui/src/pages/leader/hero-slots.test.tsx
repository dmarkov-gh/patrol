import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { AskRow, LeaderHero } from './hero'
import { FOREMAN, STEWARD } from './leader'

import type { LeaderCard } from '../../lib/types'
import type { SceneAct } from '../../scene/scene'

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
}))

beforeEach(() => {
  runMock.mockClear()
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
})
afterEach(cleanup)

const foreman: LeaderCard = {
  role: 'foreman',
  name: 'foreman',
  intake: true,
  slots: 3,
  used: 2,
  busy: 1,
  holders: ['K-1', 'K-2'],
  cards: [],
}

const hero = (demo?: boolean) =>
  render(
    <BoardFixture value={testBoard({ leaders: [foreman] })}>
      <LeaderHero
        role={FOREMAN}
        act={{ kind: 'alone' }}
        word={{ state: 'working', tone: 'work' }}
        mood="busy"
        slots={[
          { id: 'K-1', tone: 'you', items: [7] },
          { id: 'K-3', tone: 'fail', items: [8] },
        ]}
        demo={demo}
      />
    </BoardFixture>,
  )

describe('the leader hero slots', () => {
  it('draws the holders as sockets after the meta, in place of the slots text', () => {
    const { container } = hero()
    const sockets = screen.getByTestId('slot-sockets')
    expect(sockets.getAttribute('aria-label')).toBe('2/3 slots')
    expect(container.textContent).toContain('autostart')
    expect(container.textContent).not.toContain('2/3 slots')
  })

  it('gives a holder the tone of the page’s item, else work, and no socket to an item that holds none', () => {
    const { container } = hero()
    expect(container.querySelector('[data-slot="K-1"]')?.classList.contains('t-you')).toBe(true)
    expect(container.querySelector('[data-slot="K-1"]')?.getAttribute('data-items')).toBe('7')
    expect(container.querySelector('[data-slot="K-2"]')?.classList.contains('t-work')).toBe(true)
    expect(container.querySelector('[data-slot="K-3"]')).toBeNull()
  })

  it('draws no sockets on a demo hero', () => {
    hero(true)
    expect(screen.queryByTestId('slot-sockets')).toBeNull()
  })
})

describe('the leader hero act line', () => {
  const line = (intake: boolean, act: SceneAct = { kind: 'alone' }) => {
    const { container } = render(
      <BoardFixture value={testBoard({ leaders: [{ ...foreman, intake }] })}>
        <LeaderHero role={FOREMAN} act={act} word={{ state: 'idle', tone: 'idle' }} mood="idle" />
      </BoardFixture>,
    )
    return container.querySelector('[data-act]')?.textContent
  }

  it('says what a quiet leader waits for, or that its intake is off', () => {
    expect(line(true)).toBe('intake on · waiting for new tasks')
    cleanup()
    expect(line(false)).toBe('intake off · nothing starts')
  })

  it('keeps the page’s own line', () => {
    expect(line(true, { kind: 'alone', line: 'on K-1' })).toBe('on K-1')
  })
})

describe('the leader hero ⋯', () => {
  it('draws no ⋯ on a demo hero', () => {
    hero(true)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })
})

describe('AskRow', () => {
  it('carries its ref as data-ask, which the hero turns its critter to', () => {
    render(
      <BoardFixture value={testBoard()}>
        <AskRow role={STEWARD} refText="#96" text="Answer it" to={[]} />
      </BoardFixture>,
    )
    expect(screen.getByRole('button').getAttribute('data-ask')).toBe('#96')
  })
})
