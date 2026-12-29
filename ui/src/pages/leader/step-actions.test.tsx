import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture, FeatureSurface } from '../../lib/store'
import { StepMenu, StepNote } from './step-actions'

import type { StepAct } from '../../lib/cards'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => testBoard({})
  return { ...real, useBoard: b, useLoadedBoard: b }
})

afterEach(() => {
  cleanup()
  runMock.mockClear()
  localStorage.clear()
})

const retry: StepAct = { cmd: 'part-retry', args: { id: 5, step: 'ci' }, label: 'Retry ci' }
const skip: StepAct = { cmd: 'part-skip', args: { id: 5, step: 'ci' }, label: 'Skip ci', required: true }

describe('StepNote', () => {
  it('sends the act with the typed comment, and bare without one', async () => {
    const onClose = vi.fn()
    render(<StepNote act={retry} onClose={onClose} />)
    fireEvent.change(screen.getByLabelText('Comment to retry ci'), { target: { value: '  fixed the cause ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Retry ci' }))
    await waitFor(() =>
      expect(runMock).toHaveBeenCalledWith('part-retry', { id: 5, step: 'ci', note: 'fixed the cause' }),
    )
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    cleanup()
    runMock.mockClear()
    render(<StepNote act={retry} onClose={onClose} />)
    fireEvent.click(screen.getByRole('button', { name: 'Retry ci' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-retry', { id: 5, step: 'ci' }))
  })

  it('keeps a required act inert until a reason is typed', async () => {
    render(<StepNote act={skip} onClose={() => undefined} />)
    const send = screen.getByRole('button', { name: /^Skip ci/ })
    expect(send.getAttribute('aria-disabled')).toBe('true')
    expect(send.getAttribute('title')).toBe('Type a reason first')
    fireEvent.click(send)
    fireEvent.keyDown(screen.getByLabelText('Reason to skip ci'), { key: 'Enter' })
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Reason to skip ci'), { target: { value: 'covered' } })
    fireEvent.keyDown(screen.getByLabelText('Reason to skip ci'), { key: 'Enter' })
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('part-skip', { id: 5, step: 'ci', text: 'covered' }))
  })

  it('closes on Escape and on Cancel and sends nothing', () => {
    const onClose = vi.fn()
    render(<StepNote act={retry} onClose={onClose} />)
    fireEvent.keyDown(screen.getByLabelText('Comment to retry ci'), { key: 'Escape' })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel retry' }))
    expect(onClose).toHaveBeenCalledTimes(2)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('keeps the note over a remount, and Cancel drops it', () => {
    const open = () => render(<StepNote act={retry} onClose={() => undefined} />)
    const field = () => screen.getByLabelText<HTMLInputElement>('Comment to retry ci')
    open()
    fireEvent.change(field(), { target: { value: 'half' } })
    cleanup()
    open()
    expect(field().value).toBe('half')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel retry' }))
    expect(field().value).toBe('')
  })

  it('sends nothing on a held Enter, and at once on a first one', async () => {
    // Its own id: the retry sent above still counts as running.
    render(<StepNote act={{ ...retry, args: { id: 6, step: 'ci' } }} onClose={() => undefined} />)
    const field = screen.getByLabelText('Comment to retry ci')
    fireEvent.keyDown(field, { key: 'Enter', repeat: true })
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(runMock).toHaveBeenCalledTimes(1))
  })

  it('does not let Enter skip a confirm', () => {
    render(<StepNote act={{ ...retry, confirm: 'Sure?' }} onClose={() => undefined} />)
    fireEvent.keyDown(screen.getByLabelText('Comment to retry ci'), { key: 'Enter' })
    expect(runMock).not.toHaveBeenCalled()
  })
})

describe('StepMenu', () => {
  const stop: StepAct = { cmd: 'issue-stop', args: { id: 7 }, label: 'Stop' }

  it('draws nothing without acts', () => {
    const { container } = render(<StepMenu acts={[]} />)
    expect(container.textContent).toBe('')
  })

  it('lists the acts, then asks for the picked one’s comment and sends it', async () => {
    render(<StepMenu acts={[stop, retry]} />)
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Step actions' }))
    expect(screen.getByRole('button', { name: 'Retry ci' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.change(screen.getByLabelText('Comment to stop'), { target: { value: 'hangs' } })
    fireEvent.click(within(screen.getByRole('group', { name: 'Stop' })).getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-stop', { id: 7, note: 'hangs' }))
    await waitFor(() => expect(screen.queryByRole('group')).toBeNull())
  })

  it('opens no list or note under a surface whose feature is not live, an open list included', () => {
    const board = (live: boolean) =>
      testBoard({ features: [{ name: 'tasks', live, ready: live, off_by: live ? undefined : 'page' }] })
    const shown = (live: boolean) => (
      <BoardFixture.Provider value={board(live)}>
        <FeatureSurface.Provider value="tasks">
          <StepMenu acts={[stop]} />
        </FeatureSurface.Provider>
      </BoardFixture.Provider>
    )
    const dots = () => screen.getByRole('button', { name: 'Step actions' })
    const { rerender } = render(shown(true))
    fireEvent.click(dots())
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()
    rerender(shown(false))
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    fireEvent.click(dots())
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    expect(dots().getAttribute('aria-disabled')).toBe('true')
    expect(dots().getAttribute('title')).toContain('turned off by you')
    rerender(shown(true))
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.change(screen.getByLabelText('Comment to stop'), { target: { value: 'hangs' } })
    rerender(shown(false))
    fireEvent.keyDown(screen.getByLabelText('Comment to stop'), { key: 'Enter' })
    expect(screen.getByDisplayValue('hangs')).toBeTruthy()
    expect(runMock).not.toHaveBeenCalled()
  })

  it('folds on Escape and on a press outside', () => {
    render(<StepMenu acts={[stop]} />)
    const open = () => fireEvent.click(screen.getByRole('button', { name: 'Step actions' }))
    open()
    // From the body, as after a click in WebKit; false: prevented, so the page does not go back.
    expect(fireEvent.keyDown(document.body, { key: 'Escape' })).toBe(false)
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    open()
    fireEvent.pointerDown(document.body)
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    expect(runMock).not.toHaveBeenCalled()
  })
})
