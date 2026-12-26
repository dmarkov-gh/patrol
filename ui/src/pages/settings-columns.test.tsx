import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { forgetPicks } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { SettingsColumns } from './settings-columns'

import type { Board } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: runMock,
  runNamed: runMock,
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const board = testBoard({
  features: [
    { name: 'db', live: true, ready: true, switch: true },
    { name: 'jira', live: true, ready: true, switch: true },
    { name: 'dotfiles', live: false, ready: false, off_by: 'dotfiles', switch: true },
    { name: 'sync', live: false, ready: false, needs: ['dotfiles'], off_by: 'dotfiles' },
  ],
  power: { units: [{ name: 'docker', managed: true, on: true }] },
  pins: { items: [], place: 'top', fold: 'folds' },
})

const Page = ({ b }: { b: Board }) => (
  <PanelContext.Provider value={false}>
    <BoardFixture.Provider value={b}>
      <SettingsColumns route={useRoute().slice(2)} />
    </BoardFixture.Provider>
  </PanelContext.Provider>
)

const BASE = '#/patrol/settings'
const open = (path = '', b = board) => {
  history.replaceState(null, '', '/' + BASE + path)
  return render(<Page b={b} />)
}

let unstub = () => {}
beforeEach(() => {
  unstub = stubLayout()
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  runMock.mockClear()
})
afterEach(() => {
  cleanup()
  unstub()
  history.replaceState(null, '', '/')
})

const on = () => document.activeElement?.getAttribute('data-act-name')
const row = (key: string) => document.querySelector<HTMLElement>(`[data-column-row="${key}"]`)
const listed = () => [...document.querySelectorAll('[data-column-row]')].map(x => x.getAttribute('data-column-row'))
const names = () => [...document.querySelectorAll('[data-record-row]')].map(x => x.getAttribute('data-act-name'))
const foot = () => screen.getByRole('contentinfo').textContent
const armed = () => document.querySelector('[data-armed]')
function press(code: string) {
  const el = document.activeElement ?? document.body
  if (fireEvent.keyDown(el, { code, key: code }) && code === 'Enter') fireEvent.click(el)
}

describe('SettingsColumns', () => {
  it.each([
    ['text-size', 'Text size', ['text-size', { size: 'large' }]],
    ['intake', 'steward', ['intake', { leader: 'steward', state: 'off' }]],
    ['power', 'docker', ['power', { action: 'off', feature: 'docker' }]],
    ['pins', 'Place', ['pins-place', { place: 'bottom' }]],
  ])('changes a setting of %s by Enter alone and keeps the row', (section, name, call) => {
    open('/' + section)
    expect(on()).toBe(name)
    press('ArrowDown')
    press('ArrowUp')
    expect(on()).toBe(name)
    expect(runMock).not.toHaveBeenCalled()
    press('Enter')
    expect(runMock.mock.calls).toEqual([call])
    expect(on()).toBe(name)
  })

  it.each(['intake', 'power'])('sends nothing on Enter in %s while the last change runs, and says so', section => {
    // Commands no other test sends: one it fired stays busy for a moment.
    open('/' + section, { ...board, power: { units: [{ name: 'kind', managed: true, on: true }] } })
    press('ArrowDown')
    press('Enter')
    press('Enter')
    expect(runMock).toHaveBeenCalledTimes(1)
    expect(foot()).toContain('The last change is still running')
  })

  it('goes through the themes by Enter and keeps the row', () => {
    open('/theme')
    for (const theme of ['dark', 'light', 'system']) {
      press('Enter')
      expect(localStorage.getItem('patrol:theme')).toBe(JSON.stringify(theme))
      expect(on()).toBe('Theme')
    }
  })

  it('turns a feature off by the second Enter alone, and never one that another holds', () => {
    const { rerender } = open('/features')
    const order = ['dotfiles', 'sync', 'db', 'jira']
    expect(names()).toEqual(order)
    press('ArrowDown')
    press('Enter')
    press('Enter')
    expect(on()).toBe('sync')
    press('ArrowDown')
    press('Enter')
    expect(armed()).not.toBeNull()
    press('ArrowDown')
    expect(armed()).toBeNull()
    press('Enter')
    expect(runMock).not.toHaveBeenCalled()
    press('Enter')
    expect(runMock.mock.calls).toEqual([['feature', { state: 'off', name: 'jira' }]])
    const features = board.features?.map(f => (f.name === 'jira' ? { ...f, live: false, off_by: 'jira' } : f))
    rerender(<Page b={{ ...board, features }} />)
    expect(names()).toEqual(order)
    expect(on()).toBe('jira')
  })

  it('lists each value once in the menu of Space, the current one checked', async () => {
    open('/pins', { ...board, pins: { items: [], place: 'bottom', fold: 'folds' } })
    press('Space')
    const menu = await screen.findByRole('menu')
    const items = [...menu.querySelectorAll('[role^="menuitem"]')]
    expect(items.map(x => x.querySelector('.truncate')?.textContent)).toEqual(['Top', 'Bottom'])
    expect(items.map(x => !!x.textContent?.includes('✓'))).toEqual([false, true])
    fireEvent.click(items[0])
    await waitFor(() => expect(runMock.mock.calls).toEqual([['pins-place', { place: 'top' }]]))
  })

  it('finds a feature, opens its section on it and comes back to the search on /, widened too', async () => {
    open()
    press('Slash')
    const field = screen.getByRole('textbox', { name: 'Search settings' })
    expect(document.activeElement).toBe(field)
    fireEvent.change(field, { target: { value: 'jira' } })
    expect(listed()).toEqual(['features'])
    press('Enter')
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/features'))
    await waitFor(() => expect(on()).toBe('jira'))
    expect(names()).toEqual(['jira'])
    press('KeyO')
    expect(row('features')).toBeNull()
    expect(on()).toBe('jira')
    press('Slash')
    await waitFor(() => expect(location.hash).toBe(BASE))
    await waitFor(() => expect(document.activeElement?.matches('[data-find] input')).toBe(true))
  })

  it('lists the sections the board has, then the two links', () => {
    const { unmount } = open()
    const links = ['rules', 'devices']
    expect(listed()).toEqual(['theme', 'text-size', 'intake', 'power', 'pins', 'features', ...links])
    unmount()
    open('/power', testBoard({ features: board.features }))
    expect(listed()).toEqual(['theme', 'text-size', 'intake', 'features', ...links])
    expect(names()).toEqual([])
    expect(foot()).toContain('settings')
  })
})
