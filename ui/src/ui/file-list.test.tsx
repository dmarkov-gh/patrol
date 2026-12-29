import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { FileList } from './file-list'

import type { Attachment } from '../lib/types'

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

describe('FileList pairs', () => {
  it('groups pairs and opens each at its own index', () => {
    const shot = (caption: string, view: string, width: number): Attachment => ({
      kind: 'image',
      url: `/${caption}-${view}-${width}.png`,
      name: `${caption} ${view} ${width}`,
      caption,
      view,
      width,
      row: 1,
    })
    const views = ['issues', 'tasks', 'reviews', 'patrol']
    // The page's order: every left side, the others, then every right side.
    const items = [
      ...views.map(v => shot('Before', v, 390)),
      shot('Mockup', 'done-when-6', 390),
      shot('Before', 'issues', 1280),
      ...views.map(v => shot('After', v, 390)),
      shot('Result', 'done-when-6', 390),
    ]
    const { container } = render(<FileList items={items} link={k => '#/view/' + (k + 1)} onView={() => {}} />)
    const pairs = () =>
      [...container.querySelectorAll('[data-shot-pair]')].map(p =>
        [...p.querySelectorAll('a')].map(a => a.getAttribute('href')),
      )
    const four = [1, 2, 3, 4].map(n => ['#/view/' + n, '#/view/' + (n + 6)])
    expect(pairs()).toEqual(four)
    expect(container.querySelectorAll('a')).toHaveLength(9)
    fireEvent.click(screen.getByRole('button'))
    expect(pairs()).toEqual([...four, ['#/view/5', '#/view/11']])
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByText('Mockup').closest('[data-shot-pair]')).toBe(
      screen.getByText('Result').closest('[data-shot-pair]'),
    )
  })
})
