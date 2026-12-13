import type { ReactNode } from 'react'

import { cleanup, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { GROUPS, Kit } from '../../features/page'
import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { CrittersGallery, TeamList } from '../team'
import { DIRECTORY } from './page-fixtures'
import { item, kitMocks, modeKitRows } from './pages-test-kit'

kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Patrol and Team blocks modes', () => {
  const open = (slug: string, query: string) => {
    history.replaceState(null, '', '/?' + query + '#/ui-kit/components/' + slug)
    return render(<Kit section="components" slug={slug} />).container
  }
  const fixed = (slug: string, fixture: string) => open(slug, 'fixture=' + fixture)
  const text = (c: HTMLElement, name: string) => item(c, name)?.textContent ?? ''
  modeKitRows(1, 2)

  it('draws ActivityView on the bodies page only', () => {
    const waiting = fixed('patrol-bodies', 'waiting')
    const view = item(waiting, 'ActivityView')
    expect(view?.textContent).toContain('Deliveries·1 stuck·3 open')
    expect(view?.textContent).toContain('Subscriptions·1 failed·2 open')
    expect(view?.textContent).toContain('Events')
    expect(view?.querySelector('[role="tablist"]')).toBeNull()
    const events = item(waiting, 'EventsPage')
    expect(events?.textContent).toContain('You check the lesson part first')
    expect(events?.textContent).toContain('git push origin')
    cleanup()
    expect(item(fixed('patrol-bodies', 'default'), 'ActivityView')?.textContent).toContain('3 open·2 in work')
    const names = (slug: string) => (GROUPS.find(g => g.slug === slug)?.names() ?? []).map(i => i.name)
    expect(names('leaders-issues')).not.toContain('Overview')
  })

  it('draws Critters as the list, the gallery and a role the roster lacks, and a feature’s crew', () => {
    const team = fixed('team', 'default')
    expect(text(team, 'Critters')).toContain('No such member')
    expect(text(team, 'Critters')).toContain('the gallery')
    expect(text(team, 'FeatureCrew')).toContain('Crew')
    expect(text(team, 'FeatureCrew')).toContain('leads its issues')
    expect(text(team, 'MemberPage')).toContain('No such member')
    expect(item(team, 'Face')?.textContent).toContain('×3')
  })

  it('draws a long member name whole in the team list and the gallery', () => {
    const drawn = (node: ReactNode) =>
      render(<BoardFixture.Provider value={testBoard()}>{node}</BoardFixture.Provider>).container.textContent ?? ''
    const list = drawn(<TeamList members={DIRECTORY} />)
    for (const word of ['in inbox', 'to look at', 'also area, step']) expect(list).toContain(word)
    expect(list).toContain('Reconciliation-worker-of-the-lesson-sandbox')
    cleanup()
    const gallery = drawn(<CrittersGallery members={DIRECTORY} />)
    expect(gallery).toContain('Reconciliation-worker-of-the-lesson-sandbox')
    expect(gallery).not.toContain('Matches lesson entries')
  })

  it('draws the helper tiles by the fixture', () => {
    const tiles = (fixture: string) => {
      cleanup()
      return item(fixed('crew', fixture), 'Helper tiles')
    }
    const empty = tiles('empty')
    expect(empty?.textContent?.split('Nobody is in the office.')).toHaveLength(4)
    expect(tiles('long')?.textContent).toContain(
      'Trace how the gate splits env -S arguments across the whole hook chain',
    )
    const failing = tiles('failing')
    expect(failing?.querySelector('[aria-label="context 96%"]')).not.toBeNull()
    expect(failing?.textContent).toContain('saving its card')
    expect(tiles('waiting')?.textContent).toContain('waits for you')
    for (const mode of ['pets', 'list', 'mini']) expect(tiles('default')?.textContent).toContain(mode)
  })
})
