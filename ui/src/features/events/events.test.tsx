import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { director, PanelContext, setTeam } from '../../sdk'
import { DeskRecordRows, deskLevelOf, testBoard } from '../../sdk/testing'
import { EventsPage, refFilter } from './events'

import type { Board, Event } from '../../sdk'

const getJournal = vi.hoisted(() => vi.fn())
const getRecord = vi.hoisted(() => vi.fn())

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getJournal,
  getRecord,
}))

let board: Board | null = null
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  useBoard: () => board,
}))

const steward = [
  { id: 'd', title: 'D', what: '', members: [{ role: 'steward', kind: 'steward', title: 'S', what: '' }] },
]

beforeEach(() => {
  localStorage.clear()
  board = null
  getJournal.mockReset()
  getJournal.mockResolvedValue([])
})
afterEach(() => {
  cleanup()
  director.reset()
})

describe('refFilter', () => {
  it('parses items and task keys', () => {
    expect(refFilter('12')).toEqual({ item: 12 })
    expect(refFilter(' #12 ')).toEqual({ item: 12 })
    expect(refFilter('abc-1')).toEqual({ task: 'ABC-1' })
    expect(refFilter('')).toEqual({})
    expect(refFilter('  ')).toEqual({})
    expect(refFilter('#0')).toBeNull()
    expect(refFilter('abc')).toBeNull()
    expect(refFilter('12x')).toBeNull()
  })
})

describe('EventsPage', () => {
  it('heads the page Events over the All tab, the Agent menu and the Item or task field', async () => {
    render(
      <PanelContext.Provider value={false}>
        <EventsPage />
      </PanelContext.Provider>,
    )

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getByRole('heading', { name: 'Events' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'All0' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Agent' })).toBeTruthy()
    expect(screen.getByRole('textbox', { name: 'Item or task' })).toBeTruthy()
  })

  it('draws the panel bar without the Item or task field', async () => {
    render(
      <PanelContext.Provider value>
        <EventsPage />
      </PanelContext.Provider>,
    )

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(screen.getByRole('button', { name: 'All0' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Agent' }).textContent).toBe('')
    expect(screen.getByRole('button', { name: 'Chatter' }).textContent).toBe('')
    expect(screen.queryByRole('textbox', { name: 'Item or task' })).toBeNull()
  })

  it('shows the agent name beside the icon only once one is picked', async () => {
    setTeam(steward)
    render(<EventsPage />)

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls[0][0].get('agent')).toBeNull()
    const icons = (b: HTMLElement) => [!!b.querySelector('svg.lucide-paw-print'), !!b.querySelector('svg.lucide-bot')]
    expect(icons(screen.getByRole('button', { name: 'Agent' }))).toEqual([true, false])
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Agent' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitemradio', { name: /steward$/ }))

    await waitFor(() => expect(getJournal.mock.calls.at(-1)?.[0].get('agent')).toBe('steward'))
    const picked = screen.getByRole('button', { name: 'Agent: steward' })
    expect(picked.textContent).toBe('steward')
    expect(icons(picked)).toEqual([true, false])
  })

  it('toggles chatter from the icon button', async () => {
    render(<EventsPage />)

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls.at(-1)?.[0].get('chatter')).toBe('0')
    const toggle = screen.getByRole('button', { name: 'Chatter' })
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(getJournal.mock.calls.at(-1)?.[0].get('chatter')).toBeNull())
  })

  it('queries the journal by the picked agent and holds the item filter until Enter or blur on the wide page', async () => {
    setTeam(steward)
    localStorage.setItem('patrol:activity:events:agent', JSON.stringify('steward'))
    render(
      <PanelContext.Provider value={false}>
        <EventsPage />
      </PanelContext.Provider>,
    )

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls[0][0].get('agent')).toBe('steward')
    expect(screen.getByRole('button', { name: 'Agent: steward' })).toBeTruthy()

    const input = screen.getByLabelText('Item or task')
    const calls = getJournal.mock.calls.length
    fireEvent.change(input, { target: { value: '#12' } })
    expect(getJournal.mock.calls.length).toBe(calls)
    fireEvent.keyDown(input, { key: 'Enter' })
    await waitFor(() => expect(getJournal.mock.calls.at(-1)?.[0].get('item')).toBe('12'))
    expect(input.getAttribute('aria-invalid')).toBe('false')

    const before = getJournal.mock.calls.length
    fireEvent.change(input, { target: { value: 'nonsense' } })
    fireEvent.blur(input)
    expect(input.getAttribute('aria-invalid')).toBe('true')
    await waitFor(() => expect(getJournal.mock.calls.length).toBeGreaterThan(before))
    const q = getJournal.mock.calls.at(-1)?.[0]
    expect(q.get('item')).toBeNull()
    expect(q.get('task')).toBeNull()
  })

  it('lists the agents with nicks, narrows them by a feature name and filters the events by the pick', async () => {
    setTeam([
      {
        id: 'd',
        title: 'D',
        what: '',
        members: [
          { role: 'steward', kind: 'steward', nick: 'Stewnick', title: 'S', what: '', roles: ['leader'] },
          { role: 'coder', kind: 'coder', nick: 'Codenick', title: 'C', what: '', roles: ['step'] },
        ],
      },
    ])
    board = testBoard({ features: [{ name: 'issues', live: true, ready: true, lead: 'steward' }] })
    render(<EventsPage />)
    await waitFor(() => expect(getJournal).toHaveBeenCalled())

    fireEvent.pointerDown(screen.getByTitle('Agent'), { button: 0, ctrlKey: false })
    const search = await screen.findByLabelText('Search agents')
    await waitFor(() => expect(document.activeElement).toBe(search))
    expect(screen.getByText('Stewnick')).toBeTruthy()
    expect(screen.getByText('Codenick')).toBeTruthy()

    fireEvent.change(search, { target: { value: 'issue' } })
    expect(screen.queryByText('Codenick')).toBeNull()
    expect(document.activeElement).toBe(screen.getByLabelText('Search agents'))

    fireEvent.click(screen.getByText('Stewnick'))
    await waitFor(() => expect(getJournal.mock.calls.at(-1)?.[0].get('agent')).toBe('steward'))
    expect(localStorage.getItem('patrol:activity:events:agent')).toBe('"steward"')
    expect(screen.queryByLabelText('Search agents')).toBeNull()
  })

  it('reads an agent outside the roster as all', async () => {
    setTeam(steward)
    localStorage.setItem('patrol:activity:events:agent', JSON.stringify('gone'))
    render(<EventsPage />)

    await waitFor(() => expect(getJournal).toHaveBeenCalled())
    expect(getJournal.mock.calls[0][0].get('agent')).toBeNull()
    expect(screen.getByRole('button', { name: 'Agent' })).toBeTruthy()
  })

  it('shows the fixed events without the journal', () => {
    const events: Event[] = [{ seq: 1, at: 1_700_000_000, kind: 'step.started', actor: 'steward', text: 'fixed row' }]
    render(<EventsPage events={events} agent="" />)

    expect(screen.getByText(/fixed row/)).toBeTruthy()
    expect(getJournal).not.toHaveBeenCalled()
  })

  it('in Lookout opens the record route for an event anchor outside the journal', async () => {
    try {
      getRecord.mockRejectedValue(new Error('no such record'))
      location.hash = '#/patrol/feature/events/events#event-777'
      const events: Event[] = [{ seq: 1, at: 1_700_000_000, kind: 'step.started', actor: 'steward', text: 'fixed row' }]
      render(
        <PanelContext.Provider value>
          <EventsPage events={events} agent="" />
        </PanelContext.Provider>,
      )
      await waitFor(() => expect(location.hash).toBe('#/patrol/record/event/777'))
    } finally {
      location.hash = ''
    }
  })

  it('the desk list draws an MR record for its anchor and Esc closes it', async () => {
    const url = 'https://git.example/g/p/-/merge_requests/7'
    try {
      location.hash = '#/patrol/feature/events/events#mr-' + encodeURIComponent(url)
      getRecord.mockResolvedValue({ table: 'mr', id: url, owner: 'bus', fields: [], in: [] })
      const events: Event[] = [{ seq: 1, at: 1_700_000_000, kind: 'step.started', actor: 'steward', text: 'fixed row' }]
      render(
        <PanelContext.Provider value={false}>
          <DeskRecordRows.Provider value={{ set: () => {}, turn: () => {} }}>
            <EventsPage events={events} agent="" desk={{ wide: false }} />
          </DeskRecordRows.Provider>
        </PanelContext.Provider>,
      )
      expect(await screen.findByText(`mr ${url}`, {}, { timeout: 10_000 })).toBeTruthy()
      expect(getRecord).toHaveBeenCalledWith('mr', url, expect.anything())

      // The record has no row, so the focus lost on the way goes into it.
      expect(document.activeElement?.closest('[data-desk-body]')?.textContent).toContain(`mr ${url}`)
      deskLevelOf(document.activeElement)?.escape()

      await waitFor(() => expect(location.hash).toBe('#/patrol/feature/events/events'))
      expect(document.activeElement?.closest('[data-pick="event-1"]')).toBeTruthy()
    } finally {
      location.hash = ''
    }
  })

  it('at wide links an event line to #route#event-SEQ and shows the picked event record on the right', async () => {
    location.hash = '#/patrol/feature/events/events'
    getRecord.mockResolvedValue({
      table: 'event',
      id: '1',
      owner: 'events',
      fields: [{ name: 'kind', type: 'TEXT', value: 'step.started' }],
      in: [],
    })
    const events: Event[] = [{ seq: 1, at: 1_700_000_000, kind: 'step.started', actor: 'steward', text: 'fixed row' }]
    render(
      <PanelContext.Provider value={false}>
        <EventsPage events={events} agent="" />
      </PanelContext.Provider>,
    )
    const link = screen.getByRole('link', { name: /fixed row/ })
    expect(link.getAttribute('href')).toBe('#/patrol/feature/events/events#event-1')
    fireEvent.click(link)
    // A full parallel run outlasts the 1s default.
    expect(await screen.findByText('event 1', {}, { timeout: 10_000 })).toBeTruthy()
    expect(screen.getByText('↑↓ move · Esc clears')).toBeTruthy()
    expect(getRecord).toHaveBeenCalledWith('event', '1', expect.anything())
    location.hash = ''
  })
})
