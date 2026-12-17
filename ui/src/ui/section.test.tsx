import { act, fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'

import { resetFolds, setFold } from '../lib/fold'
import { PanelContext } from '../lib/panel'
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

  it('starts expanded in a wide tab and closes on a click', () => {
    render(<PanelContext.Provider value={false}>{view()}</PanelContext.Provider>)
    expect(screen.getByText('body')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /Block/ }))
    expect(screen.queryByText('body')).toBeNull()
  })

  it('opens from setFold before render', () => {
    setFold('s', true)
    render(view())
    expect(screen.getByText('body')).toBeTruthy()
  })
})
