import { render } from '@testing-library/react'
import { createElement } from 'react'
import { beforeEach, describe, expect, it } from 'vitest'

import { Before } from '../lib/before'
import { setRegistry } from '../lib/registry'
import { setTeam } from '../lib/roster'
import { awakeHead, CAST, Critter, messageMood, poseOf, PoseTone, rigOf, sessionCritter, toneOfMood } from './critter'
import { PoseFaces, type Face } from './critter/faces'
import { DUTY_TOOLS } from './critter/props'
import { HEAD_BOX, HEAD_EXTENT, union, type Box } from './critter/species'

import type { Tone } from '../lib/types'

type Mat = [number, number, number, number, number, number]
const mul = (m: Mat, n: Mat): Mat => [
  m[0] * n[0] + m[2] * n[1],
  m[1] * n[0] + m[3] * n[1],
  m[0] * n[2] + m[2] * n[3],
  m[1] * n[2] + m[3] * n[3],
  m[0] * n[4] + m[2] * n[5] + m[4],
  m[1] * n[4] + m[3] * n[5] + m[5],
]
const nums = (s: string) => (s.match(/-?\d*\.?\d+(?:e-?\d+)?/g) ?? []).map(Number)
const num = (e: Element, a: string) => Number(e.getAttribute(a) ?? 0)

function matrix(t: string | null): Mat {
  let m: Mat = [1, 0, 0, 1, 0, 0]
  for (const [, fn, args] of (t ?? '').matchAll(/(\w+)\(([^)]*)\)/g)) {
    const [a = 0, b, c] = nums(args)
    const rad = (a * Math.PI) / 180
    const [cx, cy] = [b ?? 0, c ?? 0]
    const turn: Mat = [Math.cos(rad), Math.sin(rad), -Math.sin(rad), Math.cos(rad), 0, 0]
    let f: Mat = mul(mul([1, 0, 0, 1, cx, cy], turn), [1, 0, 0, 1, -cx, -cy])
    if (fn === 'translate') f = [1, 0, 0, 1, a, b ?? 0]
    if (fn === 'scale') f = [a, 0, 0, b ?? a, 0, 0]
    m = mul(m, f)
  }
  return m
}

// The points a path passes or steers through: M, L, H, V, Q, C and A, absolute and relative.
function pathPoints(d: string): [number, number][] {
  const pts: [number, number][] = []
  let x = 0
  let y = 0
  let sx = 0
  let sy = 0
  const arity: Record<string, number> = { M: 2, L: 2, H: 1, V: 1, Q: 4, C: 6, A: 7 }
  for (const [, cmd = '', args = ''] of d.matchAll(/([A-Za-z])([^A-Za-z]*)/g)) {
    const C = cmd.toUpperCase()
    const rel = cmd !== C
    if (C === 'Z') {
      x = sx
      y = sy
      continue
    }
    const n = nums(args)
    const k = arity[C] ?? 2
    for (let i = 0; i + k <= n.length; i += k) {
      const a = n.slice(i, i + k)
      const ox = rel ? x : 0
      const oy = rel ? y : 0
      if (C === 'H') x = ox + (a[0] ?? 0)
      else if (C === 'V') y = oy + (a[0] ?? 0)
      else if (C === 'A') {
        x = ox + (a[5] ?? 0)
        y = oy + (a[6] ?? 0)
      } else {
        for (let j = 0; j < k; j += 2) pts.push([ox + (a[j] ?? 0), oy + (a[j + 1] ?? 0)])
        x = ox + (a[k - 2] ?? 0)
        y = oy + (a[k - 1] ?? 0)
      }
      if (C === 'H' || C === 'V' || C === 'A') pts.push([x, y])
      if (C === 'M' && i === 0) {
        sx = x
        sy = y
      }
    }
  }
  return pts
}

function shapePoints(e: Element): [number, number][] {
  const tag = e.tagName.toLowerCase()
  if (tag === 'path') return pathPoints(e.getAttribute('d') ?? '')
  if (tag === 'rect') {
    const [x, y, w, h] = [num(e, 'x'), num(e, 'y'), num(e, 'width'), num(e, 'height')]
    return [
      [x, y],
      [x + w, y],
      [x, y + h],
      [x + w, y + h],
    ]
  }
  if (tag !== 'circle' && tag !== 'ellipse') return []
  const rx = tag === 'circle' ? num(e, 'r') : num(e, 'rx')
  const ry = tag === 'circle' ? rx : num(e, 'ry')
  return Array.from({ length: 32 }, (_, i): [number, number] => [
    num(e, 'cx') + rx * Math.cos((i * Math.PI) / 16),
    num(e, 'cy') + ry * Math.sin((i * Math.PI) / 16),
  ])
}

// The extent of the shapes under `root` as drawn, without the glow; `fit` applies the head fit wrapper's transform.
function extentOf(root: Element, fit: boolean, skip: (e: Element) => boolean = () => false): Box {
  const xs: number[] = []
  const ys: number[] = []
  const walk = (e: Element, m: Mat) => {
    if (e.matches('.face-glow') || skip(e)) return
    const own = e.hasAttribute('data-fit') && !fit ? null : e.getAttribute('transform')
    const n = mul(m, matrix(own))
    for (const [px, py] of shapePoints(e)) {
      xs.push(n[0] * px + n[2] * py + n[4])
      ys.push(n[1] * px + n[3] * py + n[5])
    }
    for (const child of e.children) walk(child, n)
  }
  walk(root, [1, 0, 0, 1, 0, 0])
  const [x, y] = [Math.min(...xs), Math.min(...ys)]
  return [x, y, Math.max(...xs) - x, Math.max(...ys) - y]
}

function near(got: Box, want: Box, label: string) {
  const why = `${label}: ${got.join()} vs ${want.join()}`
  got.forEach((v, i) => expect(Math.abs(v - (want[i] ?? 0)), why).toBeLessThan(0.1))
}

// Vite's fs.allow keeps app/internal/agents out of a `?raw` import; vitest runs from ui/.
declare const process: {
  cwd(): string
  getBuiltinModule(id: 'node:fs'): { readFileSync(path: string, encoding: 'utf8'): string }
}

const LEADERS = ['steward', 'pelican', 'chameleon']
const AREAS = ['designer', 'tortoise', 'monkey', 'badger', 'squirrel', 'magpie', 'lemur', 'mouse', 'supervisor']

describe('CAST', () => {
  it('has an entry for every kind in agents.yml', () => {
    const agents = process
      .getBuiltinModule('node:fs')
      .readFileSync(process.cwd() + '/../app/internal/agents/agents.yml', 'utf8')
    const kinds = [...agents.matchAll(/^\s+kind:\s*(\S+)/gm)].map(m => m[1])
    expect(kinds.length).toBeGreaterThan(20)
    for (const kind of kinds) expect(Object.keys(CAST), kind).toContain(kind)
  })

  it('draws the laptop only for writers and a prop for every other rig', () => {
    const writers = ['editor', 'architect', 'mouse', 'planner', 'chat', 'worker', 'coder']
    for (const [kind, rig] of Object.entries(CAST)) expect(rig.laptop, kind).toBe(writers.includes(kind))
    for (const [kind, rig] of Object.entries(CAST))
      if (!rig.laptop && kind !== 'patrol') expect(rig.prop, kind).toBeDefined()
    for (const [kind, name] of [
      ['steward', 'steward'],
      ['pipeline', 'pipeline'],
      ['monkey', 'audit'],
    ])
      expect(
        render(createElement(Critter, { kind, name, mood: 'rest' })).container.querySelector('.screen'),
        kind,
      ).toBeNull()
  })
})

describe('poseOf', () => {
  it('maps every Compare mood and tone', () => {
    const bot = [
      ['busy', 'work', 'work', 'look'],
      ['waits', 'done', 'cheer', 'happy'],
      ['waits', 'idle', 'sleep', 'shut'],
      ['stale', 'you', 'point', 'asks'],
      ['asks', 'you', 'point', 'asks'],
      ['winding', 'work', 'work', 'look'],
      ['idle', 'idle', 'sleep', 'shut'],
      ['rest', 'fail', 'slump', 'fail'],
      ['waits', 'fail', 'slump', 'fail'],
      ['waits', undefined, 'sit', 'look'],
      ['waits', 'claude', 'sit', 'look'],
      ['stale', undefined, 'sit', 'worried'],
      ['winding', undefined, 'sleep', 'look'],
      ['rest', undefined, 'sit', 'look'],
    ] as const
    for (const [mood, tone, body, head] of bot) expect(poseOf(mood, tone), `${mood} ${tone}`).toEqual({ body, head })
    const lead = [
      ['busy', 'work', 'work', 'look'],
      ['waits', 'done', 'cheer', 'happy'],
      ['asks', 'you', 'point', 'asks'],
      ['waits', 'fail', 'slump', 'fail'],
      ['idle', 'idle', 'sleep', 'shut'],
    ] as const
    for (const [mood, tone, body, head] of lead) expect(poseOf(mood, tone, 'tone'), tone).toEqual({ body, head })
    expect(poseOf('busy', undefined, 'tone')).toBeUndefined()
  })
})

describe('toneOfMood', () => {
  it('maps busy, asks and idle and gives rest, stale, waits and winding no tone', () => {
    expect(toneOfMood('busy')).toBe('work')
    expect(toneOfMood('asks')).toBe('you')
    expect(toneOfMood('idle')).toBe('idle')
    for (const mood of ['rest', 'stale', 'waits', 'winding'] as const) expect(toneOfMood(mood), mood).toBeUndefined()
  })
})

describe('PoseFaces', () => {
  const shut = (species: 'beaver' | 'pelican' | 'chameleon' | 'owl') =>
    [
      ...render(
        createElement('svg', null, createElement(PoseFaces, { species, fail: 'x' })),
      ).container.querySelectorAll('.face-shut path'),
    ]
      .map(p => p.getAttribute('d'))
      .join(' ')

  it("keeps the leaders' faces and widens them for bigger eyes", () => {
    for (const species of ['beaver', 'pelican', 'chameleon'] as const)
      expect(shut(species)).toBe('M24 21.5 Q26.5 23 29 21.5 M35 21.5 Q37.5 23 40 21.5')
    expect(shut('owl')).toMatch(/^M23\.1 21\.5 Q26\.5 23 29\.9 21\.5 /)
  })

  it("adds the rig's own work brows and swaps its happy and shut eyes only with a face", () => {
    const look = (face?: Face) => {
      const { container } = render(
        createElement('svg', null, createElement(PoseFaces, { species: 'fox', fail: 'x', face })),
      )
      const d = (sel: string) => container.querySelector(`${sel} path`)?.getAttribute('d')
      return {
        work: container.querySelector('.face-work'),
        happy: d('.face-happy'),
        shut: d('.face-shut'),
        shutPaths: container.querySelectorAll('.face-shut path').length,
      }
    }
    const plain = look()
    const own = look({ work: 'focus', cheer: 'wink', sleep: 'drowse' })
    expect(plain.shutPaths).toBe(2)
    expect(own.shutPaths).toBe(2)
    expect(plain.work).toBeNull()
    expect(own.work).not.toBeNull()
    expect(own.happy).not.toBe(plain.happy)
    expect(own.shut).not.toBe(plain.shut)
  })
})

describe('messageMood', () => {
  it('stands patrol up from idle and rest, and leaves every other pose and kind', () => {
    expect(messageMood('patrol', 'idle')).toBe('waits')
    expect(messageMood('patrol', 'rest')).toBe('waits')
    expect(messageMood('patrol', 'busy')).toBe('busy')
    expect(messageMood('shell', 'rest')).toBe('waits')
    expect(messageMood('robot', 'idle')).toBe('waits')
    expect(messageMood('steward', 'idle')).toBe('idle')
    expect(messageMood('kitten', 'rest')).toBe('rest')
  })
})

describe('awakeHead', () => {
  it('stands idle, rest and stale up for every kind and leaves the other poses', () => {
    for (const mood of ['idle', 'rest', 'stale'] as const) expect(awakeHead(mood)).toBe('waits')
    expect(awakeHead('busy')).toBe('busy')
    expect(awakeHead('asks')).toBe('asks')
    expect(awakeHead('winding')).toBe('winding')
  })
})

function drawn(kind: string, name: string) {
  const { container } = render(createElement(Critter, { kind, name, mood: 'rest' }))
  const svg = container.querySelector('svg')
  return { species: svg?.getAttribute('aria-label')?.split(' ')[0], coat: svg?.style.getPropertyValue('--cl') }
}

describe('Critter', () => {
  it('draws the pelican and the chameleon as their own species', () => {
    for (const kind of ['pelican', 'chameleon']) {
      const { container } = render(createElement(Critter, { kind, name: kind, mood: 'rest' }))
      expect(container.querySelector('svg')?.getAttribute('aria-label')).toBe(kind + ' rest')
    }
  })

  it('draws the supervisor as a giraffe unlike the lemur and an unmapped kind', () => {
    const markup = (kind: string) =>
      render(createElement(Critter, { kind, name: 'watcher', mood: 'rest' })).container.querySelector('svg')
    const giraffe = markup('supervisor')
    expect(giraffe?.getAttribute('aria-label')).toBe('giraffe rest')
    for (const other of ['lemur', 'monkey', 'unmapped']) expect(markup(other)?.innerHTML).not.toBe(giraffe?.innerHTML)
  })

  it('draws the mechanic as a warm brown monkey, never black', () => {
    const markup = (kind: string) =>
      render(createElement(Critter, { kind, name: 'mechanic', mood: 'rest' })).container.querySelector('svg')
    const monkey = markup('monkey')
    expect(monkey?.getAttribute('aria-label')).toBe('monkey rest')
    for (const other of ['lemur', 'unmapped']) expect(markup(other)?.innerHTML).not.toBe(monkey?.innerHTML)
    const fills = [...(monkey?.innerHTML.matchAll(/(?:fill|stroke)="#([0-9a-f]{6})"/g) ?? [])].map(m => m[1])
    const tones = [monkey?.style.getPropertyValue('--cl').slice(1) ?? '', ...fills.filter(f => f !== '1b1b22')]
    expect(tones.length).toBeGreaterThan(1)
    for (const tone of tones)
      expect(Math.max(...[0, 2, 4].map(i => parseInt(tone.slice(i, i + 2), 16)))).toBeGreaterThan(0x5f)
  })

  it('draws no laptop for the patrol critter', () => {
    const draw = (kind: string) =>
      render(createElement(Critter, { kind, name: kind, mood: 'rest' })).container.querySelector('svg')
    const patrol = draw('patrol')
    expect(patrol?.querySelector('.screen')).toBeNull()
    expect(patrol?.querySelector('rect[x="14"][y="31"]')).toBeNull()
    expect(patrol?.querySelector('rect[x="7"][y="46"]')).toBeNull()
    const shell = draw('shell')
    expect(shell?.querySelector('.screen')).toBeNull()
    expect(shell?.querySelector('.lights')).toBeNull()
    expect(shell?.querySelector('.bits')).toBeNull()
    expect(shell?.querySelector('.antenna')).not.toBeNull()
    const editor = draw('editor')
    expect(editor?.querySelector('.screen')).not.toBeNull()
    expect(editor?.querySelector('rect[x="14"][y="31"]')).not.toBeNull()
    expect(editor?.querySelector('rect[x="7"][y="46"]')).not.toBeNull()
  })

  it('puts the Bot logo on the laptop lid', () => {
    const { container } = render(createElement(Critter, { kind: 'editor', name: 'editor', mood: 'rest' }))
    const bot = container.querySelector('svg.screen')
    expect(bot?.classList.contains('lucide-bot')).toBe(true)
    expect(container.querySelector('circle.screen')).toBeNull()
  })

  it('gives each leader its faces, sweat drop, sparkle and point cue, a head only the faces', () => {
    const draw = (kind: string, head?: boolean) =>
      render(createElement(Critter, { kind, name: kind, mood: 'busy', head })).container.querySelector('svg')
    for (const kind of [...LEADERS, ...AREAS]) {
      const full = draw(kind)
      for (const part of ['.face-shut', '.face-happy', '.face-brows', '.face-fail', '.drop', '.sparkle', '.point'])
        expect(full?.querySelector(part)).not.toBeNull()
      const head = draw(kind, true)
      expect(head?.querySelector('.face-fail')).not.toBeNull()
      for (const part of ['.drop', '.sparkle', '.point']) expect(head?.querySelector(part)).toBeNull()
    }
  })

  it.each([
    ['steward', '.drill', '.drill'],
    ['pelican', '.helm', '.helm'],
    ['scout', '.lantern', '.lantern'],
    ['reviewer', '.magnifier', '.magnifier'],
    ['review', '.magnifier', '.magnifier'],
    ['lead', '.tape', '.tape'],
    ['tester', '.net', '.net'],
    ['user', '.coffee', '.stamp'],
    ['sage', '.scroll', '.scroll'],
    ['editor', '.laptop', '.pencil'],
    ['architect', '.laptop', '.blueprint'],
    ['coder', '.laptop', '.laptop'],
    ['planner', '.laptop', '.laptop'],
    ['worker', '.laptop', '.laptop'],
    ['chat', '.laptop', '.laptop'],
    ['mouse', '.laptop', '.laptop'],
    ['kitten', '.yarn', '.yarn'],
    ['designer', '.palette', '.brush'],
    ['badger', '.shield', '.torch'],
    ['squirrel', '.broom', '.broom'],
    ['magpie', '.box', '.loupe-d'],
    ['monkey', '.clip', '.audit-key'],
    ['lemur', '.abacus', '.abacus'],
    ['tortoise', '.map', '.map'],
    ['chameleon', '.loupe', '.loupe'],
    ['supervisor', '.binoc', '.binoc'],
    ['pipeline', '.clipboard', '.clipboard'],
    ['rollout', '.walkie', '.walkie'],
    ['deputy', '.clasp', '.clasp'],
  ])("makes the %s's paws part of its props", (kind, left, right) => {
    const { container } = render(createElement(Critter, { kind, name: kind, mood: 'busy' }))
    for (const [paw, prop] of [
      ['.paw-l', left],
      ['.paw-r', right],
    ]) {
      expect(container.querySelectorAll(paw)).toHaveLength(1)
      expect(container.querySelector(`${prop} ${paw}`)).not.toBeNull()
    }
  })

  it('dresses the deputy by its level, and its moment draws one pair of paws', () => {
    const draw = (name: string, head = false) =>
      render(createElement(Critter, { kind: 'deputy', name, mood: 'busy', head })).container
    for (const head of [false, true]) {
      const looks = ['off', '1', '2', '3'].map(name => draw(name, head).querySelector('svg')?.innerHTML)
      expect(new Set(looks).size, String(head)).toBe(4)
    }
    expect(draw('trial', true).innerHTML).toBe(draw('off', true).innerHTML)
    expect(['off', '1', '2', '3'].map(name => !!draw(name).querySelector('.cloak'))).toEqual([false, true, true, true])
    expect(['1', '2', '3'].map(name => !!draw(name).querySelector('.aura'))).toEqual([false, false, true])
    for (const [moment, sel] of [
      ['judging', '.decree .script'],
      ['verdict', '.decree .sealing'],
      ['rework', '.decree .ember'],
    ]) {
      const c = draw('2 ' + moment)
      expect(c.querySelector(sel), moment).not.toBeNull()
      for (const paw of ['.paw-l', '.paw-r']) expect(c.querySelectorAll(paw), moment).toHaveLength(1)
      const top = draw('3 ' + moment)
      const [held, medallion] = [top.querySelector(sel), top.querySelector('.aura')]
      if (!held || !medallion) throw new Error('no medallion or item: ' + moment)
      expect(held.compareDocumentPosition(medallion) & Node.DOCUMENT_POSITION_FOLLOWING, moment).toBeTruthy()
    }
  })

  it('draws every duty tool with its own paws', () => {
    for (const name of DUTY_TOOLS) {
      const { container } = render(createElement(Critter, { kind: 'duty', name, mood: 'busy' }))
      expect(container.querySelectorAll('.paw-l'), name).toHaveLength(1)
      expect(container.querySelectorAll('.paw-r'), name).toHaveLength(1)
      expect(container.querySelector('.tool .paw-l'), name).not.toBeNull()
      expect(container.querySelector('.tool .paw-r'), name).not.toBeNull()
    }
  })

  it('gives the sage and the review hat parts to animate', () => {
    const draw = (kind: string) => render(createElement(Critter, { kind, name: kind, mood: 'busy' })).container
    const sage = draw('sage')
    expect(sage.querySelector('.wiz')).not.toBeNull()
    expect(sage.querySelector('.specs')).not.toBeNull()
    const review = draw('review')
    expect(review.querySelector('.stalker')).not.toBeNull()
    expect(review.querySelectorAll('.flap')).toHaveLength(2)
    for (const kind of ['coder', 'worker']) {
      const phones = draw(kind)
      expect(phones.querySelector('.hp-band'), kind).not.toBeNull()
      expect(phones.querySelectorAll('.hp-cup'), kind).toHaveLength(2)
    }
    const planner = draw('planner')
    expect(planner.querySelector('.captain .badge')).not.toBeNull()
    const chat = draw('chat')
    expect(chat.querySelector('.chatcap .cbrim')).not.toBeNull()
    expect(draw('designer').querySelector('.beret .pom')).not.toBeNull()
    expect(draw('monkey').querySelector('.mhelmet .lamp')).not.toBeNull()
    expect(draw('rollout').querySelector('.rhat .beacon')).not.toBeNull()
  })

  it('poses a leader only under a tone and patrol by its mood', () => {
    const svgOf = (el: ReturnType<typeof createElement>) => render(el).container.querySelector('svg')
    const steward = createElement(Critter, { kind: 'steward', name: 'steward', mood: 'busy' })
    const plain = svgOf(steward)
    expect(plain?.hasAttribute('data-body')).toBe(false)
    const live = svgOf(createElement(PoseTone.Provider, { value: 'fail' }, steward))
    expect(live?.getAttribute('data-body')).toBe('slump')
    expect(live?.getAttribute('data-head')).toBe('fail')
    const patrol = svgOf(createElement(Critter, { kind: 'patrol', name: 'patrol', mood: 'idle' }))
    expect(patrol?.getAttribute('data-body')).toBe('sleep')
    expect(patrol?.getAttribute('data-head')).toBe('shut')
    for (const svg of [plain, live, patrol])
      for (const look of ['bot', 'lead', 'beaver', 'pelican', 'cham', 'posed'])
        expect(svg?.classList.contains(look)).toBe(false)
  })

  it('poses the step, expert, planner, chat, review, rollout, scout, kitten and user kinds by tone', () => {
    const tones = [
      ['work', 'work', 'look'],
      ['done', 'cheer', 'happy'],
      ['you', 'point', 'asks'],
      ['fail', 'slump', 'fail'],
      ['idle', 'sleep', 'shut'],
    ] as const
    const svgOf = (el: ReturnType<typeof createElement>) => render(el).container.querySelector('svg')
    const kinds = ['planner', 'chat', 'review', 'rollout', 'scout', 'kitten', 'user']
    kinds.push('lead', 'architect', 'pipeline', 'reviewer', 'tester', 'editor', 'sage', 'coder', 'worker', 'mouse')
    kinds.push('deputy')
    for (const kind of kinds) {
      const el = createElement(Critter, { kind, name: kind, mood: 'busy' })
      expect(svgOf(el)?.hasAttribute('data-body'), kind).toBe(false)
      for (const [tone, body, head] of tones) {
        const svg = svgOf(createElement(PoseTone.Provider, { value: tone }, el))
        expect(svg?.getAttribute('data-body'), `${kind} ${tone}`).toBe(body)
        expect(svg?.getAttribute('data-head'), `${kind} ${tone}`).toBe(head)
        for (const part of ['.sparkle', '.drop', '.point', '.face-brows'])
          expect(svg?.querySelector(part)).not.toBeNull()
      }
      const before = svgOf(
        createElement(Before.Provider, { value: true }, createElement(PoseTone.Provider, { value: 'work' }, el)),
      )
      expect(before?.hasAttribute('data-body'), kind).toBe(false)
      expect(before?.querySelector('.face-brows'), kind).toBeNull()
    }
  })

  it('poses the shell by tone and by mood', () => {
    const shell = (mood: 'busy' | 'idle') => createElement(Critter, { kind: 'shell', name: 'sh', mood })
    const tone = render(createElement(PoseTone.Provider, { value: 'fail' }, shell('busy'))).container.querySelector(
      'svg',
    )
    expect(tone?.getAttribute('data-body')).toBe('slump')
    expect(tone?.getAttribute('data-head')).toBe('fail')
    const mood = render(shell('idle')).container.querySelector('svg')
    expect(mood?.getAttribute('data-body')).toBe('sleep')
    expect(mood?.getAttribute('data-head')).toBe('shut')
  })

  it('poses by its tone prop outside a hero, the prop beating the hero tone', () => {
    const svgOf = (el: ReturnType<typeof createElement>) => render(el).container.querySelector('svg')
    const steward = (tone?: Tone) => createElement(Critter, { kind: 'steward', name: 'steward', mood: 'rest', tone })
    const fail = svgOf(steward('fail'))
    expect(fail?.getAttribute('data-body')).toBe('slump')
    expect(fail?.getAttribute('data-head')).toBe('fail')
    const you = svgOf(steward('you'))
    expect(you?.getAttribute('data-body')).toBe('point')
    expect(you?.getAttribute('data-head')).toBe('asks')
    const beaten = svgOf(createElement(PoseTone.Provider, { value: 'fail' }, steward('you')))
    expect(beaten?.getAttribute('data-body')).toBe('point')
  })

  it('draws no slump at rest and no pose for a kind without poses', () => {
    const rest = render(
      createElement(Critter, { kind: 'steward', name: 'steward', mood: 'rest', tone: toneOfMood('rest') }),
    ).container.querySelector('svg')
    expect(rest?.hasAttribute('data-body')).toBe(false)
    const plain = render(
      createElement(Critter, { kind: 'duty', name: 'duty', mood: 'busy', tone: 'fail' }),
    ).container.querySelector('svg')
    expect(plain?.hasAttribute('data-body')).toBe(false)
    expect(plain?.hasAttribute('data-head')).toBe(false)
  })

  it('poses the step and expert kinds with their own work prop', () => {
    const work = (kind: string) =>
      render(
        createElement(PoseTone.Provider, { value: 'work' }, createElement(Critter, { kind, name: kind, mood: 'busy' })),
      ).container.querySelector('svg')
    const props: [string, string][] = [
      ['architect', '.keys'],
      ['editor', '.keys'],
      ['coder', '.keys'],
      ['lead', '.tape'],
      ['pipeline', '.clipboard'],
      ['tester', '.net'],
      ['tester', '.bug'],
      ['sage', '.scroll'],
      ['sage', '.script'],
      ['reviewer', '.glint'],
      ['editor', '.scribble'],
      ['architect', '.sheet'],
      ['coder', '.code'],
      ['worker', '.notes'],
      ['planner', '.ticks'],
      ['chat', '.talk'],
      ['mouse', '.arrow'],
      ['kitten', '.thread'],
      ['designer', '.dab'],
      ['squirrel', '.dust'],
      ['supervisor', '.binoc-glint'],
      ['pipeline', '.ck'],
      ['chameleon', '.scan'],
    ]
    for (const [kind, sel] of props) expect(work(kind)?.querySelector(sel), kind).not.toBeNull()
    const robots: [string, string][] = [
      ['shell', '.caret'],
      ['patrol', '.scanline'],
    ]
    for (const [kind, sel] of robots) {
      const svg = render(createElement(Critter, { kind, name: kind, mood: 'busy' })).container.querySelector('svg')
      expect(svg?.querySelector('.face-work'), kind).not.toBeNull()
      expect(svg?.querySelector(sel), kind).not.toBeNull()
    }
  })

  it('sets only data-head on a head with a tone', () => {
    const svg = render(
      createElement(Critter, { kind: 'steward', name: 'steward', mood: 'asks', head: true, tone: 'you' }),
    ).container.querySelector('svg')
    expect(svg?.hasAttribute('data-body')).toBe(false)
    expect(svg?.getAttribute('data-head')).toBe('asks')
  })

  it('poses each area critter by its tone, and not without one or before', () => {
    const POSES: [Tone, string, string][] = [
      ['work', 'work', 'look'],
      ['done', 'cheer', 'happy'],
      ['you', 'point', 'asks'],
      ['fail', 'slump', 'fail'],
      ['idle', 'sleep', 'shut'],
    ]
    const svgOf = (el: ReturnType<typeof createElement>) => render(el).container.querySelector('svg')
    for (const kind of AREAS) {
      const critter = createElement(Critter, { kind, name: 'sample', mood: 'busy' })
      expect(svgOf(critter)?.hasAttribute('data-body'), kind).toBe(false)
      if (kind !== 'mouse') expect(svgOf(critter)?.querySelector('.tool')?.childElementCount, kind).toBeGreaterThan(0)
      for (const [tone, body, head] of POSES) {
        const svg = svgOf(createElement(PoseTone.Provider, { value: tone }, critter))
        expect(svg?.getAttribute('data-body'), kind + ' ' + tone).toBe(body)
        expect(svg?.getAttribute('data-head'), kind + ' ' + tone).toBe(head)
      }
      const before = svgOf(
        createElement(Before.Provider, { value: true }, createElement(PoseTone.Provider, { value: 'work' }, critter)),
      )
      expect(before?.hasAttribute('data-body'), kind).toBe(false)
      expect(before?.querySelector('.face-brows'), kind).toBeNull()
    }
  })

  it('names the faces it draws in a class of the svg', () => {
    for (const kind of [...Object.keys(CAST), 'robot', 'nobody'])
      for (const head of [false, true])
        for (const before of [false, true]) {
          const el = createElement(Critter, { kind, name: kind, mood: 'busy', head })
          const svg = render(createElement(Before.Provider, { value: before }, el)).container.querySelector('svg')
          for (const [name, part] of [
            ['rig-pose', '.face-brows'],
            ['rig-bot', '.face-bsod'],
          ])
            expect(svg?.classList.contains(name), `${kind} ${name} ${head} ${before}`).toBe(!!svg?.querySelector(part))
        }
  })

  it('draws only the head in head mode', () => {
    const draw = (head?: boolean) =>
      render(createElement(Critter, { kind: 'lead', name: 'lead', mood: 'busy', head })).container.querySelector('svg')
    const full = draw()
    const cropped = draw(true)
    expect(cropped?.getAttribute('viewBox')).toBe('10 -4 44 44')
    expect(cropped?.getAttribute('class')).toBe('critter busy head rig-pose')
    expect(cropped?.getAttribute('aria-label')).toBe('bear busy')
    for (const part of ['.tail', '.paw-l', '.paw-r', '.tool']) {
      expect(full?.querySelector(part)).not.toBeNull()
      expect(cropped?.querySelector(part)).toBeNull()
    }
    expect(full?.querySelector('.screen')).toBeNull()
    expect(cropped?.querySelector('.screen')).toBeNull()
    expect(cropped?.querySelector('.eyes')).not.toBeNull()
    expect(draw(false)?.innerHTML).toBe(full?.innerHTML)
  })

  describe('head mode for every species', () => {
    const KINDS = [
      'patrol',
      'user',
      'scout',
      'reviewer',
      'editor',
      'sage',
      'tester',
      'steward',
      'lead',
      'architect',
      'designer',
      'badger',
      'squirrel',
      'magpie',
      'monkey',
      'lemur',
      'mouse',
      'tortoise',
      'pelican',
      'chameleon',
      'supervisor',
    ]
    const svgOf = (kind: string, name: string, head: boolean) => {
      const svg = render(createElement(Critter, { kind, name, mood: 'idle', head })).container.querySelector('svg')
      if (!svg) throw new Error('no svg')
      return svg
    }
    const cases = [
      ...KINDS.map(kind => ({ kind, name: kind })),
      ...['DEMO-1', 'DEMO-2', 'DEMO-3', 'DEMO-4', 'DEMO-5', 'DEMO-6'].map(name => ({ kind: 'planner', name })),
      { kind: 'review', name: 'review:7' },
      { kind: 'chat', name: 'chat-1' },
      { kind: 'coder', name: 'opus' },
      { kind: 'worker', name: 'worker' },
      { kind: 'rollout', name: 'rollout:svc:prod:v1' },
      ...['off', '1', '2', '3'].map(name => ({ kind: 'deputy', name })),
    ]
    const box = (svg: SVGElement) => (svg.getAttribute('viewBox') ?? '').split(' ').map(Number)

    it('covers all 25 species', () => {
      const species = new Set(
        cases.map(({ kind, name }) => svgOf(kind, name, true).getAttribute('aria-label')?.split(' ')[0]),
      )
      expect(species.size).toBe(25)
    })

    it('draws no body, tail, paws, screen or tool, and sizes the svg to its viewBox', () => {
      for (const { kind, name } of cases) {
        const full = svgOf(kind, name, false)
        const cropped = svgOf(kind, name, true)
        for (const part of ['.tail', '.paw-l', '.paw-r', '.screen'])
          expect(cropped.querySelector(part), `${kind} ${part}`).toBeNull()
        expect(cropped.querySelector('.eyes'), kind).not.toBeNull()
        expect(full.getAttribute('viewBox')).toBe('0 0 64 58')
        expect(cropped.getAttribute('height'), kind).toBe(cropped.getAttribute('width'))
      }
    })

    it('fills the square box within one band, hat, beard and tongue included', () => {
      const [bx, by, bw, bh] = HEAD_BOX
      const seen = new Set<string>()
      for (const { kind, name } of cases) {
        const svg = svgOf(kind, name, true)
        expect(box(svg), kind).toEqual(HEAD_BOX)
        const fit = svg.querySelector('[data-fit]')
        if (!fit) throw new Error('no fit wrapper')
        const [x, y, w, h] = extentOf(fit, true)
        expect(Math.max(w, h) / bw, kind).toBeGreaterThanOrEqual(0.88)
        expect(Math.max(w, h) / bw, kind).toBeLessThanOrEqual(0.96)
        expect(x, kind).toBeGreaterThanOrEqual(bx)
        expect(y, kind).toBeGreaterThanOrEqual(by)
        expect(x + w, kind).toBeLessThanOrEqual(bx + bw)
        expect(y + h, kind).toBeLessThanOrEqual(by + bh)

        const species = rigOf(kind).species ?? 'cat'
        seen.add(species)
        const bare = extentOf(fit, false, e => e.matches('.hat, .beard'))
        near(bare, HEAD_EXTENT[species], species)
        const hat = rigOf(kind).hat
        if (hat) {
          const parts = [...fit.querySelectorAll('.hat, .beard')].map(e => extentOf(e, false))
          near(
            parts.reduce((a, b) => union(a, b)),
            hat.box,
            kind + ' hat',
          )
        }
      }
      expect(seen.size).toBe(25)
    })

    it('leaves the wing patches of the magpie and the pelican out of the head', () => {
      for (const [kind, cx] of [
        ['magpie', '12.5'],
        ['pelican', '11.5'],
      ]) {
        expect(svgOf(kind, kind, true).querySelector(`ellipse[cx="${cx}"]`), kind).toBeNull()
        expect(svgOf(kind, kind, false).querySelector(`ellipse[cx="${cx}"]`), kind).not.toBeNull()
      }
    })
  })

  it('draws a session of one key the same every time', () => {
    const species = { planner: 'cat', review: 'dog', rollout: 'dog', chat: 'parrot' }
    for (const [kind, want] of Object.entries(species)) {
      for (const name of ['DEMO-1', 'review:7', 'rollout:svc:prod:v1', 'chat-3']) {
        const a = drawn(kind, name)
        expect(a.species).toBe(want)
        expect(drawn(kind, name)).toEqual(a)
      }
    }
    const coats = ['DEMO-1', 'DEMO-2', 'DEMO-3', 'DEMO-4', 'DEMO-5', 'DEMO-6'].map(n => drawn('planner', n).coat)
    expect(new Set(coats).size).toBeGreaterThan(1)
  })

  it('draws an unknown kind as a kitten', () => {
    expect(drawn('nobody', 'x').species).toBe('cat')
  })

  it("takes a planner's key from before the colon", () => {
    for (const key of ['DEMO-1', 'DEMO-2', 'DEMO-5', 'ABC-77']) {
      expect(drawn('planner', key + ':x')).toEqual(drawn('planner', key))
    }
  })

  it('keeps shells robots and kittens by model', () => {
    expect(drawn('shell', 'b1').species).toBe('robot')
    const coats = ['opus', 'sonnet', 'haiku'].map(m => drawn('kitten', m))
    for (const c of coats) expect(c.species).toBe('cat')
    expect(new Set(coats.map(c => c.coat)).size).toBe(3)
    const coders = ['opus', 'sonnet', 'haiku'].map(m => drawn('coder', m))
    for (const c of coders) expect(c.species).toBe('capuchin')
    expect(new Set(coders.map(c => c.coat)).size).toBe(3)
    expect(CAST.coder.by).toBe('tone')
    expect(drawn('coder', 'sonnet').species).not.toBe(drawn('monkey', 'audit').species)
  })

  it('draws the tester and the renovator as their own species', () => {
    expect(drawn('tester', 'tester').species).toBe('gopher')
    expect(drawn('tortoise', 'renovator').species).toBe('tortoise')
  })
})

describe('sessionCritter', () => {
  it('draws an area run and an area expert call as the area critter', () => {
    setTeam([
      {
        id: 'areas',
        title: 'Areas',
        what: '',
        members: [{ role: 'keeper', kind: 'duty', name: 'lesson', title: 'Integrity', what: '' }],
      },
    ])
    for (const name of ['area:keeper:3', 'ask:keeper:7'])
      expect(sessionCritter({ kind: 'step', name, model: 'opus' })).toEqual({ kind: 'duty', name: 'lesson' })
    expect(sessionCritter({ kind: 'step', name: 'ask:nobody:1', model: 'opus' })).toEqual({
      kind: 'kitten',
      name: 'opus',
    })
  })

  describe('a reviewer step', () => {
    beforeEach(() => {
      setRegistry({
        roles: [
          { key: 'reviewer', label: 'Reviewer', name: 'Revnick', critter: 'reviewer', verb: 'reviewing' },
          { key: 'patrol', label: 'Patrol', name: 'Patrol', critter: 'patrol', verb: 'refreshing' },
        ],
        steps: [],
        stages: ['review'],
        routes: [],
        moved: {},
      })
    })

    it('draws a review item by its key in every round', () => {
      for (const round of [1, 2])
        expect(sessionCritter({ kind: 'step', name: `item:7:reviewer:${round}`, item: 'review' })).toEqual({
          kind: 'review',
          name: 'item:7',
        })
    })

    it('keeps the role critter on an issue and a part', () => {
      for (const item of ['issue', 'part'])
        expect(sessionCritter({ kind: 'step', name: 'item:7:reviewer:1', model: 'opus', item })).toEqual({
          kind: 'reviewer',
          name: 'opus',
        })
    })

    it('keeps the role critter on another role of a review item', () => {
      expect(sessionCritter({ kind: 'step', name: 'item:7:patrol:1', model: 'opus', item: 'review' })).toEqual({
        kind: 'patrol',
        name: 'opus',
      })
    })
  })
})
