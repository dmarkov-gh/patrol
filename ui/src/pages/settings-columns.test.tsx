import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from 'vitest'

import { LAN_WARNING, TAILNET_WARNING } from '../features/remote'
import { stubLayout } from '../fixtures/test-layout'
import { forgetPicks } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { dropLocks } from '../ui/held'
import { KIT_CONFIG, KIT_FORMS, kitSwitch, settingBoard } from './kit/setting-fixtures'
import { SettingsColumns } from './settings-columns'

import type { ConfigView } from '../api/web'
import type { Board } from '../lib/types'

const api = vi.hoisted((): { view?: unknown; run: Mock } => ({
  run: vi.fn((..._: unknown[]) => Promise.resolve(true)),
}))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getConfig: () => Promise.resolve(api.view),
  run: api.run,
  runNamed: api.run,
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const board = settingBoard({
  features: [
    { name: 'issues', live: true, ready: true, switch: true },
    { name: 'kube', live: false, ready: false, needs: ['issues'], off_by: 'issues', switch: true },
  ],
})

const Page = ({ b }: { b: Board }) => (
  <PanelContext.Provider value={false}>
    <BoardFixture.Provider value={b}>
      <SettingsColumns route={useRoute().slice(2)} />
    </BoardFixture.Provider>
  </PanelContext.Provider>
)

const BASE = '#/patrol/settings'
const row = (key: string) => document.querySelector<HTMLElement>(`[data-column-row="${key}"]`)
const open = async (path = '', b = board, view: ConfigView = KIT_CONFIG) => {
  api.view = view
  history.replaceState(null, '', '/' + BASE + path)
  const drawn = render(<Page b={b} />)
  await waitFor(() => expect(row('issues')).not.toBeNull())
  return drawn
}

let unstub = () => {}
beforeEach(() => {
  unstub = stubLayout()
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  api.run.mockClear()
})
afterEach(() => {
  cleanup()
  unstub()
  dropLocks('config:')
  history.replaceState(null, '', '/')
})

const on = () => document.activeElement?.getAttribute('data-act-name')
const at = (name: string) => waitFor(() => expect(on()).toBe(name))
const listed = () => [...document.querySelectorAll('[data-column-row]')].map(x => x.getAttribute('data-column-row'))
const names = () => [...document.querySelectorAll('[data-record-row]')].map(x => x.getAttribute('data-act-name'))
const setting = (id: string) => document.querySelector<HTMLElement>(`[data-setting="${id}"]`)
const armed = () => document.querySelector('[data-armed]')
const foot = () => screen.getByRole('contentinfo').textContent
function press(code: string) {
  const el = document.activeElement ?? document.body
  if (fireEvent.keyDown(el, { code, key: code }) && code === 'Enter') fireEvent.click(el)
}
async function to(name: string) {
  await waitFor(() => expect(names()).toContain(name))
  await waitFor(() => expect(on()).toBeTruthy())
  for (let n = names().length; n > 0 && on() !== name; n--) press('ArrowDown')
  expect(on()).toBe(name)
}
const find = (q: string) =>
  fireEvent.change(screen.getByRole('textbox', { name: 'Search settings' }), { target: { value: q } })

describe('SettingsColumns', () => {
  it.each([
    ['issues', 'steward-intake', ['intake', { leader: 'steward', state: 'off' }]],
    ['docker', 'docker-power', ['power', { action: 'off', feature: 'docker' }]],
    ['pins', 'pins-place', ['pins-place', { place: 'bottom' }]],
    ['page', 'text-size', ['text-size', { size: 'large' }]],
    ['os', 'awake-mode', ['awake-mode', { mode: 'system', hours: '0' }]],
    ['issues', 'deputy-level', ['deputy', { level: 'off' }]],
  ])('changes a switch by Enter alone and keeps the row: %s %s', async (feature, name, call) => {
    await open('/' + feature)
    await to(name)
    expect(api.run).not.toHaveBeenCalled()
    await act(async () => press('Enter'))
    press('Enter')
    expect(api.run.mock.calls).toEqual([call])
    expect(foot()).toContain('The last change is still running')
    expect(on()).toBe(name)
  })

  it('goes through the themes by Enter and keeps the row', async () => {
    await open('/page')
    await to('theme')
    for (const theme of ['dark', 'light', 'system']) {
      press('Enter')
      expect(localStorage.getItem('patrol:theme')).toBe(JSON.stringify(theme))
      expect(on()).toBe('theme')
    }
  })

  it('lists each value once in the menu of Space, the current one checked', async () => {
    await open('/pins', { ...board, pins: { items: [], place: 'bottom', fold: 'folds' } })
    await to('pins-place')
    press('Space')
    const menu = await screen.findByRole('menu')
    const items = [...menu.querySelectorAll('[role^="menuitem"]')]
    expect(items.map(x => x.querySelector('.truncate')?.textContent)).toEqual(['top', 'bottom'])
    expect(items.map(x => !!x.textContent?.includes('✓'))).toEqual([false, true])
    fireEvent.click(items[0])
    await waitFor(() => expect(api.run.mock.calls).toEqual([['pins-place', { place: 'top' }]]))
  })

  const LEVEL = kitSwitch(
    { feature: 'issues', key: 'deputy-level', doc: '', default: '', store: 'patrol.db: deputy_level', value: '1' },
    ['off', '1', '2', '3'],
    'deputy',
    'level',
  )
  it.each([
    ['remote', 'remote-tailnet', TAILNET_WARNING, ['remote-tailnet-on', undefined]],
    ['remote', 'remote-lan', LAN_WARNING, ['remote-lan-on', undefined]],
    ['issues', 'enable', 'holds kube', ['feature', { state: 'off', name: 'issues' }]],
    ['issues', 'deputy-level', 'At level 2', ['deputy', { level: '2' }]],
  ])('guards a switch with a second press: %s %s', async (feature, name, warning, call) => {
    const switches = (KIT_CONFIG.switches ?? []).map(s => (s.key === LEVEL.key ? LEVEL : s))
    await open('/' + feature, board, { ...KIT_CONFIG, switches })
    await to(name)
    press('Enter')
    expect(armed()).not.toBeNull()
    expect(setting(`${feature}.${name}`)?.textContent).toContain(warning)
    await waitFor(() => expect(foot()).toMatch(/confirm.*esc\s*drop/))
    press('Escape')
    await waitFor(() => expect(armed()).toBeNull())
    expect(on()).toBe(name)
    expect(api.run).not.toHaveBeenCalled()
    press('Enter')
    await act(async () => press('Enter'))
    expect(api.run.mock.calls).toEqual([call])
  })

  const lan = (over: object) => ({
    ...board,
    remote: board.remote && { ...board.remote, host: '', lan: { ...board.remote.lan, ...over } },
  })
  it.each([
    ['remote', 'remote-tailnet', lan({})],
    ['remote', 'remote-lan', lan({ made: false })],
    ['remote', 'remote-lan', lan({ name_now: 'other.local' })],
    ['kube', 'enable', board],
    ['docker', 'docker-power', { ...board, power: { units: [{ name: 'docker', on: true, managed: false }] } }],
  ])('guards a switch that cannot change: %s %s', async (feature, name, b) => {
    await open('/' + feature, b)
    await to(name)
    press('Enter')
    press('Enter')
    expect(armed()).toBeNull()
    expect(api.run).not.toHaveBeenCalled()
  })

  it('finds every setting by its name and its description, whatever feature and entry hold it', async () => {
    await open()
    press('Slash')
    const every = [...(KIT_CONFIG.switches ?? []), ...KIT_CONFIG.sections.flatMap(s => s.rows)]
    const shown = () => [...document.querySelectorAll('[data-setting]')].map(x => x.getAttribute('data-act-name'))
    for (const { key, doc } of every)
      for (const q of doc ? [key, doc] : [key]) {
        find(q)
        expect(shown(), q).toContain(key)
      }
    find('deputy')
    expect(listed()).toEqual(['issues'])
    expect(shown()).toEqual(['deputy-level', 'jobs.deputy.owner', 'jobs.deputy.every', 'jobs.deputy.timeout'])
    find('no such setting')
    expect(listed()).toEqual([])
  })

  it('opens a found feature on its first hit and comes back to the search on /', async () => {
    await open()
    press('Slash')
    const field = screen.getByRole('textbox', { name: 'Search settings' })
    expect(document.activeElement).toBe(field)
    find('timeout')
    expect(listed()).toEqual(['issues', 'kube'])
    fireEvent.keyDown(field, { key: 'ArrowDown', code: 'ArrowDown' })
    press('Enter')
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/kube'))
    await at('timeout')
    expect(document.activeElement?.closest('[data-setting-group]')?.getAttribute('data-setting-group')).toBe('kube')
    press('Slash')
    await waitFor(() => expect(location.hash).toBe(BASE))
    await waitFor(() => expect(document.activeElement?.matches('[data-find] input')).toBe(true))
  })

  it('leaves only the set ones on g, in the list and in the rows', async () => {
    await open('/kube')
    await to('timeout')
    press('KeyG')
    expect(localStorage.getItem('patrol:config:mode')).toBe('"set"')
    expect(listed()).toEqual(['issues', 'kube', 'remote'])
    expect(row('issues')?.textContent).toBe('issues2 set')
    expect(names()).toEqual(['contexts.stage'])
    await at('contexts.stage')
    press('KeyO')
    expect(row('kube')).toBeNull()
    expect(on()).toBe('contexts.stage')
  })

  it('counts what is set, all of it and what waits for reload', async () => {
    await open('/issues')
    expect(row('issues')?.textContent).toContain('1 waits for reload 2 set · 24')
    expect(row('network')?.textContent).toBe('network1')
    const entry = () => document.querySelector('[data-act-name="jobs.deputy"]')
    expect(entry()?.textContent).toContain('1 waits for reload3 keys')
    await to('jobs.deputy')
    press('Enter')
    expect(setting('issues.jobs.deputy.every')?.textContent).toMatch(/waits for reload$/)
    expect(names()).toContain('jobs.stuck')
    expect(setting('issues.jobs.stuck.every')).toBeNull()
  })

  it('opens the feature of an anchored key and flashes it, after a reload and among the set ones too', async () => {
    const anchor = '#config-issues-jobs-stuck-every'
    for (const mode of ['all', 'set']) {
      localStorage.setItem('patrol:config:mode', JSON.stringify(mode))
      const { unmount } = await open(anchor)
      await at('jobs.stuck.every')
      await waitFor(() => expect(document.activeElement?.hasAttribute('data-flash')).toBe(true))
      expect(names().includes('needs')).toBe(mode === 'all')
      expect(location.hash).toBe(BASE + anchor)
      unmount()
    }
    localStorage.clear()
    await open(anchor)
    press('Escape')
    await waitFor(() => expect(location.hash).toBe(BASE))
    await waitFor(() => expect(document.activeElement).toBe(row('issues')))
  })

  it('stays on the list with an anchor that names nothing', async () => {
    await open('#config-tuning-gone')
    const all = ['claude', 'docker', 'issues', 'kube', 'network', 'os', 'page', 'pins', 'remote', 'reviews']
    expect(listed()).toEqual(all)
    await waitFor(() => expect(document.activeElement).toBe(row('claude')))
  })

  it('edits a live key on e and takes it back to its default on a second x', async () => {
    await open('/issues')
    await to('needs')
    press('KeyE')
    press('KeyX')
    press('Enter')
    expect(document.querySelector('[data-config-edit]')).toBeNull()
    await to('max_parallel')
    press('KeyE')
    const field = await screen.findByLabelText<HTMLInputElement>('New value of issues.max_parallel')
    expect(document.activeElement).toBe(field)
    fireEvent.change(field, { target: { value: '6' } })
    await act(async () => void fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' }))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.max_parallel', sha256: 'h1', value: '6' }]])

    act(() => dropLocks('config:'))
    fireEvent.keyDown(field, { key: 'Escape', code: 'Escape' })
    await at('max_parallel')
    const asks = () => document.querySelector('[data-config-default] [data-armed]')
    press('KeyX')
    await waitFor(() => expect(asks()).not.toBeNull())
    press('Escape')
    await waitFor(() => expect(asks()).toBeNull())
    expect(on()).toBe('max_parallel')
    press('KeyX')
    await waitFor(() => expect(asks()).not.toBeNull())
    await act(async () => press('KeyX'))
    expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'issues.max_parallel', sha256: 'h1' }])
    expect(api.run).toHaveBeenCalledTimes(2)
  })

  const FORMS: ConfigView = { ...KIT_CONFIG, sections: [...KIT_CONFIG.sections, KIT_FORMS] }

  it('flips a yes/no key on e and Enter and takes it back to its default on a second x', async () => {
    await open('/demo', board, FORMS)
    await to('shared')
    expect(setting('demo.shared')?.textContent).toMatch(/in effect: off · default: off.*waits for reload$/)
    for (const key of ['KeyE', 'Enter']) {
      await act(async () => press(key))
      expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'demo.shared', sha256: 'h1', value: 'false' }])
      act(() => dropLocks('config:'))
    }
    expect(api.run).toHaveBeenCalledTimes(2)
    press('KeyX')
    await waitFor(() => expect(document.querySelector('[data-config-default] [data-armed]')).not.toBeNull())
    await act(async () => press('KeyX'))
    expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'demo.shared', sha256: 'h1' }])
    expect(on()).toBe('shared')
  })

  it('opens the piece that holds an anchored key, which only the file changes', async () => {
    await open('#config-demo-clusters-stage-host', board, FORMS)
    await at('clusters')
    const piece = setting('demo.clusters')
    expect(piece?.textContent).toContain('config.yml:9–18')
    expect(piece?.textContent).not.toContain('grafana.stage')
    press('Enter')
    expect(piece?.textContent).toContain('grafana.stage')
    press('KeyE')
    expect(foot()).toContain('changed only in the file')
    expect(api.run).not.toHaveBeenCalled()
  })

  it('keeps the focus on the key whose new value closed its form', async () => {
    const { rerender } = await open('/issues')
    await to('max_parallel')
    press('KeyE')
    const field = await screen.findByLabelText<HTMLInputElement>('New value of issues.max_parallel')
    fireEvent.change(field, { target: { value: '6' } })
    await act(async () => void fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' }))
    expect(document.activeElement).toBe(field)
    const sections = KIT_CONFIG.sections.map(s => ({
      ...s,
      rows: s.rows.map(r => (r.key === 'max_parallel' ? { ...r, value: '6' } : r)),
    }))
    api.view = { ...KIT_CONFIG, hash: 'h2', sections }
    rerender(<Page b={{ ...board, config_pending: ['issues.max_parallel'] }} />)
    await waitFor(() => expect(document.querySelector('[data-config-edit]')).toBeNull())
    expect(on()).toBe('max_parallel')
  })

  it('moves the focus to a clicked row on the click, not on the mouse down', async () => {
    await open('/remote')
    await to('remote-tailnet')
    const lan = screen.getByRole('switch', { name: 'remote-lan' })
    expect(fireEvent.mouseDown(lan)).toBe(false)
    fireEvent.click(lan)
    expect(on()).toBe('remote-lan')
    expect(armed()).not.toBeNull()
  })

  it('says on e and x that the theme is a switch', async () => {
    await open('/page')
    await to('theme')
    for (const key of ['KeyE', 'KeyX']) {
      press(key)
      expect(foot()).toContain('This is a switch')
    }
  })
})
