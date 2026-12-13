import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Header } from '../../app/header'
import { NavFlashContext } from '../../app/nav-marks'
import { PairContext } from '../../app/wide-link'
import { testBoard } from '../../fixtures/test-board'
import { ISSUE_CATEGORIES } from '../../lib/types'
import { BoardFixture } from '../../lib/store'
import { StewardHero, Overview } from '../../features/issues'
import { IssueForm } from './issue-form'

const route = vi.hoisted(() => ({ openWide: vi.fn() }))
const api = vi.hoisted(() => ({ newIssue: vi.fn<() => Promise<boolean>>() }))

vi.mock('../../lib/route', async orig => ({ ...(await orig<typeof import('../../lib/route')>()), ...route }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

afterEach(() => {
  cleanup()
  localStorage.clear()
  api.newIssue.mockReset()
})

const LINK = { connected: true, stale: false }

describe('the steward hero', () => {
  it('draws New issue as an icon in the row and opens Worktree chat from ⋯', async () => {
    render(
      <BoardFixture value={testBoard()}>
        <StewardHero />
      </BoardFixture>,
    )
    expect(screen.queryByRole('button', { name: 'Worktree chat' })).toBeNull()

    const btn = screen.getByRole('button', { name: 'New issue' })
    expect(btn.getAttribute('title')).toBe('New issue')
    expect(btn.textContent).toBe('')
    expect(btn.querySelector('svg')).not.toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const item = within(await screen.findByRole('menu')).getByText('Worktree chat')
    expect(item.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(item)
    expect(await screen.findByLabelText('Worktree chat launch')).toBeTruthy()
  })

  it('shows the dot and flash of its nav tab', () => {
    const b = testBoard({ steward: { running: true } })
    const { container } = render(
      <NavFlashContext value={{ issues: 'ok' }}>
        <BoardFixture value={b}>
          <Header panel route={['issues']} b={b} link={LINK} onPalette={() => {}} />
          <div data-testid="hero">
            <StewardHero />
          </div>
        </BoardFixture>
      </NavFlashContext>,
    )
    const tab = container.querySelector('a[href="#/issues"] [data-now]')
    const hero = container.querySelector('[data-testid="hero"] [data-now]')
    expect(tab?.getAttribute('data-now')).toBe('ok')
    expect(hero?.getAttribute('data-now')).toBe('ok')
  })

  it('opens New issue in the panel hero when paired', () => {
    render(
      <PairContext.Provider value={{ paired: true, wideRoute: '' }}>
        <BoardFixture value={testBoard()}>
          <Overview />
        </BoardFixture>
      </PairContext.Provider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    const slot = screen.getByTestId('page-slot')
    expect(within(slot).getByPlaceholderText(/What is wrong/)).toBeTruthy()
    expect(route.openWide).not.toHaveBeenCalled()
  })
})

describe('the New issue draft', () => {
  const field = () => screen.getByPlaceholderText<HTMLTextAreaElement>(/What is wrong/)
  const kind = ISSUE_CATEGORIES[1]

  it('keeps text and kind over a remount, clears them after a send that went and keeps them after one that did not', async () => {
    localStorage.setItem('patrol:draft:issue:new:kind', JSON.stringify(kind))
    const first = render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={() => {}} />
      </BoardFixture>,
    )
    fireEvent.change(field(), { target: { value: 'the form loses my text' } })
    first.unmount()

    const onClose = vi.fn()
    render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={onClose} />
      </BoardFixture>,
    )
    expect(field().value).toBe('the form loses my text')
    expect(screen.getByRole('button', { name: /Kind/ }).textContent).toContain(kind)

    let answer: (went: boolean) => void = () => {}
    api.newIssue.mockReturnValueOnce(new Promise<boolean>(resolve => (answer = resolve)))
    const file = screen.getByRole('button', { name: 'File issue' })
    fireEvent.click(file)
    await waitFor(() => expect(api.newIssue).toHaveBeenCalledTimes(1))
    expect(file.getAttribute('aria-disabled')).toBe('true')
    answer(false)
    await waitFor(() => expect(file.getAttribute('aria-disabled')).toBeNull())
    expect(onClose).not.toHaveBeenCalled()
    expect(field().value).toBe('the form loses my text')

    api.newIssue.mockResolvedValueOnce(true)
    fireEvent.click(file)
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledTimes(1)
      expect(field().value).toBe('')
      expect(screen.getByRole('button', { name: /Kind/ }).textContent).toContain(ISSUE_CATEGORIES[0])
    })
    expect(localStorage.getItem('patrol:draft:issue:new')).toBeNull()
  })

  it('marks New issue pressed while the form is open', () => {
    render(
      <BoardFixture value={testBoard()}>
        <Overview />
      </BoardFixture>,
    )
    const btn = screen.getByRole('button', { name: 'New issue' })
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(btn)
    expect(btn.getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(btn.getAttribute('aria-pressed')).toBe('false')
  })

  it('reopens the form after a remount until Close', () => {
    const first = render(
      <BoardFixture value={testBoard()}>
        <Overview />
      </BoardFixture>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    expect(screen.queryByPlaceholderText(/What is wrong/)).not.toBeNull()
    first.unmount()

    const again = render(
      <BoardFixture value={testBoard()}>
        <Overview />
      </BoardFixture>,
    )
    expect(screen.queryByPlaceholderText(/What is wrong/)).not.toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    again.unmount()

    render(
      <BoardFixture value={testBoard()}>
        <Overview />
      </BoardFixture>,
    )
    expect(screen.queryByPlaceholderText(/What is wrong/)).toBeNull()
  })
})
