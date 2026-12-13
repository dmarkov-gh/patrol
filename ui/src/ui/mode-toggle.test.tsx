import type { ReactNode } from 'react'

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Actions } from './menu'
import { modeActs } from './mode-toggle'

afterEach(cleanup)

type Mode = 'list' | 'gallery'

const OPTIONS: [Mode, ReactNode, string][] = [
  ['list', <span key="l" />, 'List'],
  ['gallery', <span key="g" />, 'Gallery'],
]

describe('modeActs', () => {
  it('gives one act per mode, the current one checked', () => {
    const acts = modeActs<Mode>('gallery', () => {}, OPTIONS)
    expect(acts.map(a => [a.label, a.checked, a.radio])).toEqual([
      ['List', false, true],
      ['Gallery', true, true],
    ])
  })

  it('switches mode from the button and from the row', () => {
    const onChange = vi.fn()
    render(<Actions acts={modeActs<Mode>('list', onChange, OPTIONS)} always />)
    fireEvent.click(screen.getByRole('button', { name: 'Gallery' }))
    expect(onChange).toHaveBeenLastCalledWith('gallery')
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(screen.getByRole('menuitemradio', { name: 'List' }))
    expect(onChange).toHaveBeenLastCalledWith('list')
  })

  it('marks the current mode pressed on its button', () => {
    render(<Actions acts={modeActs<Mode>('list', () => {}, OPTIONS)} />)
    expect(screen.getByRole('button', { name: 'List' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('button', { name: 'Gallery' }).getAttribute('aria-pressed')).toBe('false')
  })
})
