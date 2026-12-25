import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ResearchLine } from './research-row'

import type { ResearchRow } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const row = (over: Partial<ResearchRow>): ResearchRow => ({
  slug: 'queue-lag',
  title: 'Why it lags',
  at: 1_700_000_000,
  files: ['report.md'],
  ...over,
})

const click = (name: string) =>
  act(async () => {
    fireEvent.click(screen.getByRole('button', { name }))
  })

beforeEach(() => runMock.mockClear())
afterEach(cleanup)

describe('a report row', () => {
  it('continues the conversation that wrote it', async () => {
    render(<ResearchLine r={row({ can: { continue: true, fresh: true } })} />)
    await click('Continue')
    expect(runMock).toHaveBeenCalledWith('result-chat', { id: 'queue-lag', kind: 'research' })
  })

  it('has only Fresh without a conversation', async () => {
    render(<ResearchLine r={row({ slug: 'old-report', can: { fresh: true } })} />)
    expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull()
    await click('Fresh')
    expect(runMock).toHaveBeenCalledWith('result-chat', { id: 'old-report', kind: 'research', session: 'new' })
  })
})
