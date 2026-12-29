import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { Header } from '../../app/header'
import { NavFlashContext } from '../../app/nav-marks'
import { CategoryBug, CategoryFriction, CategorySecurity } from '../../api/tracker'
import { testBoard } from '../../fixtures/test-board'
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

  it('keeps New issue in ⋯ alone in Bridge', async () => {
    const width = window.innerWidth
    Reflect.set(globalThis, 'innerWidth', 1280)
    onTestFinished(() => void Reflect.set(globalThis, 'innerWidth', width))
    render(
      <BoardFixture value={testBoard()}>
        <StewardHero />
      </BoardFixture>,
    )
    expect(screen.queryByRole('button', { name: 'New issue' })).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(within(await screen.findByRole('menu')).getByText('New issue')).toBeTruthy()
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

  it.each([
    ['gives a judging deputy a spot', [{ ask: 1, item: 2, title: 'T', approver: 'sage', since: 0 }], true],
    ['keeps an idle deputy out', undefined, false],
  ])('%s in Lookout’s hero, the mascot in place', (_, judging, spot) => {
    Reflect.set(globalThis, 'innerWidth', 390)
    const deputy = { level: '1', levels: [], today_tokens: 0, judging }
    const { container } = render(
      <BoardFixture value={testBoard({ deputy })}>
        <StewardHero />
      </BoardFixture>,
    )
    expect(!!container.querySelector('[data-testid="spot"] a[href$="#steward-deputy"]')).toBe(spot)
    expect(container.querySelector('[data-home] [data-swap="deputy"]')).toBeNull()
    expect(container.querySelector('[data-home] a[href$="#steward-deputy"]')).toBeNull()
  })

  it('opens New issue in the panel hero', () => {
    render(
      <BoardFixture value={testBoard()}>
        <Overview q="" setQ={() => {}} />
      </BoardFixture>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    const slot = screen.getByTestId('page-slot')
    expect(within(slot).getByPlaceholderText(/What is wrong/)).toBeTruthy()
    expect(route.openWide).not.toHaveBeenCalled()
  })
})

describe('the New issue draft', () => {
  const field = () => screen.getByPlaceholderText<HTMLTextAreaElement>(/What is wrong/)
  const select = () => screen.getByRole<HTMLSelectElement>('combobox', { name: 'Other kind' })
  const radio = (name: string) => screen.getByRole('radio', { name })
  const checked = (name: string) => radio(name).getAttribute('aria-checked')

  it.each([
    ['friction by default despite a stale stored bug', () => {}, CategoryFriction],
    ['bug by one click', () => fireEvent.click(radio(CategoryBug)), CategoryBug],
    [
      'another kind from the select',
      () => fireEvent.change(select(), { target: { value: CategorySecurity } }),
      CategorySecurity,
    ],
  ])('sends %s', async (_, pick, sent) => {
    localStorage.setItem('patrol:draft:issue:new:kind', JSON.stringify(CategoryBug))
    api.newIssue.mockResolvedValueOnce(true)
    render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={() => {}} />
      </BoardFixture>,
    )
    fireEvent.change(field(), { target: { value: 'the form loses my text' } })
    expect(field().compareDocumentPosition(radio(CategoryFriction)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    pick()
    fireEvent.click(screen.getByRole('button', { name: 'File issue' }))
    await waitFor(() => expect(api.newIssue).toHaveBeenCalledWith(sent, 'the form loses my text', []))
  })

  it('keeps text and kind over a remount, clears them after a send that went and keeps them after one that did not', async () => {
    const first = render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={() => {}} />
      </BoardFixture>,
    )
    fireEvent.change(field(), { target: { value: 'the form loses my text' } })
    fireEvent.click(radio(CategoryBug))
    first.unmount()

    const onClose = vi.fn()
    render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={onClose} />
      </BoardFixture>,
    )
    expect(field().value).toBe('the form loses my text')
    expect(checked(CategoryBug)).toBe('true')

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
      expect(checked(CategoryFriction)).toBe('true')
    })
    expect(localStorage.getItem('patrol:draft:issue:new')).toBeNull()
  })

  it('files by keyboard in Bridge', async () => {
    const width = window.innerWidth
    Reflect.set(globalThis, 'innerWidth', 1280)
    onTestFinished(() => void Reflect.set(globalThis, 'innerWidth', width))
    api.newIssue.mockResolvedValueOnce(true)
    render(
      <BoardFixture value={testBoard()}>
        <IssueForm onClose={() => {}} />
      </BoardFixture>,
    )
    const press = (code: string, more: KeyboardEventInit = {}) =>
      fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, ...more })
    field().focus()
    fireEvent.change(field(), { target: { value: 'the form loses my text' } })
    press('Enter', { shiftKey: true })
    const at = () => document.activeElement?.textContent
    const first = [...select().options].findIndex(o => !o.disabled)
    press('ArrowDown')
    expect(at()).toBe('friction')
    press('ArrowRight')
    expect(at()).toBe('bug')
    press('ArrowRight')
    expect(document.activeElement).toBe(select())
    expect(select().selectedIndex).toBe(first)
    press('ArrowLeft')
    expect(at()).toBe('bug')
    expect(screen.getByRole('radio', { checked: true }).textContent).toBe('bug')
    press('ArrowRight')
    press('ArrowRight')
    expect(select().selectedIndex).toBe(first + 1)
    press('ArrowDown')
    press('ArrowUp')
    expect(document.activeElement).toBe(select())
    const picked = select().value
    expect(api.newIssue).not.toHaveBeenCalled()
    press('Enter')
    await waitFor(() => expect(api.newIssue).toHaveBeenCalledWith(picked, 'the form loses my text', []))
  })

  it('marks New issue pressed while the form is open', () => {
    render(
      <BoardFixture value={testBoard()}>
        <Overview q="" setQ={() => {}} />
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
        <Overview q="" setQ={() => {}} />
      </BoardFixture>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    expect(screen.queryByPlaceholderText(/What is wrong/)).not.toBeNull()
    first.unmount()

    const again = render(
      <BoardFixture value={testBoard()}>
        <Overview q="" setQ={() => {}} />
      </BoardFixture>,
    )
    expect(screen.queryByPlaceholderText(/What is wrong/)).not.toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    again.unmount()

    render(
      <BoardFixture value={testBoard()}>
        <Overview q="" setQ={() => {}} />
      </BoardFixture>,
    )
    expect(screen.queryByPlaceholderText(/What is wrong/)).toBeNull()
  })
})
