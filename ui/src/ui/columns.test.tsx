import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { frameBlock } from '../app/blocks'
import { watchKeys } from '../app/key-echo'
import { carryPinOrigin, openFromPin, pinOrigin, takePinReturn } from '../app/pin-return'
import { testBoard } from '../fixtures/test-board'
import { PanelContext } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { Columns, firstWhole, useColumnPicks, type Column, type ColumnRow } from './columns'
import { useRecordRow } from './desk-keys'

const sent = vi.hoisted(() => vi.fn())

const rowsOf = (base: string, names: string[]): ColumnRow[] =>
  names.map(name => ({ key: name, title: name, href: `${base}/${name}`, line: name }))

const POND = ['heron', 'newt', 'frog']

// Pond → a bird → its files → a file, at the depth of `path`; `loading` leaves out what the picked row opens.
function Pond({
  start = [],
  loading = false,
  widens = false,
  grid = false,
}: {
  start?: string[]
  loading?: boolean
  widens?: boolean
  grid?: boolean
}) {
  const [path, setPath] = useState(start)
  const [q, setQ] = useState('')
  const [bird, , file] = path
  const { picks, pick } = useColumnPicks({ pond: bird, bird: path[1], files: file })
  const at = (...rest: string[]) => ['#pond', ...rest].join('/')
  const names = POND.filter(x => x.includes(q))
  const shown = bird ?? names.find(x => x === picks.pond) ?? names.at(0) ?? ''
  const all: Column[] = [
    {
      id: 'pond',
      name: 'pond',
      title: 'Pond',
      href: at(),
      rows: rowsOf(at(), names),
      grid,
      find: { q, setQ },
      acts: [{ label: 'Feed', onSelect: sent }],
      head: (
        <div data-find>
          <input aria-label="Find" value={q} onChange={e => setQ(e.target.value)} />
        </div>
      ),
    },
    { id: 'bird', name: shown, title: 'Bird', href: at(shown), rem: 24, rows: rowsOf(at(shown), ['files']) },
    {
      id: 'files',
      name: 'files',
      title: 'Files',
      href: at(shown, 'files'),
      rem: 18,
      rows: rowsOf(at(shown, 'files'), ['a.md', 'b.md']),
    },
    {
      id: 'text',
      name: file ?? 'text',
      title: 'Text',
      href: at(shown, 'files', file ?? picks.files ?? 'a.md'),
      body: (
        <>
          <button type="button">One</button>
          <textarea aria-label="Draft" />
        </>
      ),
    },
  ]
  return (
    <PanelContext.Provider value={false}>
      <BoardFixture.Provider value={testBoard()}>
        <output>{path.join('/')}</output>
        <Columns
          columns={all.slice(0, Math.min(all.length, path.length + (loading ? 1 : 2)))}
          at={path.length}
          home={{ label: 'home', href: '#home' }}
          picks={picks}
          onPick={pick}
          onGo={href => setPath(href.split('/').slice(1))}
          widens={widens}
        />
      </BoardFixture.Provider>
    </PanelContext.Provider>
  )
}

beforeEach(() => {
  sessionStorage.clear()
  sent.mockClear()
})
afterEach(cleanup)

const press = (code: string, key = code) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key })
// The browser clicks a link on an Enter the page leaves to it.
const enter = () => press('Enter') && fireEvent.click(document.activeElement ?? document.body)
const at = () => document.querySelector('output')?.textContent
const foot = () => screen.getByRole('contentinfo').textContent
const spines = () => [...document.querySelectorAll('[data-spine]')].map(x => x.getAttribute('data-spine'))
const columns = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column'))
const picked = () =>
  document.querySelector('[data-page-block="list"] [aria-current]')?.getAttribute('data-column-row') ?? undefined
const closing = () =>
  [...document.querySelectorAll('[data-closing]')].map(
    x => x.getAttribute('data-spine') ?? x.getAttribute('data-column') ?? '',
  )
const spine = (title: string) => document.querySelector(`[data-spine="${title}"]`) ?? document.body

it.each<[string, Partial<ColumnRow>, string]>([
  ['the right sign on a row that opens the next column', {}, '0px 3px 0px 0px'],
  ['the whole frame on a row that leaves or acts', { away: sent }, '1.5px'],
  ['the right sign on a row marked to open beside', { away: sent, beside: true }, '0px 3px 0px 0px'],
])('draws %s', async (_, more, width) => {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    return this.tagName === 'FOOTER' ? new DOMRect(0, 700, 1000, 32) : new DOMRect(10, 10, 200, 28)
  })
  const rows = rowsOf('#pond', ['heron']).map(r => ({ ...r, ...more }))
  render(
    <BoardFixture.Provider value={testBoard()}>
      <Columns
        columns={[{ id: 'pond', name: 'pond', title: 'Pond', href: '#pond', rows }]}
        at={0}
        home={{ label: 'home', href: '#home' }}
        picks={{}}
        onPick={() => {}}
        onGo={() => {}}
      />
    </BoardFixture.Provider>,
  )
  await waitFor(() => expect(document.querySelector<HTMLElement>('[data-cue="edge"]')?.style.borderWidth).toBe(width))
  vi.restoreAllMocks()
})

it('goes deeper and back by key with the footer naming both', () => {
  render(<Pond />)
  expect(foot()).toMatch(/^[^→]*⏎.*heron.*esc.*home/)
  press('KeyJ', 'j')
  press('ArrowDown')
  press('KeyK', 'k')
  expect(picked()).toBe('newt')
  expect(document.activeElement?.getAttribute('data-column-row')).toBe('newt')
  for (const code of ['ArrowRight', 'ArrowLeft']) press(code)
  expect(at()).toBe('')
  enter()
  expect([at(), spines(), columns()]).toEqual(['newt', ['home', 'Pond'], ['newt', 'files']])
  expect(foot()).toMatch(/⏎.*files.*esc.*Pond/)
  enter()
  expect(at()).toBe('newt/files')
  enter()
  expect(at()).toBe('newt/files/a.md')
  expect(foot()).toMatch(/esc.*Files/)
  for (const code of ['ArrowRight', 'ArrowLeft']) press(code)
  expect(at()).toBe('newt/files/a.md')
  for (const path of ['newt/files', 'newt', '']) {
    press('Escape')
    expect(at()).toBe(path)
  }
  expect(picked()).toBe('newt')
})

it('goes back to the desk pin from the column it opened, one column back deeper', ({ onTestFinished }) => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh') // draws the key caps
  onTestFinished(() => void vi.restoreAllMocks())
  location.hash = '#/patrol'
  openFromPin({ route: '#pond/newt', id: 2, at: 1, wide: false })
  render(<Pond start={['newt']} />)
  expect(foot()).toMatch(/esc.*Patrol/)
  expect(spines()).toEqual(['Patrol', 'Pond'])
  expect(spine('Patrol').querySelector('kbd')).not.toBeNull()
  expect(spine('Pond').querySelector('kbd')).toBeNull()
  carryPinOrigin('#pond/newt/files', () => (location.hash = '#pond/newt/files'))
  enter()
  expect(foot()).toMatch(/esc.*Bird/)
  press('Escape')
  expect(at()).toBe('newt')
  location.hash = '#pond/newt'
  press('Escape')
  expect(location.hash).toBe('#/patrol')
  expect(takePinReturn()?.id).toBe(2)
})

it('keeps the desk pin when its page rewrites the address, as a feature sub-page does', async ({ onTestFinished }) => {
  // A replace keeps the key of the history entry.
  const observer = globalThis.ResizeObserver
  vi.stubGlobal('NavigateEvent', class extends Event {})
  vi.stubGlobal('navigation', { currentEntry: { key: 'page' } })
  onTestFinished(() => {
    vi.unstubAllGlobals()
    vi.stubGlobal('ResizeObserver', observer)
  })
  location.hash = '#/patrol'
  openFromPin({ route: '#pond/newt/garage', id: 2, at: 1, wide: false })
  location.replace('#pond/newt')
  await waitFor(() => expect(pinOrigin('#pond/newt')?.id).toBe(2))
  render(<Pond start={['newt']} />)
  expect(foot()).toMatch(/esc.*Patrol/)
  press('Escape')
  expect(location.hash).toBe('#/patrol')
  expect(takePinReturn()?.id).toBe(2)
})

it('moves the row from the search, which Escape clears before it is left', () => {
  render(<Pond />)
  press('Slash', '/')
  expect(document.activeElement).toBe(screen.getByLabelText('Find'))
  press('ArrowDown')
  expect(picked()).toBe('newt')
  fireEvent.change(screen.getByLabelText('Find'), { target: { value: 'fr' } })
  expect(picked()).toBe('frog')
  press('Escape')
  expect(screen.getByLabelText<HTMLInputElement>('Find').value).toBe('')
  press('Escape')
  expect(document.activeElement?.getAttribute('data-column-row')).toBe('newt')
  expect(at()).toBe('')
})

it('answers a key that moves nothing', () => {
  const unwatch = watchKeys(() => true)
  const nudged = () => {
    const el = document.querySelector('[data-nudge]')
    return [el?.getAttribute('data-column-row') ?? el?.getAttribute('data-column'), el?.getAttribute('data-nudge')]
  }
  render(<Pond />)
  press('ArrowUp')
  expect(nudged()).toEqual(['heron', 'up'])
  cleanup()
  render(<Pond start={['newt', 'files', 'a.md']} />)
  press('ArrowRight')
  expect(nudged()).toEqual(['a.md', 'right'])
  cleanup()
  render(<Pond start={['newt']} />)
  press('Space', ' ')
  expect(document.querySelector('footer [data-echo] kbd')?.textContent).toBe('space')
  unwatch()
})

it('keeps each column’s row and scroll over a remount', () => {
  const box = () => document.querySelector('[data-page-block="list"] .overflow-y-auto:last-child') ?? document.body
  const first = render(<Pond />)
  press('ArrowDown')
  box().scrollTop = 40
  fireEvent.scroll(box())
  first.unmount()
  render(<Pond />)
  expect(picked()).toBe('newt')
  expect(box().scrollTop).toBe(40)
})

it('returns through a spine and dims what it closes', () => {
  render(<Pond start={['newt', 'files', 'b.md']} />)
  expect(spines()).toEqual(['home', 'Pond', 'Bird'])
  expect(closing()).toEqual([])
  fireEvent.mouseEnter(spine('Pond'))
  expect(closing()).toEqual(['Bird', 'files', 'b.md'])
  fireEvent.mouseLeave(spine('Pond'))
  expect(closing()).toEqual([])
  const back = spine('Bird')
  if (back instanceof HTMLElement) act(() => back.focus())
  expect(closing()).toEqual(['files', 'b.md'])
  expect(foot()).toMatch(/⏎.*Bird/)
  fireEvent.mouseEnter(screen.getByText('a.md'))
  expect(closing()).toEqual(['b.md'])
  fireEvent.click(spine('Pond'))
  expect([at(), closing()]).toEqual(['', []])
  expect(picked()).toBe('newt')
})

it('keeps a column active after Enter on a spine the mouse left', () => {
  render(<Pond start={['newt', 'files']} />)
  const pond = spine('Pond')
  if (pond instanceof HTMLElement) act(() => pond.focus())
  fireEvent.mouseEnter(pond)
  fireEvent.mouseLeave(pond)
  // Enter on a link clicks it.
  fireEvent.click(pond)
  expect(at()).toBe('')
  expect(document.querySelector('[data-column] [data-on]')).toBeTruthy()
  enter()
  expect(at()).toBe('newt')
  press('Escape')
  expect(at()).toBe('')
})

it('walks the spines with the arrows and leaves them by Escape', () => {
  render(<Pond start={['newt', 'files']} />)
  spines().forEach((title, n) => {
    spine(title ?? '').getBoundingClientRect = () => new DOMRect(n * 40, 0, 32, 400)
  })
  const pond = spine('Pond')
  if (pond instanceof HTMLElement) act(() => pond.focus())
  press('ArrowLeft')
  expect(document.activeElement).toBe(spine('home'))
  press('ArrowLeft')
  expect(document.activeElement).toBe(spine('home'))
  press('Escape')
  expect([at(), document.activeElement?.getAttribute('data-column-row')]).toEqual(['newt/files', 'a.md'])
})

it('stays on the page on Esc from its framed list', () => {
  render(<Pond start={['newt']} />)
  act(() => void frameBlock('list'))
  expect(document.activeElement?.getAttribute('data-page-block')).toBe('list')
  press('Escape')
  expect(at()).toBe('newt')
})

it('opens a row’s own buttons by Space and holds one overlay', async () => {
  render(<Pond />)
  press('Space', ' ')
  const menu = await screen.findByRole('menu')
  press('ArrowRight')
  expect(at()).toBe('')
  press('Space', ' ')
  expect(screen.getAllByRole('menu')).toHaveLength(1)
  fireEvent.click(within(menu).getByRole('menuitem', { name: /Feed/ }))
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
  expect(sent).toHaveBeenCalledTimes(1)
})

it('slides on a move, not as the first width is measured or a column loads', () => {
  const slides = vi.fn()
  Object.defineProperty(Element.prototype, 'animate', { configurable: true, value: slides })
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1700)
  vi.spyOn(HTMLElement.prototype, 'offsetLeft', 'get').mockImplementation(function (this: HTMLElement) {
    return [...document.querySelectorAll('[data-column]')].indexOf(this) * 100
  })
  try {
    const { rerender } = render(<Pond start={['newt', 'files']} loading />)
    expect(columns()).toEqual(['pond', 'newt', 'files'])
    rerender(<Pond />)
    expect(columns()).toEqual(['newt', 'files', 'text'])
    expect(slides).not.toHaveBeenCalled()
    press('Escape')
    expect(columns()).toEqual(['pond', 'newt', 'files'])
    expect(slides).toHaveBeenCalled()
  } finally {
    Reflect.deleteProperty(Element.prototype, 'animate')
    vi.restoreAllMocks()
  }
})

it.each([
  [false, '26rem', ['home'], ['pond', 'heron', 'files']],
  [true, '63.75rem', ['home', 'Pond'], ['heron', 'files']],
])('takes the desk record’s width for a grid column (%s) and folds it for it', (grid, width, passed, deeper) => {
  // 1728px
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1704)
  // The column's width at each scroll to the picked row.
  const scrolled: (string | undefined)[] = []
  vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
    if (this.matches('[aria-current]')) scrolled.push(this.closest<HTMLElement>('[data-column]')?.style.width)
  })
  try {
    render(<Pond grid={grid} />)
    expect(document.querySelector<HTMLElement>('[data-column="pond"]')?.style.width).toBe(width)
    expect(scrolled.at(-1)).toBe(width)
    enter()
    expect([spines(), columns()]).toEqual([passed, deeper])
  } finally {
    vi.restoreAllMocks()
  }
})

it('leaves a draft in a content’s field by Escape and keeps it', () => {
  render(<Pond start={['newt', 'files', 'a.md']} />)
  const draft = screen.getByLabelText<HTMLTextAreaElement>('Draft')
  draft.focus()
  fireEvent.change(draft, { target: { value: 'half a word' } })
  press('ArrowLeft')
  expect(foot()).toMatch(/esc.*leave the field/)
  press('Escape')
  expect(foot()).not.toContain('leave the field')
  expect(at()).toBe('newt/files/a.md')
  expect(document.activeElement).not.toBe(draft)
  expect(draft.value).toBe('half a word')
})

// A list and its content, whose Ship is drawn once `ready`; `deep` opens the content after it, which stands alone.
function Dock({
  at,
  ready = true,
  deep = false,
  widens = false,
}: {
  at: number
  ready?: boolean
  deep?: boolean
  widens?: boolean
}) {
  const columns: Column[] = [
    { id: 'dock', name: 'dock', title: 'Dock', href: '#dock', rem: 28, rows: rowsOf('#dock', ['boat']) },
    {
      id: 'boat',
      name: 'boat',
      title: 'Boat',
      href: '#dock/boat',
      main: ['[data-ship]', '[data-hold]'],
      deeper: '[data-hold]',
      body: (
        <>
          <button type="button">Paint</button>
          {ready && (
            <button type="button" data-ship>
              Ship
            </button>
          )}
          <button type="button" data-hold disabled={!ready}>
            Hold
          </button>
        </>
      ),
    },
    { id: 'hold', name: 'hold', title: 'Hold', href: '#dock/boat/hold', alone: true, body: 'crates' },
  ]
  return (
    <PanelContext.Provider value={false}>
      <BoardFixture.Provider value={testBoard()}>
        <Columns
          columns={deep ? columns : columns.slice(0, 2)}
          at={at}
          home={{ label: 'home', href: '#home' }}
          picks={{ dock: 'boat' }}
          onPick={sent}
          onGo={sent}
          widens={widens}
        />
      </BoardFixture.Provider>
    </PanelContext.Provider>
  )
}

it('enters a content at its main action, one drawn late too, and leaves the focus alone after a key', async () => {
  const held = () => document.activeElement?.textContent
  const view = render(<Dock at={0} />)
  view.rerender(<Dock at={1} />)
  expect(held()).toBe('Ship')
  await waitFor(() => expect(foot()).toMatch(/⏎ ?Ship/))
  view.rerender(<Dock at={2} deep />)
  expect([spines(), columns()]).toEqual([['home', 'Dock', 'Boat'], ['hold']])
  view.rerender(<Dock at={1} />)
  expect(held()).toBe('Hold')
  cleanup()
  for (const [key, name] of [
    [false, 'Ship'],
    [true, 'boat'],
  ] as const) {
    const late = render(<Dock at={1} ready={false} />)
    const pane = document.activeElement
    expect(pane?.getAttribute('data-column')).toBe('boat')
    if (key) press('KeyQ', 'q')
    late.rerender(<Dock at={1} />)
    await act(() => new Promise(r => requestAnimationFrame(r)))
    if (key) expect(document.activeElement).toBe(pane)
    else expect(held()).toBe(name)
    cleanup()
  }
})

it('keeps the main action in sight while the content is still drawn, until a key', async () => {
  render(<Dock at={1} />)
  const ship = screen.getByRole('button', { name: 'Ship' })
  expect(document.activeElement).toBe(ship)
  const shown = vi.fn()
  ship.scrollIntoView = shown
  const grow = () =>
    act(async () => {
      ship.before(document.createElement('p'))
      await Promise.resolve()
    })
  await grow()
  expect(shown).toHaveBeenCalled()
  press('KeyQ', 'q')
  shown.mockClear()
  await grow()
  expect(shown).not.toHaveBeenCalled()
})

const Boat = ({ n }: { n: number }) => {
  const [on, setOn] = useState(false)
  const acts = [{ label: 'Drop', onSelect: sent }]
  return (
    <div {...useRecordRow({ enter: () => setOn(!on), label: on ? 'Unload' : 'Load', acts })} id={'boat-' + n}>
      <input data-row-acts aria-label={'Note ' + n} />
    </div>
  )
}

const Boats = ({ marks }: { marks: boolean }) => (
  <PanelContext.Provider value={false}>
    <BoardFixture.Provider value={testBoard()}>
      <Columns
        columns={[
          { id: 'dock', name: 'dock', title: 'Dock', href: '#dock', rem: 28, rows: rowsOf('#dock', ['boats']) },
          {
            id: 'boats',
            name: 'boats',
            title: 'Boats',
            href: '#dock/boats',
            marks,
            main: ['#boat-1'],
            body: [1, 2].map(n => <Boat key={n} n={n} />),
            foot: <p>Two boats</p>,
          },
        ]}
        at={1}
        home={{ label: 'home', href: '#home' }}
        picks={{ dock: 'boats' }}
        onPick={sent}
        onGo={sent}
      />
    </BoardFixture.Provider>
  </PanelContext.Provider>
)

it('gives the marked rows of a content their own Enter, label and actions', async () => {
  render(<Boats marks />)
  expect(document.activeElement?.id).toBe('boat-1')
  await waitFor(() => expect(foot()).toMatch(/⏎ ?Load/))
  for (const id of ['boat-2', 'boat-1']) {
    act(() => document.getElementById(id)?.focus())
    expect(foot()).toMatch(/⏎ ?Load.*space ?actions/)
  }
  press('Enter')
  await waitFor(() => expect(foot()).toMatch(/⏎ ?Unload/))
  press('Space', ' ')
  const items = [...(await screen.findByRole('menu')).querySelectorAll('[role="menuitem"]')]
  expect(items.map(x => x.querySelector('.truncate')?.textContent)).toEqual(['Unload', 'Drop'])
  press('Escape')
  act(() => screen.getByLabelText('Note 1').focus())
  press('Escape')
  expect(document.activeElement?.id).toBe('boat-1')
  expect(screen.getByText('Two boats').closest('[data-desk-body]')).toBeNull()
  cleanup()
  render(<Boats marks={false} />)
  expect(document.querySelector('[data-record-row]')).toBeNull()
})

it('widens the content by o and folds it back, by Escape before it goes back', () => {
  render(<Pond start={['newt', 'files']} widens />)
  const narrow = [
    ['home', 'Pond', 'Bird'],
    ['files', 'text'],
  ]
  const wide = [['home', 'Pond', 'Bird', 'Files'], ['b.md']]
  const drawn = () => [spines(), columns()]
  press('ArrowDown')
  expect(foot()).toMatch(/o ?widen/)
  press('KeyO', 'o')
  expect(at()).toBe('newt/files/b.md')
  expect(drawn()).toEqual(wide)
  expect(foot()).toMatch(/esc ?fold back/)
  const one = screen.getByRole('button', { name: 'One' })
  act(() => one.focus())
  press('KeyO', 'o')
  expect([drawn(), document.activeElement]).toEqual([[narrow[0], ['files', 'b.md']], one])
  press('KeyO', 'o')
  press('Escape')
  expect([at(), drawn()]).toEqual(['newt/files/b.md', [narrow[0], ['files', 'b.md']]])
  press('Escape')
  expect([at(), picked()]).toEqual(['newt/files', 'b.md'])
  enter()
  press('KeyO', 'o')
  fireEvent.click(spine('Files'))
  enter()
  expect(columns()).toEqual(['files', 'b.md'])
})

it('takes no o without widens, over a list, or in a content that stands alone', () => {
  const answers = () => {
    const was = [at(), columns()]
    press('KeyO', 'o')
    expect(foot()).not.toMatch(/widen|fold back/)
    expect([at(), columns()]).toEqual(was)
  }
  render(<Pond start={['newt', 'files', 'a.md']} />)
  answers()
  cleanup()
  render(<Pond start={['newt']} widens />)
  answers()
  cleanup()
  const view = render(<Dock at={1} widens />)
  press('KeyO', 'o')
  expect(columns()).toEqual(['boat'])
  view.rerender(<Dock at={2} deep widens />)
  answers()
  view.rerender(<Dock at={1} widens />)
  expect(columns()).toEqual(['dock', 'boat'])
})

it.each([
  [1280, 1, 2],
  [1488, 1, 2],
  [1728, 0, 1],
])('at %i px draws whole from column %i of three and %i of four, and one that stands alone', (px, three, four) => {
  const strip = (px - 24) / 16
  expect(firstWhole([{ rem: 26 }, { rem: 24 }, {}], strip)).toBe(three)
  expect(firstWhole([{ rem: 26 }, { rem: 24 }, { rem: 18 }, {}], strip)).toBe(four)
  expect(firstWhole([{ rem: 26 }, { rem: 24 }, { rem: 18 }, { min: 28 }], strip)).toBe(1)
  expect(firstWhole([{ rem: 28 }, {}, { alone: true }], strip)).toBe(2)
  expect(firstWhole([{ rem: 28 }, { alone: true }], strip)).toBe(1)
})

it.each([1100, 1280, 1728])('at %i px folds left of a shared list as beside one content', px => {
  const strip = (px - 24) / 16
  const left = [{ rem: 26 }, { rem: 24 }]
  const list = { rem: 18 }
  const last = { min: 28 }
  expect(firstWhole([...left, { ...list, shares: true }, last], strip)).toBe(firstWhole([...left, {}], strip))
  expect(firstWhole([...left, list, last], strip)).toBe(px < 1280 ? 2 : 1)
})
