import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { OutwardConfirm } from '../../ui/cmd'
import { Findings } from './findings'

import type { Finding } from '../../lib/types'

const api = vi.hoisted(() => ({
  post: vi.fn((..._: unknown[]) => Promise.resolve(true)),
  edit: vi.fn((..._: unknown[]) => Promise.resolve(true)),
}))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  postFindings: api.post,
  editFinding: api.edit,
}))

const f = (over: Partial<Finding>): Finding => ({
  n: 1,
  severity: 'should',
  path: 'a.go',
  line: 3,
  text: 'text',
  comment: '',
  status: 'open',
  posted: false,
  ...over,
})

const findings = [
  f({ n: 1, severity: 'nit', text: 'Name it.' }),
  f({ n: 2, severity: 'blocker', text: 'Lost on failure.', confidence: 95, verified: true }),
  f({ n: 3, severity: 'question', text: 'Why twice?' }),
  f({ n: 4, severity: 'should', text: 'Log it.', status: 'dropped' }),
  f({ n: 5, severity: 'should', text: 'Done before.', posted: true }),
]

const mr = 'https://gitlab.example/acme/core/-/merge_requests/41'
const reload = vi.fn()
const show = (pick: boolean) =>
  render(<Findings id="7" findings={findings} mr={mr} sha="abc" pick={pick} reload={reload} />)

beforeEach(() => {
  localStorage.clear()
  api.post.mockClear()
  api.edit.mockClear()
})

describe('Findings', () => {
  it('groups by severity, blockers first, question before nit', () => {
    show(false)
    expect(screen.getAllByRole('group').map(g => g.getAttribute('aria-label'))).toEqual([
      'blocker',
      'should',
      'question',
      'nit',
    ])
  })

  it('marks confidence and verified', () => {
    const { container } = show(false)
    expect(container.textContent).toContain('95%')
    expect(screen.getByLabelText('Verified')).toBeTruthy()
  })

  it('shows no checkboxes or Post outside a pick', () => {
    show(false)
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0)
    expect(screen.queryByText(/^Post/)).toBeNull()
  })

  it('picks only live findings, and a group checkbox picks its group', () => {
    show(true)
    expect(screen.queryByLabelText('Pick finding 4')).toBeNull()
    expect(screen.queryByLabelText('Pick finding 5')).toBeNull()
    fireEvent.click(screen.getByLabelText('Pick every blocker'))
    expect(screen.getByLabelText<HTMLInputElement>('Pick finding 2').checked).toBe(true)
    expect(screen.getByText('Post 1')).toBeTruthy()
  })

  it('posts the picked findings with their drafts', async () => {
    show(true)
    fireEvent.click(screen.getByLabelText('Pick finding 3'))
    fireEvent.change(screen.getByLabelText('Comment for finding 3'), { target: { value: 'Why call it twice?' } })
    fireEvent.click(screen.getByText('Post 1'))
    await waitFor(() => expect(api.post).toHaveBeenCalledWith('7', { 3: 'Why call it twice?' }, [3]))
  })

  it('on a desk posts on the second press, and a changed pick or text asks for it anew', async () => {
    render(
      <OutwardConfirm.Provider value>
        <Findings id="7" findings={findings} mr={mr} sha="abc" pick reload={reload} />
      </OutwardConfirm.Provider>,
    )
    const post = () => screen.getByRole('button', { name: /^(Post \d|Confirm: Post)/ })
    const field = screen.getByLabelText('Comment for finding 3')
    fireEvent.click(screen.getByLabelText('Pick finding 3'))
    fireEvent.click(post())
    expect(post().getAttribute('aria-label')).toBe('Confirm: Post 1 comment to !41?')
    fireEvent.click(screen.getByLabelText('Pick finding 1'))
    fireEvent.click(post())
    expect(post().getAttribute('aria-label')).toBe('Confirm: Post 2 comments to !41?')
    fireEvent.change(field, { target: { value: 'Why?' } })
    fireEvent.click(post())
    expect(api.post).not.toHaveBeenCalled()
    fireEvent.click(post())
    await waitFor(() => expect(api.post).toHaveBeenCalledWith('7', { 1: 'Name it.', 3: 'Why?' }, [3, 1]))
  })

  it('keeps Post inert with nothing picked', () => {
    show(true)
    fireEvent.click(screen.getByText('Post 0'))
    expect(api.post).not.toHaveBeenCalled()
  })

  it('drops a finding and reopens a dropped one', async () => {
    show(true)
    fireEvent.click(screen.getByLabelText('Drop finding 1'))
    await waitFor(() => expect(api.edit).toHaveBeenCalledWith('7', 1, { status: 'dropped' }))
    fireEvent.click(screen.getByLabelText('Reopen finding 4'))
    await waitFor(() => expect(api.edit).toHaveBeenCalledWith('7', 4, { status: 'open' }))
  })

  it('keeps a comment whose save failed across a remount', async () => {
    const field = () => screen.getByLabelText<HTMLTextAreaElement>('Comment for finding 3')
    api.edit.mockResolvedValueOnce(false)
    const first = show(true)
    fireEvent.change(field(), { target: { value: 'Why?' } })
    fireEvent.blur(field())
    first.unmount()
    show(true)
    expect(field().value).toBe('Why?')
    fireEvent.blur(field())
    await waitFor(() => expect(localStorage.getItem('patrol:draft:findings:7:')).toBeNull())
  })

  it('starts with the findings already picked', () => {
    render(<Findings id="7" findings={[f({ n: 9, picked: true })]} mr={mr} sha="" pick reload={reload} />)
    expect(screen.getByLabelText<HTMLInputElement>('Pick finding 9').checked).toBe(true)
  })
})
