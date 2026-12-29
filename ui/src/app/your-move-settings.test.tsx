import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { PanelContext } from '../lib/panel'
import { moveGroups } from './your-move'

import type { Proposal } from '../lib/types'

const row = {
  feature: 'issues',
  key: 'parallel',
  was: '2',
  value: '3',
  set: true,
  builtin: '4',
  doc: 'slots',
  store: 'config.yml',
}

const configFile = (id: number, over: Partial<Proposal>): Proposal => ({
  id,
  owner: 'issue:7',
  author: 'item:7:coder:1',
  target: 'file',
  path: 'config.yml',
  why: 'why',
  state: 'open',
  at: 1,
  current: '',
  patch:
    'diff --git a/config.yml b/config.yml\n--- a/config.yml\n+++ b/config.yml\n@@ -1 +1 @@\n-  parallel: 2\n+  parallel: 3\n',
  changes: { rows: [row] },
  ...over,
})

it('asks to reject a card the file no longer takes and counts no card the user applied', () => {
  const b = testBoard({
    proposals: [
      configFile(1, { card: true, conflict: true, error: 'the file changed' }),
      configFile(2, { card: true, agreed: true }),
    ],
    moves: [{ id: 5, at: 1, kind: 'proposal', sender: 'keeper', text: 'ask', ref: 'proposal:1' }],
  })
  const rows = moveGroups(b).find(([l]) => l === 'Files')?.[1] ?? []
  expect(rows.map(r => [r.verb, r.tally ?? true])).toEqual([
    ['Reject', true],
    ['Reload', false],
  ])
})

it('draws an issue’s config.yml in its row, l turns it to the file, and lists the applied one that waits for a reload', async () => {
  const b = testBoard({
    proposals: [
      configFile(1, {}),
      configFile(2, { state: 'applied', changes: { rows: [{ ...row, pending: true }] } }),
      configFile(3, { state: 'applied' }),
    ],
    moves: [{ id: 5, at: 1, kind: 'proposal', sender: 'keeper', text: 'ask', ref: 'proposal:1' }],
  })
  const [open, waits, ...rest] = moveGroups(b).find(([l]) => l === 'Files')?.[1] ?? []
  expect(rest).toEqual([])
  expect([open.title, open.verb]).toEqual(['config.yml: why', 'Apply or reject'])
  expect([waits.title, waits.verb, waits.tally]).toEqual(['issues.parallel → 3', 'Reload', false])
  const { container } = render(
    <PanelContext.Provider value={false}>
      <div role="menuitem" tabIndex={-1}>
        {open.below}
      </div>
    </PanelContext.Provider>,
  )
  await waitFor(() => expect(container.textContent).toContain('slots'))
  fireEvent.keyDown(screen.getByRole('menuitem'), { code: 'KeyL', key: 'l' })
  expect(container.textContent).not.toContain('slots')
  expect(container.textContent).toContain('parallel: 3')
})
