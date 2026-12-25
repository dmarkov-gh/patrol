import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { Hammer } from 'lucide-react'
import { afterEach, describe, expect, it } from 'vitest'

import { actMenu, Actions, type Act } from './menu'

afterEach(cleanup)

const stop: Act = { label: 'Stop', icon: <Hammer data-testid="icon" />, button: <button>Stop</button> }

const items = () => [...screen.getByRole('menu').children]

const rows = () => items().map(i => i.textContent)

const openMenu = () =>
  fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })

describe('Actions', () => {
  it('tells onOpenChange when ⋯ opens and closes', () => {
    const seen: boolean[] = []
    render(<Actions always acts={[{ label: 'Rest' }]} onOpenChange={o => seen.push(o)} />)
    openMenu()
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    expect(seen).toEqual([true, false])
  })

  it('lists each button act first in ⋯ with its icon and label', () => {
    render(<Actions acts={[{ label: 'Rest' }, stop]} />)
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()
    openMenu()
    expect(rows()).toEqual(['Stop', 'Rest'])
    expect(items()[0].querySelector('[data-testid="icon"]')).not.toBeNull()
  })

  it('keeps a button act past max in ⋯ only', () => {
    render(
      <Actions
        max={1}
        acts={[
          { label: 'One', button: <button>One</button> },
          { label: 'Two', button: <button>Two</button> },
        ]}
      />,
    )
    expect(screen.queryByRole('button', { name: 'Two' })).toBeNull()
    openMenu()
    expect(rows()).toEqual(['One', 'Two'])
  })

  it('draws no ⋯ for buttons alone, only the empty slot', () => {
    const { container } = render(<Actions acts={[stop]} />)
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(container.querySelector('[aria-hidden]')).not.toBeNull()
  })

  it('draws nothing past the buttons with spacer off', () => {
    const { container } = render(<Actions acts={[stop]} spacer={false} />)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(container.querySelector('[aria-hidden]')).toBeNull()
  })

  it('draws ⋯ for buttons alone when always', () => {
    render(<Actions acts={[stop]} always />)
    openMenu()
    expect(rows()).toEqual(['Stop'])
  })

  it('draws an empty spacer for no acts', () => {
    const { container } = render(<Actions acts={[false, undefined]} />)
    expect(screen.queryByRole('button')).toBeNull()
    expect(container.querySelector('[aria-hidden]')).not.toBeNull()
  })

  it('greys out a disabled act, its reason as the title', () => {
    render(<Actions acts={[{ label: 'Chat', disabled: 'Busy' }]} />)
    openMenu()
    expect(items()[0].getAttribute('title')).toBe('Busy')
    expect(items()[0].hasAttribute('data-disabled')).toBe(true)
  })

  it('keeps the menuitem role on a plain command row and the check roles on the others', () => {
    render(
      <Actions
        acts={[{ label: 'Rest' }, { label: 'Box', checked: true }, { label: 'One', checked: false, radio: true }]}
      />,
    )
    openMenu()
    expect(items().map(i => i.getAttribute('role'))).toEqual(['menuitem', 'menuitemcheckbox', 'menuitemradio'])
  })

  it('disarms a row when the highlight leaves it', () => {
    let sent = 0
    render(<Actions acts={[{ label: 'Drop', confirm: 'Drop?', onSelect: () => sent++ }, { label: 'Rest' }]} />)
    openMenu()
    const [drop, rest] = screen.getAllByRole('menuitem')
    const enter = () => fireEvent.keyDown(drop, { key: 'Enter' })
    act(() => drop.focus())
    enter()
    act(() => rest.focus())
    act(() => drop.focus())
    enter()
    expect(sent).toBe(0)
    enter()
    expect(sent).toBe(1)
  })

  it('renders only ⋯ for acts without a button', () => {
    render(<Actions acts={[{ label: 'Rest' }]} />)
    openMenu()
    expect(rows()).toEqual(['Rest'])
    expect(screen.getAllByRole('button')).toHaveLength(1)
  })

  it("draws an act's anchor beside ⋯ and lists the act in ⋯ without a button", () => {
    render(<Actions acts={[{ label: 'Rest', anchor: <i data-testid="anchor" /> }]} />)
    expect(screen.getByTestId('anchor')).toBeTruthy()
    expect(screen.getAllByRole('button')).toHaveLength(1)
    openMenu()
    expect(rows()).toEqual(['Rest'])
  })

  it('keeps a button with an id mounted when its label changes and another goes ahead of it', () => {
    const run = (label: string): Act => ({ id: 'run', label, button: <button type="button">{label}</button> })
    const { rerender } = render(<Actions acts={[run('Stop')]} />)
    const button = screen.getByRole('button', { name: 'Stop' })
    rerender(<Actions acts={[{ label: 'Rest', button: <i /> }, run('Start')]} />)
    expect(screen.getByRole('button', { name: 'Start' })).toBe(button)
  })
})

describe('actMenu', () => {
  it('drops a menu act that repeats a button act label', () => {
    expect(actMenu([{ label: 'Stop' }, stop, { label: 'Other' }, false]).map(i => i.label)).toEqual(['Stop', 'Other'])
  })

  it('keeps a menu act with the same label but another command', () => {
    const run: Act = { ...stop, cmd: 'item-stop', args: { item: 1 } }
    expect(actMenu([run, { label: 'Stop', cmd: 'issue-stop', args: { id: 1 } }]).map(i => i.cmd)).toEqual([
      'item-stop',
      'issue-stop',
    ])
  })
})
