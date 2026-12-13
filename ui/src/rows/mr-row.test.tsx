import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { inlineItem, mrActions } from './items'
import { MRLine } from './mr-row'

import type { MRRow } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const URL = 'https://git.example/g/p/-/merge_requests/7'

let seq = 0
const SHA = () => String(seq).padEnd(40, 'a')
const head = () => String(++seq).padEnd(40, 'a')

const mr = (over: Partial<MRRow> = {}): MRRow => ({
  name: '!7 p',
  url: URL,
  title: 'Retry',
  badge: 'ready',
  tone: 'done',
  sha: head(),
  approvals: 1,
  threads: 0,
  behind: 0,
  draft: false,
  next_tag: 'v1.4.3',
  next_minor: 'v1.5.0',
  can: { merge: true, tags: true },
  ...over,
})

beforeEach(() => runMock.mockClear())
afterEach(cleanup)

const open = () =>
  fireEvent.pointerDown(screen.getByRole('button', { name: 'Merge & tag' }), { button: 0, ctrlKey: false })
const confirm = async (name: string) =>
  act(async () => {
    fireEvent.click(await screen.findByRole('button', { name }))
  })

describe('the MR line', () => {
  it('shows the current reviewers, and none when the MR has none', () => {
    const { unmount } = render(<MRLine m={mr({ reviewers: ['ann', 'bob'] })} />)
    expect(screen.getByTitle('Reviewers').textContent).toBe('ann, bob')
    unmount()
    render(<MRLine m={mr()} />)
    expect(screen.queryByTitle('Reviewers')).toBeNull()
  })
})

describe('the MR line of a rebasing part', () => {
  it.each([
    [false, 'patrol resolves the rebase locally · part: team review'],
    [true, 'patrol resolves the rebase locally · part asks you'],
  ])('asking %s reads %s', (asks, text) => {
    const part = { id: 1, step: 'team-review', asks, rebase: true }
    render(<MRLine m={mr({ badge: '2 threads', tone: 'work', threads: 2, part })} />)
    expect(screen.getByText(text)).toBeTruthy()
    expect(screen.getByText('2 threads')).toBeTruthy()
  })
})

describe('the MR line’s threads', () => {
  it.each([
    [undefined, '2 threads to answer'],
    [{ id: 1, step: 'team-review', asks: false, rebase: false }, '2 threads · part: team review'],
    [{ id: 1, step: 'code', asks: true, rebase: false }, '2 threads · part asks you'],
  ])('read %o as %s', (part, text) => {
    render(<MRLine m={mr({ badge: '2 threads', tone: part ? 'work' : 'you', threads: 2, part })} />)
    expect(screen.getByText(text)).toBeTruthy()
  })
})

const more = async (label: string) => {
  fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
  const item = await screen.findByText(label)
  await act(async () => {
    fireEvent.click(item)
  })
}

describe('the MR line’s draft and reviewers', () => {
  const can = { draft: true, reviewers: true }

  it.each([
    [true, 'Mark ready', false],
    [false, 'Mark as draft', true],
  ])('with draft %s offers %s', async (draft, label, sent) => {
    render(<MRLine m={mr({ draft, can })} />)
    await more(label)
    expect(runMock).toHaveBeenCalledWith('mr-draft', { mr: URL, draft: sent })
  })

  it.each([
    [['cat'], 'Set 2 reviewers', 'ann,cat'],
    [['ann'], 'Remove reviewers', undefined],
  ])('toggling %o applies %s', async (toggles, button, names) => {
    render(<MRLine m={mr({ reviewers: ['ann'], reviewer_pick: ['bob', 'cat'], can })} />)
    await more('Reviewers')
    const apply = await screen.findByRole('menuitem', { name: 'Set 1 reviewer' })
    expect(apply.getAttribute('aria-disabled')).toBe('true')
    expect(screen.getAllByRole('menuitemcheckbox').map(x => x.textContent)).toEqual([
      'No reviewer',
      'bob',
      'cat',
      'ann',
    ])
    for (const name of toggles) fireEvent.click(screen.getByRole('menuitemcheckbox', { name }))
    expect(runMock).not.toHaveBeenCalled()
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitem', { name: button }))
    })
    expect(runMock).toHaveBeenCalledWith('mr-reviewers', { mr: URL, names })
  })
})

describe('the Merge & tag window', () => {
  it('sends nothing on the button; its window shows the next patch tag', async () => {
    render(<MRLine m={mr()} />)
    open()
    expect(runMock).not.toHaveBeenCalled()
    expect((await screen.findByLabelText('Tag')).getAttribute('value')).toBe('v1.4.3')
    expect(screen.getByRole('button', { name: 'Merge & tag v1.4.3' })).toBeTruthy()
  })

  it('sends the default tag', async () => {
    render(<MRLine m={mr()} />)
    open()
    await confirm('Merge & tag v1.4.3')
    expect(runMock).toHaveBeenCalledWith('merge', { mr: URL, sha: SHA(), tag: 'v1.4.3' })
  })

  it('sends the next minor and a typed version', async () => {
    const { unmount } = render(<MRLine m={mr()} />)
    open()
    fireEvent.click(await screen.findByRole('button', { name: 'Minor v1.5.0' }))
    await confirm('Merge & tag v1.5.0')
    expect(runMock).toHaveBeenLastCalledWith('merge', { mr: URL, sha: SHA(), tag: 'v1.5.0' })
    unmount()
    render(<MRLine m={mr()} />)
    open()
    fireEvent.change(await screen.findByLabelText('Tag'), { target: { value: ' v2.0.0 ' } })
    await confirm('Merge & tag v2.0.0')
    expect(runMock).toHaveBeenLastCalledWith('merge', { mr: URL, sha: SHA(), tag: 'v2.0.0' })
  })

  it('cannot send an empty tag', async () => {
    render(<MRLine m={mr()} />)
    open()
    fireEvent.change(await screen.findByLabelText('Tag'), { target: { value: '  ' } })
    expect(screen.getByTitle('Type a tag first').hasAttribute('disabled')).toBe(true)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('keeps the value on a board update and offers the new suggestion', async () => {
    const { rerender } = render(<MRLine m={mr()} />)
    open()
    fireEvent.change(await screen.findByLabelText('Tag'), { target: { value: 'v1.4.9' } })
    rerender(<MRLine m={mr({ next_tag: 'v1.4.4', next_minor: 'v1.5.0' })} />)
    expect(screen.getByDisplayValue('v1.4.9')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Use it' }))
    expect(screen.getByDisplayValue('v1.4.4')).toBeTruthy()
  })

  it('lists Merge & tag first in the ⋯ menu, opening the window, and no minor item', () => {
    const acts = mrActions(mr())
    const item = inlineItem(acts.inline[0], () => undefined)
    expect(item && item.label).toBe('Merge & tag')
    expect(item && item.cmd).toBeUndefined()
    expect(item && item.sends).toBe(true)
    expect(acts.menu.filter(Boolean)).toHaveLength(0)
  })

  it('keeps the two-click Merge on a repo without tags', async () => {
    render(<MRLine m={mr({ next_tag: undefined, next_minor: undefined, can: { merge: true } })} />)
    expect(screen.queryByRole('button', { name: 'Merge & tag' })).toBeNull()
    const btn = screen.getByRole('button', { name: 'Merge' })
    fireEvent.click(btn)
    expect(runMock).not.toHaveBeenCalled()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^Confirm/ }))
    })
    expect(runMock).toHaveBeenCalledWith('merge', { mr: URL, sha: SHA() })
  })
})
