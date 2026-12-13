import { describe, expect, it } from 'vitest'

import {
  chainOf,
  crossings,
  frames,
  ICON_GAP,
  layers,
  orderRows,
  placeChips,
  rootOf,
  routeTraces,
  schemeLinks,
  type Placed,
} from './feature-map'

import type { FeatureRow } from '../../api/web'

const f = (name: string, needs: string[] = [], ready = true): FeatureRow => ({ name, needs, live: true, ready })

const manifestFeatures = (): FeatureRow[] => [
  f('os'),
  f('net'),
  f('store', ['os']),
  f('claude', ['net']),
  f('deps', ['os']),
  f('events', ['store']),
  f('sessions', ['store', 'claude']),
  f('cmux', ['os', 'sessions']),
  f('jira', ['net']),
  f('gitlab', ['net']),
  f('roadmap', ['store', 'jira']),
  f('rollouts', ['gitlab', 'events']),
  f('agents', ['claude', 'events']),
  f('tasks', ['jira', 'sessions', 'events', 'store']),
  f('reviews', ['gitlab', 'sessions', 'events']),
  f('issues', ['tasks', 'agents']),
  f('worktrees', ['os', 'gitlab']),
  f('parts', ['tasks', 'worktrees', 'gitlab', 'sessions']),
  f('ships', ['parts', 'gitlab']),
  f('devkube', ['deps', 'parts']),
  f('instructions', ['store', 'agents']),
  f('areas', ['agents', 'events', 'store']),
  f('page', ['tasks', 'reviews', 'issues', 'parts', 'cmux']),
]

describe('schemeLinks', () => {
  it('drops an edge a longer path implies and keeps direct ones', () => {
    const links = schemeLinks([
      f('net'),
      f('work-net', ['net']),
      f('gitlab', ['work-net']),
      f('tasks', ['gitlab', 'work-net']),
    ])
    expect(links.map(l => l.from + '>' + l.to)).toEqual(['net>work-net', 'work-net>gitlab', 'gitlab>tasks'])
  })

  it('takes the tone of the source: net→work-net is not red while net is fine', () => {
    const [link] = schemeLinks([f('net'), f('work-net', ['net'], false)])
    expect(link.tone).toBeUndefined()
    expect(link.asleep).toBeUndefined()
  })

  it('is red for a held or down source, whatever the target', () => {
    const held = schemeLinks([f('net', [], false), f('work-net', ['net'])])[0]
    const down = schemeLinks([{ ...f('net', [], false), live: false }, f('work-net', ['net'])])[0]
    for (const link of [held, down]) {
      expect(link.tone).toBe('fail')
      expect(link.asleep).toBeUndefined()
    }
  })

  it('is idle and asleep for an asleep source, in the routed traces too', () => {
    const asleep = (name: string) => ({ ...f(name, [], false), asleep: true })
    const features = [asleep('a'), asleep('p'), f('p/x'), f('b', ['a'])]
    const links = schemeLinks(features)
    for (const l of links) expect(l).toMatchObject({ tone: 'idle', asleep: true })
    const traces = routeTraces(placeChips(layers(features), 600, links), links)
    expect(traces.map(t => t.from + '>' + t.to).sort()).toEqual(['a>b'])
    for (const t of traces) expect(t).toMatchObject({ tone: 'idle', asleep: true })
  })

  it('survives a cycle and ignores unknown needs', () => {
    const links = schemeLinks([f('a', ['b', 'ghost']), f('b', ['a'])])
    expect(links).toHaveLength(2)
  })
})

describe('chainOf', () => {
  const names = (links: { from: string; to: string }[]) => links.map(l => l.from + '>' + l.to).sort()

  it('walks needs and parent links both ways, never sideways', () => {
    const links = schemeLinks([
      f('os'),
      f('claude', ['os']),
      f('claude/a', ['claude']),
      f('claude/b', ['claude']),
      f('tasks', ['claude/a']),
      f('ships', ['tasks']),
      f('other', ['os']),
    ])
    const { up, down } = chainOf(links, 'claude/a')
    expect(names(up)).toEqual(['claude>claude/a', 'os>claude'])
    expect(names(down)).toEqual(['claude/a>tasks', 'tasks>ships'])
  })

  it('ends on a cycle', () => {
    const { up, down } = chainOf(schemeLinks([f('a', ['b']), f('b', ['a'])]), 'a')
    expect(names(up)).toEqual(['a>b', 'b>a'])
    expect(names(down)).toEqual(['a>b', 'b>a'])
  })
})

describe('orderRows', () => {
  const features = [f('p'), f('q'), f('x', ['q']), f('y', ['p'])]

  it('cuts the crossings of the input order', () => {
    const links = schemeLinks(features)
    const rows = layers(features)
    expect(crossings(rows, links)).toBe(1)
    expect(crossings(orderRows(rows, links), links)).toBe(0)
  })

  it('keeps every feature once', () => {
    const rows = orderRows(layers(features), schemeLinks(features))
    expect(
      rows
        .flat()
        .map(x => x.name)
        .sort(),
    ).toEqual(['p', 'q', 'x', 'y'])
  })
})

type Seg = { a: [number, number]; b: [number, number]; t: number }

const board = (features: FeatureRow[], width: number, icons = false) => {
  const links = schemeLinks(features)
  const placed = placeChips(orderRows(layers(features), links), width, links, { icons })
  const traces = routeTraces(placed, links)
  const segs: Seg[] = traces.flatMap((tr, t) => tr.points.slice(1).map((p, i) => ({ a: tr.points[i], b: p, t })))
  return { placed, traces, segs }
}

const inside = (s: Seg, p: Placed) => {
  const [x0, x1] = [Math.min(s.a[0], s.b[0]), Math.max(s.a[0], s.b[0])]
  const [y0, y1] = [Math.min(s.a[1], s.b[1]), Math.max(s.a[1], s.b[1])]
  return x1 > p.x && x0 < p.x + p.w && y1 > p.y && y0 < p.y + p.h
}

const spans = (features: FeatureRow[]) => [430, 1200].map(w => ({ w, ...board(features, w) }))

const crowd = (n: number) => [f('root'), ...Array.from({ length: n }, (_, i) => f('n' + i, ['root']))]
const dag = [f('a'), f('b', ['a']), f('c', ['b']), f('d', ['a', 'c']), f('e', ['a']), f('g', ['e', 'd'])]

describe.each([
  ['a 20-node row', crowd(20)],
  ['a DAG with a link over two rows', dag],
  ['the feature graph', manifestFeatures()],
])('chips and traces of %s', (_name, features) => {
  it('keeps chips inside the width and apart', () => {
    for (const { w, placed } of spans(features)) {
      expect(placed).toHaveLength(features.length)
      for (const p of placed) {
        expect(p.x).toBeGreaterThanOrEqual(0)
        expect(p.x + p.w).toBeLessThanOrEqual(w)
      }
      for (const [i, p] of placed.entries()) {
        for (const q of placed.slice(i + 1)) {
          const apart = p.x + p.w <= q.x || q.x + q.w <= p.x || p.y + p.h <= q.y || q.y + q.h <= p.y
          expect(apart).toBe(true)
        }
      }
    }
  })

  it('draws only orthogonal segments', () => {
    for (const { traces } of spans(features)) {
      for (const tr of traces) {
        tr.points.slice(1).forEach((p, i) => {
          expect(p[0] === tr.points[i][0] || p[1] === tr.points[i][1]).toBe(true)
        })
      }
    }
  })

  it('runs no trace through a chip or its label', () => {
    for (const { placed, segs } of spans(features)) {
      for (const s of segs) expect(placed.filter(p => inside(s, p)).map(p => p.name)).toEqual([])
    }
  })

  it('keeps horizontal runs 14px from the chips and corridors 14px outside them, inside the board', () => {
    for (const icons of [false, true]) {
      for (const w of [430, 1200]) {
        const { placed, segs } = board(features, w, icons)
        const left = Math.min(...placed.map(p => p.x))
        const right = Math.max(...placed.map(p => p.x + p.w))
        for (const s of segs) {
          if (s.a[1] === s.b[1]) {
            const [x0, x1] = [Math.min(s.a[0], s.b[0]), Math.max(s.a[0], s.b[0])]
            for (const p of placed) {
              if (x1 <= p.x || x0 >= p.x + p.w) continue
              const clear = Math.min(Math.abs(s.a[1] - p.y), Math.abs(s.a[1] - (p.y + p.h)))
              if (s.a[1] < p.y || s.a[1] > p.y + p.h) expect(clear).toBeGreaterThanOrEqual(14)
            }
          } else if (s.a[0] < left || s.a[0] > right) {
            expect(s.a[0] < left ? left - s.a[0] : s.a[0] - right).toBeGreaterThanOrEqual(14)
            expect(s.a[0]).toBeGreaterThanOrEqual(0)
            expect(s.a[0]).toBeLessThanOrEqual(w)
          }
        }
      }
    }
  })

  it('makes every gap between rows 28px whatever the links', () => {
    for (const icons of [false, true]) {
      for (const w of [430, 1200]) {
        const { placed } = board(features, w, icons)
        const rows = [...new Set(placed.map(p => p.row))].sort((a, b) => a - b)
        const bottom = (r: number) => Math.max(...placed.filter(p => p.row === r).map(p => p.y + p.h))
        const top = (r: number) => Math.min(...placed.filter(p => p.row === r).map(p => p.y))
        rows.slice(1).forEach((r, i) => expect(top(r) - bottom(rows[i])).toBe(28))
      }
    }
  })
})

describe('placeChips', () => {
  it('splits a 20-node row at 430px into sub-rows that fit the margins', () => {
    const { placed } = board(crowd(20), 430)
    const rowsOf = new Map<number, Placed[]>()
    for (const p of placed.filter(x => x.name !== 'root')) rowsOf.set(p.row, [...(rowsOf.get(p.row) ?? []), p])
    expect(rowsOf.size).toBe(5)
    for (const row of rowsOf.values()) {
      expect(row).toHaveLength(4)
      expect(Math.min(...row.map(p => p.x))).toBeGreaterThanOrEqual(32)
      expect(Math.max(...row.map(p => p.x + p.w))).toBeLessThanOrEqual(430 - 32)
    }
  })

  it('makes chips wider on a wide board and keeps a row whole', () => {
    expect(board(crowd(8), 430).placed[1].w).toBe(76)
    const wide = board(crowd(8), 1200).placed
    expect(wide[1].w).toBe(96)
    expect(new Set(wide.slice(1).map(p => p.row)).size).toBe(1)
  })

  it('in icon mode puts at most 4 chips in a row, apart by ICON_GAP', () => {
    const features = crowd(20)
    const links = schemeLinks(features)
    for (const width of [430, 1200]) {
      const placed = placeChips(orderRows(layers(features), links), width, links, { icons: true })
      const rows = new Map<number, Placed[]>()
      for (const p of placed) rows.set(p.row, [...(rows.get(p.row) ?? []), p])
      for (const row of rows.values()) {
        expect(row.length).toBeLessThanOrEqual(4)
        const xs = row.toSorted((a, b) => a.x - b.x)
        xs.slice(1).forEach((p, i) => expect(p.x - (xs[i].x + xs[i].w)).toBeGreaterThanOrEqual(ICON_GAP))
        for (const p of row) {
          expect(p.x).toBeGreaterThanOrEqual(0)
          expect(p.x + p.w).toBeLessThanOrEqual(width)
        }
      }
    }
  })
})

const profiles = [
  f('claude'),
  f('claude/a', ['claude']),
  f('claude/b', ['claude']),
  f('claude/c', ['claude']),
  f('reviews', ['claude/c']),
  f('tasks', ['claude/b']),
  f('issues', ['claude/a']),
]

describe('sub-features', () => {
  it('layers groups sub-features with parent', () => {
    const rows = layers(profiles).map(r => r.map(x => x.name))
    expect(rows[0]).toEqual(['claude', 'claude/a', 'claude/b', 'claude/c'])
    expect(rows[1]).toEqual(['reviews', 'tasks', 'issues'])
  })

  it('schemeLinks parent link', () => {
    const links = schemeLinks(profiles)
    expect(links.filter(l => l.kind === 'parent').map(l => l.from + '>' + l.to)).toEqual([
      'claude>claude/a',
      'claude>claude/b',
      'claude>claude/c',
    ])
    expect(links.filter(l => !l.kind).map(l => l.from + '>' + l.to)).toEqual([
      'claude/c>reviews',
      'claude/b>tasks',
      'claude/a>issues',
    ])
  })

  it('orderRows with three profiles has no crossings and keeps the group', () => {
    const links = schemeLinks(profiles)
    const rows = layers(profiles)
    const ordered = orderRows(rows, links)
    expect(crossings(rows, links)).toBeGreaterThan(0)
    expect(crossings(ordered, links)).toBe(0)
    expect(ordered[0][0].name).toBe('claude')
    expect(ordered[0].map(x => x.name).sort()).toEqual(['claude', 'claude/a', 'claude/b', 'claude/c'])
  })

  it('keeps a parent and its 3 sub-features on one line at 430px, in one frame', () => {
    const fs = [f('cmux'), f('claude'), f('claude/a'), f('claude/b'), f('claude/c'), f('docker')]
    const { placed, traces } = board(fs, 430)
    const row = (n: string) => placed.find(p => p.name === n)?.row
    for (const n of ['claude/a', 'claude/b', 'claude/c']) expect(row(n)).toBe(row('claude'))
    expect(traces.filter(t => t.kind === 'parent')).toHaveLength(0)
    const fr = frames(placed, fs)
    expect(fr.map(x => x.parent)).toEqual(['claude'])
    expect(fr[0].members).toEqual(['claude', 'claude/a', 'claude/b', 'claude/c'])
  })
})

const tree = (): FeatureRow[] => [
  f('net'),
  f('cmux', ['net']),
  f('deep', ['cmux']),
  f('app'),
  { ...f('page', ['deep']), parent: 'app' },
  { ...f('pins'), parent: 'page' },
  f('work-net'),
  { ...f('jira'), parent: 'work-net' },
  f('claude-usage-api'),
  f('other', ['pins']),
]

describe('the parent field', () => {
  it('reads the field before the name and finds the top of a chain', () => {
    const fs = tree()
    expect(rootOf('pins', fs)).toBe('app')
    expect(rootOf('jira', fs)).toBe('work-net')
    expect(
      schemeLinks(fs)
        .filter(l => l.kind === 'parent')
        .map(l => l.from + '>' + l.to),
    ).toEqual(['app>page', 'page>pins', 'work-net>jira'])
  })

  it('puts a tree one row below every need of any member, its dependants below it', () => {
    const rows = layers(tree()).map(r => r.map(x => x.name))
    const at = (n: string) => rows.findIndex(r => r.includes(n))
    expect(at('page')).toBe(at('app'))
    expect(at('pins')).toBe(at('app'))
    expect(at('app')).toBeGreaterThan(at('deep'))
    expect(at('other')).toBeGreaterThan(at('pins'))
  })

  it('keeps a nested tree together and frames each parent, the nested frame inside', () => {
    const fs = tree()
    for (const icons of [false, true]) {
      const { placed } = board(fs, 430, icons)
      const fr = frames(placed, fs)
      const app = fr.find(x => x.parent === 'app')
      const page = fr.find(x => x.parent === 'page')
      expect(app?.members).toEqual(['app', 'page', 'pins'])
      expect(page?.members).toEqual(['page', 'pins'])
      if (!app || !page) continue
      expect(page.x).toBeGreaterThan(app.x)
      expect(page.x + page.w).toBeLessThan(app.x + app.w)
      expect(page.y).toBeGreaterThan(app.y)
      for (const p of placed.filter(x => !app.members.includes(x.name))) {
        const apart = p.x + p.w <= app.x || app.x + app.w <= p.x || p.y + p.h <= app.y || app.y + app.h <= p.y
        expect(apart).toBe(true)
      }
    }
  })

  it('ties a tree split over rows with an arrow per pair, none through a chip', () => {
    const fs = [f('claude'), ...Array.from({ length: 6 }, (_, i) => ({ ...f('p' + i), parent: 'claude' }))]
    const { placed, traces, segs } = board(fs, 430, true)
    expect(frames(placed, fs)).toEqual([])
    const ties = traces.filter(t => t.kind === 'parent')
    expect(ties.map(t => t.to).sort()).toEqual(['p0', 'p1', 'p2', 'p3', 'p4', 'p5'])
    for (const s of segs) expect(placed.filter(p => inside(s, p)).map(p => p.name)).toEqual([])
  })
})

describe('the feature graph', () => {
  it('draws fewer links than needs and no more crossings than the input order', () => {
    const features = manifestFeatures()
    const needs = features.reduce((n, x) => n + (x.needs?.length ?? 0), 0)
    expect(features.length).toBeGreaterThan(20)
    const links = schemeLinks(features)
    expect(links.length).toBeLessThan(needs)
    const rows = layers(features)
    expect(crossings(orderRows(rows, links), links)).toBeLessThanOrEqual(crossings(rows, links))
  })
})

describe('role and added needs', () => {
  const fs: FeatureRow[] = [
    f('a'),
    { ...f('b', ['a']) },
    { ...f('c', ['a', 'b']), need_roles: { a: 'git' }, needs_added: ['a'] },
  ]

  it('keeps them through the reduction and carries them into the trace', () => {
    const links = schemeLinks(fs)
    const ac = links.find(l => l.from === 'a' && l.to === 'c')
    expect(ac).toMatchObject({ role: 'git', added: true })
    const t = routeTraces(placeChips(layers(fs), 600, links), links).find(x => x.from === 'a' && x.to === 'c')
    expect(t).toMatchObject({ role: 'git', added: true })
  })

  it('drops an implied need with neither', () => {
    const plain = schemeLinks([f('a'), f('b', ['a']), f('c', ['a', 'b'])])
    expect(plain.find(l => l.from === 'a' && l.to === 'c')).toBeUndefined()
  })
})
