import { fireEvent, render, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { DRY_DEMOS, at, dryTargets, hero, registerKitPageHooks, shard, testBoard } from '../../sdk/testing'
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

// Last in the file: a clicked Cmd stays pending in its module, which the cases above would see.
describe('Kit demos run dry', () => {
  it('keeps the title tip of a demo button, out of any inert wrapper', () => {
    const { container } = render(<Kit {...hero('states')} />)
    const light = container.querySelector('[data-kit-item="Off"] button[title="Light switch"]')
    expect(light).not.toBeNull()
    expect(light?.closest('[inert]')).toBeNull()
  })

  it('draws the JobRuns states and the run Peek on fixtures with no read', async () => {
    const fetched = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('no network in the kit'))
    const { container } = render(<Kit section="components" slug="patrol-bodies" />)
    const item = container.querySelector<HTMLElement>('[data-kit-item="JobRuns"]')
    if (!item) throw new Error('no JobRuns section')
    const view = within(item)
    expect(await view.findByText('no runs yet')).toBeTruthy()
    expect(await view.findByText('read failed')).toBeTruthy()
    expect(await view.findByRole('button', { name: 'Show more 6' })).toBeTruthy()
    expect(view.getAllByRole('button', { name: 'History' }).length).toBeGreaterThan(0)
    expect(view.getAllByText('job_run 9').length).toBeGreaterThan(0)
    expect(view.getByText('exit 1: disk probe failed')).toBeTruthy()
    expect(fetched).not.toHaveBeenCalled()
    fetched.mockRestore()
  })

  it.each(shard(DRY_DEMOS, 0, 3))('lets every $slug demo be clicked with no request going out and no page left', g => {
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
