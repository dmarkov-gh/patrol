import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useEffect, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  BoardFixture,
  Cmd,
  featureHref,
  garageAnchor,
  ListDetail,
  pageRoute,
  PanelContext,
  usePickRow,
} from '../../sdk'
import { backToPin, KIT_CONFIG, pinOrigin, stubLayout, testBoard } from '../../sdk/testing'
import { PatrolDesk } from './desk'
import { firstPick, landingOf, patrolViews } from './desk-rows'

import type { ActList, Board, Cause, ListDesk, ListPage, PinsView, Reading } from '../../sdk'

const NEW_CAPTURE = '20261121T001500Z-slow-board'
const OLD_CAPTURE = '20261120T234900Z-slow-board'
const DAY = {
  starts: [1000],
  points: [1000, 1060].map(at => ({
    at,
    goroutines: 1,
    heap_live: 1,
    alloc_rate: 1,
    pool_waits: 0,
    longest_hold_ms: 1,
  })),
}

// Runtime's reading, day and captures; with none the reading is refused.
let vitals: Reading | undefined

const CAPTURES = [NEW_CAPTURE, OLD_CAPTURE].map(name => ({ name, at: '2026-11-21T00:15:00Z', reason: 'slow-board' }))

const answerOf = (url: string) => {
  if (url.endsWith('/api/runtime') && vitals) return new Response(JSON.stringify(vitals))
  if (url.endsWith('/api/runtime/history')) return new Response(JSON.stringify(DAY))
  if (url.endsWith('/api/profiles')) return new Response(JSON.stringify(CAPTURES))
  if (url.includes('/api/profiles/'))
    return new Response(JSON.stringify({ ...CAPTURES[0], pools: [], groups: [{ count: 2, wait: 'select' }] }))
  if (url.endsWith('/api/runtime')) return new Response('', { status: 503 })
  if (url.endsWith('/api/config')) return new Response(JSON.stringify(KIT_CONFIG))
  return new Response(/deliveries|subscriptions|journal|plans/.test(url) ? '[]' : '{"ok":true}')
}
const sent = vi.fn((url: string, _init?: RequestInit) => Promise.resolve(answerOf(url)))
const argsOf = (body: unknown): unknown =>
  body instanceof URLSearchParams ? JSON.parse(body.get('args') ?? 'null') : undefined
const posts = () =>
  sent.mock.calls
    .filter(([, init]) => init?.method === 'POST')
    .map(([url, init]) => [url.split('/').at(-1), argsOf(init?.body)])

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  history.replaceState(null, '', '/#/patrol')
  Reflect.set(globalThis, 'innerWidth', 1280)
  vi.stubGlobal('fetch', sent)
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vitals = undefined
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const press = (code: string, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, ...more })
const enter = () => press('Enter', { key: 'Enter' })
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
const labels = () => [...document.querySelectorAll('[role="menu"] [role="menuitem"]')].map(x => x.textContent)
const inMenu = (name: RegExp) => within(screen.getByRole('menu')).getByRole('menuitem', { name })
const said = () => within(screen.getByRole('contentinfo')).getByRole('status').textContent

const NO_LINKS = { deliveries: [], subscriptions: [] }

const NOW = Math.floor(Date.now() / 1000)

const cause = (what: string, over: Partial<Cause> = {}): Cause => ({
  id: what,
  kind: 'problem',
  what,
  why: 'it broke',
  since: NOW - 60,
  fix: { kind: 'none' },
  ...over,
})

const settled = (what: string, seq: number): Cause =>
  cause(what, {
    group: 'fine',
    journal: what,
    verdict: { kind: 'fine', source: 'mechanic', text: 'transient' },
    mechanic: { seq, at: 100, delivery: 'read', run: 40, ended: 200, result: 'clean' },
  })

const CHECK = { name: 'net', type: 'tcp', state: 'down', every: 60 }
const down = cause('net is down', { group: 'fix', fix: { kind: 'check', name: 'net' } })

type Pin = PinsView['items'][number]
const pin = (id: number, over: Partial<Pin> = {}): Pin => ({
  id,
  route: 'patrol/feature/store',
  kind: 'feature',
  widget: 'feature',
  name: 'Feature',
  label: 'pin ' + id,
  cols: 1,
  rows: 1,
  sizes: ['1x1', '2x1'],
  size: 's',
  body: {
    head: { title: 'store' },
    parts: ['ready', 'backed up'].map(text => ({ kind: 'line', spans: [{ text, tone: 'done' }] })),
  },
  ...over,
})
const pinned = (...items: Pin[]) => testBoard({ pins: { place: 'top', fold: 'folds', items } })

const deskOn = (b: Board, heroActs: ActList = [], list?: (page: ListPage, desk: ListDesk) => ReactNode) => (
  <BoardFixture.Provider value={b}>
    <PatrolDesk
      q=""
      setQ={() => {}}
      heroActs={heroActs}
      critters={<a href="#/patrol/critters/steward">the critters</a>}
      plans={<a href="#/patrol/plans/guard/pond">the plans</a>}
      settings={<a href="#/patrol/settings/kube">the settings</a>}
      list={list}
      feature={(name, wide) => (
        <div data-preview={wide ? 'wide' : 'narrow'}>
          <a href={featureHref(name) + '/tab/access'}>access of {name}</a>
          {name === 'store' && (
            <span data-press="x">
              <Cmd
                cmd="feature"
                args={{ state: 'off', name }}
                label="Turn off"
                confirm="Turn off store"
                track={false}
              />
            </span>
          )}
        </div>
      )}
    />
  </BoardFixture.Provider>
)
const draw = (b: Board, heroActs: ActList = []) => render(deskOn(b, heroActs))
const pickSection = (name: string) =>
  fireEvent.click(document.querySelector(`[data-desk-row="section:${name}"]`) ?? document.body)
const widget = (id: number) => document.querySelector<HTMLElement>(`[data-pin="${id}"]`)
const listRow = (key: string) => document.querySelector(`[data-desk-row="${key}"]`)
const at = (hash: string) => waitFor(() => expect(location.hash).toBe(hash))
const focused = (el: () => Element | null) => waitFor(() => expect(document.activeElement).toBe(el()))
// The list of a desk with a widened record.
const strip = () => document.querySelector('[data-spine="home"]')
const o = () => press('KeyO', { key: 'o' })

describe('a Garage row on the desk', () => {
  it('runs its fix on Enter and lists the rest on Space', async () => {
    draw(testBoard({ checks: [CHECK], causes: [down] }))
    expect(picked()).toBe('cause:net is down')
    enter()
    expect(posts()).toEqual([])
    enter()
    await waitFor(() => expect(posts()).toEqual([['check-run', { name: 'net' }]]))
    press('Escape', { key: 'Escape' })
    press('Space')
    const all = labels().join('|')
    for (const label of ['Run check', 'Dismiss', 'Copy the text', 'Widen']) expect(all).toContain(label)
  })

  it('marks its own take seen from the menu and every settled one with s', async () => {
    draw(testBoard({ causes: [settled('a', 7), settled('b', 9), settled('c', 9)] }))
    fireEvent.click(document.querySelector('[data-desk-row="cause:a"]') ?? document.body)
    press('Space')
    fireEvent.click(inMenu(/Mark seen$/))
    await waitFor(() => expect(posts()).toEqual([['cause-seen', { ids: [7] }]]))
    press('KeyS', { key: 's' })
    await waitFor(() => expect(posts()[1]).toEqual(['cause-seen', { ids: [7, 9] }]))
  })

  it('says why s and a do nothing, and sends nothing', () => {
    const account = { profile: 'work', state: 'rejected', rejected_until: NOW + 600 }
    const b = testBoard({ causes: [down] })
    Reflect.set(b, 'accounts', [account])
    Reflect.set(b, 'areas', [{ area: { agent: 'mechanic', profile: 'work' }, profile: 'work' }])
    draw(b)
    press('KeyS', { key: 's' })
    expect(said()).toBe('No Garage row to mark seen')
    press('KeyA', { key: 'a' })
    expect(said()).toContain('usage limit')
    expect(screen.queryByRole('menu')).toBeNull()
    expect(posts()).toEqual([])
  })

  it('opens a terminal with t only for a session with one on its item', async () => {
    const step = { name: 'item:2:coder:1', kind: 'step', state: 'running', item: 'issue' } as const
    const at = (call: boolean) =>
      deskOn(testBoard({ causes: [cause('stuck', { item: 2 })], sessions: [{ ...step, call }] }))
    const focused = () => sent.mock.calls.filter(([url]) => url === '/patrol/focus')
    const { rerender } = render(at(true))
    press('KeyT', { key: 't' })
    expect(focused()).toEqual([])
    rerender(at(false))
    press('KeyT', { key: 't' })
    await waitFor(() => expect(focused()).toHaveLength(1))
  })

  it('dismisses with x', async () => {
    draw(testBoard({ causes: [down] }))
    press('KeyX', { key: 'x' })
    await waitFor(() => expect(posts()).toEqual([['dismiss', { name: 'net is down' }]]))
  })

  it('opens the chat launch with a, Start in focus', async () => {
    draw(testBoard({ causes: [down] }))
    press('KeyA', { key: 'a' })
    await waitFor(() => expect(document.activeElement?.textContent).toMatch(/^Start/))
  })
})

describe('the group heads', () => {
  it('draws o on the picked row’s group alone', () => {
    draw(testBoard({ checks: [CHECK], causes: [down] }))
    const full = () =>
      within(document.querySelector<HTMLElement>('[data-page-block="list"]') ?? document.body)
        .getAllByTitle(/^widen$/)
        .map(x => x.closest('section')?.contains(document.querySelector('[data-desk-row][aria-current]')))
    expect(full()).toEqual([true])
    press('KeyJ', { shiftKey: true })
    expect(full()).toEqual([true])
  })
})

describe('the pages on the desk', () => {
  it('draws the picked section on the right', async () => {
    const told = { id: 7, text: 'Be brief', target: '', source: 'user', state: 'on' }
    draw({ ...pinned(pin(1), pin(2, { broken: 'gone' }), pin(3)), instructions: [told] })
    pickSection('pins')
    expect([...document.querySelectorAll('[data-pin]')].map(x => x.getAttribute('data-pin'))).toEqual(['1', '3'])
    expect(document.querySelector('[data-desk] footer')?.textContent).toMatch(/^Pins/)
    pickSection('instructions')
    expect(await screen.findByText('Be brief', { exact: false })).toBeTruthy()
    expect(widget(1)).toBeNull()
    press('KeyN', { key: 'n' })
    const field = screen.getByPlaceholderText('What sessions should do')
    expect(document.activeElement).toBe(field)
    pickSection('critters')
    screen.getByText('the critters').focus()
    press('KeyG', { key: 'g' })
    expect(screen.getByRole('button', { name: 'List' })).toBeTruthy()
    expect(document.activeElement?.hasAttribute('data-desk-detail')).toBe(true)
  })

  it.each(['critters', 'settings', 'plans'])('gives the %s row no o', name => {
    draw(testBoard({}))
    pickSection(name)
    const before = location.hash
    o()
    expect(location.hash).toBe(before)
    expect(document.querySelector('[data-spine]')).toBeNull()
    expect(screen.getByRole('contentinfo').textContent).not.toMatch(/o(widen|open|full)/)
    expect(document.querySelector('[data-page-block="list"]')?.textContent).not.toMatch(/o(widen|open|full)/)
  })

  it('moves the focus from an instruction to its form and back', async () => {
    const told = { id: 7, text: 'Be brief', target: '', source: 'user', state: 'on' }
    draw({ ...pinned(pin(1)), instructions: [told] })
    pickSection('instructions')
    await screen.findByText('Be brief', { exact: false })
    const line = () => document.getElementById('instruction-7')
    act(() => line()?.focus())
    press('Space')
    fireEvent.click(inMenu(/Edit$/))
    expect(document.activeElement).toBe(screen.getByPlaceholderText('What sessions should do'))
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(line()).not.toBeNull()
    expect(document.activeElement).toBe(line())
  })
})

describe('a pin on the desk', () => {
  beforeEach(() => stubLayout())

  // Steps from the Pins row, which takes the focus a frame after its pick, to the widget at `n`.
  const focusWidget = async (n: number) => {
    pickSection('pins')
    await waitFor(() => expect(document.activeElement?.getAttribute('data-desk-row')).toBe('section:pins'))
    enter()
    for (let at = 0; at < n; at++) press('ArrowDown', { key: 'ArrowDown' })
  }
  const RECHECK = { label: 'Recheck', cmd: 'check-run', args: { name: 'net' } }

  it('opens and unpins a widget without actions from ⋯ and by keys', async () => {
    draw(pinned(pin(1), pin(2)))
    await focusWidget(1)
    expect(document.activeElement).toBe(widget(2))
    const more = within(widget(2) ?? document.body).getByRole('button', { name: 'More' })
    fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
    const menu = await screen.findByRole('menu')
    expect(within(menu).getByRole('menuitem', { name: 'Open its page' }).getAttribute('href')).toBe(
      '#/patrol/feature/store',
    )
    expect(within(menu).getByRole('menuitem', { name: 'Unpin from Patrol' })).toBeTruthy()
    fireEvent.keyDown(menu, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    widget(2)?.focus()
    press('KeyX', { key: 'x' })
    expect(posts()).toEqual([])
    press('KeyX', { key: 'x' })
    await waitFor(() => expect(posts()).toEqual([['unpin', { id: 2 }]]))
    enter()
    await waitFor(() => expect(location.hash).toBe('#/patrol/feature/store'))
  })

  it('shows its card while it has the keyboard’s focus', async ({ onTestFinished }) => {
    // jsdom matches no `:focus-visible`.
    const matches = Reflect.get(Element.prototype, 'matches')
    const spy = vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, sel: string) {
      return matches.call(this, sel === ':focus-visible' ? ':focus' : sel)
    })
    onTestFinished(() => spy.mockRestore())
    draw(pinned(pin(1)))
    await focusWidget(0)
    expect(document.activeElement).toBe(widget(1))
    expect((await screen.findByRole('tooltip')).textContent).toContain('backed up')
    press('Escape', { key: 'Escape' })
    await waitFor(() => expect(document.activeElement?.getAttribute('data-desk-row')).toBe('section:pins'))
    await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
  })

  it('opens its page on Enter whatever button it draws', async () => {
    draw(pinned(pin(1, { cols: 4, sizes: ['4x1'], actions: [RECHECK] })))
    await focusWidget(0)
    expect(within(widget(1) ?? document.body).getByRole('button', { name: 'Recheck' })).toBeTruthy()
    enter()
    await waitFor(() => expect(location.hash).toBe('#/patrol/feature/store'))
    expect(posts()).toEqual([])
  })

  it.each([
    ['folded', false, [1, 2], 2],
    ['widened', true, [1, 2], 2],
    ['after it was removed', false, [1, 3], 3],
    ['with no pins left', false, [], undefined],
  ])('takes the keys back on the return from its page, %s', async (_name, wide, left, want) => {
    const at = (hash: string) => waitFor(() => expect(location.hash).toBe(hash))
    const first = draw(pinned(pin(1), pin(2), ...(want === 3 ? [pin(3)] : [])))
    await focusWidget(1)
    if (wide) {
      press('KeyO', { key: 'o' })
      await at('#/patrol/pins')
      await waitFor(() => expect(document.querySelector('[data-spine="home"]')).toBeTruthy())
    }
    if (want === 3) {
      // By the `⋯` item, whose menu is drawn outside the pin.
      const more = within(widget(2) ?? document.body).getByRole('button', { name: 'More' })
      fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
      fireEvent.click(within(await screen.findByRole('menu')).getByRole('menuitem', { name: 'Open its page' }))
    } else enter()
    await at('#/patrol/feature/store')
    first.unmount()
    const origin = pinOrigin('#/patrol/feature/store')
    expect(origin).toMatchObject({ id: 2, at: 1, wide })
    if (origin) backToPin(origin)
    await at(wide ? '#/patrol/pins' : '#/patrol')
    draw(pinned(...left.map(id => pin(id))))
    if (want === undefined) return expect(picked()).not.toBe('section:pins')
    await waitFor(() => expect(document.activeElement).toBe(widget(want)))
    expect(picked()).toBe('section:pins')
    expect(!!document.querySelector('[data-spine="home"]')).toBe(wide)
  })

  it('moves past a broken pin, which keeps its slot', async () => {
    const [one, gone, three] = [pin(1), pin(2, { broken: 'gone' }), pin(3)]
    const { rerender } = draw(pinned(one, gone, three))
    await focusWidget(0)
    press('ArrowDown', { key: 'ArrowDown', shiftKey: true })
    await waitFor(() => expect(posts()).toEqual([['pin-order', { ids: [3, 2, 1] }]]))
    rerender(deskOn(pinned(three, gone, one)))
    expect(document.activeElement).toBe(widget(1))
    rerender(deskOn(pinned(three, gone)))
    expect(document.activeElement).toBe(widget(3))
  })

  it('gives every item of its menu a key of its own, which works there', async () => {
    const own = { ...RECHECK, off: 'sample lacks git.push' }
    const pause = { label: 'Pause', cmd: 'item-stop', args: { id: 2 } }
    draw(pinned(pin(1), pin(2, { actions: [own, pause] }), pin(3)))
    await focusWidget(1)
    press('Space')
    const items = [...document.querySelectorAll('[role="menu"] [role="menuitem"]')]
    const keyOf = (label: string) => items.find(x => x.textContent.includes(label))?.querySelector('kbd')?.textContent
    const keys = items.map(x => x.querySelector('kbd')?.textContent)
    expect(keys).not.toContain(undefined)
    expect(new Set(keys).size).toBe(keys.length)
    expect([keyOf('Place'), keyOf('Move up'), keyOf('Move down')]).toEqual(['p', '⇧↑', '⇧↓'])
    press('ArrowUp', { key: 'ArrowUp', shiftKey: true })
    expect(screen.queryByRole('menu')).toBeNull()
    await waitFor(() => expect(posts()).toEqual([['pin-order', { ids: [2, 1, 3] }]]))
  })

  it('takes its next size with s, and goes only on the second x', async () => {
    draw({ ...pinned(pin(1)), causes: [settled('a', 7)] })
    pickSection('pins')
    for (const [code, key] of [
      ['KeyS', 's'],
      ['KeyX', 'x'],
      ['KeyX', 'x'],
    ])
      press(code, { key })
    expect(said()).toBe('Pick a widget first')
    expect(posts()).toEqual([])
    await focusWidget(0)
    press('KeyS', { key: 's' })
    await waitFor(() => expect(posts()).toEqual([['pin-size', { id: 1, size: '2x1' }]]))
    const footer = () => screen.getByRole('contentinfo').textContent
    press('KeyX', { key: 'x' })
    expect(footer()).toContain('esccancel')
    expect(widget(1)?.hasAttribute('data-waits')).toBe(true)
    press('Escape', { key: 'Escape' })
    expect(footer()).not.toContain('esccancel')
    expect(widget(1)?.hasAttribute('data-waits')).toBe(false)
    expect(document.activeElement).toBe(widget(1))
    press('KeyX', { key: 'x' })
    expect(posts()).toHaveLength(1)
    press('KeyX', { key: 'x' })
    await waitFor(() => expect(posts()[1]).toEqual(['unpin', { id: 1 }]))
  })

  it('lets go of its pin when the focus leaves the desk', async () => {
    render(<button type="button">outside</button>)
    draw(pinned(pin(1)))
    await focusWidget(0)
    act(() => screen.getByRole('button', { name: 'outside' }).focus())
    press('KeyS', { key: 's' })
    press('ArrowDown', { key: 'ArrowDown', shiftKey: true })
    expect(said()).toBe('Pick a widget first')
    expect(posts()).toEqual([])
  })

  it.each([
    ['bare', false, false],
    ['widened', true, false],
    ['bare', false, true],
  ])('takes the focus back after the find field closes, on the %s Pins (by click: %s)', async (_, wide, click) => {
    draw(pinned(pin(1), pin(2), pin(3)))
    await focusWidget(1)
    if (wide) {
      press('KeyO', { key: 'o' })
      await waitFor(() => expect(location.hash).toBe('#/patrol/pins'))
      await waitFor(() => expect(document.querySelector('[data-spine="home"]')).toBeTruthy())
    }
    expect(document.activeElement).toBe(widget(2))
    const find = () => screen.queryByRole('textbox', { name: 'Filter' })
    if (click) {
      // A browser focuses the pressed button before the click.
      const button = screen.getByRole('button', { name: 'Find' })
      fireEvent.pointerDown(button)
      act(() => button.focus())
      fireEvent.click(button)
    } else press('Slash', { key: '/' })
    await waitFor(() => expect(document.activeElement).toBe(find()))
    press('Escape', { key: 'Escape' })
    expect(find()).toBeNull()
    expect(document.activeElement).toBe(widget(2))
    press('ArrowDown', { key: 'ArrowDown' })
    expect(document.activeElement).toBe(widget(3))
    expect(location.hash).toBe(wide ? '#/patrol/pins' : '#/patrol')
  })

  it.each([
    [/^Place/, 'pins-place', { place: 'bottom' }],
    [/^Fold/, 'pins-fold', { fold: 'static' }],
  ])('leaves %s to the commands on any row', async (name, cmd, args) => {
    draw(pinned(pin(1)))
    press('Semicolon', { key: ':', shiftKey: true })
    fireEvent.click(inMenu(name))
    await waitFor(() => expect(posts()).toEqual([[cmd, args]]))
  })
})

describe('the widened Pins', () => {
  beforeEach(() => stubLayout())

  const footer = () => screen.getByRole('contentinfo').textContent
  const pinsRow = () => listRow('section:pins')

  it('widen with o and fold back with it, on the same pin', async () => {
    draw(pinned(pin(1), pin(2)))
    pickSection('pins')
    await focused(pinsRow)
    expect(footer()).toMatch(/o\s*widen/)
    o()
    await at('#/patrol/pins')
    await focused(() => widget(1))
    expect(strip()).toBeTruthy()
    expect(screen.getByRole('button', { name: /Fold back/ })).toBeTruthy()
    expect(footer()).toMatch(/o\s*fold back/)
    press('ArrowDown', { key: 'ArrowDown' })
    expect(document.activeElement).toBe(widget(2))
    o()
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
    expect(document.activeElement).toBe(widget(2))
    expect(screen.getByRole('button', { name: /Widen/ })).toBeTruthy()
    expect(footer()).toMatch(/o\s*widen/)
    press('Escape', { key: 'Escape' })
    await focused(pinsRow)
    o()
    await focused(() => widget(2))
  })

  it('fold on the first Esc and give the list the keys on the next', async () => {
    draw(pinned(pin(1)))
    pickSection('pins')
    await focused(pinsRow)
    o()
    await focused(() => widget(1))
    expect(footer()).toContain('escfold back')
    press('Escape', { key: 'Escape' })
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
    expect(document.activeElement).toBe(widget(1))
    press('Escape', { key: 'Escape' })
    await focused(pinsRow)
  })

  it('open by the address over another pick, once the pins arrive, and fold when the pick leaves them', async () => {
    sessionStorage.setItem('path-row:desk:patrol:', 'section:critters')
    history.replaceState(null, '', '/#/patrol/pins')
    const { rerender } = draw(testBoard({ causes: [down] }))
    expect(picked()).toBe('section:pins')
    expect(strip()).toBeTruthy()
    rerender(deskOn({ ...pinned(pin(1)), causes: [down] }))
    await focused(() => widget(1))
    press('BracketRight', { key: ']' })
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
    expect(picked()).not.toBe('section:pins')
  })

  it('leave the address with no pins to show', async () => {
    history.replaceState(null, '', '/#/patrol/pins')
    draw(pinned())
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
  })
})

describe('the widened Garage', () => {
  beforeEach(() => stubLayout())

  const three = [cause('one'), cause('two'), cause('three')]
  const row = (c: Cause) => document.getElementById(garageAnchor(c))
  const widen = async (key: string) => {
    fireEvent.click(listRow(key) ?? document.body)
    await focused(() => listRow(key))
    o()
    await at('#/patrol/garage')
  }

  it('widens with o on the picked cause and folds back to the row focused last', async () => {
    draw(testBoard({ causes: three.slice(0, 2), errors: three.slice(2) }))
    await widen('cause:two')
    await focused(() => row(three[1]))
    expect(strip()).toBeTruthy()
    expect(three.map(c => !!row(c))).toEqual([true, true, true])
    expect(screen.getByRole('contentinfo').textContent).toMatch(/o\s*fold back/)
    act(() => row(three[2])?.focus())
    expect(picked()).toBe('cause:three')
    o()
    await at('#/patrol')
    await focused(() => listRow('cause:three'))
    expect(strip()).toBeNull()
    o()
    await focused(() => row(three[2]))
    press('KeyK', { key: 'k' })
    while (document.activeElement !== row(three[1]) && row(three[2])?.contains(document.activeElement))
      press('KeyK', { key: 'k' })
    expect(picked()).toBe('cause:two')
    press('Escape', { key: 'Escape' })
    await at('#/patrol')
    await focused(() => listRow('cause:two'))
  })

  it('acts on the focused row, hands the focus over as it leaves, and folds with none left', async () => {
    const { rerender } = draw(testBoard({ causes: three }))
    await widen('cause:one')
    await focused(() => row(three[0]))
    act(() => row(three[2])?.focus())
    press('KeyX', { key: 'x' })
    await waitFor(() => expect(posts()).toEqual([['dismiss', { name: 'three' }]]))
    rerender(deskOn(testBoard({ causes: three.slice(0, 2) })))
    await focused(() => row(three[1]))
    expect(picked()).toBe('cause:two')
    act(() => row(three[0])?.focus())
    rerender(deskOn(testBoard({ causes: [three[1]] })))
    await focused(() => row(three[1]))
    press('KeyA', { key: 'a' })
    await waitFor(() => expect(document.activeElement?.textContent).toMatch(/^Start/))
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    // Not before the popover gave the focus to its own button.
    await act(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))))
    await focused(() => row(three[1]))
    expect(location.hash).toBe('#/patrol/garage')
    rerender(deskOn(testBoard()))
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
  })

  it('opens by an address on its cause over the remembered pick, and moves to the next link', async () => {
    const b = testBoard({ causes: three })
    const { unmount } = draw(b)
    fireEvent.click(listRow('cause:two') ?? document.body)
    unmount()
    history.replaceState(null, '', '/#/patrol/garage#' + garageAnchor(three[2]))
    draw(b)
    await focused(() => row(three[2]))
    expect(strip()).toBeTruthy()
    expect(picked()).toBe('cause:three')
    await at('#/patrol/garage')
    act(() => void (location.hash = '#/patrol/garage#' + garageAnchor(three[0])))
    await focused(() => row(three[0]))
    await at('#/patrol/garage')
    expect(strip()).toBeTruthy()
    expect(picked()).toBe('cause:one')
  })

  it('leaves the address with no cause to show', async () => {
    history.replaceState(null, '', '/#/patrol/garage')
    draw(pinned(pin(1)))
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
  })
})

describe('the widened Instructions', () => {
  beforeEach(() => stubLayout())

  const INSTRUCTIONS = '#/patrol/feature/prompts/instructions'
  const told = [7, 8, 9].map(id => ({ id, text: 'Rule ' + id, target: '', source: 'user', state: 'on' }))
  const b = { ...pinned(pin(1)), instructions: told }
  const line = (id: number) => document.getElementById('instruction-' + id)

  it('widens with o on the first line and folds back on the last focused one', async () => {
    draw(b)
    pickSection('instructions')
    await focused(() => listRow('section:instructions'))
    o()
    await at(INSTRUCTIONS)
    await focused(() => line(7))
    expect(strip()).toBeTruthy()
    expect(screen.getByRole('button', { name: /New instruction/ })).toBeTruthy()
    act(() => line(8)?.focus())
    o()
    await at('#/patrol')
    await waitFor(() => expect(strip()).toBeNull())
    expect(document.activeElement).toBe(line(8))
    press('Escape', { key: 'Escape' })
    await focused(() => listRow('section:instructions'))
    o()
    await focused(() => line(8))
    enter()
    await waitFor(() => expect(document.activeElement?.matches('textarea')).toBe(true))
    press('Escape', { key: 'Escape' })
    await focused(() => line(8))
    expect(location.hash).toBe(INSTRUCTIONS)
    press('Escape', { key: 'Escape' })
    await at('#/patrol')
  })

  it('counts each kind that waits in the widened head, the task offers with them', async () => {
    const states = ['proposed', 'proposed', 'off-asked', 'on']
    const move = { id: 1, kind: 'question', ref: 'offer:1', text: 'Do it', sender: 'steward', at: 1 }
    draw({
      ...b,
      instructions: states.map((state, n) => ({ ...told[0], id: n + 1, state })),
      moves: [move],
    })
    pickSection('instructions')
    await focused(() => listRow('section:instructions'))
    const head = () => document.querySelector('[data-desk-detail] [data-desk-skip]')?.textContent
    expect(head()).toContain('3 waiting')
    o()
    await at(INSTRUCTIONS)
    await waitFor(() => expect(head()).toContain('1 to start'))
    expect(head()).toMatch(/2 to approve.*1 to turn off.*4 instructions/)
    expect(head()).not.toContain('waiting')
  })

  it.each([
    ['folded', false],
    ['widened', true],
  ])('folds back to the pin it was opened from, Pins %s', async (_, wide) => {
    const page = pin(2, { kind: 'page', widget: 'page', route: INSTRUCTIONS.slice(2) })
    draw({ ...pinned(pin(1), page), instructions: told })
    pickSection('pins')
    await focused(() => listRow('section:pins'))
    if (wide) {
      o()
      await at('#/patrol/pins')
      await focused(() => widget(1))
    } else enter()
    press('ArrowDown', { key: 'ArrowDown' })
    expect(document.activeElement).toBe(widget(2))
    enter()
    await at(INSTRUCTIONS)
    await focused(() => line(7))
    press('Escape', { key: 'Escape' })
    await at(wide ? '#/patrol/pins' : '#/patrol')
    await focused(() => widget(2))
    expect(picked()).toBe('section:pins')
    expect(!!strip()).toBe(wide)
  })

  it('opens by an address on its line', async () => {
    history.replaceState(null, '', `/${INSTRUCTIONS}#instruction-9`)
    draw({ ...b, causes: [down] })
    await focused(() => line(9) ?? listRow('none'))
    expect(line(9)).toBeTruthy()
    expect(picked()).toBe('section:instructions')
    expect(strip()).toBeTruthy()
    await at(INSTRUCTIONS)
  })
})

describe('a row of activity', () => {
  beforeEach(() => {
    stubLayout()
    mounted.length = 0
  })

  const mounted: ListPage[] = [] // the lists on the page
  const DELIVERIES = '#/patrol/feature/bus/deliveries'

  const cancel = { label: 'Cancel', cmd: 'delivery-cancel' as const, args: { id: 1 } }
  function Entry({ id }: { id: string }) {
    return (
      <div {...usePickRow(id, [cancel])} data-testid={id}>
        {id}
      </div>
    )
  }
  function KitList({ page, desk }: { page: ListPage; desk: ListDesk }) {
    useEffect(() => {
      mounted.push(page)
      return () => void mounted.splice(mounted.indexOf(page), 1)
    }, [page])
    return (
      <PanelContext.Provider value={false}>
        <div>
          {page === 'calls' && <input aria-label="its field" data-page-search="" />}
          {desk.end}
        </div>
        <ListDetail detail={a => <p>in {a}</p>} desk={desk} route={pageRoute(page)}>
          {[1, 2, 3].map(n => (
            <Entry key={n} id={page + '-' + n} />
          ))}
        </ListDetail>
      </PanelContext.Provider>
    )
  }
  const onLists = (b: Board = testBoard()) =>
    deskOn(b, [], (page, desk) => <KitList key={page} page={page} desk={desk} />)
  const entry = (id: string) => screen.queryByTestId(id)
  const esc = () => press('Escape', { key: 'Escape' })
  const toActivity = async () => {
    press('BracketLeft', { key: '[' })
    fireEvent.click(listRow('link:deliveries') ?? document.body)
    await focused(() => listRow('link:deliveries'))
  }

  it('goes by Enter to its first entry and to the record of one, and by Esc back the same way', async () => {
    render(onLists())
    await toActivity()
    enter()
    expect(document.activeElement).toBe(entry('deliveries-1'))
    press('ArrowDown', { key: 'ArrowDown' })
    expect(document.activeElement).toBe(entry('deliveries-2'))
    enter()
    await at(DELIVERIES + '#deliveries-2')
    await focused(() => screen.getByText('in deliveries-2').parentElement)
    esc()
    await at(DELIVERIES)
    expect(document.activeElement).toBe(entry('deliveries-2'))
    esc()
    await focused(() => listRow('link:deliveries'))
    expect(picked()).toBe('link:deliveries')
    press('ArrowDown', { key: 'ArrowDown' })
    await at('#/patrol')
    expect(picked()).toBe('link:subscriptions')
  })

  const frames = () =>
    act(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))

  it('leaves by Esc at once for its row on the left, an armed x dropped, and enters again by the next Enter', async () => {
    render(onLists())
    await toActivity()
    enter()
    press('ArrowDown', { key: 'ArrowDown' })
    enter()
    await focused(() => screen.getByText('in deliveries-2').parentElement)
    const armed = () => document.querySelector('[data-waits]')
    await frames()
    press('KeyX', { key: 'x' })
    expect(armed()).toBeTruthy()
    esc()
    expect(armed()).toBeNull()
    esc()
    await at(DELIVERIES)
    esc()
    expect(document.activeElement).toBe(listRow('link:deliveries'))
    enter()
    expect(document.activeElement).toBe(entry('deliveries-1'))
    await frames()
    expect(document.activeElement).toBe(entry('deliveries-1'))
    expect(posts()).toEqual([])
  })

  it.each([
    ['o', o],
    ['Esc', esc],
  ])('widens in place by o and folds by %s on the same row', async (_, fold) => {
    render(onLists())
    await toActivity()
    o()
    const spine = () => document.querySelector('[data-spine]')
    await waitFor(() => expect(spine()).toBeTruthy())
    await focused(() => entry('deliveries-1'))
    fold()
    await waitFor(() => expect(spine()).toBeNull())
    await focused(() => listRow('link:deliveries'))
    expect(picked()).toBe('link:deliveries')
    o()
    await focused(() => entry('deliveries-1'))
    fold()
    enter()
    await frames()
    expect(document.activeElement).toBe(entry('deliveries-1'))
  })

  it('is picked by the address of its list over the remembered pick, a record’s with its column', async () => {
    const b = testBoard({ causes: [down] })
    const { unmount } = render(onLists(b))
    expect(picked()).toBe('cause:net is down')
    unmount()
    history.replaceState(null, '', '/#/patrol/feature/events/events#events-3')
    render(onLists(b))
    await waitFor(() => expect(picked()).toBe('link:events'))
    expect(screen.getByText('in events-3')).toBeTruthy()
    expect(location.hash).toBe('#/patrol/feature/events/events#events-3')
  })

  it('draws the list of the picked row alone, Calls and Events with no state', async () => {
    render(onLists())
    expect(mounted).toEqual([])
    await toActivity()
    const rows = [...document.querySelectorAll('[data-desk-row^="link:"]')]
    expect(rows.map(r => r.getAttribute('data-desk-row'))).toEqual(
      ['deliveries', 'subscriptions', 'events', 'calls'].map(p => 'link:' + p),
    )
    expect(rows.slice(2).map(r => r.textContent.trim())).toEqual(['Events', 'Calls'])
    await waitFor(() => expect(mounted).toEqual(['deliveries']))
    fireEvent.click(listRow('link:calls') ?? document.body)
    await waitFor(() => expect(mounted).toEqual(['calls']))
  })

  it('takes / to the field of its list from an entry, and to the desk’s find where it has none', async () => {
    render(onLists())
    await toActivity()
    fireEvent.click(listRow('link:calls') ?? document.body)
    await focused(() => listRow('link:calls'))
    enter()
    expect(document.activeElement).toBe(entry('calls-1'))
    press('Slash', { key: '/' })
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'its field' }))
    fireEvent.click(listRow('link:deliveries') ?? document.body)
    await focused(() => listRow('link:deliveries'))
    enter()
    press('Slash', { key: '/' })
    expect(document.activeElement?.matches('input')).toBe(true)
    expect(document.activeElement?.closest('[data-desk-detail]')).toBeNull()
  })
})

describe('the full pages', () => {
  it('runs a failing check from its feature’s row', async () => {
    draw(
      testBoard({
        checks: [{ ...CHECK, features: ['store'] }],
        features: [{ name: 'store', live: true, ready: false }],
      }),
    )
    press('BracketRight', { key: ']' })
    expect(picked()).toBe('feature:store')
    expect(screen.queryByRole('link', { name: 'Open' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Run check/ }))
    await waitFor(() => expect(posts()).toEqual([['check-run', { name: 'net' }]]))
  })

  it('stand in the commands, with the hero’s Restart behind its confirm', () => {
    const restart = vi.fn()
    draw(testBoard({ causes: [down] }), [{ label: 'Restart', confirm: 'Rebuild patrol?', onSelect: restart }])
    press('Semicolon', { key: ':', shiftKey: true })
    const to = [...document.querySelectorAll('[role="menu"] a')].map(a => a.getAttribute('href'))
    expect(to).toContain('#/patrol/pins')
    expect(to).not.toContain('#/patrol/runtime')
    expect(to).not.toContain('#/patrol/engine')
    fireEvent.click(inMenu(/^Restart/))
    expect(restart).not.toHaveBeenCalled()
    fireEvent.click(inMenu(/Rebuild patrol/))
    expect(restart).toHaveBeenCalledOnce()
  })
})

describe('the desk’s rows', () => {
  const row = (name: string, ready: boolean) => ({ name, live: true, ready })
  const b = testBoard({
    causes: [down],
    features: [row('store', true), row('kind', true)],
    pins: { place: 'top', fold: 'folds', items: [pin(4)] },
  })
  const views = patrolViews(b, NO_LINKS, '')
  const TO_CRITTERS = ['ArrowDown', 'ArrowDown', 'ArrowDown']
  const TO_SETTINGS = [...TO_CRITTERS, 'ArrowDown']

  it.each([
    [garageAnchor(down), { view: 'home', key: 'cause:net is down' }],
    ['patrol-problems', { view: 'engine', mode: 'features', key: 'feature:store', flash: 'patrol-engine' }],
    ['patrol-engine', { view: 'engine', mode: 'features', key: 'feature:store' }],
    ['patrol-runtime', { view: 'engine', mode: 'runtime', key: 'runtime:overview' }],
    ['patrol-pins', { view: 'home', key: 'section:pins' }],
    ['patrol-activity', { view: 'activity', key: 'link:deliveries' }],
  ])('land a link to %s', (anchor, want) => expect(landingOf(b, views, anchor)).toEqual({ flash: anchor, ...want }))

  it('send a devkube to the kind feature, and leave the crew to the hero', () => {
    expect(landingOf(b, views, 'devkube-ns-1')).toEqual({ href: '#/patrol/feature/kind#devkube-ns-1' })
    expect(landingOf(b, views, 'no-such')).toBeUndefined()
  })

  it('open on the first listed row: of Garage, else Pins, else Instructions with no Pins row', () => {
    expect(firstPick(views)).toBe('cause:net is down')
    expect(firstPick(patrolViews(pinned(pin(4)), NO_LINKS, ''))).toBe('section:pins')
    const bare = patrolViews(pinned(), NO_LINKS, '')
    expect(firstPick(bare)).toBe('section:instructions')
    expect(bare.home.groups.flatMap(g => g.rows).map(r => r.key)).not.toContain('section:pins')
  })

  it('count the rows that need attention, never a page or a fine row', () => {
    expect(views.home.badge).toEqual({ count: 1, tone: 'you' })
    const asleep = { name: 'docker', live: false, ready: false, asleep: true }
    const calm = patrolViews(testBoard({ causes: [settled('a', 7)], features: [asleep] }), NO_LINKS, '')
    expect(calm.home.badge).toEqual({ count: 0 })
    const failed = patrolViews(testBoard({ features: [row('tasks', false)] }), NO_LINKS, '')
    expect(failed.home.badge).toEqual({ count: 0 })
    const broken = cause('gone', { group: 'broken' })
    const mixed = patrolViews(testBoard({ causes: [settled('a', 7), down, broken] }), NO_LINKS, '')
    expect(mixed.home.badge).toEqual({ count: 2, tone: 'fail' })
  })

  const tabOf = (name: string) =>
    within(screen.getByLabelText('Views')).getByText(name, { selector: 'span' }).closest('button')

  it('count the features not ready on the engine tab', () => {
    const quiet = [
      { ...row('docker', false), asleep: true },
      { ...row('jira', false), off_by: 'jira' },
    ]
    draw(testBoard({ features: [row('store', false), ...quiet] }))
    expect(tabOf('engine')?.textContent).toBe('engine1')
    press('BracketLeft', { key: '[' })
    expect(picked()).toBe('link:deliveries')
    expect(tabOf('engine')?.textContent).toBe('engine1')
    cleanup()
    draw(testBoard({ features: [row('store', true), ...quiet] }))
    expect(tabOf('engine')?.textContent).toBe('engine')
  })

  it('switch the engine halves and keep the half and each pick', () => {
    const two = testBoard({ features: [row('store', true), row('kind', true)] })
    const { unmount } = draw(two)
    const home = picked()
    press('KeyE', { key: 'e' })
    expect(picked()).toBe(home)
    fireEvent.click(tabOf('engine') ?? document.body)
    press('KeyE', { key: 'e' })
    expect(picked()).toBe('runtime:overview')
    press('ArrowDown')
    const part = picked()
    press('KeyE', { key: 'e' })
    press('ArrowDown')
    const feature = picked()
    expect(feature).toMatch(/^feature:/)
    press('KeyE', { key: 'e' })
    expect(picked()).toBe(part)
    unmount()
    draw(two)
    expect(picked()).toBe(part)
    fireEvent.click(tabOf('home') ?? document.body)
    fireEvent.click(tabOf('engine') ?? document.body)
    expect(picked()).toBe(part)
    fireEvent.click(within(screen.getByRole('group', { name: 'engine modes' })).getByRole('button', { name: 'engine' }))
    expect(picked()).toBe(feature)
  })

  it('keep the pick when pins and a Garage row arrive', () => {
    const { rerender } = draw(testBoard())
    expect(picked()).toBe('section:pins')
    rerender(deskOn({ ...pinned(pin(4)), causes: [down] }))
    expect(picked()).toBe('section:pins')
  })

  it('count what needs attention on the home tab, and nothing when calm', () => {
    const tab = () => screen.getByRole('button', { name: /^home/ }).textContent
    const { unmount } = draw(b)
    expect(tab()).toBe('home1')
    unmount()
    draw(pinned(pin(4)))
    expect(tab()).toBe('home')
  })

  it('keep the row picked before when the page returns', () => {
    const { unmount } = draw(b)
    expect(picked()).toBe('cause:net is down')
    press('ArrowDown')
    expect(picked()).toBe('section:pins')
    unmount()
    draw(b)
    expect(picked()).toBe('section:pins')
  })

  it.each([
    ['Critters', 'section:critters', '#/patrol/critters'],
    ['Settings', 'section:settings', '#/patrol/settings'],
    ['Plans', 'section:plans', '#/patrol/plans'],
  ])('open on the %s row the columns left, which Enter alone leads back into', (label, row, to) => {
    sessionStorage.setItem('path-row:desk:patrol:', row)
    const { unmount } = draw(b)
    expect(picked()).toBe(row)
    const foot = screen.getByRole('contentinfo').textContent
    expect(foot).toMatch(new RegExp(`⏎\\s*${label}`))
    expect(foot).not.toContain('details')
    press('ArrowRight', { key: 'ArrowRight' })
    expect(location.hash).toBe('#/patrol')
    enter()
    expect(location.hash).toBe(to)
    while (picked() !== 'cause:net is down') press('ArrowUp')
    unmount()
    draw(b)
    expect(picked()).toBe('cause:net is down')
  })

  it.each([
    ['the columns from the Critters row', TO_CRITTERS, '#/patrol/critters/steward', 'section:critters'],
    ['the columns from the Settings row', TO_SETTINGS, '#/patrol/settings/kube', 'section:settings'],
    ['the columns from the Plans row', [...TO_SETTINGS, 'ArrowDown'], '#/patrol/plans/guard/pond', 'section:plans'],
    ['the plans from the Critters row', TO_CRITTERS, '#/patrol/plans', null],
    ['another page from the Critters row', TO_CRITTERS, '#/tasks', null],
    ['the columns from another row', [], '#/patrol/critters', null],
  ])('mark the row only as the desk is left for %s', (_, keys, to, mark) => {
    const kept = () => sessionStorage.getItem('path-row:desk:patrol:')
    const { unmount } = draw(b)
    for (const code of keys) press(code)
    history.replaceState(null, '', to)
    unmount()
    expect(kept()).toBe(mark)
    history.replaceState(null, '', '#/patrol')
    draw(b)
    expect(kept()).toBeNull()
  })

  it('count what waits and what is off once in the Settings record and flip the set ones on g', async () => {
    sessionStorage.setItem('path-row:desk:patrol:', 'section:settings')
    draw({ ...b, features: [{ name: 'jira', live: false, ready: false, off_by: 'jira' }] })
    const row = () => document.querySelector('[data-desk-row="section:settings"]')?.textContent
    await waitFor(() => expect(row()).toContain('1 waits · 1 off'))
    const record = document.querySelector('[data-desk-detail]')?.textContent ?? ''
    expect(record).toContain('10 features · 1 waits for reload · 1 off')
    expect(record.split('1 off')).toHaveLength(2)
    for (const mode of ['set', 'all']) {
      press('KeyG', { key: 'g' })
      expect(localStorage.getItem('patrol:config:mode')).toBe(JSON.stringify(mode))
    }
  })

  const engine = testBoard({
    checks: [{ ...CHECK, features: ['store'] }],
    features: [
      { name: 'kind', live: true, ready: true },
      { name: 'docker', live: false, ready: false, asleep: true },
      { name: 'jira', live: false, ready: false, off_by: 'jira' },
      { name: 'store', live: true, ready: false, holder: 'net', since: NOW - 60, lead: 'steward' },
    ],
  })

  it('lists an unready feature first with its reason', () => {
    const groups = (q: string) =>
      patrolViews(engine, NO_LINKS, q).engine.groups.map(g => [g.id, g.rows.map(r => [r.of, r.state])])
    const [unready, rest] = groups('')
    expect(unready).toEqual(['unready', [['store', expect.stringContaining('net')]]])
    expect(rest).toEqual([
      'features',
      expect.arrayContaining([
        ['kind', ''],
        ['docker', 'asleep'],
        ['jira', 'turned off'],
      ]),
    ])
    expect(groups('steward')).toMatchObject([
      ['unready', [['store', expect.any(String)]]],
      ['features', []],
      ['server', []],
      ['page', []],
      ['history', []],
    ])
  })

  const footer = () => screen.getByRole('contentinfo').textContent
  const preview = () => document.querySelector('[data-preview]')?.getAttribute('data-preview')
  // On the engine view with the broken feature's row focused.
  const onEngine = async () => {
    const drawn = draw(engine)
    press('BracketRight', { key: ']' })
    fireEvent.click(listRow('feature:store') ?? document.body)
    await focused(() => listRow('feature:store'))
    return drawn
  }

  it('opens a feature’s columns on Enter and returns to its row', async () => {
    const first = await onEngine()
    press('ArrowDown')
    const row = picked()
    expect(footer()).toMatch(/⏎/)
    enter()
    await at(featureHref(row?.slice('feature:'.length) ?? ''))
    first.unmount()
    expect(sessionStorage.getItem('path-row:desk:patrol:')).toBe(row)
    history.replaceState(null, '', '/#/patrol')
    sessionStorage.setItem('path-row:desk:patrol:', 'feature:kind')
    const back = draw(engine)
    expect(picked()).toBe('feature:kind')
    back.unmount()
    history.replaceState(null, '', '/#/patrol/engine')
    draw(engine)
    await at('#/patrol')
    expect(picked()).toMatch(/^feature:/)
    expect(strip()).toBeNull()
  })

  it('widens a feature record with o', async () => {
    await onEngine()
    expect(preview()).toBe('narrow')
    for (const fold of [o, () => press('Escape', { key: 'Escape' })]) {
      o()
      await waitFor(() => expect(document.querySelector('[data-spine="Engine"]')).toBeTruthy())
      expect(preview()).toBe('wide')
      expect(footer()).toMatch(/o\s*fold back/)
      fold()
      await waitFor(() => expect(document.querySelector('[data-spine]')).toBeNull())
      expect(picked()).toBe('feature:store')
      await focused(() => listRow('feature:store'))
      expect(location.hash).toBe('#/patrol')
    }
  })

  it('swaps the engine list for the scheme with g', async () => {
    const first = await onEngine()
    press('KeyG', { key: 'g' })
    expect(document.querySelector('#patrol-engine [data-node]')).toBeTruthy()
    expect(screen.getAllByRole('button', { name: /list/ })).toHaveLength(2)
    await focused(() => listRow('feature:store'))
    const nodes = [...document.querySelectorAll('[data-desk-row]')].map(x => x.getAttribute('data-desk-row'))
    expect(nodes).toHaveLength(4)
    // The other nodes stand right of, below and far aside of the picked one, against the DOM order.
    const others = nodes.filter(k => k !== 'feature:store')
    const spots = [
      [100, 0],
      [0, 100],
      [300, 120],
    ]
    for (const [i, key] of ['feature:store', ...others].entries()) {
      const [x, y] = i ? spots[i - 1] : [0, 0]
      const el = document.querySelector(`[data-desk-row="${key}"]`) ?? document.body
      vi.spyOn(el, 'getBoundingClientRect').mockReturnValue(new DOMRect(x, y, 10, 10))
    }
    press('ArrowRight')
    expect(picked()).toBe(others[0])
    press('ArrowLeft')
    press('ArrowDown')
    expect(picked()).toBe(others[1])
    press('KeyK', { key: 'k' })
    expect(picked()).toBe(nodes[nodes.indexOf(others[1]) - 1])
    first.unmount()
    render(
      <BoardFixture.Provider value={engine}>
        <PatrolDesk q="kind" setQ={() => {}} heroActs={[]} critters={null} plans={null} />
      </BoardFixture.Provider>,
    )
    expect([...document.querySelectorAll('[data-desk-row]')].map(x => x.getAttribute('data-desk-row'))).toEqual([
      'feature:kind',
    ])
    press('KeyG', { key: 'g' })
    expect(document.querySelector('[data-node]')).toBeNull()
  })

  it('presses a feature record’s drawn button by x', async () => {
    await onEngine()
    press('KeyX', { key: 'x' })
    expect(posts()).toEqual([])
    press('KeyX', { key: 'x' })
    await waitFor(() => expect(posts()).toEqual([['feature', { state: 'off', name: 'store' }]]))
    press('ArrowDown')
    press('KeyX', { key: 'x' })
    expect(said()).toBe('Nothing to turn off here')
    expect(posts()).toHaveLength(1)
  })

  it('find the Pins row by the label of a pin', () => {
    const found = patrolViews(b, NO_LINKS, 'pin 4').home.groups.flatMap(g => g.rows)
    expect(found).toMatchObject([{ key: 'section:pins', state: '1' }])
  })

  it.each(['text-size', 'kube', 'max_parallel', 'how long a call', 'config'])('find the Settings row by %s', q => {
    const of = testBoard({ features: [{ name: 'jira', live: false, ready: false, switch: true, off_by: 'jira' }] })
    const found = patrolViews(of, NO_LINKS, q, { config: KIT_CONFIG }).home.groups.flatMap(g => g.rows)
    expect(found).toMatchObject([{ key: 'section:settings', state: '1 waits · 1 off' }])
  })

  it('stand Garage first, and Pages after it or last by the pins’ Place', () => {
    const low = patrolViews({ ...b, pins: { place: 'bottom', fold: 'folds', items: [pin(4)] } }, NO_LINKS, '')
    expect(views.home.groups.map(g => g.id)).toEqual(['garage', 'pins', 'notices'])
    expect(low.home.groups.map(g => g.id)).toEqual(['garage', 'notices', 'pins'])
  })
})

describe('the runtime half', () => {
  const reading: Reading = {
    at: '2026-01-01T00:00:00Z',
    uptime_s: 60,
    goroutines: 412,
    funcs: Array.from({ length: 8 }, (_, n) => ({ name: 'pkg.fn' + n, count: 100 - n })),
    features: [{ name: 'items', goroutines: 4 }],
    pools: { writer: { max: 1, open: 1, in_use: 1, idle: 0, waits: 3, wait_ms: 12 } },
    queries: { writer: [] },
    heap_live: 38 << 20,
    alloc_rate: 1 << 20,
    gc_cpu: 0.01,
    busy: ['items'],
    writer: [{ label: 'items.claim', age_ms: 2300, at: '2026-01-01T00:00:00Z', open: true }],
    streams: [
      {
        routes: ['*'],
        open: 1,
        opens: 2,
        bytes: 2048,
        first_bytes: 1024,
        patched_opens: 1,
        patched_bytes: 512,
        open_s: 60,
        per_min: 256,
        patch_bytes: 128,
        keys: [{ key: 'tasks', bytes: 128 }],
        wire: [{ key: 'tasks/A-1', bytes: 128, sends: 4 }],
      },
    ],
    stream_per_min: 1024,
    builds: { count: 0 },
  }
  const IDS = ['overview', 'database', 'jobs', 'goroutines', 'tabs', 'tab', 'day', 'captures']
  const record = () => document.querySelector('[data-desk-detail]')
  const pickPart = (id: string) => fireEvent.click(listRow('runtime:' + id) ?? document.body)
  const captureRows = () => [...document.querySelectorAll<HTMLElement>('[data-capture]')]
  const footer = () => screen.getByRole('contentinfo').textContent
  const fetched = (path: string) => sent.mock.calls.filter(([url]) => url === '/patrol/api/' + path).length
  const onRuntime = async () => {
    vitals = reading
    history.replaceState(null, '', '/#/patrol/runtime')
    draw(testBoard())
    await at('#/patrol')
    await screen.findByText('GC CPU')
    expect(picked()).toBe('runtime:overview')
  }

  it('draws each row’s own part, every heading of Runtime in exactly one', async () => {
    await onRuntime()
    expect(IDS.map(id => !!listRow('runtime:' + id))).toEqual(IDS.map(() => true))
    await waitFor(() => expect(listRow('runtime:tab')?.textContent).toContain('commits/min'))
    expect(listRow('runtime:tab')?.querySelector('[data-live]')?.textContent).toContain('commits/min')
    const heads: string[] = []
    const collect = () =>
      heads.push(
        ...[...document.querySelectorAll('[data-desk-body] .tracking-wide.text-mute.uppercase')].map(
          x => x.textContent,
        ),
      )
    for (const id of IDS) {
      pickPart(id)
      if (id === 'day') await screen.findByText('Last 24 hours')
      if (id === 'tabs') {
        for (const line of [/open time/, /opened with a patch/, /patches raw, before gzip/, /sends 4/])
          expect(record()?.textContent).toMatch(line)
      }
      if (id === 'captures') {
        await waitFor(() => expect(captureRows()).toHaveLength(2))
        fireEvent.click(captureRows()[0])
        await screen.findByText('Goroutines in capture')
      }
      collect()
    }
    expect(heads.map(h => h.replace(/last \d+ commits?/, 'last commits').replace(/ · 2026.*/, ''))).toEqual([
      'Writer holds · 1',
      'Queries by caller · writer',
      'Busy now · 1',
      'Goroutines by feature · 412',
      'Goroutines by function',
      'Stream · last hour',
      'Worst build · last hour',
      'Sections · last hour',
      'Components · last commits',
      'Storage',
      'Last 24 hours',
      'Captures · 2',
      'slow-board',
      'Pools',
      'Goroutines in capture',
    ])
  })

  it('reads the day and the captures only on their rows, and polls only in its half', async () => {
    vitals = reading
    draw(testBoard())
    await waitFor(() => expect(fetched('runtime')).toBe(1))
    expect([fetched('runtime/history'), fetched('profiles')]).toEqual([0, 0])
    cleanup()
    sent.mockClear()
    await onRuntime()
    for (const id of IDS.slice(0, 6)) pickPart(id)
    expect([fetched('runtime/history'), fetched('profiles')]).toEqual([0, 0])
    expect(listRow('runtime:day')?.textContent).not.toContain('reload')
    pickPart('day')
    await waitFor(() => expect(listRow('runtime:day')?.textContent).toContain('1 reload'))
    pickPart('captures')
    await waitFor(() => expect(listRow('runtime:captures')?.textContent).toContain('2 captures'))
    expect([fetched('runtime/history'), fetched('profiles'), fetched('profiles/' + NEW_CAPTURE)]).toEqual([1, 1, 0])
  })

  it('widens a part with o and folds it back to its row', async () => {
    await onRuntime()
    pickPart('goroutines')
    for (const fold of [o, () => press('Escape', { key: 'Escape' })]) {
      expect(screen.getByRole('button', { name: 'Show more 3' })).toBeTruthy()
      o()
      await waitFor(() => expect(document.querySelector('[data-spine="Runtime"]')).toBeTruthy())
      expect(screen.queryByRole('button', { name: /Show (more|less)/ })).toBeNull()
      expect(footer()).toMatch(/o\s*fold back/)
      fold()
      await waitFor(() => expect(document.querySelector('[data-spine]')).toBeNull())
      expect(picked()).toBe('runtime:goroutines')
      expect(location.hash).toBe('#/patrol')
    }
  })

  it('opens a capture in a column on Enter and closes it onto its row on Esc', async () => {
    await onRuntime()
    pickPart('captures')
    await waitFor(() => expect(captureRows()).toHaveLength(2))
    await focused(() => listRow('runtime:captures'))
    expect(footer()).toMatch(/⏎\s*captures/)
    enter()
    await focused(() => captureRows()[0])
    await waitFor(() => expect(footer()).toMatch(/⏎\s*open capture/))
    for (const wide of [false, true]) {
      if (wide) o()
      fireEvent.click(document.activeElement ?? document.body)
      await screen.findByText('Goroutines in capture')
      expect(captureRows()).toHaveLength(2)
      await waitFor(() => expect(footer()).toMatch(/esc\s*close capture/))
      press('Escape', { key: 'Escape' })
      await waitFor(() => expect(screen.queryByText('Goroutines in capture')).toBeNull())
      expect(document.activeElement).toBe(captureRows()[0])
    }
    for (const fold of [o, () => press('Escape', { key: 'Escape' })]) {
      await focused(() => captureRows()[0])
      fold()
      // The desk focuses the row again a frame later.
      await act(() => new Promise(done => requestAnimationFrame(done)))
      await focused(() => listRow('runtime:captures'))
      await waitFor(() => expect(footer()).toMatch(/⏎\s*captures/))
      enter()
      await focused(() => captureRows()[0])
      o()
    }
  })
})
