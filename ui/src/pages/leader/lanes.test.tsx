import type { ContextType, ReactNode } from 'react'

import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { Before } from '../../lib/before'
import { LayoutContext } from '../../lib/panel'
import { BoardFixture } from '../../lib/store'
import { RowShare } from '../../scene/row-share'
import { LaneRow } from './compact'
import { LANES_MAX, STEP_SLOT, StageLanes, trackOf, type StageLane } from './lanes'
import { RUN_SLOT } from './run-control'

const stages = ['research', 'design', 'parts', 'release', 'done']

const lane = (key: string, at: number, extra: Partial<StageLane> = {}): StageLane => ({
  key,
  refText: key,
  to: '#',
  at,
  tone: 'work',
  ...extra,
})

const labelsOf = (row: Element) => [...row.querySelectorAll('span.whitespace-nowrap')].map(s => s.textContent)

const compare = {
  wrapper: ({ children }: { children: ReactNode }) => <Before.Provider value>{children}</Before.Provider>,
}

const many = Array.from({ length: 6 }, (_, n) =>
  lane('K-' + n, 2, {
    title: 'Task ' + n,
    grow: <i data-testid="grow" />,
    badge: (_stage, c) => (c === 2 ? <b>3 parts</b> : undefined),
  }),
)

describe('StageLanes', () => {
  beforeEach(() => Reflect.set(globalThis, 'innerWidth', 1280))

  it('prints no stage label on an unlabeled lane while a real lane keeps its labels', () => {
    const { container } = render(
      <StageLanes lanes={[lane('K-1', -1, { unlabeled: true }), lane('K-2', 1)]} stages={stages} />,
    )
    const rows = [...container.querySelectorAll('div.col-span-full')].map(labelsOf)
    expect(rows).toEqual([[], stages])
  })

  it('drops the stage labels that no longer fit at a larger text size', () => {
    Reflect.set(globalThis, 'innerWidth', 480)
    const labels = (size: string) => {
      const { container, unmount } = render(
        <BoardFixture.Provider value={testBoard({ text_size: { size } })}>
          <StageLanes lanes={[lane('K-1', 1)]} stages={stages} />
        </BoardFixture.Provider>,
      )
      const shown = [...container.querySelectorAll('div.col-span-full')].flatMap(labelsOf)
      unmount()
      return shown
    }
    expect(labels('default')).toEqual(stages)
    expect(labels('larger')).not.toEqual(stages)
  })

  it('draws neither in the capped lanes and links no +N', () => {
    const { container } = render(<StageLanes lanes={many} stages={stages} />)
    expect(container.querySelectorAll('div.col-span-full')).toHaveLength(LANES_MAX)
    expect(screen.queryByTestId('grow')).toBeNull()
    expect(screen.queryByText('3 parts')).toBeNull()
    expect(screen.queryByText(/in work/)).toBeNull()
    expect(container.querySelector('a[href*="board"]')).toBeNull()
  })

  it('keeps a hero lane without mini on one line with the ref column and no title', () => {
    const { container } = render(<StageLanes lanes={[lane('K-1', 1, { title: 'Long title' })]} stages={stages} />)
    const row = container.querySelector('div.col-span-full')
    expect(row?.firstElementChild?.classList.contains('col-span-full')).toBe(false)
    expect(screen.queryByText('Long title')).toBeNull()
    expect(container.firstElementChild?.getAttribute('style')).toContain('grid-template-columns: max-content ')
  })
})

describe('trackOf', () => {
  it('has no current stage when status marks the current one done', () => {
    const t = trackOf(lane('K-1', 4, { status: (_, n) => (n <= 4 ? 'done' : 'todo') }), stages)
    expect(t.at).toBe(-1)
    expect(stages.map((_, n) => t.done?.(n))).toEqual([true, true, true, true, true])
  })

  it('keeps the current stage without status', () => {
    const t = trackOf(lane('K-1', 2), stages)
    expect(t.at).toBe(2)
    expect(t.done).toBeUndefined()
  })
})

describe('StageLanes in the new look', () => {
  it('draws a full lane as two lines: ref, title and end; then run, track and meta', () => {
    const { container } = render(
      <StageLanes
        full
        stages={stages}
        lanes={[
          lane('K-1', 2, {
            name: 'Retry the poster',
            end: <i data-testid="end" />,
            act: <i data-testid="act" />,
            meta: 'waits for K-0',
          }),
        ]}
      />,
    )
    const row = container.firstElementChild?.firstElementChild
    const [ref, title, end, second] = [...(row?.children ?? [])]
    expect(ref.textContent).toBe('K-1')
    expect(title.textContent).toBe('Retry the poster')
    expect(end.querySelector('[data-testid="end"]')).toBeTruthy()
    expect(second.querySelector('[data-testid="act"]')).toBeTruthy()
    expect(second.querySelector('[data-track]')).toBeTruthy()
    expect(second.textContent).toContain('waits for K-0')
    expect(row?.querySelectorAll('[data-track]')).toHaveLength(1)
    expect(container.querySelector('[style*="width"]')).toBeNull()
  })

  it('names the current stage in the track, or the lane label in its place', () => {
    const { container } = render(
      <StageLanes full stages={stages} lanes={[lane('K-1', 2), lane('K-2', 2, { label: 'parts 1/3' })]} />,
    )
    const tracks = [...container.querySelectorAll('[data-track]')].map(t => t.textContent)
    expect(tracks).toEqual(['parts', 'parts 1/3'])
  })

  it('draws a hero lane with mini as its ref and a wordless track, the first four only', () => {
    const { container } = render(<StageLanes mini lanes={many} stages={stages} />)
    const tracks = container.querySelectorAll('[data-track]')
    expect(tracks).toHaveLength(LANES_MAX)
    expect([...tracks].map(t => t.textContent)).toEqual(['', '', '', ''])
    expect([...container.querySelectorAll('a')].map(a => a.textContent)).toEqual(['K-0', 'K-1', 'K-2', 'K-3'])
    expect(screen.queryByText('Task 0')).toBeNull()
    expect(screen.queryByTestId('grow')).toBeNull()
  })
})

describe('StageLanes in a folded hero', () => {
  afterEach(() => vi.restoreAllMocks())

  const draw = (full?: boolean, share?: ContextType<typeof RowShare>, lanes = many.slice(0, 5)) => {
    const { container } = render(
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <RowShare.Provider value={share}>
          <LaneRow.Provider value="#/tasks/board">
            <StageLanes mini={!full} full={full} lanes={lanes} stages={stages} />
          </LaneRow.Provider>
        </RowShare.Provider>
      </LayoutContext.Provider>,
    )
    return { container, chip: container.querySelector<HTMLElement>('a[href="#/tasks/board"]') }
  }

  it('draws one chip that links the Board and tells the row its width', () => {
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(96)
    const report = vi.fn()
    const { container, chip } = draw(false, { share: { chips: 0, heads: 0 }, report, least: 0 })
    expect(chip?.textContent).toBe('5 in work')
    expect(chip?.hasAttribute('data-hero-stop')).toBe(true)
    expect(chip?.classList.contains('t-fail')).toBe(false)
    expect(container.querySelector('[data-track]')).toBeNull()
    expect(report).toHaveBeenCalledWith('work', { total: 5, width: 96 })
  })

  it('opens a card with every item and its track, which its own scroll keeps open', async () => {
    const { chip } = draw(false, undefined, many)
    act(() => chip?.focus())
    const card = await screen.findByRole('tooltip')
    const rows = [...card.querySelectorAll('[data-lane]')]
    expect(rows.map(r => r.querySelector('a')?.textContent)).toEqual(many.map(l => l.key))
    expect(rows.map(r => r.querySelectorAll('[data-track]').length)).toEqual(many.map(() => 1))
    expect(card.textContent).toContain('Task 5')
    fireEvent.scroll(card.querySelector('[data-lane]')?.parentElement ?? card)
    expect(screen.queryByRole('tooltip')).not.toBeNull()
  })

  it.each<[string, Partial<StageLane>, boolean]>([
    ['its current step failed', { failed: (_, n) => n === 2 }, true],
    ['an earlier step failed', { failed: (_, n) => n === 1 }, false],
    ['its tone is fail', { tone: 'fail' }, true],
  ])('reads the chip from an item when %s', (_, extra, red) => {
    const { chip } = draw(false, undefined, [lane('K-0', 2), lane('K-1', 2, extra)])
    expect(chip?.classList.contains('t-fail')).toBe(red)
  })

  it('leaves full lanes as they are', () => {
    const { container, chip } = draw(true)
    expect(container.querySelectorAll('[data-list-row]')).toHaveLength(5)
    expect(chip).toBeNull()
  })
})

describe('StageLanes in the Compare look', () => {
  beforeEach(() => Reflect.set(globalThis, 'innerWidth', 1280))

  it('draws every lane with its title, grow block and badge in full mode', () => {
    const { container } = render(<StageLanes lanes={many} stages={stages} full />, compare)
    expect(container.querySelectorAll('div.col-span-full')).toHaveLength(6)
    expect(screen.getAllByTestId('grow')).toHaveLength(6)
    expect(screen.getAllByText('3 parts')).toHaveLength(6)
    expect(screen.getByText('Task 5')).toBeTruthy()
  })

  it('ends a lane s ref row with its act and keeps the same empty slot on a lane without one', () => {
    const { container } = render(
      <StageLanes lanes={[lane('K-1', 1, { act: <i data-testid="act" /> }), lane('K-2', 1)]} stages={stages} full />,
      compare,
    )
    const slots = [...container.querySelectorAll<HTMLElement>('div.col-span-full > span:first-child > span')].filter(
      s => s.style.width === `${RUN_SLOT + STEP_SLOT}px`,
    )
    expect(slots).toHaveLength(2)
    expect(slots[0].querySelector('[data-testid="act"]')).toBeTruthy()
    expect(slots[1].childElementCount).toBe(0)
  })

  it('draws a full lane as a ref line over the stage track, with no ref column', () => {
    const { container } = render(
      <StageLanes
        lanes={[lane('K-1', 1, { title: 'Long title', act: <i data-testid="act" /> })]}
        stages={stages}
        full
      />,
      compare,
    )
    const row = container.querySelector('div.col-span-full')
    const head = row?.firstElementChild
    expect(head?.classList.contains('col-span-full')).toBe(true)
    expect([...(head?.children ?? [])].map(c => c.textContent)).toEqual(['K-1', 'Long title', ''])
    expect(head?.querySelector('[data-testid="act"]')).toBeTruthy()
    expect(row?.children).toHaveLength(stages.length + 1)
    expect(container.firstElementChild?.getAttribute('style')).not.toContain('max-content ')
  })

  it('keeps line 1 of a full lane out of the track widths, and not that of a hero lane', () => {
    const full = render(<StageLanes lanes={[lane('K-1', 1, { title: 'Long title' })]} stages={stages} full />, compare)
    const head = full.container.querySelector('div.col-span-full')?.firstElementChild
    expect(head?.classList.contains('w-0')).toBe(true)
    expect(head?.classList.contains('min-w-full')).toBe(true)
    full.unmount()
    const hero = render(<StageLanes lanes={[lane('K-1', 1)]} stages={stages} />, compare)
    const first = hero.container.querySelector('div.col-span-full')?.firstElementChild
    expect(first?.classList.contains('w-0')).toBe(false)
    expect(first?.classList.contains('min-w-full')).toBe(false)
  })

  it('reserves the doer row of a full lane without doers at the height of one with doers', () => {
    const { container } = render(
      <StageLanes lanes={[lane('K-1', 1, { doers: <i /> }), lane('K-2', 1)]} stages={stages} full />,
      compare,
    )
    const heights = [...container.querySelectorAll('div.col-span-full')].map(
      row => row.querySelector<HTMLElement>('span.items-end')?.style.height,
    )
    expect(heights[0]).toBeTruthy()
    expect(heights[1]).toBe(heights[0])
  })

  it('draws no slot when no lane has an act', () => {
    const { container } = render(<StageLanes lanes={[lane('K-1', 1)]} stages={stages} full />, compare)
    expect(container.querySelector('[style*="width"]')).toBeNull()
  })

  it('draws a mini hero lane as the old grid', () => {
    const { container } = render(<StageLanes mini lanes={[lane('K-1', 1)]} stages={stages} />, compare)
    expect(container.querySelector('[data-track]')).toBeNull()
    expect(container.firstElementChild?.getAttribute('style')).toContain('grid-template-columns')
  })
})
