import type { ReactElement } from 'react'

import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { agentName, Before, dropLocks, isGroom, isResult, PanelContext, setRegistry, toIssueRow, Who } from '../../sdk'
import { HEAD_SIZE, MemberHead, Name, newest, summed, TEST_NICKS, testArea, testBoard } from '../../sdk/testing'
import { IssueCard, IssueGist } from './issue-card'

import type { BanterEntry, DocVersion, FeedComment, IssueRow, ItemView, Proposal, SessionRow, Step } from '../../sdk'
import type { BanterPage, Comment, Move } from '../../sdk/testing'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const answerMock = vi.hoisted(() => vi.fn((..._args: unknown[]) => Promise.resolve(true)))
const issueMock = vi.hoisted(() => vi.fn<(id: number) => Promise<ItemView>>())
const docsMock = vi.hoisted(() => vi.fn<(id: number, kind: string) => Promise<DocVersion[]>>(() => Promise.resolve([])))
const bantMock = vi.hoisted(() => vi.fn<(id: number, before: string) => Promise<BanterPage>>())
const served = vi.hoisted((): { view?: ItemView } => ({}))
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
  answerAsk: answerMock,
  getIssue: issueMock,
  getItemDocs: docsMock,
  getIssueBanter: bantMock,
  getDeliveries: () => Promise.resolve([]),
  getSubscriptions: () => Promise.resolve([]),
}))

const entryOf = (kind: string, id: number, ts: number, over: Partial<BanterEntry> = {}): BanterEntry => ({
  key: `${kind}:${id}`,
  ts,
  kind,
  id,
  ...over,
})

const said = (id: number, ts: number, who: string, kind: string, text: string): FeedComment => ({
  id,
  ts,
  who,
  kind,
  text,
})

// The whole banter of a card in one page, each entry with a plain row of the card's own words, for tests that need no
// paging.
function banterOf(v: ItemView | undefined, groom: DocVersion[], result: DocVersion[]): BanterPage {
  const entries = [
    ...(v?.comments ?? []).map(c =>
      entryOf('comment', c.id, c.at, { comment: c, row: said(c.id, c.at, c.author, c.kind || 'comment', c.body) }),
    ),
    ...(v?.asks ?? []).flatMap(a => [
      entryOf('ask', a.id, a.at, { row: said(a.id, a.at, 'steward', 'asked', a.question) }),
      ...(a.answer_key && a.answer_key !== '-'
        ? [
            entryOf('ask-reply', a.id, a.answered ?? 0, {
              row: said(a.id, a.answered ?? 0, 'user', 'answered', a.answer_key),
            }),
          ]
        : []),
    ]),
    ...(v?.actions ?? [])
      .filter(a => a.state !== 'open' && !a.agent)
      .flatMap(a => [
        entryOf('action', a.id, a.at, { action: a, row: said(a.id, a.at, 'steward', 'asked', a.text) }),
        entryOf('action-reply', a.id, a.answered_at ?? 0, {
          action: a,
          row: said(a.id, a.answered_at ?? 0, 'user', 'answered', `${a.state}\n${a.answer ?? ''}`),
        }),
      ]),
    ...(v?.steps ?? []).map(s => {
      const text = [s.result ?? 'running', s.output.report].filter(Boolean).join('\n')
      const row = { ...said(s.id, s.ended || s.started, s.role, s.step, text), anchor: 'step-' + s.id }
      return entryOf('step', s.id, s.ended || s.started, { row })
    }),
    ...(v?.events ?? []).map(e => {
      const doc = /"kind":"(\w+)","version":(\d+)/.exec(JSON.stringify(e.payload))
      const text = e.kind === 'item.doc' && doc ? `${doc[1]} v${doc[2]}` : e.text
      return entryOf('event', e.seq, e.at, { event: e, line: { ts: e.at, who: e.actor, what: e.kind, text } })
    }),
    ...groom.filter(d => isGroom(d.body)).map(d => entryOf('groom', d.version, d.at)),
    ...result.filter(d => isResult(d.body)).map(d => entryOf('result', d.version, d.at)),
  ].sort(newest)
  const meta = v?.filed_by && !v.parent ? { filed_by: v.filed_by, filed_step: v.filed_step } : undefined
  const filed = v && { ...said(-v.id, v.created, v.origin, 'filed', v.body || v.title), meta }
  return { entries, total: entries.length, window: 100, filed }
}

beforeEach(() => {
  dropLocks('')
  served.view = undefined
  bantMock.mockReset()
  bantMock.mockImplementation(async id =>
    banterOf(served.view, (await docsMock(id, 'groom')) ?? [], (await docsMock(id, 'result')) ?? []),
  )
})

const held: {
  sessions: SessionRow[]
  issues: IssueRow[]
  proposals: Proposal[]
  moves: Move[]
} = vi.hoisted(() => ({
  sessions: [],
  issues: [],
  proposals: [],
  moves: [],
}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const designer = () =>
    testArea('designer', {
      area: { ...testArea('designer').area, critter: { kind: 'designer', name: 'designer' } },
    })
  const b = () =>
    testBoard({
      areas: [designer()],
      sessions: held.sessions,
      proposals: held.proposals,
      moves: held.moves,
      steward: { issues: held.issues },
    })
  return {
    ...real,
    useBoard: b,
    useLoadedBoard: b,
    useBoardKey: (f: Parameters<typeof real.useBoardKey>[0]) => f(b()),
    useSteward: () => b().steward,
  }
})

const REASON = 'build failed: tests: 3 failing'

const issueRow = (held?: string, comments: Comment[] = []): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'T7',
  source: 'user',
  age: '1h',
  at: 7,
  state: 'new',
  flow: {
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'new',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    held,
    comments,
    steps: [],
  },
})

describe('the issue page head', () => {
  it('shows the breakage chip in the head', () => {
    const row = issueRow()
    const flagged = { ...row, flow: row.flow && { ...row.flow, breakage: true } }
    expect(render(<IssueCard id="7" issue={row} />).queryByText('breakage')).toBeNull()
    cleanup()
    const { getByText, getByTestId } = render(<IssueCard id="7" issue={flagged} />)
    expect(getByText('breakage').className).toContain('t-fail')
    const chips = [...getByTestId('chip-line').children].map(c => c.textContent)
    expect(chips.slice(0, 3)).toEqual(['new', 'breakage', 'bug'])
  })
})

describe('an issue an open breakage holds', () => {
  const heldRow = (over: Partial<ItemView>): IssueRow => {
    const row = issueRow()
    return { ...row, state: 'working', flow: row.flow && { ...row.flow, state: 'working', held_for: [104], ...over } }
  }
  const REASON = 'Held: waits for breakage #104 to land'

  beforeEach(() => runMock.mockClear())

  it('shows the Held line and an inactive Start that sends nothing', async () => {
    const { getByRole, getByText, queryByText, findByTitle } = render(
      <IssueCard id="7" issue={heldRow({ frozen: 'checks' })} />,
    )
    expect(getByText(REASON)).toBeTruthy()
    expect(queryByText(/Frozen: waits to start/)).toBeNull()
    fireEvent.click(getByRole('button', { name: /^Run · .*Held: waits for breakage #104/ }))
    const start = await findByTitle(REASON)
    expect(start.hasAttribute('disabled')).toBe(true)
    fireEvent.click(start)
    fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const row = await screen.findByRole('menuitem', { name: /Start/ })
    expect(row.getAttribute('title')).toBe(REASON)
    fireEvent.click(row)
    await new Promise(r => setTimeout(r, 0))
    expect(runMock).not.toHaveBeenCalled()
  })

  it('says a held_for wait in the hero act line, in Bridge only there, in Lookout under the actions too', () => {
    for (const [panel, times] of [
      [true, 2],
      [false, 1],
    ] as const) {
      render(
        <PanelContext.Provider value={panel}>
          <IssueCard id="7" issue={heldRow({ wait: REASON })} />
        </PanelContext.Provider>,
      )
      expect(screen.getAllByText(REASON)).toHaveLength(times)
      expect(document.querySelector('[data-hero] [data-act]')?.textContent).toContain(REASON)
      cleanup()
    }
  })
})

describe('the Related section', () => {
  const filed = (id: number, by: number, step: string, parent = 0): IssueRow => {
    const row = issueRow()
    return {
      ...row,
      id,
      text: 'T' + id,
      flow: row.flow && { ...row.flow, id, filed_by: by, filed_step: step, parent: parent || undefined },
    }
  }

  afterEach(() => {
    held.issues = []
  })

  it('lists what the steps filed with their step and the dep the steward added, one row each', () => {
    const source = issueRow('', [
      { id: 1, item: 7, at: 5, author: 'patrol', kind: 'dep', refs: [11], body: 'Waits for #11: x' },
    ])
    const dep = { ...issueRow(), id: 11, text: 'T11' }
    held.issues = [
      source,
      filed(8, 7, 'groom'),
      filed(9, 7, 'groom', 7),
      filed(10, 7, 'triage', 7),
      { ...dep, flow: dep.flow && { ...dep.flow, id: 11 } },
    ]
    const { container } = render(<IssueCard id="7" issue={source} />)
    const text = container.textContent ?? ''
    const at = [
      'Filed aside · groom #8',
      'Split part · groom #9',
      'Split part · triage #10',
      'Dep added by steward #11',
    ].map(row => text.indexOf(row))
    expect(at.every(n => n >= 0)).toBe(true)
    expect(at).toEqual([...at].sort((a, b) => a - b))
    expect(text).not.toContain('Merged into')
  })

  it('links a bug to the issue that brought it and back, with what missed it', () => {
    const cause = filed(8, 0, '')
    const found = filed(9, 0, '')
    const bug = { ...found, flow: found.flow && { ...found.flow, caused_by: 8, missed_by: 'tests' } }
    held.issues = [cause, bug]
    for (const [issue, row, absent] of [
      [bug, 'Caused by · missed by tests #8', 'Brought bug'],
      [cause, 'Brought bug · missed by tests #9', 'Caused by'],
    ] as const) {
      const { container } = render(<IssueCard id={String(issue.id)} issue={issue} />)
      expect(container.textContent).toContain(row)
      expect(container.textContent).not.toContain(absent)
      cleanup()
    }
  })

  it('names the source and step on the aside page, none on a split part', async () => {
    const row = (id: number, parent = 0) => {
      const f = filed(id, 7, 'groom', parent)
      served.view = f.flow
      return f.flow ? toIssueRow(f.flow) : f
    }
    const { findByText } = render(<IssueCard id="8" issue={row(8)} />)
    const lead = await findByText(/filed by the groom of/)
    expect(within(lead).getByRole('link', { name: '#7' }).getAttribute('href')).toMatch(/\/issues\/issue\/7$/)
    cleanup()
    const part = render(<IssueCard id="9" issue={row(9, 7)} />)
    await waitFor(() => expect(part.container.querySelector('#text-filed')).not.toBeNull())
    expect(part.container.textContent).not.toContain('filed by the groom of')
  })
})

describe('a held issue page', () => {
  it('shows the whole reason, the part after the first colon included, and says the steward decides', () => {
    const { getByText } = render(<IssueCard id="7" issue={issueRow(REASON)} />)
    expect(getByText('Stuck')).toBeTruthy()
    expect(getByText(REASON)).toBeTruthy()
    expect(getByText(TEST_NICKS.steward + ' decides; nothing needed from you')).toBeTruthy()
  })

  it('says to reply in the comments after a steward question', () => {
    const asked = { id: 1, item: 7, at: 5, author: 'steward', body: 'Which one?' }
    const { getByText, getAllByText } = render(<IssueCard id="7" issue={issueRow(REASON, [asked])} />)
    expect(getByText(TEST_NICKS.steward + ' asks you in the comments')).toBeTruthy()
    expect(getAllByText(REASON)).toHaveLength(1)
  })

  it('points a held issue with an open ask to the comments', () => {
    const { getByText } = render(<IssueCard id="7" issue={{ ...issueRow(REASON), state: 'asking' }} />)
    expect(getByText(TEST_NICKS.steward + ' asks you in the comments')).toBeTruthy()
  })

  it('shows no Stuck box for an unheld issue', () => {
    const { queryByText } = render(<IssueCard id="7" issue={issueRow()} />)
    expect(queryByText('Stuck')).toBeNull()
  })
})

describe('a waiting issue page', () => {
  const reason = 'the code step waits for a slot: 2 of 2 busy, held by #1, #2'
  const at = Math.floor(Date.now() / 1000) - 300
  const waiting = (wait: string): IssueRow => {
    const row = issueRow()
    return {
      ...row,
      state: 'working',
      flow: row.flow && { ...row.flow, state: 'working', wait, decided: { step: 'code', reason, at } },
    }
  }

  it('says in the hero act line why the issue waits and since when', () => {
    render(<IssueCard id="7" issue={waiting(reason)} />)
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
  })

  it('shows no age beside a wait line the decision does not hold', () => {
    render(<IssueCard id="7" issue={waiting('waits for #4 to land')} />)
    const line = document.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain('waits for #4 to land')
    expect(line?.querySelector('time')).toBeNull()
  })

  it('says the wait once with its age in the Bridge hero too', () => {
    const { container } = render(
      <PanelContext.Provider value={false}>
        <IssueCard id="7" issue={waiting(reason)} />
      </PanelContext.Provider>,
    )
    const line = container.querySelector('[data-hero] [data-act]')
    expect(line?.textContent).toContain(reason)
    expect(line?.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    expect(container.querySelectorAll('[data-act]')).toHaveLength(1)
  })

  it.each([
    ['checks', 'patrol', 'checks running'],
    ['code', 'coder', 'code step, no session'],
  ])('says in the Bridge hero what the open %s step with no session does', (step, role, said) => {
    const row = issueRow()
    const trail = [{ id: 1, attempt: row.flow?.attempt ?? 0, step, round: 1, role, started: at }]
    const issue: IssueRow = {
      ...row,
      state: 'working',
      flow: row.flow && { ...row.flow, state: 'working', wait: undefined, trail },
    }
    const { container } = render(
      <PanelContext.Provider value={false}>
        <IssueCard id="7" issue={issue} />
      </PanelContext.Provider>,
    )
    expect(container.querySelector('[data-hero] [data-act]')?.textContent).toBe(said)
  })
})

describe('the comment box', () => {
  const settled = (state: 'landed' | 'done' | 'wontfix' | 'merged'): IssueRow => {
    const row = issueRow()
    return { ...row, state, flow: row.flow && { ...row.flow, state } }
  }

  it('is absent on a merged issue', () => {
    const { container } = render(<IssueCard id="7" issue={settled('merged')} />)
    expect(container.querySelector('textarea')).toBeNull()
  })

  it('reads Follow up on a landed, a done and a wontfix issue, with no asking', () => {
    for (const state of ['landed', 'done', 'wontfix'] as const) {
      const { container, getByText, queryByText, unmount } = render(<IssueCard id="7" issue={settled(state)} />)
      const area = container.querySelector('textarea')
      expect(getByText('Follow up')).toBeTruthy()
      expect(queryByText('Send')).toBeNull()
      expect(area?.getAttribute('placeholder')).toContain('files a new issue')
      expect(area?.getAttribute('aria-label')).toContain('follow-up')
      expect(container.querySelector('[title="Empty · describe the follow-up"]')).not.toBeNull()
      expect(container.innerHTML).not.toMatch(/Write to .* a question/)
      unmount()
    }
  })

  it.each(['open', 'asking'] as const)('reads Send on an %s issue', kind => {
    const row = issueRow()
    const issue: IssueRow =
      kind === 'open'
        ? row
        : {
            ...row,
            state: 'asking',
            flow: row.flow && { ...row.flow, state: 'asking' },
            ask: {
              id: 9,
              item: 7,
              at: 5,
              question: 'Why?',
              options: [{ key: 'Continue', label: 'Continue', action: 'continue' }],
            },
          }
    const { container, getByText, queryByText } = render(<IssueCard id="7" issue={issue} />)
    const area = container.querySelector('textarea')
    expect(getByText('Send')).toBeTruthy()
    expect(queryByText('Follow up')).toBeNull()
    expect(area?.getAttribute('placeholder')).toMatch(/^Write to .+ · a question/)
    expect(area?.getAttribute('aria-label')).toMatch(/^Write to .+/)
  })
})

describe('an asking issue', () => {
  const asking = (step: string, keys: string[]): IssueRow => {
    const row = issueRow()
    const flow =
      row.flow &&
      summed({
        ...row.flow,
        state: 'asking' as const,
        steps: [{ id: 3, item: 7, attempt: 1, step, round: 1, role: 'steward', started: 1, output: {} }],
      })
    const actions: Record<string, string> = {
      Land: 'land',
      Approve: 'approve',
      Accept: 'accept',
      Drop: 'drop',
      Continue: 'continue',
      Skip: 'skip',
    }
    const options = keys.map(key => ({ key, label: key, action: actions[key] ?? 'reply' }))
    return { ...row, state: 'asking', flow, ask: { id: 9, item: 7, step: 3, at: 5, question: 'Why?', options } }
  }
  const placeholder = (row: IssueRow) => {
    const { container } = render(<IssueCard id="7" issue={row} />)
    return container.querySelector('textarea')?.getAttribute('placeholder') ?? ''
  }

  it.each([
    ['judged', { judging: true }],
    ['waiting', { judge_wait: 'waits for a test' }],
    ['due', { judge_due: Date.now() / 1000 + 40 }],
    ['overdue', { judge_due: Date.now() / 1000 - 1 }],
    ['taken', { ask_taken: true, judging: true, judge_due: Date.now() / 1000 + 40 }],
    ['plain', {}],
  ])('shows who judges a %s ask, in its block and its head', (name, over) => {
    const row = asking('groom', ['Go'])
    const flow = row.flow && { ...row.flow, ...over }
    const { container } = render(<IssueCard id="7" issue={{ ...row, flow }} />)
    const block = container.querySelector('#steward-move')?.textContent ?? ''
    const chips = within(container).getByTestId('chip-line').textContent
    const judged = `${agentName('deputy')} judges`
    expect(block.includes('judging this question')).toBe(name === 'judged')
    expect(block.includes('asks you')).toBe(name !== 'judged')
    expect(block.includes(`${agentName('deputy')} waits for a test`)).toBe(name === 'waiting')
    expect(chips?.includes(judged)).toBe(name === 'judged')
    const due = new RegExp(`${agentName('deputy')} in \\d+s`)
    expect([due.test(block), due.test(chips ?? '')]).toEqual(name === 'due' ? [true, true] : [false, false])
    expect(block.includes('yours to answer')).toBe(name === 'taken')
  })

  it.each([
    ['in Bridge', false, {}, true],
    ['in Lookout', true, {}, true],
    ['taken', false, { ask_taken: true }, false],
  ])('says why the deputy left a question, %s', (_, panel, over, said) => {
    const row = asking('groom', ['Go'])
    const flow = row.flow && { ...row.flow, judge_left: 'only you land it', ...over }
    const { container } = render(
      <PanelContext.Provider value={panel}>
        <IssueCard id="7" issue={{ ...row, flow }} />
      </PanelContext.Provider>,
    )
    const block = container.querySelector('#steward-move')?.textContent ?? ''
    expect(block.includes(`${agentName('deputy')} left it to you: only you land it`)).toBe(said)
    expect(screen.queryByRole('button', { name: /I’ll answer/ })).toBeNull()
  })

  it.each([
    ['due', { judge_due: Date.now() / 1000 + 40 }, true],
    ['judged', { judging: true }, true],
    ['waiting', { judge_wait: 'waits for a test' }, true],
    ['plain', {}, false],
    ['taken', { ask_taken: true, judging: true }, false],
  ])('takes a %s question by the button and by i', async (_, over, offered) => {
    const row = asking('mockup', ['Approve'])
    const shown = () =>
      render(
        <PanelContext.Provider value={false}>
          <IssueCard id="7" issue={{ ...row, flow: row.flow && { ...row.flow, ...over } }} />
        </PanelContext.Provider>,
      )
    const button = () => screen.queryByRole('button', { name: /I’ll answer/ })
    const go = () => screen.getByRole('button', { name: 'Approve' }).getAttribute('aria-disabled')
    const once = offered ? [['deputy-mine', { id: 9 }]] : []
    runMock.mockClear()
    const { unmount } = shown()
    expect([!!button(), go()]).toEqual([offered, null])
    fireEvent.keyDown(document.body, { code: 'KeyI', key: 'i' })
    fireEvent.keyDown(document.body, { code: 'KeyI', key: 'i' })
    await waitFor(() => expect(runMock.mock.calls).toEqual(once))
    expect(go()).toBeNull()
    unmount()
    if (!offered) return
    dropLocks('')
    runMock.mockClear()
    shown()
    const mine = button()
    if (mine) fireEvent.click(mine)
    if (mine) fireEvent.click(mine)
    await waitFor(() => expect(runMock.mock.calls).toEqual(once))
    expect(go()).toBeNull()
  })

  it('shows no Changes and says Answer, not Rework, on a triage ask', () => {
    const row = asking('triage', ['Answer', 'Drop'])
    const { queryByText } = render(<IssueCard id="7" issue={row} />)
    expect(queryByText('Changes')).toBeNull()
    const text = placeholder(row)
    expect(text).toContain('Answer to send the reply back to triage')
    expect(text).not.toContain('Rework')
    expect(queryByText('Send')).toBeNull()
  })

  it.each([
    ['groom', ['Go', 'Rework', 'Drop']],
    ['review', ['Land', 'Rework', 'Drop']],
    ['mockup', ['Approve', 'Rework', 'Drop']],
  ])('shows the options and no Send on a %s ask', (step, names) => {
    const { queryByText, getByText } = render(<IssueCard id="7" issue={asking(step, names)} />)
    for (const name of names) expect(getByText(name)).toBeTruthy()
    expect(queryByText('Send')).toBeNull()
  })

  it('posts the typed text with Rework on a groom ask', async () => {
    const { container, getByText } = render(<IssueCard id="7" issue={asking('groom', ['Go', 'Rework', 'Drop'])} />)
    const area = container.querySelector('textarea')
    if (!area) throw new Error('no textarea')
    fireEvent.change(area, { target: { value: 'why this?' } })
    answerMock.mockClear()
    fireEvent.click(getByText('Rework'))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith(9, 'Rework', 'why this?', []))
  })

  it('turns Land off on a fix pick and posts the picks with Rework', async () => {
    const row = asking('review', ['Land', 'Rework', 'Drop'])
    const findings = [
      { severity: 'should' as const, path: 'a.go', line: 4, text: 'read once' },
      { severity: 'nit' as const, path: 'b.go', line: 9, text: 'rename' },
      { text: 'not checked: reads well' },
      { severity: 'nit' as const, path: 'c.md', text: 'log it', routed: 'docs' },
    ]
    const card = (
      <PanelContext value={false}>
        <IssueCard id="7" issue={{ ...row, ask: row.ask && { ...row.ask, findings } }} />
      </PanelContext>
    )
    const first = render(card)
    fireEvent.click(first.getByRole('button', { name: 'Fix finding 1' }))
    first.unmount()
    const { getByText, getByRole } = render(card)
    expect(getByRole('button', { name: 'Fix finding 1' }).getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(getByRole('button', { name: 'Accept finding 1' }))
    const land = () => getByRole('button', { name: /^Land(\(|$)/ }).getAttribute('aria-disabled')
    getByText('Land leaves all 3 as is')
    expect(land()).toBeNull()
    fireEvent.keyDown(window, { code: 'KeyF', key: 'f' })
    getByText('Land is off: 2 to fix, 1 accepted')
    expect(land()).toBe('true')
    fireEvent.click(getByRole('button', { name: 'Accept finding 2' }))
    fireEvent.click(getByText('Rework'))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith(9, 'Rework', '', [], [0], [1]))
  })

  it('answers Drop on the second press', async () => {
    const { getByText, getByRole } = render(<IssueCard id="7" issue={asking('groom', ['Go', 'Drop'])} />)
    answerMock.mockClear()
    fireEvent.click(getByText('Drop'))
    expect(answerMock).not.toHaveBeenCalled()
    fireEvent.click(getByRole('button', { name: 'Confirm: Close the issue?' }))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith(9, 'Drop', '', []))
  })

  it('keeps Send on a cap ask', () => {
    const row = asking('code', ['Continue', 'Skip'])
    const { getByText } = render(<IssueCard id="7" issue={row} />)
    expect(getByText('Send')).toBeTruthy()
    expect(placeholder(row)).toMatch(/ · a question · /)
  })

  it('holds the ask options while the sketch chat is open', () => {
    const row = asking('review', ['Land', 'Rework', 'Drop'])
    const typed = (issue: IssueRow) => {
      const { container, getByRole } = render(<IssueCard id="7" issue={issue} />)
      const area = container.querySelector('textarea')
      if (!area) throw new Error('no textarea')
      fireEvent.change(area, { target: { value: 'why this?' } })
      return getByRole
    }
    answerMock.mockClear()
    const locked = typed({ ...row, flow: row.flow && { ...row.flow, sketch: 'open' } })
    for (const name of ['Land', 'Rework', 'Drop']) {
      const btn = locked('button', { name: new RegExp(`^${name}`) })
      expect(btn.getAttribute('aria-disabled')).toBe('true')
      expect(btn.getAttribute('title')).toContain("designer's chat on this issue is open")
      fireEvent.click(btn)
    }
    expect(answerMock).not.toHaveBeenCalled()
    cleanup()
    localStorage.clear()
    expect(typed(row)('button', { name: /^Rework/ }).getAttribute('aria-disabled')).toBeNull()
    cleanup()
    localStorage.clear()
    const cap = asking('code', ['Continue', 'Skip'])
    const send = typed({ ...cap, flow: cap.flow && { ...cap.flow, sketch: 'open' } })('button', { name: /^Send/ })
    expect(send.getAttribute('aria-disabled')).toBeNull()
    cleanup()
    localStorage.clear()
  })

  it('tips Answer as going back to the leader triage', () => {
    const { container } = render(<IssueCard id="7" issue={asking('triage', ['Answer', 'Drop'])} />)
    const tip = container.querySelector('[title^="Reply: the reply box goes back to"]')?.getAttribute('title') ?? ''
    expect(tip).toMatch(/goes back to .+'s triage/)
  })

  it('leaves the open ask question out of Banter, an older answered one in', async () => {
    const row = asking('triage', ['Answer', 'Drop'])
    const ask = { id: 9, item: 7, step: 3, at: 5, question: 'OPEN-QUESTION', options: row.ask?.options ?? [] }
    const old = {
      id: 8,
      item: 7,
      step: 2,
      at: 2,
      question: 'OLD-QUESTION',
      options: [],
      answered: 3,
      answer_key: 'Answer',
    }
    const flow = row.flow && { ...row.flow, asks: [old, ask] }
    served.view = flow
    const { queryAllByText, findAllByText } = render(<IssueCard id="7" issue={{ ...row, flow, ask }} />)
    expect(await findAllByText('OLD-QUESTION')).toHaveLength(1)
    expect(queryAllByText('OPEN-QUESTION')).toHaveLength(1)
  })

  it('links a row file and the open ask shots to their place in the routed viewer', async () => {
    const shot = (n: number) => ({ kind: 'image' as const, url: '/patrol/api/issue/7/file/' + n, name: 'SHOT-' + n })
    bantMock.mockResolvedValue({
      entries: [
        entryOf('comment', 1, 10, { row: { ...said(1, 10, 'user', 'comment', 'SEE-IT'), files: [shot(2)], view: 2 } }),
      ],
      total: 1,
      window: 20,
      filed: { ...said(-7, 1, 'user', 'filed', 'FILED'), files: [shot(1)], view: 1 },
      files: [shot(1), shot(2), shot(3)],
      shots: { ...said(1_000_004, 8, 'designer', 'design', 'done'), files: [shot(3)], view: 3 },
    })
    const { findByText, getByTitle, container } = render(<IssueCard id="7" issue={asking('review', ['Land'])} />)
    await findByText('SEE-IT')
    const hrefOf = (name: string) => getByTitle(name).getAttribute('href')
    expect(hrefOf('SHOT-2')).toMatch(/\/issues\/issue\/7\/view\/2$/)
    expect(hrefOf('SHOT-3')).toMatch(/\/issues\/issue\/7\/view\/3$/)
    expect(container.querySelector('#steward-move')?.contains(getByTitle('SHOT-3'))).toBe(true)
  })

  it('folds the reload switch into Land and answers its key while the switch is on', async () => {
    const row = asking('review', [])
    const options = [
      { key: 'Land', label: 'Land the change as it is', action: 'land' },
      { key: 'Land and reload', label: 'Reload patrol right after the land', action: 'land', switch: true, on: true },
      { key: 'Rework', label: 'Send it back', action: 'reply' },
    ]
    const { getByRole, queryByRole } = render(
      <IssueCard id="7" issue={{ ...row, ask: row.ask && { ...row.ask, options } }} />,
    )
    expect(queryByRole('button', { name: 'Land and reload' })).toBeNull()
    const toggle = getByRole('switch', { name: 'reload' })
    expect(toggle.getAttribute('aria-checked')).toBe('true')
    const width = toggle.parentElement?.className
    expect(width).toContain('w-[86px]')
    answerMock.mockClear()
    answerMock.mockResolvedValueOnce(false)
    await act(async () => {
      fireEvent.click(getByRole('button', { name: 'Land' }))
    })
    expect(answerMock).toHaveBeenCalledWith(9, 'Land and reload', '', [])
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-checked')).toBe('false')
    expect(toggle.parentElement?.className).toBe(width)
    answerMock.mockClear()
    fireEvent.click(getByRole('button', { name: 'Land' }))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith(9, 'Land', '', []))
  })

  it('keeps a required reload segment on and answers Land and reload', async () => {
    const row = asking('review', [])
    const options = [
      { key: 'Land', label: 'Land the change as it is', action: 'land' },
      {
        key: 'Land and reload',
        label: 'This land reloads patrol',
        action: 'land',
        switch: true,
        on: true,
        required: true,
      },
    ]
    const { getByRole } = render(<IssueCard id="7" issue={{ ...row, ask: row.ask && { ...row.ask, options } }} />)
    const toggle = getByRole('switch', { name: 'reload' })
    expect(toggle.getAttribute('aria-checked')).toBe('true')
    expect(toggle.getAttribute('aria-disabled')).toBe('true')
    expect(toggle.getAttribute('title')).toContain('reloads patrol')
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-checked')).toBe('true')
    answerMock.mockClear()
    fireEvent.click(getByRole('button', { name: 'Land' }))
    await waitFor(() => expect(answerMock).toHaveBeenCalledWith(9, 'Land and reload', '', []))
  })

  it('starts the reload switch off when the option says so', () => {
    const row = asking('review', [])
    const options = [
      { key: 'Land', label: 'Land the change as it is', action: 'land' },
      { key: 'Land and reload', label: 'Reload patrol right after the land', action: 'land', switch: true },
    ]
    const { getByRole } = render(<IssueCard id="7" issue={{ ...row, ask: row.ask && { ...row.ask, options } }} />)
    expect(getByRole('switch', { name: 'reload' }).getAttribute('aria-checked')).toBe('false')
  })

  it('keeps Changes and the Rework wording on an ask with a Rework option', () => {
    const row = asking('code', ['Rework', 'Accept'])
    const { getByText } = render(<IssueCard id="7" issue={row} />)
    expect(getByText('Changes')).toBeTruthy()
    expect(placeholder(row)).toContain('Rework to send the issue back')
  })
})

describe('the asks block', () => {
  afterEach(() => {
    cleanup()
    held.moves = []
    held.issues = []
  })

  const itemAsk = (over: Partial<Move> = {}): Move => ({
    id: 5,
    kind: 'action',
    sender: 'steward',
    item: 7,
    item_kind: 'issue',
    item_state: 'working',
    bind: 'before:code',
    at: 1,
    text: 'Apply the migration',
    command: 'make migrate',
    dir: '/repo',
    ...over,
  })

  it('shows the issue ask in the your-move block with the dir, the command, Copy, Done, Refuse and Reply…', () => {
    held.moves = [itemAsk()]
    const { container, getByText, getByRole } = render(<IssueCard id="7" issue={issueRow()} />)
    const block = container.querySelector<HTMLElement>('#steward-move')
    if (!block) throw new Error('no your-move block')
    expect(within(block).getByText('asks you')).toBeTruthy()
    expect(within(block).getByText('Apply the migration')).toBeTruthy()
    expect(within(block).getByText('before code', { exact: false })).toBeTruthy()
    expect(getByText('cd /repo && make migrate').tagName).toBe('PRE')
    expect(getByRole('button', { name: 'Copy command' })).toBeTruthy()
    expect(within(block).getByRole('button', { name: 'Done' })).toBeTruthy()
    expect(within(block).getByRole('button', { name: 'Refuse' })).toBeTruthy()
    expect(within(block).getByRole('textbox', { name: 'Reply to ask 5' })).toBeTruthy()
    expect(within(block).queryByRole('button', { name: 'Reply…' })).toBeNull()
  })

  it('shows an answered action with its answer in Banter and leaves an open one out', async () => {
    const flow = issueRow().flow
    if (!flow) throw new Error('no flow')
    const row = toIssueRow({
      ...flow,
      actions: [
        { id: 20, at: 5, text: 'Prune the worktrees', state: 'done', answered_at: 65, answer: 'pruned them' },
        { id: 21, at: 6, text: 'Still open action', state: 'open' },
      ],
    })
    served.view = row.flow
    const { findByText, queryByText } = render(<IssueCard id="7" issue={row} />)
    expect(await findByText('Prune the worktrees')).toBeTruthy()
    expect(await findByText(/pruned them/)).toBeTruthy()
    expect(queryByText('Still open action')).toBeNull()
  })

  it('keeps the Banter box for its own messages apart from the ask reply field', () => {
    held.moves = [itemAsk()]
    const { container, getAllByRole, getByRole, queryByRole } = render(<IssueCard id="7" issue={issueRow()} />)
    const block = container.querySelector<HTMLElement>('#steward-move')
    if (!block) throw new Error('no your-move block')
    const field = within(block).getByRole('textbox', { name: 'Reply to ask 5' })
    expect(getAllByRole('textbox').filter(b => b !== field)).toHaveLength(1)
    expect(queryByRole('button', { name: 'Reply…' })).toBeNull()
    expect(getByRole('button', { name: 'Done' })).toBeTruthy()
    expect(document.activeElement).not.toBe(field)
  })

  it('sends Done with the ask id', async () => {
    runMock.mockClear()
    held.moves = [itemAsk()]
    const { getByRole } = render(<IssueCard id="7" issue={issueRow()} />)
    fireEvent.click(getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('area-ask', { id: 5, answer: 'done' }))
  })

  it('shows nothing for another issue or an agent ask', () => {
    held.moves = [itemAsk({ item: 8 }), itemAsk({ id: 6, item: 0, sender: 'keeper' })]
    const { container } = render(<IssueCard id="7" issue={issueRow()} />)
    expect(container.querySelector('#steward-move')).toBeNull()
  })

  const checked = (): IssueRow => {
    const row = issueRow()
    const check = {
      id: 9,
      at: 1,
      text: 'Apply the migration',
      command: 'make migrate',
      dir: '/repo',
      bind: 'after:land',
      delay: '24h',
      agent: 'steward',
      due: 2_000_000_000,
      state: 'open',
    }
    return { ...row, flow: row.flow && { ...row.flow, actions: [check] } }
  }

  it('shows an open check as a muted line with its bind, delay and agent, without buttons or asks you', () => {
    held.issues = []
    const { container, getByText, queryByText, queryByRole } = render(<IssueCard id="7" issue={checked()} />)
    expect(container.querySelector('#steward-move')).toBeNull()
    expect(queryByText('asks you')).toBeNull()
    expect(getByText('after land +1d')).toBeTruthy()
    expect(getByText('· steward checks')).toBeTruthy()
    expect(getByText('Apply the migration')).toBeTruthy()
    expect(getByText('cd /repo && make migrate').tagName).toBe('PRE')
    expect(getByText('D9').closest('a')?.getAttribute('href')).toContain('delivery')
    for (const name of ['Done', 'Refuse', 'Reply…']) expect(queryByRole('button', { name })).toBeNull()
  })

  it('says how many of the counted events of a check have come', () => {
    const row = checked()
    const actions = (row.flow?.actions ?? []).map(a => ({ ...a, on: { kind: 'preview.prepared', count: 10 }, seen: 4 }))
    const { getByText } = render(<IssueCard id="7" issue={{ ...row, flow: row.flow && { ...row.flow, actions } }} />)
    expect(getByText('· 4 of 10 preview.prepared')).toBeTruthy()
  })

  it('draws no check line in the old look of the UI kit Compare', () => {
    const { queryByText } = render(
      <Before.Provider value>
        <IssueCard id="7" issue={checked()} />
      </Before.Provider>,
    )
    expect(queryByText('after land +1d')).toBeNull()
  })

  it('asks for an after:land ask an agent filed on the landed issue, with what it tried, Done and Refuse', () => {
    const row = issueRow()
    const landed: IssueRow = {
      ...row,
      state: 'landed',
      stage: 'land',
      flow: row.flow && {
        ...row.flow,
        state: 'landed',
        actions: [{ id: 5, at: 1, text: 'Apply the migration', state: 'open', bind: 'after:land' }],
      },
    }
    held.moves = [itemAsk({ bind: 'after:land', item_state: 'landed', tried: 'no access to stage' })]
    held.issues = [landed]
    const { container, getByText, queryByText, getByRole } = render(<IssueCard id="7" issue={landed} />)
    const block = container.querySelector<HTMLElement>('#steward-move')
    if (!block) throw new Error('no your-move block')
    expect(container.textContent).toContain('landed')
    expect(getByText('Waits for you').classList).toContain('t-you')
    expect(container.querySelector('.bg-work')).toBeNull()
    expect(within(block).getByRole('textbox', { name: 'Reply to ask 5' })).toBeTruthy()
    expect(within(block).getByText('asks you')).toBeTruthy()
    expect(within(block).getByText('Apply the migration')).toBeTruthy()
    expect(getByRole('button', { name: 'Done' })).toBeTruthy()
    expect(getByRole('button', { name: 'Refuse' })).toBeTruthy()
    expect(getByText('Tried: no access to stage')).toBeTruthy()
    expect(queryByText('after land +1d')).toBeNull()
    expect(queryByText('Follow up')).toBeNull()
  })

  it('says landed on the scene of a landed issue with no user check, not in the done tone', () => {
    const row = issueRow()
    const landed: IssueRow = { ...row, state: 'landed', flow: row.flow && { ...row.flow, state: 'landed' } }
    held.issues = [landed]
    const { container } = render(<IssueCard id="7" issue={landed} />)
    expect(container.querySelector('span.tone[title="landed"]')?.classList).toContain('t-idle')
  })
})

describe('the files block', () => {
  afterEach(() => {
    cleanup()
    held.proposals = []
  })

  const file = (over: Partial<Proposal> = {}): Proposal => ({
    id: 4,
    owner: 'issue:7',
    author: 'item:7:coder:1',
    target: 'file',
    path: 'config.yml',
    why: 'rename a key',
    state: 'open',
    at: 1,
    current: 'a'.repeat(64),
    patch: 'diff --git a/config.yml b/config.yml\n',
    ...over,
  })
  const done = (): IssueRow => {
    const row = issueRow()
    return { ...row, state: 'done', note: 'abcdef1234', flow: row.flow && { ...row.flow, state: 'done' } }
  }

  it('shows Apply of an open proposal without unfolding Changes', () => {
    held.proposals = [file()]
    const { container } = render(<IssueCard id="7" issue={issueRow()} />)
    const block = container.querySelector<HTMLElement>('#issue-files')
    if (!block) throw new Error('no files block')
    expect(block.textContent).toContain('Files for you')
    expect(within(block).getByRole('button', { name: 'Apply' })).toBeTruthy()
    expect(within(block).getByRole('button', { name: 'Reject' })).toBeTruthy()
    expect(block.classList.contains('t-you')).toBe(true)
  })

  it('turns a proposed config.yml in the files block to its lines on l', async () => {
    const patch = 'diff --git a/config.yml b/config.yml\n@@ -1 +1 @@\n-  parallel: 2\n+  parallel: 3\n'
    held.proposals = [file({ patch, changes: { rows: [], other: true } })]
    render(
      <PanelContext.Provider value={false}>
        <IssueCard id="7" issue={issueRow()} />
      </PanelContext.Provider>,
    )
    await screen.findByRole('radio', { name: 'file' })
    expect(screen.queryByText('parallel: 3')).toBeNull()
    fireEvent.keyDown(document.body, { code: 'KeyL' })
    expect(screen.getByText('parallel: 3')).toBeTruthy()
  })

  it('keeps the files block on a done issue', () => {
    held.proposals = [file({ failed: 'disk full' })]
    const { container } = render(<IssueCard id="7" issue={done()} />)
    const block = container.querySelector('#issue-files')
    expect(block).not.toBeNull()
    expect(block?.textContent).toContain('disk full')
  })

  it.each([
    ['a waiting proposal', { state: 'waiting' as const }],
    ['another issue', { owner: 'issue:8' }],
  ])('shows no files block for %s', (_name, over) => {
    held.proposals = [file(over)]
    const { container } = render(<IssueCard id="7" issue={issueRow()} />)
    expect(container.querySelector('#issue-files')).toBeNull()
  })

  it('presses Apply in the files block', async () => {
    runMock.mockClear()
    held.proposals = [file()]
    const { container } = render(<IssueCard id="7" issue={done()} />)
    const block = container.querySelector<HTMLElement>('#issue-files')
    if (!block) throw new Error('no files block')
    fireEvent.click(within(block).getByRole('button', { name: 'Apply' }))
    fireEvent.click(within(block).getByRole('button', { name: /^Confirm/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('proposal-apply', { id: 4, sha256: 'a'.repeat(64) }))
  })
})

describe('the issue Banter', () => {
  it('draws the author of a comment and of an event as a head', async () => {
    const row = issueRow()
    const flow = row.flow && {
      ...row.flow,
      comments: [{ id: 1, item: 7, at: 5, author: 'user', body: 'COMMENT-TEXT' }],
      events: [{ seq: 1, at: 6, kind: 'item.problem', actor: 'patrol', item: 7, text: 'EVENT-TEXT', payload: {} }],
    }
    served.view = flow
    const { findByText } = render(<IssueCard id="7" issue={{ ...row, flow }} />)
    for (const text of ['COMMENT-TEXT', 'EVENT-TEXT'])
      expect((await findByText(text)).closest('li')?.querySelector('svg')?.getAttribute('viewBox')).toBe('10 -4 44 44')
  })

  it('draws one member at one head size on a comment, a step and an event row', async () => {
    const row = issueRow()
    const flow = row.flow && {
      ...row.flow,
      comments: [{ id: 1, item: 7, at: 5, author: 'patrol', body: 'COMMENT-TEXT' }],
      events: [{ seq: 1, at: 6, kind: 'item.problem', actor: 'patrol', item: 7, text: 'EVENT-TEXT', payload: {} }],
      steps: [{ id: 5, item: 7, attempt: 1, step: 'code', round: 1, role: 'patrol', started: 7, ended: 8, output: {} }],
    }
    served.view = flow
    const { findByText, container } = render(<IssueCard id="7" issue={{ ...row, flow }} />)
    const sizes = new Set<string | null | undefined>()
    for (const text of ['COMMENT-TEXT', 'EVENT-TEXT'])
      sizes.add((await findByText(text)).closest('li')?.querySelector('svg')?.getAttribute('width'))
    await waitFor(() => expect(container.querySelector('#step-5')).not.toBeNull())
    sizes.add(container.querySelector('#step-5 svg')?.getAttribute('width'))
    const mark = render(<Who who="patrol" head />)
    sizes.add(mark.container.querySelector('svg')?.getAttribute('width'))
    expect([...sizes]).toEqual([String(HEAD_SIZE)])
  })

  it('draws the head of patrol in its awake pose', () => {
    const mark = render(<Who who="patrol" head />)
    expect(mark.container.querySelector('svg')?.getAttribute('aria-label')).toBe('robot waits')
  })

  it('draws Who as the full critter without head', () => {
    expect(
      render(<Who who="user" />)
        .container.querySelector('svg')
        ?.getAttribute('viewBox'),
    ).toBe('0 0 64 58')
    expect(
      render(<Who who="user" head />)
        .container.querySelector('svg')
        ?.getAttribute('viewBox'),
    ).toBe('10 -4 44 44')
  })
})

describe('an issue author from an area', () => {
  it('draws the area critter', () => {
    const { container } = render(<Who who="area:designer" />)
    expect(container.querySelector('svg')?.getAttribute('aria-label')).toBe('raccoon idle')
  })

  it('draws the head of an idle area agent and of an idle animal awake', () => {
    const area = render(<Who who="area:designer" head />).container
    const animal = render(<MemberHead kind="kitten" name="sonnet" />).container
    for (const container of [area, animal]) {
      expect(container.querySelector('svg')?.getAttribute('aria-label')).toMatch(/ waits$/)
      expect(container.querySelector('svg')?.classList.contains('idle')).toBe(false)
    }
  })

  it('names the area by its name, linking to its page', () => {
    const { container } = render(<Name who="area:designer" />)
    const a = container.querySelector('a')
    expect(a?.textContent).toBe('DESIGNER')
    expect(a?.getAttribute('href')).toBe('#/team/designer')
  })

  it('keeps an old duty author and an unknown area as plain text with a dot', () => {
    for (const who of ['duty:audit', 'area:gone']) {
      const names = render(<Name who={who} />)
      expect(names.container.textContent).toBe(who)
      expect(names.container.querySelector('a')).toBeNull()
      const mark = render(<Who who={who} />)
      expect(mark.container.querySelector('svg')).toBeNull()
    }
  })

  it('keeps You for the user', () => {
    expect(render(<Name who="user" />).container.textContent).toBe('You')
  })
})

describe('a stopped issue', () => {
  const waiting = (reason: string): IssueRow => {
    const row = issueRow()
    return {
      ...row,
      flow: row.flow && { ...row.flow, state: 'waiting', waiting: { reason, ref: 'code stopped by the user' } },
    }
  }

  it('shows why it waits and a Resume that sends item-resume inside the your-move block', async () => {
    const { getByText, getByRole, queryByText, container } = render(<IssueCard id="7" issue={waiting('user_action')} />)
    const move = container.querySelector('#steward-move')
    expect(move?.textContent).toContain('code stopped by the user')
    expect(move?.textContent).toContain('waits for you')
    expect(move?.contains(getByRole('button', { name: /Resume/ }))).toBe(true)
    expect(queryByText('Waits for you')).toBeNull()
    expect(getByText('code stopped by the user')).toBeTruthy()
    fireEvent.click(getByRole('button', { name: /Resume/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-resume', { id: 7 }))
  })

  it('shows no Resume on an issue that waits for anything else', () => {
    const { queryByRole } = render(<IssueCard id="7" issue={waiting('dep')} />)
    expect(queryByRole('button', { name: /Resume/ })).toBeNull()
  })
})

describe('Retry', () => {
  const working = (steps: Step[]): IssueRow => {
    const row = issueRow()
    return { ...row, flow: row.flow && { ...row.flow, state: 'working', steps } }
  }
  const stepOf = (id: number, name: string, result?: string): Step => ({
    id,
    item: 7,
    attempt: 1,
    step: name,
    round: 1,
    role: 'coder',
    started: id,
    ended: result ? id + 1 : undefined,
    result,
    output: {},
  })

  it.each([
    [
      'the failed step and the typed comment',
      ' the cause is fixed ',
      { id: 7, step: 'code', note: 'the cause is fixed' },
    ],
    ['no comment when none is typed', '', { id: 7, step: 'code' }],
  ])('sends issue-retry with %s', async (_name, typed, args) => {
    const { getByRole, getByLabelText } = render(
      <IssueCard id="7" issue={working([stepOf(1, 'plan', 'done'), stepOf(2, 'code', 'failed')])} />,
    )
    fireEvent.click(getByRole('button', { name: 'Retry code' }))
    expect(runMock).not.toHaveBeenCalled()
    if (typed) fireEvent.change(getByLabelText('Comment to retry code'), { target: { value: typed } })
    fireEvent.click(within(getByRole('group', { name: 'Retry code' })).getByRole('button', { name: 'Retry code' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-retry', args))
  })

  it('is hidden while a step runs', () => {
    const issue = working([stepOf(2, 'code', 'failed'), stepOf(3, 'code')])
    const { queryByRole } = render(<IssueCard id="7" issue={issue} />)
    expect(queryByRole('button', { name: /^Retry/ })).toBeNull()
  })
})

describe('Skip to Land', () => {
  const step = (result: string) => ({
    id: 3,
    item: 7,
    attempt: 1,
    step: 'code',
    round: 1,
    role: 'coder',
    started: 1,
    result,
    output: {},
  })
  const issueAt = (
    state: 'working' | 'waiting' | 'asking' | 'done',
    result = 'done',
    actions: string[] = ['reply'],
  ): IssueRow => {
    const row = issueRow()
    const waiting = state === 'waiting' ? { reason: 'user_action', ref: 'code stopped by the user' } : {}
    const ask = {
      id: 9,
      item: 7,
      at: 5,
      question: 'Why?',
      options: actions.map(action => ({ key: action, label: action, action })),
    }
    return {
      ...row,
      state: state === 'waiting' ? 'working' : state,
      ask: state === 'asking' ? ask : undefined,
      flow: row.flow && summed({ ...row.flow, state, waiting, steps: [step(result)] }),
    }
  }
  const button = /Skip to Land/

  it('adds no block of its own on a working issue', () => {
    const { getByRole, container } = render(<IssueCard id="7" issue={issueAt('working')} />)
    expect(container.querySelector('#steward-move')).toBeNull()
    expect(getByRole('button', { name: button }).className).not.toContain('t-you')
  })

  it('leaves Resume alone in the your-move block of a stopped issue', () => {
    const { getByRole, container } = render(<IssueCard id="7" issue={issueAt('waiting')} />)
    const move = container.querySelector('#steward-move')
    expect(move?.contains(getByRole('button', { name: /Resume/ }))).toBe(true)
    expect(move?.contains(getByRole('button', { name: button }))).toBe(false)
  })

  it('is absent on a question offering Land or Accept', () => {
    for (const action of ['land', 'accept']) {
      const { queryByRole, unmount } = render(<IssueCard id="7" issue={issueAt('asking', 'done', ['reply', action])} />)
      expect(queryByRole('button', { name: button })).toBeNull()
      unmount()
    }
  })

  it('is absent while the issue is landing', () => {
    const { queryByRole } = render(<IssueCard id="7" issue={{ ...issueAt('working'), stage: 'land' }} />)
    expect(queryByRole('button', { name: button })).toBeNull()
  })

  it('shows on a working or stopped issue and on other questions', () => {
    for (const row of [issueAt('working'), issueAt('waiting'), issueAt('asking', 'done', ['reply', 'drop'])]) {
      const { getByRole, unmount } = render(<IssueCard id="7" issue={row} />)
      expect(getByRole('button', { name: button })).toBeTruthy()
      unmount()
    }
  })

  it('keeps the your-move block toned for you when the issue asks, Skip to Land outside it', () => {
    const { container, getByRole } = render(<IssueCard id="7" issue={issueAt('asking')} />)
    const move = container.querySelector('#steward-move')
    expect(move?.classList.contains('t-you')).toBe(true)
    expect(move?.contains(getByRole('button', { name: button }))).toBe(false)
  })

  it('is absent with no finished code round and on a closed issue', () => {
    for (const row of [issueAt('working', 'blocked'), issueAt('asking', 'blocked'), issueAt('done')]) {
      const { queryByRole, unmount } = render(<IssueCard id="7" issue={row} />)
      expect(queryByRole('button', { name: button })).toBeNull()
      unmount()
    }
  })

  it('sends item-accept on the second click', async () => {
    runMock.mockClear()
    const { getByRole } = render(<IssueCard id="7" issue={issueAt('working')} />)
    fireEvent.click(getByRole('button', { name: button }))
    expect(runMock).not.toHaveBeenCalled()
    const armed = getByRole('button', { name: /Confirm: Skip to Land/ })
    expect(armed.classList.contains('t-done')).toBe(true)
    fireEvent.click(armed)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-accept', { id: 7 }))
  })
})

describe('the issue page stepper', () => {
  beforeAll(() =>
    setRegistry({
      roles: [
        { key: 'coder', label: 'Coder', name: 'Kit', critter: 'kitten', stage: 'code', verb: 'coding' },
        { key: 'architect', label: 'Architect', name: 'Ari', critter: 'architect', stage: 'plan', verb: 'planning' },
      ],
      steps: [
        { key: 'code', stage: 'code', role: 'coder' },
        { key: 'plan', stage: 'plan', role: 'architect' },
      ],
      stages: ['plan', 'code', 'review'],
      routes: [],
      moved: {},
    }),
  )
  beforeEach(() => Reflect.set(globalThis, 'innerWidth', 1280))
  afterEach(() => {
    history.replaceState(null, '', '/')
    cleanup()
    held.sessions = []
    held.issues = []
  })

  const step: SessionRow = {
    name: 'item:7:coder:1',
    kind: 'step',
    state: 'running',
    item: 'issue',
    call: true,
  }
  const at = (state: 'working' | 'asking', running: boolean): IssueRow => {
    const row = { ...issueRow(), state, stage: 'code' }
    held.issues = [row]
    held.sessions = running ? [step] : []
    return row
  }
  const critter = /^#7 · Kit/
  const old = (ui: ReactElement) => render(<Before.Provider value>{ui}</Before.Provider>)

  it.each(['working', 'done'] as const)('lists the approvals of a %s issue', state => {
    const row = { ...issueRow(), state }
    const approvals = [
      { bind: 'after:groom', by: 'guard', asked: 3, step: 'groom', ask: 1, answer: 'approve' },
      { bind: 'before:review', by: 'user' },
    ]
    const flow = row.flow && { ...row.flow, approvals }
    const { container } = render(<IssueCard id="7" issue={{ ...row, flow }} />)
    const list = [...container.querySelectorAll('#issue-approvals li')].map(li => li.textContent)
    expect(list).toHaveLength(2)
    expect(list[0]).toMatch(/after groom.*covers groom.*approved/)
    expect(list[1]).toMatch(/before review.*You.*not asked/)
    expect(list[1]).not.toContain('covers')
  })

  it('draws the Board StageTrack naming only the current stage, with the doer on it', () => {
    const { getByRole, container } = render(<IssueCard id="7" issue={at('working', true)} />)
    const track = container.querySelector('[data-track]')
    expect(track?.textContent).toContain('code')
    expect(track?.textContent).not.toContain('plan')
    expect(track?.textContent).not.toContain('review')
    expect(track?.contains(getByRole('button', { name: critter }))).toBe(true)
  })

  it('draws the critter of a running step over the issue current stage in the Compare look', () => {
    const { getByRole, getAllByText } = old(<IssueCard id="7" issue={at('working', true)} />)
    const column = getByRole('button', { name: critter }).closest('div.flex-col')
    expect(column).not.toBeNull()
    expect(getAllByText('code').some(el => column?.contains(el))).toBe(true)
    expect(column?.textContent).not.toContain('plan')
  })

  it('draws no critter when no step runs', () => {
    const { queryByRole } = render(<IssueCard id="7" issue={at('working', false)} />)
    expect(queryByRole('button', { name: critter })).toBeNull()
  })

  it('puts the actions and the run toggle in the head, none in the hero', () => {
    const { getByRole, container } = render(
      <PanelContext.Provider value>
        <IssueCard id="7" issue={at('working', true)} />
      </PanelContext.Provider>,
    )
    const head = container.querySelector('h1')?.parentElement
    const hero = container.querySelector('[data-hero]')
    const toggle = getByRole('button', { name: /^Run/ })
    const more = getByRole('button', { name: 'More' })
    expect(head?.contains(toggle)).toBe(true)
    expect(head?.contains(more)).toBe(true)
    expect(hero?.contains(toggle)).toBe(false)
    expect(hero?.contains(more)).toBe(false)
    expect(toggle.compareDocumentPosition(more)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('puts the actions and the run control in the head, above a lane with no id link and no title line in the Compare look', () => {
    const { getByRole, getAllByText, container } = old(<IssueCard id="7" issue={at('working', true)} />)
    const lane = getByRole('button', { name: critter }).closest('div.grid')
    const head = container.querySelector('h1')?.parentElement
    const auto = getByRole('switch')
    expect(lane).not.toBeNull()
    expect(head?.contains(auto)).toBe(true)
    expect(head?.contains(getByRole('button', { name: 'More' }))).toBe(true)
    expect(head?.contains(getByRole('button', { name: /^Stop/ }))).toBe(true)
    expect(lane?.contains(auto)).toBe(false)
    expect(lane?.compareDocumentPosition(auto)).toBe(Node.DOCUMENT_POSITION_PRECEDING)
    expect(lane?.querySelector('a.font-mono')).toBeNull()
    expect(lane?.textContent).not.toContain('#7')
    expect(getAllByText('code').length).toBeGreaterThan(0)
  })

  it('stacks the head: #ID in line 1, the whole title in line 2, the state and kind as chips in line 3', () => {
    const { container } = render(<IssueCard id="7" issue={at('working', true)} />)
    const [first, title, meta] = [...(container.querySelector('h1')?.parentElement?.children ?? [])]
    expect(first.textContent).toContain('#7')
    expect(title.tagName).toBe('H1')
    expect(title.textContent).not.toContain('#7')
    expect(meta.querySelectorAll('span.bg-hover').length).toBeGreaterThan(2)
  })

  it('shows one Stop behind the run toggle and no issue-stop button on a working issue', () => {
    const { getAllByRole, getByRole, queryByTitle } = render(<IssueCard id="7" issue={at('working', true)} />)
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    expect(getAllByRole('button', { name: /^Stop/ })).toHaveLength(1)
    expect(queryByTitle(/it waits until you resume it/)).toBeNull()
  })

  it('draws neither lane nor actions on a closed issue', () => {
    const row = issueRow()
    const done: IssueRow = { ...row, state: 'done', stage: 'code', flow: row.flow && { ...row.flow, state: 'done' } }
    held.issues = [done]
    const { queryByRole, queryByText } = render(<IssueCard id="7" issue={done} />)
    expect(queryByText('code')).toBeNull()
    expect(queryByRole('switch')).toBeNull()
    expect(queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('draws the critter of an asking issue with a stage', () => {
    const { getByRole } = render(<IssueCard id="7" issue={at('asking', true)} />)
    expect(getByRole('button', { name: critter })).toBeTruthy()
  })

  it('opens the session of the step on a click', () => {
    location.hash = ''
    const { getByRole } = render(<IssueCard id="7" issue={at('working', true)} />)
    fireEvent.click(getByRole('button', { name: critter }))
    expect(location.hash).toBe('#/issues/issue/7')
  })
})

describe('the issue hero', () => {
  beforeAll(() =>
    setRegistry({
      roles: [
        { key: 'coder', label: 'Coder', name: 'Kit', critter: 'kitten', stage: 'code', verb: 'coding' },
        { key: 'steward', label: 'Steward', name: 'Stew', critter: 'steward', verb: 'tending' },
      ],
      steps: [{ key: 'code', stage: 'code', role: 'coder' }],
      stages: ['plan', 'code', 'review'],
      routes: [],
      moved: {},
    }),
  )
  afterEach(() => {
    cleanup()
    held.sessions = []
    held.issues = []
  })

  const coding: SessionRow = {
    name: 'item:7:coder:1',
    kind: 'step',
    state: 'running',
    item: 'issue',
    call: true,
    busy: true,
    agents: [{ id: 'a1', desc: 'writing the patch', model: 'opus', type: 'sub' }],
  }
  const labels = (box: Element | null) =>
    [...(box?.querySelectorAll('svg[aria-label]') ?? [])].map(n => n.getAttribute('aria-label') ?? '')
  const rowAt = (state: 'working' | 'groomed' | 'done', over: Partial<NonNullable<IssueRow['flow']>> = {}) => {
    const row = issueRow()
    const out: IssueRow = {
      ...row,
      state: state === 'groomed' ? 'new' : state,
      stage: 'code',
      flow: row.flow && summed({ ...row.flow, state, ...over }),
    }
    held.issues = [out]
    return out
  }

  it("draws the item hero with the running step's critter on a working issue", () => {
    held.sessions = [coding]
    const { container, getByText } = render(<IssueCard id="7" issue={rowAt('working')} />)
    const hero = container.querySelector('[data-hero]')
    expect(hero).not.toBeNull()
    expect(labels(hero).some(l => l.endsWith(' busy'))).toBe(true)
    expect(getByText('writing the patch')).toBeTruthy()
  })

  it('shows the state once, in the head chip, and draws no title line in the hero', () => {
    const options = [{ key: 'reply', label: 'reply', action: 'reply' }]
    const ask = { id: 9, item: 7, at: 5, question: 'Why?', options }
    const waiting = rowAt('working', { state: 'waiting', waiting: { reason: 'user_action', ref: 'code stopped' } })
    const rows: [IssueRow, string | undefined][] = [
      [rowAt('working'), 'working'],
      [waiting, 'waits for code stopped'],
      [{ ...rowAt('working'), state: 'asking', ask }, undefined],
    ]
    for (const [row, text] of rows) {
      const { container, queryAllByText, unmount } = render(<IssueCard id="7" issue={row} />)
      expect(container.querySelector('[data-hero] .font-semibold')).toBeNull()
      expect(container.querySelector('[data-hero] [data-now]')).toBeNull()
      expect(queryAllByText('T7')).toHaveLength(1)
      expect(queryAllByText(/comments$/)).toHaveLength(0)
      if (text) {
        const hero = container.querySelector('[data-hero]')
        const found = queryAllByText(text).filter(n => !hero?.contains(n))
        expect(found).toHaveLength(1)
      }
      unmount()
    }
  })

  it("says a stalled issue's reason once with its age, outside the hero and in the record", () => {
    const since = Math.floor(Date.now() / 1000) - 1200
    const reason = 'problem: preview exited'
    const row = rowAt('working', { wait: reason, stalled: { since, reason } })
    const once = (box: Element, found: HTMLElement[]) => {
      expect(found).toHaveLength(1)
      expect(box.querySelector('[data-hero]')?.contains(found[0]) ?? false).toBe(false)
      expect(found[0].querySelector('time')?.getAttribute('datetime')).toBe(new Date(since * 1000).toISOString())
    }
    const says = (_: string, n: Element | null) => !!n?.classList.contains('tone') && !!n.textContent?.includes(reason)

    const page = render(<IssueCard id="7" issue={row} />)
    once(page.container, page.queryAllByText(says))
    expect(page.container.textContent?.split(reason)).toHaveLength(2)
    page.unmount()

    held.sessions = [coding]
    const talk = { rows: null, more: null, viewer: null, count: 0, settled: true, texts: {}, onSent: () => {} }
    const Record = () => <IssueGist i={row} talk={talk} />
    const record = render(<Record />)
    once(record.container, record.queryAllByText(says))
    expect(record.container.textContent?.split(reason)).toHaveLength(2)
  })

  it('reads waits in the head chip of a dep wait and gives the reason once in plain words', () => {
    const wait = 'waits for #7 to be done, #4 to land'
    const row = rowAt('working', { state: 'waiting', waiting: { reason: 'dep', ref: '#4 #7' }, wait })
    const { container, queryAllByText } = render(<IssueCard id="7" issue={row} />)
    expect(queryAllByText('waits').length).toBeGreaterThan(0)
    expect(queryAllByText(wait)).toHaveLength(1)
    expect(container.textContent).not.toContain('(verified')
  })

  it('draws the steward at rest when no step runs', () => {
    const { container, getByText } = render(
      <IssueCard id="7" issue={rowAt('groomed', { wait: 'waits for a free slot' })} />,
    )
    const got = labels(container.querySelector('[data-hero]'))
    expect(got.length).toBeGreaterThan(0)
    expect(got.some(l => l.endsWith(' busy'))).toBe(false)
    expect(got.some(l => l.endsWith(' rest'))).toBe(true)
    expect(getByText('waits for a free slot')).toBeTruthy()
  })

  it('puts the run toggle and Skip to Land in the head, none in the hero', () => {
    const step = {
      id: 3,
      item: 7,
      attempt: 1,
      step: 'code',
      round: 1,
      role: 'coder',
      started: 1,
      result: 'done',
      output: {},
    }
    const { container, getByRole } = render(<IssueCard id="7" issue={rowAt('working', { steps: [step] })} />)
    const head = container.querySelector('h1')?.parentElement
    for (const name of [/^Run/, /Skip to Land/]) {
      const b = getByRole('button', { name })
      expect(head?.contains(b)).toBe(true)
      expect(container.querySelector('[data-hero]')?.contains(b)).toBe(false)
    }
    expect(getByRole('button', { name: /Skip to Land/ }).textContent).toBe('')
  })

  it('draws the head with the info trigger, no hero, track or comment count on a closed issue', () => {
    const stats = {
      tokens: 1,
      minutes: 12,
      rounds: 1,
      attempts: 1,
      stages: {},
      findings: {},
      changes: 0,
      states: {},
      asked: 0,
      wait: 0,
      roles: {},
      models: {},
      experts: {},
    }
    const base = rowAt('done', { stats })
    const done: IssueRow = { ...base, flow: base.flow && { ...base.flow, banter: 2 } }
    const { container, getByRole, queryByText } = render(<IssueCard id="7" issue={done} />)
    expect(container.querySelector('[data-hero]')).toBeNull()
    expect(container.querySelector('[data-track]')).toBeNull()
    expect(queryByText('1 comments')).toBeNull()
    const trigger = getByRole('button', { name: /^Usage:/ })
    expect(trigger.textContent).toContain('12 min')
    expect(container.querySelector('h1')?.parentElement?.contains(trigger)).toBe(true)
  })

  it('opens the reason box from Close as wontfix in the hero menu', () => {
    const { container, getByRole, getByText, getByLabelText } = render(<IssueCard id="7" issue={rowAt('groomed')} />)
    fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    fireEvent.click(getByText('Close as wontfix'))
    expect(getByLabelText('Reason to close as wontfix')).toBeTruthy()
    expect(container.querySelector('[data-hero]')?.contains(getByLabelText('Reason to close as wontfix'))).toBe(false)
  })
})

const flowOf = (row: IssueRow): ItemView => {
  if (!row.flow) throw new Error('row without a flow')
  return row.flow
}

describe('the detail of a settled issue', () => {
  const REPORT = 'every check passed'
  const step: Step = {
    id: 3,
    item: 7,
    attempt: 1,
    step: 'review',
    round: 1,
    role: 'reviewer',
    started: 10,
    ended: 20,
    result: 'clean',
    output: { report: REPORT },
  }
  const full: ItemView = {
    ...flowOf(issueRow()),
    state: 'done',
    docs: {
      groom: { cause: 'GROOM-CAUSE', fix: [{ path: 'a.go', change: 'do it' }], done_when: ['it works'], size: 'S' },
      result: { subject: 's', lines: ['RESULT-LINE'] },
    },
    steps: [step],
    body: 'FILED-BODY',
    comments: [{ id: 5, item: 7, at: 30, author: 'user', body: 'LATE-COMMENT' }],
    events: [{ seq: 9, at: 40, kind: 'item.doc', actor: 'lead', item: 7, payload: { kind: 'plan', version: 1 } }],
  }
  // A board row is a summary without steps; a kit row carries them.
  const settled = (lean: boolean): IssueRow => {
    const row = issueRow()
    const flow = row.flow && { ...row.flow, state: 'done' as const, steps: lean ? undefined : [step], lean }
    return { ...row, state: 'done', flow }
  }

  beforeEach(() => {
    served.view = full
    issueMock.mockReset()
    docsMock.mockReset()
    docsMock.mockImplementation((_id, kind) =>
      Promise.resolve([
        {
          version: 1,
          at: kind === 'groom' ? 5 : 6,
          actor: kind === 'groom' ? 'lead' : 'coder',
          body: full.docs?.[kind],
        },
      ]),
    )
  })

  it('loads after a loading line, then shows the fetched step reports', async () => {
    issueMock.mockResolvedValue(full)
    const { findByText, queryByText, getByRole } = render(<IssueCard id="7" issue={settled(true)} />)
    expect(getByRole('status', { name: 'Loading the step reports' })).toBeTruthy()
    expect(queryByText(REPORT, { exact: false })).toBeNull()
    expect(await findByText(REPORT, { exact: false })).toBeTruthy()
    expect(issueMock).toHaveBeenCalledTimes(1)
    expect(issueMock).toHaveBeenCalledWith(7, expect.anything())
    expect(queryByText('Loading the step reports')).toBeNull()
  })

  it('draws the fetched groom, result, comments and feed', async () => {
    issueMock.mockResolvedValue(full)
    const { findByText, queryByText, getByText } = render(<IssueCard id="7" issue={settled(true)} />)
    expect(queryByText('LATE-COMMENT')).toBeNull()
    expect(await findByText('LATE-COMMENT')).toBeTruthy()
    expect(await findByText('GROOM-CAUSE', { exact: false })).toBeTruthy()
    expect(getByText('RESULT-LINE', { exact: false })).toBeTruthy()
    expect(getByText('Groom v1', { selector: 'span' })).toBeTruthy()
    expect(getByText('Patch note', { selector: 'span' })).toBeTruthy()
    expect(getByText('plan v1', { exact: false })).toBeTruthy()
    expect(queryByText('groomed', { exact: false })).toBeNull()
  })

  it('draws a result with a changed note and no lines as the Patch note', async () => {
    issueMock.mockResolvedValue(full)
    docsMock.mockImplementation((_id, kind) =>
      Promise.resolve(
        kind === 'result'
          ? [{ version: 1, at: 6, actor: '', body: { subject: 's', lines: [], changed_note: 'CHANGED-NOTE' } }]
          : [],
      ),
    )
    const { findByText, getByText } = render(<IssueCard id="7" issue={settled(true)} />)
    expect(await findByText('CHANGED-NOTE')).toBeTruthy()
    expect(getByText('Patch note', { selector: 'span' })).toBeTruthy()
  })

  it('says a landed issue s changed note only in the Patch note', async () => {
    issueMock.mockResolvedValue(full)
    docsMock.mockImplementation((_id, kind) =>
      Promise.resolve(
        kind === 'result'
          ? [{ version: 1, at: 6, actor: '', body: { subject: 's', lines: [], changed_note: 'HEAD-NOTE' } }]
          : [],
      ),
    )
    const row = settled(true)
    const flow = row.flow && { ...row.flow, changed_note: 'HEAD-NOTE' }
    const landed = { ...row, changed_note: 'HEAD-NOTE', awaits_build: true, flow }
    const { container, findByText, getAllByText, queryByText } = render(<IssueCard id="7" issue={landed} />)
    expect(await findByText('HEAD-NOTE')).toBeTruthy()
    expect(getAllByText('HEAD-NOTE')).toHaveLength(1)
    expect(container.querySelector('#text-result')?.textContent).toContain('HEAD-NOTE')
    expect(queryByText('needs reload', { exact: false })).toBeNull()
  })

  it('shows the body and steps of a lean row sent without them', async () => {
    issueMock.mockResolvedValue(full)
    const row = settled(true)
    const bare = { ...row, flow: row.flow && { ...row.flow, steps: undefined, body: undefined, files: [] } }
    const { findByText, queryByText } = render(<IssueCard id="7" issue={bare} />)
    expect(queryByText('FILED-BODY', { exact: false })).toBeNull()
    expect(await findByText('FILED-BODY', { exact: false })).toBeTruthy()
    expect(await findByText(REPORT, { exact: false })).toBeTruthy()
  })

  it('shows the error line of a failed fetch and still renders the card', async () => {
    issueMock.mockRejectedValue(new Error('boom'))
    const { findByText, getByText } = render(<IssueCard id="7" issue={settled(true)} />)
    expect(await findByText('Step reports did not load: boom')).toBeTruthy()
    expect(getByText('Banter')).toBeTruthy()
  })

  it('fetches an open issue and keeps it while refetching', async () => {
    const row = issueRow()
    const open = (updated: number): IssueRow => ({
      ...row,
      state: 'working',
      flow: row.flow && { ...row.flow, state: 'working', steps: undefined, updated },
    })
    issueMock.mockResolvedValue({ ...full, state: 'working' })
    const { findByText, queryByRole, getByText, container, rerender } = render(<IssueCard id="7" issue={open(1)} />)
    expect(await findByText(REPORT, { exact: false })).toBeTruthy()
    expect(issueMock).toHaveBeenCalledWith(7, expect.anything())
    const box = container.querySelector('textarea')
    if (!box) throw new Error('no comment box')
    fireEvent.change(box, { target: { value: 'PENDING-NOTE' } })
    let resolve: (v: ItemView) => void = () => undefined
    issueMock.mockReturnValue(new Promise<ItemView>(r => (resolve = r)))
    rerender(<IssueCard id="7" issue={open(2)} />)
    expect(issueMock).toHaveBeenCalledTimes(2)
    expect(queryByRole('status', { name: 'Loading the step reports' })).toBeNull()
    expect(getByText(REPORT, { exact: false })).toBeTruthy()
    expect(container.querySelector('textarea')?.value).toBe('PENDING-NOTE')
    await act(async () => resolve({ ...full, state: 'working', updated: 2 }))
    expect(container.querySelector('textarea')?.value).toBe('PENDING-NOTE')
  })

  it('makes no request for a row that carries its steps', () => {
    const { queryByRole } = render(<IssueCard id="7" issue={settled(false)} />)
    expect(issueMock).not.toHaveBeenCalled()
    expect(queryByRole('status', { name: 'Loading the step reports' })).toBeNull()
  })
})

describe('an issue frozen by the steward intake', () => {
  const working = (frozen?: string): IssueRow => {
    const row = issueRow()
    return { ...row, state: 'working', flow: row.flow && { ...row.flow, state: 'working', frozen } }
  }

  it('shows the step it waits to start and a Start that sends item-start', async () => {
    const { getByText, getByRole } = render(<IssueCard id="7" issue={working('checks')} />)
    expect(getByText('Frozen: waits to start checks')).toBeTruthy()
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    fireEvent.click(getByRole('button', { name: /^Start/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-start', { item: 7 }))
  })

  it('shows a Start on a stopped issue that is not in work, so it can be started again', async () => {
    const row = issueRow()
    const stopped: IssueRow = {
      ...row,
      state: 'open',
      flow: row.flow && { ...row.flow, state: 'groomed', run: 'stop' },
    }
    const { getByRole } = render(
      <IssueCard id="8" issue={{ ...stopped, id: 8, flow: stopped.flow && { ...stopped.flow, id: 8 } }} />,
    )
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    fireEvent.click(getByRole('button', { name: /^Start/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-start', { item: 8 }))
  })

  it('puts the frozen line after the action row', () => {
    const { getByText, getByRole } = render(<IssueCard id="7" issue={working('checks')} />)
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    const start = getByRole('button', { name: /^Start/ })
    expect(start.compareDocumentPosition(getByText('Frozen: waits to start checks'))).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
  })

  it('shows a Stop and no frozen note on an issue that runs', () => {
    const { queryByText, queryByRole, getByRole } = render(<IssueCard id="7" issue={working()} />)
    expect(queryByText(/Frozen:/)).toBeNull()
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    expect(queryByRole('button', { name: /^Stop/ })).toBeTruthy()
    expect(queryByRole('button', { name: /Continue/ })).toBeNull()
  })
})

describe('the issue page order', () => {
  afterEach(() => {
    cleanup()
    held.issues = []
  })

  it('lays the Bridge body out as two columns, the panel and the Compare look as one', () => {
    const row: IssueRow = { ...issueRow(), state: 'working' }
    const card = <IssueCard id="7" issue={row} />
    const columns = () => [
      ...document.querySelectorAll('[data-page-block]:is([data-page-block="list"], [data-page-block="activity"])'),
    ]

    render(<PanelContext.Provider value={false}>{card}</PanelContext.Provider>)
    const [left, right] = columns()
    expect(right.contains(document.getElementById('steward-timeline'))).toBe(true)
    const wideDiff = document.getElementById('issue-diff')
    expect(wideDiff).not.toBeNull()
    expect(left.contains(wideDiff) || right.contains(wideDiff)).toBe(false)

    const oneColumn = (ui: ReactElement) => {
      cleanup()
      render(ui)
      expect(columns()).toHaveLength(0)
      const diff = document.getElementById('issue-diff')
      const banter = document.getElementById('steward-timeline')
      expect(diff?.parentElement).toBe(banter?.parentElement)
    }
    oneColumn(card)
    oneColumn(
      <PanelContext.Provider value={false}>
        <Before.Provider value>{card}</Before.Provider>
      </PanelContext.Provider>,
    )

    cleanup()
    const asking: IssueRow = {
      ...row,
      state: 'asking',
      ask: { id: 9, item: 7, step: 0, at: 5, question: 'Why?', options: [] },
    }
    held.issues = [asking]
    held.moves = [{ id: 3, kind: 'message', sender: 'steward', item: 7, item_kind: 'issue', at: 1, text: 'Note' }]
    render(
      <PanelContext.Provider value={false}>
        <IssueCard id="7" issue={asking} />
      </PanelContext.Provider>,
    )
    const [, talk] = columns()
    const diffBlock = document.getElementById('issue-diff')
    for (const id of ['message-3', 'steward-move']) {
      const block = document.getElementById(id)
      if (!block || !diffBlock) throw new Error('no block ' + id)
      expect(talk.contains(block)).toBe(false)
      expect(block.compareDocumentPosition(diffBlock)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    }
    held.moves = []
  })

  it('puts the head, hero, your-move block, Changes and Banter in that order', () => {
    const base = issueRow()
    const row: IssueRow = {
      ...base,
      state: 'asking',
      flow: base.flow && { ...base.flow, state: 'asking' },
      ask: {
        id: 9,
        item: 7,
        step: 0,
        at: 5,
        question: 'Why?',
        options: [{ key: 'Rework', label: 'Rework', action: 'reply' }],
      },
    }
    held.issues = [row]
    const { container } = render(<IssueCard id="7" issue={row} />)
    const blocks = ['h1', '[data-hero]', '#steward-move', '#issue-diff', '#steward-timeline'].map(sel =>
      container.querySelector(sel),
    )
    blocks.slice(1).forEach((el, k) => {
      const prev = blocks[k]
      if (!prev || !el) throw new Error('a block is missing')
      expect(prev.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    })
  })
})

describe('the texts of an issue', () => {
  const one = { cause: 'CAUSE-ONE', fix: [{ path: 'a.go', change: 'do a' }], done_when: ['it works'], size: 'S' }
  const two = {
    cause: 'CAUSE-TWO',
    fix: [
      { path: 'a.go', change: 'do a' },
      { path: 'b.go', change: 'do b' },
    ],
    done_when: ['it works'],
    size: 'S',
  }
  const grooms: DocVersion[] = [
    { version: 1, at: 100, actor: 'lead', body: one },
    {
      version: 2,
      at: 200,
      actor: 'lead',
      body: two,
      changes: [
        { field: 'cause', op: 'changed', from: 'CAUSE-ONE', to: 'CAUSE-TWO' },
        { field: 'fix', op: 'added', key: 'b.go', to: 'do b' },
      ],
    },
  ]
  const result: DocVersion = { version: 1, at: 300, actor: 'coder', body: { subject: 's', lines: ['RESULT-LINE'] } }

  const rowOf = (withResult: boolean): IssueRow => {
    const row = toIssueRow({
      ...flowOf(issueRow()),
      state: 'done',
      sha: 'abcdef0123',
      body: 'FILED-BODY',
      docs: { groom: two, ...(withResult && { result: result.body }) },
    })
    served.view = row.flow
    return row
  }

  const serve = (versions: Record<string, DocVersion[]>) => {
    docsMock.mockReset()
    docsMock.mockImplementation((_id, kind) => Promise.resolve(versions[kind] ?? []))
  }

  beforeEach(() => serve({ groom: grooms, result: [result] }))
  afterEach(cleanup)

  it('shows a block per groom version, the second with its changes', async () => {
    const { container, findByText } = render(<IssueCard id="7" issue={rowOf(true)} />)
    await findByText('Groom v2', { selector: 'span' })
    expect(container.querySelector('#text-groom-v1')).toBeTruthy()
    const second = container.querySelector<HTMLElement>('#text-groom-v2')
    expect(second?.textContent).toContain('Changed since v1')
    expect(second?.textContent).toContain('CAUSE-TWO')
    expect(second?.textContent).toContain('b.go')
    expect(container.querySelector('#text-groom-v1')?.textContent).not.toContain('Changed since')
  })

  it('folds older groom blocks and opens the latest', async () => {
    const { container, findByText, getByRole } = render(<IssueCard id="7" issue={rowOf(true)} />)
    await findByText('Groom v2', { selector: 'span' })
    expect(container.querySelector('#text-groom-v1')?.textContent).not.toContain('CAUSE-ONE')
    expect(container.querySelector('#text-groom-v2')?.textContent).toContain('CAUSE-TWO')
    fireEvent.click(getByRole('button', { name: 'Show Groom v1' }))
    expect(container.querySelector('#text-groom-v1')?.textContent).toContain('CAUSE-ONE')
  })

  it('has no Groom or Patch note box, the result standing as a block of the banter', async () => {
    const { container, findByText, queryByText } = render(<IssueCard id="7" issue={rowOf(true)} />)
    await findByText('Patch note', { selector: 'span' })
    const banter = container.querySelector('#steward-timeline')
    expect(banter?.querySelector('#text-result')?.textContent).toContain('RESULT-LINE')
    expect(banter?.querySelector('#text-result')?.textContent).toContain('abcdef0')
    expect(queryByText('Groom', { selector: '.tone' })).toBeNull()
    expect(container.querySelectorAll('.tone.mb-1').length).toBe(0)
  })

  it('links Filed, Groom vN and Patch note to the latest block of each', async () => {
    const { container, findByText } = render(<IssueCard id="7" issue={rowOf(true)} />)
    await findByText('Groom v2', { selector: 'span' })
    const links = Array.from(container.querySelectorAll<HTMLAnchorElement>('nav[aria-label="Texts"] a'))
    expect(links.map(a => a.textContent)).toEqual(['Filed', 'Groom v2', 'Patch note'])
    for (const a of links) {
      const anchor = a.getAttribute('href')?.split('#').pop() ?? ''
      expect(container.querySelector('#' + anchor)).toBeTruthy()
    }
  })

  it('has no Patch note link without a result', async () => {
    serve({ groom: grooms })
    const { container, findByText } = render(<IssueCard id="7" issue={rowOf(false)} />)
    await findByText('Groom v2', { selector: 'span' })
    const links = Array.from(container.querySelectorAll('nav[aria-label="Texts"] a')).map(a => a.textContent)
    expect(links).toEqual(['Filed', 'Groom v2'])
    expect(container.querySelector('#text-result')).toBeNull()
  })
})

describe('the issue banter window', () => {
  afterEach(() => {
    cleanup()
    location.hash = ''
  })

  const note = (id: number): Comment => ({ id, item: 7, at: 100 + id, author: 'user', body: 'NOTE-' + id })
  // The comments ids from..to, newest first, as the route pages them: the window holds 20.
  const page = (from: number, to: number, total: number): BanterPage => ({
    entries: Array.from({ length: to - from + 1 }, (_, i) => to - i).map(id =>
      entryOf('comment', id, 100 + id, { comment: note(id), row: said(id, 100 + id, 'user', 'comment', 'NOTE-' + id) }),
    ),
    total,
    window: 20,
    filed: said(-7, 1, 'user', 'filed', 'FILED-BODY'),
  })
  const bumped = (row: IssueRow): IssueRow => ({
    ...row,
    flow: row.flow && { ...row.flow, updated: row.flow.updated + 1 },
  })

  it('draws the newest window with the filed row last and Show more M reading the page below', async () => {
    bantMock.mockImplementation(async (_id, before) => (before ? page(1, 5, 25) : page(6, 25, 25)))
    const row = toIssueRow({ ...flowOf(issueRow()), body: 'FILED-BODY' })
    const { container, findByText, queryAllByText, getByRole } = render(<IssueCard id="7" issue={row} />)
    await findByText('NOTE-25')
    expect(queryAllByText(/^NOTE-/)).toHaveLength(20)
    const filed = container.querySelector('#text-filed')
    const more = getByRole('button', { name: 'Show more 5' })
    expect(filed && filed.compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    fireEvent.click(more)
    await findByText('NOTE-1')
    expect(queryAllByText(/^NOTE-/)).toHaveLength(25)
    expect(bantMock).toHaveBeenLastCalledWith(7, '106:comment:6', expect.any(AbortSignal))
    const items = container.querySelectorAll('#steward-timeline ol > li')
    expect(items[items.length - 1]?.id).toBe('text-filed')
  })

  it('shows a new entry on top and pushes the oldest out while the window is full', async () => {
    bantMock.mockImplementation(async () => page(6, 25, 25))
    const row = issueRow()
    const { findByText, queryAllByText, queryByText, rerender } = render(<IssueCard id="7" issue={row} />)
    await findByText('NOTE-25')
    bantMock.mockImplementation(async () => page(7, 26, 26))
    rerender(<IssueCard id="7" issue={bumped(row)} />)
    await findByText('NOTE-26')
    expect(queryByText('NOTE-6')).toBeNull()
    expect(queryAllByText(/^NOTE-/)).toHaveLength(20)
  })

  it('shows a new journal event on top though the card was not touched', async () => {
    const row = issueRow()
    bantMock.mockImplementation(async () => page(6, 25, 25))
    const { findByText, rerender } = render(<IssueCard id="7" issue={row} />)
    await findByText('NOTE-25')
    const event = { seq: 9, at: 500, kind: 'item.problem', actor: 'patrol', item: 7, text: 'NEW-PROBLEM', payload: {} }
    bantMock.mockImplementation(async () => ({
      entries: [
        entryOf('event', 9, 500, { event, line: { ts: 500, who: 'patrol', what: 'problem', text: 'NEW-PROBLEM' } }),
        ...page(7, 25, 26).entries.slice(0, 19),
      ],
      total: 26,
      window: 20,
    }))
    rerender(<IssueCard id="7" issue={{ ...row, flow: row.flow && { ...row.flow, events: [event] } }} />)
    expect(await findByText('NEW-PROBLEM')).toBeTruthy()
  })

  it('drops nothing after Show more, a new entry joining on top', async () => {
    bantMock.mockImplementation(async (_id, before) => (before ? page(1, 5, 25) : page(6, 25, 25)))
    const row = issueRow()
    const { findByText, queryAllByText, getByRole, rerender } = render(<IssueCard id="7" issue={row} />)
    await findByText('NOTE-25')
    fireEvent.click(getByRole('button', { name: 'Show more 5' }))
    await findByText('NOTE-1')
    bantMock.mockImplementation(async () => page(7, 26, 26))
    rerender(<IssueCard id="7" issue={bumped(row)} />)
    await findByText('NOTE-26')
    expect(queryAllByText(/^NOTE-/)).toHaveLength(26)
  })

  it('unfolds the Banter for a text link', async () => {
    const { resetFolds, useFold } = await vi.importActual<typeof import('../../lib/fold')>('../../lib/fold')
    resetFolds()
    bantMock.mockImplementation(async () => page(6, 25, 25))
    location.hash = '#/issues/issue/7#text-filed'
    const fold = renderHook(() => useFold('steward-timeline'))
    render(<IssueCard id="7" issue={issueRow()} />)
    await waitFor(() => expect(fold.result.current[0]).toBe(true))
  })

  it('reads pages down to a step a link names, then scrolls to it', async () => {
    const row = issueRow()
    const step: Step = {
      id: 3,
      item: 7,
      attempt: 1,
      step: 'code',
      round: 1,
      role: 'coder',
      started: 1,
      ended: 2,
      result: 'done',
      output: {},
    }
    const flow = row.flow && { ...row.flow, steps: [step] }
    bantMock.mockImplementation(async (_id, before) =>
      before
        ? {
            entries: [entryOf('step', 3, 2, { row: { ...said(3, 2, 'coder', 'code', 'done'), anchor: 'step-3' } })],
            total: 21,
            window: 20,
          }
        : page(6, 25, 21),
    )
    location.hash = '#/issues/issue/7#step-3'
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    render(<IssueCard id="7" issue={{ ...row, flow }} />)
    await waitFor(() => expect(scroll).toHaveBeenCalled())
    expect(scroll.mock.contexts[0]).toBe(document.getElementById('step-3'))
    scroll.mockRestore()
  })
})
