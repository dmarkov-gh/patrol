import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { HEALTH_STOP } from './desk-list'
import { useDesk } from './use-desk'
import { useDeskHints } from './use-desk-hints'

import type { DeskItem } from './desk-shell'

beforeEach(() => localStorage.clear())
afterEach(cleanup)

const NOOP = () => {}
const VIEWS = ['open'] as const
const rows: DeskItem[] = [
  { key: 'note:N1', kind: 'note', of: 'N1', ref: 'N1', title: 'N1', state: '', tone: 'idle', yours: false },
]
const idle = { armed: false, press: NOOP, disarm: NOOP }

function useHinted(armed: boolean, banterOn = false) {
  const desk = useDesk({
    prefix: 'desk:notes:',
    keys: true,
    views: VIEWS,
    q: '',
    setQ: NOOP,
    rowsOf: () => ({ mode: 'open', rows }),
  })
  const hints = useDeskHints({
    desk,
    keys: true,
    q: '',
    tabbed: true,
    drawn: 'now',
    cmds: { main: [], labels: ['Read'], stops: [] },
    ownHints: [],
    spot: {},
    main: { label: 'Read', confirm: 'Read it?' },
    can: { ok: true },
    rowCan: { ok: true },
    mainArm: { ...idle, armed },
    rowArm: idle,
    haltArm: idle,
    rowItems: [],
    ownWide: false,
    inField: false,
    waiting: armed,
    healthOn: false,
    banterOn,
    walk: null,
    enter: NOOP,
    enterRow: NOOP,
    clickStop: NOOP,
    toMain: NOOP,
    openRow: NOOP,
    listMenu: NOOP,
    toggleWide: NOOP,
    runHalt: NOOP,
    back: NOOP,
    move: NOOP,
    toBanter: NOOP,
    openFind: NOOP,
    openKeys: NOOP,
  })
  return { desk, ...hints }
}

it('names an armed key’s second press where a picked row names what Enter does', () => {
  const { result, rerender } = renderHook(useHinted, { initialProps: false })
  const labels = () => Object.fromEntries(result.current.walkedKeys.map(h => [h.keys, h.label]))
  expect(labels()).toMatchObject({ '⏎': 'open', esc: 'blocks' })
  expect(result.current.again).toBeUndefined()
  act(() => result.current.desk.setSide('detail'))
  rerender(true)
  expect(labels()).toMatchObject({ '⏎': 'Read it?', esc: 'cancel' })
  expect(result.current.again).toBe('Press ⏎ again')
})

it('names open, not Banter’s write, for Enter on the Health stop', () => {
  const { result } = renderHook(() => useHinted(false, true))
  act(() => result.current.desk.jumpTo(HEALTH_STOP))
  expect(result.current.walkedKeys.find(h => h.keys === '⏎')?.label).toBe('open')
})
