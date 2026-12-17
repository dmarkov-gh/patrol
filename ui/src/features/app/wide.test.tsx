import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { PatrolBlockPage, PatrolWide } from './wide'

import type { Board, InstructionRow, PinsView } from '../../sdk'

const live = vi.hoisted((): { base?: Board; board?: Board } => ({}))
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const health = { b: null, connected: true, stale: false, update: undefined }
  return { ...real, useHealth: () => health, useBoard: () => live.board }
})

// Plain functions, not spies: a spy tracks the promise it returns, and a rejection then counts as unhandled.
const fetched = vi.hoisted((): { cards: string[]; answer: object } => ({ cards: [], answer: {} }))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getCard: (name: string) => {
    fetched.cards.push(name)
    return Promise.resolve(fetched.answer)
  },
  getDeliveries: () => Promise.resolve([]),
  getSubscriptions: () => Promise.resolve([]),
  getJournal: () => Promise.resolve([]),
}))

beforeEach(() => {
  fetched.cards = []
  live.board = live.base ??= testBoard({ causes: [], errors: [], mechanic_run: undefined })
  vi.spyOn(globalThis, 'fetch').mockImplementation(() => new Promise(() => {}))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

const row = (id: number, over: Partial<InstructionRow> = {}): InstructionRow => ({
  id,
  text: `Text of ${id}`,
  target: 'tasks.texts',
  source: 'user',
  state: 'on',
  ...over,
})

const board = () =>
  testBoard({
    instructions: [row(1), row(2, { state: 'proposed' }), row(3, { state: 'off-asked' })],
    instruction_use: [
      { agent: 'coder', nick: 'Codenick', kind: 'coder', roles: ['step'], used: 2048, limit: 1024, over: true },
    ],
  })

describe('PatrolWide head', () => {
  it('draws no title line, state or buttons above its cards', () => {
    render(<PatrolWide b={board()} />)
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })
})

const cardOf = (name: string) => {
  const section = screen.getByRole('heading', { level: 2, name }).closest('section')
  if (!section) throw new Error(`no card around the ${name} head`)
  return section
}

const heads = () => screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)

describe('PatrolWide notices', () => {
  it('lists a notice alert with Dismiss outside the Garage card', () => {
    render(<PatrolWide b={testBoard({ alerts: [{ id: 'usage:work', text: 'work account: 91%', notice: true }] })} />)
    expect(cardOf('Garage').contains(screen.getByText('work account: 91%'))).toBe(false)
    expect(cardOf('Garage').contains(screen.getByRole('button', { name: 'Dismiss' }))).toBe(false)
  })
})

describe('PatrolWide widgets', () => {
  it('draws Garage, Engine, Runtime, Activity in the panel’s order', () => {
    render(<PatrolWide b={board()} />)
    expect(heads().map(t => t?.replace(/\d.*$/, ''))).toEqual(['Garage', 'Engine', 'Runtime', 'Activity'])
  })

  it('links Instructions at the first waiting one and Critters, and draws no Pins', () => {
    const instructions = [row(1), row(2, { state: 'proposed' })]
    const { container } = render(<PatrolWide b={testBoard({ pins: pinsView(3), instructions })} />)
    expect(screen.getByRole('link', { name: /^Instructions/ }).getAttribute('href')).toBe(
      '#/patrol/feature/prompts/instructions#instruction-2',
    )
    expect(screen.getByRole('link', { name: /^Critters/ }).getAttribute('href')).toBe('#/patrol/critters')
    expect(container.querySelector('section#patrol-pins')).toBeNull()
    expect(container.querySelector('[aria-busy]')).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Pins' })).toBeNull()
  })

  it('draws no Team, Jobs, Power or Areas widget', () => {
    render(<PatrolWide b={board()} />)
    for (const name of ['Team', 'Jobs', 'Areas', 'Features', 'Checks', 'Power', 'Crew'])
      expect(screen.queryByRole('heading', { name })).toBeNull()
  })

  it('draws Garage, Engine, Runtime and Activity under their anchors', () => {
    const features = [
      { name: 'store', live: true, ready: true },
      { name: 'tasks', live: true, ready: false },
    ]
    const { container } = render(<PatrolWide b={testBoard({ features })} />)
    for (const id of ['patrol-garage', 'patrol-engine', 'patrol-runtime', 'patrol-activity'])
      expect(container.querySelector('section#' + id)).toBeTruthy()
    expect(container.querySelector('section#patrol-engine [data-node]')).toBeNull()
    expect([...container.querySelectorAll('section#patrol-engine .grid a')].map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/feature/tasks',
      '#/patrol/feature/store',
    ])
  })

  it('leaves the Checks rows out of Engine', () => {
    const checks = [{ name: 'internet', type: 'tcp', state: 'up' }]
    const { container } = render(<PatrolWide b={testBoard({ checks })} />)
    expect(container.querySelector('section#patrol-engine')?.textContent).not.toContain('internet')
  })

  it('draws Garage empty', () => {
    const { container } = render(<PatrolWide b={testBoard({ causes: [], errors: [], mechanic_run: undefined })} />)
    expect(container.querySelector('section#patrol-garage')?.textContent).toContain('Garage is empty.')
  })

  it('draws Runtime on 8 columns beside Activity on 4', () => {
    render(<PatrolWide b={board()} />)
    expect(cardOf('Runtime').className).toContain('@7xl:[--span:8]')
    expect(cardOf('Activity').className).toContain('@7xl:[--span:4]')
    expect(cardOf('Runtime').parentElement).toBe(cardOf('Activity').parentElement)
    expect(cardOf('Runtime').parentElement?.className).toContain('items-stretch')
    expect(cardOf('Activity').className).not.toContain('min-h-[28rem]')
  })
})

describe('PatrolBlockPage', () => {
  const view = (v: 'garage' | 'engine' | 'runtime', b = board()) => {
    fetched.answer = b
    return render(<PatrolBlockPage view={v} />)
  }
  const back = (name: string) => screen.getByRole('link', { name: 'Collapse ' + name }).getAttribute('href')
  const alone = (name: string) => {
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(heads().map(t => t?.replace(/\d.*$/, ''))).toEqual([name])
    expect(back(name)).toBe('#/patrol')
    expect(screen.queryByLabelText('Open ' + name)).toBeNull()
  }

  it('draws a Skeleton, then Garage alone with the collapse link, even when empty', async () => {
    const { container } = view('garage', testBoard({ causes: [], errors: [], mechanic_run: undefined }))
    expect(container.querySelector('.shimmer')).toBeTruthy()
    expect(await screen.findByText('Garage is empty.')).toBeTruthy()
    alone('Garage')
    expect(fetched.cards).toEqual(['garage'])
  })

  it('draws Engine alone, switching and searching cards and scheme, with no Checks or Jobs', async () => {
    const features = [
      { name: 'store', live: true, ready: true },
      { name: 'tasks', live: true, ready: true },
    ]
    const checks = [{ name: 'internet', type: 'tcp', state: 'up' }]
    const { container } = view('engine', testBoard({ features, checks }))
    const box = await screen.findByRole('textbox', { name: 'Search features' })
    alone('Engine')
    expect(container.textContent).not.toContain('internet')
    fireEvent.change(box, { target: { value: 'stor' } })
    expect(container.textContent).toContain('1/2')
    fireEvent.click(screen.getByRole('button', { name: 'Scheme' }))
    expect(container.querySelectorAll('[data-node]')).toHaveLength(2)
    expect(container.querySelector('[data-node="tasks"]')?.className).toContain('opacity-40')
    localStorage.clear()
  })

  it('draws Runtime alone with no card fetch', () => {
    view('runtime')
    alone('Runtime')
    expect(fetched.cards).toEqual([])
  })
})

const pinsView = (n: number, over: Partial<PinsView> = {}): PinsView => ({
  place: 'top',
  fold: 'folds',
  items: Array.from({ length: n }, (_, i) => ({
    id: i + 1,
    route: 'patrol/feature/bus',
    kind: 'feature',
    widget: 'feature',
    cols: 1,
    rows: 1,
    sizes: ['1x1', '2x1', '2x2'],
    size: 's',
    name: 'Feature',
    label: 'pin ' + (i + 1),
    body: { head: {} },
  })),
  ...over,
})

describe('PatrolBlockPage pins', () => {
  it('draws the Pins block alone over the live board: every pin, no fold', () => {
    live.board = testBoard({ pins: pinsView(7) })
    const { container } = render(<PatrolBlockPage view="pins" />)
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(screen.getByRole('link', { name: 'Collapse Pins' })).toBeTruthy()
    expect(container.querySelectorAll('section#patrol-pins a')).toHaveLength(8)
    expect(screen.queryByText(/· All/)).toBeNull()
    expect(fetched.cards).toEqual([])
  })

  it('draws PinsSkeleton while live.pins loads, not an empty grid', () => {
    live.board = testBoard()
    const { container } = render(<PatrolBlockPage view="pins" />)
    expect(container.querySelector('[aria-busy]')).toBeTruthy()
    expect(container.querySelector('section#patrol-pins')).toBeNull()
  })

  it('leaves the Pins page read-only: no pencil', () => {
    live.board = testBoard({ pins: pinsView(3) })
    render(<PatrolBlockPage view="pins" />)
    expect(screen.queryByRole('button', { name: 'Edit pins' })).toBeNull()
  })
})
