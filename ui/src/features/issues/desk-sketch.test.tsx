import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { IssueDesk } from './desk'
import { BoardFixture } from '../../sdk'
import { summed, testBoard } from '../../sdk/testing'

import type { IssueRow, ItemView } from '../../sdk'

const sent = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('{"ok":true}')))
const writes = () => sent.mock.calls.filter(([, init]) => init?.method === 'POST')

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  vi.stubGlobal('innerWidth', 1280)
  vi.stubGlobal('fetch', sent)
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vi.unstubAllGlobals()
})

const press = (code: string, key = code) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key })
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
const launch = () => document.querySelector('[aria-label="Sketch launch"]')

const sketched = (id: number, sketch = 'due'): IssueRow => ({
  id,
  category: 'friction',
  text: 'Issue ' + id,
  source: 'user',
  age: '1h',
  at: 10 - id,
  state: 'working',
  flow: summed<ItemView>({
    id,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'friction',
    origin: 'user',
    title: 'Issue ' + id,
    state: 'working',
    waiting: {},
    shape: { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' },
    files: [],
    attempt: 1,
    column: 'work',
    steps: [],
    sketch,
  }),
})

const desk = (...issues: IssueRow[]) => (
  <BoardFixture.Provider
    value={testBoard({ steward: { issues, cards: issues.flatMap(i => (i.flow ? [i.flow] : [])) } })}
  >
    <IssueDesk q="" setQ={() => {}} />
  </BoardFixture.Provider>
)

describe('Sketch on the desk', () => {
  it('opens from the actions by keyboard and gives the focus back', async () => {
    render(desk(sketched(2)))
    const row = document.querySelector<HTMLElement>('[data-desk-row][aria-current]')
    expect(row).toBeTruthy()
    row?.focus()
    press('Space')
    const item = within(screen.getByRole('menu')).getByRole('menuitem', { name: /Sketch/ })
    const letter = item.textContent.replace(/Sketch.*/, '')
    press('Key' + letter.toUpperCase(), letter)
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Start'))
    expect(launch()?.contains(document.activeElement)).toBe(true)
    press('Escape')
    await waitFor(() => expect(document.activeElement).toBe(row))
    expect(screen.queryByRole('menu')).toBeNull()
    expect(writes()).toEqual([])
  })

  it('closes when its issue leaves the board instead of moving to the next one', async () => {
    const { rerender } = render(desk(sketched(2), sketched(3)))
    expect(picked()).toBe('issue:2')
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Sketch' }), { button: 0, ctrlKey: false })
    await waitFor(() => expect(launch()).toBeTruthy())
    rerender(desk(sketched(3)))
    expect(picked()).toBe('issue:3')
    await waitFor(() => expect(launch()).toBeNull())
    rerender(desk(sketched(2), sketched(3)))
    fireEvent.click(document.querySelector('[data-desk-row="issue:2"]') ?? document.body)
    expect(picked()).toBe('issue:2')
    expect(launch()).toBeNull()
    expect(writes()).toEqual([])
  })

  it.each([
    ['busy', /^Sketch: The designer has another run open/],
    ['open', /^Sketch: The designer's chat on this issue is open/],
  ])('says beside the buttons why it is off while the designer is %s', (sketch, why) => {
    render(desk(sketched(2, sketch)))
    expect(screen.getByText(why, { selector: 'p' })).toBeTruthy()
  })
})
