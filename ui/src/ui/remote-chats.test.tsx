// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { RemoteChats } from './remote-chats'

import type { SessionRow } from '../api/web'

afterEach(cleanup)

const chat = (name: string, extra: Partial<SessionRow> = {}): SessionRow => ({
  name,
  kind: 'chat',
  state: 'running',
  remote: true,
  ...extra,
})

const links = () => screen.queryAllByRole('link').map(a => a.getAttribute('href'))
const toggle = () => fireEvent.click(screen.getByRole('button'))

describe('RemoteChats', () => {
  it('links the session with a bridge and the list without one, naming the chat', () => {
    render(<RemoteChats sessions={[chat('chat-1', { bridge: 'session_abc' }), chat('chat-2')]} />)
    toggle()
    expect(links()).toEqual(['https://claude.ai/code/session_abc', 'https://claude.ai/code'])
    expect(screen.getByText('pick chat-2')).toBeTruthy()
    expect(screen.queryByText('pick chat-1')).toBeNull()
  })

  it('names the profile of a row that has one', () => {
    const { container } = render(<RemoteChats sessions={[chat('chat-1', { profile: 'work' }), chat('chat-2')]} />)
    toggle()
    const lines = [...container.querySelectorAll('.text-meta')].map(e => e.textContent)
    expect(lines).toEqual(['running · work · pick chat-1', 'running · pick chat-2'])
  })

  it('draws nothing without a running remote chat', () => {
    const rows = [chat('chat-1', { state: 'parked' }), chat('chat-2', { remote: false })]
    expect(render(<RemoteChats sessions={rows} />).container.innerHTML).toBe('')
  })

  it('opens and closes the list from the count row', () => {
    render(<RemoteChats sessions={[1, 2, 3, 4].map(n => chat(`chat-${n}`))} />)
    const row = screen.getByRole('button', { name: '4 chats · Remote Control' })
    expect([row.getAttribute('aria-expanded'), links().length]).toEqual(['false', 0])
    toggle()
    expect([row.getAttribute('aria-expanded'), links().length]).toEqual(['true', 4])
    toggle()
    expect([row.getAttribute('aria-expanded'), links().length]).toEqual(['false', 0])
  })

  it('counts a lone chat in the singular', () => {
    render(<RemoteChats sessions={[chat('chat-1')]} />)
    expect(screen.getByRole('button', { name: '1 chat · Remote Control' })).toBeTruthy()
  })
})
