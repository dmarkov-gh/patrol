import { render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { names, registerKitPageHooks, testBoard } from '../../sdk/testing'
import { CONTROL_SECTIONS, KEYFRAMES, ROW_ITEMS, SURFACES, TONES, TYPES } from './catalog'
import { Kit } from './kit'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return {
    ...real,
    useBoard: board,
    useLoadedBoard: board,
    useBoardKey: <T,>(f: (b: ReturnType<typeof board>) => T) => f(board()),
    useSteward: () => board().steward,
  }
})

registerKitPageHooks()

describe('Kit page groups', () => {
  it.each([
    ['foundations', 'colours', ['Surfaces and text8', 'Tones8'], [...SURFACES, ...TONES].map(i => i.name)],
    ['foundations', 'type', ['Text styles' + TYPES.length], TYPES.map(i => i.name)],
    ['foundations', 'motion', ['Keyframes' + KEYFRAMES.length], KEYFRAMES.map(i => i.name)],
    ...['actions', 'hints'].map((id): [string, string, string[], string[]] => [
      'components',
      'controls-' + id,
      CONTROL_SECTIONS.filter(s => s.id === id).map(s => s.title + s.items.length),
      CONTROL_SECTIONS.filter(s => s.id === id).flatMap(s => s.items.map(i => i.name)),
    ]),
    ['components', 'rows', ['Row components' + ROW_ITEMS.length], ROW_ITEMS.map(i => i.name)],
  ])('shows the %s/%s group in its own sections, each item named', (section, slug, heads, expected) => {
    const { container } = render(<Kit section={section} slug={slug} />)
    const sections = [...container.querySelectorAll('h2')]
      .filter(h => !h.closest('[data-kit-item]'))
      .map(h => h.textContent?.trim())
    expect(sections).toEqual(heads)
    expect(names(container)).toEqual(expected)
  })
})
