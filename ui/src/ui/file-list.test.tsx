import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { FileList } from './file-list'

afterEach(cleanup)

describe('FileList captions', () => {
  it('shows the caption under an image that has one, and none under the rest', () => {
    const { container } = render(
      <FileList
        items={[
          { kind: 'image', url: '/a.png', name: 'Before · page.png', caption: 'Before' },
          { kind: 'image', url: '/b.png', name: 'designer · b.png' },
          { kind: 'doc', url: '/c.md', name: 'c.md' },
        ]}
        onView={() => {}}
      />,
    )
    expect(screen.getAllByText('Before')).toHaveLength(1)
    expect(container.querySelectorAll('figcaption')).toHaveLength(1)
    expect(container.querySelectorAll('img')).toHaveLength(2)
    expect(screen.getByText('c.md')).toBeTruthy()
  })
})
