import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { TaskDesk } from './desk'
import { BoardFixture } from '../../sdk'
import { testArea, testBoard } from '../../sdk/testing'

const sent = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('{"ok":true}')))

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  vi.stubGlobal('innerWidth', 1280)
  vi.stubGlobal('fetch', sent)
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vi.unstubAllGlobals()
})

const press = (code: string) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code })

const BOARD = testBoard({
  groups: [
    {
      name: 'To Do',
      open: true,
      tasks: [
        {
          key: 'DEMO-110',
          summary: 'Task DEMO-110',
          status: 'To Do',
          line: '',
          tone: 'idle',
          stage: '',
          planner: false,
          workers: 0,
          repos: [],
          worktrees: [],
          news: [],
          can: { begin: true },
        },
      ],
    },
  ],
  areas: [testArea('foreman')],
})

const desk = () => (
  <BoardFixture.Provider value={BOARD}>
    <TaskDesk q="" setQ={() => {}} />
  </BoardFixture.Provider>
)

describe('the New chat dialog of the desk', () => {
  it('leaves the keys of New issue inside it to that form', () => {
    render(desk())
    press('KeyN')
    const dialog = within(screen.getByRole('dialog', { name: 'New chat' }))
    const mode = () => within(dialog.getByRole('radiogroup', { name: 'Mode' })).getByRole('radio', { checked: true })
    const lines = () => dialog.getAllByText(/ anywhere$/).map(x => x.textContent)
    const before = mode().textContent
    press('ArrowUp')
    expect(document.activeElement?.textContent).toBe('New issue')
    fireEvent.click(document.activeElement ?? document.body)
    expect(document.activeElement).toBe(dialog.getByRole('textbox'))
    expect(lines()).toEqual(['file anywhere'])
    press('Enter')
    expect(dialog.getByRole('status').textContent).toBe('No text')
    press('Tab')
    expect(document.activeElement?.textContent).toBe('friction')
    press('Escape')
    expect(document.activeElement?.textContent).toBe('New issue')
    expect(lines()).toEqual(['start anywhere'])
    expect(mode().textContent).toBe(before)
  })

  it('starts a chat by keyboard', async () => {
    render(desk())
    const row = document.querySelector<HTMLElement>('[data-desk-row][aria-current]')
    expect(row).toBeTruthy()
    row?.focus()
    press('KeyN')
    const dialog = () => screen.queryByRole('dialog', { name: 'New chat' })
    const text = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'New chat' })
    expect(document.activeElement).toBe(text)
    fireEvent.change(text, { target: { value: 'split the digest' } })
    text.setSelectionRange(0, 0)
    press('ArrowUp')
    press('ArrowUp')
    for (let n = 0; n < 3; n++) press('ArrowRight')
    expect(document.activeElement?.textContent).toBe('/task-new')
    press('ArrowDown')
    press('ArrowDown')
    text.setSelectionRange(text.value.length, text.value.length)
    press('ArrowDown')
    press('ArrowRight')
    expect(document.activeElement?.textContent).toBe('Chrome')
    press('Enter')
    const started = () =>
      sent.mock.calls.flatMap(([url, init]) =>
        url.startsWith('/patrol/api/chat/new') && init?.body instanceof URLSearchParams
          ? [init.body.get('args') ?? '']
          : [],
      )
    await waitFor(() => expect(started()).toHaveLength(1))
    expect(JSON.parse(started()[0])).toMatchObject({ text: '/task-new split the digest', browser: 'chrome' })
    await waitFor(() => expect(dialog()).toBeNull())
    expect(document.activeElement).toBe(row)
    press('KeyN')
    press('Escape')
    expect(dialog()).toBeNull()
    expect(document.activeElement).toBe(row)
  })

  it('reopens New issue after a remount, not once it was closed or filed', async () => {
    onTestFinished(() => history.replaceState(null, '', '/'))
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) =>
      url.startsWith('/patrol/api/issue/new')
        ? Promise.resolve(new Response('{"ok":true,"issue":96}'))
        : sent(url, init),
    )
    const issue = () =>
      within(screen.getByRole('dialog', { name: 'New chat' })).queryByRole('radiogroup', { name: 'Kind' })
    render(desk())
    press('KeyN')
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    fireEvent.change(within(screen.getByRole('dialog')).getAllByRole('textbox')[0], { target: { value: 'half' } })
    cleanup()
    render(desk())
    expect(issue()).toBeTruthy()
    expect(screen.getByDisplayValue('half')).toBeTruthy()
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape', code: 'Escape' })
    press('KeyN')
    expect(issue()).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    fireEvent.click(screen.getByRole('button', { name: 'File issue' }))
    await waitFor(() => expect(location.hash).toBe('#/issues/board#st-board-row-96'))
    cleanup()
    render(desk())
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
