import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { PartsTree, partsSummary, partsTree } from './parts-tree'

import type { ItemView, TaskCard } from '../../sdk'

const part = (id: number, name: string, over: Partial<ItemView> = {}): ItemView => ({
  id,
  created: 0,
  updated: 0,
  kind: 'part',
  category: 'bug',
  origin: 'task',
  task: 'K-1',
  name,
  repo: 'g/' + name,
  title: 'Part ' + name,
  state: 'working',
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
  route: [{ step: 'code', status: 'current' }],
  ...over,
})

describe('partsTree', () => {
  it('nests a part under the part it waits for and keeps the rest as roots in id order', () => {
    const parts = [part(3, 'ui', { after: [1] }), part(2, 'docs'), part(1, 'api'), part(4, 'e2e', { after: [3] })]
    expect(partsTree(parts).map(({ p, depth }) => [p.name, depth])).toEqual([
      ['api', 0],
      ['ui', 1],
      ['e2e', 2],
      ['docs', 0],
    ])
  })

  it('sits under the first of several parts it waits for, and ignores one outside the task', () => {
    const parts = [part(1, 'api'), part(2, 'db'), part(3, 'ui', { after: [9, 2, 1] })]
    expect(partsTree(parts).map(({ p, depth }) => [p.name, depth])).toEqual([
      ['api', 0],
      ['db', 0],
      ['ui', 1],
    ])
  })

  it('keeps a cycle drawn once', () => {
    const parts = [part(1, 'a', { after: [2] }), part(2, 'b', { after: [1] })]
    expect(partsTree(parts)).toHaveLength(2)
  })
})

describe('PartsTree', () => {
  it('draws a row per part with its step and the part as a link', () => {
    const { container } = render(
      <PartsTree
        parts={[part(1, 'api'), part(2, 'ui', { after: [1], route: [{ step: 'team-review', status: 'current' }] })]}
      />,
    )
    const rows = [...container.querySelectorAll('li')]
    expect(rows.map(r => r.textContent)).toEqual(['apicode', 'uiteam review'])
    expect(rows.map(r => r.getAttribute('title'))).toEqual(['api · code', 'ui · team review'])
    expect(container.querySelector('a')?.getAttribute('href')).toBe('#/task/K-1/part/1')
  })

  it('reads the state of a part with no step left', () => {
    const { container } = render(<PartsTree parts={[part(1, 'api', { state: 'done', route: [] })]} />)
    expect(container.querySelector('li')?.textContent).toBe('apidone')
  })
})

describe('partsSummary', () => {
  it('counts the parts', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const task = (n: number) => ({ parts: Array.from({ length: n }, (_, i) => part(i + 1, 'p' + i)) }) as TaskCard
    expect(partsSummary(task(2))).toBe('2 parts')
    expect(partsSummary(task(1))).toBe('1 part')
  })
})
