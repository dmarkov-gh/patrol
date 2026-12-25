import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { StewardStage } from './stage'

import type { SlotItem } from '../../sdk'

beforeEach(() => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
})
afterEach(cleanup)

const groom: SlotItem = { id: '#101', tone: 'work', items: [101], note: 'groom' }
const land: SlotItem = { id: '#95', tone: 'you', items: [95], note: 'land' }

const stage = (outside?: SlotItem[]) => (
  <BoardFixture value={testBoard()}>
    <StewardStage fresh={[]} outside={outside} stopping={false} />
  </BoardFixture>
)

describe('the steward scene', () => {
  it('lays the leader set on the grid, Run first', () => {
    const b = testBoard({
      leaders: [{ role: 'steward', name: 'Stewnick', intake: true, slots: 0, used: 0, busy: 0, cards: [], queued: 2 }],
    })
    const issue = {
      id: 21,
      category: 'bug',
      text: 'New issue',
      source: 'user',
      age: '1m',
      at: 1,
      state: 'new',
    } as const
    const { container } = render(
      <BoardFixture value={b}>
        <StewardStage fresh={[issue]} outside={[groom]} stopping={false} />
      </BoardFixture>,
    )
    const cells = [...container.querySelectorAll('[style*="grid-column"]')].map(c => c.textContent ?? '')
    expect(cells).toHaveLength(3)
    expect(cells[0]).toContain('2 queued')
    expect(cells[1]).toContain('Inbox')
    expect(cells[2]).toContain('Outside slots')
  })
})

describe('the inbox spot', () => {
  it('keeps its chips in the cell, the rest folded into +N', () => {
    const fresh = [21, 22, 23, 24, 25].map(id => ({
      id,
      category: 'bug' as const,
      text: 'New issue ' + id,
      source: 'user',
      age: '1m',
      at: 1,
      state: 'new' as const,
    }))
    const { container } = render(
      <BoardFixture value={testBoard()}>
        <StewardStage fresh={fresh} stopping={false} />
      </BoardFixture>,
    )
    expect(screen.getByText('#21')).toBeTruthy()
    expect(screen.queryByText('#22')).toBeNull()
    expect(screen.getByText('+4')).toBeTruthy()
    const chips = [...container.querySelectorAll<HTMLElement>('span.overflow-hidden')]
    expect(chips.some(c => c.style.maxHeight === '18px')).toBe(true)
  })
})

describe('the outside slots spot', () => {
  it('draws a chip for each item, in its tone, with what it does', () => {
    const { container } = render(stage([groom, land]))
    expect(screen.getByText('Outside slots')).toBeTruthy()
    expect(container.querySelector('[data-slot="#101"]')?.textContent).toBe('#101groom')
    expect(container.querySelector('[data-slot="#101"]')?.classList.contains('t-work')).toBe(true)
    expect(container.querySelector('[data-slot="#95"]')?.classList.contains('t-you')).toBe(true)
    expect(container.querySelector('[data-slot="#95"]')?.getAttribute('data-items')).toBe('95')
  })

  it('draws no spot with no item outside', () => {
    render(stage([]))
    expect(screen.queryByText('Outside slots')).toBeNull()
  })

  it('lets a chip leave when its item is gone, and the spot with the last one', async () => {
    const { container, rerender } = render(stage([groom, land]))
    rerender(stage([land]))
    await waitFor(() => expect(container.querySelector('[data-slot="#101"]')).toBeNull())
    expect(container.querySelector('[data-slot="#95"]')).not.toBeNull()
    rerender(stage([]))
    await waitFor(() => expect(screen.queryByText('Outside slots')).toBeNull())
  })
})
