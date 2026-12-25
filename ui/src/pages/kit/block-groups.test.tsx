import { describe, expect, it } from 'vitest'

import { GROUPS } from '../../features/page'

describe('Page block groups', () => {
  it('keeps the team blocks in their group and the hero states drawn only in the sidebar', () => {
    const names = (id: string) => (GROUPS.find(g => g.id === id)?.names() ?? []).map(i => i.name)
    expect(names('team')).toEqual(['Critters', 'Columns', 'FeatureCrew', 'MemberPage', 'Face'])
    expect(GROUPS.filter(g => g.sidebar).map(g => g.id)).toContain('hero-states')
  })
})
