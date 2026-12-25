import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { BoardFixture } from '../lib/store'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { Changes } from './changes'
import { WALK_MOVE } from './walk'

import type { ItemView } from '../lib/cards'
import type { Board, IssueRow, LeaderCard } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const review = { id: 1, kind: 'review', title: 'Fix the thing', column: 'pick', extra: { author: 'ann' } } as ItemView
const inspector: LeaderCard = {
  role: 'inspector',
  name: 'Inspnick',
  intake: true,
  slots: 2,
  used: 1,
  busy: 0,
  cards: [review],
}

const landed: IssueRow = {
  id: 7,
  category: 'bug',
  text: 'Landed change',
  source: 'user',
  age: '1h',
  at: 1,
  state: 'done',
  closed_at: 500,
}

const upHalf = () => screen.getByRole('button', { name: /^(Available|New|Installed)/ })

describe('Changes', () => {
  it('spins with the restart title while a reload from the sidebar runs, and disables Update', () => {
    const b = testBoard({
      stale: true,
      built_at: 100,
      commands: [{ cmd: 'reload', state: 'running', detail: 'waiting for #3 checks' }],
    })
    render(
      <BoardFixture.Provider value={b}>
        <Changes b={b} />
      </BoardFixture.Provider>,
    )
    const up = screen.getByRole('button', { name: 'patrol restarting: waiting for #3 checks' })
    expect(up.querySelector('svg.animate-spin')).not.toBeNull()
    fireEvent.click(up)
    expect(screen.getByRole('menuitem', { name: 'Update' }).getAttribute('data-disabled')).not.toBeNull()
  })

  it('is amber when behind main', () => {
    render(<Changes b={testBoard({ stale: true, built_at: 100 })} />)
    expect(upHalf().className).toContain('t-you')
    expect(upHalf().getAttribute('title')).toBe('Available')
  })

  it('is green when updated but unread, neutral when read', () => {
    const issues = [landed]
    const { unmount } = render(<Changes b={testBoard({ built_at: 100, steward: { issues } })} />)
    expect(upHalf().className).toContain('t-done')
    expect(upHalf().getAttribute('title')).toBe('New: 1')
    unmount()
    render(<Changes b={testBoard({ built_at: 1000, steward: { issues } })} />)
    expect(upHalf().className).toContain('t-idle')
    expect(upHalf().getAttribute('title')).toBe('Installed')
  })

  it('names the older group Installed in every state', () => {
    const fresh = { ...landed, id: 8, closed_at: 600 }
    const old = { ...landed, id: 9, closed_at: 50 }
    for (const [head, board] of [
      ['Available', testBoard({ stale: true, built_at: 100, steward: { issues: [fresh, old], pending: [8] } })],
      ['New', testBoard({ built_at: 100, steward: { issues: [fresh, old] } })],
      ['Installed', testBoard({ built_at: 1000, steward: { issues: [landed] } })],
    ] as const) {
      localStorage.clear()
      const { unmount } = render(<Changes b={board} />)
      fireEvent.click(upHalf())
      expect(screen.getAllByText(head).length).toBeGreaterThan(0)
      expect(screen.getAllByText('Installed')).toHaveLength(1)
      expect(screen.queryByText('Earlier')).toBeNull()
      unmount()
    }
  })

  it('lists the pending issues of a stale board under Available, the rest under Installed', () => {
    const issues = [
      { ...landed, id: 7, text: 'Pending change', closed_at: 600 },
      { ...landed, id: 8, text: 'Installed change', closed_at: 400 },
    ]
    render(<Changes b={testBoard({ stale: true, built_at: 100, steward: { issues, pending: [7] } })} />)
    fireEvent.click(screen.getByRole('button', { name: 'Available: 1' }))
    const rows = screen.getAllByRole('menuitem').map(r => r.textContent ?? '')
    const pending = rows.findIndex(t => t.includes('Pending change'))
    expect(pending).toBeGreaterThanOrEqual(0)
    expect(rows.findIndex(t => t.includes('Installed change'))).toBeGreaterThan(pending)
    expect(screen.getByText('Installed')).toBeTruthy()
  })

  it('shows an Updates row s changed note in place of the result bullets', () => {
    const issues = [{ ...landed, changed_note: 'it reconnects', result_plain: 'a bullet' }]
    render(<Changes b={testBoard({ built_at: 100, steward: { issues } })} />)
    fireEvent.click(upHalf())
    expect(screen.getByText('it reconnects')).toBeTruthy()
    expect(screen.queryByText('a bullet')).toBeNull()
  })

  it('lists a landed pending issue under Available on a stale board', () => {
    const issue: IssueRow = { ...landed, id: 9, text: 'Landed only', state: 'landed', closed_at: undefined }
    render(<Changes b={testBoard({ stale: true, built_at: 100, steward: { issues: [issue], pending: [9] } })} />)
    expect(upHalf().getAttribute('title')).toBe('Available: 1')
    fireEvent.click(upHalf())
    const row = screen.getAllByRole('menuitem').find(r => r.textContent?.includes('Landed only'))
    expect(row?.textContent).toContain('landed')
    expect(screen.getByText('Available').textContent).toContain('1')
  })

  const waiting = (id: number, updated: number, open: boolean) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({
      ...landed,
      id,
      text: `Waiting ${id}`,
      state: 'landed',
      closed_at: undefined,
      flow: {
        updated,
        actions: open ? [{ id: 1, at: 1, text: 'look', state: 'open', agent: 'steward', bind: 'after:reload' }] : [],
      },
    }) as unknown as IssueRow
  const rowOf = (text: string) => screen.getAllByRole('menuitem').find(r => r.textContent?.includes(text))

  it('lists a landed issue with an open check under Installed with checks pending', () => {
    const issue = waiting(11, 200, true)
    render(<Changes b={testBoard({ built_at: 1000, steward: { issues: [issue] } })} />)
    fireEvent.click(upHalf())
    expect(screen.getByText('Installed')).toBeTruthy()
    expect(rowOf('Waiting 11')?.textContent).toContain('checks pending')
  })

  it('lists a fresh landed issue with an open check under New', () => {
    const issue = waiting(12, 2000, true)
    render(<Changes b={testBoard({ built_at: 1000, steward: { issues: [issue] } })} />)
    expect(upHalf().getAttribute('title')).toBe('New: 1')
    fireEvent.click(upHalf())
    expect(screen.getByText('New')).toBeTruthy()
    expect(rowOf('Waiting 12')?.textContent).toContain('checks pending')
  })

  it('leaves out a landed issue without open checks', () => {
    render(<Changes b={testBoard({ built_at: 1000, steward: { issues: [waiting(13, 2000, false)] } })} />)
    fireEvent.click(upHalf())
    expect(screen.queryByText(/Waiting 13/)).toBeNull()
  })

  it('explains the update when a stale board names nothing', () => {
    render(<Changes b={testBoard({ stale: true, built_at: 100, steward: { issues: [], pending: [] }, ahead: [] })} />)
    fireEvent.click(upHalf())
    expect(screen.getByText(/main has changes under app\/, ui\/ or cmux\/ this build lacks/)).toBeTruthy()
    expect(screen.getByText('Update')).toBeTruthy()
  })

  it('says why new work waits while a critical reload is pending, and only Update for a plain one', () => {
    const critical = { since: 1, issue: 7, critical: true }
    const { unmount } = render(<Changes b={testBoard({ stale: true, built_at: 100, reload: critical })} />)
    fireEvent.click(upHalf())
    expect(screen.getByText('Reload after #7: new work waits for it')).toBeTruthy()
    expect(screen.getByText('Update')).toBeTruthy()
    unmount()
    render(<Changes b={testBoard({ stale: true, built_at: 100, reload: { since: 1, issue: 7 } })} />)
    fireEvent.click(upHalf())
    expect(screen.queryByText(/new work waits/)).toBeNull()
    expect(screen.getByText('Update')).toBeTruthy()
  })

  it('hides the hand half at zero and shows its count otherwise', () => {
    const { unmount } = render(<Changes b={testBoard()} />)
    expect(screen.queryByRole('button', { name: /^Your move/ })).toBeNull()
    unmount()
    render(<Changes b={testBoard({ leaders: [inspector] })} />)
    expect(screen.getByRole('button', { name: 'Your move: 1' })).toBeTruthy()
  })

  it('does not count a researching task in the hand half', () => {
    const task = { key: 'K-1', stage: 'research', line: 'research', tone: 'work', planner: true }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const groups = [{ name: 'Tasks', tasks: [task] }] as unknown as Board['groups']
    render(<Changes b={testBoard({ groups })} />)
    expect(screen.queryByRole('button', { name: /^Your move/ })).toBeNull()
  })

  it('switches between Your move and Updates in one menu, Update visible on the Updates tab', () => {
    render(<Changes b={testBoard({ stale: true, built_at: 100, leaders: [inspector] })} />)
    fireEvent.click(screen.getByRole('button', { name: 'Your move: 1' }))
    expect(screen.getByText(/Fix the thing/)).toBeTruthy()
    expect(screen.queryByText('Update')).toBeNull()
    expect(screen.getAllByRole('menu')).toHaveLength(1)

    fireEvent.click(screen.getByRole('tab', { name: /Updates/ }))
    expect(screen.getByText('Update')).toBeTruthy()
    expect(screen.queryByText(/Fix the thing/)).toBeNull()

    fireEvent.click(screen.getByRole('tab', { name: /Your move/ }))
    expect(screen.getByText(/Fix the thing/)).toBeTruthy()
  })

  // The walk's own menu stops above its bar, which keeps Next in reach.
  it.each([
    { name: 'opens as a full-width sheet under the header', walk: false, want: '650px' },
    { name: 'ends the walk’s sheet above the walk bar', walk: true, want: '550px' },
  ])('$name', ({ walk, want }) => {
    const column = document.createElement('div')
    column.id = 'column'
    const header = document.createElement('header')
    const bar = document.createElement('div')
    bar.dataset.walkBar = ''
    column.append(header, bar)
    document.body.appendChild(column)
    const rect = (r: Partial<DOMRect>): DOMRect => {
      const o = { x: 0, y: 0, left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0, ...r }
      return { ...o, toJSON: () => o }
    }
    const spy = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      if (this === column) return rect({ left: 100, right: 900, width: 800, bottom: 700 })
      if (this === header) return rect({ bottom: 50 })
      if (this === bar) return rect({ top: 600 })
      return rect({ left: 800, bottom: 40 })
    })
    try {
      const b = testBoard({ stale: true, built_at: 100, leaders: [inspector] })
      render(<Changes b={b} />, { container: header.appendChild(document.createElement('div')) })
      if (walk) act(() => void dispatchEvent(new CustomEvent(WALK_MOVE, { detail: 'review1' })))
      else fireEvent.click(upHalf())
      const menu = screen.getByRole('menu')
      expect(menu.className).not.toContain('w-[min(414px')
      expect(menu.className).not.toContain('max-h-[70vh]')
      expect(menu.className).not.toContain('rounded-xl')
      expect(menu.style.width).toBe('800px')
      expect(menu.style.height).toBe(want)
    } finally {
      spy.mockRestore()
      column.remove()
    }
  })

  it.each([
    { name: 'caps the sheet at 60rem in Bridge', column: 1600, row: 1500, anchor: 1400, want: '960px' },
    { name: 'keeps the Bridge sheet inside the column', column: 1280, row: 776, anchor: 700, want: '768px' },
  ])('$name', ({ column: w, row: r, anchor: a, want }) => {
    Reflect.set(globalThis, 'innerWidth', w)
    const column = document.createElement('div')
    column.id = 'column'
    const header = document.createElement('header')
    const row = document.createElement('div')
    header.appendChild(row)
    column.appendChild(header)
    document.body.appendChild(column)
    const rect = (r: Partial<DOMRect>): DOMRect => {
      const o = { x: 0, y: 0, left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0, ...r }
      return { ...o, toJSON: () => o }
    }
    const spy = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      if (this === column) return rect({ left: 0, right: w, width: w, bottom: 700 })
      if (this === header) return rect({ bottom: 50 })
      if (this === row) return rect({ right: r })
      return rect({ left: a, bottom: 40 })
    })
    try {
      render(<Changes b={testBoard({ stale: true, built_at: 100 })} />, { container: row })
      fireEvent.click(upHalf())
      expect(screen.getByRole('menu').style.width).toBe(want)
    } finally {
      spy.mockRestore()
      column.remove()
    }
  })

  it('notes the sheet fit on open and on resize in the update trail', () => {
    freezeTrailClock()
    const noted = () => Number(updateTrail().split('Changes.fit×')[1]?.split(',')[0] ?? 0)
    const before = noted()
    render(<Changes b={testBoard({ stale: true, built_at: 100 })} />)
    fireEvent.click(upHalf())
    const opened = noted()
    expect(opened).toBeGreaterThan(before)
    fireEvent(window, new Event('resize'))
    expect(noted()).toBe(opened + 1)
  })

  it('keeps the menu closed while a panel is narrower than the column', () => {
    vi.stubGlobal('innerWidth', 380)
    try {
      render(<Changes b={testBoard({ stale: true, built_at: 100 })} />)
      fireEvent.click(upHalf())
      expect(screen.queryByRole('tab', { name: /Updates/ })).toBeNull()
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

// A test above unstubs every global, the setup's ResizeObserver among them.
const stubResize = () =>
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )

describe('the keys of Your move and Updates', () => {
  beforeEach(stubResize)

  const tab = () => screen.queryByRole('tab', { selected: true })?.textContent
  const draw = (keys: boolean, b = testBoard({ leaders: [inspector] })) =>
    render(
      <>
        <button>held</button>
        <textarea />
        <Changes b={b} caps={keys} keys={keys} />
      </>,
    )
  const press = (code: string, key: string, target: Element = document.body) => fireEvent.keyDown(target, { code, key })

  it.each([
    ['KeyM', 'm', /^Your move/, testBoard({ leaders: [inspector] })],
    ['KeyM', 'ь', /^Your move/, testBoard()],
    ['KeyU', 'u', /^Updates/, testBoard()],
    ['KeyU', 'г', /^Updates/, testBoard()],
  ])('opens on %s typed as %s and hands the focus back on Esc', async (code, key, open, b) => {
    draw(true, b)
    const held = screen.getByRole('button', { name: 'held' })
    held.focus()
    press(code, key, held)
    expect(tab()).toMatch(open)
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape', code: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    expect(document.activeElement).toBe(held)
  })

  it.each(['KeyM', 'KeyU'])('stays closed on a repeat of %s', code => {
    draw(true)
    expect(fireEvent.keyDown(document.body, { code, repeat: true })).toBe(false)
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it.each([
    ['puts the page back where it was on Esc', false, 300],
    ['leaves the scroll of another page alone', true, 0],
  ])('%s', async (_, moves, want) => {
    location.hash = '#/issues'
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
      const page = this.closest('main')
      if (page) page.scrollTop = 0
    })
    render(
      <main>
        <header>
          <Changes b={testBoard()} caps keys />
        </header>
        <button>held</button>
      </main>,
    )
    const main = screen.getByRole('main')
    const held = screen.getByRole('button', { name: 'held' })
    main.scrollTop = 300
    held.focus()
    press('KeyU', 'u', held)
    expect(main.scrollTop).toBe(0)
    if (moves) location.hash = '#/reviews'
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape', code: 'Escape' })
    await waitFor(() => expect(document.activeElement).toBe(held))
    expect(main.scrollTop).toBe(want)
    scroll.mockRestore()
    location.hash = ''
  })

  const focused = () => document.activeElement?.textContent ?? ''

  it.each([
    ['m with a waiting row', 'KeyM', testBoard({ leaders: [inspector] }), /Fix the thing/],
    ['u with a landed row', 'KeyU', testBoard({ built_at: 100, steward: { issues: [landed] } }), /Landed change/],
    ['u on a behind board with Update alone', 'KeyU', testBoard({ stale: true, built_at: 100 }), /^Updates/],
    ['m with an empty Your move', 'KeyM', testBoard(), /^Your move/],
  ])('focuses the first row, else the tab: %s', async (_, code, b, want) => {
    draw(true, b)
    press(code, '')
    await waitFor(() => expect(focused()).toMatch(want))
  })

  it('switches tabs inside the menu and keeps arrows off the tabs', async () => {
    draw(true, testBoard({ leaders: [inspector], built_at: 100, steward: { issues: [landed] } }))
    press('KeyM', 'm')
    await waitFor(() => expect(focused()).toMatch(/Fix the thing/))
    const key = (key: string, code = key, repeat = false) =>
      fireEvent.keyDown(document.activeElement ?? document.body, { key, code, repeat })
    key('ArrowUp')
    await act(() => new Promise(resolve => setTimeout(resolve)))
    expect(focused()).toMatch(/Fix the thing/)
    key('m', 'KeyM')
    key('u', 'KeyU', true)
    expect(tab()).toMatch(/^Your move/)
    for (const [k, code, row] of [
      ['ArrowRight', 'ArrowRight', /Landed change/],
      ['ArrowLeft', 'ArrowLeft', /Fix the thing/],
      ['г', 'KeyU', /Landed change/],
      ['ь', 'KeyM', /Fix the thing/],
    ] as const) {
      key(k, code)
      await waitFor(() => expect(focused()).toMatch(row))
    }
    expect(screen.getByRole('menu')).toBeTruthy()
  })

  it('steps from the tab down to Update', async () => {
    draw(true, testBoard({ stale: true, built_at: 100 }))
    press('KeyU', 'u')
    await waitFor(() => expect(focused()).toMatch(/^Updates/))
    fireEvent.keyDown(screen.getByRole('tab', { selected: true }), { key: 'ArrowDown', code: 'ArrowDown' })
    expect(focused()).toBe('Update')
  })

  it.each(['Enter', ' '])('presses nothing on a held %j', async key => {
    location.hash = ''
    draw(true)
    press('KeyM', 'm')
    await waitFor(() => expect(focused()).toMatch(/Fix the thing/))
    expect(fireEvent.keyDown(document.activeElement ?? document.body, { key, repeat: true })).toBe(false)
    expect(location.hash).toBe('')
    expect(screen.getByRole('menu')).toBeTruthy()
  })

  it('stays closed from a field and without `keys`', () => {
    const { unmount } = draw(true)
    press('KeyM', 'm', screen.getByRole('textbox'))
    expect(screen.queryByRole('menu')).toBeNull()
    unmount()
    const { container } = draw(false)
    press('KeyM', 'm')
    expect(screen.queryByRole('menu')).toBeNull()
    expect(container.querySelector('kbd')).toBeNull()
  })
})

describe('the release block', () => {
  type Release = NonNullable<Board['patrol_release']>
  const release = (over: Partial<Release> = {}): Release => ({
    tag: 'v1.0.1',
    count: 3,
    patch: 'v1.0.2',
    minor: 'v1.1.0',
    ...over,
  })
  const openUpdates = (r: Release) => {
    const view = render(<Changes b={testBoard({ built_at: 1000, patrol_release: r })} />)
    fireEvent.click(upHalf())
    return view
  }
  const confirm = async (name: string) =>
    act(async () => {
      fireEvent.click(screen.getByRole('button', { name }))
    })

  beforeEach(() => {
    runMock.mockClear()
    stubResize()
  })

  it('shows the count since the tag and opens with the patch prefilled', () => {
    openUpdates(release())
    expect(screen.getByText('since v1.0.1')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    expect(screen.getByLabelText('Tag').getAttribute('value')).toBe('v1.0.2')
    expect(runMock).not.toHaveBeenCalled()
  })

  it('posts the chosen minor or a typed tag, and holds Release busy after the post', async () => {
    const { unmount } = openUpdates(release())
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    fireEvent.click(screen.getByRole('button', { name: 'Minor v1.1.0' }))
    await confirm('Release v1.1.0')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v1.1.0', notes: '' })
    expect(screen.getByRole('button', { name: 'Release' }).getAttribute('aria-disabled')).toBe('true')
    unmount()
    openUpdates(release())
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    fireEvent.change(screen.getByLabelText('Tag'), { target: { value: ' v2.0.0 ' } })
    await confirm('Release v2.0.0')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v2.0.0', notes: '' })
  })

  it('prefills the description with every subject and sends the edited one', async () => {
    openUpdates(release({ subjects: ['Add c', 'Add b'] }))
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    const field = screen.getByLabelText<HTMLTextAreaElement>('Description')
    expect(field.value).toBe('Add c\nAdd b')
    fireEvent.change(field, { target: { value: 'Add c\n\nAdd b' } })
    await confirm('Release v1.0.2')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v1.0.2', notes: 'Add c\n\nAdd b' })
  })

  const board = (r: Release) => <Changes b={testBoard({ built_at: 1000, patrol_release: r })} />
  const field = () => screen.getByLabelText<HTMLTextAreaElement>('Description')

  it('asks editor for the release text and fills the description', async () => {
    vi.useFakeTimers()
    const subjects = ['Add c', 'Add b']
    const { rerender, unmount } = openUpdates(release({ subjects }))
    try {
      fireEvent.click(screen.getByRole('button', { name: 'Release' }))
      await confirm('Write with editor')
      expect(runMock.mock.calls).toEqual([['patrol-release-text', undefined]])

      rerender(board(release({ subjects, text: { state: 'started', at: 1 } })))
      act(() => void vi.runAllTimers())
      expect(field().readOnly).toBe(true)
      await confirm('Write with editor')
      expect(screen.getByRole('button', { name: 'Release v1.0.2' }).hasAttribute('disabled')).toBe(true)
      expect(screen.getByText('Editor is writing the text')).toBeTruthy()
      await confirm('Release v1.0.2')
      expect(runMock).toHaveBeenCalledTimes(1)

      rerender(board(release({ subjects, text: { state: 'written', at: 2, id: 5, text: '## Board\n\n- Rows' } })))
      expect(field().readOnly).toBe(false)
      expect(field().value).toBe('## Board\n\n- Rows')
      fireEvent.change(field(), { target: { value: '- Rows' } })
      await confirm('Release v1.0.2')
      expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v1.0.2', notes: '- Rows' })
    } finally {
      // The store holds a fired command for a moment after its button is gone.
      unmount()
      vi.runAllTimers()
      vi.useRealTimers()
    }
  })

  it('keeps the written text after the window closes and offers a retry after a failure', async () => {
    const text = { state: 'written', at: 2, id: 5, text: '- Rows', behind: 2 }
    const { rerender } = openUpdates(release({ subjects: ['Add b'], text }))
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    expect(screen.getByText('2 newer commits are not in the text')).toBeTruthy()
    fireEvent.change(field(), { target: { value: 'mine' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    expect(field().value).toBe('- Rows')

    rerender(board(release({ text: { ...text, state: 'failed', why: 'no answer', at: 3 } })))
    expect(screen.getByText('no answer')).toBeTruthy()
    expect(field().value).toBe('- Rows')
    await confirm('Retry')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release-text', undefined)
  })

  it('links the GitHub Release of a published run', () => {
    const page = 'https://github.com/example/patrol/releases/tag/v1.0.1'
    openUpdates(release({ run: { tag: 'v1.0.1', state: 'pushed', check: 'passed', page, at: 900 } }))
    expect(screen.getByRole('link', { name: 'GitHub Release' }).getAttribute('href')).toBe(page)
    expect(screen.queryByRole('button', { name: 'Retry GitHub Release' })).toBeNull()
  })

  it('shows why the GitHub Release failed, retries it and still releases the next tag', async () => {
    const run = { tag: 'v1.0.1', state: 'pushed', check: 'passed', page_why: 'HTTP 502', page_retry: true, at: 900 }
    openUpdates(release({ run }))
    expect(screen.getByText('HTTP 502')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Release' }).getAttribute('aria-disabled')).toBeNull()
    await confirm('Retry GitHub Release')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v1.0.1' })
  })

  it('sends nothing with no commit since the tag', () => {
    openUpdates(release({ count: 0 }))
    fireEvent.click(screen.getByRole('button', { name: 'Release' }))
    expect(screen.queryByLabelText('Tag')).toBeNull()
  })

  it('shows a failed push with its reason and retries the same tag', async () => {
    openUpdates(release({ run: { tag: 'v1.0.2', state: 'failed', why: 'rejected main', at: 900 } }))
    expect(screen.getByText('push failed')).toBeTruthy()
    expect(screen.getByText('rejected main')).toBeTruthy()
    await confirm('Retry v1.0.2')
    expect(runMock).toHaveBeenLastCalledWith('patrol-release', { version: 'v1.0.2' })
  })

  it('shows the GitHub check of a pushed run with its link', () => {
    const url = 'https://github.com/example/patrol/actions/runs/1'
    openUpdates(release({ count: 0, run: { tag: 'v1.0.1', state: 'pushed', check: 'running', url, at: 900 } }))
    expect(screen.getByText('check running')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'GitHub check' }).getAttribute('href')).toBe(url)
  })
})
