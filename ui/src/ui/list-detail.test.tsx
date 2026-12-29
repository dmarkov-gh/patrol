import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { holdFocus } from '../app/focus-hold'
import { LayoutContext, PanelContext } from '../lib/route'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { deskLevelOf, DeskRecordRows } from './desk-keys'
import { ListDetail, PICKED, PickHint, useInListDetail, usePick, usePickHref, usePickRow } from './list-detail'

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
      <a data-list-row href={to}>
        link {id}
      </a>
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

function List({ ids = ['row-1', 'row-2', 'row-3'] }: { ids?: string[] }) {
  return (
    <LayoutContext.Provider value={{ kind: 'bridge' }}>
      <ListDetail detail={detail}>
        {ids.map(id => (
          <Row key={id} id={id} />
        ))}
      </ListDetail>
    </LayoutContext.Provider>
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
    expect(container.innerHTML).toContain('grid-cols-[34rem_minmax(0,1fr)]')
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
        <button type="button">outside</button>
      </>,
    )
    screen.getByRole('button', { name: 'outside' }).focus()
    expect(press('ArrowDown')).toBe(true)
    expect(location.hash).toBe('#/list#row-2')
    screen.getByRole('button', { name: 'act row-2' }).focus()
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

  it('moves the pick and focus with j/k, and marks the Esc that clears it as handled', () => {
    location.hash = '#/list#row-1'
    render(<List ids={['row-1', 'row-2']} />)
    const j = () => fireEvent.keyDown(document.body, { key: 'о', code: 'KeyJ' })
    j()
    expect(location.hash).toBe('#/list#row-2')
    expect(document.activeElement?.textContent).toBe('link row-2')
    // false: prevented, so the shell leaves the key alone at the end of the list too.
    expect(j()).toBe(false)
    expect(press('Escape')).toBe(false)
    expect(location.hash).toBe('#/list')
  })

  it('gives its arrows and Escape to a framed block', () => {
    location.hash = '#/list#row-1'
    render(<List />)
    const frame = screen.getByTestId('row-1').parentElement ?? document.body
    frame.tabIndex = -1
    frame.dataset.framed = ''
    frame.focus()
    expect([press('ArrowDown', frame), press('Escape', frame)]).toEqual([true, true])
    expect(location.hash).toBe('#/list#row-1')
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
})

describe('ListDetail in a desk', () => {
  function DeskRow({ id }: { id: string }) {
    const to = usePickHref(id, '#/record/' + id)
    return (
      <div {...usePickRow(id)} data-testid={id} tabIndex={-1}>
        <a data-list-row href={to}>
          link {id}
        </a>
      </div>
    )
  }

  const rowsApi = { set: () => {}, turn: () => {} }
  const inDesk = (ids = ['row-1', 'row-2', 'row-3']) => (
    <LayoutContext.Provider value={{ kind: 'bridge' }}>
      <DeskRecordRows value={rowsApi}>
        <ListDetail detail={detail} desk={{ wide: false }} route={['own', 'list']}>
          {ids.map(id => (
            <DeskRow key={id} id={id} />
          ))}
        </ListDetail>
      </DeskRecordRows>
    </LayoutContext.Provider>
  )
  const at = (id: string) => screen.getByTestId(id)

  it('writes a pick on its own route and leaves the arrows and Escape to the desk', async () => {
    render(inDesk())
    fireEvent.click(screen.getByRole('link', { name: 'link row-2' }))
    expect(location.hash).toBe('#/own/list#row-2')
    const record = await screen.findByText(/record row-2/)
    expect(screen.queryByText(/Esc clears/)).toBeNull()
    expect(document.activeElement?.contains(record)).toBe(true)
    expect([press('ArrowDown'), press('Escape')]).toEqual([true, true])
    expect(location.hash).toBe('#/own/list#row-2')
  })

  it('closes onto the picked row and drops the anchor', () => {
    location.hash = '#/own/list#row-3'
    const { container } = render(inDesk())
    act(() => deskLevelOf(container.querySelector('[data-desk-level]'))?.escape())
    expect(location.hash).toBe('#/own/list')
    expect(document.activeElement).toBe(at('row-3'))
  })

  it('hands the focus of a row that leaves to the one now at its place', () => {
    const { rerender } = render(inDesk())
    act(() => at('row-2').focus())
    rerender(inDesk(['row-1', 'row-3']))
    expect(document.activeElement).toBe(at('row-3'))
    rerender(inDesk(['row-1']))
    expect(document.activeElement).toBe(at('row-1'))
  })

  it.each([
    ['', () => () => {}],
    [', a box holding it', holdFocus],
  ])('keeps the focus for the rows of a list that was empty meanwhile%s, unless it went elsewhere', async (_, hold) => {
    const release = hold()
    const boxed = (ids: string[]) => <div data-desk-detail>{inDesk(ids)}</div>
    const settled = () => act(() => new Promise<unknown>(done => setTimeout(() => requestAnimationFrame(done))))
    const { container, rerender } = render(boxed(['row-1', 'row-2', 'row-3']))
    act(() => at('row-2').focus())
    rerender(boxed([]))
    await settled()
    expect(document.activeElement).toBe(hold === holdFocus ? container.firstChild : document.body)
    rerender(boxed(['row-7', 'row-8']))
    expect(document.activeElement).toBe(at('row-8'))
    rerender(boxed([]))
    const other = document.body.appendChild(document.createElement('button'))
    act(() => other.focus())
    act(() => other.blur())
    other.remove()
    rerender(boxed(['row-9']))
    expect(document.activeElement).toBe(document.body)
    release()
  })
})

describe('ListDetail in the update trail', () => {
  const noted = (name: string) => Number(updateTrail().split(`${name}×`)[1]?.split(',')[0] ?? 0)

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
