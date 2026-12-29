import { cleanup, fireEvent, render, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { CommandErrors } from '../../sdk'
import { summed, testBoard } from '../../sdk/testing'
import { IssueActions, issueActs, issueFacts, stallChip, WaitLine } from './issue-actions'

import type { IssueRow, ItemView } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const CONTROLS = vi.hoisted(() => [
  { name: 'run', does: 'Start, Stop or Auto', line: '', page: ['item-start', 'item-stop', 'item-auto'], who: ['user'] },
  { name: 'stop-step', does: 'stops the running step now', line: '', page: ['issue-stop'], who: ['user'] },
  { name: 'retry', does: 'reruns a step', line: '', page: ['issue-retry'], who: ['user'] },
  { name: 'reset', does: 'sends the issue back to groom', line: '', page: ['issue-reset'], who: ['user'] },
  { name: 'close', does: 'closes the issue as wontfix', line: '', page: ['issue-close'], who: ['user'] },
  { name: 'accept', does: 'takes the issue as it stands', line: '', page: ['item-accept'], who: ['user'] },
  { name: 'sketch', does: 'opens the designer chat', line: '', page: ['issue-sketch'], who: ['user'] },
])

const chats = vi.hoisted((): { list: string[] } => ({ list: [] }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () =>
    testBoard({
      agent_chats: chats.list,
      controls: CONTROLS,
      commands: [{ target: '7', cmd: 'item-start', state: 'failed', error: 'no free slot: 2 of 2', ts: 60 }],
    })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

afterEach(() => {
  cleanup()
  runMock.mockClear()
  chats.list = []
})

const row = (flow: Partial<ItemView>, over: Partial<IssueRow> = {}): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'T7',
  source: 'user',
  age: '1h',
  at: 7,
  state: 'open',
  flow: summed<ItemView>({
    id: 7,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'groomed',
    waiting: {},
    shape: { plan: false, review: 'sonnet', rounds: 3, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    ...flow,
  }),
  ...over,
})

describe('issue actions', () => {
  it('offers no Take now, and nothing on a closed issue', () => {
    expect(render(<IssueActions i={row({})} />).queryByRole('button', { name: /Take now/ })).toBeNull()
    cleanup()
    expect(render(<IssueActions i={row({ state: 'done' })} />).container.textContent).toBe('')
  })

  it('starts a stopped live page, links one that is up and offers none without it', async () => {
    const button = (r: ReturnType<typeof render>) => r.queryByRole('button', { name: 'Open live page' })
    const down = button(render(<IssueActions i={row({ live_page: { state: 'down' } })} />))
    if (!down) throw new Error('no button')
    fireEvent.click(down)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-live', { id: 7 }))
    cleanup()
    const url = 'http://[::1]:7363/patrol/'
    const up = render(<IssueActions i={row({ live_page: { state: 'up', url } })} />)
    expect(up.getByRole('link', { name: 'Open live page' }).getAttribute('href')).toBe(url)
    cleanup()
    expect(button(render(<IssueActions i={row({})} />))).toBeNull()
  })

  it('sends issue-sketch from the Sketch button while a mockup is due', async () => {
    const { getByRole } = render(<IssueActions i={row({ state: 'asking', sketch: 'due' })} />)
    fireEvent.pointerDown(getByRole('button', { name: /Sketch/ }), { button: 0, ctrlKey: false })
    fireEvent.click(getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-sketch', { id: 7 }))
  })

  it('shows Continue / Fresh in Sketch only with an old designer chat, and Fresh sends session=new', async () => {
    const open = () => {
      const r = render(<IssueActions i={row({ state: 'asking', sketch: 'due' }, { id: 8 })} />)
      fireEvent.pointerDown(r.getByRole('button', { name: /Sketch/ }), { button: 0, ctrlKey: false })
      return r
    }
    expect(open().queryByRole('radio', { name: 'Continue' })).toBeNull()
    cleanup()
    chats.list = ['designer']
    const { getByRole } = open()
    expect(getByRole('radio', { name: 'Continue' }).getAttribute('aria-checked')).toBe('true')
    fireEvent.click(getByRole('radio', { name: 'Fresh' }))
    fireEvent.click(getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-sketch', { id: 8, session: 'new' }))
  })

  it('makes Sketch inert while the designer is busy or its chat is open, and has none without a sketch', () => {
    for (const sketch of ['busy', 'open']) {
      const { getByRole, queryByRole } = render(<IssueActions i={row({ state: 'asking', sketch })} />)
      fireEvent.pointerDown(getByRole('button', { name: /Sketch/ }), { button: 0, ctrlKey: false })
      expect(queryByRole('button', { name: 'Start' })).toBeNull()
      expect(runMock).not.toHaveBeenCalled()
      cleanup()
    }
    expect(render(<IssueActions i={row({ state: 'asking' })} />).queryByRole('button', { name: /Sketch/ })).toBeNull()
  })

  it('draws no issue-stop and one run control on a working issue', () => {
    const { getAllByRole, getByRole, queryByTitle } = render(
      <IssueActions i={row({ state: 'working' }, { state: 'working' })} />,
    )
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    expect(getAllByRole('button', { name: /^Stop/ })).toHaveLength(1)
    expect(getByRole('button', { name: /^Auto/ })).toBeTruthy()
    expect(queryByTitle('Park it until you resume it')).toBeNull()
  })

  it('caps the text buttons at two and sends the rest to the more-menu', async () => {
    const steps = [done(1, 'code', 'failed')]
    const { getByRole, queryByRole } = render(
      <IssueActions i={row({ state: 'working', sketch: 'due', steps }, { state: 'working' })} accept />,
    )
    expect(getByRole('button', { name: 'Retry code' })).toBeTruthy()
    expect(getByRole('button', { name: /Sketch/ })).toBeTruthy()
    expect(queryByRole('button', { name: /Skip to Land/ })).toBeNull()
    fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const pressItem = async () => {
      const item = () =>
        [...document.querySelectorAll('[data-radix-collection-item]')].find(x => x.textContent === 'Skip to Land')
      await waitFor(() => expect(item()).toBeTruthy())
      const el = item()
      if (el) fireEvent.click(el)
    }
    await pressItem()
    expect(runMock).not.toHaveBeenCalled()
    await pressItem()
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-accept', { id: 7 }))
  })

  it('offers Retry code with a required note after a question', () => {
    const retry = (result: string) =>
      issueActs(row({ state: 'working', steps: [done(1, 'code', result)] }, { state: 'working' })).find(
        a => a.cmd === 'issue-retry',
      )
    expect(retry('question')).toMatchObject({ args: { id: 7, step: 'code' }, label: 'Retry code', required: true })
    expect(retry('failed')?.required).toBeUndefined()
  })

  it('shows Skip to Land as a button when it fits', async () => {
    const { getByRole } = render(<IssueActions i={row({ state: 'working' }, { state: 'working' })} accept />)
    fireEvent.click(getByRole('button', { name: /Skip to Land/ }))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(getByRole('button', { name: /Confirm: Skip to Land/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('item-accept', { id: 7 }))
  })
})

const done = (id: number, step: string, result = 'done') => ({
  id,
  item: 7,
  attempt: 1,
  step,
  round: 1,
  role: 'coder',
  started: id * 10,
  ended: id * 10 + 5,
  result,
  output: {},
})

// The labels of the more-menu's rows once it opens.
async function menu(flow: Partial<ItemView>, over: Partial<IssueRow> = {}): Promise<string[]> {
  const { getByRole } = render(<IssueActions i={row(flow, over)} />)
  fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
  await waitFor(() => expect(document.querySelector('[data-radix-collection-item]')).not.toBeNull())
  const labels = [...document.querySelectorAll('[data-radix-collection-item]')].map(x => x.textContent ?? '')
  cleanup()
  return labels
}

const SHAPE = { plan: false, review: 'sonnet', rounds: 3, design: 'none', land: 'auto' }

describe('control tips in titles', () => {
  const titles = async (flow: Partial<ItemView>, over: Partial<IssueRow> = {}) => {
    const { getByRole } = render(<IssueActions i={row(flow, over)} />)
    fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    await waitFor(() => expect(document.querySelector('[data-radix-collection-item]')).not.toBeNull())
    return Object.fromEntries(
      [...document.querySelectorAll('[data-radix-collection-item]')].map(x => [x.textContent, x.getAttribute('title')]),
    )
  }

  it('adds name: does to the menu rows of an issue control', async () => {
    const t = await titles(
      { state: 'working', steps: [{ ...done(1, 'code'), ended: undefined, result: undefined }] },
      { state: 'working' },
    )
    expect(t['Stop step']).toBe('stop-step: stops the running step now')
    expect(t['Reset to groom']).toBe('reset: sends the issue back to groom')
    expect(t['Close as wontfix']).toBe('close: closes the issue as wontfix')
    expect(t['Stop']).toBe('run: Start, Stop or Auto')
  })

  it('adds the retry tip after the existing title of the Retry button', () => {
    const { getByRole } = render(
      <IssueActions i={row({ state: 'working', steps: [done(1, 'code', 'failed')] }, { state: 'working' })} />,
    )
    expect(getByRole('button', { name: 'Retry code' }).getAttribute('title')).toBe(
      'Run the code step again\nretry: reruns a step',
    )
  })

  it('keeps the reason of a blocked Start and adds the run tip', () => {
    const { getByRole } = render(<IssueActions i={row({ state: 'groomed', held_for: [104] })} />)
    fireEvent.click(getByRole('button', { name: /^Run/ }))
    const start = document.querySelector('button[aria-disabled="true"][title$="run: Start, Stop or Auto"]')
    expect(start?.getAttribute('title')).toMatch(/104[\s\S]*\nrun: Start, Stop or Auto$/)
  })
})

describe('issue menu', () => {
  it('offers no Priority and no Hold rows', async () => {
    for (const state of ['groomed', 'working'] as const) {
      const labels = await menu({ state })
      expect(labels.some(l => l.startsWith('Priority'))).toBe(false)
      expect(labels.some(l => /hold/i.test(l))).toBe(false)
    }
  })

  it('offers Start on a slot waiter, a groomed and a new issue', async () => {
    expect(await menu({ state: 'waiting', waiting: { reason: 'slot' } })).toContain('Start')
    expect(await menu({ state: 'groomed' })).toContain('Start')
    expect(await menu({ state: 'new' })).toContain('Stop')
  })

  it('offers Back to steps only after a failed step', async () => {
    const steps = [done(1, 'plan'), done(2, 'code')]
    const failed = await menu({ state: 'working', steps: [...steps, done(3, 'checks', 'failed')] })
    expect(failed.filter(l => l.startsWith('Back to'))).toEqual(['Back to groom', 'Back to plan', 'Back to code'])
    const passed = await menu({ state: 'working', steps: [...steps, done(3, 'checks')] })
    expect(passed.some(l => l.startsWith('Back to'))).toBe(false)
  })

  it('offers a pull request only the reruns of its review and checks, no reset and no Skip to Land', async () => {
    const flow = (...steps: ReturnType<typeof done>[]): Partial<ItemView> => ({
      state: 'working',
      shape: { ...SHAPE, pull: true },
      steps,
    })
    const labels = await menu(flow(done(1, 'review'), done(2, 'code'), done(3, 'checks', 'failed')))
    expect(labels.filter(l => l.startsWith('Back to'))).toEqual(['Back to review'])
    expect(labels).not.toContain('Reset to groom')
    cleanup()
    const { getByRole, queryByRole, rerender } = render(
      <IssueActions i={row(flow(done(1, 'checks', 'failed')), { state: 'working' })} accept />,
    )
    expect(getByRole('button', { name: 'Retry checks' })).toBeTruthy()
    expect(queryByRole('button', { name: /Skip to Land/ })).toBeNull()
    rerender(<IssueActions i={row(flow(done(1, 'code', 'blocked')), { state: 'working' })} accept />)
    expect(queryByRole('button', { name: /^Retry/ })).toBeNull()
  })

  const skips = async (flow: Partial<ItemView>, over: Partial<IssueRow> = {}) =>
    (await menu({ state: 'working', ...flow }, over)).filter(l => l.startsWith('Skip'))
  const running = (id: number, step: string) => ({ ...done(id, step), ended: undefined, result: undefined })

  it('offers Skip only for the current check', async () => {
    const design = { ...SHAPE, design: 'check' }
    expect(await skips({ shape: SHAPE })).toEqual([])
    expect(await skips({ shape: SHAPE, steps: [running(1, 'code')] })).toEqual([])
    expect(await skips({ shape: SHAPE, steps: [running(1, 'review')] })).toEqual(['Skip review'])
    expect(await skips({ shape: design, steps: [done(1, 'review'), running(2, 'design')] })).toEqual(['Skip design'])
    expect(await skips({ shape: design, steps: [running(1, 'review')] })).toEqual(['Skip review'])
    expect(await skips({ shape: { ...SHAPE, review: 'none' }, steps: [running(1, 'review')] })).toEqual(['Skip review'])
  })

  it('offers no Skip of a check that passed or was skipped', async () => {
    expect(await skips({ shape: SHAPE, steps: [done(1, 'review')] })).toEqual([])
    expect(
      await skips({ shape: SHAPE, steps: [running(1, 'review')], extra: { skips: { review: 'covered' } } }),
    ).toEqual([])
  })

  it('offers no Skip while landing', async () => {
    const blocked = { ...done(1, 'review'), output: { findings: [{ severity: 'blocker' as const, text: 'x' }] } }
    const flow: Partial<ItemView> = { shape: SHAPE, steps: [blocked] }
    expect(await skips(flow)).toEqual(['Skip review'])
    expect(await skips(flow, { stage: 'land' })).toEqual([])
  })

  it('offers Stop while an agent step runs and Reset to groom, and sends each with its comment', async () => {
    const labels = await menu({ state: 'working', steps: [running(1, 'code')] })
    expect(labels).toEqual(expect.arrayContaining(['Stop step', 'Reset to groom']))
    expect((await menu({ state: 'working' })).includes('Stop step')).toBe(false)
    expect((await menu({ state: 'groomed' })).includes('Reset to groom')).toBe(false)
    expect(issueActs(row({ state: 'working' })).find(a => a.cmd === 'issue-reset')?.required).toBe(true)
    const { getByRole, getByLabelText } = render(<IssueActions i={row({ state: 'working' }, { state: 'working' })} />)
    fireEvent.pointerDown(getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    const item = () =>
      [...document.querySelectorAll('[data-radix-collection-item]')].find(x => x.textContent === 'Reset to groom')
    await waitFor(() => expect(item()).toBeTruthy())
    fireEvent.click(item() ?? document.body)
    fireEvent.change(getByLabelText('Reason to reset to groom'), { target: { value: 'the scope changed' } })
    fireEvent.click(
      within(getByRole('group', { name: 'Reset to groom' })).getByRole('button', { name: 'Reset to groom' }),
    )
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('issue-reset', { id: 7, note: 'the scope changed' }))
  })
})

describe('issue facts', () => {
  it('names lane, round against its cap and main moves', () => {
    const now = 1000
    const facts = issueFacts(
      row({
        state: 'working',
        level: 'high',
        level_by: 'steward',
        lane: 'i7',
        round_cap: 3,
        rebases: 2,
        behind: true,
        live_tokens: 12000,
        steps: [
          {
            id: 1,
            item: 7,
            attempt: 1,
            step: 'review',
            round: 2,
            role: 'reviewer',
            started: 100,
            ended: 200,
            output: {},
          },
          { id: 2, item: 7, attempt: 1, step: 'code', round: 1, role: 'coder', started: 940, output: {} },
        ],
      }),
      now,
    ).filter(Boolean)
    expect(facts).toEqual(['i7', 'review round 2 of 3', '2 rebases', 'behind main', 'code for 1m', '12k tokens so far'])
  })
})

describe('why it waits and what failed', () => {
  it('shows the wait line of an open issue', () => {
    const { getByText } = render(<WaitLine i={row({ wait: "the steward's intake is off · 1 in the queue" })} />)
    expect(getByText("the steward's intake is off · 1 in the queue")).toBeTruthy()
  })

  it('shows since when the stored decision holds the issue, and no line without a reason', () => {
    const reason = 'the code step waits for a slot: 2 of 2 busy, held by #3, #4'
    const at = Math.floor(Date.now() / 1000) - 300
    const { container } = render(
      <WaitLine i={row({ state: 'working', wait: reason, decided: { step: 'code', reason, at } })} />,
    )
    expect(container.textContent).toContain(reason)
    expect(container.querySelector('time')?.getAttribute('datetime')).toBe(new Date(at * 1000).toISOString())
    cleanup()
    const none = render(<WaitLine i={row({ state: 'working', decided: { step: 'code', at } })} />)
    expect(none.container.textContent).toBe('')
  })

  it('shows the stall reason of a stalled issue instead of the wait, also with no wait', () => {
    const since = Math.floor(Date.now() / 1000) - 1200
    const stalled = { since, reason: 'preview exited: exit status 2' }
    for (const wait of ['patrol works on its worktree outside the tick', undefined]) {
      const { container } = render(<WaitLine i={row({ state: 'working', wait, stalled })} />)
      expect(container.textContent).toContain(stalled.reason)
      expect(container.textContent).not.toContain('outside the tick')
      expect(container.querySelector('time')?.getAttribute('datetime')).toBe(new Date(since * 1000).toISOString())
      cleanup()
    }
    const chip = render(<>{stallChip(row({ state: 'working', stalled }))}</>)
    expect(chip.getByTitle(stalled.reason)).toBeTruthy()
    expect(stallChip(row({ state: 'working' }))).toBeUndefined()
  })

  it("shows a failed command's reason", () => {
    const { getByRole } = render(<CommandErrors target="7" />)
    expect(getByRole('alert').textContent).toBe('item-start failed: no free slot: 2 of 2')
  })
})
