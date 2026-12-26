import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, callOrder, href, PanelContext, recordHref, runTime, useRoute } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { CallsPage } from './calls'
import { callsRoute, parseCalls, printCalls } from './calls-query'

import type { CallsFilter } from './calls-query'
import type { CallPage, CallRow } from '../../sdk'

const getCalls = vi.hoisted(() => vi.fn())
const getRecord = vi.hoisted(() => vi.fn())

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getCalls,
  getRecord,
}))

const NOW = 1_700_000_000
const WINDOW = 2

const call = (c: Partial<CallRow> & { id: number }): CallRow => ({
  at: NOW - 60,
  session: 'item:7:coder:1',
  who: 'coder',
  tool: 'Bash',
  kind: 'git',
  target: 'lanes/i7',
  command: 'git status',
  status: 'ok',
  run_ms: 42,
  ...c,
})

const answer = (rows: CallRow[], more?: Partial<CallPage>): CallPage => ({
  entries: rows,
  total: rows.length,
  window: WINDOW,
  kinds: ['git', 'other'],
  statuses: ['ok', 'failed', 'denied'],
  ...more,
})

function Routed() {
  return <CallsPage query={useRoute()[4]} />
}

const draw = (panel = false) =>
  render(
    <BoardFixture value={testBoard()}>
      <PanelContext.Provider value={panel}>
        <Routed />
      </PanelContext.Provider>
    </BoardFixture>,
  )

const open = (f: CallsFilter, anchor = '') => {
  location.hash = href(...callsRoute(f)) + (anchor && '#' + anchor)
}

const row = (id: number) =>
  waitFor(() => {
    const el = document.getElementById('call-' + id)
    if (!el) throw new Error('no row ' + id)
    return el
  })

const FULL: CallsFilter = {
  session: 'item:7:coder:1',
  agent: 'coder',
  task: 'DEMO-1',
  item: 7,
  kind: 'git',
  target: 'a/b #1%23&c=d',
  status: 'ok',
  from: NOW - 3600,
  to: NOW,
}

beforeEach(() => {
  localStorage.clear()
  getCalls.mockReset()
  getCalls.mockResolvedValue(answer([call({ id: 1 })]))
  getRecord.mockReset()
  getRecord.mockResolvedValue({ table: 'call', id: '1', owner: 'store', fields: [], in: [] })
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
  open({})
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  location.hash = ''
})

describe('the filter in the address', () => {
  it('reads back what it prints', () => {
    expect(parseCalls(printCalls(FULL))).toEqual(FULL)
    expect(printCalls({})).toBe('')
    expect(callsRoute({})).toEqual(['patrol', 'feature', 'events', 'calls'])
  })

  it('drops an unknown key and a malformed value', () => {
    expect(parseCalls('nope=1&task=x&item=0&from=-1&to=1e3&kind=A&agent=a b&status=ok')).toEqual({ status: 'ok' })
    expect(parseCalls('session=a%0Ab&task=NOTASK-tidy-up')).toEqual({ task: 'NOTASK-tidy-up' })
  })
})

describe('runTime', () => {
  it('keeps two units at most', () => {
    expect([0, 999, 1400, 30_000, 59_999, 72_000, 7_500_000].map(runTime)).toEqual([
      '0ms',
      '999ms',
      '1.4s',
      '30s',
      '59.9s',
      '1m 12s',
      '2h 5m',
    ])
  })
})

describe('CallsPage in a desk', () => {
  const inDesk = (wide = false) => {
    const Desk = () => <CallsPage query={useRoute()[4]} desk={{ wide }} />
    return render(
      <BoardFixture value={testBoard()}>
        <PanelContext.Provider value={false}>
          <Desk />
        </PanelContext.Provider>
      </BoardFixture>,
    )
  }

  it('cuts neither the status nor the times of a row, whose command shows', async () => {
    getCalls.mockResolvedValue(answer([call({ id: 1, target: 'a/long/target', status: 'failed' })]))
    inDesk()
    const line = await row(1)
    const cut = [...line.querySelectorAll('.truncate')].map(x => x.textContent).join('|')
    expect(cut).toContain('git status')
    expect(cut).toContain('a/long/target')
    for (const text of ['failed', '42ms', line.querySelector('time')?.textContent ?? 'no age']) {
      expect(line.textContent).toContain(text)
      expect(cut).not.toContain(text)
    }
  })

  it('writes a filter to the address of Calls and reads by it', async () => {
    inDesk()
    await row(1)
    const field = screen.getByRole('textbox', { name: 'Session' })
    fireEvent.change(field, { target: { value: 'item:7:coder:1' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({ session: 'item:7:coder:1' }))))
    await waitFor(() => expect(getCalls.mock.calls.at(-1)?.[0]).toBe('session=item%3A7%3Acoder%3A1'))
  })
})

describe('CallsPage', () => {
  it('shows time, who, kind, target, command, status and run time of a call', async () => {
    getCalls.mockResolvedValue(
      answer([
        call({ id: 2 }),
        call({
          id: 1,
          tool: 'mcp__demo__get_issue',
          command: 'mcp__demo__get_issue key=DEMO-1',
          kind: '',
          target: '',
          status: 'unknown',
          run_ms: undefined,
        }),
      ]),
    )
    draw()
    const cells = async (id: number) => {
      const copy = (await row(id)).cloneNode(true)
      if (!(copy instanceof HTMLElement)) throw new Error('no row')
      copy.querySelectorAll('svg').forEach(s => s.remove())
      return [...copy.children].map(c => c.textContent)
    }
    expect(await cells(2)).toEqual(['1m', 'coder', 'git', 'lanes/i7', 'git status', 'ok', '42ms'])
    expect(await cells(1)).toEqual(['1m', 'coder', 'mcp', '—', 'get_issue key=DEMO-1', 'unknown', '—'])
  })

  it('opens a link with every filter as the same selection', async () => {
    open(FULL)
    draw()
    await row(1)
    expect(getCalls).toHaveBeenCalledWith(printCalls(FULL), '', expect.anything())
    expect(screen.getByRole('button', { name: /Agent:\s*coder/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /Kind:\s*git/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /Status:\s*ok/ })).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Time:\s*All/ })).toBeNull()
    expect(screen.getByLabelText<HTMLInputElement>('Task or issue').value).toBe('#7')
    expect(screen.getByLabelText<HTMLInputElement>('Session').value).toBe(FULL.session)
    expect(screen.getByLabelText<HTMLInputElement>('Target').value).toBe(FULL.target)
  })

  it('writes a picked filter into the address and Reset takes all out', async () => {
    draw()
    await row(1)
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull()

    fireEvent.pointerDown(screen.getByRole('button', { name: /Status:/ }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'denied' }))
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({ status: 'denied' }))))
    await waitFor(() => expect(getCalls).toHaveBeenLastCalledWith('status=denied', '', expect.anything()))

    const ref = screen.getByLabelText('Task or issue')
    fireEvent.change(ref, { target: { value: 'demo-1' } })
    fireEvent.keyDown(ref, { key: 'Enter' })
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({ status: 'denied', task: 'DEMO-1' }))))

    fireEvent.click(screen.getByRole('button', { name: 'Reset' }))
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({}))))
  })

  it('marks a reference it cannot read and leaves the address', async () => {
    draw()
    await row(1)
    const ref = screen.getByLabelText('Task or issue')
    fireEvent.change(ref, { target: { value: 'nope' } })
    fireEvent.blur(ref)
    expect(ref.getAttribute('aria-invalid')).toBe('true')
    expect(location.hash).toBe(href(...callsRoute({})))
  })

  it('sets the start of a time preset', async () => {
    draw()
    await row(1)
    fireEvent.pointerDown(screen.getByRole('button', { name: /Time:/ }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('button', { name: 'Last hour' }))
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({ from: NOW - 3600 }))))
    expect(await screen.findByRole('button', { name: /Time:\s*Last hour/ })).toBeTruthy()
  })

  it('works the Time menu from the keyboard', async () => {
    draw()
    await row(1)
    const press = (key: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key })
    const focused = (el: HTMLElement) => waitFor(() => expect(document.activeElement).toBe(el))
    const trigger = screen.getByRole('button', { name: /Time:/ })
    trigger.focus()
    press('Enter')
    await focused(await screen.findByRole('button', { name: 'All' }))
    for (const name of ['Last hour', 'Last 24h', 'Last 7d']) {
      press('ArrowDown')
      expect(document.activeElement).toBe(screen.getByRole('button', { name }))
    }
    press('ArrowDown')
    expect(document.activeElement).toBe(screen.getByLabelText('From'))
    expect(press('Tab')).toBe(true)
    press('ArrowDown')
    expect(document.activeElement).toBe(screen.getByLabelText('To'))
    press('ArrowDown')
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Apply' }))

    const hour = screen.getByRole('button', { name: 'Last hour' })
    hour.focus()
    expect(press('Enter')).toBe(true)
    fireEvent.click(hour)
    await waitFor(() => expect(location.hash).toBe(href(...callsRoute({ from: NOW - 3600 }))))
  })

  it('holds the whole time range in the tip of its button', async () => {
    open({ from: NOW - 3600, to: NOW })
    draw()
    await row(1)
    const button = screen.getByRole('button', { name: /Time:/ })
    expect(button.title).toMatch(/\d\d:\d\d – \d\d-\d\d \d\d:\d\d$/)
  })

  it('opens the record of a clicked call: beside the list in Bridge, its page in Lookout', async () => {
    open({ kind: 'git' })
    const { unmount } = draw()
    const at = href(...callsRoute({ kind: 'git' })) + '#call-1'
    expect((await row(1)).getAttribute('href')).toBe(at)
    act(() => {
      location.hash = at
    })
    await waitFor(() => expect(getRecord).toHaveBeenCalledWith('call', '1', expect.anything()))
    expect(await screen.findByText('call 1')).toBeTruthy()
    expect(getCalls.mock.calls.every(([query]) => query === 'kind=git')).toBe(true)
    unmount()

    open({})
    draw(true)
    expect((await row(1)).getAttribute('href')).toBe(recordHref('call', 1))
  })

  it('opens a call with a query as its db_query record', async () => {
    getCalls.mockResolvedValue(answer([call({ id: 1, query: 21 })]))
    const rowOf = () =>
      waitFor(() => {
        const el = document.getElementById('call-1-query-21')
        if (!el) throw new Error('no row')
        return el
      })
    const { unmount } = draw()
    const at = href(...callsRoute({})) + '#call-1-query-21'
    expect((await rowOf()).getAttribute('href')).toBe(at)
    act(() => {
      location.hash = at
    })
    await waitFor(() => expect(getRecord).toHaveBeenCalledWith('db_query', '21', expect.anything()))
    unmount()

    open({})
    draw(true)
    expect((await rowOf()).getAttribute('href')).toBe(recordHref('db_query', 21))
  })

  it('reads the next portion below the last row on Show more', async () => {
    const all = [4, 3, 2, 1].map(id => call({ id }))
    getCalls.mockImplementation((_q: string, before: string) => {
      const from = before ? all.findIndex(c => callOrder.cursor(c) === before) + 1 : 0
      return Promise.resolve(answer(all.slice(from, from + WINDOW), { total: all.length }))
    })
    draw()
    await row(3)
    expect(document.getElementById('call-2')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
    await row(1)
    expect(getCalls).toHaveBeenCalledWith('', callOrder.cursor(all[1]), expect.anything())
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull()
  })

  it('names kind and target of a call without its command', async () => {
    getCalls.mockResolvedValue(answer([call({ id: 1, command: '' })], { bare: true }))
    draw(true)
    expect(within(await row(1)).getByText('git · lanes/i7')).toBeTruthy()
  })

  it('says when no call matches', async () => {
    getCalls.mockResolvedValue(answer([]))
    draw()
    expect(await screen.findByText('No call matches.')).toBeTruthy()
  })
})
