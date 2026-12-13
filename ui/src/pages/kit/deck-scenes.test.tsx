import { render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { GROUPS, Kit } from '../../features/page'
import { setTeam } from '../../lib/roster'
import { item, kitMocks } from './pages-test-kit'

kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Deck scenes', () => {
  const FACT = '2 runs today'
  const open = (name: string) => {
    const slug = GROUPS.find(g => g.names().some(i => i.name === name))?.slug ?? ''
    history.replaceState(null, '', '/?fixture=default#/ui-kit/components/' + slug)
    return render(<Kit section="components" slug={slug} />).container
  }

  it('draws a deck line and the tip label in the LeaderHero away and off scenes', () => {
    const hero = item(open('LeaderHero'), 'LeaderHero')?.textContent ?? ''
    expect(hero).toContain('idle, a deck')
    expect(hero).toContain('tip · A groomed issue')
    expect(hero).toContain(FACT)
  })

  it('draws the first role of the roster in MemberPage idle, away and off, each with a deck line', () => {
    const steward = { role: 'steward', kind: 'steward', title: 'Steward', what: '' }
    setTeam([{ id: 'd', title: 'D', what: '', members: [steward] }])
    const page = item(open('MemberPage'), 'MemberPage')
    const text = (scene: string) => {
      const caption = [...(page?.querySelectorAll('span') ?? [])].find(
        e => e.textContent === `steward · ${scene}, a deck`,
      )
      return caption?.parentElement?.textContent ?? ''
    }
    expect(text('idle')).toContain(FACT)
    expect(text('away')).toContain('tip · A groomed issue')
    expect(text('off')).toContain('A groomed issue')
    expect(text('off')).toContain('tip')
  })
})
