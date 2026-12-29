import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { PanelContext } from '../lib/panel'
import { BoardFixture } from '../lib/store'
import { KIT_CONFIG } from '../pages/kit/setting-fixtures'
import { dropLocks } from '../ui/held'
import { Changes } from './changes'
import { moveCount, moveGroups } from './your-move'

import type { FeatureRow } from '../api/web'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: runMock,
  getConfig: () => Promise.resolve(KIT_CONFIG),
}))

const off = (name: string, over: Partial<FeatureRow> = {}): FeatureRow => ({
  name,
  live: false,
  ready: false,
  off_by: name,
  switch: true,
  ...over,
})

const board = testBoard({
  features: [
    off('issues', { new: true, what: 'Takes issues into work', since: 1 }),
    off('kube', { new: true, off_by: 'issues' }),
    off('docker'),
  ],
})

const entries = () => moveGroups(board).find(([l]) => l === 'New features')?.[1] ?? []

const show = () =>
  render(
    <BoardFixture.Provider value={board}>
      <PanelContext.Provider value={false}>
        <div role="menuitem" tabIndex={-1}>
          {entries()[0].below}
        </div>
      </PanelContext.Provider>
    </BoardFixture.Provider>,
  )

beforeEach(() => {
  runMock.mockClear()
  dropLocks('')
})

it('lists a new feature alone, without one it holds or one the user turned off', () => {
  expect(entries().map(e => [e.title, e.to])).toEqual([['issues', '#/patrol/feature/issues']])
  expect(moveCount(moveGroups(board))).toBe(1)
})

it('shows what it does and its first settings, the enable switch apart', async () => {
  const { container } = show()
  await screen.findByText('all in Settings')
  expect(container.textContent).toContain('Takes issues into work')
  expect(container.textContent).toContain('issues.steward-intake')
  expect(container.textContent).not.toContain('issues.enable')
  expect(screen.getByText('all in Settings').getAttribute('href')).toBe('#/patrol/settings/issues')
})

it.each([
  ['Turn on', 'on', 'KeyA'],
  ['Keep off', 'off', 'KeyR'],
])('%s sends feature %s on one press of the button or its key', async (label, state, code) => {
  show()
  const button = await screen.findByRole('button', { name: new RegExp(label) })
  await act(async () => {
    fireEvent.click(button)
  })
  expect(runMock.mock.calls).toEqual([['feature', { state, name: 'issues' }]])
  act(() => dropLocks(''))
  await act(async () => {
    fireEvent.keyDown(screen.getByRole('menuitem'), { code })
  })
  expect(runMock).toHaveBeenCalledTimes(2)
  expect(runMock).toHaveBeenLastCalledWith('feature', { state, name: 'issues' })
})

it('s on the row opens all its settings and closes Your move', async () => {
  try {
    render(
      <BoardFixture.Provider value={board}>
        <PanelContext.Provider value={false}>
          <Changes b={board} caps keys />
        </PanelContext.Provider>
      </BoardFixture.Provider>,
    )
    fireEvent.keyDown(document.body, { code: 'KeyM', key: 'm' })
    const link = await screen.findByText('all in Settings')
    const row = link.closest('[role=menuitem]')
    if (!row) throw new Error('no row')
    fireEvent.keyDown(row, { code: 'KeyS', key: 's' })
    await waitFor(() => expect(location.hash).toBe('#/patrol/settings/issues'))
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    expect(runMock).not.toHaveBeenCalled()
  } finally {
    location.hash = ''
  }
})
