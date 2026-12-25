import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { KindDeep, KindMessage } from '../../api/area'
import { testArea, testBoard } from '../../fixtures/test-board'
import { GridSpots } from '../../scene/spots'
import { YouSpot } from '../../scene/you-spot'
import { FOREMAN } from './leader'
import { leaderRunSpot } from './run-spot'

import type { Run } from '../../api/area'
import type { Board, LeaderCard } from '../../lib/types'

const run = (kind: string, ended?: number): Run => ({
  id: 1,
  area: FOREMAN,
  kind,
  started: 100,
  ended,
  output: { result: '', report: '' },
  outcome: {},
})

const board = ({ runs, ...over }: Partial<LeaderCard> & { runs?: Run[] } = {}): Board =>
  testBoard({
    leaders: [{ role: FOREMAN, name: 'Foreknick', intake: true, slots: 0, used: 0, busy: 0, cards: [], ...over }],
    areas: runs ? [testArea(FOREMAN, { runs })] : [],
  })

describe('leaderRunSpot', () => {
  it('shows no spot with an empty queue and no open run', () => {
    expect(leaderRunSpot(board({ runs: [run(KindMessage, 200)] }), FOREMAN)).toBe(false)
  })

  it('counts the queue alone', () => {
    render(<GridSpots spots={[leaderRunSpot(board({ queued: 3 }), FOREMAN)]} />)
    expect(screen.getByText(/3 queued/)).toBeTruthy()
    expect(screen.queryByText(/reading/)).toBeNull()
    expect(screen.getByText('Foreknick')).toBeTruthy()
    expect(screen.queryByLabelText(/ (busy|idle)$/)).toBeNull()
  })

  it('says reading for an open message run', () => {
    render(<GridSpots spots={[leaderRunSpot(board({ runs: [run(KindMessage)] }), FOREMAN)]} />)
    expect(screen.getByText(/reading/)).toBeTruthy()
    expect(screen.queryByText(/queued/)).toBeNull()
    expect(screen.getByLabelText(/ busy$/)).toBeTruthy()
  })

  it('says on a run for another run kind', () => {
    render(<GridSpots spots={[leaderRunSpot(board({ runs: [run(KindDeep)] }), FOREMAN)]} />)
    expect(screen.getByText(/on a run/)).toBeTruthy()
  })

  it('shows the run and the queue together', () => {
    render(<GridSpots spots={[leaderRunSpot(board({ runs: [run(KindMessage)], queued: 2 }), FOREMAN)]} />)
    expect(screen.getByText(/reading/)).toBeTruthy()
    expect(screen.getByText('2 queued')).toBeTruthy()
  })
})

describe('You spot for a message', () => {
  it('says the user wrote to the leader', () => {
    render(<YouSpot act={{ kind: 'comment', target: 'area:foreman', at: 1 }} />)
    expect(screen.getByText(/wrote to the leader/)).toBeTruthy()
  })
})
