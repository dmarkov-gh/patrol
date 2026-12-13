import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { CostChip } from './cost-chip'

import type { Totals } from '../lib/cards'

const stats: Totals = {
  tokens: 259_000,
  minutes: 15,
  rounds: 4,
  asked: 1,
  wait: 0,
  asks: [{ id: 1, at: 900, wait: 0, open: true }],
  experts: { sage: { steps: 2, tokens: 5, minutes: 1 } },
}

const chip = () => screen.getByRole('button', { name: /^Usage/ })

describe('CostChip', () => {
  it('shows tokens and minutes and no panel', () => {
    render(<CostChip stats={stats} now={1000} />)
    expect(chip().textContent).toBe('259k tokens · 15 min')
    expect(screen.queryByText('Active time')).toBeNull()
  })

  it('opens the labelled rows on hover', () => {
    render(<CostChip stats={stats} now={1000} />)
    fireEvent.pointerEnter(chip())
    for (const label of ['Tokens', 'Active time', 'Rounds', 'Asks', 'sage']) {
      expect(screen.getByText(label)).toBeTruthy()
    }
    expect(screen.getByText('1 · waited 1m')).toBeTruthy()
  })

  it('opens on click and stays open', () => {
    render(<CostChip stats={stats} now={1000} />)
    fireEvent.click(chip())
    expect(screen.getByText('Rounds')).toBeTruthy()
  })

  it('opens on Enter', () => {
    render(<CostChip stats={stats} now={1000} />)
    fireEvent.keyDown(chip(), { key: 'Enter' })
    expect(screen.getByText('Rounds')).toBeTruthy()
  })

  it('renders nothing without usage', () => {
    const { container } = render(<CostChip now={1000} />)
    expect(container.innerHTML).toBe('')
  })
})
