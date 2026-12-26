import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from 'vitest'

import { BoardFixture, dropLocks } from '../../sdk'
import { KIT_CONFIG, testBoard } from '../../sdk/testing'
import { anchorKey, ConfigBody, ConfigPage } from './config'

import type { CommandRow, ConfigRow, ConfigView } from '../../sdk'

const api = vi.hoisted((): { view?: unknown; run: Mock } => ({ run: vi.fn(async () => true) }))
const board = vi.hoisted(() => ({ change: (_: unknown) => {} }))

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getConfig: async () => api.view,
  run: api.run,
}))
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  watchBoard: (l: (b: unknown) => void) => {
    board.change = l
    return () => {}
  },
}))

beforeEach(() => {
  api.view = KIT_CONFIG
  api.run.mockClear()
})
afterEach(() => {
  cleanup()
  dropLocks('config:')
})

describe('ConfigEdit', () => {
  const PARALLEL: ConfigRow = { key: 'parallel', value: '4', set: true, builtin: '3', edit: 'int', doc: 'how many run' }
  const file = (hash: string, row: Partial<ConfigRow> = {}): ConfigView => ({
    ...KIT_CONFIG,
    hash,
    sections: [
      {
        name: 'issues',
        rows: [
          { ...PARALLEL, ...row },
          { key: 'issue_keep', value: '7d', set: false },
        ],
      },
    ],
  })
  const page = (commands: CommandRow[] = []) => (
    <BoardFixture.Provider value={testBoard({ commands })}>
      <ConfigPage />
    </BoardFixture.Provider>
  )
  const open = async () => {
    localStorage.clear()
    api.view = file('h1')
    const drawn = render(page())
    fireEvent.click(await screen.findByRole('button', { name: /issues/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Edit parallel' }))
    return drawn
  }
  const field = () => screen.getByLabelText<HTMLInputElement>('New value of issues.parallel')
  const save = () => screen.getByRole('button', { name: /^Save/ })

  it('saves a live key against the file it read and shows the new value once the file has it', async () => {
    await open()
    expect(screen.queryByRole('button', { name: 'Edit issue_keep' })).toBeNull()
    expect(save().getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(field(), { target: { value: '04' } })
    expect(save().getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(field(), { target: { value: '06' } })
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1', value: '6' }]])
    await act(async () => board.change(testBoard()))
    expect(field().readOnly).toBe(true)
    api.view = file('h2', { value: '6' })
    await act(async () => board.change(testBoard()))
    expect(field().readOnly).toBe(false)
    expect(document.querySelector('[data-config-edit]')?.textContent).toContain('now 6,')
  })

  it('goes back to the default without a value and has no way back from there', async () => {
    await open()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Back to default' })))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1' }]])
    api.view = file('h2', { value: '3', set: false, builtin: undefined })
    await act(async () => board.change(testBoard()))
    expect(field().value).toBe('3')
    expect(screen.queryByRole('button', { name: 'Back to default' })).toBeNull()
  })

  it('shows why patrol refused and the value the file holds now', async () => {
    const { rerender } = await open()
    fireEvent.change(field(), { target: { value: '6' } })
    await act(async () => fireEvent.click(save()))
    api.view = file('h2', { value: '5' })
    const failed: CommandRow = {
      cmd: 'config-set',
      target: 'issues.parallel',
      state: 'failed',
      ts: 7,
      error: 'moved, write by hand under issues: `parallel: 6`',
    }
    await act(async () => rerender(page([failed])))
    expect(screen.getByRole('alert').textContent).toBe('moved, write by hand under issues: parallel: 6')
    expect(screen.getByRole('alert').querySelector('code')?.textContent).toBe('parallel: 6')
    expect(field().value).toBe('5')
    fireEvent.change(field(), { target: { value: '6' } })
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'issues.parallel', sha256: 'h2', value: '6' }])
  })
})

describe('ConfigPage', () => {
  it('lists routes and folded groups with their set counts', async () => {
    localStorage.clear()
    render(<ConfigPage />)
    await waitFor(() => screen.getByText('Profiles by session'))
    expect(screen.getByRole('heading', { name: 'Config' })).toBeTruthy()
    expect(screen.getByText('default')).toBeTruthy()
    const meta = screen.getByRole('heading', { name: 'Config' }).parentElement?.parentElement?.nextElementSibling
    expect([...(meta?.children ?? [])].map(c => c.textContent)).toEqual(['1 set'])
    expect(screen.queryByText('contexts.stage')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /kube/ }))
    expect(screen.getByText('contexts.stage')).toBeTruthy()
    expect(screen.getByText('1 set · 2')).toBeTruthy()
  })

  it('shows only the set rows in set mode and keeps the choice across a remount', async () => {
    localStorage.clear()
    const view = render(<ConfigPage />)
    await waitFor(() => screen.getByText('Profiles by session'))
    fireEvent.click(screen.getByRole('button', { name: /kube/ }))
    expect(screen.getByText('timeout')).toBeTruthy()
    expect(screen.getByText('network')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Set in the file' }))
    expect(screen.getByText('contexts.stage')).toBeTruthy()
    expect(screen.queryByText('timeout')).toBeNull()
    expect(screen.queryByText('network')).toBeNull()
    expect(screen.queryByText('Profiles by session')).toBeNull()
    expect(screen.getByText('/w/patrol/config.yml')).toBeTruthy()
    expect(screen.getByText('1 set · 2')).toBeTruthy()

    view.unmount()
    render(<ConfigPage />)
    await waitFor(() => screen.getByText('/w/patrol/config.yml'))
    expect(screen.queryByText('network')).toBeNull()
    expect(screen.queryByText('Profiles by session')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'All values' }))
    expect(screen.getByText('Profiles by session')).toBeTruthy()
    expect(screen.getByText('network')).toBeTruthy()
  })

  it('opens the group of an anchored row and gives the row its id', () => {
    const view = {
      ...KIT_CONFIG,
      sections: [
        { name: 'kube', rows: [{ key: 'timeout', value: '5s', set: false }] },
        {
          name: 'tuning',
          rows: [
            { key: 'issue_keep', value: '10', set: true },
            { key: 'disk_classes[0]', value: 'a', set: false },
            { key: 'disk_classes[1]', value: 'b', set: false },
          ],
        },
      ],
    }
    localStorage.clear()
    location.hash = '#/patrol/feature/app/config#config-tuning-issue_keep'
    const first = render(<ConfigBody view={view} />)
    expect(screen.getByText('issue_keep')).toBeTruthy()
    expect(screen.queryByText('timeout')).toBeNull()
    expect(first.container.querySelector('#config-tuning-issue_keep')?.textContent).toContain('issue_keep')
    first.unmount()

    location.hash = '#/patrol/feature/app/config#config-tuning-disk_classes'
    const second = render(<ConfigBody view={view} />)
    expect(second.container.querySelector('#config-tuning-disk_classes')?.textContent).toContain('disk_classes[0]')
    expect(second.container.querySelector('#config-tuning-disk_classes-1-')?.textContent).toContain('disk_classes[1]')
    second.unmount()
    location.hash = ''
  })

  it.each([
    ['config-jira-timeout', undefined],
    ['config-gone-timeout', undefined],
    ['config-gitlab-hosts', 'hosts[1]'],
  ])('opens for %s in set mode only a set key the anchor names', (anchor, want) => {
    const view = {
      ...KIT_CONFIG,
      sections: [
        { name: 'jira', rows: [{ key: 'timeout', value: '5s', set: false }] },
        {
          name: 'gitlab',
          rows: [
            { key: 'timeout', value: '9s', set: true },
            { key: 'hosts[0]', value: 'a', set: false },
            { key: 'hosts[1]', value: 'b', set: true },
          ],
        },
      ],
    }
    location.hash = '#/patrol/feature/app/config#' + anchor
    const { container } = render(<ConfigBody view={view} mode="set" />)
    const row = container.querySelector('#' + anchor)
    expect(screen.getByRole('button', { name: /gitlab/ }).getAttribute('aria-expanded')).toBe(String(!!want))
    if (want) expect(row?.textContent).toContain(want)
    else expect(row).toBeNull()
    location.hash = ''
  })

  it.each([
    ['config-kube-timeout', { section: 'kube', key: 'timeout' }],
    ['config-kube-hosts', { section: 'kube', key: 'hosts[0]' }],
    ['config-work-net-timeout', { section: 'work-net', key: 'timeout' }],
    ['config-work-net-gone', { section: 'work-net' }],
    ['config-tuning-issue_keep', { section: 'issues', key: 'issue_keep' }],
    ['config-tuning-timeout', undefined],
    ['config-tuning-gone', undefined],
    ['mr-7', undefined],
    ['', undefined],
  ])('reads the anchor %j', (anchor, want) => {
    const section = (name: string, ...keys: string[]) => ({
      name,
      rows: keys.map(key => ({ key, value: '', set: false })),
    })
    const sections = [
      section('work', 'keep'),
      section('work-net', 'timeout'),
      section('kube', 'timeout', 'hosts[0]', 'hosts[1]'),
      section('issues', 'issue_keep', 'keep'),
    ]
    expect(anchorKey(sections, anchor)).toEqual(want)
  })

  it('shows the doc of a row under its key and nothing for a row without one', () => {
    const view = {
      ...KIT_CONFIG,
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'timeout', value: '5s', set: false, doc: 'how long one request may take' },
            { key: 'network', value: 'x', set: false },
          ],
        },
      ],
    }
    localStorage.clear()
    const { container } = render(<ConfigBody view={view} opened />)
    const doc = screen.getByText('how long one request may take')
    expect(doc.getAttribute('title')).toBe('how long one request may take')
    expect(doc.className).toContain('truncate')
    expect(screen.getByText('timeout').contains(doc)).toBe(false)
    expect(container.querySelectorAll('[data-doc]')).toHaveLength(1)
  })

  it('marks a set key equal to its default', () => {
    const view = {
      ...KIT_CONFIG,
      routes: [],
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'timeout', value: '5s', set: true, default: true },
            { key: 'network', value: 'x', set: true },
          ],
        },
      ],
    }
    localStorage.clear()
    render(<ConfigBody view={view} opened />)
    expect(screen.getAllByText('default')).toHaveLength(1)
    expect(screen.getByText('timeout').parentElement?.textContent).toContain('default')
    expect(screen.getByText('network').parentElement?.textContent).not.toContain('default')
  })

  it('shows the built-in value under a set row that differs', () => {
    const view = {
      ...KIT_CONFIG,
      routes: [],
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'retries', value: '5', set: true, builtin: '3' },
            { key: 'timeout', value: '5s', set: true },
          ],
        },
      ],
    }
    localStorage.clear()
    const { container } = render(<ConfigBody view={view} opened />)
    const b = container.querySelectorAll('[data-builtin]')
    expect(b).toHaveLength(1)
    expect(b[0].textContent).toBe('built-in: 3')
  })

  it('says nothing is set when no row is set', () => {
    const view = { ...KIT_CONFIG, sections: [{ name: 'network', rows: [{ key: 'hosts', value: '[]', set: false }] }] }
    render(<ConfigBody view={view} mode="set" />)
    expect(screen.getByText('Nothing is set in the file.')).toBeTruthy()
    expect(screen.queryByText('network')).toBeNull()
  })
})
