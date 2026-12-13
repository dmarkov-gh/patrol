import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { dropLocks } from '../../ui/held'
import { PlannerQuestion } from './planner-ask'

import type { PlannerAsk } from '../../lib/types'

const answerMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  answerTaskAsk: answerMock,
}))

afterEach(() => {
  cleanup()
  answerMock.mockClear()
  dropLocks('')
})

const ask: PlannerAsk = {
  id: 9,
  at: 1,
  question: 'Tag now?',
  options: [{ key: 'now', label: 'Tag now', action: '' }],
}

const attach = (file: File) => {
  const box = screen.getByRole('textbox', { name: 'Answer planner' })
  fireEvent.change(box, { target: { value: 'see the log' } })
  fireEvent.drop(box, { dataTransfer: { types: ['Files'], files: [file] } })
  return waitFor(() => expect(screen.getByText(file.name)).toBeTruthy())
}

describe('the planner options in a menu row', () => {
  it('stay busy while the ask is the same', async () => {
    const view = render(<PlannerQuestion taskKey="K-1" ask={ask} onWrite={() => {}} />)
    const option = () => screen.getByRole('button', { name: /^Tag now/ })
    await act(async () => {
      fireEvent.click(option())
    })
    expect(option().getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(option())
    expect(answerMock).toHaveBeenCalledTimes(1)
    view.rerender(<PlannerQuestion taskKey="K-1" ask={{ ...ask, id: 10 }} onWrite={() => {}} />)
    expect(option().getAttribute('aria-disabled')).toBeNull()
  })
})

describe('the planner answer with files', () => {
  it('sends the text and the attached files through Send', async () => {
    render(<PlannerQuestion taskKey="K-1" ask={ask} />)
    const log = new File(['ok'], 'run.log', { type: 'text/plain' })
    await attach(log)
    fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith('K-1', 9, '', 'see the log', [log]))
  })

  it('sends through ⌘↵ and keeps Send inert while there is no text', async () => {
    render(<PlannerQuestion taskKey="K-1" ask={ask} />)
    const send = screen.getByRole('button', { name: /^Send/ })
    expect(send.getAttribute('aria-disabled')).toBe('true')
    const log = new File(['ok'], 'run.log', { type: 'text/plain' })
    const box = screen.getByRole('textbox', { name: 'Answer planner' })
    fireEvent.drop(box, { dataTransfer: { types: ['Files'], files: [log] } })
    await waitFor(() => expect(screen.getByText('run.log')).toBeTruthy())
    expect(send.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(send)
    fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
    expect(answerMock).not.toHaveBeenCalled()
    fireEvent.change(box, { target: { value: 'see the log' } })
    fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith('K-1', 9, '', 'see the log', [log]))
  })

  it('sends them with an option', async () => {
    render(<PlannerQuestion taskKey="K-1" ask={ask} />)
    const log = new File(['ok'], 'run.log', { type: 'text/plain' })
    await attach(log)
    fireEvent.click(screen.getByRole('button', { name: /^Tag now/ }))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith('K-1', 9, 'now', 'see the log', [log]))
  })
})
