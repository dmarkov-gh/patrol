import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { forgetPicks } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { dropLocks } from '../ui/held'
import { ConfigColumns } from './config-columns'

import type { ConfigView } from '../api/web'

const sent = vi.hoisted(() => vi.fn(async () => true))

const VIEW: ConfigView = {
  file: '/w/patrol/config.yml',
  hash: 'h1',
  routes: [{ sessions: 'planner, chat', profile: 'work', dir: '' }],
  sections: [
    {
      name: 'issues',
      rows: [
        { key: 'issue_keep', value: '168h', set: false, doc: 'how long a closed issue stays' },
        { key: 'land_timeout', value: '5m', set: false },
      ],
    },
    {
      name: 'kube',
      rows: [
        { key: 'contexts.stage', value: 'stage-ctx', set: true, builtin: 'kind-patrol', doc: 'the stage context' },
        { key: 'timeout', value: '30s', set: false },
      ],
    },
    { name: 'net', rows: [{ key: 'hosts', value: '[]', set: false }] },
    {
      name: 'tasks',
      rows: [
        { key: 'keep', value: '7d', set: false },
        { key: 'parallel', value: '4', set: true, builtin: '3', edit: 'int', doc: 'how many run' },
      ],
    },
  ],
}

vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  getConfig: () => Promise.resolve(VIEW),
  run: sent,
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const Page = () => (
  <PanelContext.Provider value={false}>
    <BoardFixture.Provider value={testBoard()}>
      <ConfigColumns route={useRoute().slice(2)} />
    </BoardFixture.Provider>
  </PanelContext.Provider>
)

const BASE = '#/patrol/config'
const row = (key: string) => document.querySelector<HTMLElement>(`[data-column-row="${key}"]`)
const open = async (path = '') => {
  history.replaceState(null, '', '/' + BASE + path)
  const drawn = render(<Page />)
  await waitFor(() => expect(row('kube') ?? row('issues')).not.toBeNull())
  return drawn
}

let unstub = () => {}
beforeEach(() => {
  unstub = stubLayout()
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
})
afterEach(() => {
  cleanup()
  unstub()
  history.replaceState(null, '', '/')
})

const on = () => document.activeElement?.getAttribute('data-act-name')
const listed = () => [...document.querySelectorAll('[data-column-row]')].map(x => x.getAttribute('data-column-row'))
const names = () => [...document.querySelectorAll('[data-record-row]')].map(x => x.getAttribute('data-act-name'))
const unfolded = () => document.querySelector('[data-unfolded]')?.textContent
function press(code: string) {
  const el = document.activeElement ?? document.body
  if (fireEvent.keyDown(el, { code, key: code }) && code === 'Enter') fireEvent.click(el)
}

describe('ConfigColumns', () => {
  it('opens the group of an anchored key and flashes it, after a reload and among the set keys too', async () => {
    const at = '#config-tuning-issue_keep'
    for (const mode of ['all', 'set']) {
      localStorage.setItem('patrol:config:mode', JSON.stringify(mode))
      const { unmount } = await open(at)
      await waitFor(() => expect(on()).toBe('issue_keep'))
      await waitFor(() => expect(document.activeElement?.hasAttribute('data-flash')).toBe(true))
      expect(names()).toEqual(mode === 'all' ? ['issue_keep', 'land_timeout'] : ['issue_keep'])
      expect(listed()).toContain('issues')
      expect(unfolded()).toContain('how long a closed issue stays')
      expect(location.hash).toBe(BASE + at)
      unmount()
    }
    localStorage.clear()
    await open(at)
    press('Escape')
    await waitFor(() => expect(location.hash).toBe(BASE))
    await waitFor(() => expect(document.activeElement).toBe(row('issues')))
  })

  it('stays on the list with an anchor that names nothing', async () => {
    await open('#config-tuning-gone')
    expect(listed()).toEqual(['profiles', 'issues', 'kube', 'net', 'tasks'])
    await waitFor(() => expect(document.activeElement).toBe(row('profiles')))
  })

  it('finds a key over all groups on / and comes back to its group on Escape', async () => {
    await open()
    press('Slash')
    const field = screen.getByRole('textbox', { name: 'Search config keys' })
    expect(document.activeElement).toBe(field)
    fireEvent.change(field, { target: { value: 'timeout' } })
    expect(listed()).toEqual(['issues', 'kube'])
    fireEvent.keyDown(field, { key: 'ArrowDown', code: 'ArrowDown' })
    press('Enter')
    press('Enter')
    await waitFor(() => expect(location.hash).toBe(BASE + '/kube'))
    await waitFor(() => expect(on()).toBe('timeout'))
    expect(names()).toEqual(['timeout'])
    press('Escape')
    await waitFor(() => expect(document.activeElement).toBe(row('kube')))
    press('Enter')
    await waitFor(() => expect(on()).toBe('timeout'))
    press('Slash')
    await waitFor(() => expect(document.activeElement?.matches('[data-find] input')).toBe(true))
  })

  it('flips to the set keys on g and unfolds a value on Enter', async () => {
    await open('/kube')
    await waitFor(() => expect(on()).toBe('contexts.stage'))
    press('ArrowDown')
    expect(on()).toBe('timeout')
    press('KeyG')
    expect(names()).toEqual(['contexts.stage'])
    expect(listed()).toEqual(['kube', 'tasks'])
    expect(localStorage.getItem('patrol:config:mode')).toBe('"set"')
    await waitFor(() => expect(on()).toBe('contexts.stage'))
    press('Enter')
    for (const text of ['stage-ctx', 'built-in: kind-patrol', 'the stage context']) expect(unfolded()).toContain(text)
    press('Enter')
    expect(unfolded()).toBeUndefined()
    press('KeyO')
    expect(row('kube')).toBeNull()
    expect(on()).toBe('contexts.stage')
  })

  it('edits a live key on e and takes it back to its default on a second x', async () => {
    sent.mockClear()
    await open('/tasks')
    await waitFor(() => expect(on()).toBe('keep'))
    press('KeyE')
    press('KeyX')
    expect(unfolded()).toBeUndefined()
    press('Enter')
    expect(document.querySelector('[data-config-edit]')).toBeNull()
    press('Enter')
    press('ArrowDown')
    press('KeyE')
    const field = screen.getByLabelText('New value of tasks.parallel')
    expect(document.activeElement).toBe(field)
    expect(unfolded()).toContain('how many run')
    fireEvent.change(field, { target: { value: '6' } })
    await act(async () => void fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' }))
    expect(sent.mock.calls).toEqual([['config-set', { key: 'tasks.parallel', sha256: 'h1', value: '6' }]])
    expect(unfolded()).toBeDefined()

    act(() => dropLocks('config:'))
    fireEvent.keyDown(field, { key: 'Escape', code: 'Escape' })
    await waitFor(() => expect(on()).toBe('parallel'))
    const armed = () => document.querySelector('[data-config-default] [data-armed]')
    press('Enter')
    expect(unfolded()).toBeUndefined()
    press('KeyX')
    await waitFor(() => expect(armed()).not.toBeNull())
    press('Escape')
    await waitFor(() => expect(armed()).toBeNull())
    expect(on()).toBe('parallel')
    press('KeyX')
    await waitFor(() => expect(armed()).not.toBeNull())
    await act(async () => press('KeyX'))
    expect(sent.mock.calls.at(-1)).toEqual(['config-set', { key: 'tasks.parallel', sha256: 'h1' }])
    expect(sent).toHaveBeenCalledTimes(2)
    act(() => dropLocks('config:'))
  })
})
