import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture } from '../../lib/store'
import { KIT_CONFIG, settingBoard } from '../kit/setting-fixtures'
import { FeaturePage } from './feature'

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getConfig: () => Promise.resolve(KIT_CONFIG),
  getJournal: () => Promise.resolve([]),
  getFeatureSessions: () => Promise.resolve([]),
}))

const board = settingBoard({ features: [{ name: 'issues', live: true, ready: true, switch: true }] })

const open = async (hash = '#/patrol/feature/issues') => {
  history.replaceState(null, '', '/' + hash)
  render(
    <BoardFixture.Provider value={board}>
      <FeaturePage name="issues" />
    </BoardFixture.Provider>,
  )
  const tab = screen.getByRole('button', { name: /^Settings/ })
  await waitFor(() => expect(tab.textContent).toContain('24'))
  fireEvent.click(tab)
}

const setting = (id: string) => document.querySelector(`[data-setting="${id}"]`)

afterEach(() => {
  cleanup()
  localStorage.clear()
  history.replaceState(null, '', '/')
})

describe('the Settings tab', () => {
  it('counts and draws the switches and the keys of its feature, entries folded', async () => {
    await open()
    expect(setting('issues.steward-intake')?.textContent).toContain('set · instantly · patrol.db')
    expect(setting('issues.deputy-level')?.textContent).toContain('default: empty')
    expect(setting('issues.hosts')?.textContent).toContain('edit config.yml')
    expect(document.querySelector('[data-setting^="kube."]')).toBeNull()

    const deputy = screen.getByRole('button', { name: /jobs\.deputy/ })
    expect(deputy.textContent).toContain('1 waits for reload')
    expect(setting('issues.jobs.deputy.every')).toBeNull()
    fireEvent.click(deputy)
    expect(setting('issues.jobs.deputy.every')?.textContent).toContain('waits for reload')
    expect(setting('issues.jobs.sweep.every')).toBeNull()
  })
})
