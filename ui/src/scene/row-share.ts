import { createContext, useCallback, useLayoutEffect, useMemo, useState, type RefObject } from 'react'

import { useWindowWidth } from '../lib/panel'
import { noteUpdate } from '../lib/update-trail'

type Cap = 2 | 4 | 6

// How many spot chips and crew heads the folded hero's row draws.
export type Share = { chips: number; heads: number }

// `total` counts a part's items; `width` is that of the in-work chip, `slots` the chip slots in use, holes included.
type Part = { total: number; width?: number; slots?: number }
type PartName = keyof Share | 'work'
type Parts = Record<PartName, Part>

// The widths the row's parts are drawn at, in px.
const CHIP_W = 96
const HEAD_W = 28
const ITEM_GAP = 6
const MORE_W = 36
const MORE_ICON_W = 56
const PART_GAP = 12
const DIVIDER_W = 1

// The most items of the spots and of the crew by the window's width.
export function rowCap(width: number): Cap {
  if (width >= 1728) return 6
  return width >= 1488 ? 4 : 2
}

const leastChips = (cap: Cap) => (cap === 6 ? 2 : 1)

function groupWidth(shown: number, total: number, item: number) {
  if (!total) return 0
  if (!shown) return MORE_ICON_W
  return shown * (item + ITEM_GAP) - ITEM_GAP + (shown < total ? ITEM_GAP + MORE_W : 0)
}

type Row = {
  room: number // 0 before the row is laid out
  cap: Cap
  work: number // the in-work chip's width, 0 without one
  spots: number
  crew: number
}

function widthOf({ work, spots, crew }: Row, s: Share) {
  const chips = groupWidth(s.chips, spots, CHIP_W)
  const heads = groupWidth(s.heads, crew, HEAD_W)
  const parts = [work, chips, heads].filter(w => w > 0)
  const divider = chips && heads ? DIVIDER_W + PART_GAP : 0
  return parts.reduce((sum, w) => sum + w, 0) + Math.max(0, parts.length - 1) * PART_GAP + divider
}

// The first level the room holds, from the least chips and two heads down to the bare counts, then filled with heads
// and after them with chips.
export function shareRow(row: Row): Share {
  const { room, cap, spots, crew } = row
  const most: Share = { chips: Math.min(cap, spots), heads: Math.min(cap, crew) }
  if (!room) return most
  const fits = (s: Share) => widthOf(row, s) <= room
  const least = leastChips(cap)
  const levels: [chips: number, heads: number][] = [
    [least, 2],
    [least, 1],
    [least, 0],
    [1, 0],
    [0, 0],
  ]
  const share = levels
    .map(([c, h]): Share => ({ chips: Math.min(c, most.chips), heads: Math.min(h, most.heads) }))
    .find(fits) ?? { chips: 0, heads: 0 }
  for (const part of ['heads', 'chips'] as const)
    for (let n = most[part]; n > share[part]; n--)
      if (fits({ ...share, [part]: n })) {
        share[part] = n
        break
      }
  return share
}

// The room of a row's least: the in-work chip, one spot chip, two heads and both `+N`.
const leastWidth = (work: number, spots: number, crew: number) =>
  widthOf({ room: 0, cap: 2, work, spots, crew }, { chips: Math.min(1, spots), heads: Math.min(2, crew) })

type Shared = { share: Share; report: (part: PartName, of: Part) => void; least: number }

// Set by a folded hero: what each part of its row draws, and how a part tells what it has.
export const RowShare = createContext<Shared | undefined>(undefined)

const NONE: Part = { total: 0 }

const samePart = (a: Part, b: Part) => a.total === b.total && a.slots === b.slots && a.width === b.width

// `fixed` is a part of the row drawn whole, which leaves the others the rest of the room.
export function useRowShare(tail: RefObject<HTMLElement | null>, fixed: HTMLElement | null): Shared {
  const cap = rowCap(useWindowWidth())
  const [parts, setParts] = useState<Parts>({ work: NONE, chips: NONE, heads: NONE })
  const [room, setRoom] = useState(0)
  const [taken, setTaken] = useState(0)
  const report = useCallback((part: PartName, of: Part) => {
    setParts(was => (samePart(was[part], of) ? was : { ...was, [part]: of }))
  }, [])
  useLayoutEffect(() => {
    const el = tail.current
    if (!el) return
    const measure = () => {
      const own = fixed ? fixed.offsetWidth + PART_GAP : 0
      setTaken(own)
      setRoom(el.clientWidth && Math.max(1, el.clientWidth - own))
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    if (fixed) ro.observe(fixed)
    return () => ro.disconnect()
  }, [tail, fixed])
  const spots = Math.max(parts.chips.total, parts.chips.slots ?? 0)
  const crew = parts.heads.total
  const work = parts.work.width ?? 0
  const { chips, heads } = shareRow({ room, cap, work, spots, crew })
  useLayoutEffect(() => noteUpdate('RowShare'), [chips, heads])
  const least = leastWidth(work, spots, crew) + taken
  return useMemo(() => ({ share: { chips, heads }, report, least }), [chips, heads, report, least])
}
