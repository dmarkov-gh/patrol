import { act, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { at, names, testBoard } from '../../sdk/testing'
import { GROUPS, itemId } from './catalog'
import { Kit, preloadKit } from './kit'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return { ...real, useBoard: board, useLoadedBoard: board, useSteward: () => board().steward }
})

beforeEach(() => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  localStorage.clear()
  Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: () => Promise.resolve() },
    configurable: true,
  })
})

describe('Kit lazy parts', () => {
  it('draws the header, toolbar and tree before a group’s parts load, then its items, and flashes the anchored item', async () => {
    const listed =
      GROUPS.find(g => g.id === 'leaders-shared')
        ?.names()
        .map(i => i.name) ?? []
    const anchor = itemId('leaders-shared', listed[0])
    at('', '#/ui-kit/components/leaders-shared#' + anchor)
    const page = <Kit section="components" slug="leaders-shared" />
    const { container, rerender } = render(page)
    expect(container.querySelector('[data-kit-toolbar]')).not.toBeNull()
    expect(screen.getByRole('navigation', { name: 'UI kit' })).not.toBeNull()
    expect(names(container)).toEqual([])
    // A sync act never retries a suspended render: the page's own retry is the rerender.
    await act(async () => {
      await preloadKit()
      rerender(page)
    })
    expect(names(container)).toEqual(listed)
    await waitFor(() => expect(container.querySelector('#' + anchor)?.hasAttribute('data-flash')).toBe(true))
  })
})
