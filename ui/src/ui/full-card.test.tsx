import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { FullCard, useCardBoard } from './full-card'

import type { Board } from '../lib/types'

// A plain function, not a spy: a spy tracks the promise it returns, and a rejection then counts as unhandled.
const card = vi.hoisted((): { asked: string[]; answer: () => Promise<unknown> } => ({
  asked: [],
  answer: () => Promise.resolve({}),
}))

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getCard: (name: string) => {
    card.asked.push(name)
    return card.answer()
  },
}))

const live = vi.hoisted((): { board: Board | null } => ({ board: null }))

vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () => live.board
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const liveChats = () => testBoard({ chats: [{ name: 'chat-live', title: 'Live chat', parked: false }] })

const Names = () => <p>{(useCardBoard()?.chats ?? []).map(c => c.name).join(',')}</p>

const page = () => (
  <FullCard name="chats" title="Chats">
    <Names />
  </FullCard>
)

beforeEach(() => {
  card.asked = []
  live.board = liveChats()
})

describe('FullCard', () => {
  it('shows a Skeleton under its PageHead until the first answer, then the card on the fetched keys', async () => {
    card.answer = () => Promise.resolve({ chats: [{ name: 'chat-fetched', title: 'Fetched', parked: false }] })
    const { container } = render(page())
    expect(screen.getByRole('heading', { level: 1, name: 'Chats' })).toBeTruthy()
    expect(container.querySelector('.shimmer')).toBeTruthy()
    expect(screen.queryByText('chat-live')).toBeNull()
    await waitFor(() => expect(screen.getByText('chat-fetched')).toBeTruthy())
    expect(container.querySelector('.shimmer')).toBeNull()
    expect(card.asked[0]).toBe('chats')
  })

  it('says why when the first request fails, and draws no card', async () => {
    card.answer = () => Promise.reject(new Error('patrol is not running'))
    render(page())
    await waitFor(() => expect(screen.getByText('patrol is not running')).toBeTruthy())
    expect(screen.queryByText('chat-live')).toBeNull()
  })

  it('keeps the fetched keys when a reload fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    card.answer = () => Promise.resolve({ chats: [{ name: 'chat-fetched', title: 'Fetched', parked: false }] })
    render(page())
    await waitFor(() => expect(screen.getByText('chat-fetched')).toBeTruthy())
    card.answer = () => Promise.reject(new Error('down'))
    await vi.advanceTimersByTimeAsync(10500)
    expect(card.asked).toHaveLength(2)
    expect(screen.getByText('chat-fetched')).toBeTruthy()
    vi.useRealTimers()
  })

  it('fetches again when a fetched key moves on the live board, and not when another one does', async () => {
    card.answer = () => Promise.resolve({ chats: [{ name: 'chat-fetched', title: 'Fetched', parked: false }] })
    const { rerender } = render(page())
    await waitFor(() => expect(screen.getByText('chat-fetched')).toBeTruthy())
    expect(card.asked).toHaveLength(1)
    live.board = live.board && { ...live.board, state: 'busy' }
    rerender(page())
    await new Promise(r => setTimeout(r, 20))
    expect(card.asked).toHaveLength(1)
    live.board = { ...liveChats(), chats: [] }
    rerender(page())
    await waitFor(() => expect(card.asked).toHaveLength(2))
  })

  it('reads the live board outside a full page', () => {
    render(<Names />)
    expect(screen.getByText('chat-live')).toBeTruthy()
  })
})
