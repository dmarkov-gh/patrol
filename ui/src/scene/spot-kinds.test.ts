// @vitest-environment node
import { describe, expect, it } from 'vitest'

import { SET_MEMBERS, SPOT_KINDS, spotOf, spotSet, type SpotSet } from './spot-kinds'

const kinds = Object.entries(SPOT_KINDS)
const sets: SpotSet[] = ['patrol', 'leader', 'item']

describe('the spot registry', () => {
  it('lists registered kinds in every set, and puts every kind in a set', () => {
    expect(Object.keys(SET_MEMBERS).sort()).toEqual([...sets].sort())
    for (const set of sets) {
      expect(spotSet(set).length).toBeGreaterThan(0)
      for (const k of spotSet(set)) expect(SPOT_KINDS[k].sets).toContain(set)
    }
    for (const [, kind] of kinds) expect(kind.sets.length).toBeGreaterThan(0)
    expect(new Set(sets.flatMap(spotSet))).toEqual(new Set(kinds.map(([key]) => key)))
  })

  it('orders a set by weight, the heaviest first', () => {
    for (const set of sets) {
      const weights = spotSet(set).map(k => SPOT_KINDS[k].fit.weight)
      expect(weights).toEqual([...weights].sort((a, b) => b - a))
    }
    const leader = spotSet('leader')
    expect(leader.indexOf('next')).toBeLessThan(leader.indexOf('run'))
  })

  it('puts the Mac in every set as its lightest kind', () => {
    for (const set of sets) {
      expect(spotSet(set).at(-1)).toBe('mac')
      expect(SPOT_KINDS[spotSet(set).at(-2) ?? 'mac'].fit.weight).toBeGreaterThan(SPOT_KINDS.mac.fit.weight)
    }
  })

  it('sizes every kind within the 4×4 grid, min ≤ max ≤ alone', () => {
    for (const [, { fit }] of kinds) {
      const { min, max, alone } = fit
      for (const [c, r] of [min, max, ...(alone ? [alone] : [])]) {
        expect(c).toBeGreaterThanOrEqual(1)
        expect(r).toBeGreaterThanOrEqual(1)
        expect(c).toBeLessThanOrEqual(4)
        expect(r).toBeLessThanOrEqual(4)
      }
      expect(min[0]).toBeLessThanOrEqual(max[0])
      expect(min[1]).toBeLessThanOrEqual(max[1])
      if (alone) {
        expect(max[0]).toBeLessThanOrEqual(alone[0])
        expect(max[1]).toBeLessThanOrEqual(alone[1])
      }
    }
  })

  it('names what each kind shows and reads', () => {
    for (const [, kind] of kinds) {
      expect(kind.shows).not.toBe('')
      expect(kind.reads.length).toBeGreaterThan(0)
    }
  })

  it('registers power in the patrol set only', () => {
    expect(SPOT_KINDS.power).toMatchObject({
      sets: ['patrol'],
      reads: ['power'],
      fit: { min: [2, 1], max: [2, 2], alone: [4, 4], weight: 3 },
    })
    expect(spotSet('patrol')).toContain('power')
    expect(spotSet('leader')).not.toContain('power')
    expect(spotSet('item')).not.toContain('power')
  })

  it('builds a grid spot from a kind, with the scene free to override its label, icon and size', () => {
    const plain = spotOf('talk', null)
    expect(plain).toMatchObject({ key: 'talk', label: 'Talk', fit: SPOT_KINDS.talk.fit, icon: SPOT_KINDS.talk.icon })
    const over = spotOf('talk', null, { key: 'talk-x', label: 'Patrol', busy: true, fit: SPOT_KINDS.run.fit })
    expect(over).toMatchObject({ key: 'talk-x', label: 'Patrol', busy: true, fit: SPOT_KINDS.run.fit })
  })
})
