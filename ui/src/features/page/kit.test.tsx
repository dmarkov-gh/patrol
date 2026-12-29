// patrol:quick
import { describe, expect, it, vi } from 'vitest'

import { SPLIT_IDS, keyframeNames, registerKitPageHooks, testBoard, themeVar } from '../../sdk/testing'
import {
  CONTROL_SECTIONS,
  GROUPS,
  HERO_ITEMS,
  HERO_PAGES,
  KEYFRAMES,
  KIT_ITEMS,
  ROW_ITEMS,
  SECTIONS,
  SPLIT_PAGES,
  SURFACES,
  TONES,
} from './catalog'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return { ...real, useBoard: board, useLoadedBoard: board, useSteward: () => board().steward }
})

registerKitPageHooks()

describe('the catalogue', () => {
  it('names every keyframe of index.css', () => {
    expect(KEYFRAMES.map(k => k.name).sort()).toEqual(keyframeNames().sort())
  })

  it('has both values of every colour token', () => {
    for (const { name } of [...SURFACES, ...TONES]) {
      expect(themeVar('dark', name)).toMatch(/^#[0-9a-f]{3,6}$/)
      expect(themeVar('light', name)).toMatch(/^#[0-9a-f]{3,6}$/)
    }
    expect(themeVar('dark', 'bg')).toBe('#0c0c10')
    expect(themeVar('light', 'bg')).toBe('#f6f6f8')
  })

  it('covers every component export of ui/src/ui', async () => {
    // Lazy: an eager glob would load the modules before the mocks above.
    const files = import.meta.glob<Record<string, unknown>>(['../../ui/*.tsx', '!../../ui/*.test.tsx'])
    const listed = [...CONTROL_SECTIONS.flatMap(s => s.items), ...ROW_ITEMS, ...HERO_ITEMS]
    const covered = new Set(listed.flatMap(i => [...i.name.split(' · '), ...(i.covers ?? [])]))
    const missing: string[] = []
    for (const [file, load] of Object.entries(files)) {
      for (const [name, value] of Object.entries(await load())) {
        if (/^[A-Z]/.test(name) && typeof value === 'function' && !covered.has(name))
          missing.push(`${name} (${file.replace('../../', '')})`)
      }
    }
    expect(missing).toEqual([])
  })

  it('sorts its groups … Controls, Blocks, Leader, Task and Patrol blocks split into nested pages', () => {
    const of = (section: string) => GROUPS.filter(g => g.section === section).map(g => g.slug)
    expect(SECTIONS.map(([id]) => id)).toEqual(['foundations', 'components'])
    expect(of('foundations')).toEqual(['colours', 'type', 'motion'])
    expect(of('components')).toEqual([
      'controls-actions',
      'controls-hints',
      'marks',
      'rows',
      'blocks-containers',
      'blocks-documents',
      'leaders-shared',
      'leaders-issues',
      'leaders-foreman',
      'leaders-reviews',
      'task-scene',
      'task-parts',
      'task-lists',
      ...HERO_PAGES.map(([slug]) => 'hero-' + slug),
      'crew',
      'patrol-widgets',
      'patrol-bodies',
      'patrol-areas',
      'patrol-repos',
      'patrol-instructions-blocks',
      'patrol-pins',
      'team',
    ])
    const parent = (id: string) => GROUPS.find(g => g.id === id)?.parent
    expect(SPLIT_IDS.map(parent)).toEqual([
      'Controls',
      'Controls',
      'Blocks',
      'Blocks',
      ...Array<string>(6).fill('Patrol blocks'),
      'Leader blocks',
      'Leader blocks',
      'Leader blocks',
      'Leader blocks',
      'Task blocks',
      'Task blocks',
      'Task blocks',
    ])
    expect(SPLIT_PAGES.map(s => s.pages.map(p => p.title))).toEqual([
      ['Actions', 'Hints and inputs'],
      ['Containers', 'Documents'],
      ['Widgets', 'Bodies', 'Areas', 'Repos', 'Instructions blocks', 'Pins'],
      ['Shared', 'Issues', 'Tasks', 'Reviews'],
      ['Scene', 'Parts', 'Lists'],
    ])
    for (const s of SPLIT_PAGES) for (const p of s.pages) expect(p.names().length, p.id).toBeLessThanOrEqual(36)
    expect(GROUPS.find(g => g.id === 'team')?.names().length).toBeLessThanOrEqual(36)
    expect(HERO_PAGES.map(([, title]) => title)).toEqual(['States', 'Critter', 'Layout', 'Spots', 'Acts', 'Long text'])
    expect(GROUPS.filter(g => g.parent === 'Hero').map(g => g.title)).toEqual(HERO_PAGES.map(([, title]) => title))
  })

  it('counts its items for the designer’s link', () => {
    expect(GROUPS.find(g => g.id === 'motion')?.names()).toHaveLength(KEYFRAMES.length)
    expect(KIT_ITEMS).toBe(GROUPS.reduce((n, g) => n + g.names().length, 0))
  })

  it('places every hero item on one Hero page or Crew', () => {
    const placed = [...HERO_PAGES.flatMap(([, , names]) => names), 'Helper tiles']
    expect([...placed].sort()).toEqual(HERO_ITEMS.map(i => i.name).sort())
  })
})
