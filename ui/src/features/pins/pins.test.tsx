import type { HTMLAttributes } from 'react'

import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import {
  CATALOG_FEATURE,
  CATALOG_OWN,
  PIN_ACCOUNT_2X1,
  PIN_ACCOUNT_2X1_FOUR,
  PIN_ACCOUNT_NEAR,
  PIN_ACCOUNT_OK,
  PIN_ACCOUNT_REJECTED,
  PIN_ACCOUNT_SEVEN,
  PIN_ACCOUNT_THREE,
  PIN_ACCOUNT_THREE_2X1,
  PIN_APP,
  PIN_CRITTER_L,
  PIN_CRITTER_S,
  PIN_FEATURE_1X1,
  PIN_FEATURE_L,
  PIN_FEATURE_S,
  PIN_OVERFLOW,
  PIN_OWN_COUNT,
  PIN_OWN_DONE,
  PIN_OWN_FAIL,
  PIN_OWN_OFF,
  PIN_PAGE,
  PIN_PAGE_2X1,
  PIN_RECORD,
  PIN_USER,
  PINS_EACH,
  PINS_MANY,
  PINS_NONE,
} from './fixtures'
import {
  buttonsOf,
  drawnOf,
  featureCatalog,
  memberCatalog,
  parseSize,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  sizesOf,
  spanOf,
  type PinView,
} from './board'
import { PinBoundary } from './boundary'
import {
  PagePins,
  PinCatalog,
  PinEditBar,
  PinsBlock,
  PinsSkeleton,
  PinsWidget,
  PinWidget,
  reordered,
  SizePicker,
} from './pins'
import { BoardFixture, PanelContext } from '../../sdk'
import { stubLayout, testBoard } from '../../sdk/testing'

import type { PinBody, PinPart, PinsView, PinView as Served } from '../../sdk'

const reported = vi.hoisted(() => vi.fn())
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/page-errors', () => ({ reportOnce: reported }))

const runMock = vi.hoisted(() => vi.fn(async (..._args: unknown[]) => true))
const runNamedMock = vi.hoisted(() => vi.fn(async (..._args: unknown[]) => true))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  runNamed: runNamedMock,
}))

// jsdom has no pointer drag: the Reorder group and item become plain elements that hand their callbacks to the test.
const reorder = vi.hoisted(() => {
  let onReorder: (ids: number[]) => void = () => {}
  const dragEnd = new Map<number, () => void>()
  return {
    group: (fn: (ids: number[]) => void) => void (onReorder = fn),
    item: (id: number, fn: () => void) => void dragEnd.set(id, fn),
    move: (ids: number[]) => onReorder(ids),
    drop: (id: number) => dragEnd.get(id)?.(),
  }
})
type Plain = HTMLAttributes<HTMLDivElement>
vi.mock('motion/react', async orig => {
  const real = await orig<typeof import('motion/react')>()
  const Group = ({
    onReorder,
    children,
    ...rest
  }: Plain & { onReorder: (ids: number[]) => void; values: number[]; axis: string; as: string }) => {
    reorder.group(onReorder)
    const { values: _v, axis: _a, as: _as, ...div } = rest
    return <div {...div}>{children}</div>
  }
  const Item = ({
    value,
    onDragEnd,
    children,
    ...rest
  }: Plain & {
    value: number
    onDragEnd: () => void
    as: string
    layout: string
    dragListener: boolean
    dragControls: unknown
    whileDrag: unknown
  }) => {
    reorder.item(value, onDragEnd)
    const { as: _as, layout: _l, dragListener: _d, dragControls: _c, whileDrag: _w, ...div } = rest
    return <div {...div}>{children}</div>
  }
  return { ...real, Reorder: { ...real.Reorder, Group, Item } }
})

// The commands sent so far, each as [cmd, args].
const sent = () => runMock.mock.calls.map(c => [c[0], c[1]])
const click = (el: HTMLElement) => act(async () => void fireEvent.click(el))

afterEach(() => {
  cleanup()
  reported.mockClear()
  runMock.mockClear()
  runNamedMock.mockClear()
})

// A pin whose label throws when read, so its widget fails while drawing.
const throwing = (id: number): PinView => {
  const pin = { ...PIN_PAGE, id }
  Object.defineProperty(pin, 'label', {
    get() {
      throw new Error('bad pin')
    },
  })
  return pin
}

function Boom(): never {
  throw new Error('bad')
}

const served = (over: Partial<Served> = {}): Served => ({
  id: 1,
  route: 'patrol/feature/bus',
  kind: 'feature',
  widget: 'feature',
  name: 'Feature',
  cols: 1,
  rows: 1,
  sizes: ['1x1', '2x1', '2x2'],
  size: 's',
  label: 'bus',
  body: { head: { title: 'bus' }, parts: [{ kind: 'line', spans: [{ text: 'ready', tone: 'done' }] }] },
  ...over,
})

const view = (items: Served[], over: Partial<PinsView> = {}): PinsView => ({
  place: 'top',
  fold: 'folds',
  items,
  ...over,
})

describe('pinsOf', () => {
  it('leaves a broken pin out and keeps the board order', () => {
    const pins = pinsOf(view([served({ id: 3 }), served({ id: 2, broken: 'gone' }), served({ id: 1 })]))
    expect(pins.map(p => p.id)).toEqual([3, 1])
  })

  it('carries widget, cols, rows and sizes of the server, dropping a broken size', () => {
    const [p] = pinsOf(view([served({ widget: 'feature', cols: 2, rows: 2, sizes: ['1x1', '9x9', 'x', '2x2'] })]))
    expect(p).toMatchObject({ widget: 'feature', cols: 2, rows: 2 })
    expect(p?.sizes).toEqual([
      { cols: 1, rows: 1 },
      { cols: 2, rows: 2 },
    ])
  })

  it('leaves cols and rows unset when broken, so spanOf falls back to s or l', () => {
    const [p] = pinsOf(view([served({ cols: 0, rows: 0, size: 'l' })]))
    expect(p?.cols).toBeUndefined()
    expect(p && spanOf(p)).toEqual({ cols: 2, rows: 1 })
  })

  it('maps a route to its href and keeps kind, size, label and body', () => {
    const body = { head: { title: 'Sonny' } }
    const route = 'patrol/critters/steward'
    const [p] = pinsOf(view([served({ kind: 'member', widget: 'member', size: 'l', route, label: 'Sonny', body })]))
    expect(p).toMatchObject({ route: '#/' + route, kind: 'member', size: 'l', label: 'Sonny', body })
  })

  it('names a pin without a label by its last route segment and draws one without a body', () => {
    const bare = { kind: 'page', cols: 2, route: 'patrol/deliveries', label: '', sizes: ['2x1'], body: undefined }
    const [p] = pinsOf(view([served(bare)]))
    expect(p?.label).toBe('deliveries')
    render(<PinWidget pin={p} />)
    expect(screen.getByText('deliveries')).toBeTruthy()
  })

  it('names the feature of an own pin, a sub-feature whole, and none on a core one', () => {
    const pins = pinsOf(
      view([
        served({ id: 1 }),
        served({ id: 2, widget: 'open-findings', route: 'patrol/feature/sample' }),
        served({ id: 3, widget: 'account', route: 'patrol/feature/claude/work' }),
      ]),
    )
    expect(pins.map(p => p.feature)).toEqual([undefined, 'sample', 'claude/work'])
  })
})

describe('pinsOrder', () => {
  it('keeps broken ids in board order', () => {
    expect(pinsOrder(view([served({ id: 3 }), served({ id: 2, broken: 'gone' }), served({ id: 1 })]))).toEqual([
      3, 2, 1,
    ])
  })
})

describe('pins by page', () => {
  const items = [
    served({ id: 1, page: 'patrol' }),
    served({ id: 2, page: 'issues' }),
    served({ id: 3 }),
    served({ id: 4, page: 'issues', broken: 'gone' }),
    served({ id: 5, page: 'task' }),
  ]

  it('draws a page its own pins only, an unset page being Patrol', () => {
    const v = view(items)
    expect(pinsOf(v).map(p => p.id)).toEqual([1, 3])
    expect(pinsOf(v, 'issues').map(p => p.id)).toEqual([2])
    expect(pinsOf(v, 'tasks')).toEqual([])
    expect(pinsOf(v, 'task').map(p => p.id)).toEqual([5])
  })

  it('orders a page by its own ids, broken ones too', () => {
    expect(pinsOrder(view(items), 'issues')).toEqual([2, 4])
    expect(pinsOrder(view(items))).toEqual([1, 3])
  })

  it('marks a catalog entry pinned on the pages that hold it', () => {
    const pins = view([served({ id: 1, page: 'issues' }), served({ id: 2, page: 'tasks' })])
    const [core] = featureCatalog('bus', { pins, pin_catalog: [served({ id: -1 })] })
    expect(core.pinnedOn).toEqual(['issues', 'tasks'])
    expect(core.pinned).toBe(false)
  })

  it('puts a sidebar pin in no Pins block', () => {
    const v = view([served({ id: 1, page: 'sidebar' })])
    expect(pinsOf(v)).toEqual([])
    expect(pinsOrder(v)).toEqual([])
  })
})

describe('PagePins', () => {
  const draw = (pins: PinsView) =>
    render(
      <BoardFixture.Provider value={testBoard({ pins })}>
        <PagePins page="issues" />
      </BoardFixture.Provider>,
    )

  it('draws nothing while nothing is pinned on the page', () => {
    const { container } = draw(view([served({ id: 1, page: 'patrol' }), served({ id: 2, page: 'tasks' })]))
    expect(container.textContent).toBe('')
  })

  it('draws the page its own pins, with edit and no Patrol settings', () => {
    const { container } = draw(
      view([
        served({ id: 1, page: 'patrol' }),
        served({ id: 2, page: 'issues', route: 'patrol/feature/jobs', label: 'jobs' }),
      ]),
    )
    expect(container.querySelector('[data-page="issues"]')).not.toBeNull()
    expect(container.querySelector('#issues-pins')).not.toBeNull()
    expect([...container.querySelectorAll('a')].map(x => x.getAttribute('href'))).toEqual(['#/patrol/feature/jobs'])
    fireEvent.click(screen.getByRole('button', { name: 'Edit pins' }))
    expect(screen.queryByText('Place')).toBeNull()
  })
})

describe('reordered', () => {
  it('merges a dragged visible order into the full list, broken ids keeping their slots', () => {
    expect(reordered([1, 9, 2, 3, 8], [3, 1, 2])).toEqual([3, 9, 1, 2, 8])
  })
})

describe('pinsPlace and pinsFold', () => {
  it('narrow the strings and default to top and folds', () => {
    expect(pinsPlace(view([], { place: 'bottom' }))).toBe('bottom')
    expect(pinsPlace(view([], { place: 'middle' }))).toBe('top')
    expect(pinsFold(view([], { fold: 'static' }))).toBe('static')
    expect(pinsFold(view([], { fold: 'other' }))).toBe('folds')
  })
})

describe('PinBoundary', () => {
  it('drops a throwing pin, keeps its siblings and reports pin:ID', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    render(
      <div>
        <PinBoundary id={6}>
          <span>kept</span>
        </PinBoundary>
        <PinBoundary id={7}>
          <Boom />
        </PinBoundary>
      </div>,
    )
    quiet.mockRestore()
    expect(screen.getByText('kept')).toBeTruthy()
    expect(reported).toHaveBeenCalledTimes(1)
    expect(reported.mock.calls[0]?.[0]).toBe('pin:7: bad')
  })

  it('leaves a failing pin out of the block and of the widget', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    const pins = [PIN_PAGE, throwing(77), PIN_RECORD]
    const { rerender } = render(<PinsBlock pins={pins} order={[5, 77, 6]} place="top" fold="folds" />)
    expect(document.querySelectorAll('.grid a')).toHaveLength(2)
    rerender(<PinsWidget pins={pins} />)
    expect(document.querySelectorAll('.grid a')).toHaveLength(2)
    quiet.mockRestore()
    expect(new Set(reported.mock.calls.map(c => String(c[0]).slice(0, 7)))).toEqual(new Set(['pin:77:']))
  })
})

const sized = (p: PinView, size: string): PinView => ({ ...p, ...parseSize(size) })
const withBody = (p: PinView, body: Partial<PinBody>): PinView => ({ ...p, body: { ...p.body, ...body } })
const lineText = (p: PinPart | undefined) => (p?.spans ?? []).map(r => r.text).join('')

describe('own pins', () => {
  it('keeps the claude and team tones of a line', () => {
    const spans = ['claude', 'team'].map(tone => ({ text: tone + ' word', tone }))
    render(<PinWidget pin={sized(withBody(PIN_OWN_COUNT, { parts: [{ kind: 'line', spans }] }), '2x1')} />)
    for (const { text, tone } of spans) expect(screen.getByText(text).className).toContain('t-' + tone)
  })

  it.each([
    [PIN_OWN_COUNT, '3', 'Open findings, 3 open findings'],
    [PIN_OWN_DONE, 'done', 'Last check, all files in place'],
    [PIN_OWN_FAIL, 'failed', 'Broken links, 2 links lead nowhere'],
  ] as const)('draws the lead of pin $id over its name at 1x1, the link named by what it says', (pin, lead, name) => {
    render(<PinWidget pin={pin} />)
    const link = screen.getByRole('link')
    const mark = within(link).queryByRole('img', { name: lead }) ?? within(link).getByText(lead)
    expect(mark.getAttribute('class')).toContain('t-' + pin.body.tone)
    expect(within(link).getByText(pin.body.head.title ?? '')).toBeTruthy()
    expect(link.getAttribute('aria-label')).toBe('sample · ' + name)
    expect(link.getAttribute('href')).toBe('#/patrol/feature/sample')
    expect(link.querySelector('.lucide-puzzle')).toBeNull()
  })

  it('does not dim a count without a tone', () => {
    render(<PinWidget pin={withBody(PIN_OWN_COUNT, { parts: [{ kind: 'count', count: 67 }] })} />)
    expect(screen.getByText('67').className).not.toContain('t-idle')
  })

  it.each([
    [PIN_OWN_COUNT, '3 open findings', null],
    [PIN_OWN_DONE, ' all files in place', 'done'],
    [PIN_OWN_FAIL, ' 2 links lead nowhere', 'failed'],
  ] as const)('draws the icon, the title and the line of pin $id at 2x1', (pin, line, mark) => {
    render(<PinWidget pin={sized(pin, '2x1')} />)
    const link = screen.getByRole('link')
    expect(link.querySelector('.lucide-puzzle')).toBeTruthy()
    expect(within(link).getByText(pin.body.head.title ?? '')).toBeTruthy()
    expect(link.querySelector('.tabular-nums')?.textContent).toBe(line)
    if (mark) expect(within(link).getByRole('img', { name: mark })).toBeTruthy()
  })

  it('starts the Peek with the feature, then the title at 1x1, and has no kind line', () => {
    render(<PinWidget pin={PIN_OWN_COUNT} open />)
    const tip = screen.getByRole('tooltip')
    expect(tip.textContent).toBe('feature sampleOpen findings3 open findings')
  })

  it('offers 4x1 only with a button to draw there', () => {
    expect(sizesOf(PIN_OWN_COUNT)).toEqual([parseSize('1x1'), parseSize('2x1')])
    expect(sizesOf(PIN_OWN_FAIL)).toEqual([parseSize('1x1'), parseSize('2x1'), parseSize('4x1')])
  })

  it('sends a command the page has no args of after its confirm, with the args of the action', async () => {
    render(<PinWidget pin={sized(PIN_OWN_FAIL, '4x1')} />)
    await click(screen.getByRole('button', { name: 'Recheck' }))
    expect(runNamedMock).not.toHaveBeenCalled()
    await click(screen.getByRole('button', { name: 'Confirm: Recheck every link' }))
    expect(runNamedMock.mock.calls).toEqual([['sample-recheck', { scope: 'links' }]])
    expect(sent()).toEqual([])
  })

  it('sends it from ⋯ too, asking there first', async () => {
    render(<PinWidget pin={PIN_OWN_FAIL} />)
    const more = screen.getByRole('button', { name: 'More' })
    await act(async () => void fireEvent.pointerDown(more, { button: 0, ctrlKey: false }))
    const row = () => within(screen.getByRole('menu')).getByText('Recheck')
    await click(row())
    expect(runNamedMock).not.toHaveBeenCalled()
    await click(row())
    expect(runNamedMock.mock.calls).toEqual([['sample-recheck', { scope: 'links' }]])
  })

  it.each([
    ['the server refuses', PIN_OWN_OFF, 'sample lacks git.push: allow it in config.yml under sample.allow', ''],
    ['a phone without a passkey may not send', PIN_OWN_FAIL, 'Add a passkey to act from this phone.', 'tailnet'],
  ])('keeps a button %s inert, its reason on the pin, in the Peek and in ⋯', async (_, pin, off, entry) => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-entry'
    meta.content = entry
    document.head.append(meta)
    onTestFinished(() => meta.remove())
    render(<PinWidget pin={sized(pin, '4x1')} open />)
    expect(within(screen.getByRole('tooltip')).getByText(`Recheck: ${off}`)).toBeTruthy()
    const button = screen.getByRole('button', { name: /^Recheck\s*\(.+\)$/ })
    expect(button.getAttribute('aria-disabled')).toBe('true')
    expect(button.title).toBe(off)
    expect(screen.getByRole('link').textContent).toBe('Broken links' + off)
    expect(screen.getByRole('tooltip').textContent).toContain('2 links lead nowhere')
    await click(button)
    await act(
      async () =>
        void fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false }),
    )
    await click(within(screen.getByRole('menu')).getByText(`Recheck · ${off}`))
    expect(runNamedMock).not.toHaveBeenCalled()
  })

  it('writes the reason on its own line where no part takes text', () => {
    const meter: PinPart = { kind: 'meter', gauges: [{ label: 'done', percent: 40, tone: 'work' }] }
    render(<PinWidget pin={withBody(sized(PIN_OWN_OFF, '4x1'), { parts: [meter] })} />)
    expect(
      within(screen.getByRole('link')).getByText('sample lacks git.push: allow it in config.yml under sample.allow'),
    ).toBeTruthy()
  })

  it('writes a clock and an age after their text', () => {
    const now = Math.floor(Date.now() / 1000)
    const at = (text: string, age: number): PinPart => ({ kind: 'line', spans: [{ text, age }] })
    const parts = [at('a ', now - 150), at('b ', now - 5), { kind: 'line', spans: [{ text: 'c ', clock: now }] }]
    render(<PinWidget pin={withBody(PIN_OWN_COUNT, { parts })} open />)
    expect(screen.getByRole('tooltip').textContent).toMatch(/a 2m agob nowc \d\d:\d\d:\d\d$/)
  })
})

describe('PinWidget', () => {
  it.each([PIN_CRITTER_S, PIN_CRITTER_L, PIN_FEATURE_S, PIN_FEATURE_L, PIN_PAGE, PIN_RECORD])(
    'draws the label and first line of pin $id ($kind $size)',
    pin => {
      render(<PinWidget pin={pin} />)
      if (pin.kind === 'record') expect(screen.getByText('D5')).toBeTruthy()
      else expect(screen.getByText(pin.label)).toBeTruthy()
      expect(screen.getByText(lineText(pin.body.parts?.find(x => x.kind === 'line')))).toBeTruthy()
      expect(document.querySelector('a')?.getAttribute('href')).toBe(pin.route)
    },
  )

  it('draws a record pin as a RecordLink with its state', () => {
    render(<PinWidget pin={PIN_RECORD} />)
    expect(screen.getByText('D5')).toBeTruthy()
    expect(screen.getByText('queued')).toBeTruthy()
  })

  it('shows a critter at 2x1 as its nick and what it works on, the rest in its Peek', () => {
    render(<PinWidget pin={PIN_CRITTER_S} />)
    expect(screen.getByText('working · #1403')).toBeTruthy()
    expect(screen.queryByText('steward · issues')).toBeNull()
    cleanup()
    render(<PinWidget pin={PIN_CRITTER_S} open />)
    expect(within(screen.getByRole('tooltip')).getByText('steward · issues')).toBeTruthy()
  })

  it('shows the checks and jobs of a 2x2 feature only', () => {
    const { rerender } = render(<PinWidget pin={PIN_FEATURE_L} />)
    expect(document.querySelectorAll('.dot')).toHaveLength(5)
    rerender(<PinWidget pin={PIN_FEATURE_S} />)
    expect(document.querySelector('.dot')).toBeNull()
  })

  it('draws no link in edit mode and has no ▲▼ or S/L', () => {
    render(<PinWidget pin={PIN_CRITTER_S} editing />)
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Move up' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'L' })).toBeNull()
  })

  it('sends nothing on an arrow key', async () => {
    render(<PinWidget pin={PIN_CRITTER_S} editing />)
    await act(async () => void fireEvent.keyDown(screen.getByRole('option'), { key: 'ArrowRight' }))
    expect(sent()).toEqual([])
  })
})

describe('parseSize', () => {
  it('parses COLSxROWS and rejects the rest', () => {
    expect(parseSize('2x1')).toEqual({ cols: 2, rows: 1 })
    expect(parseSize('4x2')).toEqual({ cols: 4, rows: 2 })
    for (const bad of ['0x1', '5x1', '1x3', 'x', '', '2x1x']) expect(parseSize(bad)).toBeNull()
  })
})

const sizeOf = (s: { cols: number; rows: number }) => `${s.cols}x${s.rows}`

const own = (kind: string, p: PinView): [string, PinView] => [kind, p]
const KINDS = [
  own('own', PIN_OWN_FAIL),
  own('member', PIN_CRITTER_S),
  own('member big', PIN_CRITTER_L),
  own('feature', PIN_FEATURE_S),
  own('feature big', PIN_FEATURE_L),
  own('page', PIN_PAGE),
  own('record', PIN_RECORD),
  own('account', PIN_ACCOUNT_OK),
  own('account near', PIN_ACCOUNT_NEAR),
  own('account rejected', PIN_ACCOUNT_REJECTED),
]

describe('spanOf, sizesOf and fits', () => {
  it('takes a pin’s own span, else the default of its kind and size', () => {
    expect(spanOf(PIN_APP)).toEqual({ cols: 1, rows: 1 })
    expect(spanOf({ ...PIN_FEATURE_S, cols: undefined, rows: undefined })).toEqual({ cols: 1, rows: 1 })
    expect(spanOf({ ...PIN_FEATURE_L, cols: undefined, rows: undefined })).toEqual({ cols: 2, rows: 2 })
    expect(spanOf({ ...PIN_PAGE, cols: undefined, rows: undefined })).toEqual({ cols: 4, rows: 1 })
  })

  it('lists the sizes the pin carries', () => {
    expect(sizesOf(PIN_ACCOUNT_OK)).toHaveLength(3)
    expect(sizesOf(PIN_PAGE).map(s => s.cols)).toEqual([2, 4])
    expect(sizesOf(PIN_APP)).toEqual([
      { cols: 1, rows: 1 },
      { cols: 1, rows: 2 },
    ])
  })

  it('offers a feature with only a name and a state 1x1 and 2x1', () => {
    const app: PinView = { ...PIN_FEATURE_S, actions: undefined }
    expect(sizesOf(app).map(sizeOf)).toEqual(['1x1', '2x1'])
  })

  it('falls back to the largest offered size', () => {
    const app: PinView = { ...PIN_FEATURE_S, actions: undefined, cols: 2, rows: 2 }
    expect(spanOf(app)).toEqual({ cols: 2, rows: 1 })
    expect(spanOf({ ...PIN_PAGE, actions: undefined, cols: 4, rows: 1 })).toEqual({ cols: 2, rows: 1 })
  })

  it.each(KINDS)('draws more at each offered size of %s', (_kind, pin) => {
    const sizes = sizesOf(pin)
    expect(sizes.length).toBeGreaterThan(0)
    sizes.slice(1).forEach((z, i) => {
      const smaller = sizes[i]
      expect(smaller && drawnOf(pin, z) > drawnOf(pin, smaller)).toBe(true)
    })
  })

  it('draws a 1x1 feature pin as its icon alone, the name in aria-label', () => {
    render(<PinWidget pin={PIN_FEATURE_1X1} />)
    const link = screen.getByRole('link')
    expect(link.getAttribute('aria-label')).toBe(PIN_FEATURE_1X1.label)
    expect(link.textContent).not.toContain(PIN_FEATURE_1X1.label)
    expect(link.style.paddingRight).toBe('')
  })

  it('stacks a 2x2 member’s face above its name', () => {
    render(<PinWidget pin={{ ...PIN_CRITTER_L, cols: 2, rows: 2 }} />)
    const name = screen.getByText(PIN_CRITTER_L.label)
    expect(name.className).not.toContain('truncate')
    expect(name.parentElement?.className).toContain('flex-col')
    expect(name.parentElement?.querySelector('svg')).toBeTruthy()
  })

  it('reserves room for the header buttons on a 2x1 pin with actions, none on 1x1 or a ringed account', () => {
    const { rerender } = render(<PinWidget pin={PIN_PAGE_2X1} />)
    expect(buttonsOf({ cols: 2, rows: 1 })).toBe(0)
    expect(screen.getByRole('link').style.paddingRight).toBe('32px')
    rerender(<PinWidget pin={{ ...PIN_FEATURE_S, cols: 2, rows: 2 }} />)
    expect(screen.getByRole('link').style.paddingRight).toBe('32px')
    rerender(<PinWidget pin={{ ...PIN_PAGE, cols: 4, rows: 1, actions: PIN_PAGE.actions?.slice(0, 1) }} />)
    expect(screen.getByRole('link').style.paddingRight).toBe('60px')
    rerender(<PinWidget pin={{ ...PIN_PAGE, cols: 4, rows: 1 }} />)
    expect(screen.getByRole('link').style.paddingRight).toBe('122px')
    rerender(<PinWidget pin={{ ...PIN_FEATURE_S, cols: 1, rows: 1 }} />)
    expect(screen.getByRole('link').style.paddingRight).toBe('')
    rerender(<PinWidget pin={PIN_ACCOUNT_2X1} />)
    expect(screen.getByRole('link').style.paddingRight).toBe('')
  })
})

describe('PinPeek', () => {
  const critter1x1 = { ...PIN_CRITTER_S, cols: 1, rows: 1 } as const

  afterEach(() => vi.useRealTimers())

  const hover = async (el: HTMLElement) => {
    vi.useFakeTimers()
    await act(async () => void fireEvent.mouseEnter(el))
    await act(async () => void vi.advanceTimersByTime(299))
    expect(screen.queryByRole('tooltip')).toBeNull()
    await act(async () => void vi.advanceTimersByTime(1))
  }

  it('shows a 1x1 feature’s rest and its kind after 300ms of hover, with no +N or Pinned from', async () => {
    render(<PinWidget pin={PIN_OVERFLOW} />)
    expect(screen.queryByRole('tooltip')).toBeNull()
    await hover(screen.getByRole('link'))
    const tip = screen.getByRole('tooltip')
    expect(tip.textContent).toContain('asleep · wakes on need')
    expect(tip.textContent).toContain('Feature pin')
    expect(tip.textContent).not.toContain('Pinned from')
    expect(screen.queryByRole('button', { name: /more/ })).toBeNull()
    expect(screen.getByRole('link').getAttribute('href')).toBe(PIN_OVERFLOW.route)
  })

  it('shows a 1x1 feature’s name in its Peek, where the tile no longer draws it', async () => {
    render(<PinWidget pin={PIN_FEATURE_1X1} />)
    await hover(screen.getByRole('link'))
    expect(screen.getByRole('tooltip').textContent).toContain(PIN_FEATURE_1X1.label)
  })

  it('shows the rest on focus of the widget', async () => {
    vi.useFakeTimers()
    render(<PinWidget pin={PIN_OVERFLOW} />)
    await act(async () => void fireEvent.focus(screen.getByRole('link')))
    await act(async () => void vi.advanceTimersByTime(0))
    expect(screen.getByRole('tooltip').textContent).toContain('Feature pin')
  })

  it('shows a 1x1 critter’s rest and “Member pin”', async () => {
    render(<PinWidget pin={critter1x1} />)
    await hover(screen.getByRole('link'))
    const tip = screen.getByRole('tooltip')
    expect(tip.textContent).toContain('working · #1403')
    expect(tip.textContent).toContain('Member pin')
    expect(tip.textContent).toContain('Sonny')
    expect(screen.getByRole('link').textContent).not.toContain('Sonny')
    expect(tip.textContent).not.toContain('Pinned from')
  })

  it('has no title on the link of a widget with a card', () => {
    render(<PinWidget pin={PIN_OVERFLOW} />)
    expect(screen.getByRole('link').hasAttribute('title')).toBe(false)
  })

  it('keeps the title on a widget without a card', () => {
    render(<PinWidget pin={PIN_PAGE} />)
    expect(screen.getByRole('link').getAttribute('title')).toBe(PIN_PAGE.label)
  })

  it('opens no Peek and adds no fact on a widget that fits', async () => {
    render(<PinWidget pin={PIN_PAGE} />)
    await hover(screen.getByRole('link'))
    await act(async () => void fireEvent.focus(screen.getByRole('link')))
    await act(async () => void vi.advanceTimersByTime(500))
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('is drawn in document.body, outside a clipping wrapper', () => {
    const { container } = render(
      <div className="overflow-hidden">
        <PinWidget pin={PIN_OVERFLOW} open />
      </div>,
    )
    const tip = screen.getByRole('tooltip')
    expect(tip.parentElement).toBe(document.body)
    expect(container.contains(tip)).toBe(false)
    expect(tip.className).toContain('fixed')
  })

  it('closes on Esc', async () => {
    render(<PinWidget pin={PIN_OVERFLOW} open />)
    await act(async () => void fireEvent.keyDown(document, { key: 'Escape' }))
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('shows the long description whole, nothing in it truncated', () => {
    render(<PinWidget pin={PIN_OVERFLOW} open />)
    const tip = screen.getByRole('tooltip')
    expect(tip.textContent).toContain(lineText(PIN_OVERFLOW.body.parts?.[1]))
    expect(tip.querySelector('.truncate')).toBeNull()
  })

  it('draws no Peek in edit mode', () => {
    render(<PinWidget pin={PIN_OVERFLOW} editing open />)
    expect(screen.queryByRole('tooltip')).toBeNull()
  })
})

describe('SizePicker and the trash', () => {
  it('lists the sizes of the kind, marks the current one and keeps 24px targets', () => {
    render(<PinEditBar pin={PIN_CRITTER_S} />)
    const sizes = within(screen.getByRole('group', { name: 'Size' })).getAllByRole('button')
    expect(sizes.map(b => b.textContent)).toEqual(['1x1', '2x1selected', '2x2'])
    for (const t of [...sizes, screen.getByRole('button', { name: 'Remove from Patrol' })])
      expect(t.className).toMatch(/(?:^|\s)(?:size|h)-6!?(?:\s|$)/)
  })

  it('sends pin-size ID COLSxROWS and shows one ✓ in the 24px button in the ok phase', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      render(<SizePicker pin={PIN_CRITTER_S} />)
      const big = screen.getByRole('button', { name: '2x2' })
      await click(big)
      expect(sent()).toEqual([['pin-size', { id: 1, size: '2x2' }]])
      await act(async () => void vi.advanceTimersByTime(1600))
      expect(big.className).toMatch(/(?:^|\s)h-6!(?:\s|$)/)
      expect(big.querySelectorAll('svg')).toHaveLength(1)
      expect(big.querySelector('.sr-only')?.textContent).toBe('2x2')
      expect(big.textContent).toBe('2x2')
    } finally {
      vi.useRealTimers()
    }
  })

  it('is inert with One size on a widget with one', async () => {
    render(<SizePicker pin={{ ...PIN_APP, sizes: [{ cols: 1, rows: 1 }] }} />)
    const one = screen.getByRole('button', { name: 'One size' })
    expect(one.getAttribute('aria-disabled')).toBe('true')
    await click(one)
    expect(sent()).toEqual([])
  })

  it('does not render sizes wider than the grid', () => {
    const wide: PinView = {
      ...PIN_FEATURE_S,
      sizes: [
        { cols: 1, rows: 1 },
        { cols: 2, rows: 1 },
        { cols: 4, rows: 1 },
      ],
    }
    const { unmount } = render(<SizePicker pin={wide} gridCols={3} />)
    expect(screen.queryByText('4x1')).toBeNull()
    expect(screen.getByText('2x1', { exact: false })).toBeTruthy()
    unmount()
    render(<SizePicker pin={wide} gridCols={4} />)
    expect(screen.getByText('4x1')).toBeTruthy()
  })

  it('shows One size when only one size fits the grid', async () => {
    const { unmount } = render(<SizePicker pin={PIN_PAGE} gridCols={4} />)
    expect(screen.getByRole('button', { name: /^4x1/ })).toBeTruthy()
    unmount()
    render(<SizePicker pin={PIN_PAGE} gridCols={2} />)
    expect(screen.queryByRole('button', { name: /^4x1/ })).toBeNull()
    const one = screen.getByRole('button', { name: 'One size' })
    expect(one.getAttribute('aria-disabled')).toBe('true')
    await click(one)
    expect(sent()).toEqual([])
  })

  it('arms on the first click, in fail, and posts unpin on the second', async () => {
    render(<PinEditBar pin={PIN_CRITTER_S} />)
    await click(screen.getByRole('button', { name: 'Remove from Patrol' }))
    const armed = screen.getByRole('button', { name: 'Confirm: Remove from Patrol' })
    expect(armed.className).toContain('t-fail')
    expect(sent()).toEqual([])
    await click(armed)
    expect(sent()).toEqual([['unpin', { id: 1 }]])
  })

  it('disarms the trash on a click elsewhere and after ARM_MS, posting no unpin', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      render(<PinEditBar pin={PIN_CRITTER_L} />)
      await click(screen.getByRole('button', { name: 'Remove from Patrol' }))
      expect(screen.getByRole('button', { name: 'Confirm: Remove from Patrol' })).toBeTruthy()
      await act(async () => void fireEvent.pointerDown(document.body))
      expect(screen.queryByRole('button', { name: 'Confirm: Remove from Patrol' })).toBeNull()

      await click(screen.getByRole('button', { name: 'Remove from Patrol' }))
      await act(async () => void vi.advanceTimersByTime(5000))
      expect(screen.queryByRole('button', { name: 'Confirm: Remove from Patrol' })).toBeNull()
      expect(sent()).toEqual([])
    } finally {
      vi.useRealTimers()
    }
  })

  it('draws the armed trash for the kit', () => {
    render(<PinEditBar pin={PIN_CRITTER_S} armed />)
    expect(screen.getByRole('button', { name: 'Confirm: Remove from Patrol' })).toBeTruthy()
  })
})

describe('account widget', () => {
  it.each([
    [PIN_ACCOUNT_OK, 'patrol', 'ready'],
    [PIN_ACCOUNT_NEAR, 'work', 'not ready'],
    [PIN_ACCOUNT_REJECTED, 'work', 'not ready'],
  ])('draws the profile, its words and every window of pin $id', (pin, profile, ready) => {
    render(<PinWidget pin={{ ...pin, cols: 4, rows: 2 }} open />)
    const tip = within(screen.getByRole('tooltip'))
    expect(tip.getByText(pin.label)).toBeTruthy()
    expect(tip.queryByText('Account pin')).toBeNull()
    expect(screen.getByText(profile)).toBeTruthy()
    expect(screen.getByText(ready)).toBeTruthy()
    expect(screen.getAllByText(/^\d+%$/)).toHaveLength(3)
  })

  it('draws a ring per window at 2x1: percent, label and raw name', () => {
    const { container } = render(<PinWidget pin={PIN_ACCOUNT_2X1} />)
    const rings = [...container.querySelectorAll<HTMLElement>('[data-ring]')]
    expect(rings.map(r => r.textContent)).toEqual(['5h38', '7d12'])
    expect(rings.map(r => r.getAttribute('title'))).toEqual(['five_hour', 'seven_day'])
    expect(screen.queryByText('live')).toBeNull()
    expect(container.querySelector('[role="meter"], .rounded-full.bg-line')).toBeNull()
  })

  it.each([
    [1, PIN_ACCOUNT_SEVEN],
    [2, PIN_ACCOUNT_2X1],
  ] as const)('centers the rings as one group at %i windows', (n, pin) => {
    const { container } = render(<PinWidget pin={pin} />)
    const rings = container.querySelectorAll<HTMLElement>('[data-ring]')
    expect(rings).toHaveLength(n)
    const row = rings[0]?.parentElement
    expect(row?.className).toContain('justify-center-safe')
    expect(row?.className).not.toContain('flex-1')
    expect(row?.className).toMatch(/\bgap-\d/)
    expect(row?.className).not.toContain('justify-between')
  })

  it('draws the state word right after the profile name at 2x1 when it is not ok, the other windows in the Peek', () => {
    const { container } = render(<PinWidget pin={PIN_ACCOUNT_2X1_FOUR} />)
    const rings = [...container.querySelectorAll<HTMLElement>('[data-ring]')]
    expect(rings.map(r => r.getAttribute('data-ring'))).toEqual(['5h', '7d'])
    const word = screen.getByText('not ready')
    expect(word.className).toContain('t-fail')
    const name = screen.getByText('work')
    expect(word.parentElement?.parentElement).toBe(name.parentElement)
    expect(name.compareDocumentPosition(word)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(rings[0]?.compareDocumentPosition(name)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(screen.queryByText('Opus 7d')).toBeNull()
    cleanup()
    const open = render(<PinWidget pin={PIN_ACCOUNT_2X1_FOUR} open />)
    const tip = within(screen.getByRole('tooltip'))
    expect(tip.getByText('Fable 7d')).toBeTruthy()
    expect(tip.getByText('Opus 7d')).toBeTruthy()
    expect(tip.getByText('not ready')).toBeTruthy()
    expect(open.container.querySelectorAll('[data-ring]')).toHaveLength(2)
    cleanup()
    render(<PinWidget pin={{ ...PIN_ACCOUNT_REJECTED, cols: 2, rows: 1 }} />)
    expect(screen.getByText('not live')).toBeTruthy()
    expect(screen.queryByText('not ready')).toBeNull()
  })

  it('keeps the bars at 4x1 and 4x2 and draws no rings', () => {
    for (const [cols, rows] of [
      [4, 1],
      [4, 2],
    ] as const) {
      const { container } = render(<PinWidget pin={{ ...PIN_ACCOUNT_2X1, cols, rows }} />)
      expect(container.querySelector('[data-ring]')).toBeNull()
      cleanup()
    }
    render(<PinWidget pin={{ ...PIN_ACCOUNT_2X1, cols: 4, rows: 2 }} />)
    expect(screen.getByText('12%')).toBeTruthy()
    expect(screen.queryByText('Fable 7d')).toBeNull()
  })

  it.each([
    [2, 1],
    [4, 2],
  ] as const)('keeps Fable in the Peek, 7d and Fable only, at %ix%i', (cols, rows) => {
    const bare = { ...PIN_ACCOUNT_SEVEN, cols, rows }
    render(<PinWidget pin={bare} />)
    expect(screen.queryByText('Fable 7d')).toBeNull()
    cleanup()
    render(<PinWidget pin={bare} open />)
    const label = within(screen.getByRole('tooltip')).getByText('Fable 7d')
    expect(label.className).toContain('w-14')
    expect(label.parentElement?.textContent).toBe('Fable 7d4%')
    expect(screen.getAllByText('Fable 7d')).toHaveLength(1)
  })

  it('cuts by line: 4x2 draws four lines and the rest is in the Peek, 4x1 one line per profile', () => {
    const { container } = render(<PinWidget pin={{ ...PIN_ACCOUNT_OK, cols: 4, rows: 2 }} />)
    expect(container.querySelectorAll('.tabular-nums')).toHaveLength(4)
    expect(container.textContent).toContain('5h resets 14:20:00 · account 3f2a9c1e')
    expect(container.textContent).not.toContain('Fable')
    cleanup()
    render(<PinWidget pin={{ ...PIN_ACCOUNT_OK, cols: 4, rows: 1 }} />)
    const line = document.querySelector('.tabular-nums')
    expect(line?.textContent).toBe('live · ready · 5h 38% · 7d 12%')
    expect(document.body.textContent).not.toContain('work')
  })

  it('draws the profile name whole on its own row under the rings at 2x1, the menu room on the rings row', () => {
    for (const [pin, text] of [
      [PIN_ACCOUNT_2X1, 'patrol'],
      [PIN_ACCOUNT_2X1_FOUR, 'work'],
    ] as const) {
      const { container } = render(<PinWidget pin={pin} />)
      const name = [...container.querySelectorAll<HTMLElement>('.truncate')].find(e => e.textContent === text)
      expect(name?.className).toContain('shrink-0')
      const caption = name?.parentElement?.parentElement
      expect(caption?.className).toContain('text-time')
      expect(caption?.querySelector('.lucide-gauge')).toBeTruthy()
      expect(screen.getByRole('link').style.paddingRight).toBe('')
      const ring = container.querySelector<HTMLElement>('[data-ring]')
      expect(ring?.parentElement?.className).toContain('pr-[18px]')
      expect(name && ring?.compareDocumentPosition(name)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      expect(name?.closest('[class*="pr-["]')).toBeNull()
      cleanup()
    }
  })

  it('centres the rings over the caption at 2x1 without ⋯', () => {
    const { container } = render(<PinWidget pin={{ ...PIN_ACCOUNT_2X1, actions: undefined }} />)
    expect(container.querySelector('[data-ring]')?.parentElement?.className).not.toContain('pr-')
  })

  it('draws the profile of claude/NAME alone at 4x1', () => {
    render(<PinWidget pin={{ ...PIN_ACCOUNT_NEAR, cols: 4, rows: 1 }} />)
    expect(document.querySelector('.tabular-nums')?.textContent).toMatch(/^live · not ready · 5h 91%/)
    expect(document.body.textContent).not.toContain('patrol')
  })

  const dots = () => [...document.querySelectorAll('.dot')].map(d => d.className.match(/t-\w+/)?.[0])

  it('draws the claude summary at 2x1 as a dot per profile and the version, the rows in the Peek', () => {
    render(<PinWidget pin={PIN_ACCOUNT_THREE_2X1} />)
    expect(document.querySelector('.tabular-nums')?.textContent).toBe('pwe2.1.4')
    expect(dots()).toEqual(['t-done', 't-fail', 't-idle'])
    expect(document.querySelector('[data-ring]')).toBeNull()
    cleanup()
    render(<PinWidget pin={PIN_ACCOUNT_THREE_2X1} open />)
    expect(screen.getByRole('tooltip').textContent).toContain('work not live · ready')
  })

  it('draws the claude summary at 4x1 as a pair of dots live and ready per profile', () => {
    render(<PinWidget pin={{ ...PIN_ACCOUNT_THREE, cols: 4, rows: 1 }} />)
    expect(document.querySelector('.tabular-nums')?.textContent).toBe('patrolworkextra')
    expect(dots()).toEqual(['t-done', 't-done', 't-fail', 't-done', 't-done', 't-idle'])
    expect(document.querySelectorAll('.tabular-nums')).toHaveLength(1)
  })

  it('draws the claude summary at 4x2 as a row per profile with live and ready, then the caption', () => {
    render(<PinWidget pin={PIN_ACCOUNT_THREE} />)
    const rows = [...document.querySelectorAll('.tabular-nums')].map(n => n.textContent)
    expect(rows.slice(0, 3)).toEqual(['patrol live · ready', 'work not live · ready', 'extra live · not ready'])
    expect(rows[3]).toBe('claude 2.1.4')
    expect(screen.getByText('not live').className).toContain('t-fail')
    expect(screen.getByText('not ready').className).toContain('t-idle')
  })

  it('shows the tone of the worst profile on the icon and the widget', () => {
    const tone = (pin: PinView) => {
      const { container } = render(<PinWidget pin={{ ...pin, cols: 4, rows: 1 }} />)
      const icon = container.querySelector('.lucide-gauge')
      const out = [icon?.getAttribute('class') ?? '', icon?.closest('.rounded-xl')?.className ?? '']
      cleanup()
      return out
    }
    expect(tone(PIN_ACCOUNT_REJECTED)).toEqual([
      expect.stringContaining('text-[var(--t)]'),
      expect.stringContaining('t-fail'),
    ])
    expect(tone(PIN_ACCOUNT_NEAR)[1]).toContain('t-work')
    expect(tone(PIN_ACCOUNT_OK)[1]).toContain('t-done')
  })

  it('keeps the head out of a 2x1 account Peek', () => {
    render(<PinWidget pin={PIN_ACCOUNT_2X1} />)
    expect(screen.queryByText('live')).toBeNull()
    cleanup()
    render(<PinWidget pin={PIN_ACCOUNT_2X1} open />)
    const tip = screen.getByRole('tooltip')
    expect(within(tip).getByText('claude/patrol')).toBeTruthy()
    expect(within(tip).getByText('live')).toBeTruthy()
    expect(within(tip).getByText('seen 2m ago')).toBeTruthy()
    expect(tip.textContent).not.toMatch(/38%|12%|Account pin/)
  })
})

describe('widget actions', () => {
  const REFRESH = { cmd: 'refresh', args: { jobs: ['jira'] }, label: 'Refresh' }
  const OWN = { cmd: 'plugins', label: 'Plugins' }
  const pin = (cols: PinView['cols'], rows: PinView['rows']): PinView => ({
    ...PIN_ACCOUNT_OK,
    cols,
    rows,
    sizes: [
      { cols: 1, rows: 1 },
      { cols: 2, rows: 1 },
      { cols: 4, rows: 1 },
    ],
    actions: [REFRESH, OWN],
  })

  it('draws only the ⋯ menu on 2x1 and both buttons on 4x1', async () => {
    const plain = withBody(pin(2, 1), { parts: [{ kind: 'line', spans: [{ text: 'no usage seen yet' }] }] })
    render(<PinWidget pin={plain} />)
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Plugins' })).toBeNull()
    const more = screen.getByRole('button', { name: 'More' })
    await act(async () => void fireEvent.pointerDown(more, { button: 0, ctrlKey: false }))
    const menu = within(screen.getByRole('menu'))
    expect(menu.getByText('Plugins')).toBeTruthy()
    await click(menu.getByText('Refresh claude/patrol · 1 job'))
    expect(sent()).toEqual([['refresh', { jobs: ['jira'] }]])
    cleanup()
    render(<PinWidget pin={pin(4, 1)} />)
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Plugins' })).toBeTruthy()
  })

  it('draws no button beside the rings at 2x1: Refresh sits in ⋯, which is smaller', async () => {
    render(<PinWidget pin={pin(2, 1)} />)
    expect(screen.getByText('7d')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
    const more = screen.getByRole('button', { name: 'More' })
    expect(more.className).toContain('size-5')
    await act(async () => void fireEvent.pointerDown(more, { button: 0, ctrlKey: false }))
    expect(within(screen.getByRole('menu')).getByText('Refresh claude/patrol · 1 job')).toBeTruthy()
  })

  it('draws no button on 1x1, only ⋯', () => {
    render(<PinWidget pin={pin(1, 1)} />)
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
    expect(screen.getByRole('button', { name: 'More' })).toBeTruthy()
  })

  it('lists every action in ⋯, runs a command from it and does not follow the link', async () => {
    render(<PinWidget pin={pin(1, 1)} />)
    const link = screen.getByRole('link')
    const follow = vi.fn()
    link.addEventListener('click', follow)
    const more = screen.getByRole('button', { name: 'More' })
    await act(async () => void fireEvent.pointerDown(more, { button: 0, ctrlKey: false }))
    const menu = within(screen.getByRole('menu'))
    expect(menu.getByText('Refresh claude/patrol · 1 job')).toBeTruthy()
    await click(menu.getByText('Plugins'))
    expect(sent()).toEqual([['plugins', undefined]])
    expect(follow).not.toHaveBeenCalled()
  })

  it('ends ⋯ with Unpin from Patrol, which sends unpin with the pin id', async () => {
    render(<PinWidget pin={pin(1, 1)} />)
    await act(
      async () =>
        void fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false }),
    )
    const rows = within(screen.getByRole('menu')).getAllByText(/Refresh|Plugins|Unpin/)
    expect(rows.map(r => r.textContent)).toEqual(['Refresh claude/patrol · 1 job', 'Plugins', 'Unpin from Patrol'])
    await click(within(screen.getByRole('menu')).getByText('Unpin from Patrol'))
    expect(sent()).toEqual([['unpin', { id: PIN_ACCOUNT_OK.id }]])
  })

  it('counts the jobs of a refresh', async () => {
    render(<PinWidget pin={{ ...pin(1, 1), actions: [{ ...REFRESH, args: { jobs: ['a', 'b'] } }] }} />)
    await act(
      async () =>
        void fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false }),
    )
    expect(within(screen.getByRole('menu')).getByText('Refresh claude/patrol · 2 jobs')).toBeTruthy()
  })

  describe('Peek', () => {
    afterEach(() => vi.useRealTimers())

    const widget = <PinWidget pin={{ ...PIN_OVERFLOW, cols: 2, rows: 1 }} />
    const hover = async (el: HTMLElement) => {
      vi.useFakeTimers()
      await act(async () => void fireEvent.mouseEnter(el))
      await act(async () => void vi.advanceTimersByTime(400))
    }

    it('opens on hover of the widget', async () => {
      render(widget)
      await hover(screen.getByRole('link'))
      expect(screen.getByRole('tooltip')).toBeTruthy()
    })

    it('stays closed while ⋯ is open and opens again after it closes', async () => {
      render(widget)
      await act(
        async () =>
          void fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false }),
      )
      await hover(screen.getByRole('link'))
      expect(screen.queryByRole('tooltip')).toBeNull()
      await act(async () => void fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' }))
      await act(async () => void fireEvent.pointerLeave(screen.getByRole('button', { name: 'More' })))
      await hover(screen.getByRole('link'))
      expect(screen.getByRole('tooltip')).toBeTruthy()
    })

    it('stays closed on hover of the ⋯ button and on focus of ⋯', async () => {
      render(widget)
      await hover(screen.getByRole('link'))
      expect(screen.getByRole('tooltip')).toBeTruthy()
      await act(async () => void fireEvent.pointerEnter(screen.getByRole('button', { name: 'More' })))
      expect(screen.queryByRole('tooltip')).toBeNull()
      await act(async () => void fireEvent.pointerLeave(screen.getByRole('button', { name: 'More' })))
      await act(async () => void fireEvent.focus(screen.getByRole('button', { name: 'More' })))
      await hover(screen.getByRole('link'))
      expect(screen.queryByRole('tooltip')).toBeNull()
    })
  })

  it('draws nothing without actions or while editing', () => {
    render(<PinWidget pin={{ ...pin(4, 1), actions: undefined }} />)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    cleanup()
    render(<PinWidget pin={pin(4, 1)} editing />)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
  })

  it('takes actions from the served pin', () => {
    const [p, q] = pinsOf(view([served({ actions: [REFRESH] }), served({ id: 2 })]))
    expect(p?.actions).toEqual([REFRESH])
    expect(q?.actions).toBeUndefined()
  })
})

describe('PinCatalog', () => {
  const pick = async (name: RegExp) => await act(async () => void fireEvent.click(screen.getByRole('option', { name })))

  it('lists the widgets as tiles with a hint and no settings before a click', () => {
    render(<PinCatalog pins={CATALOG_FEATURE} />)
    expect(screen.getAllByRole('option')).toHaveLength(CATALOG_FEATURE.length)
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.getByText(/Click one to pick/)).toBeTruthy()
    expect(screen.queryByLabelText(/^Size of /)).toBeNull()
    expect(screen.queryByLabelText(/^Page of /)).toBeNull()
    expect(screen.queryByTitle(/^Pin to /)).toBeNull()
    expect(screen.queryByRole('button', { name: /Remove|Unpin/ })).toBeNull()
    expect(sent()).toEqual([])
  })

  it('opens one bar for the selected widget and sends nothing on a pinned one', async () => {
    render(<PinCatalog pins={CATALOG_FEATURE} />)
    await pick(/^Checks, /)
    expect(screen.getAllByLabelText(/^Size of /)).toHaveLength(1)
    expect(screen.getAllByTitle('Pin to Patrol')).toHaveLength(1)
    await act(async () => void fireEvent.click(screen.getByTitle('Pin to Patrol')))
    expect(sent()).toEqual([
      ['pin', { route: 'patrol/feature/docker/checks', widget: 'page', size: '4x1', page: 'patrol' }],
    ])
    await act(async () => void fireEvent.click(screen.getAllByRole('option')[0]))
    const held = screen.getByTitle('Already in Patrol')
    expect(held.getAttribute('aria-disabled')).toBe('true')
    await act(async () => void fireEvent.click(held))
    expect(sent()).toHaveLength(1)
  })

  it('pins an own pin by its widget', async () => {
    render(<PinCatalog pins={CATALOG_OWN} />)
    await pick(/^sample · Open findings, 1x1/)
    await act(async () => void fireEvent.click(screen.getByTitle('Pin to Patrol')))
    expect(sent()).toEqual([
      ['pin', { route: 'patrol/feature/sample', widget: 'open-findings', size: '1x1', page: 'patrol' }],
    ])
  })

  it('keeps each widget’s size apart', async () => {
    render(<PinCatalog pins={CATALOG_FEATURE} />)
    await pick(/^Checks, /)
    await act(async () => void fireEvent.change(screen.getByLabelText(/^Size of /), { target: { value: '2x1' } }))
    await act(async () => void fireEvent.click(screen.getAllByRole('option')[0]))
    const first = CATALOG_FEATURE[0]
    expect(screen.getByLabelText(/^Size of /)).toHaveProperty('value', `${first.cols}x${first.rows}`)
    await pick(/^Checks, /)
    expect(screen.getByLabelText(/^Size of /)).toHaveProperty('value', '2x1')
  })

  it('pins on the page picked, and holds the icon only where it is pinned already', async () => {
    render(<PinCatalog pins={[{ ...CATALOG_FEATURE[1], pinnedOn: ['patrol', 'issues'] }]} />)
    await pick(/^Checks, /)
    expect(screen.getByTitle('Already in Patrol')).toBeTruthy()
    await act(async () => void fireEvent.change(screen.getByLabelText(/^Page of /), { target: { value: 'issues' } }))
    expect(screen.getByTitle('Already in Issues')).toBeTruthy()
    await act(async () => void fireEvent.change(screen.getByLabelText(/^Page of /), { target: { value: 'tasks' } }))
    await act(async () => void fireEvent.click(screen.getByTitle('Pin to Tasks')))
    expect(sent()).toEqual([
      ['pin', { route: 'patrol/feature/docker/checks', widget: 'page', size: '4x1', page: 'tasks' }],
    ])
  })

  it('names the selected widget in the bar, at 1x1 too', async () => {
    render(<PinCatalog pins={[{ ...CATALOG_FEATURE[1], cols: 1, rows: 1, sizes: [{ cols: 1, rows: 1 }] }]} />)
    await pick(/^Checks, /)
    expect(screen.getByText('checks')).toBeTruthy()
  })

  it('pins at the size picked', async () => {
    render(<PinCatalog pins={CATALOG_FEATURE.slice(1)} />)
    await pick(/^Checks, /)
    await act(async () => void fireEvent.change(screen.getByLabelText(/^Size of /), { target: { value: '2x1' } }))
    await act(async () => void fireEvent.click(screen.getByTitle('Pin to Patrol')))
    expect(sent()).toEqual([
      ['pin', { route: 'patrol/feature/docker/checks', widget: 'page', size: '2x1', page: 'patrol' }],
    ])
  })

  it('redraws a widget at the size picked and sends nothing', async () => {
    render(<PinCatalog pins={CATALOG_FEATURE.slice(0, 1)} />)
    const widget = () => screen.getByRole('option', { name: /, \d+x\d+$/ })
    expect(widget().className).toContain('col-span-2')
    await act(async () => void fireEvent.click(widget()))
    await act(async () => void fireEvent.change(screen.getByLabelText(/^Size of /), { target: { value: '2x2' } }))
    expect(widget().className).toContain('row-span-2')
    expect(sent()).toEqual([])
  })
})

describe('featureCatalog and memberCatalog', () => {
  const route = 'patrol/feature/sample'
  const pin_catalog = [
    served({ id: -1, route }),
    served({ id: -2, route, widget: 'open-findings', name: 'Open findings', label: 'sample · Open findings' }),
    served({ id: -3, route, widget: 'last-check', name: 'Last check', broken: 'turned off by you: sample' }),
    served({ id: -4, route: 'patrol/feature/claude/work', label: '' }),
    served({ id: -5, route: 'patrol/critters/steward', kind: 'member', widget: 'member', label: 'Sonny' }),
  ]

  it('lists the default pin, then the own ones, without a broken one, each named, unpinned', () => {
    const pins = featureCatalog('sample', { pin_catalog })
    expect(pins.map(p => [p.id, p.name, p.pinned])).toEqual([
      [-1, 'sample', false],
      [-2, 'Open findings', false],
    ])
    expect(featureCatalog('gone', { pin_catalog })).toEqual([])
    expect(featureCatalog('sample', {})).toEqual([])
  })

  it('keeps a sub-feature name as one route segment and labels the pin with it', () => {
    const want = { route: '#/patrol/feature/claude%2Fwork', label: 'claude/work', kind: 'feature', name: 'claude/work' }
    expect(featureCatalog('claude/work', { pin_catalog })).toMatchObject([{ ...want, pinned: false }])
    const pins = view([served({ id: 3, route: 'patrol/feature/claude/work' })])
    expect(featureCatalog('claude/work', { pins, pin_catalog })[0].pinned).toBe(true)
  })

  it('marks a widget pinned by its route and widget, not its route alone', () => {
    const pins = view([served({ id: 1, route, widget: 'open-findings' })])
    expect(featureCatalog('sample', { pins, pin_catalog }).map(p => p.pinned)).toEqual([false, true])
  })

  it('gives a member its critter widget', () => {
    expect(memberCatalog('steward', { pin_catalog })).toMatchObject([
      { kind: 'member', route: '#/patrol/critters/steward', pinned: false, name: 'steward' },
    ])
  })
})

const ORDER = PINS_EACH.map(p => p.id)

const block = (over: Partial<Parameters<typeof PinsBlock>[0]> = {}) => (
  <PinsBlock pins={PINS_EACH} order={ORDER} place="top" fold="folds" {...over} />
)

describe('PinsBlock', () => {
  it('opens edit mode with the pencil', () => {
    const onEdit = vi.fn()
    render(block({ onEdit }))
    fireEvent.click(screen.getByRole('button', { name: 'Edit pins' }))
    expect(onEdit).toHaveBeenCalledTimes(1)
  })

  it('lays the pins out on a grid of 6 square columns with col-span and row-span', () => {
    const { container } = render(block({ fold: 'static' }))
    const grid = container.querySelector('[class*="grid-cols-6"]')
    expect(grid).toBeTruthy()
    expect(grid?.className).toContain('auto-rows-[var(--cell)]')
    expect(grid?.className).not.toContain('auto-rows-[56px]')
    expect(grid?.className).toContain('[--cell:min(64px,')
    expect(grid?.className).toContain('max-w-[430px]')
    expect(grid?.parentElement?.className).toContain('@container')
    const boxes = [...document.querySelectorAll('.grid a')].map(a => a.parentElement?.parentElement?.className ?? '')
    expect(boxes[0]).toContain('col-span-2')
    expect(boxes[2]).toContain('row-span-2')
    expect(boxes[4]).toContain('col-span-4')
  })

  it('puts app and user, 1x1 each, in one row', () => {
    render(block({ pins: [PIN_APP, PIN_USER] }))
    for (const a of document.querySelectorAll('.grid a'))
      expect(a.parentElement?.parentElement?.className).toContain('col-span-1')
  })

  it('gives a pin from the server its own col-span and row-span, a size not offered drawing at the largest', () => {
    const pins = pinsOf(
      view([
        served({ id: 1, cols: 1, rows: 1 }),
        served({ id: 2, cols: 2, rows: 2 }),
        served({
          id: 3,
          kind: 'page',
          widget: 'page',
          route: 'patrol/deliveries',
          cols: 4,
          rows: 1,
          sizes: ['2x1', '4x1'],
          actions: [
            { cmd: 'refresh', args: { jobs: ['deliveries'] }, label: 'Refresh' },
            { cmd: 'plugins', label: 'Plugins' },
          ],
        }),
      ]),
    )
    render(block({ pins, fold: 'static' }))
    const boxes = [...document.querySelectorAll('.grid a')].map(a => a.parentElement?.parentElement?.className ?? '')
    expect(boxes[0]).toMatch(/col-span-1.*row-span-1/)
    expect(boxes[1]).toMatch(/col-span-2.*row-span-1/)
    expect(boxes[2]).toMatch(/col-span-4.*row-span-1/)
  })

  it('offers a served feature with only a name and a state 1x1 and 2x1', () => {
    const [p] = pinsOf(view([served({ cols: 2, rows: 2, sizes: ['1x1', '2x1', '2x2'] })]))
    expect(p && sizesOf(p).map(sizeOf)).toEqual(['1x1', '2x1'])
    expect(p && sizeOf(spanOf(p))).toBe('2x1')
  })

  it('shows the grid, no ▲▼ or S/L, Place, Fold and Done in edit mode, and Done and Esc call onDone', () => {
    const onDone = vi.fn()
    render(block({ editing: true, onDone }))
    expect(screen.getAllByRole('option')).toHaveLength(PINS_EACH.length)
    expect(screen.queryByRole('button', { name: 'Move up' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Move down' })).toBeNull()
    expect(screen.getByRole('group', { name: 'Place' })).toBeTruthy()
    expect(screen.getByRole('group', { name: 'Fold' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onDone).toHaveBeenCalledTimes(2)
  })

  it('shows the size picker and trash of the selected widget only', async () => {
    render(block({ editing: true }))
    expect(screen.queryByRole('group', { name: 'Size' })).toBeNull()
    await click(screen.getAllByRole('option')[0])
    expect(screen.getByRole('toolbar', { name: 'Edit Sonny' })).toBeTruthy()
    expect(screen.getByRole('group', { name: 'Size' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Remove from Patrol' })).toBeTruthy()
  })

  it('posts pin-order once on drop, with every id, a broken pin in place, and nothing while moving', async () => {
    render(block({ editing: true, order: [1, 9, 2, 3, 4, 5, 6] }))
    await act(async () => reorder.move([3, 1, 2, 4, 5, 6]))
    expect(sent()).toEqual([])
    await act(async () => reorder.drop(3))
    expect(sent()).toEqual([['pin-order', { ids: [3, 9, 1, 2, 4, 5, 6] }]])
  })

  it('selects the nearest widget by an arrow in Bridge and moves the selected one with ⇧', async () => {
    onTestFinished(stubLayout())
    render(
      <PanelContext.Provider value={false}>
        {block({ editing: true, order: [1, 9, 2, 3, 4, 5, 6] })}
      </PanelContext.Provider>,
    )
    const [first] = screen.getAllByRole('option')
    const [a, b, c, ...rest] = PINS_EACH.map(p => p.id)
    const press = (code: string, shiftKey = false) =>
      act(async () => void fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, shiftKey }))
    const at = () => document.activeElement?.getAttribute('data-pin')
    const selected = () => screen.getAllByRole('option', { selected: true }).map(o => o.getAttribute('data-pin'))
    first.focus()
    await press('ArrowDown')
    expect([at(), selected()]).toEqual([String(b), [String(b)]])
    expect(sent()).toEqual([])
    await press('ArrowDown', true)
    expect([at(), selected()]).toEqual([String(b), [String(b)]])
    expect(sent()).toEqual([['pin-order', { ids: [a, 9, c, b, ...rest] }]])
    await press('ArrowUp')
    expect([at(), selected()]).toEqual([String(c), [String(c)]])
  })

  it('posts nothing when a widget is dropped where it was', async () => {
    render(block({ editing: true }))
    await act(async () => reorder.drop(1))
    expect(sent()).toEqual([])
  })

  it('posts pins-place and pins-fold from the segments', async () => {
    render(block({ editing: true }))
    await click(screen.getByRole('button', { name: 'Bottom' }))
    await click(screen.getByRole('button', { name: 'Static' }))
    expect(sent()).toEqual([
      ['pins-place', { place: 'bottom' }],
      ['pins-fold', { fold: 'static' }],
    ])
  })

  it('keeps every edit-mode target at 24px or more', async () => {
    render(block({ editing: true }))
    await click(screen.getAllByRole('option')[0])
    const targets = [
      screen.getByRole('button', { name: 'Remove from Patrol' }),
      screen.getByRole('button', { name: 'Bottom' }),
      screen.getByRole('button', { name: 'Done' }),
    ]
    for (const t of targets) expect(t.className).toMatch(/(?:^|\s)(?:size|h)-6!?(?:\s|$)/)
  })

  it('reacts to Esc only while editing', () => {
    const onDone = vi.fn()
    render(block({ onDone }))
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onDone).not.toHaveBeenCalled()
  })

  it('folds Pins block on header click: folds collapses by click, static does not', () => {
    const { rerender } = render(block({ pins: PINS_MANY }))
    expect(document.querySelectorAll('.grid a')).toHaveLength(PINS_MANY.length)
    fireEvent.click(screen.getByRole('button', { name: /Pins/ }))
    expect(document.querySelectorAll('.grid a')).toHaveLength(0)
    fireEvent.click(screen.getByRole('button', { name: /Pins/ }))
    expect(document.querySelectorAll('.grid a')).toHaveLength(PINS_MANY.length)
    rerender(block({ pins: PINS_MANY, fold: 'static' }))
    expect(screen.queryByRole('button', { name: /Pins/ })).toBeNull()
    expect(document.querySelectorAll('.grid a')).toHaveLength(PINS_MANY.length)
  })

  it('titles the block like the other panel sections, with the count', () => {
    render(block())
    const title = screen.getByText('Pins', { selector: 'h2 span' })
    expect(title.className).toContain('uppercase')
    expect(title.className).toContain('tracking-wide')
    expect(title.closest('header')?.textContent).toBe('Pins' + PINS_EACH.length)
  })

  it('hides the pencil until the block is given a way to edit', () => {
    render(block())
    expect(screen.queryByRole('button', { name: 'Edit pins' })).toBeNull()
  })

  it('draws the empty block', () => {
    render(block({ pins: PINS_NONE }))
    expect(screen.getByText('Nothing pinned yet. Pin a widget from a feature or member page.')).toBeTruthy()
    expect(document.querySelector('.grid a')).toBeNull()
  })
})

describe('PinsWidget', () => {
  it('is a grid of 6 columns showing every pin, and has no Open link', () => {
    const { container } = render(<PinsWidget pins={PINS_MANY} />)
    expect(container.querySelector('[class*="grid-cols-6"]')).toBeTruthy()
    expect(container.querySelector('[class*="auto-rows-[56px]"]')).toBeNull()
    expect(container.querySelectorAll('[class*="grid-cols-6"] a')).toHaveLength(PINS_MANY.length)
    expect(screen.queryByRole('link', { name: /^Open/ })).toBeNull()
  })

  it('spans 4x1 and 2x2 on the 6 columns', () => {
    render(
      <PinsWidget
        pins={[
          { ...PIN_PAGE, id: 1, cols: 4, rows: 1 },
          { ...PIN_FEATURE_L, id: 2, cols: 2, rows: 2 },
        ]}
      />,
    )
    const [wide, big] = [...document.querySelectorAll('.grid a')].map(
      a => a.parentElement?.parentElement?.className ?? '',
    )
    expect(wide).toMatch(/col-span-4.*row-span-1/)
    expect(big).toMatch(/col-span-2.*row-span-2/)
  })

  it('shows every pin without a fold in mode full', () => {
    render(<PinsWidget mode="full" pins={PINS_MANY} />)
    expect(document.querySelectorAll('.grid a')).toHaveLength(PINS_MANY.length)
    expect(screen.queryByText(/· All/)).toBeNull()
  })

  it('says so when nothing is pinned', () => {
    render(<PinsWidget pins={PINS_NONE} />)
    expect(screen.getByText(/Nothing pinned yet/)).toBeTruthy()
  })

  it('opens edit mode with the pencil in compact mode only', () => {
    const onEdit = vi.fn()
    const { rerender } = render(<PinsWidget pins={PINS_EACH} onEdit={onEdit} />)
    fireEvent.click(screen.getByRole('button', { name: 'Edit pins' }))
    expect(onEdit).toHaveBeenCalledTimes(1)
    rerender(<PinsWidget pins={PINS_EACH} mode="full" onEdit={onEdit} editing />)
    expect(screen.queryByRole('button', { name: 'Edit pins' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
  })

  it('draws every widget on the grid in edit mode, and Done and Esc call onDone', () => {
    const onDone = vi.fn()
    const { container } = render(
      <PinsWidget pins={PINS_MANY} order={PINS_MANY.map(p => p.id)} editing onDone={onDone} />,
    )
    expect(screen.getAllByRole('option')).toHaveLength(PINS_MANY.length)
    expect(container.querySelector('[class*="grid-cols-6"]')).toBeTruthy()
    expect(container.querySelector('[class*="auto-rows-[56px]"]')).toBeNull()
    expect(container.querySelector('a')).toBeNull()
    expect(screen.getByRole('group', { name: 'Place' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onDone).toHaveBeenCalledTimes(2)
  })

  it('posts order, unpin, place and fold from its widgets and settings', async () => {
    render(<PinsWidget pins={PINS_EACH} order={[1, 9, 3, 2, 4, 5, 6]} place="bottom" fold="static" editing />)
    await act(async () => reorder.move([2, 1, 3, 4, 5, 6]))
    await act(async () => reorder.drop(2))
    await click(screen.getAllByRole('option')[2])
    await click(screen.getByRole('button', { name: 'Remove from Patrol' }))
    await click(screen.getByRole('button', { name: 'Confirm: Remove from Patrol' }))
    await click(screen.getByRole('button', { name: 'Top' }))
    await click(screen.getByRole('button', { name: 'Folds' }))
    expect(sent()).toEqual([
      ['pin-order', { ids: [2, 9, 1, 3, 4, 5, 6] }],
      ['unpin', { id: 3 }],
      ['pins-place', { place: 'top' }],
      ['pins-fold', { fold: 'folds' }],
    ])
  })

  it('reacts to Esc only while editing', () => {
    const onDone = vi.fn()
    render(<PinsWidget pins={PINS_EACH} onDone={onDone} />)
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onDone).not.toHaveBeenCalled()
  })
})

describe('PinsSkeleton', () => {
  it('keeps one height', () => {
    const { container } = render(<PinsSkeleton />)
    expect(container.firstElementChild?.className).toContain('h-[8.5rem]')
  })
})
