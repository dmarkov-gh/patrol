import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  BoardFixture,
  openIssueGroups,
  pageRoute,
  RefusedRead,
  useRoute,
  type IssueGroups,
  type IssueRow,
  type Outcome,
  type PhoneIssue,
  type PhoneLand,
  type PhoneQuestion,
  type Sent,
} from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { issueOf, issueRoute, POCKET_PAGE } from './index'
import { Pocket, type PocketGroup } from './pocket'

import type { PocketAct } from './act'

const send = vi.hoisted(() => () => vi.fn<(...args: unknown[]) => Promise<Sent>>())
const api = vi.hoisted(() => ({
  ...{ sendCommand: send(), sendAnswer: send(), sendTaskAnswer: send() },
  ...{ sendIssue: send(), sendComment: send() },
}))
const getPhoneIssue = vi.hoisted(() => vi.fn<(id: number, signal?: AbortSignal) => Promise<PhoneIssue>>())
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  ...api,
  getPhoneIssue,
}))

const NONE: IssueGroups = { work: [], queued: [], landed: [] }

const link = vi.hoisted(() => ({ ok: true }))
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  useAvailable: () => (link.ok ? { ok: true } : { ok: false, reason: 'patrol not answering' }),
}))

const GROUPS: PocketGroup[] = [
  [
    'Tasks',
    [
      {
        key: 'K-1',
        to: '#/task/K-1',
        verb: 'Answer planner',
        title: 'Tag the pictures service for prod now?',
        tone: 'you',
        icon: null,
        meta: ['your move', 'K-1'],
        card: { options: ['Tag now', 'Wait for the lesson'] },
      },
    ],
  ],
  ['Files', []],
  [
    'Area agents',
    [
      {
        key: 'ask7',
        to: '#/team/keeper',
        verb: 'Run the command',
        title: 'Prune the clean worktrees',
        tone: 'you',
        icon: null,
        meta: ['asks you'],
        card: {
          commands: ['cd /repo && scripts/patrol worktree prune'],
          facts: { pruned: '5' },
          mac: 'an approval allows a command there',
        },
      },
      {
        key: 'inbox',
        to: '#/team/user',
        verb: 'Open',
        title: 'Messages · 2 unread',
        tone: 'you',
        icon: null,
        meta: [],
        tally: false,
      },
    ],
  ],
]

const row = (title: string, to: string): PocketGroup[1][number] => ({
  key: title,
  to,
  verb: 'Do',
  title,
  tone: 'you',
  icon: null,
  meta: [],
})

const tab = (name: string) => screen.getByRole('button', { name })
const counts = () =>
  within(screen.getByRole('tablist'))
    .getAllByRole('button')
    .map(b => b.textContent)
const titles = () => screen.queryAllByRole('listitem').map(li => li.textContent?.replace(/^Do /, ''))

describe('Pocket', () => {
  it('draws every non-empty group in one list, counting the rows that wait', () => {
    render(<Pocket groups={GROUPS} issues={NONE} />)
    expect(tab('Your move').textContent).toContain('2')
    expect(screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)).toEqual(['Tasks', 'Area agents'])
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
  })

  it('opens a row’s card on a tap and closes it on the next', () => {
    render(<Pocket groups={GROUPS} issues={NONE} />)
    const row = screen.getByRole('button', { name: /Run the command/ })
    expect(row.getAttribute('aria-expanded')).toBe('false')
    fireEvent.click(row)
    const item = row.closest('li')
    if (!item) throw new Error('no row item')
    expect(within(item).getByText('cd /repo && scripts/patrol worktree prune')).toBeTruthy()
    expect(within(item).getByText('pruned')).toBeTruthy()
    expect(within(item).getByText('Act on the Mac: an approval allows a command there.')).toBeTruthy()
    fireEvent.click(row)
    expect(within(item).queryByText('Act on the Mac: an approval allows a command there.')).toBeNull()

    fireEvent.keyDown(screen.getByRole('button', { name: /Answer planner/ }), { key: 'Enter' })
    expect(screen.getByText('Options: Tag now · Wait for the lesson')).toBeTruthy()
  })

  it('holds no action on a card without one: every control only folds its row', () => {
    const { container } = render(<Pocket groups={GROUPS} issues={NONE} />)
    const rows = () => screen.getAllByRole('button').filter(b => !b.closest('[role="tablist"]'))
    for (const row of rows()) fireEvent.click(row)
    expect(container.querySelectorAll('ul button, ul a, input, textarea, select')).toHaveLength(0)
    expect(rows().every(b => b.hasAttribute('aria-expanded'))).toBe(true)
  })

  it('lists and counts on each tab only the rows leading there, any other row under Your move alone', () => {
    render(
      <Pocket
        groups={[
          ['Tasks', [row('task', '#/task/K-1'), row('release', '#/tasks#release-4')]],
          ['Reviews', [row('review', '#/reviews/3')]],
          ['Steward', [row('issue', '#/issues/issue/7'), row('instruction', '#/patrol/instructions#instruction-1')]],
        ]}
        issues={NONE}
      />,
    )
    expect(counts()).toEqual(['5Your move', '1Issues', '2Tasks', '1Reviews'])
    expect(titles()).toHaveLength(5)
    fireEvent.click(tab('Issues'))
    expect(titles()).toEqual(['issue'])
    fireEvent.click(tab('Tasks'))
    expect(titles()).toEqual(['task', 'release'])
    fireEvent.click(tab('Reviews'))
    expect(titles()).toEqual(['review'])
    expect(screen.queryByRole('heading', { level: 2 })).toBeNull()
  })

  it('keeps each tab’s scroll position and scrolls to the top on the current tab', () => {
    const main = document.body.appendChild(document.createElement('main'))
    Object.defineProperty(main, 'scrollTop', { value: 0, writable: true })
    const { unmount } = render(<Pocket groups={GROUPS} issues={NONE} />, { container: main })
    main.scrollTop = 120
    fireEvent.click(tab('Tasks'))
    expect(main.scrollTop).toBe(0)
    main.scrollTop = 40
    fireEvent.click(tab('Your move'))
    expect(main.scrollTop).toBe(120)
    fireEvent.click(tab('Tasks'))
    expect(main.scrollTop).toBe(40)
    fireEvent.click(tab('Tasks'))
    expect(main.scrollTop).toBe(0)
    unmount()
    main.remove()
  })

  it('says on a phone with a passkey whether Read asks Face ID, and until when it does not', () => {
    vi.useFakeTimers({ now: new Date(2026, 0, 5, 14, 22) })
    const tags: HTMLMetaElement[] = []
    const tag = (name: string, content: string) => {
      const m = Object.assign(document.createElement('meta'), { name, content })
      document.head.append(m)
      tags.push(m)
    }
    const line = () => screen.queryByText(/^Read and Seen/)?.textContent
    const drawn = () => {
      const { unmount } = render(<Pocket groups={GROUPS} issues={NONE} />)
      const text = line()
      unmount()
      return text
    }
    try {
      expect(drawn()).toBeUndefined()
      tag('patrol-entry', 'tailnet')
      tag('patrol-passkey', 'on')
      expect(drawn()).toBe('Read and Seen ask Face ID')
      tag('patrol-confirm', String(Date.now() / 1000 + 600))
      render(<Pocket groups={GROUPS} issues={NONE} />)
      expect(line()).toBe('Read and Seen need no Face ID until 14:32')
      act(() => void vi.advanceTimersByTime(600_000))
      expect(line()).toBe('Read and Seen ask Face ID')
    } finally {
      for (const m of tags) m.remove()
      vi.useRealTimers()
    }
  })

  it('says that nothing waits on an empty tab', () => {
    render(<Pocket groups={GROUPS} issues={NONE} />)
    fireEvent.click(tab('Issues'))
    expect(screen.queryAllByRole('listitem')).toHaveLength(0)
    expect(screen.getByText('No issues wait for you.')).toBeTruthy()
  })
})

const issueOn = (id: number, state: IssueRow['state'], flow: object = {}): IssueRow =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    ...{ id, category: 'bug', text: 'Issue ' + id, source: 'user', age: '1h', at: id, state },
    flow: { waiting: {}, ...flow },
  }) as unknown as IssueRow
const running = (step: string) => ({ id: 9, attempt: 1, step, round: 1, started: 1 })
const loaded = (over: Partial<PhoneIssue> = {}): PhoneIssue => ({
  ...{ id: 3, title: 'The whole title', body: 'The whole body', state: 'working', created: 1 },
  ...{ done_when: [], steps: [], asks: [], comments: [], shots: [] },
  ...over,
})

describe('open issues on the phone', () => {
  const WAITS: PocketGroup[] = [
    ['Steward', [row('asks', '#/issues/issue/7')]],
    ['GUARD', [{ ...row('told', '#/issues/issue/3#message-5'), card: { act: planner } }]],
  ]
  function Phone({ issues }: { issues: IssueRow[] }) {
    return (
      <BoardFixture.Provider value={testBoard({ steward: { issues } })}>
        <Pocket groups={WAITS} issues={openIssueGroups(issues)} issue={issueOf(useRoute())} />
      </BoardFixture.Provider>
    )
  }
  let main: HTMLElement
  beforeEach(() => {
    history.replaceState(null, '', '/#/' + pageRoute(POCKET_PAGE).join('/'))
    getPhoneIssue.mockReset().mockResolvedValue(loaded())
    main = document.body.appendChild(document.createElement('main'))
    Object.defineProperty(main, 'scrollTop', { value: 0, writable: true })
    return () => main.remove()
  })
  const drawn = (issues: IssueRow[]) => render(<Phone issues={issues} />, { container: main })
  const issues = [
    issueOn(7, 'asking'),
    issueOn(2, 'working', { trail: [running('code')] }),
    issueOn(4, 'open', { state: 'waiting', waiting: { reason: 'dep', ref: '#2' } }),
    issueOn(5, 'landed'),
    issueOn(6, 'done'),
    ...Array.from({ length: 12 }, (_, i) => issueOn(20 + i, 'new')),
  ]
  const opened = () => screen.findByRole('heading', { level: 1, name: 'The whole title' })

  it('lists each open issue once: the waiting rows, then its group, the eleventh behind Show more', () => {
    drawn(issues)
    expect(screen.queryByRole('heading', { name: /^In work/ })).toBeNull()
    fireEvent.click(tab('Issues'))
    expect(tab('Issues').textContent).toContain('2')
    expect(screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent)).toEqual([
      'Steward',
      'GUARD',
      'In work · 1',
      'Queued · 13',
      'Landed · 1',
    ])
    expect(titles().slice(0, 3)).toEqual(['asks', 'told', expect.stringContaining('Issue 2')])
    expect(titles()[2]).toMatch(/working.*#2.*code/)
    expect(titles()).toHaveLength(2 + 1 + 10 + 1)
    fireEvent.click(screen.getByRole('button', { name: 'Show 3 more' }))
    expect(titles()).toHaveLength(2 + 1 + 13 + 1)
    const said = titles().join('\n')
    expect(said).toContain('waits for #2')
    const times = (id: number) => said.split(` · #${id} · `).length - 1
    expect(issues.filter(i => times(i.id) !== 1).map(i => i.id)).toEqual([7, 6])
    expect(said).not.toContain('new')
  })

  it('opens an issue from its row and goes back to the list at its place', async () => {
    drawn(issues)
    fireEvent.click(tab('Issues'))
    main.scrollTop = 120
    fireEvent.click(screen.getByRole('button', { name: /^Issue 2\b/ }))
    expect(await opened()).toBeTruthy()
    expect(getPhoneIssue.mock.calls.map(([id]) => id)).toEqual([2])
    expect(main.scrollTop).toBe(0)
    expect(screen.queryByRole('tablist')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Issues' }))
    expect(await screen.findByRole('button', { name: /^Issue 2\b/ })).toBeTruthy()
    expect(main.scrollTop).toBe(120)
  })

  it('opens the issue a Your move row leads to, and Back keeps the text typed in its card', async () => {
    drawn(issues)
    fireEvent.click(screen.getByRole('button', { name: /told$/ }))
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'keep me' } })
    fireEvent.click(screen.getByRole('button', { name: 'Open #3 →' }))
    expect(await opened()).toBeTruthy()
    expect(getPhoneIssue.mock.calls.map(([id]) => id)).toEqual([3])
    fireEvent.click(screen.getByRole('button', { name: 'Your move' }))
    expect(await screen.findByRole('tablist')).toBeTruthy()
    expect(screen.getByRole('textbox')).toHaveProperty('value', 'keep me')
  })

  it('reads the open issue again when its row moves, and shows the new step', async () => {
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    const { rerender } = drawn(issues)
    expect(await opened()).toBeTruthy()
    expect(screen.getByText('code')).toBeTruthy()
    const steps = [{ id: 10, step: 'review', attempt: 1, round: 1, started: 2 }]
    getPhoneIssue.mockResolvedValue(loaded({ steps }))
    const trail = [{ ...running('code'), ended: 2 }, running('review')]
    rerender(<Phone issues={[issueOn(2, 'working', { trail })]} />)
    expect(await screen.findByText('Steps · 1')).toBeTruthy()
    expect(getPhoneIssue).toHaveBeenCalledTimes(2)
    expect(screen.queryByText('code')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Your move' }))
    expect(await screen.findByRole('tablist')).toBeTruthy()
  })

  it('keeps the lines of a text, links its #ID, and marks an ask closed without an answer', async () => {
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    const options = [{ key: 'a', label: 'Take it' }]
    const asks = [
      { id: 60, at: 1, question: 'Closed one', options, answered: 2 },
      { id: 61, at: 1, question: 'Answered one', options, answered: 2, answer_key: 'a', answer_text: 'today' },
    ]
    getPhoneIssue.mockResolvedValue(loaded({ body: 'first line\nafter #5', asks }))
    drawn(issues)
    const link = await screen.findByRole('link', { name: '#5' })
    expect(link.getAttribute('href')).toContain('#/issues/issue/5')
    expect(link.closest('p')?.querySelector('br')).toBeTruthy()
    const said = (question: string) => screen.getByText(question).closest('li')?.textContent
    expect(said('Closed one')).toContain('closed unanswered')
    expect(said('Answered one')).toContain('Take it · today')
    expect(said('Answered one')).not.toContain('closed unanswered')
  })

  it('answers an open ask on the issue itself, and leaves an action to its row', async () => {
    api.sendAnswer.mockReset().mockResolvedValue({ ok: true, flash: '' })
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    const asks = [
      { id: 60, at: 1, question: 'Go on?', options: [{ key: 'Continue', label: 'go on' }] },
      { id: 61, at: 1, question: 'Check the phone', options: [] },
    ]
    getPhoneIssue.mockResolvedValue(loaded({ asks }))
    drawn(issues)
    fireEvent.click(await screen.findByRole('button', { name: 'Continue' }))
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    expect(api.sendAnswer.mock.calls).toEqual([[60, 'Continue', '', undefined]])
    expect(screen.getAllByText('Answer it from its row in Your move.')).toHaveLength(1)
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /^Continue/ }).getAttribute('aria-disabled')).toBe('true'),
    )
  })

  it('folds the comments before the last ten, and no single step', async () => {
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    const comments = Array.from({ length: 12 }, (_, n) => ({ id: n, at: 1, author: 'user', body: `said ${n}.` }))
    const steps = Array.from({ length: 9 }, (_, n) => ({ id: n, step: `step${n}`, attempt: 1, round: 1, started: 1 }))
    getPhoneIssue.mockResolvedValue(loaded({ comments, steps }))
    drawn(issues)
    expect(await screen.findByText('said 2.')).toBeTruthy()
    expect(screen.getByText('step0')).toBeTruthy()
    expect(screen.queryByText('said 1.')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Earlier 2' }))
    expect(screen.getByText('said 0.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Earlier/ })).toBeNull()
  })

  it('opens a shot whole with Prev and Next and no link to the raw file', async () => {
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    const shots = ['list-390', ''].map((name, n) => ({ id: 40 + n, kind: 'shot', at: 1, name }))
    getPhoneIssue.mockResolvedValue(loaded({ id: 2, shots }))
    drawn(issues)
    fireEvent.click(await screen.findByRole('button', { name: 'list-390' }))
    const view = within(screen.getByRole('dialog', { name: 'list-390' }))
    expect(view.getByRole('button', { name: 'Previous' }).getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(view.getByRole('button', { name: 'Next' }))
    const second = screen.getByRole('dialog', { name: 'Shot 2' })
    expect(second.querySelector('img')?.getAttribute('src')).toContain('/issue/2/file/41')
    expect(second.querySelector('a')).toBeNull()
    fireEvent.click(within(second).getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('says an issue is closed on a 404 and offers another try on any other failure', async () => {
    history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
    getPhoneIssue.mockRejectedValue(new RefusedRead('not found', 404))
    const { unmount } = drawn(issues)
    expect(await screen.findByText('This issue is closed or gone.')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Your move' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    unmount()
    getPhoneIssue.mockRejectedValue(new Error('timed out'))
    render(<Phone issues={issues} />)
    expect((await screen.findByRole('alert')).textContent).toContain('timed out')
    getPhoneIssue.mockResolvedValue(loaded())
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await opened()).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  describe('writing from the phone', () => {
    const CANCELLED = { ok: false, flash: 'Face ID was cancelled', cancelled: true as const }
    const FIELD = { name: 'First line is the title' }
    beforeEach(() => {
      link.ok = true
      for (const f of Object.values(api)) f.mockReset().mockResolvedValue({ ok: true, flash: '' })
    })
    const toIssues = () => press(/^Issues$/)
    const toForm = () => press(/^New issue$/)
    const value = () => screen.getByRole<HTMLTextAreaElement>('textbox').value

    it('writes a new issue and opens it', async () => {
      api.sendIssue.mockResolvedValue({ ok: true, flash: '', issue: 2 })
      drawn(issues)
      expect(screen.queryByRole('button', { name: 'New issue' })).toBeNull()
      toIssues()
      main.scrollTop = 120
      toForm()
      expect(main.scrollTop).toBe(0)
      expect(screen.queryByRole('tablist')).toBeNull()
      expect(inert(/^File issue/)).toBe(true)
      type('🙂'.repeat(2001))
      press(/^File issue/)
      expect(screen.queryByRole('button', { name: /^Send/ })).toBeNull()

      type(' The title\nand `more` ')
      fireEvent.pointerDown(screen.getByRole('button', { name: /^Kind/ }), { button: 0, ctrlKey: false })
      fireEvent.click(await screen.findByRole('menuitemradio', { name: 'friction' }))
      press(/^File issue/)
      expect(api.sendIssue).not.toHaveBeenCalled()
      expect(screen.getByText('New issue · friction')).toBeTruthy()
      expect(screen.getByText(/^The title/).textContent).toBe('The title\nand `more`')
      press(/^Send/)
      expect(await opened()).toBeTruthy()
      expect(api.sendIssue.mock.calls).toEqual([['friction', 'The title\nand `more`']])
      expect(getPhoneIssue.mock.calls.map(([id]) => id)).toEqual([2])

      toIssues()
      expect(await screen.findByRole('tablist')).toBeTruthy()
      expect(main.scrollTop).toBe(120)
      toForm()
      expect(value()).toBe('')
    })

    it('keeps the user where they went when a send ends after they left the form', async () => {
      let answer = (_: Sent) => {}
      api.sendIssue.mockReturnValue(new Promise<Sent>(r => (answer = r)))
      drawn(issues)
      toIssues()
      toForm()
      type('late')
      press(/^File issue/)
      press(/^Send/)
      toIssues()
      await act(async () => answer({ ok: true, flash: '', issue: 2 }))
      expect(screen.getByRole('tablist')).toBeTruthy()
      expect(getPhoneIssue).not.toHaveBeenCalled()
      toForm()
      expect(value()).toBe('')
    })

    it('keeps each draft until its own send is accepted, and sends nothing again', async () => {
      getPhoneIssue.mockImplementation(async id => loaded({ id }))
      api.sendIssue.mockResolvedValue(CANCELLED)
      const { rerender } = drawn(issues)
      toIssues()
      toForm()
      type('new one')
      toIssues()
      press(/^Tasks$/)
      toIssues()
      toForm()
      expect(screen.getByRole('textbox', FIELD)).toHaveProperty('value', 'new one')
      press(/^File issue/)
      press(/^Send/)
      expect((await screen.findByRole('alert')).textContent).toBe('Face ID was cancelled')
      expect(value()).toBe('new one')
      expect(inert(/^File issue/)).toBe(false)
      toIssues()

      press(/^Issue 2\b/)
      fireEvent.change(await screen.findByRole('textbox', { name: 'Comment on #2' }), { target: { value: 'on two' } })
      toIssues()
      fireEvent.click(await screen.findByRole('button', { name: /^Issue 4\b/ }))
      expect(await screen.findByRole('textbox', { name: 'Comment on #4' })).toHaveProperty('value', '')
      toIssues()
      fireEvent.click(await screen.findByRole('button', { name: /^Issue 2\b/ }))
      expect(await screen.findByRole('textbox', { name: 'Comment on #2' })).toHaveProperty('value', 'on two')

      link.ok = false
      rerender(<Phone issues={[...issues]} />)
      press(/^Comment/)
      expect(screen.queryByRole('button', { name: /^Send/ })).toBeNull()
      link.ok = true
      rerender(<Phone issues={[...issues]} />)
      expect(api.sendComment).not.toHaveBeenCalled()
      press(/^Comment/)
      expect(screen.getByText('on two')).toBeTruthy()
      press(/^Send/)
      await waitFor(() => expect(value()).toBe(''))
      expect(api.sendComment.mock.calls).toEqual([[2, 'on two']])
      expect(api.sendIssue).toHaveBeenCalledTimes(1)
    })

    it('keeps an unsent comment readable when its issue closes', async () => {
      history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
      const { rerender } = drawn(issues)
      fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'one line\nand another' } })
      getPhoneIssue.mockRejectedValue(new RefusedRead('not found', 404))
      rerender(<Phone issues={issues.filter(i => i.id !== 2)} />)
      expect(await screen.findByText('This issue is closed or gone.')).toBeTruthy()
      expect(screen.getByText(/^one line/).textContent).toBe('one line\nand another')
      expect(screen.queryByRole('textbox')).toBeNull()
    })

    it('marks what came from a phone, and shows the code of a done-when line', async () => {
      history.replaceState(null, '', '/#/' + issueRoute(2).join('/'))
      const comments = [
        { id: 1, at: 1, author: 'user', body: 'by phone', from_phone: true },
        { id: 2, at: 1, author: 'user', body: 'by desk' },
      ]
      getPhoneIssue.mockResolvedValue(loaded({ comments, done_when: ['the `flag` is set'] }))
      drawn(issues)
      const said = async (body: string) => (await screen.findByText(body)).closest('li')?.textContent
      expect(await said('by phone')).toContain('from the phone')
      expect(await said('by desk')).not.toContain('from the phone')
      expect(screen.getByText('flag').tagName).toBe('CODE')
    })
  })
})

const planner: PocketAct = {
  kind: 'answer',
  ask: 9,
  task: 'K-1',
  options: [{ key: 'now', label: 'Tag now' }],
  mac: 'Drop it',
}
const issueAsk: PocketAct = { kind: 'issue', ask: 17, issue: 3, lead: 'Groom of #3', question: 'Which way?' }
// Issue 3 as patrol serves it, with the ask 17 of its step 2 open.
const asking = (ask: Partial<PhoneQuestion>, over: Partial<PhoneIssue> = {}) =>
  loaded({ asks: [{ id: 17, at: 1, step: 2, question: 'Which way?', options: [], ...ask }], ...over })
const DROP = { key: 'Drop', label: 'close the issue', refused: 'only on the Mac, it closes the issue' }
const agent: PocketAct = { kind: 'ask', ask: 4, to: 'the agent', done: true }
const read: PocketAct = { kind: 'read', label: 'Read', call: { cmd: 'delivery-read', args: { ids: [5] } } }
const part = (name: string, title: string) => ({
  name,
  title,
  repo: 'g/lesson',
  branch: name,
  items: [title + ' items'],
  done_when: [],
  size: 'S',
})
const design = (hash: string): PocketAct => ({
  kind: 'design',
  task: 'K-1',
  hash,
  design: {
    hash,
    parts: [
      { ...part('api', 'Add the query'), done_when: ['totals match the export'], test: ['the report opens'] },
      { ...part('web', 'Render the page'), team_review: false, after_items: [4], instructions: [12], host: 'api' },
    ],
  },
})

const page = (act: PocketAct, outcomes: Outcome[] = []) => (
  <BoardFixture.Provider value={testBoard({ outcomes })}>
    <Pocket groups={[['Tasks', [{ ...row('it', '#/task/K-1'), card: { act } }]]]} issues={NONE} />
  </BoardFixture.Provider>
)

function open(act: PocketAct) {
  const view = render(page(act))
  fireEvent.click(screen.getByRole('button', { name: /^Do/ }))
  return view
}

const press = (name: RegExp) => fireEvent.click(screen.getByRole('button', { name }))
const type = (value: string) => fireEvent.change(screen.getByRole('textbox'), { target: { value } })
const inert = (name: RegExp) => screen.getByRole('button', { name }).getAttribute('aria-disabled') === 'true'

describe('pocket actions', () => {
  beforeEach(() => {
    link.ok = true
    for (const f of Object.values(api)) f.mockReset().mockResolvedValue({ ok: true, flash: '', id: 'mine-1' })
    getPhoneIssue.mockReset()
  })
  const sends = () => Object.values(api).flatMap(f => f.mock.calls)

  it('sends nothing on opening a card and Read on one press', async () => {
    open(read)
    expect(sends()).toEqual([])
    press(/^Read/)
    expect(sends()).toEqual([['delivery-read', { ids: [5] }]])
    await waitFor(() => expect(inert(/^Read/)).toBe(true))
    expect(screen.getByRole('button', { name: /^Do/ })).toBeTruthy()
  })

  it('shows the option and the text on the first press and sends them on the second', async () => {
    open(planner)
    expect(screen.getByText('Drop it: only on the Mac.')).toBeTruthy()
    type(' after\nthe review ')
    press(/^Tag now/)
    expect(sends()).toEqual([])
    expect(screen.queryByText('Drop it: only on the Mac.')).toBeNull()
    expect(screen.getByText('Tag now')).toBeTruthy()
    expect(screen.getByText(/after\s+the review/).textContent).toBe('after\nthe review')
    press(/^Cancel/)
    expect(sends()).toEqual([])
    press(/^Reply/)
    press(/^Send/)
    expect(api.sendTaskAnswer.mock.calls).toEqual([['K-1', 9, '', 'after\nthe review']])
    await waitFor(() => expect(inert(/^Reply/)).toBe(true))
  })

  it('answers a question by its keys, a reply only with a text, and says why an option is the Mac’s', async () => {
    const options = [
      { key: 'Go', label: 'Do it as the groom proposes' },
      { key: 'Rework', label: 'Rework the card', reply: true },
      DROP,
    ]
    getPhoneIssue.mockResolvedValue(asking({ options }))
    open(issueAsk)
    expect(await screen.findByText('Drop: only on the Mac, it closes the issue.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Drop/ })).toBeNull()
    expect(inert(/^Rework/)).toBe(true)
    press(/^Go/)
    expect(screen.getByText(/Do it as the groom proposes/)).toBeTruthy()
    press(/^Send/)
    expect(api.sendAnswer.mock.calls).toEqual([[17, 'Go', '', undefined]])
  })

  it('answers a mockup once each of its shots is drawn, with their hash', async () => {
    const shots = [
      { id: 40, kind: 'shot', step: 2, at: 1, name: 'before' },
      { id: 41, kind: 'mockup', step: 2, at: 1, name: 'after' },
      { id: 42, kind: 'mockup', step: 1, at: 1, name: 'older' },
    ]
    const options = [
      { key: 'Approve', label: 'Approve the mockup' },
      { key: 'Rework', label: 'Redraw it', reply: true },
    ]
    getPhoneIssue.mockResolvedValue(asking({ options, shots_hash: 'h1' }, { shots }))
    const { container } = open(issueAsk)
    expect(await screen.findByText('Loading the shots · 0 of 2')).toBeTruthy()
    const images = () => [...container.querySelectorAll('img')]
    expect(images().map(i => i.getAttribute('src'))).toEqual([
      '/patrol/api/phone/issue/3/file/40?v=h1',
      '/patrol/api/phone/issue/3/file/41?v=h1',
    ])
    type('smaller')
    fireEvent.load(images()[0])
    expect(inert(/^Approve/) && inert(/^Rework/)).toBe(true)
    fireEvent.error(images()[1])
    expect(screen.getByText(/^1 of 2 shots did not load/)).toBeTruthy()
    expect(inert(/^Approve/) && inert(/^Rework/)).toBe(true)
    fireEvent.load(images()[1])
    press(/^Rework/)
    expect(sends()).toEqual([])
    expect(images()).toHaveLength(2)
    press(/^Cancel/)
    type('')
    press(/^Approve/)
    const flash = 'The shots moved after this screen loaded, so nothing was sent.'
    api.sendAnswer.mockResolvedValue({ ok: false, flash, moved: true })
    getPhoneIssue.mockResolvedValue(asking({ options, shots_hash: 'h2' }, { shots }))
    press(/^Send/)
    expect(await screen.findByText('Loading the shots · 0 of 2')).toBeTruthy()
    expect(screen.getByText(flash + ' Look at them again, then answer.')).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    for (const i of images()) fireEvent.load(i)
    type('smaller')
    press(/^Rework/)
    press(/^Send/)
    await waitFor(() =>
      expect(api.sendAnswer.mock.calls).toEqual([
        [17, 'Approve', '', { shots: 'h1' }],
        [17, 'Rework', 'smaller', { shots: 'h2' }],
      ]),
    )
  })

  const land = (tree: string): PhoneLand => ({
    tree,
    files: Array.from({ length: 10 }, (_, n) => `app/f${n}.go`),
    report: { at: 1, result: 'done', text: 'The land keeps its order.' },
    checks: { at: 1, result: 'passed', text: 'passed: 4 commands in 6m12s' },
    review: { at: 1, blockers: 0, shoulds: 0, nits: 2 },
  })
  const landOptions = [
    { key: 'Land', label: 'Land the change as it is' },
    { key: 'Land and reload', label: 'reload', refused: 'only on the Mac, it restarts patrol' },
    { key: 'Rework', label: 'redo', reply: true, refused: 'only on the Mac' },
    { key: 'Drop', label: 'close', refused: 'only on the Mac' },
  ]

  it('shows what a land takes, lands that tree, and after a moved change lands only what was read again', async () => {
    getPhoneIssue.mockResolvedValue(asking({ options: landOptions, land: land('t1') }))
    open(issueAsk)
    expect(await screen.findByText('The land keeps its order.')).toBeTruthy()
    expect(screen.getByText('passed').closest('p')?.textContent).toBe('passed · 4 commands in 6m12s')
    expect(screen.getByText('approve').closest('p')?.textContent).toBe('approve · 0 blockers · 2 nits')
    expect(screen.queryByText('app/f8.go')).toBeNull()
    press(/^Show 2 more/)
    expect(screen.getByText('app/f9.go')).toBeTruthy()
    expect(screen.getByText('Land and reload: only on the Mac, it restarts patrol.')).toBeTruthy()
    expect(screen.getByText('Rework, Drop: only on the Mac.')).toBeTruthy()
    press(/^Land$/)
    expect(sends()).toEqual([])
    const flash = 'The change moved after this screen loaded, so nothing landed.'
    api.sendAnswer.mockResolvedValue({ ok: false, flash, moved: true })
    getPhoneIssue.mockResolvedValue(asking({ options: landOptions, land: land('t2') }))
    press(/^Land this change/)
    expect(await screen.findByText(flash + ' Read it again, then press Land.')).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(inert(/^Land$/)).toBe(false)
    press(/^Land$/)
    press(/^Land this change/)
    await waitFor(() =>
      expect(api.sendAnswer.mock.calls).toEqual([
        [17, 'Land', '', { tree: 't1' }],
        [17, 'Land', '', { tree: 't2' }],
      ]),
    )
  })

  it.each([
    [
      { ok: false, flash: 'The change moved, so nothing landed.', moved: true as const },
      'The change moved, so nothing landed.',
    ],
    [{ ok: false, flash: 'the change ships with a blocker' }, 'Patrol refused: the change ships with a blocker'],
  ])('keeps why nothing landed over a land the Mac takes when read again: %o', async (answer, why) => {
    getPhoneIssue.mockResolvedValue(asking({ options: landOptions, land: land('t1') }))
    open(issueAsk)
    fireEvent.click(await screen.findByRole('button', { name: /^Land$/ }))
    api.sendAnswer.mockResolvedValue(answer)
    getPhoneIssue.mockResolvedValue(asking({ options: landOptions, refused: 'the change is another one' }))
    press(/^Land this change/)
    expect(await screen.findByText('Act on the Mac: the change is another one.')).toBeTruthy()
    expect(screen.getByText(why)).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Land/ })).toBeNull()
  })

  it('says why a refused ask is the Mac’s, with no control but Open', async () => {
    getPhoneIssue.mockResolvedValue(asking({ options: landOptions, refused: 'the change touches app/internal/web/' }))
    open(issueAsk)
    expect(await screen.findByText('Act on the Mac: the change touches app/internal/web/.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Land/ })).toBeNull()
  })

  it('says an ask the phone did not get is closed, and tries again after a failed read', async () => {
    getPhoneIssue.mockRejectedValue(new Error('timed out'))
    open(issueAsk)
    expect((await screen.findByRole('alert')).textContent).toContain('timed out')
    getPhoneIssue.mockResolvedValue(asking({ answered: 2 }))
    press(/^Try again/)
    expect(await screen.findByText('The ask is no longer open.')).toBeTruthy()
  })

  it('answers an agent in one line, after a second press', () => {
    open(agent)
    type('not\nyet')
    press(/^Refuse/)
    expect(sends()).toEqual([])
    expect(screen.getByText('not yet')).toBeTruthy()
    press(/^Send/)
    expect(sends()).toEqual([['area-ask', { id: 4, answer: 'refused', text: 'not yet' }]])
  })

  it('sends no text over 1000 characters, counting an emoji as one', () => {
    open(planner)
    type('🙂'.repeat(1001))
    expect(inert(/^Reply/)).toBe(true)
    expect(inert(/^Tag now/)).toBe(true)
    press(/^Reply/)
    expect(screen.queryByRole('button', { name: /^Send/ })).toBeNull()
    type('🙂'.repeat(1000))
    expect(inert(/^Reply/)).toBe(false)
  })

  it('approves the split on screen by its hash, and another split starts unconfirmed', () => {
    const { rerender } = open(design('a1'))
    expect(screen.getByText('Add the query')).toBeTruthy()
    expect(screen.getByText('Render the page items')).toBeTruthy()
    expect(screen.getByText('totals match the export')).toBeTruthy()
    expect(screen.getByText('the report opens')).toBeTruthy()
    expect(screen.getAllByText('Done when')).toHaveLength(1)
    expect(screen.getAllByText(/no team review/)).toHaveLength(1)
    const meta = screen.getByText(/no team review/).textContent
    for (const field of ['Next #4', 'instructions #12', 'branch web', 'host api']) expect(meta).toContain(field)
    press(/^Approve/)
    expect(sends()).toEqual([])
    rerender(page(design('b2')))
    expect(screen.queryByRole('button', { name: /^Approve this split/ })).toBeNull()
    press(/^Do/)
    press(/^Approve/)
    press(/^Approve this split/)
    expect(sends()).toEqual([['design-approve', { task: 'K-1', hash: 'b2' }]])
  })

  it.each([
    [{ ok: false, flash: 'the ask is no longer open' }, /the ask is no longer open/],
    [{ ok: false, flash: 'patrol not answering: timed out', down: true as const }, /timed out/],
    [{ ok: false, flash: 'Face ID was cancelled', cancelled: true as const }, /^Face ID was cancelled$/],
  ])('shows why a send failed, keeps the text and the row, and sends nothing again: %o', async (answer, why) => {
    api.sendTaskAnswer.mockResolvedValue(answer)
    const { rerender } = open(planner)
    type('keep me')
    press(/^Reply/)
    press(/^Send/)
    expect((await screen.findByRole('alert')).textContent).toMatch(why)
    expect(screen.getByRole('textbox')).toHaveProperty('value', 'keep me')
    expect(inert(/^Reply/)).toBe(false)
    link.ok = false
    rerender(page(planner))
    link.ok = true
    rerender(page(planner))
    expect(sends()).toHaveLength(1)
  })

  it('keeps a row’s typed text and busy state across tabs', async () => {
    open(planner)
    type('keep me')
    press(/^Issues$/)
    expect(screen.queryByRole('textbox')).toBeNull()
    press(/^Tasks$/)
    expect(screen.getByRole('textbox')).toHaveProperty('value', 'keep me')
    press(/^Reply/)
    press(/^Send/)
    press(/^Issues$/)
    press(/^Tasks$/)
    await waitFor(() => expect(inert(/^Reply/)).toBe(true))
    expect(sends()).toHaveLength(1)
  })

  it('shows the failed outcome of a command patrol took, and frees the card', async () => {
    const { rerender } = open(design('a1'))
    press(/^Approve/)
    press(/^Approve this split/)
    await waitFor(() => expect(inert(/^Approve/)).toBe(true))
    const error = 'the design changed; read it again'
    await act(async () =>
      rerender(page(design('a1'), [{ id: 'mine-1', cmd: 'design-approve', ok: false, error, at: 1 }])),
    )
    expect(screen.getByRole('alert').textContent).toContain(error)
    expect(inert(/^Approve/)).toBe(false)
  })

  const allInert = () => {
    for (const [a, name] of [
      [read, /^Read/],
      [planner, /^Tag now/],
      [agent, /^Refuse/],
      [design('a1'), /^Approve/],
    ] as const) {
      const { unmount } = open(a)
      expect(inert(name)).toBe(true)
      press(name)
      expect(screen.queryByRole('button', { name: /^Cancel/ })).toBeNull()
      unmount()
    }
    expect(sends()).toEqual([])
  }

  it('keeps every action inert while the stream is down', () => {
    link.ok = false
    allInert()
  })

  it.each([
    ['add', 3600],
    ['late', -60],
  ])('keeps every action inert on a phone without a passkey, whose block says %s', (state, left) => {
    const metas = { 'patrol-entry': 'tailnet', 'patrol-passkey': String(Math.floor(Date.now() / 1000) + left) }
    const added = Object.entries(metas).map(([name, content]) => {
      const m = document.createElement('meta')
      document.head.append(Object.assign(m, { name, content }))
      return m
    })
    try {
      const { container, unmount } = open(planner)
      expect(container.querySelector(`[data-passkey="${state}"]`)).toBeTruthy()
      type('keep me')
      expect(inert(/^Reply/)).toBe(true)
      unmount()
      allInert()
    } finally {
      for (const m of added) m.remove()
    }
  })
})
