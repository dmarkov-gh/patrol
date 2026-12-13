import { fireEvent, render, screen } from '@testing-library/react'
import { beforeAll, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { setRegistry } from '../../lib/registry'
import { Lanes } from './lanes'

import type { IssueRow } from '../../lib/types'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({ steward: { issues: [], busy: 0, slots: 1 } })
  return {
    ...real,
    useBoard: b,
    useLoadedBoard: b,
    useBoardKey: (f: Parameters<typeof real.useBoardKey>[0]) => f(b()),
    useSteward: () => b().steward,
  }
})

const issue = (over: Partial<IssueRow> = {}): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'Fix the mini lane id',
  source: 'user',
  age: '1h',
  at: 7,
  state: 'working',
  stage: 'code',
  ...over,
})

const draw = (g: IssueRow) => render(<Lanes issues={[g]} list={['plan', 'code', 'review']} at={new Map()} />)

describe('Lanes mini', () => {
  beforeAll(() =>
    setRegistry({
      roles: [],
      steps: [{ key: 'code', stage: 'code', role: 'coder' }],
      stages: ['plan', 'code', 'review'],
      routes: [],
      moved: {},
    }),
  )

  it('opens IssuePeek on hover of the id, with no native title', async () => {
    draw(issue())
    const id = screen.getByRole('link', { name: '#7' })
    expect(id.hasAttribute('title')).toBe(false)
    fireEvent.mouseEnter(id)
    const tip = await screen.findByRole('tooltip')
    expect(tip.textContent).toContain('Fix the mini lane id')
    expect(tip.textContent).toContain('bug')
  })

  it('links +N in work under more than four lanes', () => {
    const many = (n: number) =>
      render(
        <Lanes
          issues={Array.from({ length: n }, (_, i) => issue({ id: i + 1 }))}
          list={['plan', 'code', 'review']}
          at={new Map()}
        />,
      )
    const six = many(6)
    expect(screen.getByRole('link', { name: '+2 in work' }).getAttribute('href')).toContain('board')
    expect(screen.queryByRole('link', { name: '#5' })).toBeNull()
    six.unmount()
    many(4)
    expect(screen.queryByText(/in work/)).toBeNull()
  })

  it('draws StuckMark beside the id of a held issue', () => {
    const held = issue({
      flow: {
        id: 7,
        created: 1,
        updated: 1,
        kind: 'issue',
        category: 'bug',
        origin: 'user',
        title: 'T',
        state: 'working',
        waiting: {},
        shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
        files: [],
        attempt: 1,
        held: 'needs a hand',
      },
    })
    draw(held)
    const mark = screen.getByRole('link', { name: '#7' }).parentElement?.previousElementSibling
    expect(mark?.getAttribute('aria-label')).toBe('stuck')
  })
})
