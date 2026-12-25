import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, checkAnchor, featureHref, garageAnchor } from '../../sdk'
import { stubLayout, testBoard } from '../../sdk/testing'
import { PatrolDesk } from './desk'
import { firstPick, landingOf, patrolViews } from './desk-rows'

import type { ActList, Board, Cause, PinsView } from '../../sdk'

const answerOf = (url: string) => {
  if (url.endsWith('/api/runtime')) return new Response('', { status: 503 })
  return new Response(/deliveries|subscriptions|journal/.test(url) ? '[]' : '{"ok":true}')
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

const deskOn = (b: Board, heroActs: ActList = []) => (
  <BoardFixture.Provider value={b}>
    <PatrolDesk
      q=""
      setQ={() => {}}
      heroActs={heroActs}
      critters={<a href="#/patrol/critters/steward">the critters</a>}
    />
  </BoardFixture.Provider>
)
const draw = (b: Board, heroActs: ActList = []) => render(deskOn(b, heroActs))
const pickSection = (name: string) =>
  fireEvent.click(document.querySelector(`[data-desk-row="section:${name}"]`) ?? document.body)
const widget = (id: number) => document.querySelector<HTMLElement>(`[data-pin="${id}"]`)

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
    for (const label of ['Run check', 'Dismiss', 'Copy the text', 'Open Garage in full']) expect(all).toContain(label)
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
  it('draws o full on the picked row’s group alone', () => {
    draw(testBoard({ checks: [CHECK], causes: [down] }))
    const full = () =>
      screen
        .getAllByTitle(/^Open .* in full$/)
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
    [/^Place/, 'pins-place', { place: 'bottom' }],
    [/^Fold/, 'pins-fold', { fold: 'static' }],
  ])('leaves %s to the commands on any row', async (name, cmd, args) => {
    draw(pinned(pin(1)))
    press('Semicolon', { key: ':', shiftKey: true })
    fireEvent.click(inMenu(name))
    await waitFor(() => expect(posts()).toEqual([[cmd, args]]))
  })
})

describe('the full pages', () => {
  it('open from the row with o', () => {
    draw(testBoard({ causes: [down] }))
    press('KeyO', { key: 'o' })
    expect(location.hash).toBe('#/patrol/garage')
  })

  it('a failing check opens on itself, not on the top of its feature’s page, and runs from its row', async () => {
    draw(
      testBoard({
        checks: [{ ...CHECK, features: ['store'] }],
        features: [{ name: 'store', live: true, ready: true }],
      }),
    )
    expect(picked()).toBe('check:net')
    const open = screen.getByRole('link', { name: 'Open' })
    expect(open.getAttribute('href')).toBe(featureHref('store') + '#' + checkAnchor('net'))
    fireEvent.click(screen.getByRole('button', { name: 'Run check' }))
    await waitFor(() => expect(posts()).toEqual([['check-run', { name: 'net' }]]))
    press('BracketRight', { key: ']' })
    expect(picked()).toBe('feature:store')
    expect(screen.getByRole('button', { name: /Run check/ })).toBeTruthy()
  })

  it('stand in the commands, with the hero’s Restart behind its confirm', () => {
    const restart = vi.fn()
    draw(testBoard({ causes: [down] }), [{ label: 'Restart', confirm: 'Rebuild patrol?', onSelect: restart }])
    press('Semicolon', { key: ':', shiftKey: true })
    const to = [...document.querySelectorAll('[role="menu"] a')].map(a => a.getAttribute('href'))
    expect(to).toEqual(expect.arrayContaining(['#/patrol/engine', '#/patrol/runtime', '#/patrol/pins']))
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

  it.each([
    [garageAnchor(down), { view: 'home', key: 'cause:net is down' }],
    ['devkube-ns-1', { view: 'engine', key: 'feature:kind' }],
    ['patrol-engine', { view: 'engine', key: 'feature:store' }],
    ['patrol-runtime', { view: 'engine', key: 'runtime:server' }],
    ['patrol-pins', { view: 'home', key: 'section:pins' }],
    ['patrol-activity', { view: 'activity', key: 'link:deliveries' }],
  ])('land a link to %s', (anchor, want) => expect(landingOf(b, views, anchor)).toEqual({ ...want, flash: anchor }))

  it('send a devkube to its feature page without the kind feature, and leave the crew to the hero', () => {
    const none = testBoard()
    const rows = patrolViews(none, NO_LINKS, '')
    expect(landingOf(none, rows, 'devkube-ns-1')).toEqual({ href: '#/patrol/feature/kind#devkube-ns-1' })
    expect(landingOf(none, rows, 'no-such')).toBeUndefined()
  })

  it('open on a cause, on the ready row without problems, and count no page', () => {
    expect(firstPick(views)).toBe('cause:net is down')
    expect(views.home.badge).toEqual({ count: 1, tone: 'you' })
    const asleep = { name: 'docker', live: false, ready: false, asleep: true }
    const calm = patrolViews(
      testBoard({ causes: [settled('a', 7)], features: [asleep], pins: pinned(pin(4)).pins }),
      NO_LINKS,
      '',
    )
    expect(firstPick(calm)).toBe('ready')
    expect(calm.home.badge).toEqual({ count: 0 })
    const failed = patrolViews(testBoard({ features: [row('tasks', false)] }), NO_LINKS, '')
    expect(firstPick(failed)).toBe('feature:tasks')
    expect(failed.home.badge).toEqual({ count: 1, tone: 'fail' })
    const broken = cause('gone', { group: 'broken' })
    const mixed = patrolViews(testBoard({ causes: [settled('a', 7), down, broken] }), NO_LINKS, '')
    expect(firstPick(mixed)).toBe('cause:gone')
    expect(mixed.home.badge).toEqual({ count: 2, tone: 'fail' })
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
    press('ArrowUp')
    expect(picked()).toBe('section:critters')
    unmount()
    draw(b)
    expect(picked()).toBe('section:critters')
  })

  it('open on the Critters row the columns left, which Enter alone leads back into', () => {
    sessionStorage.setItem('path-row:desk:patrol:', 'section:critters')
    const { unmount } = draw(b)
    expect(picked()).toBe('section:critters')
    const foot = screen.getByRole('contentinfo').textContent
    expect(foot).toMatch(/⏎\s*Critters/)
    expect(foot).not.toContain('details')
    press('ArrowRight', { key: 'ArrowRight' })
    expect(location.hash).toBe('#/patrol')
    enter()
    expect(location.hash).toBe('#/patrol/critters')
    press('ArrowDown')
    unmount()
    draw(b)
    expect(picked()).toBe('cause:net is down')
  })

  it.each([
    ['the columns from the Critters row', ['ArrowUp'], '#/patrol/critters/steward', 'section:critters'],
    ['another page from the Critters row', ['ArrowUp'], '#/tasks', null],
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

  it('find the Pins row by the label of a pin', () => {
    const found = patrolViews(b, NO_LINKS, 'pin 4').home.groups.flatMap(g => g.rows)
    expect(found).toMatchObject([{ key: 'section:pins', state: '1' }])
  })

  it('stand Pages last when the pins are placed at the bottom', () => {
    const low = patrolViews({ ...b, pins: { place: 'bottom', fold: 'folds', items: [pin(4)] } }, NO_LINKS, '')
    expect(views.home.groups.at(0)?.id).toBe('pins')
    expect(low.home.groups.at(-1)?.id).toBe('pins')
  })
})
