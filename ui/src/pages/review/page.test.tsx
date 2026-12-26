import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PageMenu } from '../../app/block-layer'
import { CREW_OFF } from '../../crew/crew-section'
import { setRegistry } from '../../lib/registry'
import { PanelContext } from '../../lib/route'
import { setTeam } from '../../lib/roster'
import { ReviewPage } from '../../features/reviews'
import { KeyOutward } from '../../ui/cmd'
import { dropLocks } from '../../ui/held'
import { cardBanter, summed } from '../kit/fixtures'
import { Findings } from './findings'

import type { DocVersion } from '../../api/tracker'
import type { BanterPage } from '../../api/web'
import type { ItemView } from '../../lib/cards'
import type { ReviewDetail, SessionRow } from '../../lib/types'

const hold = vi.hoisted((): { cards: unknown[]; sessions: SessionRow[] } => ({ cards: [], sessions: [] }))

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const b = () =>
    testBoard({
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      leaders: [
        { role: 'inspector', name: 'Inspnick', intake: true, slots: 2, used: 0, busy: 0, cards: hold.cards },
      ] as never,
      sessions: hold.sessions,
    })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const api = vi.hoisted(() => ({
  commentIssue: vi.fn((_id: number, _text: string, _files?: File[]) => Promise.resolve(true)),
  answerAsk: vi.fn((_ask: number, _key: string, _text: string, _files?: File[]) => Promise.resolve(true)),
  getReview: vi.fn(() => new Promise<never>(() => {})),
  getIssue: vi.fn((_id: number, _signal?: AbortSignal) => new Promise<ItemView>(() => {})),
  getIssueBanter: vi.fn((_id: number, _before: string, _signal?: AbortSignal) => new Promise<BanterPage>(() => {})),
  run: vi.fn((_cmd: string, _arg?: string) => Promise.resolve(true)),
  postFindings: vi.fn((..._: unknown[]) => Promise.resolve(true)),
  getItemDocs: vi.fn((_id: number, _kind: string, _signal?: AbortSignal) => Promise.resolve<DocVersion[]>([])),
}))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

// A full review card, which the page draws without a fetch.
const review = (over: object) =>
  summed(
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    {
      id: 7,
      created: 1,
      updated: 1,
      kind: 'review',
      category: '',
      origin: 'patrol',
      repo: 'g/svc',
      mr: 'https://h/g/svc/-/merge_requests/7',
      title: 'MR 7',
      state: 'working',
      waiting: {},
      attempt: 1,
      shape: { level: 'review' },
      extra: { author: 'ann' },
      steps: [],
      ...over,
    } as unknown as ItemView,
  )

// The board's summary of a review: its trail without the steps.
const summary = (over: object): ItemView => ({ ...review(over), steps: undefined })

// A step of the review's reviewer, ended at `ended` (0: running).
const step = (name: string, ended: number) => ({
  id: ended + 1,
  item: 7,
  attempt: 1,
  step: name,
  round: 1,
  role: 'reviewer',
  started: 1,
  ended,
  result: ended ? 'done' : '',
  output: {},
})

const nameReviewer = () =>
  setRegistry({
    roles: [{ key: 'reviewer', label: 'Reviewer', name: 'Revnick', critter: 'owl', verb: 'reviewing' }],
    steps: [],
    stages: ['review'],
    routes: [],
    moved: {},
  })

const notes = () => new File(['# notes'], 'notes.md', { type: 'text/markdown' })

const drop = (box: HTMLElement, file: File) =>
  fireEvent.drop(box, { dataTransfer: { types: ['Files'], files: [file] } })

// The banter route serves the first hold.cards review as its fixture card pages it.
const serveBanter = () =>
  api.getIssueBanter.mockImplementation((_id, before, signal) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    cardBanter(hold.cards[0] as ItemView)(before, signal ?? new AbortController().signal),
  )

// A banter page of the user's comments with these bodies, newest last.
const pageOf = (...bodies: string[]): BanterPage => {
  const entries = bodies.map((body, i) => ({
    key: 'comment:' + (i + 1),
    ts: 10 + i,
    kind: 'comment',
    id: i + 1,
    comment: { id: i + 1, item: 7, at: 10 + i, author: 'user', body },
    row: { id: i + 1, ts: 10 + i, who: 'user', kind: 'comment', text: body },
  }))
  return { entries: entries.reverse(), total: entries.length, window: 20 }
}

beforeEach(() => {
  api.commentIssue.mockClear()
  api.answerAsk.mockClear()
  api.getIssue.mockClear()
  api.getIssueBanter.mockReset()
  serveBanter()
  hold.sessions = []
  api.run.mockClear()
})
afterEach(cleanup)
afterEach(() => dropLocks(''))

describe('the review hero crew', () => {
  const step = (name: string): SessionRow => ({ name, kind: 'step', item: 'review', state: 'running' })
  const heads = () => [...document.querySelectorAll('[data-crew-agent]')].map(b => b.getAttribute('data-crew-agent'))

  it('shows its own steps and none of another review', () => {
    hold.cards = [review({})]
    hold.sessions = [step('item:7:reviewer:1'), step('item:8:reviewer:1')]
    render(<ReviewPage id="7" />)
    expect(heads()).toEqual(['item:7:reviewer:1'])
  })

  it('keeps the block with its empty text when no step runs', () => {
    hold.cards = [review({})]
    render(<ReviewPage id="7" />)
    expect(screen.getByText(CREW_OFF)).toBeTruthy()
  })
})

describe('the review seen mark', () => {
  it('sends review-seen once when an unseen review opens', () => {
    hold.cards = [review({ state: 'done', extra: { author: 'ann', auto: true, unseen: true } })]
    const { rerender } = render(<ReviewPage id="7" />)
    rerender(<ReviewPage id="7" />)
    expect(api.run).toHaveBeenCalledTimes(1)
    expect(api.run).toHaveBeenCalledWith('review-seen', { ids: [7] })
  })

  it('sends nothing for a seen review', () => {
    hold.cards = [review({ state: 'done', extra: { author: 'ann', auto: true } })]
    render(<ReviewPage id="7" />)
    expect(api.run).not.toHaveBeenCalled()
  })

  it('shows the auto tag on a commented review', () => {
    hold.cards = [review({ state: 'waiting', extra: { author: 'ann', commented: true } })]
    render(<ReviewPage id="7" />)
    expect(screen.getByText('auto')).toBeTruthy()
  })
})

describe('the review stored decision', () => {
  const reason = "the review's chat is open"
  const at = Math.floor(Date.now() / 1000) - 900
  const held = () => review({ steps: [step('review', 5)], decided: { step: 'draft', reason, at } })

  it('says in the hero act line why a waiting review waits and since when', () => {
    hold.cards = [held()]
    render(<ReviewPage id="7" />)
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    expect(screen.getAllByText(reason)).toHaveLength(1)
  })

  it('says it once in the hero act line in Bridge too', () => {
    hold.cards = [held()]
    render(
      <PanelContext.Provider value={false}>
        <ReviewPage id="7" />
      </PanelContext.Provider>,
    )
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    expect(screen.getAllByText(reason)).toHaveLength(1)
  })

  it('shows no reason while the review asks the user', () => {
    hold.cards = [review({ state: 'asking', steps: [step('review', 5)], decided: { step: 'post', reason, at } })]
    const { unmount } = render(<ReviewPage id="7" />)
    expect(document.querySelector('[data-hero] [data-act]')?.textContent).not.toContain(reason)
    expect(screen.queryByText(reason, { exact: false })).toBeNull()
    unmount()
    render(
      <PanelContext.Provider value={false}>
        <ReviewPage id="7" />
      </PanelContext.Provider>,
    )
    expect(screen.queryByText(reason, { exact: false })).toBeNull()
  })
})

describe('the standing answer of a review', () => {
  it('sends a standing answer from the menu on its second press', async () => {
    const options = [
      { key: 'Post', label: 'Post the comments', action: 'post' },
      { key: 'Drop', label: 'Drop it', action: 'drop' },
    ]
    const asks = [{ id: 3, item: 7, at: 5, question: 'Post them?', options }]
    hold.cards = [review({ state: 'asking', shape: { level: 'comment' }, asks })]
    Reflect.set(globalThis, 'innerWidth', 1280)
    render(
      <PanelContext.Provider value={false}>
        <KeyOutward.Provider value>
          <ReviewPage id="7" />
        </KeyOutward.Provider>
      </PanelContext.Provider>,
    )
    const move = document.getElementById('review-move') ?? document.body
    move.tabIndex = -1
    move.focus()
    const { unmount } = render(
      <PageMenu acts={[]} route={['reviews', '7']} all={false} onAll={() => {}} onClose={() => unmount()} />,
    )
    const menu = screen.getByRole('menu')
    const digit = within(menu)
      .getAllByRole('menuitem')
      .map(el => /^(\d)Post the comments/.exec(el.textContent)?.[1])
      .find(Boolean)
    const press = () => fireEvent.keyDown(menu, { key: digit, code: 'Digit' + digit })
    press()
    expect(within(menu).getByText('Post the findings to !7?')).toBeTruthy()
    await new Promise(requestAnimationFrame)
    expect(api.answerAsk).not.toHaveBeenCalled()
    press()
    await waitFor(() => expect(api.answerAsk).toHaveBeenCalledOnce())
    expect(api.answerAsk).toHaveBeenCalledWith(3, 'Post', '')
  })
})

describe('the review Refresh button', () => {
  it('sends review-refresh for its review', async () => {
    hold.cards = [review({ state: 'done' })]
    render(<ReviewPage id="7" />)
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() =>
      expect(api.run.mock.calls.map(c => c.slice(0, 2))).toContainEqual(['review-refresh', { id: 7 }]),
    )
  })
})

describe('the review Retry button', () => {
  const sent = () => api.run.mock.calls.map(c => c.slice(0, 2))

  const send = (name: string) =>
    fireEvent.click(within(screen.getByRole('group', { name })).getByRole('button', { name }))

  it('sends review-retry with the failed step', async () => {
    hold.cards = [review({ steps: [step('review', 5), { ...step('refute', 9), result: 'failed' }] })]
    render(<ReviewPage id="7" />)
    fireEvent.click(screen.getByRole('button', { name: 'Retry refute' }))
    expect(sent()).not.toContainEqual(['review-retry', { id: 7, step: 'refute' }])
    send('Retry refute')
    await waitFor(() => expect(sent()).toContainEqual(['review-retry', { id: 7, step: 'refute' }]))
  })

  it('sends the typed comment with review-retry', async () => {
    hold.cards = [review({ steps: [step('review', 5), { ...step('refute', 9), result: 'failed' }] })]
    render(<ReviewPage id="7" />)
    fireEvent.click(screen.getByRole('button', { name: 'Retry refute' }))
    fireEvent.change(screen.getByLabelText('Comment to retry refute'), { target: { value: ' the cause is fixed ' } })
    send('Retry refute')
    await waitFor(() =>
      expect(sent()).toContainEqual(['review-retry', { id: 7, step: 'refute', note: 'the cause is fixed' }]),
    )
  })

  it('asks to confirm a post retry', async () => {
    hold.cards = [review({ steps: [{ ...step('post', 9), result: 'failed' }] })]
    render(<ReviewPage id="7" />)
    fireEvent.click(screen.getByRole('button', { name: 'Retry post' }))
    send('Retry post')
    expect(sent()).not.toContainEqual(['review-retry', { id: 7, step: 'post' }])
    fireEvent.click(screen.getByRole('button', { name: /^Confirm: / }))
    await waitFor(() => expect(sent()).toContainEqual(['review-retry', { id: 7, step: 'post' }]))
  })

  it('is hidden while a step runs and after a clean step', () => {
    hold.cards = [review({ steps: [{ ...step('refute', 9), result: 'failed' }, step('post', 0)] })]
    const { unmount } = render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: /^Retry/ })).toBeNull()
    unmount()
    hold.cards = [review({ steps: [step('review', 9)] })]
    render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: /^Retry/ })).toBeNull()
  })
})

describe('the review Stop and Reset', () => {
  const sent = () => api.run.mock.calls.map(c => c.slice(0, 2))
  const send = (name: string) =>
    fireEvent.click(within(screen.getByRole('group', { name })).getByRole('button', { name }))

  it('stops the running step with the typed comment', async () => {
    hold.cards = [review({ steps: [step('review', 0)] })]
    render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Stop step'))
    expect(sent()).not.toContainEqual(['review-stop', '7'])
    fireEvent.change(screen.getByLabelText('Comment to stop'), { target: { value: 'it hangs' } })
    send('Stop')
    await waitFor(() => expect(sent()).toContainEqual(['review-stop', { id: 7, note: 'it hangs' }]))
  })

  it('offers no Stop step while no step runs', async () => {
    hold.cards = [review({ steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    await screen.findByText('Reset to review')
    expect(screen.queryByText('Stop step')).toBeNull()
  })

  it('resets to review from the menu, with an optional comment, and offers no Skip', async () => {
    hold.cards = [review({ steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(screen.queryByText(/^Skip/)).toBeNull()
    fireEvent.click(await screen.findByText('Reset to review'))
    send('Reset to review')
    await waitFor(() => expect(sent()).toContainEqual(['review-reset', { id: 7 }]))
  })
})

describe('the review hero mascot', () => {
  const role = (key: string, critter: string) => ({ key, label: key, name: key, critter, verb: 'working' })
  const member = (key: string, nick: string, title: string) => ({ role: key, kind: key, nick, title, what: key })
  const ran = (step: string) => ({
    id: 1,
    item: 7,
    attempt: 1,
    step,
    round: 1,
    role: '',
    started: 1,
    ended: Math.floor(Date.now() / 1000),
    output: {},
  })
  const fresh = Math.floor(Date.now() / 1000)
  const drawn = (container: HTMLElement) => {
    const tip = container.querySelector('span.block[title]')
    return {
      critter: tip?.querySelector('svg')?.getAttribute('aria-label'),
      tip: tip?.getAttribute('title')?.split('\n')[0],
    }
  }

  beforeEach(() => {
    setRegistry({
      roles: [role('reviewer', 'reviewer'), role('patrol', 'patrol'), role('inspector', 'chameleon')],
      steps: [
        { key: 'review', stage: 'review', role: 'reviewer' },
        { key: 'refute', stage: 'refute', role: 'reviewer' },
        { key: 'post', stage: 'post', role: 'patrol' },
      ],
      stages: ['review'],
      routes: [],
      moved: {},
    })
    setTeam([
      {
        id: 'all',
        title: 'All',
        what: '',
        members: [
          member('reviewer', 'Revnick', 'Reviewer'),
          member('patrol', 'Patrol', 'Patrol'),
          member('inspector', 'Insnick', 'Inspector'),
        ],
      },
    ])
  })

  const reviewer = { critter: expect.stringMatching(/^(cat|dog) rest$/), tip: 'Revnick · Reviewer' }

  it('draws the role of a running step session', () => {
    hold.cards = [review({ steps: [ran('post')] })]
    hold.sessions = [{ name: 'item:7:reviewer:1', kind: 'step', item: 'review', state: 'running' }]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })

  it('draws one cat or dog with and without a running session', () => {
    hold.cards = [review({ steps: [ran('post')] })]
    hold.sessions = [{ name: 'item:7:reviewer:1', kind: 'step', item: 'review', state: 'running' }]
    const running = drawn(render(<ReviewPage id="7" />).container)
    cleanup()
    hold.sessions = []
    hold.cards = [review({ steps: [ran('review')] })]
    expect(drawn(render(<ReviewPage id="7" />).container)).toEqual(running)
  })

  it('draws the reviewer for a working review after the review step', () => {
    hold.cards = [review({ steps: [ran('review')] })]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })

  it('draws patrol for a working review after the post step', () => {
    hold.cards = [review({ steps: [ran('review'), ran('post')] })]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual({ critter: 'robot waits', tip: 'Patrol · Patrol' })
  })

  it('draws the reviewer for a working review with no steps', () => {
    hold.cards = [review({})]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })

  it('draws the reviewer on an asking review', () => {
    hold.cards = [review({ state: 'asking', steps: [ran('review')] })]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })

  it('draws the reviewer on a settled review', () => {
    hold.cards = [review({ state: 'done', steps: [ran('review')] })]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })

  it('draws the reviewer on a new review waiting on its gate', () => {
    hold.cards = [review({ state: 'new', created: fresh, extra: { author: 'ann', draft: true } })]
    const { container } = render(<ReviewPage id="7" />)
    expect(drawn(container)).toEqual(reviewer)
  })
})

describe('the review Banter', () => {
  beforeEach(nameReviewer)

  it('sends a comment with a file to the inspector', async () => {
    hold.cards = [review({})]
    render(<ReviewPage id="7" />)
    const box = screen.getByLabelText('Write to Inspnick')
    fireEvent.change(box, { target: { value: 'why this?' } })
    const file = notes()
    drop(box, file)
    await screen.findByText('notes.md')
    fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledWith(7, 'why this?', [file]))
  })

  it('shows a comment with its file in the feed', async () => {
    hold.cards = [
      review({
        comments: [{ id: 1, item: 7, at: 10, author: 'user', body: 'see this' }],
        artifacts: [{ id: 3, item: 7, comment: 1, kind: 'doc', path: '/w/log.txt', label: 'log.txt', at: 10 }],
      }),
    ]
    const page = pageOf('see this')
    const files = [{ kind: 'doc' as const, url: '/patrol/api/issue/7/file/3', name: 'log.txt' }]
    api.getIssueBanter.mockResolvedValue({
      ...page,
      entries: page.entries.map(e => ({ ...e, row: e.row && { ...e.row, files } })),
    })
    const { container } = render(<ReviewPage id="7" />)
    await screen.findByText('see this')
    const talk = container.querySelector('#review-talk')
    expect(talk?.textContent).toContain('see this')
    expect(talk?.querySelector('[title="log.txt"]')).not.toBeNull()
  })

  it('has no box on a settled review', () => {
    hold.cards = [review({ state: 'done', steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    expect(screen.queryByLabelText('Write to Inspnick')).toBeNull()
    expect(screen.queryByLabelText('Write to Revnick')).toBeNull()
  })

  it('writes to the reviewer once a review step ended', () => {
    hold.cards = [review({ steps: [step('review', 5), step('answer', 9)] })]
    render(<ReviewPage id="7" />)
    expect(screen.getByLabelText('Write to Revnick')).toBeTruthy()
    expect(screen.queryByLabelText('Write to Inspnick')).toBeNull()
  })

  it('writes to the reviewer from the first review step, running or not', () => {
    hold.cards = [review({ steps: [step('review', 0)] })]
    render(<ReviewPage id="7" />)
    expect(screen.getByLabelText('Write to Revnick')).toBeTruthy()
    expect(screen.queryByLabelText('Write to Inspnick')).toBeNull()
  })

  it('writes to the inspector while no review step started', () => {
    hold.cards = [review({ steps: [step('answer', 9)] })]
    render(<ReviewPage id="7" />)
    expect(screen.getByLabelText('Write to Inspnick')).toBeTruthy()
    expect(screen.queryByLabelText('Write to Revnick')).toBeNull()
  })
})

describe('a lean settled review', () => {
  beforeEach(nameReviewer)

  it('fetches the whole card and shows its steps and feed', async () => {
    const lean = summary({ state: 'done', lean: true, steps: [step('review', 5)] })
    hold.cards = [lean]
    api.getIssueBanter.mockResolvedValue(pageOf('late note'))
    api.getIssue.mockResolvedValueOnce({
      ...lean,
      lean: false,
      steps: [{ ...step('review', 5), output: { report: 'full report' } }],
      comments: [{ id: 1, item: 7, at: 10, author: 'user', body: 'late note' }],
    })
    const { container } = render(<ReviewPage id="7" />)
    expect(api.getIssue).toHaveBeenCalledWith(7, expect.anything())
    await waitFor(() => expect(container.querySelector('#review-talk')?.textContent).toContain('late note'))
    const head = screen.getByRole('button', { name: /^Steps/ })
    if (head.getAttribute('aria-expanded') !== 'true') fireEvent.click(head)
    expect(await screen.findByText('done: full report')).toBeTruthy()
  })

  it('shows a skeleton in Banter, not an empty feed, until the card arrives', async () => {
    const lean = summary({ state: 'done', lean: true, steps: [step('review', 5)] })
    hold.cards = [lean]
    api.getIssueBanter.mockResolvedValue(pageOf('late note'))
    let arrive = (_: ItemView) => {}
    api.getIssue.mockReturnValueOnce(new Promise<ItemView>(res => (arrive = res)))
    const { container } = render(<ReviewPage id="7" />)
    const talk = () => container.querySelector('#review-talk')
    expect(talk()?.querySelector('.shimmer')).not.toBeNull()
    expect(talk()?.textContent).not.toContain('Nothing said yet.')
    arrive(review({ state: 'done', comments: [{ id: 1, item: 7, at: 10, author: 'user', body: 'late note' }] }))
    await waitFor(() => expect(talk()?.textContent).toContain('late note'))
    expect(talk()?.querySelector('.shimmer')).toBeNull()
  })

  it('shows the error when the fetch fails', async () => {
    hold.cards = [summary({ state: 'done', lean: true, steps: [step('review', 5)] })]
    api.getIssue.mockRejectedValueOnce(new Error('no such item'))
    render(<ReviewPage id="7" />)
    expect(await screen.findByText('no such item')).toBeTruthy()
  })

  it('fetches nothing for a card that carries its steps', () => {
    hold.cards = [review({ steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    expect(api.getIssue).not.toHaveBeenCalled()
  })
})

describe('the review hero during an answer', () => {
  beforeEach(nameReviewer)

  const answering = (state: string, reason?: string) => {
    hold.cards = [review({ state, waiting: reason ? { reason } : {}, steps: [step('review', 5), step('answer', 0)] })]
    hold.sessions = [{ name: 'item:7:reviewer:2', kind: 'step', item: 'review', state: 'running', busy: true }]
    return render(<ReviewPage id="7" />).container
  }

  it('says the reviewer is on it and reads what runs on an asking review', () => {
    const text = answering('asking').textContent
    expect(text).toContain('On it')
    expect(text).toContain('answering your comment')
    expect(text).not.toContain('reading the change')
  })

  it('says the reviewer is on it and reads what runs on a waiting review', () => {
    const text = answering('waiting', 'author').textContent
    expect(text).toContain('On it')
    expect(text).not.toContain('All clear')
    expect(text).toContain('answering your comment')
  })

  it('reads the change while a review step runs', () => {
    hold.cards = [review({ state: 'asking', steps: [step('review', 0)] })]
    hold.sessions = [{ name: 'item:7:reviewer:1', kind: 'step', item: 'review', state: 'running', busy: true }]
    const text = render(<ReviewPage id="7" />).container.textContent
    expect(text).toContain('reading the change')
  })
})

describe('the review pick', () => {
  beforeEach(nameReviewer)

  const asking = () =>
    review({
      state: 'asking',
      asks: [
        {
          id: 4,
          item: 7,
          at: 5,
          question: 'Pick',
          options: [
            { key: 'Post', label: 'post', action: 'post' },
            { key: 'Again', label: 'again', action: 'reply' },
            { key: 'Done', label: 'done', action: 'drop' },
          ],
        },
      ],
    })

  it('keeps the Banter box beside the open pick, to the reviewer after a review step', () => {
    hold.cards = [summed({ ...asking(), steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    expect(screen.getByLabelText('Write to Revnick')).toBeTruthy()
    expect(screen.getByLabelText('What to look at again')).toBeTruthy()
  })

  it('answers Review again with text and a file beside the Banter box', async () => {
    hold.cards = [asking()]
    render(<ReviewPage id="7" />)
    expect(screen.getByLabelText('Write to Inspnick')).toBeTruthy()
    const box = screen.getByLabelText('What to look at again')
    const again = screen.getByRole('button', { name: /^Review again/ })
    expect(again.getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(box, { target: { value: ' check the cache ' } })
    const file = notes()
    drop(box, file)
    await screen.findByText('notes.md')
    fireEvent.click(screen.getByRole('button', { name: 'Review again' }))
    await waitFor(() => expect(api.answerAsk).toHaveBeenCalledWith(4, 'Again', 'check the cache', [file]))
    expect(screen.getByRole('button', { name: /^Post nothing/ })).toBeTruthy()
  })

  it('approves from the open pick with the review id', async () => {
    api.run.mockClear()
    hold.cards = [asking()]
    const { container } = render(<ReviewPage id="7" />)
    const move = container.querySelector<HTMLElement>('#review-move')
    if (!move) throw new Error('the pick box is missing')
    fireEvent.click(within(move).getByRole('button', { name: 'Approve' }))
    fireEvent.click(within(move).getByRole('button', { name: /^Confirm: / }))
    await waitFor(() =>
      expect(api.run.mock.calls.map(c => c.slice(0, 2))).toContainEqual([
        'review-verdict',
        { id: 7, verdict: 'approve' },
      ]),
    )
  })

  it.each([/^Post 1/, /Post nothing/])('blocks every other answer to the pick after %s', async first => {
    api.postFindings.mockClear()
    hold.cards = [asking()]
    const finding = { n: 1, severity: 'should', path: 'a.go', line: 1, text: 'Fix it', comment: '', status: 'open' }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const detail = { findings: [{ ...finding, posted: false, picked: true }] } as unknown as ReviewDetail
    render(<ReviewPage id="7" fixed={{ detail, events: [] }} />)
    fireEvent.change(screen.getByLabelText('What to look at again'), { target: { value: 'again' } })
    const answers = [/^Post 1/, /Post nothing/, /^Review again/].map(name => screen.getByRole('button', { name }))
    const press = screen.getByRole('button', { name: first })
    // Post nothing takes a second click to confirm.
    if (first.test('Post nothing')) fireEvent.click(press)
    await act(async () => {
      fireEvent.click(press)
    })
    for (const b of answers) {
      expect(b.getAttribute('aria-disabled')).toBe('true')
      fireEvent.click(b)
      fireEvent.click(b)
    }
    expect(api.postFindings.mock.calls.length + api.answerAsk.mock.calls.length).toBe(1)
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Pick finding 1' }).disabled).toBe(true)
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Comment for finding 1' }).readOnly).toBe(true)
    expect(screen.getByRole('button', { name: 'Drop finding 1' }).getAttribute('aria-disabled')).toBe('true')
  })

  it.each([
    ['stays busy after ok', true, 'true'],
    ['frees on a failure', false, null],
  ])('sends Post N once and %s with its picks', async (_, ok, disabled) => {
    api.postFindings.mockClear()
    api.postFindings.mockResolvedValueOnce(ok)
    const finding = { n: 1, severity: 'should', path: 'a.go', line: 1, text: 'Fix it', comment: '', status: 'open' }
    render(
      <Findings
        id="7"
        ask={4}
        findings={[{ ...finding, posted: false, picked: true }]}
        mr=""
        sha=""
        pick
        reload={() => {}}
      />,
    )
    const post = screen.getByRole('button', { name: /^Post 1/ })
    await act(async () => {
      fireEvent.click(post)
    })
    expect(post.getAttribute('aria-disabled')).toBe(disabled)
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Pick finding 1' }).checked).toBe(true)
    if (ok) fireEvent.click(post)
    expect(api.postFindings).toHaveBeenCalledTimes(1)
  })

  it('keeps Approve and Request changes on a waiting review after Post nothing', async () => {
    hold.cards = [review({ state: 'waiting', waiting: { reason: 'author' }, steps: [step('review', 5)] })]
    render(<ReviewPage id="7" />)
    expect(screen.getByRole('button', { name: 'Review again' })).toBeTruthy()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(await screen.findByText('Request changes')).toBeTruthy()
    expect(screen.getByText('Approve')).toBeTruthy()
  })
})

describe('a review frozen by the inspector intake', () => {
  it('shows the step it waits to start and a Start that sends item-start', async () => {
    hold.cards = [review({ frozen: 'post' })]
    render(<ReviewPage id="7" />)
    expect(screen.getByText('frozen: waits to start post')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /^Run · / }))
    fireEvent.click(screen.getAllByRole('button', { name: /^Start/ })[0])
    await waitFor(() =>
      expect(api.run.mock.calls.map(c => c.slice(0, 2))).toContainEqual(['item-start', { item: '7' }]),
    )
  })

  it('shows a Stop and no frozen note on a review that runs', () => {
    hold.cards = [review({})]
    render(<ReviewPage id="7" />)
    expect(screen.queryByText(/frozen:/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /^Run · / }))
    expect(screen.getAllByRole('button', { name: /^Stop/ }).length).toBeGreaterThan(0)
    expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull()
  })
})

describe('the review terminal item', () => {
  const detail = (worktree: string) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({
      id: '7',
      url: 'https://h/g/svc/-/merge_requests/7',
      repo: 'g/svc',
      worktree,
      args: [],
      state: 'working',
      sha: 'a',
      head: 'a',
      reviewed_sha: 'a',
      verdict: '',
      summary: '',
      findings: [],
      replies: [],
    }) as unknown as ReviewDetail
  const openMenu = () => fireEvent.pointerDown(screen.getAllByLabelText('More')[0], { button: 0, ctrlKey: false })

  it('sends review-console from the more-menu when the worktree exists', async () => {
    hold.cards = [review({})]
    render(<ReviewPage id="7" fixed={{ detail: detail('/r/g/svc/.claude/worktrees/review-7'), events: [] }} />)
    openMenu()
    fireEvent.click(await screen.findByText('Terminal in this worktree'))
    await waitFor(() =>
      expect(api.run.mock.calls.map(c => c.slice(0, 2))).toContainEqual(['review-console', { id: 7 }]),
    )
  })

  it('hides the item without a worktree', () => {
    hold.cards = [review({})]
    render(<ReviewPage id="7" fixed={{ detail: detail(''), events: [] }} />)
    openMenu()
    expect(screen.queryByText('Terminal in this worktree')).toBeNull()
  })
})

describe('the review chat buttons', () => {
  const sent = () => api.run.mock.calls.map(c => c.slice(0, 2))

  it('starts review-chat from the Chat launch popover while no chat runs', async () => {
    hold.cards = [review({ state: 'waiting' })]
    render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: 'Go to chat' })).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Chat' }), { button: 0, ctrlKey: false })
    expect(sent()).not.toContainEqual(['review-chat', { id: 7 }])
    fireEvent.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() => expect(sent()).toContainEqual(['review-chat', { id: 7 }]))
  })

  it('shows Go to chat and Close chat in place of Chat while chat-review-7 runs', async () => {
    hold.cards = [review({ state: 'waiting' })]
    hold.sessions = [{ name: 'chat-review-7', kind: 'chat', state: 'running' }]
    render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: 'Chat' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Go to chat' }))
    await waitFor(() => expect(sent()).toContainEqual(['focus', { name: 'chat-review-7' }]))
    const close = screen.getByRole('button', { name: 'Close chat' })
    fireEvent.click(close)
    expect(sent()).not.toContainEqual(['session-stop', { name: 'chat-review-7' }])
    fireEvent.click(close)
    await waitFor(() => expect(sent()).toContainEqual(['session-stop', { name: 'chat-review-7' }]))
  })

  it('offers no chat on a settled review or beside a running step', () => {
    hold.cards = [review({ state: 'done' })]
    const { unmount } = render(<ReviewPage id="7" />)
    expect(screen.queryByRole('button', { name: 'Chat' })).toBeNull()
    unmount()
    hold.cards = [review({})]
    hold.sessions = [{ name: 'item:7:reviewer:1', kind: 'step', item: 'review', state: 'running' }]
    render(<ReviewPage id="7" />)
    expect(screen.getByRole('button', { name: 'Chat' }).getAttribute('aria-disabled')).toBe('true')
  })
})

describe('the review texts and hero', () => {
  const reviewed = (ended: number, report: string) => ({ ...step('review', ended), output: { report } })
  const twice = () => {
    hold.cards = [review({ state: 'done', steps: [reviewed(5, 'FIRST-REPORT'), reviewed(9, 'SECOND-REPORT')] })]
  }

  beforeEach(() => {
    localStorage.clear()
    location.hash = '#/reviews/7'
  })

  it('links the latest summary under the head and folds the older one', async () => {
    twice()
    render(<ReviewPage id="7" />)
    await screen.findByText('SECOND-REPORT')
    const links = within(screen.getByRole('navigation', { name: 'Texts' })).getAllByRole('link')
    expect(links.map(a => a.textContent)).toEqual(['Summary'])
    expect(links[0].getAttribute('href')?.split('#').at(-1)).toBe('text-summary-v2')
    expect(screen.getByText('SECOND-REPORT')).toBeTruthy()
    expect(screen.queryByText('FIRST-REPORT')).toBeNull()
    expect(screen.queryByText('What it changes')).toBeNull()
  })

  it('opens a folded block and flashes it when an anchor names it', async () => {
    twice()
    render(<ReviewPage id="7" />)
    location.hash = '#/reviews/7#text-summary-v1'
    await waitFor(() => expect(document.getElementById('text-summary-v1')?.hasAttribute('data-flash')).toBe(true))
    expect(screen.getByText('FIRST-REPORT')).toBeTruthy()
  })

  it('draws the hero without the title line in the panel, and in Bridge with the head in its band', () => {
    hold.cards = [review({})]
    const { unmount } = render(<ReviewPage id="7" />)
    const hero = document.querySelector('[data-hero]')
    expect(hero).not.toBeNull()
    expect(hero?.textContent).not.toContain('MR 7')
    unmount()
    render(
      <PanelContext.Provider value={false}>
        <ReviewPage id="7" />
      </PanelContext.Provider>,
    )
    const band = document.querySelector('[data-hero]')
    expect(document.querySelectorAll('[data-hero]')).toHaveLength(1)
    expect(band?.contains(screen.getByRole('heading', { level: 1 }))).toBe(true)
    expect(band?.contains(document.getElementById('review-talk'))).toBe(false)
    expect(document.getElementById('review-talk')).not.toBeNull()
  })
})
