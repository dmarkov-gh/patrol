import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { HEAD_SIZE } from '../scene/critter'
import { MoveBlock } from './move-block'

afterEach(cleanup)

describe('MoveBlock', () => {
  it('draws the head of its critter at the message size, not the whole body', () => {
    const { container } = render(
      <MoveBlock critter={{ kind: 'steward', name: 'steward' }} nick="Name" head="asks you" />,
    )
    const svg = container.querySelector('svg')
    expect(svg?.getAttribute('viewBox')).toBe('10 -4 44 44')
    expect(svg?.getAttribute('width')).toBe(String(HEAD_SIZE))
  })

  it('draws the note after the age', () => {
    const { container } = render(
      <MoveBlock critter={{ kind: 'steward', name: 'steward' }} nick="Name" head="asks you" at={1} note="why" />,
    )
    expect(container.textContent).toMatch(/asks you·.+·why/)
  })
})
