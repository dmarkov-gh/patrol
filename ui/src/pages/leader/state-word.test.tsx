import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { leaderMood, StateWord } from './hero'
import { leaderWord } from './leader'

describe('StateWord', () => {
  it('draws the word alone, with no dot of its own', () => {
    for (const word of [
      { state: 'working', tone: 'work' },
      { state: 'asks you', tone: 'you' },
      { state: 'idle', tone: 'idle' },
    ] as const) {
      const { container } = render(<StateWord word={word} />)
      expect(container.querySelector('.dot')).toBeNull()
      expect(container.textContent).toBe(word.state)
    }
  })
})

describe('a leader with slots taken', () => {
  const b = testBoard()
  const card = { ...(b.leaders ?? [])[0], used: 4, busy: 2, running: false }
  const word = (over: object, inHand = 0) => leaderWord(b, { ...card, ...over }, inHand).state

  it('rests or idles with nothing running, and asks when asking', () => {
    expect(word({ intake: false, asking: false })).toBe('resting')
    expect(word({ intake: true, asking: false })).toBe('idle')
    expect(word({ intake: false, asking: true })).toBe('asks you')
  })

  it('finishes with the intake off while an item or the leader runs', () => {
    expect(word({ intake: false }, 1)).toBe('finishing')
    expect(word({ intake: false, running: true })).toBe('finishing')
  })
})

describe('a running leader card', () => {
  it('reads working and poses busy', () => {
    const b = testBoard({ steward: { running: true } })
    const word = leaderWord(b, b.steward)
    expect(word).toEqual({ state: 'working', tone: 'work' })
    expect(leaderMood(word)).toBe('busy')
  })
})
