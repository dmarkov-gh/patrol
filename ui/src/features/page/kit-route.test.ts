import { describe, expect, it } from 'vitest'

import { GROUPS, SPLIT_PAGES } from './catalog'
import { GROUP_PATHS, SPLIT_ITEMS } from './kit-route'

describe('the kit routes of the app shell', () => {
  it('list the groups of the catalog in order', () => {
    expect(GROUP_PATHS).toEqual(GROUPS.map(g => [g.section, g.slug]))
  })

  it('list the item names of each split group page', () => {
    const want = Object.fromEntries(
      SPLIT_PAGES.map(s => [s.slug, s.pages.map(p => [p.id, p.names().map(n => n.name)])]),
    )
    expect(SPLIT_ITEMS).toEqual(want)
  })
})
