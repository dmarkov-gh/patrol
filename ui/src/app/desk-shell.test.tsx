import type { ReactNode } from 'react'

import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Suspense, useRef, useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { DeskGroups, DeskShell, useDesk, viewRows, type DeskItem } from './desk-shell'
import { KeyListContext, useScrollTop } from './hooks'
import { watchKeys } from './key-echo'
import { WalkContext, type Walk, type WalkLanding } from './walk'
import { EventsPage, LazyCallsPage } from '../features/events'
import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { keepPicks } from '../lib/desk-picks'
import { PanelContext } from '../lib/route'
import { shownRows } from '../lib/rows'
import { BoardFixture } from '../lib/store'
import { AskPort, type AskChoice } from '../pages/task/planner-ask'
import { Cmd } from '../ui/cmd'
import { fitTabs } from '../ui/desk'
import { RecordBox, useDeskLevel } from '../ui/desk-keys'

import type { Tone } from '../lib/types'

beforeEach(() => localStorage.clear())
afterEach(cleanup)

const VIEWS = ['open', 'closed'] as const
const PREFIX = 'desk:notes:'

const row = (ref: string): DeskItem => ({
  key: 'note:' + ref,
  kind: 'note',
  of: ref,
  ref,
  title: 'Note ' + ref,
  state: '',
  tone: 'idle',
  yours: false,
})
const rowsIn = (...refs: string[]) => viewRows([{ id: 'notes', title: 'Notes', rows: refs.map(row) }])
const ROWS = { open: rowsIn('N1', 'N2'), closed: rowsIn('N3', 'N4') }

type NotesProps = {
  onRead: (ref: string) => void
  choices?: AskChoice[]
  wordless?: boolean
  find?: string
  yours?: string[] // the refs that wait
  outward?: () => void // a button Enter arms, in place of a question
  confirm?: string // of Read
  record?: ReactNode
  onStop?: () => void
  onFind?: () => boolean
  groups?: string[][] // the refs of each group, in place of the one of each view
  done?: string[] // the refs of a second grouping of `open`
  landOf?: (anchor: string) => undefined
  health?: boolean
  onComment?: () => void // an act of the row beside Read
  tone?: Tone // of Read
}

function NotesDesk(props: NotesProps) {
  const { onRead, choices, wordless, find = '', yours = [], outward, confirm, record, onStop, groups } = props
  const [q, setQ] = useState(find)
  const rowsOf = (v: (typeof VIEWS)[number]) =>
    (groups?.flat().map(row) ?? ROWS[v].groups.flatMap(g => g.rows))
      .filter(r => r.ref.includes(q))
      .map(r => ({ ...r, yours: yours.includes(r.ref) }))
  const viewOf = (v: (typeof VIEWS)[number]) => {
    const rows = rowsOf(v)
    if (!groups) return viewRows([{ id: 'notes', title: 'Notes', rows }])
    return viewRows(
      groups.map((g, n) => ({
        id: `${v}${n}`,
        title: `G${n}`,
        empty: 'None',
        rows: rows.filter(r => g.includes(r.ref)),
      })),
    )
  }
  const [shut, setShut] = useState(false)
  const second = viewRows([{ id: 'done', title: 'Done', rows: (props.done ?? []).map(row) }])
  const first = viewOf('open')
  let open = first
  if (props.done)
    open = shut
      ? { ...second, mode: 'done', other: { mode: 'open', groups: first.groups } }
      : { ...first, other: { mode: 'done', groups: second.groups } }
  const views = { open, closed: viewOf('closed') }
  const desk = useDesk({
    prefix: PREFIX,
    keys: true,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: views[v].mode ?? v, rows: views[v].groups.flatMap(g => g.rows) }),
    group: (v, as) => {
      if (v === 'open') setShut(as === 'done')
    },
  })
  const { cur } = desk
  return (
    <DeskShell
      desk={desk}
      keys
      q={q}
      setQ={setQ}
      views={views}
      list={<DeskGroups groups={views[desk.view].groups} q={q} {...desk.picking} />}
      detail={
        <>
          {outward && (
            <div data-ask="7">
              <button type="button" data-main-act onClick={outward}>
                Ship
              </button>
            </div>
          )}
          {cur?.title}
          {record}
          {choices && <AskPort id="7" ask={7} question="Which one?" choices={choices} wordless={wordless} />}
        </>
      }
      offer={choices && { label: 'Answer', ask: '7', sole: true }}
      tabbed
      feeds
      acts={
        cur
          ? [
              { label: 'Read', confirm, tone: props.tone, onSelect: () => onRead(cur.ref) },
              ...(props.onComment ? [{ label: 'Comment', onSelect: props.onComment }] : []),
            ]
          : []
      }
      cmds={{ main: [], labels: ['Read'], stops: ['Stop'], halts: ['Stop'] }}
      asker={() => ({ from: '' })}
      ownKeys={[]}
      ownHints={[]}
      extras={[!!onStop && { label: 'Stop', onSelect: onStop }]}
      commands={[]}
      links={[]}
      landOf={props.landOf ?? (() => undefined)}
      banter={{ page: 'tasks', body: <textarea aria-label="Write" /> }}
      health={props.health ? { standing: 0, body: 'All well' } : undefined}
      filterId="notes-filter"
      onFind={props.onFind}
    />
  )
}

const press = (code: string, key?: string) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key })
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')

it('keeps a page’s choices under its own prefix', () => {
  const tasks = { view: '"local"', tab: '"diff"' }
  for (const [key, value] of Object.entries(tasks)) localStorage.setItem('patrol:desk:' + key, value)
  const onRead = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={onRead} />
    </BoardFixture.Provider>,
  )
  expect(picked()).toBe('note:N1')
  press('BracketRight')
  press('ArrowDown')
  expect(picked()).toBe('note:N4')
  press('Enter')
  expect(onRead).not.toHaveBeenCalled()
  press('Enter')
  expect(onRead.mock.calls).toEqual([['N4']])
  press('KeyV')
  press('KeyZ')
  const kept = (prefix: string) =>
    Object.fromEntries(Object.keys(tasks).map(key => [key, localStorage.getItem('patrol:' + prefix + key)]))
  expect(kept(PREFIX)).toEqual({ view: '"closed"', tab: '"activity"' })
  expect(kept('desk:')).toEqual(tasks)
  const folds = Object.entries(localStorage).filter(([key]) => /fold/.test(key))
  expect(folds).toEqual([['patrol:hero:folded', 'true']])
  press('KeyZ')
  expect(localStorage.getItem('patrol:hero:folded')).toBe('false')
})

const notes = () => (
  <BoardFixture.Provider value={testBoard()}>
    <main>
      <NotesDesk onRead={NOOP} />
    </main>
  </BoardFixture.Provider>
)

it('picks the first row of the next and previous group on ⇧J and ⇧K, taking the key at both ends', () => {
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk
        onRead={NOOP}
        groups={[
          ['N1', 'N2'],
          ['N3', 'N4'],
          ['N5', 'N6'],
        ]}
      />
    </BoardFixture.Provider>,
  )
  const jump = (code: 'KeyJ' | 'KeyK') => {
    const passed = fireEvent.keyDown(document.activeElement ?? document.body, { code, shiftKey: true })
    return [picked(), passed]
  }
  expect(jump('KeyK')).toEqual(['note:N1', false])
  press('ArrowDown')
  press('ArrowDown')
  press('ArrowDown')
  expect(jump('KeyK')).toEqual(['note:N1', false])
  press('ArrowDown')
  expect(jump('KeyJ')).toEqual(['note:N3', false])
  press('Enter')
  expect(jump('KeyJ')).toEqual(['note:N5', false])
  press('ArrowDown')
  expect(jump('KeyJ')).toEqual(['note:N6', false])
})

const LONG = Array.from({ length: shownRows() + 2 }, (_, n) => `L${n}`)
const LAST_DRAWN = 'note:L' + (shownRows() - 1)
const FIRST_HIDDEN = 'note:L' + shownRows()

const desk = (groups: string[][]) => (
  <BoardFixture.Provider value={testBoard()}>
    <NotesDesk onRead={NOOP} groups={groups} />
  </BoardFixture.Provider>
)
const drawn = (key: string) => !!document.querySelector(`[data-desk-row="${key}"]`)
const toShowMore = () => {
  for (let n = 0; n < shownRows(); n++) press('ArrowDown')
}

it('stops the arrows on Show more, which Enter opens', () => {
  render(desk([LONG, ['N1']]))
  toShowMore()
  expect([picked(), drawn(FIRST_HIDDEN)]).toEqual(['more:open0', false])
  expect(screen.queryByText('Note L0', { selector: '[data-desk-detail] *' })).toBeNull()
  press('ArrowDown')
  expect([picked(), drawn(FIRST_HIDDEN)]).toEqual(['note:N1', false])
  press('ArrowUp')
  press('Enter')
  expect(picked()).toBe(FIRST_HIDDEN)
  press('BracketRight')
  press('BracketLeft')
  expect(drawn(FIRST_HIDDEN)).toBe(true)
})

it('unfolds on Enter at a focused Show more no arrow picked', () => {
  render(desk([LONG]))
  document.querySelector<HTMLElement>('[data-desk-row="more:open0"]')?.focus()
  press('Enter')
  expect(picked()).toBe(FIRST_HIDDEN)
})

it('hands the pick back when Show more goes, and keeps a revealed row drawn', async () => {
  const view = render(desk([LONG]))
  toShowMore()
  view.rerender(desk([LONG.slice(0, shownRows())]))
  expect(picked()).toBe(LAST_DRAWN)
  view.unmount()

  localStorage.clear()
  const kept = { open: { key: FIRST_HIDDEN, at: shownRows() } }
  keepPicks(PREFIX, kept)
  render(desk([LONG]))
  expect(picked()).toBe(FIRST_HIDDEN)
  press('ArrowUp')
  expect([picked(), drawn(FIRST_HIDDEN)]).toEqual([LAST_DRAWN, true])
  await frames()
})

it('shows the jump keys on the neighbouring groups with rows', () => {
  const mac = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh')
  try {
    render(desk([['N1'], [], ['N2'], ['N3'], ['N4']]))
    const caps = () =>
      [...document.querySelectorAll('section h2')]
        .slice(0, 5)
        .map(h => h.parentElement?.querySelector('kbd')?.textContent)
    expect(caps()).toEqual([undefined, undefined, '⇧J', undefined, undefined])
    press('ArrowDown')
    expect(caps()).toEqual(['⇧K', undefined, undefined, '⇧J', undefined])
  } finally {
    mac.mockRestore()
  }
})

it('opens Banter by b, enters it and leaves it by Esc', async () => {
  onTestFinished(() => history.replaceState(null, '', '/'))
  history.replaceState(null, '', '/#/tasks')
  const onRead = vi.fn()
  const landOf = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={onRead} landOf={landOf} />
    </BoardFixture.Provider>,
  )
  const field = () => screen.queryByRole('textbox', { name: 'Write' })
  const open = async () => {
    press('KeyB')
    await waitFor(() => expect(field()).toBeTruthy())
  }
  const shut = () => waitFor(() => expect([field(), location.hash]).toEqual([null, '#/tasks']))

  await open()
  press('Enter')
  expect(document.activeElement).toBe(field())
  press('Escape', 'Escape')
  expect(document.activeElement?.getAttribute('data-desk-row')).toBe('note:N1')
  expect(field()).toBeTruthy()
  press('Escape', 'Escape')
  await shut()
  expect(onRead).not.toHaveBeenCalled()

  await open()
  press('ArrowDown')
  await shut()
  expect(picked()).toBe('note:N2')

  await act(async () => {
    location.hash = '#/tasks/banter#message-5'
    await frames()
  })
  expect(field()).toBeTruthy()
  expect(landOf).not.toHaveBeenCalled()
})

it('gives Banter the place of Health, and the record back to a menu answer', async () => {
  onTestFinished(() => history.replaceState(null, '', '/'))
  history.replaceState(null, '', '/#/tasks')
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} choices={[choice('Post')]} health />
    </BoardFixture.Provider>,
  )
  const field = () => screen.queryByRole('textbox', { name: 'Write' })
  press('KeyH')
  expect(screen.queryByText('All well')).not.toBeNull()
  await act(async () => {
    location.hash = '#/tasks/banter'
    await frames()
  })
  expect([!!field(), screen.queryByText('All well')]).toEqual([true, null])
  press('Enter')
  expect(document.activeElement).toBe(field())
  press('Escape', 'Escape')

  press('Space', ' ')
  const answer = screen.getAllByRole('menuitem').find(x => x.textContent.includes('Answer'))
  fireEvent.click(answer ?? document.body)
  await waitFor(() => expect(screen.getByRole('menu').textContent).toContain('Post'))
  expect([field(), location.hash]).toEqual([null, '#/tasks'])
})

it('closes Banter for a row act that needs the record, its tab already picked', async () => {
  onTestFinished(() => history.replaceState(null, '', '/'))
  history.replaceState(null, '', '/#/tasks')
  const comment = () => screen.getByRole('textbox', { name: 'Comment' }).focus()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} record={<textarea aria-label="Comment" />} onComment={comment} />
    </BoardFixture.Provider>,
  )
  press('KeyV')
  press('KeyB')
  await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Write' })).toBeTruthy())
  press('Space', ' ')
  fireEvent.click(screen.getByRole('menuitem', { name: /Comment/ }))
  await waitFor(() => expect(document.activeElement?.getAttribute('aria-label')).toBe('Comment'))
  expect(location.hash).toBe('#/tasks')
})

it('keeps the picked row of each view across a remount', async () => {
  const { unmount } = render(notes())
  press('ArrowDown')
  press('BracketRight')
  press('ArrowDown')
  expect(picked()).toBe('note:N4')
  unmount()
  render(notes())
  expect(picked()).toBe('note:N4')
  press('BracketLeft')
  expect(picked()).toBe('note:N2')
  await frames()
})

it('reveals the row of a returned desk without focus, and never moves the page up', async () => {
  let to = 0
  const shown: (string | undefined)[] = []
  const scroll = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
    shown.push(this instanceof HTMLElement ? this.dataset.deskRow : undefined)
    const page = this.closest('main')
    if (page) page.scrollTop = to
  })
  const open = async (top: number) => {
    const { unmount } = render(notes())
    const page = screen.getByRole('main')
    page.scrollTop = top
    await frames()
    return { page, unmount }
  }
  try {
    const first = await open(50)
    expect(shown).toEqual([])
    press('ArrowDown')
    await frames()
    first.unmount()
    shown.length = 0

    const above = await open(50)
    expect([...new Set(shown)]).toEqual(['note:N2'])
    expect(above.page.scrollTop).toBe(50)
    expect(document.activeElement).toBe(document.body)
    above.unmount()

    to = 80
    const below = await open(50)
    expect(below.page.scrollTop).toBe(80)
  } finally {
    scroll.mockRestore()
  }
})

it('keeps the picked row above a tall footer', async () => {
  const rects = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    if (this.tagName === 'FOOTER') return new DOMRect(0, 619, 768, 81)
    const picks = this instanceof HTMLElement && this.dataset.deskRow === 'note:N2'
    return picks ? new DOMRect(0, 608 - (this.closest('main')?.scrollTop ?? 0), 352, 28) : new DOMRect()
  })
  try {
    const { unmount } = render(notes())
    press('ArrowDown')
    await frames()
    expect(screen.getByRole('main').scrollTop).toBe(17)
    unmount()

    render(notes())
    const page = screen.getByRole('main')
    await frames()
    expect(page.scrollTop).toBe(17)
    page.scrollTop = 40
    press('ArrowUp')
    expect(picked()).toBe('note:N1')
    await frames()
    expect(page.scrollTop).toBe(40)
  } finally {
    rects.mockRestore()
  }
})

it('leaves the restored list scroll where it was on a return', async () => {
  const list = () => screen.getByRole('region', { name: /./ }).querySelector<HTMLElement>('.overflow-y-auto')
  const into = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
    const box = this.closest('[data-kept]')
    if (box) box.scrollTop = 0
  })
  try {
    const { unmount } = render(notes())
    await frames()
    const box = list()
    if (!box) throw new Error('no list')
    box.scrollTop = 300
    fireEvent.scroll(box)
    unmount()

    render(notes())
    await frames()
    expect(into).toHaveBeenCalled()
    expect(list()?.scrollTop).toBe(300)

    // A pick step leaves the restored place: the next return reveals the row.
    press('ArrowDown')
    await frames()
    expect(list()?.hasAttribute('data-kept')).toBe(false)
  } finally {
    into.mockRestore()
  }
})

function NotesPage({ route, drawn }: { route: string; drawn: boolean }) {
  const main = useScrollTop([route])
  return (
    <BoardFixture.Provider value={testBoard()}>
      <main ref={main}>{drawn && <NotesDesk onRead={NOOP} />}</main>
    </BoardFixture.Provider>
  )
}

it('keeps the saved scroll of a Back to a desk that is drawn late', async () => {
  const tall = (el: Element) => !!el.querySelector('[data-desk]')
  const to = vi.fn(function (this: Element, _x: number, y: number) {
    this.scrollTop = tall(this) ? y : 0
  })
  const was = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTo')
  Object.defineProperty(Element.prototype, 'scrollTo', { value: to, configurable: true, writable: true })
  const into = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
    const page = this.closest('main')
    if (page) page.scrollTop = 7
  })
  try {
    const { rerender } = render(<NotesPage route="notes" drawn />)
    const page = screen.getByRole('main')
    page.scrollTop = 500
    fireEvent.scroll(page)
    await frames()
    rerender(<NotesPage route="other" drawn={false} />)
    await frames()
    expect(page.scrollTop).toBe(0)

    fireEvent.popState(window)
    rerender(<NotesPage route="notes" drawn={false} />)
    await frames()
    await frames()
    rerender(<NotesPage route="notes" drawn />)
    await frames()
    expect(into).toHaveBeenCalled()
    expect(page.scrollTop).toBe(500)

    rerender(<NotesPage route="other" drawn={false} />)
    rerender(<NotesPage route="notes" drawn />)
    await frames()
    expect(page.scrollTop).toBe(7)
  } finally {
    into.mockRestore()
    if (was) Object.defineProperty(Element.prototype, 'scrollTo', was)
    else Reflect.deleteProperty(Element.prototype, 'scrollTo')
  }
})

it('fades only the rows that arrive on a drawn desk', async () => {
  render(notes())
  const fading = () =>
    [...document.querySelectorAll('[data-desk-row]')].map(r => !!r.closest('li')?.className.includes('enter'))
  expect(fading()).toEqual([false, false])
  await frames()
  expect(fading()).toEqual([false, false])
  press('BracketRight')
  expect(fading()).toEqual([true, true])
})

const onEnter = () => /⏎(.*?)←?↑↓/.exec(screen.getByRole('contentinfo').textContent)?.[1]
const choice = (label: string, more?: Partial<AskChoice>): AskChoice => ({
  key: label,
  label,
  press: () => {},
  ...more,
})

it('starts the question menu on the first answer that is on, its letters kept', () => {
  Reflect.set(globalThis, 'innerWidth', 1280)
  const onLand = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk
        onRead={() => {}}
        choices={[choice('Post', { off: 'Nothing picked' }), choice('Land', { press: onLand })]}
        wordless
      />
    </BoardFixture.Provider>,
  )
  press('Enter', 'Enter')
  expect(menu()).toBeNull()
  press('Enter', 'Enter')
  expect(onEnter()).toBe('Land')
  const letters = [...document.querySelectorAll('[role="menuitem"] kbd')].map(x => x.textContent)
  expect(letters).toEqual(['a', 'b'])
  press('KeyW', 'w')
  expect(onEnter()).toBe('Land')
  press('KeyA', 'a')
  expect(screen.getByRole('status').textContent).toBe('Nothing picked')
  press('KeyB', 'b')
  expect(onLand).toHaveBeenCalledOnce()
})

it('names in the footer what Enter does in the question menu, of a framed list too', async () => {
  const choices = [choice('Approve'), choice('Land', { confirm: 'Land it?' }), choice('Drop', { off: 'Not now' })]
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={() => {}} choices={choices} />
    </BoardFixture.Provider>,
  )
  expect(onEnter()).toBe('open')
  press('Enter', 'Enter')
  expect(onEnter()).toBe('Answer')
  press('Enter', 'Enter')
  expect(onEnter()).toBe('Approve')
  press('ArrowDown', 'ArrowDown')
  expect(onEnter()).toBe('Land')
  press('Enter', 'Enter')
  expect(onEnter()).toBe('Land it?')
  press('ArrowDown', 'ArrowDown')
  expect(onEnter()).toBeUndefined()
  press('Escape', 'Escape')
  expect(onEnter()).toBe('Answer')
  press('Escape', 'Escape')
  expect(onEnter()).toBe('open')
  press('Escape', 'Escape')
  expect(onEnter()).toBeUndefined()
  press('Semicolon', ';')
  const answer = screen.getAllByRole('menuitem').find(x => x.textContent.includes('Answer'))
  fireEvent.click(answer ?? document.body)
  expect(onEnter()).toBe('Approve')
  await frames()
})

it('arrows in the filter pick a row', async () => {
  const onRead = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={onRead} />
    </BoardFixture.Provider>,
  )
  press('Slash', '/')
  const field = screen.getByRole('textbox', { name: 'Filter' })
  expect(screen.getByRole('contentinfo').textContent).toContain('↑↓')
  const moved = async (key: string) => {
    press(key, key)
    await frames()
    return [picked(), document.activeElement === field]
  }
  expect(await moved('ArrowDown')).toEqual(['note:N2', true])
  expect(await moved('ArrowUp')).toEqual(['note:N1', true])
  await moved('ArrowDown')
  press('Enter', 'Enter')
  expect([screen.queryByRole('textbox'), onRead.mock.calls.length]).toEqual([null, 0])
  press('Enter', 'Enter')
  press('Enter', 'Enter')
  expect(onRead.mock.calls).toEqual([['N2']])
})

const NOOP = () => {}
const walkAt = (landing?: WalkLanding, seat: Walk['seat'] = () => NOOP): Walk => ({
  on: true,
  n: 2,
  at: 1,
  bar: false,
  landing,
  next: NOOP,
  prev: NOOP,
  leave: NOOP,
  seat,
  press: NOOP,
})
const walked = (walk: Walk, props: Partial<NotesProps>) => (
  <BoardFixture.Provider value={testBoard()}>
    <WalkContext.Provider value={walk}>
      <NotesDesk onRead={NOOP} {...props} />
    </WalkContext.Provider>
  </BoardFixture.Provider>
)
const frames = () =>
  act(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
const menu = () => screen.queryByRole('menu')

describe('the answer to a key', () => {
  let stop = NOOP
  beforeEach(() => void (stop = watchKeys(() => true)))
  afterEach(() => stop())

  const nudged = (key: string) => document.querySelector<HTMLElement>(`[data-desk-row="${key}"]`)?.dataset.nudge
  const said = () => screen.getByRole('status').textContent
  const lit = () => [...document.querySelectorAll('[data-lit] h2')].map(h => h.textContent)
  const on = () => [...document.querySelectorAll('[data-on] h2')].map(h => h.textContent)

  it('nudges at the ends of the list and the record', async () => {
    render(
      <BoardFixture.Provider value={testBoard()}>
        <NotesDesk onRead={NOOP} record={<button id="only">Only</button>} />
      </BoardFixture.Provider>,
    )
    press('ArrowUp')
    expect(nudged('note:N1')).toBe('up')
    await frames()
    press('ArrowDown')
    expect(nudged('note:N2')).toBeUndefined()
    press('ArrowDown')
    expect([picked(), nudged('note:N2')]).toEqual(['note:N2', 'down'])
    await frames()
    press('ArrowRight')
    expect([nudged('note:N2'), document.activeElement?.id]).toEqual(['right', ''])
    press('Enter')
    press('ArrowDown')
    expect(document.activeElement?.id).toBe('only')
    for (const [code, way] of [
      ['ArrowRight', 'right'],
      ['ArrowDown', 'down'],
    ]) {
      press(code)
      expect(document.getElementById('only')?.dataset.nudge).toBe(way)
    }
    press('KeyW')
    expect(said()).toBe('no action here')
  })

  it('shows a refusal over the hints until a newer message', async () => {
    const run = vi.fn()
    render(
      <BoardFixture.Provider value={testBoard()}>
        <NotesDesk onRead={run} />
      </BoardFixture.Provider>,
    )
    const hints = () => screen.getByRole('contentinfo').querySelectorAll('button[title], span[title]').length
    const before = hints()
    press('KeyT')
    expect(document.querySelector('[data-echo]')?.textContent).toBe('tNo terminal runs for it?keys')
    expect(hints()).toBeGreaterThan(before)
    press('ArrowDown')
    expect(said()).toBe('')
    expect(hints()).toBe(before)
    await frames()
  })

  it('marks the pane that holds the keys and flashes it as they pass, not on a redraw', async () => {
    const groups = [['N1'], ['N2']]
    const view = render(desk(groups))
    await frames()
    expect([on(), lit(), document.querySelector('[data-framed]')]).toEqual([['G01'], ['G01'], null])
    document.querySelector('[data-lit]')?.removeAttribute('data-lit')
    view.rerender(desk([['N1', 'N3'], ['N2']]))
    await frames()
    expect(lit()).toEqual([])
    press('Enter')
    await frames()
    expect(on()).toEqual([])
    press('Escape')
    await frames()
    expect([on(), lit()]).toEqual([['G02'], ['G02']])
  })

  it('holds the flash back while the record loads', async () => {
    const view = (loading: boolean) => (
      <BoardFixture.Provider value={testBoard()}>
        <div data-page-block="hero" id="hero" tabIndex={-1} />
        <NotesDesk onRead={NOOP} record={loading ? <div className="shimmer" /> : <p />} />
      </BoardFixture.Provider>
    )
    const first = render(view(true))
    await frames()
    first.rerender(view(true))
    await frames()
    expect(lit()).toEqual([])
    first.rerender(view(false))
    await frames()
    expect(lit()).toHaveLength(1)
    first.unmount()

    const capped = render(view(true))
    await frames()
    const later = performance.now() + 3_000
    const clock = vi.spyOn(performance, 'now').mockReturnValue(later)
    await frames()
    clock.mockRestore()
    expect(lit()).toHaveLength(1)
    capped.unmount()

    const moved = render(view(true))
    await frames()
    press('ArrowDown')
    moved.rerender(view(false))
    await frames()
    expect(lit()).toEqual([])
    moved.unmount()

    const away = render(view(true))
    await frames()
    document.getElementById('hero')?.focus()
    away.rerender(view(false))
    await frames()
    expect(lit()).toEqual([])
  })

  it('flashes the group a key picks in and the one the keys come back to from the hero', async () => {
    const hero = <div data-page-block="hero" id="hero" tabIndex={-1} />
    const page = (groups: string[][]) => (
      <>
        {hero}
        {desk(groups)}
      </>
    )
    const view = render(page([['N1', 'N2'], ['N3', 'N4'], ['N5']]))
    const after = async (act: () => void) => {
      await frames()
      for (const el of document.querySelectorAll('[data-lit]')) el.removeAttribute('data-lit')
      act()
      await frames()
      return lit()
    }
    const shifted = (code: string) => () =>
      void fireEvent.keyDown(document.activeElement ?? document.body, { code, shiftKey: true })
    expect(await after(shifted('KeyJ'))).toEqual(['G12'])
    expect(await after(() => press('ArrowDown'))).toEqual([])
    expect(await after(() => press('ArrowDown'))).toEqual(['G21'])
    expect(await after(() => press('KeyK'))).toEqual(['G12'])
    expect(await after(() => document.getElementById('hero')?.focus())).toEqual([])
    expect(await after(() => press('KeyK'))).toEqual(['G12'])
    expect(await after(() => press('BracketRight'))).toEqual(['G02'])
    expect(await after(() => view.rerender(page([[], ['N3', 'N4'], ['N5']])))).toEqual([])
    expect(on()).toEqual(['G12'])
  })

  it('marks the first pane with nothing picked', () => {
    render(desk([[], []]))
    expect(on()).toEqual(['G00'])
  })
})

it('lands a step on its row with the question open', async () => {
  const choices = [choice('Post')]
  const { rerender } = render(walked(walkAt(), { find: 'N1' }))
  const land = async (seq: number, of: string, props: Partial<NotesProps>) => {
    rerender(walked(walkAt({ seq, of, ask: '7', auto: false }), props))
    await frames()
  }
  await land(1, 'N4', { choices })
  expect([picked(), !!menu()]).toEqual(['note:N4', true])
  expect(screen.getByRole('contentinfo').textContent).toContain('1 of 2')

  await land(2, 'N2', {})
  expect([picked(), menu()]).toEqual(['note:N2', null])
  await land(2, 'N2', { choices })
  expect(menu()).toBeTruthy()

  await land(3, 'N1', {})
  press('ShiftLeft', 'Shift')
  await land(3, 'N1', { choices })
  expect([picked(), menu()]).toEqual(['note:N1', null])

  const outward = vi.fn()
  await land(4, 'N3', { outward })
  expect([picked(), menu(), outward.mock.calls.length]).toEqual(['note:N3', null, 0])
  expect(document.activeElement?.getAttribute('data-desk-row')).toBe('note:N3')
})

it('turns a view to the grouping not shown that lists a walk’s row', async () => {
  const { rerender } = render(walked(walkAt(), { done: ['N9'] }))
  rerender(walked(walkAt({ seq: 1, of: 'N9', auto: false }), { done: ['N9'] }))
  await frames()
  expect(picked()).toBe('note:N9')
})

it('restores the place a walk began at', async () => {
  let read: Parameters<Walk['seat']>[0] | undefined
  const seat: Walk['seat'] = r => {
    read = r
    return NOOP
  }
  const { rerender } = render(walked(walkAt(undefined, seat), { find: 'N' }))
  press('BracketRight')
  press('ArrowDown')
  press('KeyV')
  const back = read?.()
  expect(back).toEqual({ view: 'closed', mode: 'closed', key: 'note:N4', tab: 'activity', q: 'N' })
  if (!back) return
  rerender(walked(walkAt({ seq: 1, of: 'N1', auto: false }, seat), {}))
  await frames()
  expect(read?.()).toEqual({ view: 'open', mode: 'open', key: 'note:N1', tab: 'now', q: '' })
  rerender(walked({ ...walkAt({ seq: 2, back }, seat), on: false }, {}))
  await frames()
  expect(read?.()).toEqual(back)
})

describe('the seated home', () => {
  let stop = NOOP
  beforeEach(() => void (stop = watchKeys(() => true)))
  afterEach(() => stop())

  const seated = (props: Partial<NotesProps>) => {
    let home: Parameters<Walk['seat']>[2]
    let read: Parameters<Walk['seat']>[0] | undefined
    const seat: Walk['seat'] = (r, _, h) => {
      read = r
      home = h
      return NOOP
    }
    render(walked(walkAt(undefined, seat), props))
    return { home: () => act(() => home?.()), read: () => read?.() }
  }

  it('picks the first view’s first found row from another view and the record, keeping the find text', async () => {
    const desk = seated({ find: 'N', record: <button id="only">Only</button> })
    press('BracketRight')
    press('ArrowDown')
    press('Enter')
    await frames()
    desk.home()
    await frames()
    expect(desk.read()).toMatchObject({ view: 'open', key: 'note:N1', q: 'N' })
    expect(document.activeElement?.getAttribute('data-desk-row')).toBe('note:N1')
  })

  it('frames an empty list, saying nothing when asked again', async () => {
    const desk = seated({ find: 'absent' })
    for (let n = 0; n < 2; n++) {
      desk.home()
      await frames()
    }
    expect(document.activeElement?.getAttribute('data-page-block')).toBe('list')
    expect(document.querySelector('[data-echo]')).toBeNull()
  })
})

it('leaves the hand-over of an answered row to the walk, which hears Enter on its main action', () => {
  const onPress = vi.fn()
  const onRead = vi.fn()
  const walk = { ...walkAt(), press: onPress }
  const { rerender } = render(walked(walk, { onRead, yours: ['N1', 'N2'] }))
  press('Enter', 'Enter')
  press('Enter', 'Enter')
  expect([onRead.mock.calls, onPress.mock.calls.length]).toEqual([[['N1']], 1])
  rerender(walked(walk, { onRead, yours: ['N2'] }))
  expect(picked()).toBe('note:N1')
})

const footer = () => screen.getByRole('contentinfo').textContent
const focused = () => document.activeElement?.textContent
const labels = () => screen.getAllByRole('menuitem').map(x => x.querySelector('.truncate')?.textContent)

it('names an icon-only main button in the footer by its title', () => {
  const record = (
    <RecordBox>
      <button type="button" data-main-act title="Mark it done">
        <svg />
        <span aria-hidden>g</span>
      </button>
    </RecordBox>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={() => {}} record={record} />
    </BoardFixture.Provider>,
  )
  press('Enter')
  press('ArrowDown')
  expect(onEnter()).toBe('Mark it done')
})

it('enters a record at the button of its main action, which the next Enter presses', async () => {
  const onRead = vi.fn()
  const page = (yours: string[]) => (
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk
        onRead={onRead}
        yours={yours}
        confirm="Read it?"
        record={
          <div data-desk-skip>
            <button type="button">Copy</button>
            <button type="button">Read</button>
          </div>
        }
      />
    </BoardFixture.Provider>
  )
  const { rerender } = render(page(['N1', 'N2']))
  const hold = () =>
    fireEvent.keyDown(document.activeElement ?? document.body, { code: 'Enter', key: 'Enter', repeat: true })
  press('Enter', 'Enter')
  expect([focused(), onEnter()]).toEqual(['Read', 'Read'])
  hold()
  expect(onEnter()).toBe('Read')
  press('Enter', 'Enter')
  hold()
  expect([onEnter(), onRead.mock.calls.length]).toEqual(['Read it?', 0])
  press('Enter', 'Enter')
  expect(onRead.mock.calls).toEqual([['N1']])

  rerender(page(['N2']))
  await frames()
  expect(document.activeElement?.getAttribute('data-desk-row')).toBe('note:N2')
  press('Enter', 'Enter')
  expect(onRead).toHaveBeenCalledOnce()
})

it('enters a record at an icon button named by its aria-label', () => {
  const onRead = vi.fn()
  const record = (
    <div data-desk-skip>
      <button type="button">Copy</button>
      <button type="button" aria-label="Read" title="Read: mark the note as read">
        <svg />
      </button>
    </div>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={onRead} record={record} />
    </BoardFixture.Provider>,
  )
  press('Enter', 'Enter')
  expect([document.activeElement?.getAttribute('aria-label'), onRead.mock.calls.length]).toEqual(['Read', 0])
  press('Enter', 'Enter')
  expect(onRead.mock.calls).toEqual([['N1']])
})

it('gives each row of the record its own Enter and Space, entering at the one of the main action', async () => {
  onTestFinished(stubLayout())
  const merge = vi.fn()
  const stage = vi.fn()
  const record = (
    <>
      <RecordBox>
        first <button type="button">Copy</button>
      </RecordBox>
      <RecordBox
        row={{
          acts: [
            { label: 'Stage', onSelect: stage },
            { label: 'Read', confirm: 'Merge it?', onSelect: merge },
          ],
        }}
      >
        <button type="button" data-main-act onClick={stage}>
          Stage
        </button>
      </RecordBox>
    </>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={() => {}} record={record} />
    </BoardFixture.Provider>,
  )
  press('Enter')
  expect(focused()).toBe('Stage')
  press('ArrowUp')
  expect(focused()).toBe('first Copy')
  press('ArrowRight')
  expect(focused()).toBe('Copy')
  press('ArrowLeft')
  expect(focused()).toBe('first Copy')
  press('ArrowDown')
  expect(onEnter()).toBe('Read')
  press('Space', ' ')
  expect(labels().slice(0, 2)).toEqual(['Read', 'Stage'])
  press('Escape', 'Escape')
  expect(focused()).toBe('Stage')
  press('Enter', 'Enter')
  expect(onEnter()).toBe('Merge it?')
  expect(merge).not.toHaveBeenCalled()
  press('Enter', 'Enter')
  expect([merge.mock.calls.length, stage.mock.calls.length]).toEqual([1, 0])
  press('Escape')
  await frames()
  expect(document.activeElement?.getAttribute('data-desk-row')).toBe('note:N1')
})

const marked = () => [...document.querySelectorAll('[data-menu-open]')].map(x => x.textContent)

it('marks the row while its menu is open', () => {
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk
        onRead={NOOP}
        choices={[choice('Post')]}
        record={<RecordBox row={{ ask: '7', acts: [{ label: 'Stage', onSelect: NOOP }] }}>asks</RecordBox>}
      />
    </BoardFixture.Provider>,
  )
  press('Enter')
  press('ArrowDown')
  for (const [code, key] of [
    ['Space', ' '],
    ['Enter', 'Enter'],
  ]) {
    press(code, key)
    expect([!!menu(), marked()]).toEqual([true, ['asks']])
    press('Escape', 'Escape')
    expect([menu(), marked()]).toEqual([null, []])
  }
  press('Escape')
  press('Enter', 'Enter')
  press('Enter', 'Enter')
  expect([!!menu(), marked()]).toEqual([true, []])
})

it('lists a row’s own link once', () => {
  const record = (
    <RecordBox>
      <a href="#/part">retry</a>
      <a data-list-row href="#/part">
        Retry it
      </a>
      <a href="#/log">log</a>
    </RecordBox>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} record={record} />
    </BoardFixture.Provider>,
  )
  press('Enter')
  press('ArrowDown')
  press('Space', ' ')
  expect(labels()).toEqual(expect.arrayContaining(['Open', 'log']))
  expect(labels()).not.toContain('retry')
})

it('turns the record’s tabs on w, v and d, and stops on the second x', () => {
  const stop = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={() => {}} onStop={stop} />
    </BoardFixture.Provider>,
  )
  const tab = () => localStorage.getItem(`patrol:${PREFIX}tab`)
  const seen = ['KeyD', 'KeyW', 'KeyV', 'KeyD', 'KeyD'].map(code => {
    press(code)
    return tab()
  })
  expect(seen).toEqual(['"diff"', '"now"', '"activity"', '"diff"', '"now"'])
  press('KeyX', 'x')
  expect([stop.mock.calls.length, footer()?.includes('xStop?')]).toEqual([0, true])
  press('KeyT')
  expect(document.querySelector('[data-echo]')?.textContent).toBe('No terminal runs for it?keysPress x again')
  press('KeyX', 'x')
  expect(stop).toHaveBeenCalledOnce()
})

it('keeps the main keys in the footer, with an armed one, and ? opens the list', () => {
  const openKeys = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <KeyListContext.Provider value={openKeys}>
        <NotesDesk onRead={NOOP} onStop={NOOP} />
      </KeyListContext.Provider>
    </BoardFixture.Provider>,
  )
  const keys = () => [...screen.getByRole('contentinfo').querySelectorAll('kbd')].map(x => x.textContent)
  expect(keys()).toEqual(['⏎', '↑↓', 'space', '?', 'esc'])
  fireEvent.click(screen.getByRole('button', { name: /keys/ }))
  expect(openKeys).toHaveBeenCalledOnce()
  press('KeyX', 'x')
  expect(keys()).toContain('x')
})

it('keeps a green main action’s tone while its second press waits', () => {
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} confirm="Read it?" tone="done" />
    </BoardFixture.Provider>,
  )
  press('Enter', 'Enter')
  press('Enter', 'Enter')
  const footer = within(screen.getByRole('contentinfo'))
  expect(footer.getByRole('button', { name: /Read it\?/ }).classList.contains('t-done')).toBe(true)
  expect(footer.getByText('Press ⏎ again').classList.contains('t-done')).toBe(true)
  expect(document.querySelector('[data-waits]')?.getAttribute('data-waits')).toBe('done')
})

it('says to press ⏎ again for an armed button of a hero panel', async () => {
  render(notes())
  document.body.insertAdjacentHTML(
    'beforeend',
    '<div role="dialog" data-hero-panel="spots"><div data-hero-stop tabindex="0"><button>Update</button></div></div>',
  )
  const panel = document.body.lastElementChild
  try {
    act(() => panel?.querySelector<HTMLElement>('[data-hero-stop]')?.focus())
    expect(footer()).not.toContain('Press ⏎ again')
    panel?.querySelector('button')?.setAttribute('data-armed', 'true')
    await vi.waitFor(() => expect(footer()).toContain('Press ⏎ again'))
  } finally {
    panel?.remove()
  }
})

it('finds and folds from the buttons beside the view tabs', () => {
  render(notes())
  fireEvent.click(screen.getByRole('button', { name: 'Fold' }))
  expect(localStorage.getItem('patrol:hero:folded')).toBe('true')
  expect(screen.getByRole('button', { name: 'Unfold' })).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Find' }))
  expect(screen.getByRole('textbox', { name: 'Filter' })).toBeTruthy()
})

it.each([
  ['all fit', 300, [0], []],
  ['some hidden, with room kept for +N', 240, [0], [1, 2]],
  ['the active view past the fold', 240, [2], [0, 1]],
  ['a view that stays beside the active one', 260, [0, 2], [1]],
  ['no room measured', 0, [0], []],
])('fitTabs hides what does not fit and keeps the active view: %s', (_, room, stays, hidden) => {
  expect(fitTabs([100, 100, 100], room, 50, stays)).toEqual(hidden)
})

it('opens the hidden views on = and picks one, which [ ] reach too', () => {
  const size = (name: string, value: number) =>
    Object.defineProperty(HTMLElement.prototype, name, { configurable: true, get: () => value })
  const view = (name: RegExp) => screen.getByRole('button', { name }).getAttribute('aria-pressed')
  size('offsetWidth', 100)
  size('clientWidth', 1000)
  try {
    const { unmount } = render(notes())
    press('Equal', '=')
    expect(menu()).toBeNull()
    unmount()
    size('clientWidth', 200)
    render(
      <BoardFixture.Provider value={testBoard()}>
        <NotesDesk onRead={NOOP} yours={['N3']} />
      </BoardFixture.Provider>,
    )
    press('BracketRight')
    expect(view(/^closed/)).toBe('true')
    press('BracketLeft')
    press('Equal', '=')
    expect(labels()).toEqual(['closed 1'])
    expect(document.querySelector('[data-more-views] .t-you')).toBeTruthy()
    expect(screen.getByRole('menuitem').matches('.t-you, :has(.t-you)')).toBe(true)
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Enter', code: 'Enter' })
    expect(view(/^closed/)).toBe('true')
    expect(menu()).toBeNull()
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, 'offsetWidth')
    Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth')
  }
})

it('drops a waiting second press before Esc leaves the walk', () => {
  let cancel: Parameters<Walk['seat']>[1] | undefined
  const seat: Walk['seat'] = (_, c) => {
    cancel = c
    return NOOP
  }
  render(walked(walkAt(undefined, seat), { confirm: 'Read it?' }))
  expect(cancel?.()).toBe(false)
  press('Enter', 'Enter')
  press('Enter', 'Enter')
  expect(footer()).toContain('esccancel')
  act(() => expect(cancel?.()).toBe(true))
  expect(footer()).toContain('escreturn')
  expect(cancel?.()).toBe(false)
})

function Level({ changed, onClose }: { changed: boolean; onClose: () => void }) {
  const level = useDeskLevel({ close: onClose, changed, to: 'row' })
  return (
    <div {...level}>
      <button type="button" data-desk-close>
        Close
      </button>
      <input aria-label="Text" type="text" defaultValue="typed" />
      <button type="button">Other</button>
    </div>
  )
}

it('a record level takes Esc before the list, its Close first when changed', async () => {
  const close = vi.fn()
  const page = (changed: boolean) => (
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} confirm="Read it?" record={<Level changed={changed} onClose={close} />} />
    </BoardFixture.Provider>
  )
  const { rerender } = render(page(false))
  const field = screen.getByRole<HTMLInputElement>('textbox', { name: 'Text' })
  const shut = screen.getByRole('button', { name: 'Close' })
  const other = screen.getByRole('button', { name: 'Other' })
  const esc = (more?: KeyboardEventInit) =>
    fireEvent.keyDown(document.activeElement ?? document.body, { code: 'Escape', key: 'Escape', ...more })

  act(() => shut.focus())
  press('ArrowUp')
  expect(document.activeElement).not.toBe(field)
  act(() => other.focus())
  expect(footer()).toContain('escrow')
  esc()
  act(() => field.focus())
  esc()
  expect(close).toHaveBeenCalledTimes(2)

  rerender(page(true))
  await frames()
  act(() => field.focus())
  field.setSelectionRange(2, 2)
  expect([footer()?.includes('escclose'), footer()?.includes('⏎')]).toEqual([true, false])
  esc({ repeat: true })
  esc({ isComposing: true })
  expect(document.activeElement).toBe(field)
  esc()
  expect(document.activeElement).toBe(shut)
  expect([footer()?.includes('↑text'), footer()?.includes('escdelete changes')]).toEqual([true, true])
  esc({ repeat: true })
  expect(close).toHaveBeenCalledTimes(2)
  press('ArrowUp')
  expect([document.activeElement, field.selectionStart]).toEqual([field, 2])
  act(() => other.focus())
  esc()
  expect(document.activeElement).toBe(shut)
  esc()
  expect(close).toHaveBeenCalledTimes(3)

  act(() => other.focus())
  press('Enter', 'Enter')
  press('ArrowLeft')
  press('Escape', 'Escape')
  expect(close).toHaveBeenCalledTimes(3)
})

it('drops an armed second press before a record level takes Esc', () => {
  const close = vi.fn()
  const stop = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} onStop={stop} record={<Level changed={false} onClose={close} />} />
    </BoardFixture.Provider>,
  )
  act(() => screen.getByRole('button', { name: 'Other' }).focus())
  press('KeyX', 'x')
  press('Escape', 'Escape')
  expect(close).not.toHaveBeenCalled()
  press('Escape', 'Escape')
  expect(close).toHaveBeenCalledOnce()
})

it('enters a record at the row marked to be entered', () => {
  const record = (
    <>
      <RecordBox>
        <button type="button">First</button>
      </RecordBox>
      <div data-record-row data-desk-into tabIndex={-1}>
        Marked
      </div>
    </>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} record={record} />
    </BoardFixture.Provider>,
  )
  press('Enter', 'Enter')
  expect(focused()).toBe('Marked')
})

const waited = () => [...document.querySelectorAll('[data-waits]')].map(x => x.getAttribute('data-desk-row'))

it.each([
  ['Esc', () => press('Escape', 'Escape')],
  ['a press elsewhere', () => fireEvent.pointerDown(document.body)],
  [
    'its expiry',
    () => {
      act(() => void vi.advanceTimersByTime(5000))
    },
  ],
])('x marks what it will stop until %s', (_, drop) => {
  vi.useFakeTimers()
  onTestFinished(() => void vi.useRealTimers())
  const stop = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} onStop={stop} />
    </BoardFixture.Provider>,
  )
  press('KeyX', 'x')
  expect(waited()).toEqual(['note:N1'])
  drop()
  expect(waited()).toEqual([])
  expect(stop).not.toHaveBeenCalled()
})

function RowsLevel({ stop }: { stop: (row: string) => void }) {
  const first = useRef<HTMLDivElement>(null)
  const level = useDeskLevel({
    close: NOOP,
    changed: false,
    to: 'close record',
    row: () => first.current?.querySelector<HTMLElement>('[data-record-row]') ?? undefined,
  })
  const stops = (row: string) => ({ acts: [{ label: 'Stop', onSelect: () => stop(row) }] })
  return (
    <div>
      <div ref={first}>
        <RecordBox row={stops('one')}>One</RecordBox>
      </div>
      <RecordBox row={stops('two')}>Two</RecordBox>
      <div {...level}>
        <button type="button">In the level</button>
      </div>
    </div>
  )
}

it('x stops the focused record row on the second press, and in a level the row it names', async () => {
  const stop = vi.fn()
  const deskStop = vi.fn()
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} onStop={deskStop} record={<RowsLevel stop={stop} />} />
    </BoardFixture.Provider>,
  )
  const row = (text: string) => screen.getByText(text).closest<HTMLElement>('[data-record-row]')
  const marked = () => [...document.querySelectorAll('[data-waits]')].map(x => x.textContent)
  act(() => row('One')?.focus())
  press('KeyX', 'x')
  expect(marked()).toEqual(['One'])
  act(() => row('Two')?.focus())
  await frames()
  press('KeyX', 'x')
  expect(stop).not.toHaveBeenCalled()
  expect(marked()).toEqual(['Two'])
  press('KeyX', 'x')
  expect(stop.mock.calls).toEqual([['two']])
  act(() => screen.getByRole('button', { name: 'In the level' }).focus())
  await frames()
  press('KeyX', 'x')
  press('KeyX', 'x')
  expect(stop.mock.calls).toEqual([['two'], ['one']])
  expect(deskStop).not.toHaveBeenCalled()
})

it('/ in the record goes to the page’s field, and to the desk’s find without one or from the list', () => {
  const onFind = vi.fn(() => true)
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} onFind={onFind} record={<button type="button">In</button>} />
    </BoardFixture.Provider>,
  )
  const find = () => document.activeElement?.id === 'notes-filter'
  act(() => screen.getByRole('button', { name: 'In' }).focus())
  press('Slash', '/')
  expect([onFind.mock.calls.length, find()]).toEqual([1, false])
  onFind.mockReturnValue(false)
  press('Slash', '/')
  expect([onFind.mock.calls.length, find()]).toEqual([2, true])
  act(() => document.querySelector<HTMLElement>('[data-desk-row]')?.focus())
  press('Slash', '/')
  expect([onFind.mock.calls.length, find()]).toEqual([2, true])
})

describe('the arrows in the filters of a list', () => {
  const call = {
    id: 1,
    at: 1000,
    session: 'item:7:coder:1',
    who: 'coder',
    tool: 'Bash',
    kind: 'git',
    target: 'lanes/i7',
    command: 'git status',
    status: 'ok',
  }
  const calls = { entries: [call], total: 1, window: 2, kinds: ['git'], statuses: ['ok'] }
  const events = [{ seq: 1, at: 1000, kind: 'mr.changed', actor: 'patrol', text: 'sent' }]

  it.each([
    ['Calls', 'Task or issue', 'call-1', <LazyCallsPage key="calls" desk={{ wide: false }} />],
    [
      'Events',
      'Item or task',
      'event-1',
      <EventsPage key="events" events={events} desk={{ wide: false, end: <i /> }} />,
    ],
  ])('lead out of a text field of %s to the first entry and back over the fields', async (_, name, id, list) => {
    onTestFinished(stubLayout())
    const fetched = vi.spyOn(globalThis, 'fetch')
    fetched.mockImplementation(() => Promise.resolve(new Response(JSON.stringify(calls))))
    onTestFinished(() => fetched.mockRestore())
    render(
      <BoardFixture.Provider value={testBoard()}>
        <PanelContext.Provider value={false}>
          <NotesDesk onRead={NOOP} record={<Suspense>{list}</Suspense>} />
        </PanelContext.Provider>
      </BoardFixture.Provider>,
    )
    await waitFor(() => expect(document.getElementById(id)).toBeTruthy())
    const field = screen.getByRole('textbox', { name })
    const agent = screen.getByRole('button', { name: /^Agent/ })
    const walk = (code: string, there: () => boolean) => {
      for (let n = 0; n < 9 && !there(); n++) press(code, code)
      expect(there()).toBe(true)
    }
    act(() => field.focus())
    walk('ArrowDown', () => !!document.activeElement?.closest('#' + id))
    walk('ArrowUp', () => document.activeElement === agent)
  })
})

it('Esc disarms a clicked button before it leaves the record', () => {
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} record={<Cmd cmd="" label="Wipe" confirm="Wipe it?" onPress={NOOP} />} />
    </BoardFixture.Provider>,
  )
  const button = screen.getByRole('button', { name: 'Wipe' })
  act(() => button.focus())
  fireEvent.click(button)
  expect(button.hasAttribute('data-armed')).toBe(true)
  press('Escape', 'Escape')
  expect([button.hasAttribute('data-armed'), footer()?.includes('esclist')]).toEqual([false, true])
  press('Escape', 'Escape')
  expect(footer()).toContain('escblocks')
})

it('a question an answer opened waits for the first letter', async () => {
  const onPost = vi.fn()
  render(walked(walkAt({ seq: 1, of: 'N1', ask: '7', auto: true }), { choices: [choice('Post', { press: onPost })] }))
  await frames()
  expect(menu()).toBeTruthy()
  press('KeyA', 'a')
  expect(onPost).not.toHaveBeenCalled()
  expect(menu()).toBeTruthy()
})
