import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { PageMenuContext } from '../../ui/page-head'
import { AskRow, IntakeToggle, LeaderHero, leaderMood } from './hero'
import { leaderMeta, STEWARD } from './leader'

import type { ItemView } from '../../lib/cards'
import type { LeaderCard } from '../../lib/types'

const stream = vi.hoisted(() => {
  const handlers = new Map<string, (ev: { data: string }) => void>()
  class FakeSource {
    static CLOSED = 2
    readyState = 0
    set onmessage(fn: (ev: { data: string }) => void) {
      handlers.set('message', fn)
    }
    addEventListener(name: string, fn: (ev: { data: string }) => void) {
      handlers.set(name, fn)
    }
    close() {}
  }
  vi.stubGlobal('EventSource', FakeSource)
  return { emit: (name: string, data: unknown) => handlers.get(name)?.({ data: JSON.stringify(data) }) }
})

const drawn = vi.hoisted(() => ({ hero: vi.fn(), critter: vi.fn(), cmd: vi.fn() }))
vi.mock('../../scene/hero', async orig => ({
  ...(await orig<typeof import('../../scene/hero')>()),
  Hero: (p: unknown) => {
    drawn.hero(p)
    return null
  },
}))
vi.mock('../../scene/critter', async orig => ({
  ...(await orig<typeof import('../../scene/critter')>()),
  Critter: (p: unknown) => {
    drawn.critter(p)
    return null
  },
}))
vi.mock('../../ui/cmd', async orig => ({
  ...(await orig<typeof import('../../ui/cmd')>()),
  Cmd: (p: unknown) => {
    drawn.cmd(p)
    return null
  },
}))

describe('the leader hero on the live board', () => {
  const card: ItemView = {
    id: 1,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T1',
    state: 'working',
    waiting: {},
    shape: { plan: true, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
  }
  const head = (intake: boolean) => ({ role: STEWARD, name: 'Nick', intake, slots: 2, used: 1, busy: 1, cards: [1] })
  const counts = () => [drawn.hero, drawn.critter, drawn.cmd].map(f => f.mock.calls.length)

  beforeEach(() => {
    act(() => {
      stream.emit('message', { ...testBoard(), leaders: [head(true)], 'leaders/steward/1': card })
    })
    render(
      <>
        <LeaderHero role={STEWARD} act={{ kind: 'alone' }} word={{ state: 'working', tone: 'work' }} mood="busy" />
        <AskRow role={STEWARD} refText="#1" text="Answer it" to={[]} />
        <IntakeToggle role={STEWARD} />
      </>,
    )
  })
  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('skips a card patch it does not show', () => {
    const before = counts()
    act(() => {
      stream.emit('patch', { set: { 'leaders/steward/1': { ...card, title: 'T1 renamed' } } })
    })
    expect(counts()).toEqual(before)
  })

  it('follows a change of what it draws', () => {
    const [hero, , cmd] = counts()
    act(() => {
      stream.emit('patch', { set: { leaders: [head(false)] } })
    })
    expect(drawn.hero.mock.calls.length).toBeGreaterThan(hero)
    expect(drawn.cmd.mock.calls.length).toBeGreaterThan(cmd)
    expect(drawn.cmd.mock.lastCall?.[0]).toMatchObject({ args: { leader: STEWARD, state: 'on' } })
  })
})

describe('a leader with no recent run', () => {
  it('stays on its page while resting and goes away when idle', () => {
    const away = (state: string) => {
      render(<LeaderHero role={STEWARD} act={{ kind: 'alone' }} word={{ state, tone: 'idle' }} mood="idle" />)
      return drawn.hero.mock.lastCall?.[0].away
    }
    expect(away('resting')).toBe(false)
    cleanup()
    expect(away('idle')).toBe(true)
  })
})

describe('the leader hero menu', () => {
  it('ends its actions with the page items', () => {
    render(
      <PageMenuContext.Provider value={[{ label: 'Issues feature' }]}>
        <LeaderHero
          role={STEWARD}
          act={{ kind: 'node', id: 's', node: null }}
          word={{ state: 'idle', tone: 'idle' }}
          mood="idle"
        />
      </PageMenuContext.Provider>,
    )
    expect(drawn.hero.mock.lastCall?.[0].actions.at(-1)).toEqual({ label: 'Issues feature' })
  })
})

describe('the leader pose', () => {
  it('poses idle, busy and asks by tone', () => {
    expect(leaderMood({ state: 'idle', tone: 'idle' })).toBe('idle')
    expect(leaderMood({ state: 'working', tone: 'work' })).toBe('busy')
    expect(leaderMood({ state: 'asks you', tone: 'you' })).toBe('asks')
  })
})

describe('the leader meta', () => {
  const card = (role: string, over: Partial<LeaderCard> = {}): LeaderCard => ({
    role,
    name: role,
    intake: true,
    slots: 2,
    used: 1,
    busy: 1,
    cards: [],
    ...over,
  })

  it('says autostart for the foreman with intake on and never the slots', () => {
    expect(leaderMeta(card('foreman'))).toBe('autostart')
    expect(leaderMeta(card('foreman', { intake: false }))).toBe('')
    expect(leaderMeta(card('steward'))).toBe('')
    expect(leaderMeta(undefined)).toBe('')
  })
})
