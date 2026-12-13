import { fireEvent, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { DRY_DEMOS, at, dryTargets, registerKitPageHooks, shard, testBoard } from '../../sdk/testing'
import { KIT_ROUTE } from './catalog'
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

describe('Kit demos run dry', () => {
  it.each(shard(DRY_DEMOS, 1, 3))('lets every $slug demo be clicked with no request going out and no page left', g => {
    const fetched = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('no network in the kit'))
    const hash = '#/' + KIT_ROUTE.join('/') + '/' + g.section + '/' + g.slug
    at('', hash)
    const { container } = render(<Kit {...g} />)
    const demos = [...container.querySelectorAll('[data-kit-dry]')]
    expect(demos.length).toBeGreaterThan(0)
    expect(container.querySelector('[data-kit-dry] div[inert]')).toBeNull()
    for (const d of demos) dryTargets(d).forEach(x => fireEvent.click(x))
    expect(fetched).not.toHaveBeenCalled()
    expect(location.hash).toBe(hash)
    fetched.mockRestore()
  })
})
