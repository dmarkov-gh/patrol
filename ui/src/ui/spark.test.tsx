import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { Spark } from './spark'

describe('Spark', () => {
  it('breaks the line at a gap and draws a lone point as a dot', () => {
    const { container } = render(<Spark points={[1, 2, undefined, 3, undefined, 4, 5]} max={5} />)
    expect(container.querySelectorAll('polyline')).toHaveLength(2)
    expect(container.querySelectorAll('circle')).toHaveLength(1)
  })

  it('draws nothing for an empty series', () => {
    const { container } = render(<Spark points={[]} max={1} />)
    expect(container.querySelector('polyline, circle')).toBeNull()
  })
})
