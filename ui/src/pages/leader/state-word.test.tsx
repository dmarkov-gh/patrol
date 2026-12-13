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

describe('a running leader card', () => {
  it('reads working and poses busy', () => {
    const b = testBoard({ steward: { running: true } })
    const word = leaderWord(b, b.steward)
    expect(word).toEqual({ state: 'working', tone: 'work' })
    expect(leaderMood(word)).toBe('busy')
  })
})
