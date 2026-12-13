import type { ReactElement } from 'react'

import { act, fireEvent, render, renderHook, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { outcomeTarget } from './outcome-toast'
import { useOutcomes } from './outcomes'

import type { ItemView, Outcome } from '../../sdk'

const state: { outcomes: Outcome[]; cards: ItemView[] } = vi.hoisted(() => ({ outcomes: [], cards: [] }))
vi.mock('../../sdk', async orig => ({
  ...(await orig<typeof import('../../sdk')>()),
  useBoard: () => ({ outcomes: state.outcomes, leaders: [{ cards: state.cards }] }),
  sentByMe: (id: string) => id.startsWith('mine-'),
}))
const toastError = vi.hoisted(() => vi.fn<(body: ReactElement, opts: { id: string; duration?: number }) => void>())
vi.mock('sonner', async orig => ({ ...(await orig<typeof import('sonner')>()), toast: { error: toastError } }))

const outcome = (over: Partial<Outcome>): Outcome => ({ id: 'mine-1', cmd: 'cleanup', ok: false, at: 1, ...over })
const card = (id: number, kind: ItemView['kind']): ItemView => ({
  id,
  kind,
  created: 1,
  updated: 1,
  category: 'friction',
  origin: 'user',
  title: 't',
  state: 'new',
  waiting: {},
  shape: { plan: false, review: '', rounds: 0, design: '', land: '' },
  files: [],
  attempt: 0,
})
const cards = [card(7, 'issue'), card(8, 'review')]
const mr = 'https://gitlab.example/g/pay/-/merge_requests/12'

const sent = () => {
  const call = toastError.mock.lastCall
  if (!call) throw new Error('no toast')
  return call
}

// jsdom reports 0 for both widths.
const overflow = (over: boolean) => {
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(over ? 300 : 100)
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(200)
}

beforeEach(() => {
  toastError.mockClear()
  state.cards = []
})

afterEach(() => vi.restoreAllMocks())

describe('useOutcomes', () => {
  it('toasts a failed outcome this tab sent once across frames', () => {
    state.outcomes = [outcome({ target: 'cleanup', error: 'disk full' })]
    const { rerender } = renderHook(() => useOutcomes())
    state.outcomes = [outcome({ target: 'cleanup', error: 'disk full' })]
    rerender()
    expect(toastError).toHaveBeenCalledTimes(1)
    const [body, opts] = sent()
    expect(opts.id).toBe('mine-1')
    expect(render(body).container.textContent).toBe('cleanupdisk full')
  })

  it('toasts nothing for another tab’s failure or an ok outcome', () => {
    state.outcomes = [outcome({ id: 'other-1', error: 'x' }), outcome({ id: 'mine-2', ok: true })]
    renderHook(() => useOutcomes())
    expect(toastError).not.toHaveBeenCalled()
  })

  it.each<[string, string, { label: string; href?: string } | null]>([
    ['start', 'DEMO-1', { label: 'DEMO-1', href: '#/task/DEMO-1' }],
    ['merge', mr, { label: 'pay!12', href: '#/patrol/record/mr/' + encodeURIComponent(mr) }],
    ['issue-delete', '3', { label: '#3', href: '#/issues/issue/3' }],
    ['item-start', '7', { label: '#7', href: '#/issues/issue/7' }],
    ['item-resume', '7', { label: '#7', href: '#/issues/issue/7' }],
    ['item-stop', 'DEMO-1', { label: 'DEMO-1', href: '#/task/DEMO-1' }],
    ['force', 'DEMO-1', { label: 'DEMO-1', href: '#/task/DEMO-1' }],
    ['item-start', '8', { label: '#8' }],
    ['ship', '7', { label: '#7' }],
    ['dismiss', 'keeper', { label: 'keeper' }],
    ['intake', 'intake', null],
    ['refresh', '', null],
  ])('names the target of %s %s and links an issue, a task and an MR', (cmd, target, want) => {
    expect(outcomeTarget(outcome({ cmd, target }), cards)).toEqual(want)
  })

  it('shows the linked target from the board’s cards in the toast', () => {
    state.cards = cards
    state.outcomes = [outcome({ cmd: 'item-start', target: '7' })]
    renderHook(() => useOutcomes())
    const { container } = render(sent()[0])
    expect(container.textContent).toBe('item-start failed #7')
    expect(screen.getByRole('link', { name: '#7' }).getAttribute('href')).toBe('#/issues/issue/7')
  })

  it('cuts a long error to one line and shows it whole on one click', () => {
    overflow(true)
    const error = 'boom\n'.repeat(50)
    state.outcomes = [outcome({ error })]
    renderHook(() => useOutcomes())
    const view = render(sent()[0])
    const line = () => view.container.querySelector('.truncate, .whitespace-pre-wrap')
    expect(line()?.className).toContain('truncate')

    const onWindow = vi.fn()
    addEventListener('click', onWindow)
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    expect(toastError).toHaveBeenCalledTimes(2)
    const [body, opts] = sent()
    expect(opts).toMatchObject({ id: 'mine-1', duration: Infinity })
    view.rerender(body)
    expect(line()?.className).toContain('whitespace-pre-wrap')
    expect(line()?.textContent).toBe(error)
    fireEvent.click(screen.getByText(/boom/))
    expect(onWindow).not.toHaveBeenCalled()
    removeEventListener('click', onWindow)

    fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
    view.rerender(sent()[0])
    expect(screen.getByRole('button', { name: 'Show all' })).toBeTruthy()
  })

  it('shows no Show all on an error that fits the line', () => {
    overflow(false)
    state.outcomes = [outcome({ error: 'disk full' })]
    renderHook(() => useOutcomes())
    const [body, opts] = sent()
    render(body)
    expect(screen.queryByRole('button')).toBeNull()
    expect(opts.duration).toBeUndefined()
  })

  it('measures the error line again on resize', () => {
    let resize = () => {}
    const original = globalThis.ResizeObserver
    onTestFinished(() => void vi.stubGlobal('ResizeObserver', original))
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(cb: () => void) {
          resize = cb
        }
        observe() {}
        disconnect() {}
      },
    )
    overflow(false)
    state.outcomes = [outcome({ error: 'disk full' })]
    renderHook(() => useOutcomes())
    render(sent()[0])
    expect(screen.queryByRole('button')).toBeNull()
    overflow(true)
    act(() => resize())
    expect(screen.getByRole('button', { name: 'Show all' })).toBeTruthy()
    overflow(false)
    act(() => resize())
    expect(screen.queryByRole('button')).toBeNull()
  })
})
