import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { ControlsTable } from './controls'

import type { ControlRow } from '../../sdk'

afterEach(cleanup)

const rows: ControlRow[] = [
  {
    name: 'run',
    does: 'Start, Stop or Auto',
    line: 'Start, Stop or Auto (page item-start)',
    page: ['item-start'],
    who: ['user'],
  },
  {
    name: 'retry',
    does: 'reruns a step',
    line: 'reruns a step (steward retry)',
    page: ['issue-retry'],
    who: ['user', 'steward', 'patrol'],
  },
]

describe('ControlsTable', () => {
  it('lists the rows in order with yes and - marks and the line', () => {
    render(<ControlsTable rows={rows} />)
    const body = screen.getAllByRole('row').slice(1)
    expect(body.map(r => [...r.querySelectorAll('td')].map(c => c.textContent))).toEqual([
      ['run', 'yes', '-', '-', '-', 'Start, Stop or Auto (page item-start)'],
      ['retry', 'yes', 'yes', '-', 'yes', 'reruns a step (steward retry)'],
    ])
    expect(screen.getAllByRole('columnheader').map(h => h.textContent)).toEqual([
      'Control',
      'User',
      'Steward',
      'Author',
      'Patrol',
      'Does',
    ])
  })
})
