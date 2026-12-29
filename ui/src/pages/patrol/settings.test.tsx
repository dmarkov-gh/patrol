import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture } from '../../lib/store'
import { KIT_CONFIG, settingBoard } from '../kit/setting-fixtures'
import { SettingsPage } from './settings'

const api = vi.hoisted(() => ({ run: vi.fn(async () => true) }))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getConfig: () => Promise.resolve(KIT_CONFIG),
  run: api.run,
  runNamed: api.run,
}))
const phone = vi.hoisted(() => ({ on: false }))
vi.mock('../../lib/entry', async orig => ({
  ...(await orig<typeof import('../../lib/entry')>()),
  fullPhone: () => phone.on,
}))

const PAGE = '/#/patrol/feature/app/settings'

const show = async (anchor = '', b = settingBoard()) => {
  history.replaceState(null, '', PAGE + (anchor && '#' + anchor))
  const drawn = render(
    <BoardFixture.Provider value={b}>
      <SettingsPage />
    </BoardFixture.Provider>,
  )
  await waitFor(() =>
    expect(document.querySelector(anchor ? '[data-setting-group]' : '[data-list-row]')).not.toBeNull(),
  )
  return drawn
}

const rows = () => [...document.querySelectorAll<HTMLAnchorElement>('a[data-list-row]')]
const listed = () => rows().map(a => a.firstElementChild?.textContent)
const shown = () => [...document.querySelectorAll('[data-setting]')].map(x => x.getAttribute('data-setting'))
const setting = (id: string) => document.querySelector<HTMLElement>(`[data-setting="${id}"]`)
const find = (q: string) =>
  fireEvent.change(screen.getByRole('textbox', { name: 'Search settings' }), { target: { value: q } })

afterEach(() => {
  cleanup()
  localStorage.clear()
  history.replaceState(null, '', '/')
  api.run.mockClear()
  phone.on = false
})

describe('SettingsPage', () => {
  it('lists the features with their counts, each opening its settings', async () => {
    await show()
    const all = ['claude', 'docker', 'issues', 'kube', 'network', 'os', 'page', 'pins', 'remote', 'reviews']
    expect(listed()).toEqual(all)
    const issues = rows().at(2)
    expect(issues?.getAttribute('href')).toBe('#/patrol/feature/app/settings#config-issues-')
    expect(issues?.textContent).toBe('issues1 waits for reload 2 set · 24')
  })

  it('finds switches and file keys by name and description as flat rows', async () => {
    await show()
    find('jobs.sweep timeout')
    expect(shown()).toEqual(['issues.jobs.sweep.timeout'])
    find('which asks the deputy')
    expect(shown()).toEqual(['issues.deputy-level'])
    find('nothing-like-it')
    expect(shown()).toEqual([])
  })

  it('leaves only what is set, in the list and in the feature', async () => {
    await show()
    fireEvent.click(screen.getByRole('radio', { name: 'Set only' }))
    expect(listed()).toEqual(['issues', 'kube', 'remote'])
    cleanup()
    await show('config-issues-')
    expect(shown()).toEqual(['issues.steward-intake', 'issues.max_parallel'])
  })

  it('offers the filter that hides a searched setting', async () => {
    await show()
    fireEvent.click(screen.getByRole('radio', { name: 'Set only' }))
    find('jobs.sweep timeout')
    expect(shown()).toEqual([])
    fireEvent.click(screen.getByRole('radio', { name: 'All' }))
    expect(shown()).toEqual(['issues.jobs.sweep.timeout'])
    expect(screen.queryByRole('radio', { name: 'Set only' })).toBeNull()
  })

  it('unfolds the entry of the key an address names', async () => {
    await show('config-issues-jobs-deputy-every')
    expect(document.querySelector('#config-issues-jobs-deputy-every')?.textContent).toContain('waits for reload')
    expect(shown().filter(id => id?.startsWith('issues.jobs.'))).toEqual([
      'issues.jobs.deputy.owner',
      'issues.jobs.deputy.every',
      'issues.jobs.deputy.timeout',
    ])
  })

  it('posts a switch at once and an entry only after its warning', async () => {
    await show('config-docker-')
    fireEvent.click(screen.getByRole('switch', { name: 'docker-power' }))
    expect(api.run.mock.calls).toEqual([['power', { action: 'off', feature: 'docker' }]])
    cleanup()
    api.run.mockClear()
    await show('config-remote-')
    fireEvent.click(screen.getByRole('switch', { name: 'remote-lan' }))
    expect(api.run).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
    expect(api.run).toHaveBeenCalledTimes(1)
    expect(api.run.mock.calls.flat()[0]).toBe('remote-lan-on')
  })

  it('draws a switch that cannot change where it stands', async () => {
    const power = { units: [{ name: 'docker', on: true, managed: false }] }
    await show('config-docker-', settingBoard({ power }))
    const control = screen.getByRole<HTMLButtonElement>('switch', { name: 'docker-power' })
    expect(control.disabled).toBe(true)
    expect(control.getAttribute('aria-checked')).toBe('true')
    expect(control.querySelector('.translate-x-3')).not.toBeNull()
  })

  it('offers the text size, but none on a paired phone', async () => {
    await show('config-page-')
    fireEvent.click(screen.getByRole('radio', { name: 'larger' }))
    expect(api.run).toHaveBeenLastCalledWith('text-size', { size: 'larger' })
    cleanup()
    phone.on = true
    await show('config-page-')
    expect(shown()).toEqual(['page.theme'])
  })

  it('stores the picked theme in this browser and says it is set', async () => {
    await show('config-page-')
    expect(setting('page.theme')?.textContent).toContain('by default · instantly · browser')
    fireEvent.click(screen.getByRole('radio', { name: 'Dark' }))
    expect(localStorage.getItem('patrol:theme')).toBe('"dark"')
    expect(setting('page.theme')?.textContent).toContain('set · instantly · browser')
  })
})
