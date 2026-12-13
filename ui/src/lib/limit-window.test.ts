import { describe, expect, it } from 'vitest'

import { windowLabel, windowRank } from './limit-window'

describe('windowLabel', () => {
  it.each([
    ['five_hour', '5h'],
    ['seven_day', '7d'],
    ['seven_day_overage_included', 'Fable 7d'],
    ['seven_day_opus', 'Opus 7d'],
    ['seven_day_sonnet', 'Sonnet 7d'],
    ['seven_day_oauth_apps', 'Apps 7d'],
    ['seven_day_cowork', 'Cowork 7d'],
  ])('maps %s to %s', (name, label) => {
    expect(windowLabel(name)).toBe(label)
  })

  it('returns an unknown name as it comes', () => {
    expect(windowLabel('thirty_day')).toBe('thirty_day')
  })
})

describe('windowRank', () => {
  it('ranks Fable before Opus and unknown names last', () => {
    expect(windowRank('seven_day_overage_included')).toBeLessThan(windowRank('seven_day_opus'))
    expect(windowRank('seven_day_sonnet')).toBeLessThan(windowRank('thirty_day'))
    expect(windowRank('five_hour')).toBe(0)
  })
})
