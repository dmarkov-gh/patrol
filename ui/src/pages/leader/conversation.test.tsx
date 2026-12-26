import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testArea } from '../../fixtures/test-board'
import { resetFolds } from '../../lib/fold'
import { setTeam } from '../../lib/roster'
import { BanterColumn, Conversation } from './conversation'

import type { Run } from '../../api/area'
import type { BanterPage } from '../../api/web'
import type { Said } from '../../lib/types'

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
const recordMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve({ fields: [], in: [] })))
const bantMock = vi.hoisted(() =>
  vi.fn((_agent: string, _before: string, _signal?: AbortSignal) => new Promise<BanterPage>(() => {})),
)
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getAreaBanter: bantMock,
  getRecord: recordMock,
  run: runMock,
}))

beforeEach(() => {
  localStorage.clear()
  runMock.mockClear()
  recordMock.mockClear()
  bantMock.mockReset()
  bantMock.mockImplementation(() => new Promise(() => {}))
})
afterEach(() => {
  cleanup()
  location.hash = ''
})

const now = Math.floor(Date.now() / 1000)

const message = (id: number, text = 'result ' + id, state = 'open'): Said => ({
  id,
  at: now - 100 + id,
  kind: 'message',
  text,
  state,
})

// A banter entry of a sent message, as the route answers it.
const entry = (id: number, at: number) => ({
  key: 'said:' + id,
  ts: at,
  kind: 'said',
  id,
  said: { ...message(id), at },
})

const turnOf = (container: HTMLElement, id: number): HTMLElement => {
  const el = container.querySelector<HTMLElement>('#said-' + id)
  if (!el) throw new Error('no turn ' + id)
  return el
}

describe('the banter', () => {
  it('draws the Banter head by default and none with headless, the box staying', () => {
    const c = testArea('keeper', { sent: [message(4)] })
    const first = render(<Conversation c={c} id="banter" />)
    expect(first.container.querySelector('#banter h2')?.textContent).toContain('Banter')
    first.unmount()
    const { container } = render(<Conversation c={c} id="banter" headless />)
    expect(container.querySelector('#banter')).not.toBeNull()
    expect(container.querySelector('#banter h2')).toBeNull()
    expect(screen.getByLabelText('Write to KEEPER')).toBeTruthy()
  })

  it('draws the sender head of a message to the user, the unread dot beside it only while open', () => {
    setTeam([
      {
        id: 'areas',
        title: 'Areas',
        what: '',
        members: [{ role: 'keeper', kind: 'duty', name: 'lesson', title: 'Integrity', what: '' }],
      },
    ])
    const c = testArea('keeper', { sent: [message(4), message(5, 'old', 'read')] })
    const { container } = render(<Conversation c={c} id="banter" />)
    for (const id of [4, 5]) {
      const turn = turnOf(container, id)
      expect(turn.querySelector('svg')?.classList.contains('idle')).toBe(false)
    }
    expect(turnOf(container, 4).querySelectorAll('.dot')).toHaveLength(1)
    expect(within(turnOf(container, 4)).getByRole('button', { name: /Read/ })).toBeTruthy()
    expect(turnOf(container, 5).querySelector('.dot')).toBeNull()
  })

  it('draws the author of a message, a run and a sent delivery as a head', () => {
    const c = testArea('keeper', {
      messages: [{ id: 1, area: 'keeper', at: now - 300, author: 'user', body: 'hello', run: 2 }],
      runs: [
        {
          id: 2,
          area: 'keeper',
          kind: 'message',
          started: now - 290,
          ended: now - 280,
          result: 'answer',
          output: { result: 'answer', report: 'done' },
          outcome: {},
        },
      ],
      sent: [{ id: 7, at: now - 100, kind: 'action', text: 'prune', state: 'open' }],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    for (const id of ['message-1', 'run-2', 'said-7']) {
      const svg = container.querySelector(`#${id} svg`)
      expect(svg, id).not.toBeNull()
      expect(svg?.getAttribute('viewBox'), id).toMatch(/^\d+ -?\d+ /)
      expect(svg?.getAttribute('viewBox'), id).not.toBe('0 0 64 58')
    }
  })

  it('links a run to its record and reads it only when the link is focused', async () => {
    const c = testArea('keeper', {
      runs: [
        {
          id: 2,
          area: 'keeper',
          kind: 'message',
          started: now - 290,
          ended: now - 280,
          result: 'answer',
          output: { result: 'answer', report: 'done' },
          outcome: {},
        },
      ],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    expect(recordMock).not.toHaveBeenCalled()
    const run = container.querySelector<HTMLElement>('#run-2')
    if (!run) throw new Error('no run')
    expect(within(run).queryByRole('button', { name: 'Fields' })).toBeNull()
    const link = within(run).getByRole('link', { name: 'run 2' })
    expect(link.getAttribute('href')).toBe('#/patrol/record/area_run/2')
    fireEvent.focus(link)
    await waitFor(() => expect(recordMock).toHaveBeenCalledWith('area_run', '2', expect.any(AbortSignal)))
  })

  it('the panel lists a run’s doc diff and a tap opens it wide', () => {
    location.hash = '#/patrol'
    const run: Run = {
      id: 2,
      area: 'keeper',
      kind: 'message',
      started: now - 100,
      ended: now - 90,
      result: 'answer',
      output: { result: 'answer', report: '' },
      outcome: { doc_commit: 'abcdef0123', doc_diff: 'diff --git a/a.md b/a.md\n@@ -1 +1 @@\n-old\n+in-patch\n' },
    }
    render(<Conversation c={testArea('keeper', { runs: [run] })} id="banter" />)
    fireEvent.click(screen.getByRole('button', { name: /a\.md/ }))
    expect(screen.queryByText('in-patch')).toBeNull()
    expect(runMock).toHaveBeenCalledWith('bridge', { route: 'patrol%23run-2' })
  })

  it('draws a reset as a divider between the turns before and after it, and hides none', () => {
    const run = (id: number, started: number): Run => ({
      id,
      area: 'keeper',
      kind: 'message',
      started,
      ended: started + 5,
      result: 'answer',
      output: { result: 'answer', report: 'report ' + id },
      outcome: {},
    })
    const c = testArea('keeper', {
      runs: [run(2, now - 300), run(3, now - 100)],
      resets: [{ at: now - 200, by: 'user' }],
    })
    const { container } = render(<Conversation c={c} id="banter" />)
    const turns = [...container.querySelectorAll('li')].map(li => li.id || li.textContent)
    expect(turns).toHaveLength(3)
    expect([turns[0], turns[2]]).toEqual(['run-3', 'run-2'])
    expect(turns[1]).toMatch(/^context reset by you/)
    expect(container.textContent).toContain('report 2')
    expect(container.textContent).toContain('report 3')
  })

  it('draws an event among the turns by its time, and none older than the window while pages are hidden', () => {
    const ev = (key: string, at: number) => ({ key, at, lead: null, body: 'event ' + key })
    const run: Run = {
      id: 3,
      area: 'keeper',
      kind: 'message',
      started: now - 100,
      ended: now - 98,
      result: 'answer',
      output: { result: 'answer', report: 'done' },
      outcome: {},
    }
    const c = testArea('keeper', { runs: [run], sent: [message(5)] })
    const first = render(<Conversation c={c} id="banter" events={[ev('a', now - 97)]} />)
    const turns = [...first.container.querySelectorAll('li')].map(li => li.id || li.textContent)
    expect(turns[0]).toBe('said-5')
    expect(turns[1]).toMatch(/^event a/)
    expect(turns[2]).toBe('run-3')
    first.unmount()

    const paged = testArea('keeper', { sent: Array.from({ length: 20 }, (_, i) => message(i + 1)), talk: 25 })
    render(<Conversation c={paged} id="banter" events={[ev('old', now - 500), ev('new', now - 50)]} />)
    expect(screen.getByText(/event new/)).toBeTruthy()
    expect(screen.queryByText(/event old/)).toBeNull()
  })

  it('names a reset by an actor outside the roster by its name', () => {
    const c = testArea('keeper', { resets: [{ at: now - 200, by: 'nobody' }] })
    render(<Conversation c={c} id="banter" />)
    expect(screen.getByText(/context reset by nobody/)).toBeTruthy()
  })

  it('sends nothing on mount, with open messages or without', () => {
    render(<Conversation c={testArea('keeper', { sent: [message(4)] })} id="banter" />)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('shows an open message with its text and Read, which sends delivery-read with its id', async () => {
    const c = testArea('keeper', { sent: [message(4, 'build done')] })
    const { container } = render(<Conversation c={c} id="banter" />)
    const turn = turnOf(container, 4)
    expect(turn.textContent).toContain('KEEPER')
    expect(turn.textContent).toContain('You')
    expect(turn.textContent).toContain('build done')
    fireEvent.click(within(turn).getByRole('button', { name: /Read/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [4] }))
  })

  it('mutes a read message and gives it no Read', () => {
    const c = testArea('keeper', { sent: [message(4, 'old', 'read')] })
    const { container } = render(<Conversation c={c} id="banter" />)
    const turn = turnOf(container, 4)
    expect(turn.textContent).toContain('read')
    expect(within(turn).queryByRole('button')).toBeNull()
  })

  it('shows the newest window with Show more M, which reads the page below the oldest shown', async () => {
    const sent = Array.from({ length: 20 }, (_, i) => message(i + 1))
    const c = testArea('keeper', { sent, talk: 25 })
    const older: BanterPage = {
      entries: Array.from({ length: 5 }, (_, i) => entry(101 + i, now - 1000 + i)),
      total: 25,
      window: 20,
    }
    bantMock.mockImplementation((_agent, before) => (before ? Promise.resolve(older) : new Promise(() => {})))
    const { container } = render(<Conversation c={c} id="banter" />)
    expect(container.querySelectorAll('li[id^="said-"]')).toHaveLength(20)
    expect(screen.queryByText(/Earlier/)).toBeNull()
    fireEvent.click(screen.getByText('Show more 5'))
    await waitFor(() => expect(container.querySelectorAll('li[id^="said-"]')).toHaveLength(25))
    expect(bantMock).toHaveBeenLastCalledWith('keeper', `${now - 99}:said:1`, expect.any(AbortSignal))
    expect(screen.queryByText(/Show more/)).toBeNull()
  })

  it('keeps the focus in the column after Show more', async () => {
    const sent = Array.from({ length: 20 }, (_, i) => message(i + 6))
    const older: BanterPage = {
      entries: Array.from({ length: 5 }, (_, i) => entry(i + 1, now - 100 + i + 1)),
      total: 25,
      window: 20,
    }
    bantMock.mockImplementation((_agent, before) => (before ? Promise.resolve(older) : new Promise(() => {})))
    const { container } = render(
      <BanterColumn value>
        <Conversation c={testArea('keeper', { sent, talk: 25 })} id="banter" />
      </BanterColumn>,
    )
    const more = screen.getByText('Show more 5')
    more.focus()
    fireEvent.click(more)
    await waitFor(() => expect(document.activeElement).toBe(turnOf(container, 5)))
  })

  it('opens the folded Banter for a run anchor', async () => {
    resetFolds()
    const run: Run = {
      id: 2,
      area: 'keeper',
      kind: 'message',
      started: now - 50,
      ended: now - 40,
      result: 'answer',
      output: { result: 'answer', report: 'done' },
      outcome: {},
    }
    location.hash = '#/team/keeper#run-2'
    const { container } = render(<Conversation c={testArea('keeper', { runs: [run] })} id="banter" fixed={false} />)
    await waitFor(() => expect(container.querySelector('#run-2')).not.toBeNull())
  })

  it('draws Show more as the last row, under the list', () => {
    const c = testArea('keeper', { sent: Array.from({ length: 20 }, (_, i) => message(i + 6)), talk: 25 })
    const { container } = render(<Conversation c={c} id="banter" />)
    const list = container.querySelector('ul')
    const more = screen.getByText('Show more 5')
    expect(list && list.compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(more.nextElementSibling).toBeNull()
  })

  it('reads older pages for a link to a turn outside the window and flashes it', async () => {
    const c = testArea('keeper', { sent: Array.from({ length: 20 }, (_, i) => message(i + 6)), talk: 25 })
    const older: BanterPage = {
      entries: Array.from({ length: 5 }, (_, i) => entry(i + 1, now - 100 + i + 1)),
      total: 25,
      window: 20,
    }
    bantMock.mockImplementation((_agent, before) => (before ? Promise.resolve(older) : new Promise(() => {})))
    location.hash = '#/team/keeper#said-3'
    const { container } = render(<Conversation c={c} id="banter" />)
    await waitFor(() => expect(container.querySelector('#said-3')).not.toBeNull())
    expect(bantMock).toHaveBeenCalledWith('keeper', `${now - 94}:said:6`, expect.any(AbortSignal))
    await waitFor(() => expect(location.hash).toBe('#/team/keeper'))
  })

  it('sends a link to a turn that is in no page to its record', async () => {
    const c = testArea('keeper', { sent: Array.from({ length: 20 }, (_, i) => message(i + 6)), talk: 20 })
    bantMock.mockImplementation(() => new Promise(() => {}))
    location.hash = '#/team/keeper#said-999'
    render(<Conversation c={c} id="banter" />)
    await waitFor(() => expect(location.hash).toBe('#/patrol/record/delivery/999'))
  })

  it('draws a Q-id of a turn outside the window as a link to its place', () => {
    const c = testArea('keeper', {
      sent: Array.from({ length: 19 }, (_, i) => message(i + 6)),
      runs: [
        {
          id: 2,
          area: 'keeper',
          kind: 'message',
          started: now - 50,
          ended: now - 40,
          result: 'answer',
          output: { result: 'answer', report: 'see Q3' },
          outcome: {},
        },
      ],
      talk: 25,
      oldest: 1,
    })
    location.hash = '#/team/keeper'
    render(<Conversation c={c} id="banter" />)
    expect(screen.getByRole('link', { name: 'Q3' }).getAttribute('href')).toContain('#message-3')
  })

  it("leaves a Q-id below the agent's first message as text when pages are hidden", () => {
    const area = (oldest: number) =>
      testArea('keeper', {
        sent: Array.from({ length: 19 }, (_, i) => message(i + 6)),
        runs: [
          {
            id: 2,
            area: 'keeper',
            kind: 'message',
            started: now - 50,
            ended: now - 40,
            result: 'answer',
            output: { result: 'answer', report: 'Q4 2026 and Q3' },
            outcome: {},
          },
        ],
        talk: 25,
        oldest,
      })
    location.hash = '#/team/keeper'
    const first = render(<Conversation c={area(3000)} id="banter" />)
    expect(screen.queryByRole('link', { name: 'Q4' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Q3' })).toBeNull()
    first.unmount()
    render(<Conversation c={area(3)} id="banter" />)
    expect(screen.getByRole('link', { name: 'Q3' }).getAttribute('href')).toContain('#message-3')
    expect(screen.queryByRole('link', { name: 'Q4' })).not.toBeNull()
  })

  it('draws the turns of its own page and counts the whole banter', async () => {
    const page: BanterPage = { entries: [entry(9, now - 50)], total: 3, window: 20 }
    bantMock.mockResolvedValue(page)
    const { container } = render(<Conversation c={testArea('keeper', { window: 0 })} id="banter" />)
    await waitFor(() => expect(container.querySelector('#said-9')).not.toBeNull())
    expect(screen.getByText('Show more 2')).toBeTruthy()
  })
})
