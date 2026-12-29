import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it, onTestFinished, vi } from 'vitest'

import { IssueDesk } from './desk'
import { BoardFixture } from '../../sdk'
import { testArea, testBoard } from '../../sdk/testing'

import type { Expected } from '../../sdk/testing'

const DETAIL = {
  figure: { name: 'reworks-no-ui', label: 'reworks', group: 'no UI', value: '0.50' },
  weeks: [{ from: 0, to: 604800, value: '0.50', n: 1, items: [{ id: 97, title: 'Fix the clock', value: '1' }] }],
}
const FIGURES = [
  { name: 'questions-no-ui', label: 'questions', group: 'no UI', value: '0.20', usual: '0.40', better: true },
  { name: 'reworks-no-ui', label: 'reworks', group: 'no UI', value: '0.50', usual: '0.20', off: true },
]

const promised = (item: number, over: Partial<Expected>): Expected => ({
  figure: 'own-time-ui',
  label: 'own time · with UI',
  from: '25.8m',
  to: '18.0m',
  days: 7,
  item,
  title: 'Speed it up',
  ...over,
})
const EXPECTED = [
  promised(1, { verdict: 'worse', value: '31.4m', n: 14, settled: 1 }),
  promised(2, { verdict: 'missed', value: '24.0m', n: 12, settled: 1 }),
  promised(3, { verdict: 'met', value: '17.2m', n: 11, settled: 1, gone: true }),
  promised(4, { verdict: 'scant', n: 4, settled: 1 }),
  promised(5, { due: 4_000_000_000, extended: true, n: 6 }),
  ...Array.from({ length: 7 }, (_, k) => promised(6 + k, { due: 4_000_000_000 })),
]

const press = (code: string) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, ...(code === 'Enter' && { key: code }) })
const figureOn = () => document.activeElement?.getAttribute('data-figure')

it('opens a figure of health on Enter, and Esc goes back a level at a time', async () => {
  Reflect.set(globalThis, 'innerWidth', 1280)
  const asked = vi.fn((url: string) =>
    Promise.resolve(new Response(url.includes('/figure/') ? JSON.stringify(DETAIL) : '{"ok":true}')),
  )
  vi.stubGlobal('fetch', asked)
  onTestFinished(() => void vi.unstubAllGlobals())
  const areas = [testArea('steward', { health: { figures: FIGURES, findings: [], expected: EXPECTED } })]
  render(
    <BoardFixture.Provider value={testBoard({ areas })}>
      <IssueDesk q="" setQ={() => {}} />
    </BoardFixture.Provider>,
  )
  const row = screen.getByRole('button', { name: /^Health/ })
  expect(row.textContent).toContain('reworks no UI 0.50 worse · 1 better')
  press('KeyH')
  await waitFor(() => expect(figureOn()).toBe('questions-no-ui'))

  const gains = (await screen.findByRole('heading', { name: 'Expected gains' })).parentElement?.parentElement
  expect(gains?.textContent).toContain('1 worse · 1 not met · 1 met · 8 waiting · 1 too little data')
  const rows = [...(gains?.querySelectorAll('li') ?? [])]
  expect(rows).toHaveLength(10)
  expect(rows.slice(0, 5).map(row => row.querySelector('a')?.getAttribute('href'))).toEqual([
    '#/patrol/record/item/1',
    '#/patrol/record/item/2',
    undefined,
    '#/patrol/record/item/4',
    '#/patrol/record/item/5',
  ])
  expect(rows[0]?.textContent).toContain('own time · with UI · 25.8m → 18.0m · got 31.4m')
  expect(rows[2]?.textContent).toContain('#3Speed it upmet')
  expect(rows[3]?.textContent).toContain('4 of 10')
  expect(rows[4]?.textContent).toContain('extended, 6 of 10')
  fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
  expect(gains?.querySelectorAll('li')).toHaveLength(12)
  expect(document.activeElement?.getAttribute('href')).toBe('#/patrol/record/item/11')

  const figure = screen.getByRole('button', { name: /^reworks/ })
  figure.focus()
  press('Enter')
  // jsdom gives a focused button no click of its own on Enter.
  fireEvent.click(figure)
  const link = await screen.findByRole('link', { name: /#97/ })
  expect(link.getAttribute('href')).toBe('#/patrol/record/item/97')
  expect(asked.mock.calls.map(([url]) => url)).toContain('/patrol/api/area/steward/figure/reworks-no-ui')
  expect(document.activeElement?.hasAttribute('data-week')).toBe(true)

  press('Escape')
  expect([figureOn(), row.getAttribute('aria-pressed')]).toEqual(['reworks-no-ui', 'true'])
  press('Escape')
  expect(row.getAttribute('aria-pressed')).toBe('false')
})
