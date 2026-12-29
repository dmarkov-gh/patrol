import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useMemo, useRef } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
import { useRoute } from '../lib/route'
import { Changes } from './changes'
import { useWalk, WalkBar } from './walk'
import { moveGroups, moveStops } from './your-move'

import type { Move } from '../lib/types'

const ask = (id: number, sender: string): Move => ({ id, at: id, kind: 'action', sender, text: 'ask ' + id })
const told: Move = { id: 9, at: 9, kind: 'message', sender: 'keeper', text: 'said' }
const boardOf = (...moves: Move[]) =>
  testBoard({ areas: ['guard', 'keeper', 'scribe'].map(name => testArea(name)), moves })
const GUARD = ask(1, 'guard')
const KEEPER = ask(2, 'keeper')
const SCRIBE = ask(3, 'scribe')
const ALL = boardOf(GUARD, KEEPER, SCRIBE)

const pageOf = (hash: string) => hash.replace(/^#?\/?/, '').split('#')[0]

function Harness({ b, panel = false }: { b: ReturnType<typeof testBoard>; panel?: boolean }) {
  const route = useRoute()
  const main = useRef<HTMLElement>(null)
  const stops = useMemo(() => moveStops(moveGroups(b)), [b])
  const desk = route[0] === 'patrol' ? 'patrol' : undefined
  const top = route.length < 2
  const walk = useWalk({ stops, route, panel, keys: !panel, top, desk, under: 'patrol', main, pageOf })
  return (
    <>
      <main ref={main}>
        <button type="button">Done</button>
        <input aria-label="Reply" />
        <section id="st-area-asks">Asks</section>
      </main>
      <pre>{`${walk.on} ${walk.at ?? '-'}/${walk.n}`}</pre>
      <samp>{JSON.stringify(walk.landing)}</samp>
      {walk.bar && <WalkBar walk={walk} />}
    </>
  )
}

const place = () => document.querySelector('pre')?.textContent
const page = () => pageOf(location.hash)
const press = (code: string, more: object = {}) =>
  act(async () => void fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, ...more }))
const goTo = (hash: string) =>
  act(async () => {
    location.hash = hash
    await new Promise(done => addEventListener('hashchange', done, { once: true }))
  })

beforeEach(() => history.replaceState(null, '', '/#/patrol'))
afterEach(() => {
  cleanup()
  history.replaceState(null, '', '/')
})

it('steps through the stops of Your move and wraps', async () => {
  render(<Harness b={boardOf(GUARD, KEEPER, told)} />)
  expect(place()).toBe('false -/3')
  await press('KeyY', { key: 'y' })
  expect([page(), place()]).toEqual(['team/guard', 'true 1/3'])
  expect(document.activeElement?.id).toBe('st-area-asks')
  await press('KeyY', { key: 'y', repeat: true })
  expect(place()).toBe('true 1/3')
  await press('KeyY', { key: 'н' })
  expect([page(), place()]).toEqual(['team/keeper', 'true 2/3'])
  await press('KeyY', { key: 'н' })
  await press('KeyY', { key: 'н' })
  expect([page(), place()]).toEqual(['team/guard', 'true 1/3'])
  await press('KeyY', { key: 'Y', shiftKey: true })
  expect(place()).toBe('true 3/3')
  // The chat of a message it no longer lists opens its record instead.
  await goTo('#/patrol/record/delivery/9')
  expect(place()).toBe('true 3/3')

  screen.getByLabelText('Reply').focus()
  await press('KeyY', { key: 'y' })
  expect(place()).toBe('true 3/3')
  const menu = document.createElement('div')
  menu.setAttribute('role', 'menu')
  document.body.append(menu)
  screen.getByText('Done').focus()
  await press('KeyY', { key: 'y' })
  expect(place()).toBe('true 3/3')
  menu.dataset.askMenu = ''
  await press('KeyY', { key: 'y' })
  menu.remove()
  expect(place()).toBe('true 1/3')
})

it('does not leave an unsent reply on y', async () => {
  render(<Harness b={ALL} />)
  screen.getByLabelText('Reply').setAttribute('data-unsent', '')
  await press('KeyY', { key: 'y' })
  expect([page(), place()]).toEqual(['patrol', 'false -/3'])
})

it('leaves a sub-page for the root of its desk on ⇧Esc, from an empty field too', async () => {
  render(<Harness b={ALL} />)
  await press('KeyY')
  screen.getByLabelText('Reply').focus()
  await press('Escape', { shiftKey: true })
  expect([page(), place()]).toEqual(['patrol', 'false -/3'])
  expect(document.querySelector('samp')?.textContent).toBe('{"seq":2,"root":true}')
})

it('stays over unsent text on ⇧Esc, under a dialog too', async () => {
  render(<Harness b={ALL} />)
  await goTo('#/team/guard')
  const field = screen.getByLabelText('Reply')
  field.setAttribute('data-unsent', '')
  field.focus()
  await press('Escape', { shiftKey: true })
  expect(page()).toBe('team/guard')

  const dialog = document.createElement('div')
  dialog.setAttribute('role', 'dialog')
  dialog.tabIndex = -1
  const reached = vi.fn()
  dialog.addEventListener('keydown', reached)
  document.body.append(dialog)
  dialog.focus()
  await press('Escape', { shiftKey: true })
  expect([page(), reached.mock.calls.length]).toEqual(['team/guard', 0])
  field.removeAttribute('data-unsent')
  await press('Escape', { shiftKey: true })
  expect([page(), reached.mock.calls.length]).toEqual(['team/guard', 1])
  dialog.remove()
})

it('moves on after an answer', async () => {
  const { rerender } = render(<Harness b={ALL} />)
  const show = (...moves: Move[]) => act(async () => rerender(<Harness b={boardOf(...moves)} />))
  await press('KeyY')
  fireEvent.click(screen.getByText('Done'))
  await show(KEEPER, SCRIBE)
  expect([page(), place()]).toEqual(['team/keeper', 'true 1/2'])

  // It leaves with no press since the step.
  await show(GUARD, SCRIBE)
  expect([page(), place()]).toEqual(['team/keeper', 'true -/2'])
  await press('KeyY')
  expect([page(), place()]).toEqual(['team/scribe', 'true 2/2'])

  fireEvent.click(screen.getByText('Done'))
  const field = screen.getByLabelText<HTMLInputElement>('Reply')
  field.focus()
  fireEvent.change(field, { target: { value: 'half a thought' } })
  await show(GUARD, KEEPER)
  expect([page(), place()]).toEqual(['team/scribe', 'true -/2'])
  fireEvent.change(field, { target: { value: '' } })
  await show(GUARD, KEEPER)
  expect(page()).toBe('team/scribe')
  field.blur()
  await press('KeyY')
  expect(page()).toBe('team/guard')
})

it('opens Your move on a recommended setting, which has no page', async () => {
  const setting = { agent: 'guard', key: 'issues.parallel', now: '2', value: '3' }
  const said = { why: 'w', reading: 'r', expect: 'e', risk: 'k', read_after: '24h' }
  const file = { owner: 'patrol', author: 'guard', target: 'file' as const, path: 'config.yml', why: 'w' }
  const b = testBoard({
    areas: [testArea('guard')],
    proposals: [{ id: 6, ...file, state: 'open', at: 1, current: 'abc', setting: { ...setting, ...said } }],
    moves: [{ id: 4, at: 4, kind: 'proposal', sender: 'guard', text: 't', ref: 'proposal:6' }, ask(5, 'guard')],
  })
  render(
    <>
      <Harness b={b} />
      <Changes b={b} />
    </>,
  )
  await press('KeyY', { key: 'y' })
  expect([page(), place()]).toEqual(['patrol', 'true 1/2'])
  expect(document.activeElement?.getAttribute('data-stop')).toBe('proposal6')
  await press('KeyY', { key: 'y' })
  expect([page(), place()]).toEqual(['team/guard', 'true 2/2'])
  expect(screen.queryByRole('menu')).toBeNull()
})

const frames = () =>
  act(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))

it('ends where it began', async () => {
  render(<Harness b={ALL} />)
  const main = screen.getByRole('main')
  main.scrollTop = 200
  await press('KeyY')
  main.scrollTop = 0
  await press('KeyY')
  await press('Escape')
  expect([page(), place(), main.scrollTop]).toEqual(['patrol', 'false -/3', 200])
  // The page is drawn late and moves, then the user moves it.
  main.scrollTop = 544
  await frames()
  expect(main.scrollTop).toBe(200)
  fireEvent.wheel(main)
  main.scrollTop = 300
  await frames()
  expect(main.scrollTop).toBe(300)

  await press('KeyY')
  expect(place()).toBe('true 1/3')
  await goTo('#/issues')
  expect(place()).toBe('false -/3')
  const left = fireEvent.keyDown(document.body, { code: 'Escape', key: 'Escape' })
  expect([left, page()]).toEqual([true, 'issues'])
  await press('KeyY')
  expect([page(), place()]).toEqual(['team/keeper', 'true 2/3'])
})

it('returns on one Escape over the question menu alone', async () => {
  render(<Harness b={ALL} />)
  await press('KeyY')
  const over = async (role: string, ask: boolean) => {
    const el = document.createElement('div')
    el.setAttribute('role', role)
    if (ask) el.dataset.askMenu = ''
    el.tabIndex = -1
    document.body.append(el)
    el.focus()
    await press('Escape')
    el.remove()
    return [page(), place()]
  }
  expect(await over('menu', false)).toEqual(['team/guard', 'true 1/3'])
  expect(await over('dialog', false)).toEqual(['team/guard', 'true 1/3'])
  // The open card of a track's step takes the Escape itself.
  document.body.insertAdjacentHTML(
    'beforeend',
    '<span data-track><span aria-describedby="card"><button id="step">s</button></span></span>',
  )
  document.getElementById('step')?.focus()
  await press('Escape')
  expect([page(), place()]).toEqual(['team/guard', 'true 1/3'])
  document.querySelector('[data-track]')?.remove()
  expect(await over('menu', true)).toEqual(['patrol', 'false -/3'])
})

it('draws the bar of Lookout under the page', async () => {
  render(<Harness b={ALL} panel />)
  const next = () => screen.queryByRole('button', { name: 'Next item that waits for you' })
  expect(next()).toBeNull()
  await goTo('#/team/guard')
  expect(screen.getByRole('status').textContent).toBe('3 waiting')
  expect(screen.getByRole('main').contains(next())).toBe(false)
  fireEvent.click(next() ?? document.body)
  await act(async () => {})
  expect([page(), screen.getByRole('status').textContent]).toEqual(['team/keeper', '2 of 3'])
  fireEvent.click(screen.getByRole('button', { name: 'Back to where the walk began' }))
  await act(async () => {})
  expect(page()).toBe('team/guard')
})
