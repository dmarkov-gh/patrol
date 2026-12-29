import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { livePageAct, OpenLivePage } from './live-page'

import type { LivePage } from '../api/tracker'

const runMock = vi.hoisted(() => vi.fn(async (..._args: unknown[]) => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const entry = vi.hoisted(() => ({ phone: false, view: false }))
vi.mock('../lib/entry', async orig => ({
  ...(await orig<typeof import('../lib/entry')>()),
  onTailnet: () => entry.phone,
  onView: () => entry.view,
}))

const live = vi.hoisted((): { page?: unknown } => ({}))
vi.mock('../lib/store', async orig => ({
  ...(await orig<typeof import('../lib/store')>()),
  useBoard: () => ({
    state: 'running',
    commands: [],
    steward: { issues: [7, 8].map(id => ({ id, flow: { live_page: live.page } })) },
  }),
}))

const URL_UP = 'http://[::1]:7363/patrol/'

const draw = (page?: LivePage, issue = 7) => {
  live.page = page
  return render(<OpenLivePage issue={issue} />)
}

afterEach(() => {
  cleanup()
  runMock.mockClear()
  entry.phone = entry.view = false
  vi.restoreAllMocks()
})

describe('OpenLivePage', () => {
  it('links a page that is up in a tab with no handle on this one', () => {
    draw({ state: 'up', url: URL_UP })
    const link = screen.getByRole('link', { name: 'Open live page' })
    expect(link.getAttribute('href')).toBe(URL_UP)
    expect(link.getAttribute('target')).toBe('_blank')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
  })

  it.each([
    ['down', 7],
    ['failed', 8],
  ])('starts a page that is %s, says why and opens no window', async (state, id) => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    draw({ state, reason: 'vite is broken' }, id)
    const button = screen.getByRole('button', { name: 'Open live page' })
    expect(button.title).toContain('vite is broken')
    fireEvent.click(button)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-live', { id }))
    expect(open).not.toHaveBeenCalled()
  })

  it('is busy while the page starts', () => {
    draw({ state: 'starting' })
    fireEvent.click(screen.getByRole('button', { name: 'Open live page' }))
    expect(runMock).not.toHaveBeenCalled()
  })

  it('draws nothing on a phone, in the read-only view or without a live page', () => {
    const page: LivePage = { state: 'up', url: URL_UP }
    expect(draw().container.innerHTML).toBe('')
    entry.phone = true
    expect(draw(page).container.innerHTML).toBe('')
    expect(livePageAct(7, page)).toBeUndefined()
    entry.phone = false
    entry.view = true
    expect(draw(page).container.innerHTML).toBe('')
  })
})
