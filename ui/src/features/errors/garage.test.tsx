import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { garageAnchor, setTeam, takeOf } from '../../sdk'
import { ERRORS_GARAGE_BOARD, PAGE_CAUSES, testBoard } from '../../sdk/testing'
import { Garage, GarageList, GarageWidget, INVESTIGATING, garageAction } from './garage'

import type { Cause, CheckRow, FeatureRow, MechanicRun, MechanicTake, Member, Verdict } from '../../sdk'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const keeper: Member = { role: 'keeper', kind: 'squirrel', title: 'Keeper', what: '', panels: ['usage'] }
const store: FeatureRow = { name: 'store', live: true, ready: true, expert: 'keeper', pages: ['disk'] }
const mechanic: Member = { role: 'mechanic', kind: 'monkey', nick: 'Gearnick', title: 'Mechanic', what: '' }
const checks: CheckRow[] = [
  { name: 'work-net', type: 'tcp', state: 'down', every: 60 },
  { name: 'manual', type: 'cmd', state: 'down' },
]

function need<T>(x: T | null | undefined): T {
  if (x == null) throw new Error('missing element')
  return x
}

const cause = (over: Partial<Cause> = {}): Cause => ({
  kind: 'problem',
  what: 'thing',
  why: 'it broke',
  fix: { kind: 'none' },
  ...over,
})

const take = (over: Partial<MechanicTake> = {}): MechanicTake => ({ seq: 7, at: 100, ...over })
const done = (over: Partial<MechanicTake> = {}) =>
  take({ delivery: 'read', run: 40, ended: 200, result: 'clean', ...over })
const open = (over: Partial<MechanicTake> = {}) => take({ delivery: 'delivered', run: 41, ...over })

// One row of each group.
const rows = (): Cause[] => [
  cause({ what: 'running', group: 'pending', journal: 'r', mechanic: open() }),
  cause({ what: 'queued', group: 'pending', journal: 'q', mechanic: take({ delivery: 'queued' }) }),
  cause({
    what: 'issued',
    id: 'i',
    group: 'issue',
    journal: 'i',
    verdict: { kind: 'bug', source: 'mechanic', issues: [799] },
    mechanic: done({ seq: 9, outcome: { issues: [799] } }),
  }),
  cause({
    what: 'fixable',
    group: 'fix',
    fix: { kind: 'check', name: 'work-net' },
    verdict: { kind: 'user', source: 'rule', text: 'down' },
  }),
  cause({
    what: 'harmless',
    id: 'u',
    group: 'fine',
    journal: 'u',
    verdict: { kind: 'fine', source: 'mechanic', text: 'transient' },
    mechanic: done(),
  }),
]

// The verdict line of a lone row.
const line = (over: Partial<Cause>, run?: MechanicRun) => {
  const { container, unmount } = render(<GarageList causes={[cause(over)]} run={run} checks={[]} />)
  const text = [...container.querySelectorAll('.text-mute.break-words')].at(-1)?.textContent
  unmount()
  return text
}
const verdict = (v: Verdict): Partial<Cause> => ({ verdict: v })

// Opens the Ask popover of the nth row and presses Start.
const ask = async (n = 0) => {
  fireEvent.pointerDown(screen.getAllByRole('button', { name: /Ask Gearnick/ })[n], { button: 0, ctrlKey: false })
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Start' }))
  })
}

const dots = (c: HTMLElement) => [...c.querySelectorAll('.dot')].map(d => d.className)

beforeEach(() => {
  runMock.mockClear()
  setTeam([{ id: 'ops', title: 'Ops', what: '', members: [keeper, mechanic] }])
})

describe('garageAction', () => {
  it('picks the action', () => {
    const fix = (kind: string, name?: string) => cause({ fix: { kind, name } })
    expect(garageAction(fix('check', 'work-net'), checks, [keeper], [])).toEqual({ kind: 'check', name: 'work-net' })
    const ask = { kind: 'ask', key: 'problem:thing' }
    expect(garageAction(fix('check', 'manual'), checks, [keeper], [])).toEqual(ask)
    expect(garageAction(fix('check', 'gone'), checks, [keeper], [])).toEqual(ask)
    expect(garageAction(fix('panel', 'disk'), checks, [keeper], [store])).toEqual({
      kind: 'page',
      name: 'disk',
      feature: 'store',
    })
    expect(garageAction(fix('panel', 'usage'), checks, [keeper], [store])).toEqual({
      kind: 'panel',
      name: 'usage',
      owner: 'keeper',
    })
    expect(garageAction(fix('panel', 'disk'), checks, [keeper], [])).toEqual(ask)
    expect(garageAction(fix('panel', 'nope'), checks, [keeper], [store])).toEqual(ask)
    expect(garageAction(fix('none'), checks, [keeper], [store])).toEqual(ask)
    const row = (id?: number) => cause({ fix: { kind: 'row', name: 'delivery', id } })
    expect(garageAction(row(7), checks, [keeper], [])).toEqual({ kind: 'row', table: 'delivery', id: 7 })
    expect(garageAction(row(), checks, [keeper], [])).toEqual(ask)
  })
})

describe('takeOf', () => {
  const run: MechanicRun = { id: 41, kind: 'message', started: 1, errors: ['k'] }

  it('marks each state', () => {
    expect(takeOf(cause()).state).toBe('unsent')
    expect(takeOf(cause({ mechanic: take({ delivery: 'queued' }) })).state).toBe('queued')
    expect(takeOf(cause({ mechanic: take() })).state).toBe('unsent')
    expect(takeOf(cause({ mechanic: open() })).state).toBe('running')
    expect(takeOf(cause({ journal: 'k', mechanic: take({ delivery: 'queued' }) }), run).state).toBe('running')
    expect(takeOf(cause({ mechanic: done() })).state).toBe('done')
  })

  it('reads the run id of a running row from the open run', () => {
    render(
      <GarageList
        causes={[cause({ group: 'pending', journal: 'k', mechanic: take({ delivery: 'queued' }) })]}
        run={run}
        checks={[]}
      />,
    )
    expect(screen.getByText('diagnosing').parentElement?.textContent).toBe('diagnosing · running · run #41')
  })
})

describe('GarageList', () => {
  it('folds consequences', () => {
    const withItems = cause({
      what: 'check work-net',
      fix: { kind: 'check', name: 'work-net' },
      items: [
        { kind: 'feature', name: 'tasks' },
        { kind: 'job', name: 'jira', why: 'refused' },
      ],
    })
    const { container } = render(<GarageList causes={[withItems, cause()]} checks={checks} />)
    const details = container.querySelectorAll('details')
    expect(details).toHaveLength(1)
    expect(details[0].open).toBe(false)
    expect(details[0].textContent).toContain('2 follow from it')
    expect(details[0].textContent).toContain('job jira')
    expect(details[0].textContent).toContain('refused')
  })

  it('gives each row the id of its anchor', () => {
    const withId = cause({ id: 'u1' })
    const noId = cause({ what: 'two words' })
    const { container } = render(<GarageList causes={[withId, noId]} checks={checks} />)
    expect(container.querySelector('#' + CSS.escape(garageAnchor(withId)))).not.toBeNull()
    expect(container.querySelector('#' + CSS.escape(garageAnchor(noId)))).not.toBeNull()
  })

  it('takes the tone of its group', () => {
    const { container } = render(<GarageList causes={rows()} checks={checks} />)
    const tones = dots(container).map(c => c.replace('dot ', ''))
    expect(tones).toEqual(['t-work pulse', 't-idle', 't-accent', 't-you', 't-done'])
  })

  it('sends the eye of an issue row and of a fine row with the take', async () => {
    render(<GarageList causes={rows()} checks={checks} />)
    const eyes = screen.getAllByTitle('Mark seen')
    expect(eyes).toHaveLength(2)
    fireEvent.click(eyes[0])
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('cause-seen', { ids: [9] }))
    fireEvent.click(eyes[1])
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('cause-seen', { ids: [7] }))
  })

  it('sends the eye of a pending row whose take ended', async () => {
    const ended = cause({
      group: 'pending',
      verdict: { kind: 'diagnosing', source: 'mechanic', text: 'run #40 reported errors' },
      mechanic: done({ seq: 12 }),
    })
    render(<GarageList causes={[ended]} checks={checks} />)
    fireEvent.click(screen.getByTitle('Mark seen'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('cause-seen', { ids: [12] }))
  })

  it('hides the eye of a pending row still in work', () => {
    const list = [
      cause({ what: 'a', group: 'pending', mechanic: open() }),
      cause({ what: 'b', group: 'pending', mechanic: take({ delivery: 'queued' }) }),
      cause({ what: 'c', group: 'pending' }),
    ]
    render(<GarageList causes={list} checks={checks} />)
    expect(screen.queryByTitle('Mark seen')).toBeNull()
  })

  it('follows the group with its buttons', async () => {
    render(
      <GarageList
        causes={rows()}
        errors={[cause({ kind: 'error', what: 'publish', journal: 'publish' })]}
        checks={checks}
      />,
    )
    expect(screen.getAllByRole('button', { name: /Ask Gearnick/ })).toHaveLength(6)
    expect(screen.getAllByText('Run check')).toHaveLength(1)

    const dismissals = screen.getAllByTitle('Dismiss')
    expect(dismissals).toHaveLength(1)
    fireEvent.click(dismissals[0])
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('dismiss', { name: 'i' }))

    await ask(5)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'mechanic', text: 'error:publish' }))
  })

  it('sends the commands', async () => {
    const list = [
      cause({ what: 'a', group: 'fix', fix: { kind: 'check', name: 'work-net' } }),
      cause({ what: 'b', group: 'fix', fix: { kind: 'panel', name: 'disk' } }),
      cause({ what: 'c' }),
    ]
    render(<GarageList causes={list} checks={checks} b={testBoard({ features: [store] })} />)

    fireEvent.click(screen.getByText('Run check'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('check-run', { name: 'work-net' }))

    await ask(2)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'mechanic', text: 'problem:c' }))

    expect(screen.getByText('Open disk').closest('a')?.getAttribute('href')).toBe('#/patrol/feature/store#page-disk')
  })

  it('sends the key of a keyed cause with Ask', async () => {
    render(<GarageList causes={[cause({ id: 'p1' })]} checks={checks} />)
    await ask()
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'mechanic', text: 'p1' }))
  })

  it('sends a one-line text with Ask for a multi-line cause without id', async () => {
    render(<GarageList causes={[cause({ what: 'first\nsecond\tthird' })]} checks={checks} />)
    await ask()
    await waitFor(() =>
      expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'mechanic', text: 'problem:first second third' }),
    )
  })

  it('dismisses a keyed row the mechanic has not settled', async () => {
    render(<GarageList causes={[cause({ id: 'p1', group: 'pending' })]} checks={checks} />)
    fireEvent.click(screen.getByTitle('Dismiss'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('dismiss', { name: 'p1' }))
  })

  it('dismisses a fine row without a take', async () => {
    render(<GarageList causes={[cause({ id: 'p1', group: 'fine' })]} checks={checks} />)
    expect(screen.queryByTitle('Mark seen')).toBeNull()
    expect(screen.getAllByRole('button')).toHaveLength(3)
    fireEvent.click(screen.getByTitle('Dismiss'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('dismiss', { name: 'p1' }))
  })

  it('swaps Dismiss for Mark seen on a fine row with a take', () => {
    render(<GarageList causes={[cause({ id: 'p1', group: 'fine', mechanic: done() })]} checks={checks} />)
    expect(screen.queryByTitle('Dismiss')).toBeNull()
    expect(screen.getAllByTitle('Mark seen')).toHaveLength(1)
  })

  it('folds the note to one clamped line', () => {
    const note = 'Nothing to file.\nSecond line.'
    const fine: Verdict = { kind: 'fine', source: 'mechanic', text: note }
    render(<GarageList causes={[cause({ group: 'fine', verdict: fine, mechanic: done({ note }) })]} checks={[]} />)
    const block = screen.getByRole('button', { name: /Nothing to file/, expanded: false })
    expect(block.textContent).toBe('Nothing to file.')
    expect(block.querySelector('span')?.className).toContain('truncate')
    expect(screen.queryByText(/Second line/)).toBeNull()
    expect(screen.getByText('not a failure').parentElement?.textContent).toBe('not a failure')
  })

  it('opens the whole note on click without repeating it', () => {
    const note = 'Nothing to file.\nSecond line.'
    const fine: Verdict = { kind: 'fine', source: 'mechanic', text: note }
    const { container } = render(
      <GarageList causes={[cause({ group: 'fine', verdict: fine, mechanic: done({ note }) })]} checks={[]} />,
    )
    fireEvent.click(screen.getByRole('button', { name: /Nothing to file/, expanded: false }))
    const block = screen.getByRole('button', { name: /Nothing to file/, expanded: true })
    const text = need(block.querySelector('span'))
    expect(text.textContent).toBe(note)
    for (const cls of ['text-fg', 'text-12h', 'whitespace-pre-wrap', 'break-words'])
      expect(text.className).toContain(cls)
    expect(text.className).not.toContain('truncate')
    expect(container.textContent?.split('Nothing to file.')).toHaveLength(2)
    fireEvent.click(block)
    const closed = screen.getByRole('button', { name: /Nothing to file/, expanded: false })
    expect(closed.textContent).toBe('Nothing to file.')
  })

  it('spans the row with the note below its buttons', () => {
    const note = 'Nothing to file.\nSecond line.'
    const fine: Verdict = { kind: 'fine', source: 'mechanic', text: note }
    const { container } = render(
      <GarageList causes={[cause({ group: 'fine', verdict: fine, mechanic: done({ note }) })]} checks={[]} />,
    )
    const block = screen.getByRole('button', { name: /Nothing to file/, expanded: false })
    const row = need(container.querySelector('.relative.flex'))
    const body = need(row.querySelector('.flex-1'))
    const slot = need(block.parentElement)
    for (const cls of ['bg-raised', 'rounded-md', 'mt-2']) expect(block.className).toContain(cls)
    expect(body.contains(block)).toBe(false)
    expect(slot.parentElement).toBe(row)
    expect(slot.className).toContain('basis-full')
    const buttons = need(screen.getAllByTitle('Mark seen')[0].closest('.ml-auto'))
    expect(buttons.parentElement).toBe(row)
    expect(buttons.compareDocumentPosition(slot) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('puts the feature link and chat at the row’s right edge', () => {
    const c = cause({ feature: 'garage', fix: { kind: 'check', name: 'work-net' } })
    const { container } = render(<GarageList causes={[c]} checks={checks} />)
    const row = need(container.querySelector('.relative.flex'))
    const body = need(row.querySelector('.flex-1'))
    const common = need(container.querySelector('[data-block="common"]'))
    const fix = need(container.querySelector('[data-block="fix"]'))
    const slot = need(common.parentElement?.parentElement)
    expect(body.contains(common)).toBe(false)
    expect(slot.parentElement).toBe(row)
    expect(slot.className).toContain('basis-full')
    expect(fix.compareDocumentPosition(common) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('puts the feature link and chat in the right group when the row has no fix', () => {
    const c = cause({ feature: 'garage', id: 'g', fix: { kind: 'ask' } })
    const { container } = render(<GarageList causes={[c]} checks={checks} />)
    const row = need(container.querySelector('.relative.flex'))
    const common = need(container.querySelector('[data-block="common"]'))
    expect(container.querySelector('[data-block="fix"]')).toBeNull()
    const right = need(common.closest('.ml-auto'))
    expect(right.parentElement).toBe(row)
    expect(right.contains(screen.getByTitle('Dismiss'))).toBe(true)
    expect(right.contains(screen.getByTitle('Open feature garage'))).toBe(true)
  })

  it('sends nothing when inert', () => {
    render(<GarageList causes={[cause()]} checks={checks} inert />)
    fireEvent.pointerDown(screen.getByRole('button', { name: /Ask Gearnick/ }), { button: 0, ctrlKey: false })
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
    expect(runMock).not.toHaveBeenCalled()
  })

  it('shows how to clear a cause', () => {
    render(<GarageList causes={[cause({ fix: { kind: 'none', how: 'restart cmux from the Dock' } })]} checks={[]} />)
    expect(screen.getByText('restart cmux from the Dock')).toBeTruthy()
    expect(screen.getByText('it broke')).toBeTruthy()
  })

  it('says diagnosing until the mechanic has looked', () => {
    expect(line({})).toBe('diagnosing · not sent')
    expect(line({ mechanic: take(), ...verdict({ kind: 'diagnosing' }) })).toBe('diagnosing · not sent')
    expect(line({ mechanic: take({ delivery: 'queued' }) })).toBe('diagnosing · queued')
    expect(line({ mechanic: open() })).toBe('diagnosing · running · run #41')
    expect(line({ mechanic: done(), ...verdict({ kind: 'diagnosing', text: 'run #40 ended with timeout' }) })).toBe(
      'diagnosing · run #40 ended with timeout',
    )
    expect(line({ kind: 'error' })).toBe('diagnosing · not sent · no cause on the board')
  })

  it('says why a row is no failure and how often it came back', () => {
    const fine: Verdict = { kind: 'fine', source: 'mechanic', text: 'transient', repeats: 3 }
    expect(line(verdict(fine))).toBe('not a failure · transient · seen 3×')
    expect(line(verdict({ ...fine, repeats: 1 }))).toBe('not a failure · transient')
  })

  it('links the issue of a bug', () => {
    render(<GarageList causes={[cause({ group: 'issue', ...verdict({ kind: 'bug', issues: [1, 2] }) })]} checks={[]} />)
    expect(screen.getByText('bug').parentElement?.textContent).toBe('bug · issues #1, #2 filed')
    expect(screen.getByText('#2').closest('a')?.getAttribute('href')).toBe('#/issues/issue/2')
  })

  const itemRows: [Partial<Cause>, string, string][] = [
    [{ item: 5, item_kind: 'issue' }, '#/issues/issue/5', 'issue #5'],
    [{ item: 6, item_kind: 'review' }, '#/reviews/6', 'review #6'],
    [{ item: 7, item_kind: 'part', task: 'KEY-1' }, '#/task/KEY-1/part/7', 'part #7'],
    [{ task: 'KEY-1' }, '#/task/KEY-1', 'task KEY-1'],
  ]
  it.each(itemRows)('links the item of an error row %#', (over, to, label) => {
    render(<GarageList causes={[]} errors={[cause({ kind: 'error', ...over })]} checks={[]} />)
    expect(screen.getByText(label).closest('a')?.getAttribute('href')).toBe(to)
  })

  it('shows no item link on a row without an item or task', () => {
    render(<GarageList causes={[cause()]} checks={[]} />)
    expect(screen.queryByText(/^(issue|review|part) #|^task /)).toBeNull()
  })

  it('points the mechanic’s ask to Your move', () => {
    expect(
      line({ group: 'fix', ...verdict({ kind: 'user', source: 'mechanic', ask: 3, text: 'restart docker' }) }),
    ).toBe('yours · restart docker · ask in Your move')
  })

  it('marks a verdict of a rule auto and offers Refresh for a job', async () => {
    const job: Verdict = {
      kind: 'fine',
      source: 'rule',
      text: 'reruns by itself in 5m',
      action: { kind: 'refresh', name: 'sessions', does: 'runs the job now' },
    }
    expect(line({ group: 'fine', ...verdict(job) })).toBe('not a failureauto · reruns by itself in 5m')

    render(<GarageList causes={[cause({ group: 'fine', ...verdict(job) })]} checks={[]} />)
    expect(screen.getByTitle('Refresh: runs the job now')).toBeTruthy()
    fireEvent.click(screen.getByText('Refresh'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('refresh', { jobs: ['sessions'] }))
  })

  it('names what Retry and Cancel do on a failed delivery, with no Dismiss', async () => {
    render(<GarageList causes={PAGE_CAUSES.filter(c => c.kind === 'delivery')} checks={[]} />)
    const text = screen.getByText('yours').parentElement?.textContent
    expect(text).toContain('auto')
    expect(text).toContain('Retry queues it again, Cancel ends it')

    expect(screen.queryByTitle('Dismiss')).toBeNull()
    fireEvent.click(screen.getByTitle('Queue delivery 1089 again'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('delivery-retry', { id: 1089 }))
  })

  it('sends Retry and Cancel of a failed delivery and of a failed subscription with the row id', async () => {
    const texts: Record<string, { verdict: string; retry: string }> = {
      delivery: { verdict: 'Retry queues it again, Cancel ends it', retry: 'Queue delivery 7 again' },
      subscription: { verdict: 'Retry reopens it, Cancel ends it', retry: 'Reopen subscription 7' },
    }
    for (const table of ['delivery', 'subscription']) {
      const row = cause({
        kind: table,
        what: table + ' 7 to keeper',
        group: 'fix',
        fix: { kind: 'row', name: table, id: 7 },
        verdict: { kind: 'user', source: 'rule', text: texts[table].verdict },
      })
      const { container, unmount } = render(<GarageList causes={[row]} checks={[]} />)

      expect(container.textContent).toContain(texts[table].verdict)
      expect(screen.queryByTitle('Dismiss')).toBeNull()
      fireEvent.click(screen.getByTitle(texts[table].retry))
      await waitFor(() => expect(runMock).toHaveBeenCalledWith(table + '-retry', { id: 7 }))
      fireEvent.click(screen.getByTitle('End ' + table + ' 7 for good'))
      await waitFor(() => expect(runMock).toHaveBeenCalledWith(table + '-cancel', { id: 7 }))
      unmount()
    }
  })

  it('draws Unpin for a broken pin, with no mechanic chat', async () => {
    const pin = cause({
      kind: 'pin',
      what: "Pin · patrol/feature/gone: can't load",
      group: 'fix',
      fix: { kind: 'unpin', id: 7 },
      verdict: {
        kind: 'user',
        source: 'rule',
        text: 'its target is gone; Unpin removes it',
        action: { kind: 'unpin', name: '7', does: 'removes the pin' },
      },
    })
    expect(garageAction(pin, [], [], [])).toEqual({ kind: 'unpin', id: 7 })

    render(<GarageList causes={[pin]} checks={[]} />)
    expect(screen.getAllByText('Unpin')).toHaveLength(1)
    expect(screen.queryByRole('button', { name: /Ask Gearnick/ })).toBeNull()
    expect(screen.queryByTitle('Dismiss')).toBeNull()

    fireEvent.click(screen.getByTitle('Unpin: removes the pin'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('unpin', { id: 7 }))
  })

  it('shows a verdict on every fixture row', () => {
    const { container } = render(<GarageList causes={PAGE_CAUSES} checks={[]} />)
    const words = [...container.querySelectorAll('.text-mute.break-words > .tone.font-medium')].map(w => w.textContent)
    expect(words).toEqual([
      'broken',
      'yours',
      'not a failure',
      'yours',
      'yours',
      'bug',
      'not a failure',
      'not a failure',
    ])
  })
})

describe('Garage', () => {
  it('is absent with nothing to show; the wide widget shows its empty text', () => {
    const b = testBoard()
    const { container } = render(<Garage b={b} />)
    expect(container.querySelector('#patrol-garage')).toBeNull()

    render(<GarageWidget b={b} />)
    expect(screen.getByText('Garage is empty.')).toBeTruthy()
  })

  it('counts the rows of the panel section', () => {
    const { container } = render(<Garage b={testBoard({ causes: [cause(), cause({ what: 'other' })] })} />)
    expect(container.querySelector('#patrol-garage')?.textContent).toContain('Garage')
    expect(container.querySelectorAll('details')).toHaveLength(0)
  })

  it('counts the senior group and +N without fine, every group in the tip', () => {
    const b = testBoard({
      causes: rows(),
      errors: [
        cause({
          kind: 'error',
          what: 'publish',
          group: 'pending',
          journal: 'p',
          mechanic: take({ delivery: 'queued' }),
        }),
      ],
    })
    const { container } = render(<Garage b={b} />)
    expect(container.querySelector('h2')?.textContent).toBe('Garage1 issue · +4')
    expect(container.querySelector('h2 .t-accent')?.textContent).toBe('1 issue')
    expect(container.querySelector('h2 [title*="fine"]')?.getAttribute('title')).toBe(
      '1 running · 2 new · 1 issue · 1 fix · 1 fine',
    )

    const only = render(
      <Garage b={testBoard({ causes: [cause({ group: 'fine' }), cause({ what: 'other', group: 'fine' })] })} />,
    )
    expect(only.container.querySelector('h2 .t-done')?.textContent).toBe('2 fine')
    expect(only.container.querySelector('h2')?.textContent).toBe('Garage2 fine')
  })

  it('shows six rows and the rest on Show more', () => {
    const late = cause({ kind: 'error', what: 'late' })
    const b = testBoard({ causes: Array.from({ length: 7 }, (_, i) => cause({ what: 'c' + i })), errors: [late] })
    const drawn = (c: HTMLElement) => c.querySelectorAll('[data-block="common"]').length
    const section = render(<Garage b={b} />)
    expect(drawn(section.container)).toBe(6)
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    expect(drawn(section.container)).toBe(8)
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    section.unmount()

    location.hash = '#/patrol#' + garageAnchor(late)
    const anchored = render(<Garage b={b} />)
    expect(drawn(anchored.container)).toBe(8)
    act(() => {
      location.hash = '#/patrol'
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    })
    expect(drawn(anchored.container)).toBe(8)
    anchored.unmount()

    expect(drawn(render(<GarageWidget b={b} />).container)).toBe(8)
  })

  it('puts a broken row first in a red group with its issue link', () => {
    const broken = cause({
      what: 'reload',
      id: 'b',
      group: 'broken',
      journal: 'b',
      verdict: { kind: 'broken', source: 'mechanic', issues: [812] },
      mechanic: done({ seq: 11, broken: true, outcome: { issues: [812] } }),
    })
    const { container } = render(<Garage b={testBoard({ causes: [...rows(), broken] })} />)
    expect(container.querySelector('h2')?.textContent).toBe('Garage1 broken · +4')
    expect(container.querySelector('h2 .t-fail')?.textContent).toBe('1 broken')
    expect(screen.getByText('broken').parentElement?.textContent).toBe('broken · issue #812 filed')
    expect(screen.getByText('#812').closest('a')?.getAttribute('href')).toBe('#/issues/issue/812')
    expect(screen.getByText('broken').className).toContain('t-fail')
    expect(screen.getAllByTitle('Mark seen')).toHaveLength(3)
  })

  it('draws no mechanic while it is idle', () => {
    const idle = rows().filter(c => c.what !== 'running')
    const b = testBoard({ causes: idle, errors: [cause({ kind: 'error', what: 'publish', journal: 'p' })] })
    for (const ui of [<Garage key="g" b={b} />, <GarageWidget key="w" b={b} />]) {
      const { container, unmount } = render(ui)
      expect(container.textContent).not.toContain('Mechanic')
      expect(container.querySelector('[data-testid="mechanic-scene"]')).toBeNull()
      unmount()
    }
  })

  it('fills the fix block of the one row the mechanic works on with its scene', () => {
    const started = Math.floor(Date.now() / 1000) - 120
    const run: MechanicRun = { id: 41, kind: 'message', started, errors: ['job:sessions', 'no-row'] }
    const working = cause({
      kind: 'error',
      feature: 'errors',
      what: 'job:sessions',
      group: 'pending',
      journal: 'job:sessions',
      fix: { kind: 'refresh', name: 'sessions' },
      mechanic: take({ delivery: 'delivered' }),
    })
    const other = cause({ what: 'other', feature: 'store', group: 'fix', fix: { kind: 'check', name: 'work-net' } })
    const b = testBoard({ causes: [other], errors: [working], mechanic_run: run, checks })
    const { container } = render(<Garage b={b} />)

    const scenes = container.querySelectorAll('[data-testid="mechanic-scene"]')
    expect(scenes).toHaveLength(1)
    const scene = scenes[0]
    expect(scene.closest('[data-block="fix"]')?.closest('.relative.flex')?.textContent).toContain('job:sessions')
    expect(scene.querySelector('svg')?.getAttribute('aria-label')).toBe('monkey busy')
    expect(scene.querySelector('svg')?.getAttribute('viewBox')).toBe('10 -4 44 44')
    const phases = [...scene.querySelectorAll('.mechanic-phase')].map(p => p.textContent ?? '')
    expect(phases.slice(0, 3)).toEqual(['studying', 'thinking', 'looking for a button'])
    expect(phases).toHaveLength(4)
    expect(INVESTIGATING).toContain(phases[3])
    expect(scene.textContent).toContain('2m')
    expect(scene.closest('[data-block="fix"]')?.querySelector('button')).toBeNull()
    expect(screen.queryByText('Refresh')).toBeNull()
    expect(screen.getAllByText('Run check')).toHaveLength(1)
    expect(container.querySelectorAll('[data-block="fix"]')).toHaveLength(2)
  })

  it('draws nothing for a run whose errors match no row', () => {
    const run: MechanicRun = { id: 3, kind: 'call', started: Math.floor(Date.now() / 1000), errors: ['nowhere'] }
    const { container } = render(<Garage b={testBoard({ causes: [cause({ group: 'fine' })], mechanic_run: run })} />)
    expect(container.querySelector('[data-testid="mechanic-scene"]')).toBeNull()
    expect(container.textContent).not.toContain('Mechanic')
  })

  it('titles a row FEATURE: what and links its feature', () => {
    const c = cause({
      feature: 'work-net',
      what: 'check work-net',
      why: 'timeout',
      fix: { kind: 'check', name: 'work-net' },
    })
    const { container } = render(<GarageList causes={[c]} checks={checks} />)
    expect(container.textContent).toContain('work-net: check work-net')
    expect(screen.getByTitle('Open feature work-net').getAttribute('href')).toBe('#/patrol/feature/work-net')
    const link = need(container.querySelector('[data-block="common"]')?.querySelector('a'))
    expect(link.textContent).toBe('')
    expect(link.getAttribute('aria-label')).toBe('Open feature work-net')
    expect(link.className).toContain('h-7')
  })

  it('lists twelve distinct investigation words', () => {
    expect(new Set(INVESTIGATING).size).toBe(12)
    expect(INVESTIGATING).not.toContain('fixing')
  })

  it('picks another word on each animation cycle', () => {
    const run: MechanicRun = { id: 42, kind: 'message', started: 1, errors: ['job:sessions'] }
    const working = cause({
      kind: 'error',
      what: 'job:sessions',
      group: 'pending',
      journal: 'job:sessions',
      fix: { kind: 'refresh', name: 'sessions' },
      mechanic: take({ delivery: 'delivered' }),
    })
    const { container } = render(<Garage b={testBoard({ errors: [working], mechanic_run: run, checks })} />)
    const phase = container.querySelector('.mechanic-phase-3')
    if (!phase) throw new Error('no fourth phase')
    for (let i = 0; i < 5; i++) {
      const before = phase.textContent ?? ''
      // jsdom has no AnimationEvent, so React listens to the prefixed name.
      fireEvent(phase, new Event('webkitAnimationIteration', { bubbles: true }))
      const after = phase.textContent ?? ''
      expect(INVESTIGATING).toContain(after)
      expect(after).not.toBe(before)
    }
  })

  it('fills the fix block only for a known fix', async () => {
    const list = [
      cause({ what: 'a', feature: 'work-net', group: 'fix', fix: { kind: 'check', name: 'work-net' } }),
      cause({ what: 'b', feature: 'store', group: 'fix', fix: { kind: 'panel', name: 'disk' } }),
      cause({ what: 'c', feature: 'jira', fix: { kind: 'refresh', name: 'jira' } }),
      cause({ what: 'd', feature: 'events', fix: { kind: 'none' } }),
    ]
    const { container } = render(<GarageList causes={list} checks={checks} b={testBoard({ features: [store] })} />)
    const fixes = [...container.querySelectorAll('[data-block="fix"]')].map(f => f.textContent)
    expect(fixes).toEqual(['Run check', 'Open disk', 'Refresh'])
    fireEvent.click(screen.getByText('Refresh'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('refresh', { jobs: ['jira'] }))
  })

  it('shows one Refresh when the rule offers the same job', () => {
    const job: Verdict = {
      kind: 'fine',
      source: 'rule',
      text: 'reruns by itself',
      action: { kind: 'refresh', name: 'sessions', does: 'runs the job now' },
    }
    render(
      <GarageList
        causes={[cause({ group: 'fine', fix: { kind: 'refresh', name: 'sessions' }, verdict: job })]}
        checks={[]}
      />,
    )
    expect(screen.getAllByText('Refresh')).toHaveLength(1)
    expect(screen.getByTitle('Refresh: runs the job now')).toBeTruthy()
  })

  it('has the common block on every row', () => {
    const list = rows().map(c => ({ ...c, feature: 'errors' }))
    const { container } = render(<GarageList causes={list} checks={checks} />)
    const blocks = container.querySelectorAll('[data-block="common"]')
    expect(blocks).toHaveLength(list.length)
    for (const block of blocks) {
      expect(block.querySelector('a')?.getAttribute('href')).toBe('#/patrol/feature/errors')
      expect(block.querySelector('button[aria-label^="Ask"], button[title]')).toBeTruthy()
    }
  })

  it('copies feature, what and why', () => {
    const writeText = vi.fn(async () => {})
    Object.assign(navigator, { clipboard: { writeText } })
    render(<GarageList causes={[cause({ feature: 'store', what: 'lanes', why: '6G of 5G' })]} checks={[]} />)
    fireEvent.click(screen.getByTitle('Copy the text'))
    expect(writeText).toHaveBeenCalledWith('store: lanes: 6G of 5G')
  })

  // Each test takes its own seqs: a fired command's key stays busy for a moment after unmount.
  const withEyeRows = (n: number) =>
    testBoard({
      causes: [
        ...rows(),
        cause({ what: 'first', id: 'v', group: 'fine', mechanic: done({ seq: n }) }),
        cause({ what: 'broke', id: 'x', group: 'broken', mechanic: done({ seq: n + 1 }) }),
        cause({ what: 'ended', group: 'pending', journal: 's', mechanic: done({ seq: n + 2 }) }),
        cause({ what: 'twin', group: 'pending', journal: 's', mechanic: done({ seq: n + 2 }) }),
        cause({ what: 'working', group: 'pending', mechanic: open({ seq: n + 3 }) }),
        cause({ what: 'yours', group: 'fix', mechanic: done({ seq: n + 4 }) }),
        cause({ what: 'untaken', id: 'w', group: 'fine' }),
      ],
      errors: [cause({ kind: 'error', what: 'publish', group: 'issue', mechanic: done({ seq: n + 5 }) })],
    })

  it('marks every row with an eye seen from the section header', async () => {
    render(<Garage b={withEyeRows(11)} />)
    fireEvent.click(screen.getByTitle('Mark all seen'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('cause-seen', { ids: [9, 7, 11, 12, 13, 16] }))
  })

  it('marks every row with an eye seen from the widget header', async () => {
    render(<GarageWidget b={withEyeRows(21)} />)
    fireEvent.click(screen.getByTitle('Mark all seen'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('cause-seen', { ids: [9, 7, 21, 22, 23, 26] }))
  })

  it('opens its page from the widget head, and not from the page itself', () => {
    const { unmount } = render(<GarageWidget b={testBoard({ causes: [cause()] })} />)
    expect(screen.getByLabelText('Open Garage').getAttribute('href')).toBe('#/patrol/garage')
    unmount()
    render(<GarageWidget b={testBoard({ causes: [cause()] })} mode="full" />)
    expect(screen.queryByLabelText('Open Garage')).toBeNull()
  })

  it('has no Mark all seen without a row with an eye', () => {
    const b = testBoard({ causes: [cause({ id: 'p1', group: 'fine' }), cause({ what: 'x', group: 'issue' })] })
    render(<Garage b={b} />)
    expect(screen.queryByTitle('Mark all seen')).toBeNull()
  })

  it('shows with only error rows', () => {
    const { container } = render(<Garage b={ERRORS_GARAGE_BOARD} />)
    expect(container.querySelector('#patrol-garage')).toBeTruthy()
    expect(container.textContent).toContain('no cause on the board')
    expect(container.querySelector('h2')?.textContent).toContain('1 new')
  })

  it('is absent with only a mechanic run', () => {
    const run: MechanicRun = { id: 3, kind: 'call', started: Math.floor(Date.now() / 1000) }
    const b = testBoard({ mechanic_run: run })
    const { container } = render(<Garage b={b} />)
    expect(container.querySelector('#patrol-garage')).toBeNull()
    render(<GarageWidget b={b} />)
    expect(screen.getByText('Garage is empty.')).toBeTruthy()
  })
})
