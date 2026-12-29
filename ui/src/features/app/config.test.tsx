import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from 'vitest'

import { BoardFixture, dropLocks } from '../../sdk'
import { KIT_CONFIG, testBoard } from '../../sdk/testing'
import { anchorKey, ConfigEdit, useConfig, useConfigFlip } from './config'

import type { Board, CommandRow, ConfigRow, ConfigView } from '../../sdk'

const api = vi.hoisted((): { view?: unknown; read: Mock; run: Mock } => ({
  read: vi.fn(async () => api.view),
  run: vi.fn(async () => true),
}))
const board = vi.hoisted(() => ({ change: (_: unknown) => {} }))

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getConfig: api.read,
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
  api.read.mockClear()
  api.run.mockClear()
})
afterEach(() => {
  cleanup()
  dropLocks('config:')
})

// A row at its default, but for what `over` says.
const cfg = (key: string, value: string, over: Partial<ConfigRow> = {}): ConfigRow => ({
  key,
  value,
  set: false,
  builtin: value,
  store: 'config.yml',
  ...over,
})

function Flip(props: Parameters<typeof useConfigFlip>[0]) {
  const { flip, back, refusal } = useConfigFlip(props)
  return (
    <>
      {flip}
      {back}
      {refusal}
    </>
  )
}

function FirstKey() {
  const { view, reload } = useConfig()
  if (!view?.hash) return null
  const [{ name, rows }] = view.sections
  const Edit = rows[0].edit === 'bool' ? Flip : ConfigEdit
  return <Edit section={name} row={rows[0]} hash={view.hash} reload={reload} />
}

const page = (over: Partial<Board> = {}) => (
  <BoardFixture.Provider value={testBoard(over)}>
    <FirstKey />
  </BoardFixture.Provider>
)

const field = () => screen.getByLabelText<HTMLInputElement>('New value of issues.parallel')
const save = () => screen.getByRole('button', { name: /^Save/ })
const back = () => screen.getByRole('button', { name: /^Back to default/ })

describe('ConfigEdit', () => {
  const PARALLEL = cfg('parallel', '4', { set: true, builtin: '3', edit: 'int', doc: 'how many run' })
  const file = (hash: string, row: Partial<ConfigRow> = {}): ConfigView => ({
    ...KIT_CONFIG,
    hash,
    sections: [{ name: 'issues', rows: [{ ...PARALLEL, ...row }] }],
  })
  const open = async () => {
    api.view = file('h1')
    const drawn = render(page())
    await screen.findByRole('button', { name: /^Save/ })
    return drawn
  }

  it('saves a live key against the file it read and shows the new value once the file has it', async () => {
    await open()
    expect(save().getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(field(), { target: { value: '04' } })
    expect(save().getAttribute('aria-disabled')).toBe('true')
    fireEvent.change(field(), { target: { value: '06' } })
    expect(field().closest('[data-config-edit]')?.hasAttribute('data-unsent')).toBe(true)
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1', value: '6' }]])
    await act(async () => board.change(testBoard()))
    expect(field().readOnly).toBe(true)
    api.view = file('h2', { value: '6' })
    await act(async () => board.change(testBoard()))
    expect(field().readOnly).toBe(false)
    expect(field().value).toBe('6')
  })

  it('takes 0 for a key that declares what it means', async () => {
    api.view = file('h1', { zero: 'off' })
    render(page())
    await screen.findByRole('button', { name: /^Save/ })
    expect(field().min).toBe('0')
    expect(screen.getByText('0 = off')).toBeTruthy()
    fireEvent.change(field(), { target: { value: '0' } })
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1', value: '0' }]])
  })

  const type = (value: string) => fireEvent.change(field(), { target: { value } })
  const inert = () => save().getAttribute('aria-disabled') === 'true'
  const span = async (value: string, zero?: string) => {
    api.view = file('h1', { value, zero, edit: 'duration' })
    render(page())
    await screen.findByRole('button', { name: /^Save/ })
  }

  it('takes 0 of a duration that declares what it means', async () => {
    await span('5m', 'one query')
    type('0')
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1', value: '0s' }]])
    cleanup()
    dropLocks('config:')
    await span('0s', 'one query')
    for (const zero of ['0', '0s', '0m']) {
      type(zero)
      expect(inert(), zero).toBe(true)
    }
  })

  it('knows a duration of the same length for no change', async () => {
    await span('1h')
    for (const [typed, same] of [
      ['60m', true],
      ['0.5h30m', true],
      ['61m', false],
      ['1 h', false],
    ] as const) {
      type(typed)
      expect(inert(), typed).toBe(same)
    }
  })

  it('flips a yes/no key by its switch', async () => {
    api.view = file('h1', { value: 'true', edit: 'bool' })
    render(page())
    const flip = await screen.findByRole('switch')
    await act(async () => fireEvent.click(flip))
    const sent = ['config-set', { key: 'issues.parallel', sha256: 'h1', value: 'false' }]
    expect(api.run.mock.calls).toEqual([sent])
    expect(flip.getAttribute('aria-busy')).toBe('true')
    expect(flip.getAttribute('aria-checked')).toBe('false')
    await act(async () => fireEvent.click(flip))
    expect(api.run).toHaveBeenCalledTimes(1)
    api.view = file('h2', { value: 'false', edit: 'bool' })
    await act(async () => board.change(testBoard()))
    expect(flip.getAttribute('aria-busy')).toBeNull()
    await act(async () => fireEvent.click(back()))
    expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'issues.parallel', sha256: 'h2' }])
    api.view = file('h3', { value: 'true', edit: 'bool', set: false })
    await act(async () => board.change(testBoard()))
    expect(screen.queryByRole('button', { name: /^Back to default/ })).toBeNull()
  })

  it('goes back to the default without a value and has no way back from there', async () => {
    await open()
    await act(async () => fireEvent.click(back()))
    expect(api.run.mock.calls).toEqual([['config-set', { key: 'issues.parallel', sha256: 'h1' }]])
    api.view = file('h2', { value: '3', set: false })
    await act(async () => board.change(testBoard()))
    expect(field().value).toBe('3')
    expect(back().getAttribute('aria-disabled')).toBe('true')
    await act(async () => fireEvent.click(back()))
    expect(api.run).toHaveBeenCalledTimes(1)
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
    await act(async () => rerender(page({ commands: [failed] })))
    expect(screen.getByRole('alert').textContent).toBe('moved, write by hand under issues: parallel: 6')
    expect(screen.getByRole('alert').querySelector('code')?.textContent).toBe('parallel: 6')
    expect(field().value).toBe('5')
    fireEvent.change(field(), { target: { value: '6' } })
    await act(async () => fireEvent.click(save()))
    expect(api.run.mock.calls.at(-1)).toEqual(['config-set', { key: 'issues.parallel', sha256: 'h2', value: '6' }])
  })
})

describe('useConfig', () => {
  const intake = (state: CommandRow['state'], ts: number) => ({ cmd: 'intake', target: 'steward', state, ts })
  const pins = (place: 'top' | 'bottom'): Partial<Board> => ({ pins: { items: [], place, fold: 'folds' } })

  it.each<[string, Partial<Board>, Partial<Board>, number]>([
    ['a key waits', {}, { config_pending: ['issues.keep'] }, 2],
    ['a switch moved', pins('top'), pins('bottom'), 2],
    ['a switch command ended', { commands: [intake('running', 5)] }, { commands: [intake('done', 6)] }, 2],
    ['a switch command runs', {}, { commands: [intake('running', 5)] }, 1],
    ['another command ended', {}, { commands: [{ cmd: 'refresh', target: 'jira', state: 'done', ts: 5 }] }, 1],
  ])('reads the config again only when it went stale: %s', async (_, before, after, reads) => {
    const { rerender } = render(page(before))
    await screen.findByRole('button', { name: /^Save/ })
    expect(api.read).toHaveBeenCalledTimes(1)
    await act(async () => rerender(page(after)))
    expect(api.read).toHaveBeenCalledTimes(reads)
  })
})

describe('anchorKey', () => {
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
    const section = (name: string, ...keys: string[]) => ({ name, rows: keys.map(key => cfg(key, '')) })
    const sections = [
      section('work', 'keep'),
      section('work-net', 'timeout'),
      section('kube', 'timeout', 'hosts[0]', 'hosts[1]'),
      section('issues', 'issue_keep', 'keep'),
    ]
    expect(anchorKey(sections, anchor)).toEqual(want)
  })
})
