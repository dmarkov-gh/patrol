import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { TEST_NICKS, testBoard } from '../fixtures/test-board'
import { Palette } from './palette'

import type { Board } from '../lib/types'

const LINK = { connected: true, stale: false }

function open(b: Board = testBoard()) {
  render(<Palette open setOpen={() => {}} b={b} link={LINK} />)
}

afterEach(cleanup)

describe('Palette Go group', () => {
  it('lists Patrol and the three leaders, each with an icon, and no Workspaces', () => {
    open()
    const group = document.querySelector('[cmdk-group]')
    const items = [...(group?.querySelectorAll('[cmdk-item]') ?? [])]
    expect(items.map(i => i.textContent)).toEqual(['Patrol', 'Issues', 'Tasks', 'Reviews'])
    expect(items.every(i => i.querySelector('svg'))).toBe(true)
    const headings = [...document.querySelectorAll('[cmdk-group-heading]')].map(h => h.textContent)
    expect(headings).not.toContain('Workspaces')
    expect(document.body.textContent).not.toContain('Workspaces')
  })

  it('keeps a leader findable by its nick', () => {
    open()
    fireEvent.change(screen.getByRole('combobox'), { target: { value: TEST_NICKS.steward } })
    const items = [...document.querySelectorAll('[cmdk-item]')]
    const issues = items.find(i => i.textContent === 'Issues')
    expect(issues?.getAttribute('data-value')?.toLowerCase()).toContain(TEST_NICKS.steward.toLowerCase())
  })

  it('jumps to a feature while a query is typed, with an icon, and lists none otherwise', () => {
    open(
      testBoard({
        features: [
          { name: 'tasks', live: true, ready: true },
          { name: 'reviews', live: true, ready: true },
        ],
      }),
    )
    const feature = () =>
      [...document.querySelectorAll('[cmdk-item]')].filter(i => i.getAttribute('data-value')?.startsWith('go feature '))
    expect(feature()).toHaveLength(0)
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'feature' } })
    const items = feature()
    expect(items.map(i => i.textContent)).toEqual(['tasks', 'reviews'])
    expect(items.every(i => i.querySelector('svg'))).toBe(true)
  })

  it('opens the Settings page, by the word config too, and lists no theme toggle', () => {
    open()
    expect(document.body.textContent).not.toContain('Theme')
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'config' } })
    fireEvent.click(screen.getByRole('option', { name: 'Settings' }))
    expect(window.location.hash).toBe('#/patrol/feature/app/settings')
  })

  it('opens the feature page on select', () => {
    open(testBoard({ features: [{ name: 'tasks', live: true, ready: true }] }))
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'go feature tasks' } })
    fireEvent.click(screen.getByRole('option', { name: 'tasks' }))
    expect(window.location.hash).toBe('#/patrol/feature/tasks')
  })
})
