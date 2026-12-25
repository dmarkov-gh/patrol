import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Epics, OpenEpics } from './epics'
import { JiraCard } from './tasks'
import { BoardFixture, PanelContext } from '../../sdk'
import { testBoard } from '../../sdk/testing'

import type { EpicChildRow } from './epics'
import type { TaskRow } from '../../sdk'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const child = (key: string, more: Partial<EpicChildRow> = {}): EpicChildRow => ({
  key,
  summary: 'Task ' + key,
  status: 'To Do',
  assignee: '',
  url: 'https://jira/browse/' + key,
  blocked_by: [],
  ...more,
})

const epic: TaskRow = {
  key: 'E-1',
  summary: 'Move the core',
  status: 'In Progress',
  line: 'idle',
  tone: 'idle',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  epic: {
    done: 1,
    total: 4,
    children: [
      child('K-1', { status: 'In Progress', assignee: 'Me', mine: true, working: true, card: true }),
      child('K-2', { assignee: 'Ann' }),
      child('K-3', { blocked_by: ['K-1'] }),
      child('K-4', { status: 'Released', done: true }),
    ],
  },
}

const free = { key: 'E-9', summary: 'Free epic', status: 'To Do', can: { start: true } }

describe('OpenEpics', () => {
  it('unfolds from its count and starts the epic on the second click', async () => {
    const sent = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('{}')))
    vi.stubGlobal('fetch', sent)
    render(<OpenEpics rows={[free]} />)
    expect(screen.queryByText('Free epic')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: /Epics not taken\s*1/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Take into work' }))
    expect(screen.getByText(/approve the design/)).toBeTruthy()
    expect(sent).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: /^Confirm/ }))
    await vi.waitFor(() => expect(sent).toHaveBeenCalled())
    const [url, init] = sent.mock.calls[0]
    expect(url).toBe('/patrol/start')
    expect(init?.body instanceof URLSearchParams && init.body.get('args')).toBe('{"task":"E-9"}')
  })

  it('says why a blocked epic cannot be taken', () => {
    const why = 'its research chat is open'
    render(<OpenEpics rows={[{ ...free, why, can: {} }]} />)
    fireEvent.click(screen.getByRole('button', { name: /Epics not taken/ }))
    expect(screen.getByRole('button', { name: /^Take into work/ }).textContent).toBe(`Take into work (${why})`)
    expect(screen.getByText(why, { selector: 'p' })).toBeTruthy()
  })

  it('draws the Jira block with no led epic', () => {
    render(
      <BoardFixture value={testBoard({ open_epics: [free] })}>
        <JiraCard />
      </BoardFixture>,
    )
    expect(screen.getByRole('button', { name: /Epics not taken/ })).toBeTruthy()
  })
})

describe('Epics', () => {
  it('folds an epic to one line with its progress and opens its tasks on click', () => {
    render(<Epics rows={[epic]} />)
    expect(screen.getByText('1/4')).toBeTruthy()
    expect(screen.queryByText('Task K-1')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'E-1: its tasks' }))
    const blocked = screen.getByText('Task K-3').closest('li')
    expect(blocked && within(blocked).getByRole('link', { name: 'K-1' }).getAttribute('href')).toContain('K-1')
    expect(blocked && within(blocked).getByText('nobody')).toBeTruthy()
    expect(screen.getByText('Task K-1').closest('li')?.textContent).toContain('you')
    expect(screen.getByText('Ann')).toBeTruthy()

    expect(screen.queryByText('Task K-4')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Done 1/ }))
    expect(screen.getByText('Task K-4')).toBeTruthy()

    expect(screen.getAllByRole('button').map(b => b.getAttribute('aria-label') ?? b.textContent)).toEqual([
      'E-1: its tasks',
      'Done 1',
    ])
  })

  it('lays a child out as one line of columns at wide', () => {
    render(
      <PanelContext.Provider value={false}>
        <Epics rows={[epic]} />
      </PanelContext.Provider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'E-1: its tasks' }))
    const line = screen.getByText('Task K-3').closest('li')
    expect(line && [...line.children].map(c => c.textContent)).toEqual([
      '',
      'K-3 ↗',
      'Task K-3',
      'blocked by K-1',
      'To Do',
      'nobody',
    ])
  })

  it('marks an epic whose tasks are all done for release', () => {
    const all: TaskRow = {
      ...epic,
      key: 'E-2',
      can: { release: true },
      epic: { done: 1, total: 1, children: [child('K-9', { done: true })] },
    }
    render(<Epics rows={[epic, all]} />)
    const lines = screen.getAllByRole('link', { name: /^E-/ }).map(a => a.textContent)
    expect(lines).toEqual(['E-2', 'E-1'])
    // In the panel the button alone says it.
    expect(screen.queryByText('release')).toBeNull()
    expect(screen.getByRole('button', { name: /Release/ })).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Purge/ })).toBeNull()
  })

  it('offers Purge only when allowed and reads a held release', () => {
    const done = { done: 1, total: 1, children: [child('K-9', { done: true })] }
    render(
      <Epics
        rows={[
          { ...epic, key: 'E-2', hold: ['Next item #1'], epic: done },
          { ...epic, key: 'E-3', can: { purge: true } },
        ]}
      />,
    )
    expect(screen.getByText('release held').closest('[title]')?.getAttribute('title')).toBe('Next item #1')
    expect(screen.getAllByRole('button', { name: /Purge/ })).toHaveLength(1)
    expect(screen.queryByRole('button', { name: /Release/ })).toBeNull()
  })

  it('keeps a line that waits on the user over release held', () => {
    const done = { done: 1, total: 1, children: [child('K-9', { done: true })] }
    render(<Epics rows={[{ ...epic, hold: ['x'], tone: 'you', line: 'asks you', epic: done }]} />)
    expect(screen.getByText('asks you')).toBeTruthy()
    expect(screen.queryByText('release held')).toBeNull()
  })
})
