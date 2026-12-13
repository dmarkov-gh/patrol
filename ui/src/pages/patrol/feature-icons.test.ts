import { Blocks, Bot, HardHat, Ship } from 'lucide-react'
import { describe, expect, it } from 'vitest'

import { NAV, navIcon, type NavItem } from '../../app/nav'
import { testBoard } from '../../fixtures/test-board'
import { featureIcon } from './feature-map'

import type { Icon } from '../../api/icon'
import type { FeatureRow } from '../../api/web'

describe('feature icons', () => {
  it('falls back to Blocks for an unknown or missing name', () => {
    expect(featureIcon({ icon: 'NoSuchIcon' })).toBe(Blocks)
    expect(featureIcon({ icon: 'toString' })).toBe(Blocks)
    expect(featureIcon({})).toBe(Blocks)
    expect(featureIcon()).toBe(Blocks)
  })
})

describe('navIcon', () => {
  const feature = (name: string, icon: Icon): FeatureRow => ({ name, route: name, icon, live: true, ready: true })
  const board = testBoard({ features: [feature('issues', 'HardHat'), feature('tasks', 'Ship')] })
  const item = (id: string): NavItem => {
    const n = NAV.find(x => x.id === id)
    if (!n) throw new Error('no nav item ' + id)
    return n
  }

  it('keeps the robot for patrol', () => {
    expect(navIcon(item('patrol'), board)).toBe(Bot)
  })

  it('draws the icon of the feature whose route the item is', () => {
    expect(navIcon(item('issues'), board)).toBe(HardHat)
    expect(navIcon(item('tasks'), board)).toBe(Ship)
  })

  it('draws Blocks before the board loads', () => {
    expect(navIcon(item('reviews'), null)).toBe(Blocks)
  })
})
