import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { BoardFixture, href, recordHref } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { HuntPanel } from './hunt'

import type { HuntRun, HuntView } from '../../sdk'

const day = 86400
const now = Math.floor(Date.now() / 1000)

const found: HuntRun = {
  id: 3,
  state: 'done',
  packages: ['app/internal/bus'],
  lines: 4000,
  head: 'a4b2e01c55',
  at: now - 5 * day,
  ended: now - 5 * day,
  run: 2790,
  result: 'findings',
  tokens: 184_000,
  issues: [212, 214],
}
const clean: HuntRun = { ...found, id: 2, run: 2641, result: 'answer', issues: undefined }
const view: HuntView = {
  limit: 4000,
  next: now + 5 * day + 60,
  last: [found, clean],
  checked: [
    { name: 'app/internal/bus', files: 14, lines: 9200, read: 6, hunt: found },
    { name: 'app/features/pins', files: 3, lines: 1180, read: 3, hunt: clean },
  ],
  unchecked: Array.from({ length: 12 }, (_, i) => ({ name: 'app/internal/p' + i, files: 2, lines: 4100, read: 0 })),
}

const draw = (v: HuntView) =>
  render(
    <BoardFixture value={testBoard()}>
      <HuntPanel view={v} />
    </BoardFixture>,
  ).container

const text = (root: ParentNode, id: string) =>
  root.querySelector('#' + id)?.textContent.replace(/[\u00a0\u200b\s]+/g, ' ') ?? ''

afterEach(cleanup)

describe('HuntPanel', () => {
  it('says when the next hunt is due and links what each checked package gave', () => {
    const page = draw(view)
    expect(text(page, 'st-area-hunt')).toContain('in 5d · up to 4 000 lines a week')
    const checked = text(page, 'st-area-hunt-checked')
    for (const fact of ['6 of 14 files', 'all 3 files', 'a4b2e01', '184k tokens', 'clean'])
      expect(checked).toContain(fact)
    expect(checked).not.toContain('answer')
    expect(screen.getByRole('link', { name: '#214' }).getAttribute('href')).toBe(href('issues', 'issue', '214'))
    expect(screen.getByRole('link', { name: '2790' }).getAttribute('href')).toBe(recordHref('area_run', 2790))
  })

  it('lists the unchecked packages ten at a time under a fold', () => {
    const page = draw(view)
    expect(screen.queryByText('app/internal/p0')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Not checked/ }))
    expect(screen.queryByText('app/internal/p10')).toBeNull()
    expect(text(page, 'st-area-hunt-unchecked')).toContain('4 100 lines')
    fireEvent.click(screen.getByRole('button', { name: /Show more/ }))
    expect(screen.getByText('app/internal/p11')).not.toBeNull()
  })

  it.each<[string, Partial<HuntView>, string[]]>([
    [
      'a running hunt',
      { open: { ...found, state: 'running', ended: undefined, packages: ['app/a', 'app/b'], lines: 3870 } },
      ['app/a', 'app/b', 'running', '3 870 lines'],
    ],
    [
      'a failed hunt',
      { last: [{ ...found, state: 'failed', packages: ['app/c'], tokens: 41_000 }, clean] },
      ['app/c', 'failed', '41k tokens', 'not counted, picked again in 5d'],
    ],
  ])('shows %s first', (_, over, facts) => {
    const hunt = text(draw({ ...view, ...over }), 'st-area-hunt')
    for (const fact of facts) expect(hunt).toContain(fact)
    expect(hunt).not.toContain('Next hunt')
  })

  it('draws a site with no hunt yet', () => {
    const page = draw({ limit: 4000, last: [], checked: [], unchecked: [] })
    expect(text(page, 'st-area-hunt-checked')).toContain('No package checked yet')
  })
})
