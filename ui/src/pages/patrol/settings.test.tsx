import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { SettingsPage } from './settings'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))
const phone = vi.hoisted(() => ({ on: false }))
vi.mock('../../lib/entry', async orig => ({
  ...(await orig<typeof import('../../lib/entry')>()),
  fullPhone: () => phone.on,
}))

const BOARD = testBoard({
  features: [
    { name: 'jira', live: true, ready: true, switch: true },
    { name: 'tasks', live: true, ready: true, needs: ['jira'] },
    { name: 'dotfiles', live: false, ready: false, off_by: 'dotfiles', switch: true },
    { name: 'sync', live: false, ready: false, needs: ['dotfiles'], off_by: 'dotfiles' },
  ],
  power: { units: [{ name: 'docker', managed: true, on: true }] },
  pins: { items: [], place: 'top', fold: 'folds' },
  // Another feature's commands in flight: no row may wait on them.
  commands: ['off', 'on'].map(target => ({ cmd: 'feature', target, state: 'running', ts: 1 })),
})

const show = () =>
  render(
    <BoardFixture.Provider value={BOARD}>
      <SettingsPage />
    </BoardFixture.Provider>,
  )

const block = (name: string) => within(screen.getByRole('region', { name }))

afterEach(() => {
  cleanup()
  localStorage.clear()
  runMock.mockClear()
  phone.on = false
})

describe('SettingsPage', () => {
  it('posts each database control with the board value flipped', async () => {
    show()
    const intake = block('Intake').getByRole('switch', { name: 'Intake of steward' })
    expect(intake.getAttribute('aria-checked')).toBe('true')
    fireEvent.click(intake)
    expect(runMock).toHaveBeenLastCalledWith('intake', { leader: 'steward', state: 'off' })
    expect(intake.getAttribute('aria-checked')).toBe('false')
    const off = block('Features').getByRole('button', { name: 'Turn off' })
    fireEvent.click(off)
    expect(off.textContent).toContain('Confirm')
    fireEvent.click(off)
    expect(runMock).toHaveBeenLastCalledWith('feature', { state: 'off', name: 'jira' })
    fireEvent.click(block('Features').getByRole('button', { name: 'Turn on' }))
    expect(runMock).toHaveBeenLastCalledWith('feature', { state: 'on', name: 'dotfiles' })
    fireEvent.click(block('Power').getByRole('button'))
    expect(runMock).toHaveBeenLastCalledWith('power', { action: 'off', feature: 'docker' })
    fireEvent.click(block('Pins').getByRole('button', { name: /Bottom/ }))
    expect(runMock).toHaveBeenLastCalledWith('pins-place', { place: 'bottom' })
    fireEvent.click(block('Pins').getByRole('button', { name: /Static/ }))
    expect(runMock).toHaveBeenLastCalledWith('pins-fold', { fold: 'static' })
  })

  it('leads with what is off, leaves out the unswitchable and names whom one holds', () => {
    show()
    const links = block('Features').getAllByRole('link')
    expect(links.map(a => a.textContent)).toEqual(['dotfiles', 'sync', 'jira'])
    expect(block('Features').getByText('holds tasks')).toBeTruthy()
  })

  it('links config.yml and the records with their own pages', () => {
    show()
    const hrefs = block('More')
      .getAllByRole('link')
      .map(a => a.getAttribute('href'))
    expect(hrefs).toEqual([
      '#/patrol/feature/app/config',
      '#/patrol/feature/prompts/instructions',
      '#/reviews#sq-rules',
      '#/patrol/feature/remote#page-tailnet',
    ])
  })

  it('posts the picked text size, and offers none on a paired phone', () => {
    show()
    fireEvent.click(block('Text size').getByRole('radio', { name: 'Larger' }))
    expect(runMock).toHaveBeenLastCalledWith('text-size', { size: 'larger' })
    cleanup()
    phone.on = true
    show()
    expect(screen.queryByRole('region', { name: 'Text size' })).toBeNull()
  })

  it('stores the picked theme as a user choice', () => {
    show()
    fireEvent.click(screen.getByRole('radio', { name: 'Dark' }))
    expect(localStorage.getItem('patrol:theme')).toBe('"dark"')
    expect(screen.getByRole('radio', { name: 'Dark' }).getAttribute('aria-checked')).toBe('true')
  })
})
