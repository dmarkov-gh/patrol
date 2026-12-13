import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { ListDetail, PICKED, PickHint, useInListDetail, usePick, usePickHref } from './list-detail'

beforeEach(() => {
  location.hash = '#/list'
})
afterEach(() => {
  cleanup()
  location.hash = ''
})

function Row({ id }: { id: string }) {
  const picked = usePick(id)
  const to = usePickHref(id, '#/record/' + id)
  return (
    <div data-pick={id} data-testid={id} className={picked ? PICKED : ''}>
      row {id}
      <a href={to}>link {id}</a>
      <button type="button">act {id}</button>
    </div>
  )
}

const detail = (a: string, gone: boolean) =>
  a.startsWith('row-') ? (
    <div>
      <PickHint />
      record {a}
      {gone && ' deleted'}
    </div>
  ) : undefined

function List({ ids = ['row-1', 'row-2', 'row-3'], panel = false }: { ids?: string[]; panel?: boolean }) {
  return (
    <PanelContext.Provider value={panel}>
      <ListDetail detail={detail}>
        {ids.map(id => (
          <Row key={id} id={id} />
        ))}
      </ListDetail>
    </PanelContext.Provider>
  )
}

const press = (key: string, target: Element = document.body) => fireEvent.keyDown(target, { key })

describe('ListDetail', () => {
  it('renders only its children in the panel, and a row click picks nothing', () => {
    function Probe() {
      return <span>{String(useInListDetail())}</span>
    }
    render(
      <PanelContext.Provider value>
        <ListDetail detail={detail}>
          <Row id="row-1" />
          <Probe />
        </ListDetail>
      </PanelContext.Provider>,
    )
    fireEvent.click(screen.getByTestId('row-1'))
    expect(location.hash).toBe('#/list')
    expect(screen.getByText('false')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'link row-1' }).getAttribute('href')).toBe('#/record/row-1')
  })

  it('pushes #route#anchor on a row click and draws the record in a 34rem right column', async () => {
    const { container } = render(<List />)
    expect(screen.queryByText(/record row-2/)).toBeNull()
    fireEvent.click(screen.getByTestId('row-2'))
    expect(location.hash).toBe('#/list#row-2')
    expect(await screen.findByText(/record row-2/)).toBeTruthy()
    expect(container.innerHTML).toContain('@5xl:grid-cols-[34rem_minmax(0,1fr)]')
  })

  it('marks the picked row and shows the hint in the record head', () => {
    location.hash = '#/list#row-3'
    render(<List />)
    expect(screen.getByTestId('row-3').className).toContain('shadow-')
    expect(screen.getByTestId('row-1').className).not.toContain('shadow-')
    expect(screen.getByText('↑↓ move · Esc clears')).toBeTruthy()
  })

  it('leaves a click on a link or a button inside a row alone', () => {
    render(<List />)
    fireEvent.click(screen.getByRole('button', { name: 'act row-1' }))
    expect(location.hash).toBe('#/list')
    expect(screen.getByRole('link', { name: 'link row-2' }).getAttribute('href')).toBe('#/list#row-2')
  })

  it('moves the pick with ↑/↓ in row order, clears it with Esc and ignores keys in an input', () => {
    location.hash = '#/list#row-2'
    render(
      <>
        <List />
        <input aria-label="field" />
      </>,
    )
    press('ArrowDown')
    expect(location.hash).toBe('#/list#row-3')
    press('ArrowDown')
    expect(location.hash).toBe('#/list#row-3')
    press('ArrowUp')
    press('ArrowUp')
    expect(location.hash).toBe('#/list#row-1')
    press('ArrowDown', screen.getByLabelText('field'))
    expect(location.hash).toBe('#/list#row-1')
    press('Escape')
    expect(location.hash).toBe('#/list')
    expect(screen.queryByText(/record row-1/)).toBeNull()
  })

  it('draws no column for an anchor the detail maps to nothing', () => {
    location.hash = '#/list#other-1'
    const { container } = render(<List />)
    expect(container.innerHTML).not.toContain('34rem')
  })

  it('tells the detail a picked row that left the list is gone, not one never drawn', () => {
    location.hash = '#/list#row-2'
    function Poll(): ReactNode {
      const [ids, setIds] = useState(['row-1', 'row-2'])
      return (
        <>
          <button type="button" onClick={() => setIds(['row-1'])}>
            drop
          </button>
          <List ids={ids} />
        </>
      )
    }
    render(<Poll />)
    expect(screen.queryByText(/deleted/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'drop' }))
    expect(screen.getByText(/record row-2 deleted/)).toBeTruthy()
    cleanup()
    location.hash = '#/list#row-9'
    render(<List />)
    expect(screen.getByText('record row-9')).toBeTruthy()
  })

  it('below 64rem picks nothing: no column, no accent, links fall back, clicks and keys leave the hash', () => {
    const original = globalThis.ResizeObserver
    class Narrow {
      constructor(private cb: (entries: { contentRect: { width: number } }[]) => void) {}
      observe() {
        this.cb([{ contentRect: { width: 800 } }])
      }
      unobserve() {}
      disconnect() {}
    }
    vi.stubGlobal('ResizeObserver', Narrow)
    try {
      location.hash = '#/list#row-2'
      function Probe() {
        return <span>{`in:${useInListDetail()}`}</span>
      }
      const { container } = render(
        <PanelContext.Provider value={false}>
          <ListDetail detail={detail}>
            <Row id="row-1" />
            <Row id="row-2" />
            <Probe />
          </ListDetail>
        </PanelContext.Provider>,
      )
      expect(screen.getByText('in:false')).toBeTruthy()
      expect(screen.getByTestId('row-2').className).not.toContain('shadow-')
      expect(container.innerHTML).not.toContain('34rem')
      expect(screen.getByRole('link', { name: 'link row-2' }).getAttribute('href')).toBe('#/record/row-2')
      fireEvent.click(screen.getByTestId('row-1'))
      press('ArrowUp')
      expect(location.hash).toBe('#/list#row-2')
    } finally {
      vi.stubGlobal('ResizeObserver', original)
    }
  })
})

describe('ListDetail in the update trail', () => {
  const noted = (name: string) => Number(updateTrail().split(`${name}×`)[1]?.split(',')[0] ?? 0)

  it('notes a split change only', () => {
    freezeTrailClock()
    const original = globalThis.ResizeObserver
    let fire: (width: number) => void = () => {}
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(cb: (entries: { contentRect: { width: number } }[]) => void) {
          fire = width => cb([{ contentRect: { width } }])
        }
        observe() {}
        disconnect() {}
      },
    )
    try {
      render(<List />)
      const before = noted('ListDetail.split')
      act(() => fire(4000))
      expect(noted('ListDetail.split')).toBe(before)
      act(() => fire(800))
      expect(noted('ListDetail.split')).toBe(before + 1)
    } finally {
      vi.stubGlobal('ResizeObserver', original)
    }
  })

  it('notes each row register and unregister', () => {
    freezeTrailClock()
    const before = noted('ListDetail.register')
    const r = render(<List ids={['row-1']} />)
    const mounted = noted('ListDetail.register')
    expect(mounted).toBeGreaterThan(before)
    r.unmount()
    expect(noted('ListDetail.register')).toBeGreaterThan(mounted)
  })
})
