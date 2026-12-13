import { Bot } from 'lucide-react'
import { describe, expect, it } from 'vitest'

import { featureZones, needsOfManifest, outsideZones } from '../../eslint-zones.js'
import { FEATURE_PAGES, INLINE_PAGES, NAV, PAGE_LABELS, buildRegistry } from './registry'

describe('registry', () => {
  it('derives NAV in order with leaders', () => {
    expect(NAV.map(n => [n.id, n.label, n.leader])).toEqual([
      ['patrol', 'Patrol', undefined],
      ['issues', 'Issues', 'steward'],
      ['tasks', 'Tasks', 'foreman'],
      ['reviews', 'Reviews', 'inspector'],
    ])
  })

  it('derives the page maps', () => {
    expect(FEATURE_PAGES).toEqual({
      config: 'app',
      settings: 'app',
      instructions: 'prompts',
      list: 'repositories',
      'ui-kit': 'page',
      disk: 'store',
      tables: 'store',
      garage: 'errors',
      deliveries: 'bus',
      subscriptions: 'bus',
      events: 'events',
      load: 'machine',
      tailnet: 'remote',
      lan: 'remote',
      desktop: 'remote',
      pocket: 'pocket',
    })
    expect(PAGE_LABELS).toEqual({
      config: 'Config',
      settings: 'Settings',
      instructions: 'Instructions',
      list: 'List',
      'ui-kit': 'UI kit',
      deliveries: 'Deliveries',
      subscriptions: 'Subscriptions',
      events: 'Events',
      tables: 'Tables',
      load: 'Load',
      tailnet: 'Tailnet',
      lan: 'LAN',
      desktop: 'Desktop',
      pocket: 'Pocket',
    })
    expect([...INLINE_PAGES].sort()).toEqual(['desktop', 'disk', 'garage', 'lan', 'load', 'tables', 'tailnet'])
  })
})

describe('featureZones', () => {
  const zone = (zones: ReturnType<typeof featureZones>, name: string) =>
    zones.find(z => z.target === `./src/features/${name}`)

  it('lets a feature import the index.ts of each need', () => {
    const z = zone(featureZones({ bus: ['events'] }), 'bus')
    expect(z?.except).toEqual(['./sdk', './features/bus', './features/events/index.ts'])
  })

  it('allows only the sdk and its own dir without needs', () => {
    const zones = featureZones({})
    const z = zone(zones, 'kind')
    expect(z?.except).toEqual(['./sdk', './features/kind'])
    expect(z?.from).toBe('./src')
  })

  it('reads needs from the feature manifest', () => {
    const needs = needsOfManifest()
    expect(Object.keys(needs)).toContain('tasks')
    for (const list of Object.values(needs)) {
      expect(Array.isArray(list)).toBe(true)
      for (const n of list) expect(typeof n).toBe('string')
    }
    expect(needs.tasks).toContain('store')
    expect(needs.bus).toContain('events')
    expect(needs.page).toContain('cmux')
    expect(needs.pins).toContain('page')
  })
})

describe('outsideZones', () => {
  it('keeps every directory but the features away from all of a feature except its index.ts', () => {
    const [z] = outsideZones()
    expect(outsideZones()).toHaveLength(1)
    expect(z.from).toBe('./src/features')
    expect(z.target).toContain('./src/pages')
    expect(z.target).toContain('./src/app')
    expect(z.target).toContain('./src/sdk')
    expect(z.target).not.toContain('./src/features')
    expect(z.except).toContain('./tasks/index.ts')
    expect(z.except.every(e => e.endsWith('/index.ts'))).toBe(true)
  })

  it('has every feature an index.ts to enter by', () => {
    const [z] = outsideZones()
    const indexes = Object.keys(import.meta.glob('../features/*/index.ts'))
    for (const e of z.except) expect(indexes).toContain('../features' + e.slice(1))
  })

  it('finds no import into a feature past its index.ts in the code outside the features', () => {
    const files = import.meta.glob<string>(['../**/*.{ts,tsx}', '!../features/**'], {
      query: '?raw',
      import: 'default',
      eager: true,
    })
    const deep = /from '(?:\.\.\/)+features\/[a-z-]+\/[^']+'/
    const bad = Object.entries(files)
      .filter(([, src]) => deep.test(src))
      .map(([file]) => file)
    expect(Object.keys(files).length).toBeGreaterThan(100)
    expect(bad).toEqual([])
  })
})

describe('buildRegistry', () => {
  const ROW = { meta: 'm', icon: Bot }

  it('sorts nav, maps owners and labels only where declared', () => {
    const r = buildRegistry([
      { name: 'b', nav: { id: 'b', label: 'B', order: 2, ...ROW } },
      {
        name: 'a',
        nav: { id: 'a', label: 'A', order: 1, ...ROW },
        pages: [
          { id: 'x', inline: true },
          { id: 'y', label: 'Y', ...ROW },
        ],
      },
    ])
    expect(r.NAV.map(n => n.id)).toEqual(['a', 'b'])
    expect(r.FEATURE_PAGES).toEqual({ x: 'a', y: 'a' })
    expect(r.PAGE_LABELS).toEqual({ y: 'Y' })
    expect([...r.INLINE_PAGES]).toEqual(['x'])
    expect(r.PAGE_META).toEqual({ y: ROW })
  })

  it('throws on a duplicate page id or nav id', () => {
    expect(() =>
      buildRegistry([
        { name: 'a', pages: [{ id: 'x', inline: true }] },
        { name: 'b', pages: [{ id: 'x', inline: true }] },
      ]),
    ).toThrow('duplicate page id x')
    expect(() =>
      buildRegistry([
        { name: 'a', nav: { id: 'n', label: 'N', order: 1, ...ROW } },
        { name: 'b', nav: { id: 'n', label: 'N', order: 2, ...ROW } },
      ]),
    ).toThrow('duplicate nav id n')
  })
})
