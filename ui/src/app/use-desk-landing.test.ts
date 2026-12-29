import { act, cleanup, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, onTestFinished, vi } from 'vitest'

import { viewRows, type DeskItem, type DeskLanding } from './desk-shell'
import { useDesk } from './use-desk'
import { useDeskLanding } from './use-desk-landing'
import { WalkContext, type Walk } from './walk'
import { useAnchor } from '../lib/route'

beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const NOOP = () => {}
const VIEWS = ['open'] as const
const row = (ref: string): DeskItem => ({
  key: 'note:' + ref,
  kind: 'note',
  of: ref,
  ref,
  title: ref,
  state: '',
  tone: 'idle',
  yours: false,
})
const rows = [row('N1'), row('N2')]
const views = { open: viewRows([{ id: 'notes', title: 'Notes', rows }]) }

function useLanded(
  landOf: () => DeskLanding<'open'> | undefined,
  onLand: () => void,
  walk: Walk | null,
  foldWide?: () => void,
) {
  const desk = useDesk({
    prefix: 'desk:notes:',
    keys: true,
    views: VIEWS,
    q: '',
    setQ: NOOP,
    rowsOf: () => ({ mode: 'open', rows }),
  })
  useDeskLanding({
    desk: {
      ...desk,
      land: to => {
        onLand()
        desk.land(to)
      },
    },
    keys: true,
    anchor: useAnchor(),
    banterOn: false,
    q: '',
    setQ: NOOP,
    views,
    landOf,
    walk,
    waiting: false,
    added: 0,
    openAsk: () => false,
    setFinding: NOOP,
    closeHealth: NOOP,
    shutBanter: NOOP,
    setWidened: NOOP,
    foldWide,
  })
  return desk
}

const walkTo = (landing: Walk['landing']): Walk => ({
  on: true,
  n: 1,
  bar: false,
  landing,
  next: NOOP,
  prev: NOOP,
  leave: NOOP,
  toRoot: NOOP,
  seat: () => NOOP,
  press: NOOP,
})

it('lands the desk once on an anchor it knows and drops the anchor', () => {
  location.hash = '#/tasks#note-N2'
  const onLand = vi.fn()
  const to = { view: 'open' as const, key: 'note:N2', flash: 'note-N2' }
  const { result, rerender } = renderHook(() => useLanded(() => to, onLand, null))
  act(() => void vi.advanceTimersByTime(100))
  rerender()
  act(() => void vi.advanceTimersByTime(100))
  expect(onLand).toHaveBeenCalledOnce()
  expect(result.current.cur?.key).toBe('note:N2')
  expect(location.hash).toBe('#/tasks')
})

it('folds a widened record on a root landing and frames the list over the row the fold focuses', () => {
  const list = document.createElement('div')
  list.dataset.pageBlock = 'list'
  const line = list.appendChild(document.createElement('button'))
  document.body.append(list)
  onTestFinished(() => list.remove())
  const fold = vi.fn(() => void requestAnimationFrame(() => line.focus()))
  renderHook(() => useLanded(() => undefined, NOOP, walkTo({ seq: 1, root: true }), fold))
  act(() => void vi.advanceTimersByTime(100))
  expect(fold).toHaveBeenCalledOnce()
  expect([document.activeElement, list.hasAttribute('data-framed')]).toEqual([list, true])
})

it('keeps a focus held at mount', () => {
  const field = document.body.appendChild(document.createElement('input'))
  const line = document.body.appendChild(document.createElement('button'))
  line.dataset.deskRow = 'note:N1'
  onTestFinished(() => {
    field.remove()
    line.remove()
  })
  field.focus()
  renderHook(() => useLanded(() => undefined, NOOP, null))
  act(() => void vi.advanceTimersByTime(100))
  expect(document.activeElement).toBe(field)
})

it('says a walk’s stop has no row here', () => {
  const walk = walkTo({ seq: 1, of: 'N9', auto: false })
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(WalkContext.Provider, { value: walk }, children)
  const { result } = renderHook(() => useLanded(() => undefined, NOOP, walk), { wrapper })
  expect(result.current.say).toEqual({ text: 'No row for N9 here', tone: 'fail' })
})
