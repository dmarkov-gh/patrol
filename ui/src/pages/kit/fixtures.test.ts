import { describe, expect, it } from 'vitest'

import { cardBanter, kitIssues, kitReviews } from './fixtures'
import { kitParts } from './task-fixtures'

import type { ItemView } from '../../api/tracker'

const rows = async (c: ItemView) => (await cardBanter(c)('', new AbortController().signal)).entries

describe('cardBanter', () => {
  it.each([
    ['part', kitParts('default')[1], 'foreman'],
    ['review', kitReviews('default')[0], 'inspector'],
  ])('signs a %s ask by its leader with the option labels', async (_, c, who) => {
    const ask = (await rows(c)).find(e => e.kind === 'ask')?.row
    const options = (c.asks?.[0]?.options ?? []).map(o => o.label).join(' · ')
    expect(ask?.who).toBe(who)
    expect(ask?.text.split('\n').at(-1)).toBe(options)
  })

  it('reads a finished step with its model and anchor', async () => {
    const c = kitIssues('default').find(i => i.id === 405)?.flow
    if (!c) throw new Error('no kit issue 405')
    const step = (await rows(c)).find(e => e.key === 'step:1')?.row
    expect(step?.text).toBe('done · sonnet')
    expect(step?.model).toBe('sonnet')
    expect(step?.anchor).toBe('step-1')
  })

  it('gives a settled user action its asked and answered rows', async () => {
    const [base] = kitReviews('default')
    const c: ItemView = {
      ...base,
      asks: [],
      actions: [
        { id: 7, at: 100, text: 'Restart the devkube', state: 'done', answered_at: 400, answer: 'restarted' },
        { id: 8, at: 100, text: 'Still open', state: 'open', answered_at: 0 },
      ],
    }
    const got = (await rows(c)).filter(e => e.kind.startsWith('action')).map(e => [e.kind, e.row?.who, e.row?.text])
    expect(got).toEqual([
      ['action-reply', 'user', 'done · waited 5m\nrestarted'],
      ['action', 'inspector', 'Restart the devkube'],
    ])
  })
})
