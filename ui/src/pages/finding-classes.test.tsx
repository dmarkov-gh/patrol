import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { resetFolds } from '../lib/fold'
import { href } from '../lib/route'
import { BoardFixture } from '../lib/store'
import { classesInWork, FindingClasses } from './finding-classes'
import { MEMBER_TABS } from './team-route'

import type { FindingClass } from '../api/tracker'

const day = 86400
const now = Math.floor(Date.now() / 1000)

let id = 0
const make = (key: string, over: Partial<FindingClass>): FindingClass => {
  const items = over.items ?? [1, 2, 3]
  return { id: ++id, key, kind: 'rule', state: 'counted', issues: items.length, ...over, items }
}

const classes = [
  make('states', { count_only: true, filed: 40, items: [1, 2, 3, 4, 5] }),
  make('tone-meanings', { state: 'filed', filed: 41, landed: now - 5 * day + 3600 }),
  make('one-line-title', { state: 'filed', filed: 42, was: 39 }),
  make('error-dropped', { name: 'an error is dropped', state: 'sent', sent: now - 2 * day }),
  make('phone-targets', { state: 'returned', before: 5, was: 43, items: [11, 12, 13, 14, 15, 16] }),
  make('fresh', {}),
  make('plain-tips', { state: 'resolved', before: 5, filed: 44, items: [7] }),
  make('TestClockSkew', { state: 'dismissed', why: 'one slow machine' }),
  make('rare', { items: [8, 9] }),
]

const draw = (rows: FindingClass[]) =>
  render(
    <BoardFixture value={testBoard()}>
      <FindingClasses classes={rows} />
    </BoardFixture>,
  ).container

const rowOf = (key: string) => document.getElementById('class-' + key)
const textOf = (key: string) => rowOf(key)?.textContent.replace(/[\u00a0\u200b\s]+/g, ' ') ?? ''
const hrefOf = (key: string) => rowOf(key)?.querySelector('a[data-list-row]')?.getAttribute('href')
const issue = (n: number) => href('issues', 'issue', String(n))

beforeAll(() => {
  Element.prototype.scrollIntoView = () => undefined
})

afterEach(() => {
  cleanup()
  resetFolds()
  location.hash = ''
})

describe('FindingClasses', () => {
  it('lists what came back first and what is only counted last, each with its count and issue', () => {
    const page = draw(classes)
    expect([...page.querySelectorAll('li')].map(x => x.id.slice('class-'.length))).toEqual([
      'phone-targets',
      'error-dropped',
      'fresh',
      'one-line-title',
      'tone-meanings',
      'states',
    ])
    for (const fact of ['5', '6', '#43', 'the rule did not help', '#16'])
      expect(textOf('phone-targets')).toContain(fact)
    expect(hrefOf('phone-targets')).toBe(issue(43))
    expect(textOf('error-dropped')).toContain('an error is dropped')
    expect(textOf('error-dropped')).toContain('to supervisor 2d · #1')
    expect(hrefOf('error-dropped')).toBe(issue(3))
    for (const fact of ['#42', '#39']) expect(textOf('one-line-title')).toContain(fact)
    expect(textOf('tone-meanings')).toContain('recount in 9d')
    expect(textOf('states')).not.toContain('#1')
    expect(hrefOf('states')).toBe(issue(40))
    expect(classesInWork(classes)).toBe(5)
  })

  it('keeps the closed and the rare classes in folds an anchor opens', async () => {
    draw(classes)
    expect(rowOf('plain-tips')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Closed/ }))
    expect(textOf('TestClockSkew')).toContain('one slow machine')
    expect(rowOf('rare')).toBeNull()
    location.hash = '#/patrol/critters/supervisor/classes#class-rare'
    await waitFor(() => expect(rowOf('rare')).not.toBeNull())
  })

  it('cuts a long list of issues until it is asked for the rest', () => {
    draw([make('long', { items: Array.from({ length: 12 }, (_, i) => 101 + i) })])
    expect(textOf('long')).not.toContain('#112')
    fireEvent.click(screen.getByRole('button', { name: '+4' }))
    expect(textOf('long')).toContain('#112')
    expect(document.activeElement?.textContent).toBe('#109')
  })

  it('says so with no class, on a tab with an address', () => {
    expect(draw([]).textContent).toContain('No finding class yet')
    expect(MEMBER_TABS).toContain('classes')
  })
})
