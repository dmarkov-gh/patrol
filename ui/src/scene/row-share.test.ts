import { describe, expect, it } from 'vitest'

import { rowCap, shareRow } from './row-share'

type Row = Parameters<typeof shareRow>[0]

const patrol: Row = { room: 2000, cap: 6, work: 0, spots: 9, crew: 18 }
const tasks: Row = { room: 2000, cap: 6, work: 96, spots: 7, crew: 10 }

describe('rowCap', () => {
  it.each([
    [1280, 2],
    [1487, 2],
    [1488, 4],
    [1727, 4],
    [1728, 6],
  ])('at %i px is %i', (width, cap) => expect(rowCap(width)).toBe(cap))
})

describe('shareRow', () => {
  it.each<[string, Row, [chips: number, heads: number]]>([
    ['the cap of each at 1280', { ...patrol, cap: 2 }, [2, 2]],
    ['the cap of each at 1488', { ...patrol, cap: 4 }, [4, 4]],
    ['the cap of each at 1728', patrol, [6, 6]],
    ['the caps before the row is laid out', { ...tasks, room: 0 }, [6, 6]],
    ['no more than there is', { ...patrol, spots: 1, crew: 3 }, [1, 3]],
    ['fewer chips first', { ...patrol, room: 700 }, [3, 6]],
    ['the heads down to two after the chips', { ...patrol, room: 410 }, [2, 3]],
    ['all of both where no in-work chip stands', { ...tasks, cap: 2, work: 0, room: 450 }, [2, 2]],
    ['the in-work chip its width before them', { ...tasks, cap: 2, room: 450 }, [1, 2]],
    ['one head beside one chip', { ...tasks, cap: 2, room: 350 }, [1, 1]],
    ['the second chip of a wide window after the heads', { ...tasks, room: 400 }, [1, 2]],
    ['no chip where not one fits', { ...tasks, cap: 2, room: 240 }, [0, 0]],
    ['no room for an empty group', { ...tasks, spots: 0, crew: 0, room: 100 }, [0, 0]],
  ])('gives %s', (_, row, [chips, heads]) => expect(shareRow(row)).toEqual({ chips, heads }))
})
