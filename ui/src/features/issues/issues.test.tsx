import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { setFold } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { PullRequests } from './issues'

import type { Board } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const pull = (number: number, over = {}) => ({
    number,
    title: `T${number}`,
    author: 'octocat',
    url: `https://github.com/octo/patrol/pull/${number}`,
    check: 'passed',
    ...over,
  })
  const b = () =>
    testBoard({
      patrol_pulls: [
        pull(11, { take: true }),
        pull(12, { check: 'running' }),
        pull(13, { issue: 112, state: 'asking', step: 'review', result: 'clean' }),
        pull(9, { issue: 113, state: 'asking', step: 'checks', result: 'failed', stuck: true }),
        pull(8, { issue: 114, state: 'landed', step: 'checks', result: 'passed', sha: '4f2a9c1aaaa' }),
        pull(7, { issue: 115, state: 'done', step: 'checks', result: 'passed', sha: '9e1b0d2bbbb' }),
      ],
    })
  return { ...real, useBoard: b, useLoadedBoard: b, useBoardKey: (pick: (x: Board) => unknown) => pick(b()) }
})

afterEach(cleanup)

it('takes a pull request and links a taken one', () => {
  setFold('steward-pulls', true)
  render(<PullRequests />)

  expect(screen.getAllByRole('button', { name: /^Take #/ })).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: 'Take #11' }))
  expect(runMock).toHaveBeenCalledWith('pull-take', { number: 11 })

  const link = (name: string) => screen.getByRole('link', { name }).getAttribute('href')
  expect(link('Answer #13')).toBe('#/issues/issue/112')
  expect(link('Open #9')).toBe('#/issues/issue/113')
  expect(link('Open #8')).toBe('#/issues/issue/114')

  expect(screen.getByRole('link', { name: /T12/ }).getAttribute('href')).toBe('https://github.com/octo/patrol/pull/12')
  expect(screen.queryByRole('link', { name: 'Open #12' })).toBeNull()

  for (const state of ['check passed', 'check running', 'asks you', 'checks failed', 'landed 4f2a9c1', 'done 9e1b0d2'])
    expect(screen.getByText(state)).toBeTruthy()
})
