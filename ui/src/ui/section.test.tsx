import { act, fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'

import { resetFolds, setFold } from '../lib/fold'
import { Section } from './section'

const view = () => (
  <Section id="s" title="Block">
    <p>body</p>
  </Section>
)

describe('Section', () => {
  beforeEach(() => resetFolds())

  it('starts collapsed, opens on a click and stores nothing', () => {
    const { unmount } = render(view())
    const head = screen.getByRole('button', { name: /Block/ })
    expect(head.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByText('body')).toBeNull()
    fireEvent.click(head)
    expect(screen.getByText('body')).toBeTruthy()
    unmount()
    act(() => resetFolds())
    render(view())
    expect(screen.queryByText('body')).toBeNull()
    expect(localStorage.length).toBe(0)
  })

  it('opens from setFold before render', () => {
    setFold('s', true)
    render(view())
    expect(screen.getByText('body')).toBeTruthy()
  })
})
