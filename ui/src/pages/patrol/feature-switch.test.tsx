import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { handWhy, patrolLines } from '../../lib/board'
import { dependantsOf, FeaturePage, FeatureSwitch } from './feature'
import { featureWord, holderOf } from './checks'
import { turnedOff } from './settings-model'

import type { FeatureRow } from '../../api/web'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const row = (f: Partial<FeatureRow> & { name: string }): FeatureRow => ({ live: true, ready: true, ...f })

const FEATURES: FeatureRow[] = [
  row({ name: 'base' }),
  row({ name: 'jira', needs: ['base'], switch: true }),
  row({ name: 'tasks', needs: ['jira'], switch: true }),
  row({ name: 'dotfiles', live: false, ready: false, off_by: 'dotfiles', switch: true }),
  row({ name: 'sync', live: false, ready: false, needs: ['dotfiles'], off_by: 'dotfiles', switch: true }),
]

const show = (f: FeatureRow) =>
  render(
    <BoardFixture.Provider value={testBoard({ features: FEATURES })}>
      <FeatureSwitch f={f} features={FEATURES} />
    </BoardFixture.Provider>,
  )

afterEach(cleanup)

describe('feature switch', () => {
  it('lists what a feature holds through its needs', () => {
    expect(dependantsOf(FEATURES, 'base')).toEqual(['jira', 'tasks'])
  })

  it('offers Turn off for a switchable feature', () => {
    show(FEATURES[1])
    expect(screen.getByRole('button', { name: /turn off/i })).toBeTruthy()
  })

  it('names the features a Turn off holds before any click', () => {
    show(FEATURES[1])
    expect(screen.getByText(/turning it off holds tasks/i)).toBeTruthy()
    cleanup()
    show(FEATURES[2])
    expect(screen.queryByText(/turning it off holds/i)).toBeNull()
  })

  it('offers nothing for a feature the user cannot turn off', () => {
    show(FEATURES[0])
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('says a feature is turned off by you and offers Turn on', () => {
    show(FEATURES[3])
    expect(screen.getByText(/turned off by you/i)).toBeTruthy()
    expect(screen.getByRole('button', { name: /turn on/i })).toBeTruthy()
  })

  it('names the feature that holds a dependant off', () => {
    show(FEATURES[4])
    expect(screen.getByText(/you turned off/i).textContent).toContain('dotfiles')
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('says a new feature waits to be turned on, and names it on what it holds', () => {
    const fresh = FEATURES.map(f => (f.off_by ? { ...f, new: true } : f))
    const { container } = show(fresh[3])
    expect(container.textContent).toMatch(/new · waits to be turned on/i)
    expect(screen.getByRole('button', { name: /turn on/i })).toBeTruthy()
    cleanup()
    expect(show(fresh[4]).container.textContent).toContain('dotfiles is new')
    expect([featureWord(fresh[3], []), holderOf(fresh[4], [])]).toEqual(['new', 'dotfiles is new'])
    const b = testBoard({ features: fresh })
    expect(handWhy(b, 'sync')).not.toContain('by you')
    expect(patrolLines(b)).toContain('New: dotfiles, sync')
    expect(turnedOff(b)).toBe(0)
    expect(turnedOff(testBoard({ features: FEATURES }))).toBe(1)
  })

  const openTab = (f: FeatureRow) => {
    localStorage.setItem(`patrol:feature:tab:${f.name}`, '"sidebar"')
    return render(
      <BoardFixture.Provider value={testBoard({ features: [f] })}>
        <FeaturePage name={f.name} transitions={[]} events={[]} ended={[]} />
      </BoardFixture.Provider>,
    )
  }

  it.each([
    [{ name: 'alpha', sidebar: 'shown' }, 'hide'],
    [{ name: 'beta', sidebar: 'hidden' }, 'show'],
    [{ name: 'gamma', sidebar: 'hidden', off_by: 'gamma' }, 'show'],
    [{ name: 'delta', sidebar: 'shown', off_by: 'base' }, 'hide'],
  ])('posts the block switch on the Sidebar tab of %o', async (over, state) => {
    openTab(row(over))
    await act(async () => {
      fireEvent.click(screen.getByRole('switch', { name: `Show the ${over.name} block` }))
    })
    expect(runMock).toHaveBeenLastCalledWith('feature', { state, name: over.name })
  })

  it('has no block switch for a feature with nothing in the sidebar', () => {
    openTab(FEATURES[1])
    expect(screen.queryByRole('switch', { name: /block/i })).toBeNull()
  })

  it('words an off feature apart from a failure', () => {
    expect(featureWord(FEATURES[3], [])).toBe('turned off')
    expect(holderOf(FEATURES[4], [])).toBe('you turned off dotfiles')
    expect(handWhy(testBoard({ features: FEATURES }), 'sync')).toContain('turned off by you')
    expect(patrolLines(testBoard({ features: FEATURES }))).toContain('Turned off: dotfiles, sync')
    expect(patrolLines(testBoard({ features: FEATURES })).some(l => l.startsWith('Off:'))).toBe(false)
  })
})
