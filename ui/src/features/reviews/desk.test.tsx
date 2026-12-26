import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { ReviewDesk } from './desk'
import { landingOf, reviewViews, type ReviewView } from './desk-rows'
import { BoardFixture, ColAuthor, ColNew, ColPick, ColReviewing, ColVerdict } from '../../sdk'
import { stubLayout, testArea, testBoard } from '../../sdk/testing'

import type { Ask, Board, Diff, ItemView, ReviewDetail } from '../../sdk'

const NOW = Math.floor(Date.now() / 1000)

const finding = (n: number, over: Partial<ReviewDetail['findings'][number]> = {}) => ({
  n,
  severity: 'should',
  path: 'a.go',
  line: n,
  text: 'Finding ' + n,
  comment: '',
  status: 'open',
  posted: false,
  ...over,
})

let findings: ReviewDetail['findings'] = []
let diff: () => Response = () => new Response('{}')

const detail = (): Partial<ReviewDetail> => ({
  id: '1',
  url: 'https://git.example/group/svc/-/merge_requests/1',
  repo: 'group/svc',
  reviewed_sha: 'abcdef1234',
  findings,
})

const patchOf = (line: string): Partial<Diff> => ({
  repo: 'svc',
  branch: 'b',
  base: 'main',
  scope: 'branch',
  commits: [],
  dirty: false,
  untracked: [],
  patch: `diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+${line}\n`,
})

const answerOf = (url: string): Response => {
  if (/\/review\/\d+\/diff$/.test(url)) return diff()
  if (/\/api\/review\/\d+$/.test(url)) return new Response(JSON.stringify(detail()))
  if (url.includes('/docs/')) return new Response('[]')
  if (url.includes('/banter')) return new Response('{"entries":[],"total":0,"window":0}')
  return new Response('{"ok":true}')
}
const sent = vi.fn((url: string, _init?: RequestInit) => Promise.resolve(answerOf(url)))
// What left the page, without the seen mark.
const writes = () => sent.mock.calls.filter(([url, init]) => init?.method === 'POST' && url !== '/patrol/review-seen')
const formOf = (url: string) =>
  writes()
    .filter(([u]) => u === url)
    .flatMap(([, init]) => (init?.body instanceof URLSearchParams ? [init.body] : []))
const argsOf = (cmd: string): unknown[] => formOf('/patrol/' + cmd).map(body => JSON.parse(body.get('args') ?? ''))

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  Reflect.set(globalThis, 'innerWidth', 1280)
  vi.stubGlobal('fetch', sent)
  findings = []
  diff = () => new Response(JSON.stringify(patchOf('new')))
})
afterEach(() => {
  cleanup()
  sent.mockClear()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const press = (code: string, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, ...more })
const enter = () => press('Enter', { key: 'Enter' })
// Into the record, then its main action.
const enterMain = () => {
  enter()
  enter()
}
const letter = (key: string) => press('Key' + key.toUpperCase(), { key })
const picked = () => document.querySelector('[data-desk-row][aria-current]')?.getAttribute('data-desk-row')
const menu = () => screen.queryByRole('menu')
const items = () => [...(menu()?.querySelectorAll('[role="menuitem"]') ?? [])]
const footer = () => screen.getByRole('contentinfo')
const said = () => within(footer()).getByRole('status').textContent
const onEnter = () => /⏎(.*?)←?↑↓/.exec(footer().textContent)?.[1]
const loaded = (n: number) => screen.findByLabelText('Pick finding ' + n)
const toRow = () => document.querySelector<HTMLElement>('[data-desk-row][aria-current]')?.focus()

function review(id: number, column: string, state: ItemView['state'], over: Partial<ItemView> = {}): ItemView {
  return {
    id,
    created: NOW,
    updated: NOW,
    kind: 'review',
    category: 'bug',
    origin: 'mr',
    repo: 'group/svc',
    mr: 'https://git.example/group/svc/-/merge_requests/' + id,
    title: 'Change ' + id,
    state,
    waiting: {},
    shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
    files: [],
    attempt: 1,
    column,
    steps: [],
    ...over,
  }
}

const OPTIONS: Ask['options'] = [
  { key: 'Again', label: 'Review it again', action: 'reply' },
  { key: 'Done', label: 'Post nothing', action: 'drop' },
]

const askOf = (id: number, options = OPTIONS): Ask => ({
  id,
  item: 0,
  at: NOW,
  question: 'It changes the clock.',
  options,
})

const asking = (id: number, ask: Ask, over: Partial<ItemView> = {}) =>
  review(id, ColPick, 'asking', { ask, asks: [ask], ...over })

const board = (cards: ItemView[], over: Partial<Board> = {}): Board =>
  testBoard({
    ...over,
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [{ role: 'inspector', cards }] as unknown as Board['leaders'],
  })

const desk = (b: Board) => (
  <BoardFixture.Provider value={b}>
    <ReviewDesk q="" setQ={() => {}} />
  </BoardFixture.Provider>
)

describe('the review views', () => {
  const b = board([
    asking(1, askOf(10)),
    review(2, ColReviewing, 'working'),
    review(3, ColAuthor, 'waiting'),
    review(4, ColNew, 'new'),
    review(5, ColVerdict, 'done', { closed: NOW }),
  ])
  const views = reviewViews(b, '')
  const refs = (view: ReviewView) => Object.fromEntries(views[view].groups.map(g => [g.id, g.rows.map(r => r.ref)]))

  it('hold their groups, those that wait for the user first', () => {
    expect(refs('open')).toEqual({ yours: ['!1'], work: ['!2'], author: ['!3'], queued: ['!4'] })
    expect(refs('closed')).toEqual({ closed: ['!5'] })
    expect(views.open).toMatchObject({ total: 4, yours: 1 })
  })

  it('list in the log what starts next and what was done', () => {
    const ran = { id: 7, area: 'inspector', kind: 'message', started: NOW - 120, ended: NOW - 60, result: 'clean' }
    const inspector = {
      role: 'inspector',
      cards: [],
      next: [
        { kind: 'job', name: 'stuck', does: 'Looks for reviews that wait long', at: NOW + 600, ended: NOW - 300 },
        { kind: 'deep', name: 'deep pass', does: 'Reads its zone' },
      ],
    }
    const log = reviewViews(
      testBoard({
        areas: [
          testArea('inspector', { runs: [{ ...ran, output: { result: 'clean', report: 'All move.' }, outcome: {} }] }),
        ],
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        leaders: [inspector] as unknown as Board['leaders'],
      }),
      '',
    ).log
    expect(log.groups.map(g => [g.id, g.rows.map(r => [r.ref, r.title, r.state])])).toEqual([
      [
        'next',
        [
          ['deep pass', 'Reads its zone', 'when due'],
          ['check', 'Looks for reviews that wait long', expect.stringMatching(/^last /)],
        ],
      ],
      ['done', [['reply', 'All move.', 'no action']]],
    ])
  })

  it('land a link to a review on its row', () => {
    expect(landingOf(b, 'review-2')).toMatchObject({ view: 'open', key: 'review:2' })
    expect(landingOf(b, 'review-5')).toMatchObject({ view: 'closed', key: 'review:5' })
    expect(landingOf(b, 'no-such')).toBeUndefined()
  })

  it.each([
    ['sq-board', { view: 'open' }],
    ['sq-board-work', { view: 'open', key: 'review:2' }],
    ['sq-board-closed', { view: 'closed', key: 'review:5' }],
  ])('land a link to the group %s', (anchor, want) => expect(landingOf(b, anchor)).toEqual({ ...want, flash: anchor }))

  it('turn on [ and ]', () => {
    render(desk(b))
    expect(picked()).toBe('review:1')
    press('BracketRight')
    expect(picked()).toBe('review:5')
    press('BracketLeft')
    press('ArrowDown')
    expect(picked()).toBe('review:2')
  })
})

describe('a review’s question', () => {
  const PICKS = [finding(1, { picked: true, comment: 'Use the clock.' }), finding(2, { picked: true }), finding(3)]

  it('opens on Enter whole, with its answers on letters, and a quick second Enter sends nothing', async () => {
    findings = PICKS
    render(desk(board([asking(1, askOf(11))])))
    await loaded(1)
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      expect(onEnter()).toBe('open')
      enter()
      expect([onEnter(), menu()]).toEqual(['Answer', null])
      enter()
      expect(menu()?.textContent).toContain('It changes the clock.')
      expect(items().map(x => x.querySelector('kbd')?.textContent)).toEqual(['f', 'a', 'b', 'c', 'd', 'w'])
      expect(items()[0].textContent).toContain('Pick findings · 3')
      expect(onEnter()).toBe('Post 2 comments')
      vi.advanceTimersByTime(450)
      enter()
      vi.advanceTimersByTime(600)
      enter()
      expect(onEnter()).toBe('Post 2 comments to !1?')
      expect(writes()).toEqual([])
    } finally {
      vi.useRealTimers()
    }
  })

  it('posts on the second press just the picks and the texts the card shows', async () => {
    findings = PICKS
    render(desk(board([asking(1, askOf(12))])))
    fireEvent.click(await loaded(3))
    fireEvent.click(screen.getByLabelText('Pick finding 2'))
    fireEvent.change(screen.getByLabelText('Comment for finding 3'), { target: { value: 'Why twice?' } })
    toRow()
    enterMain()
    letter('a')
    expect(formOf('/patrol/api/review/1/post')).toEqual([])
    letter('a')
    await waitFor(() => expect(formOf('/patrol/api/review/1/post')).toHaveLength(1))
    const [form] = formOf('/patrol/api/review/1/post')
    expect(form.getAll('n')).toEqual(['1', '3'])
    expect([form.get('comment-1'), form.get('comment-3')]).toEqual(['Use the clock.', 'Why twice?'])
    enter()
    expect(menu()).toBeNull()
    expect(onEnter()).toBeUndefined()
    expect(said()).toBe('Answer sent')
  })

  it('posts nothing of picks that changed under the open menu', async () => {
    findings = PICKS
    render(desk(board([asking(1, askOf(13))])))
    await loaded(1)
    toRow()
    enterMain()
    letter('a')
    fireEvent.click(screen.getByLabelText('Pick finding 2'))
    letter('a')
    expect(said()).toBe('That answer has gone')
    expect(writes()).toEqual([])
  })

  it('has Post off with its reason while nothing is picked, and leads to the findings on the third Enter', async () => {
    findings = [finding(1)]
    render(desk(board([asking(1, askOf(14))])))
    await loaded(1)
    enterMain()
    expect(items()[1].getAttribute('aria-disabled')).toBe('true')
    expect(items()[1].textContent).toContain('Pick a finding to post')
    letter('a')
    expect(said()).toBe('Pick a finding to post')
    press('Escape', { key: 'Escape' })
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      enter()
      vi.advanceTimersByTime(600)
      expect(onEnter()).toBe('Pick findings · 1')
      enter()
    } finally {
      vi.useRealTimers()
    }
    expect(location.hash).toBe('#/reviews/1/findings')
    expect(writes()).toEqual([])
  })

  // The review's details stay unanswered until the returned call.
  const holdDetail = () => {
    let arrive = () => {}
    const held = new Promise<void>(done => (arrive = done))
    sent.mockImplementation((url: string) =>
      /\/api\/review\/\d+$/.test(url) ? held.then(() => answerOf(url)) : Promise.resolve(answerOf(url)),
    )
    return () => {
      arrive()
      sent.mockImplementation(url => Promise.resolve(answerOf(url)))
    }
  }

  it.each([
    ['with picks stored', PICKS, 18, 'Post 2 comments'],
    ['with nothing picked', [finding(1)], 19, 'Pick findings · 1'],
  ])('holds Post while the findings load, then starts on what to do next, %s', async (_, stored, ask, hint) => {
    findings = stored
    const arrive = holdDetail()
    render(desk(board([asking(1, askOf(ask))])))
    enterMain()
    expect(items()[1].textContent).toContain('The findings are loading')
    expect(onEnter()).toBe('Pick findings')
    arrive()
    await waitFor(() => expect(onEnter()).toBe(hint))
    expect(writes()).toEqual([])
  })

  it('keeps the answer the user moved to when no finding is left to pick', async () => {
    const arrive = holdDetail()
    render(desk(board([asking(1, askOf(25))])))
    enterMain()
    press('ArrowDown', { key: 'ArrowDown' })
    press('ArrowDown', { key: 'ArrowDown' })
    expect(onEnter()).toBe('Post nothing')
    arrive()
    await waitFor(() => expect(items()[0].textContent).toContain('No open finding to post'))
    expect(onEnter()).toBe('Post nothing')
  })

  it('arms Approve anew when the findings name a blocker', async () => {
    findings = [finding(1, { severity: 'blocker' })]
    const arrive = holdDetail()
    render(desk(board([asking(1, askOf(20))])))
    enterMain()
    letter('a')
    expect(said()).toBe('The findings are loading')
    letter('c')
    const before = onEnter()
    arrive()
    await waitFor(() => expect(items()[1].textContent).not.toContain('The findings are loading'))
    await waitFor(() => expect(onEnter()).toBe('Approve'))
    letter('c')
    expect(onEnter()).not.toBe(before)
    expect(writes()).toEqual([])
  })

  it('gives an old menu’s choice to no new question with the same text', async () => {
    findings = [finding(1)]
    const { rerender } = render(desk(board([asking(1, askOf(15))])))
    await loaded(1)
    enterMain()
    rerender(desk(board([asking(1, askOf(16))])))
    letter('c')
    letter('c')
    expect(said()).toBe('The question has gone')
    expect(writes()).toEqual([])
  })

  it('goes to the card’s field on w', async () => {
    render(desk(board([asking(1, askOf(17))])))
    enterMain()
    letter('w')
    const field = screen.getByRole('textbox', { name: 'What to look at again' })
    await waitFor(() => expect(document.activeElement).toBe(field))
  })
})

describe('the findings key', () => {
  const box = (name: string) => screen.getByRole('checkbox', { name: 'Pick every ' + name })
  const focused = (el: () => HTMLElement) => waitFor(() => expect(document.activeElement).toBe(el()))

  it('posts a pick by keys alone with f, Enter, Esc, Enter twice and a twice', async () => {
    findings = [finding(1, { severity: 'blocker' }), finding(2), finding(3, { severity: 'blocker' })]
    render(desk(board([asking(1, askOf(60))])))
    await loaded(1)
    fireEvent.click(within(screen.getByLabelText('Record')).getByRole('button', { name: 'diff' }))
    letter('f')
    await focused(() => box('blocker'))
    letter('f')
    await focused(() => box('should'))
    letter('f')
    await focused(() => box('blocker'))
    // Space the page leaves to the browser would turn the box.
    expect(press('Space', { key: ' ' })).toBe(false)
    press('Escape', { key: 'Escape' })
    expect(box('blocker')).toHaveProperty('checked', false)
    act(() => box('blocker').focus())
    enter()
    expect(box('blocker')).toHaveProperty('checked', true)
    press('Escape', { key: 'Escape' })
    await waitFor(() => expect(document.activeElement?.getAttribute('data-desk-row')).toBe('review:1'))
    enterMain()
    letter('a')
    letter('a')
    await waitFor(() => expect(formOf('/patrol/api/review/1/post')).toHaveLength(1))
    expect(formOf('/patrol/api/review/1/post')[0].getAll('n')).toEqual(['1', '3'])
  })

  it('picks the finding in focus on Enter, and Space only opens its actions', async () => {
    findings = [finding(1), finding(2)]
    render(desk(board([asking(1, askOf(61))])))
    const pick = await loaded(1)
    onTestFinished(stubLayout())
    enter()
    expect(document.activeElement?.getAttribute('data-ask')).toBe('61')
    for (let n = 0; n < 5 && document.activeElement?.id !== 'finding-1'; n++) press('ArrowDown')
    expect(document.activeElement?.id).toBe('finding-1')
    press('Space', { key: ' ' })
    expect(items().map(x => x.querySelector('.truncate')?.textContent)).toEqual([
      'Pick',
      'Edit the comment',
      'Drop',
      'Open the line',
    ])
    press('Escape', { key: 'Escape' })
    expect(pick).toHaveProperty('checked', false)
    enter()
    expect(pick).toHaveProperty('checked', true)
    await waitFor(() => expect(onEnter()).toBe('Unpick'))
    expect(writes()).toEqual([])
    press('ArrowDown')
    expect(document.activeElement?.id).toBe('finding-2')
  })

  it('shows the findings on f where nothing can be picked', async () => {
    findings = [finding(1)]
    const { rerender } = render(desk(board([review(2, ColReviewing, 'working')])))
    await screen.findByText('Finding 1')
    letter('f')
    await waitFor(() => expect(document.activeElement?.closest('#review-findings')).toBeTruthy())
    findings = []
    rerender(desk(board([review(3, ColReviewing, 'working')])))
    await screen.findByText('No findings.')
    letter('f')
    await waitFor(() => expect(said()).toBe('No findings'))
  })
})

describe('the ask of a review that posts by itself', () => {
  const POST = 'Post the findings beside your approval'
  const NOTHING = 'Post nothing; your approval stands'
  const shape = { plan: false, review: 'sonnet', rounds: 1, design: '', land: '', level: 'comment' }
  const show = async (id: number) => {
    findings = [finding(1)]
    const ask = askOf(id, [
      { key: 'Post', label: POST, action: 'post' },
      { key: 'Done', label: NOTHING, action: 'drop' },
    ])
    render(desk(board([asking(1, ask, { shape })])))
    await screen.findByText('Finding 1')
  }
  const answers = (id: number) => formOf(`/patrol/api/ask/${id}`)

  it('shows its question and its own answers, with nothing to pick', async () => {
    await show(50)
    expect(screen.getByText('It changes the clock.')).toBeTruthy()
    expect(screen.getByRole('button', { name: NOTHING })).toBeTruthy()
    expect(screen.queryByLabelText('Pick finding 1')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: POST }))
    expect(screen.getByText('Post the findings to !1?')).toBeTruthy()
    expect(writes()).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Confirm: Post the findings to !1?' }))
    await waitFor(() => expect(answers(50).map(f => f.get('key'))).toEqual(['Post']))
  })

  it('is answered from the question menu', async () => {
    await show(51)
    enter()
    expect(onEnter()).toBe('Answer')
    enter()
    expect(items().map(x => x.querySelector('kbd')?.textContent)).toEqual(['a', 'b'])
    letter('b')
    letter('b')
    await waitFor(() => expect(answers(51).map(f => f.get('key'))).toEqual(['Done']))
  })
})

describe('an act that reaches the MR', () => {
  const approve = () => {
    const ask = document.querySelector<HTMLElement>('[data-desk-ask]')
    return within(ask ?? document.body).getByRole('button', { name: /^(Approve|Confirm: Approve)/ })
  }

  it.each([
    ['names an open blocker', 'open', 'Approve !1 with 1 blocker open?'],
    ['names none once it is dropped', 'dropped', 'Approve !1?'],
  ])('Approve in the card %s and sends on the second press', async (_, status, confirm) => {
    findings = [finding(1, { severity: 'blocker', status }), finding(2)]
    render(desk(board([asking(1, askOf(status === 'open' ? 21 : 22))])))
    await loaded(2)
    expect(screen.queryByText(confirm)).toBeNull()
    fireEvent.click(approve())
    expect(screen.getByText(confirm)).toBeTruthy()
    expect(writes()).toEqual([])
    fireEvent.click(approve())
    await waitFor(() => expect(argsOf('review-verdict')).toEqual([{ id: 1, verdict: 'approve' }]))
  })

  it('Post in the bar shows what it sends until the second press', async () => {
    findings = [finding(1, { picked: true })]
    render(desk(board([asking(1, askOf(24))])))
    await loaded(1)
    fireEvent.click(screen.getByRole('button', { name: 'Post 1' }))
    expect(screen.getByText('Post 1 comment to !1?')).toBeTruthy()
    expect(writes()).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Confirm: Post 1 comment to !1?' }))
    await waitFor(() => expect(formOf('/patrol/api/review/1/post')).toHaveLength(1))
  })

  it('Approve in the record’s buttons and its more menu shows its text while it waits', async () => {
    findings = [finding(1, { severity: 'blocker' })]
    const confirm = 'Approve !2 with 1 blocker open?'
    render(desk(board([review(2, ColReviewing, 'working')])))
    await screen.findByText('Finding 1')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(screen.getByText(confirm)).toBeTruthy()
    const more = screen.getByRole('button', { name: 'More' })
    fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
    expect(screen.queryByText(confirm)).toBeNull()
    const row = (text: string) =>
      [...document.querySelectorAll('[data-radix-collection-item]')].find(x => x.textContent === text)
    await waitFor(() => expect(row('Approve')).toBeTruthy())
    fireEvent.click(row('Approve') ?? document.body)
    expect(row(confirm)).toBeTruthy()
    expect(writes()).toEqual([])
  })

  it('Approve in the question menu sends on the second press', async () => {
    findings = [finding(1, { severity: 'blocker' })]
    render(desk(board([asking(1, askOf(23))])))
    await loaded(1)
    enterMain()
    letter('c')
    expect(onEnter()).toBe('Approve !1 with 1 blocker open?')
    expect(writes()).toEqual([])
    letter('c')
    await waitFor(() => expect(argsOf('review-verdict')).toEqual([{ id: 1, verdict: 'approve' }]))
  })

  it.each([
    ['Approve', 'Approve !2?', 'approve'],
    ['Request changes', 'Request changes on !2?', 'need-work'],
  ])('%s in the row’s actions sends on the second press', async (label, confirm, verdict) => {
    render(desk(board([review(2, ColReviewing, 'working')])))
    press('Space')
    const row = () => items().find(x => x.textContent.includes(label) || x.textContent.includes(confirm))
    fireEvent.click(row() ?? document.body)
    expect(menu()?.textContent).toContain(confirm)
    expect(writes()).toEqual([])
    fireEvent.click(row() ?? document.body)
    await waitFor(() => expect(argsOf('review-verdict')).toEqual([{ id: 2, verdict }]))
  })

  it('Retry post keeps the focus in its note, and runs only past the pause and a second press', () => {
    const trail = [
      { id: 1, attempt: 1, step: 'post', round: 1, role: 'patrol', started: 10, ended: 15, result: 'failed' },
    ]
    vi.useFakeTimers({ toFake: ['performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
    try {
      render(desk(board([review(2, ColReviewing, 'working', { trail })])))
      enter()
      expect(onEnter()).toBe('Retry post')
      enter()
      const note = screen.getByLabelText('Comment to retry post')
      expect(document.activeElement).toBe(note)
      enter()
      const armed = 'Run Post again? It posts the comments to !2.'
      expect(screen.queryByText(armed)).toBeNull()
      vi.advanceTimersByTime(600)
      enter()
      expect(screen.getByText(armed)).toBeTruthy()
      expect(writes()).toEqual([])
      enter()
      expect(argsOf('review-retry')).toEqual([{ id: 2, step: 'post' }])
    } finally {
      vi.useRealTimers()
    }
  })
})

it('keeps the focus in the note after a pick in the record’s more menu', async () => {
  render(desk(board([asking(1, askOf(40))])))
  const more = screen.getByRole('button', { name: 'More' })
  more.focus()
  fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
  const rows = () => [...document.querySelectorAll('[data-radix-collection-item]')]
  const reset = () => rows().find(x => x.textContent.startsWith('Reset'))
  await waitFor(() => expect(reset()).toBeTruthy())
  fireEvent.click(reset() ?? document.body)
  await waitFor(() => expect(rows()).toEqual([]))
  // Radix gives the focus back on a timer of its own.
  await new Promise(done => setTimeout(done))
  expect(document.activeElement?.getAttribute('aria-label')).toMatch(/to reset/)
  enter()
  expect(writes()).toEqual([])
})

describe('the desk’s own keys', () => {
  const dialog = () => screen.queryByRole('dialog', { name: 'Rules' })

  it.each([
    ['done', review(5, ColVerdict, 'done', { closed: NOW })],
    ['waiting', review(5, ColAuthor, 'waiting', { waiting: { reason: 'author' } })],
  ])('leads by Enter to the columns of a review that is %s with no question', (state, card) => {
    const open = vi.spyOn(globalThis, 'open').mockReturnValue(null)
    render(desk(board([card])))
    if (state === 'done') press('BracketRight')
    enterMain()
    expect(open.mock.calls.map(([url, target]) => [url, target])).toEqual([['#/reviews/5', '_self']])
    expect(writes()).toEqual([])
    open.mockRestore()
  })

  it('leads by Open details in the row’s actions to the columns of a review', async () => {
    render(desk(board([asking(5, askOf(70))])))
    press('Space', { key: ' ' })
    fireEvent.click(screen.getByRole('menuitem', { name: /Open details/ }))
    await waitFor(() => expect(location.hash).toBe('#/reviews/5'))
  })

  it('opens the rules on r and closes them on Esc, and has no key for the Board', async () => {
    render(desk(board([review(2, ColReviewing, 'working')])))
    press('KeyB', { key: 'b' })
    expect(location.hash).toBe('#/reviews/banter')
    history.replaceState(null, '', '/')
    press('KeyR', { key: 'r' })
    expect(dialog()).toBeTruthy()
    press('Escape', { key: 'Escape' })
    await waitFor(() => expect(dialog()).toBeNull())
    press('Semicolon', { key: ';' })
    expect(menu()?.textContent).toContain('Banter')
    expect(menu()?.textContent).not.toContain('Board')
  })

  it('opens the rules on a link to them', async () => {
    location.hash = '#/reviews#sq-rules'
    render(desk(board([review(2, ColReviewing, 'working')])))
    await waitFor(() => expect(dialog()).toBeTruthy())
  })
})

describe('the diff tab', () => {
  const open = () => {
    render(desk(board([asking(1, askOf(30))])))
    fireEvent.click(within(screen.getByLabelText('Record')).getByRole('button', { name: 'diff' }))
  }

  it('steps file by file on `.` and `,`, stopping at the ends', async () => {
    const patch = ['a', 'b', 'c'].map(n => `diff --git a/${n}.txt b/${n}.txt\n@@ -1 +1 @@\n-old\n+new\n`).join('')
    diff = () => new Response(JSON.stringify({ ...patchOf('new'), patch }))
    open()
    await waitFor(() => expect(document.querySelectorAll('[data-diff-head]')).toHaveLength(3))
    const files = [...document.querySelectorAll<HTMLElement>('[data-diff-file]')]
    const body = files[0].closest<HTMLElement>('[data-desk-body]')
    if (!body) throw new Error('no body')
    Object.defineProperty(body, 'scrollTop', { value: 0, writable: true })
    files.forEach((f, k) =>
      vi.spyOn(f, 'getBoundingClientRect').mockImplementation(() => new DOMRect(0, 100 + k * 500 - body.scrollTop)),
    )
    const at = () => [files.findIndex(f => f.contains(document.activeElement)), body.scrollTop]
    toRow()
    const walk = ['Period', 'Period', 'Comma', 'Comma', 'Period', 'Period', 'Period'].map(code => {
      press(code)
      return at()
    })
    expect(walk).toEqual([
      [0, 100],
      [1, 600],
      [0, 100],
      [0, 100],
      [1, 600],
      [2, 1100],
      [2, 1100],
    ])
    toRow()
    body.scrollTop = 600
    press('Period')
    expect(at()).toEqual([2, 1100])
    expect(files[2].textContent).toContain('3/3')
  })

  it('says why the diff cannot be read', async () => {
    diff = () => new Response(JSON.stringify({ error: 'the reviewed commit is gone' }), { status: 404 })
    open()
    expect(await screen.findByText(/the reviewed commit is gone/)).toBeTruthy()
  })

  it('says when the diff is cut', async () => {
    diff = () => new Response(JSON.stringify({ ...patchOf('new'), truncated: true }))
    open()
    expect(await screen.findByText(/^Diff cut at the size limit/)).toBeTruthy()
  })

  it('draws the markup of a patch as text', async () => {
    diff = () => new Response(JSON.stringify(patchOf('<img src=x onerror=alert(1)>')))
    open()
    await waitFor(() => expect(screen.getByLabelText('Desk').textContent).toContain('<img src=x'))
    expect(document.querySelector('img')).toBeNull()
  })
})

it('draws the markup of a finding as text', async () => {
  findings = [finding(1, { status: 'refuted', text: '<img src=x onerror=alert(1)>' })]
  render(desk(board([review(2, ColReviewing, 'working')])))
  expect(await screen.findByText('<img src=x onerror=alert(1)>')).toBeTruthy()
  expect(document.querySelector('img')).toBeNull()
})
