import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, PanelContext } from '../../sdk'
import { ProposalActions } from './proposals'
import { SettingCard } from './setting-proposal'

import type { Board, Proposal } from '../../sdk'

const startMock = vi.hoisted(() => vi.fn())
const phoneMock = vi.hoisted(() => vi.fn<(cmd: string) => string | undefined>())
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  startUpdate: startMock,
}))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  phoneWhy: phoneMock,
}))

type Changes = NonNullable<Proposal['changes']>
type Row = Changes['rows'][number]

const row = (over: Partial<Row> = {}): Row => ({
  feature: 'issues',
  key: 'parallel',
  was: '2',
  value: '3',
  set: true,
  builtin: '4',
  doc: 'the shared slots',
  store: 'config.yml',
  ...over,
})

const prop = (changes: Partial<Changes>, over: Partial<Proposal> = {}): Proposal => ({
  id: 7,
  owner: 'issue:3',
  author: 'item:3:coder:1',
  target: 'file',
  path: '/w/patrol/config.yml',
  why: 'slots',
  state: 'open',
  at: 1,
  current: 'c',
  patch: 'diff --git a/config.yml b/config.yml\n@@ -1 +1 @@\n-  parallel: 2\n+  parallel: 3\n',
  changes: { rows: [], ...changes },
  ...over,
})

const text = () => document.body.textContent
const pick = (name: string) => fireEvent.click(screen.getByRole('radio', { name }))

beforeEach(() => {
  startMock.mockClear()
  phoneMock.mockReset()
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('SettingCard', () => {
  it('shows a changed key as a Settings row and the file behind the switch', () => {
    render(<SettingCard p={prop({ rows: [row({ new: true })] })} />)
    for (const part of ['issues.parallel', 'the shared slots', 'default: 4', 'after reload', 'new']) {
      expect(text()).toContain(part)
    }
    expect(text()).toMatch(/2 → .*3/)
    expect(text()).not.toContain('parallel: 3')
    pick('file')
    expect(text()).toContain('parallel: 3')
    expect(text()).not.toContain('the shared slots')
    pick('rows')
    expect(text()).toContain('the shared slots')
  })

  it('draws a recommended switch as a Settings row alone', () => {
    const intake = row({ key: 'steward-intake', was: 'off', value: 'on', builtin: 'off', store: 'patrol.db: intake' })
    const setting = {
      agent: 'steward',
      key: 'steward-intake',
      now: 'off',
      value: 'on',
      why: 'issues wait',
      reading: '9 groomed',
      expect: 'they land',
      risk: 'more tokens',
      read_after: '24h',
      command: 'intake',
      args: { leader: 'steward', state: 'on' },
    }
    render(<SettingCard p={prop({ rows: [{ ...intake, live: true }] }, { patch: '', setting })} />)
    expect(text()).toMatch(/off → .*on/)
    for (const part of [
      'default: off',
      'instantly',
      'patrol.db',
      'issues wait',
      '9 groomed',
      'they land',
      'more tokens',
    ]) {
      expect(text()).toContain(part)
    }
    expect(text()).not.toContain('config.yml')
    expect(screen.queryByRole('radio')).toBeNull()
  })

  it('turns the switch of the focused card, else of the first one, on l in Bridge alone', () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh')
    const cards = (panel: boolean) => (
      <PanelContext.Provider value={panel}>
        <SettingCard keyed p={prop({ rows: [row()] })} />
        <SettingCard keyed p={prop({ rows: [row()] }, { id: 8 })} />
        <SettingCard keyed p={prop({ rows: [], error: 'no rows' }, { id: 9 })} />
      </PanelContext.Provider>
    )
    const shown = () => screen.getAllByRole('radio', { checked: true }).map(r => r.textContent)
    const press = (over = {}) => fireEvent.keyDown(document.activeElement ?? document.body, { code: 'KeyL', ...over })
    render(cards(false))
    expect([...document.querySelectorAll('[data-cap]')].map(c => c.textContent)).toEqual(['l', 'l'])
    press({ metaKey: true })
    press({ repeat: true })
    expect(shown()).toEqual(['rows', 'rows'])
    press()
    expect(shown()).toEqual(['file', 'rows'])
    screen.getAllByRole('radio', { name: 'rows' })[1]?.focus()
    press()
    expect(shown()).toEqual(['file', 'file'])
    expect(document.activeElement).toBe(screen.getAllByRole('radio', { name: 'file' })[1])

    cleanup()
    render(cards(true))
    expect(document.querySelector('[data-cap]')).toBeNull()
    press()
    expect(shown()).toEqual(['rows', 'rows'])
  })

  it('says a key had no value before and has none after', () => {
    render(
      <SettingCard p={prop({ rows: [row({ was: '' }), row({ key: 'old', value: '', set: false, gone: true })] })} />,
    )
    expect(text()).toMatch(/unset → .*3/)
    expect(text()).toMatch(/2 → .*unset/)
    cleanup()
    render(<SettingCard p={prop({ rows: [row({ value: '0', zero: 'off' })] })} />)
    expect(text()).toMatch(/2 → .*0 — off/)
  })

  it('says the file differs in something else and leads to it', () => {
    render(<SettingCard p={prop({ other: true })} />)
    fireEvent.click(screen.getByRole('button', { name: 'file' }))
    expect(text()).toContain('parallel: 3')
  })

  it.each([{ waits: 'later' }, { error: 'no rows' }])('shows the file while the rows are not read: %o', changes => {
    render(<SettingCard p={prop(changes)} />)
    expect(text()).toContain(Object.values(changes)[0])
    expect(text()).toContain('parallel: 3')
    expect(screen.queryByRole('radio')).toBeNull()
  })

  it('offers the reload of an applied key that waits for it, not on a phone', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const board = { commands: [], features: [], state: 'live', steward: {} } as unknown as Board
    const waiting = prop({ rows: [row({ pending: true })] }, { state: 'applied' })
    const shown = (p: Proposal) => (
      <BoardFixture value={board}>
        <SettingCard p={p} />
        <ProposalActions p={p} />
      </BoardFixture>
    )
    render(shown(waiting))
    expect(text()).toContain('waits for reload')
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    expect(startMock).toHaveBeenCalledTimes(1)

    phoneMock.mockReturnValue('Only on the Mac')
    cleanup()
    render(shown(waiting))
    fireEvent.click(screen.getByRole('button', { name: /Reload/ }))
    expect(startMock).toHaveBeenCalledTimes(1)

    cleanup()
    render(shown(prop({ rows: [row()] }, { state: 'applied' })))
    expect(screen.queryByRole('button', { name: /Reload/ })).toBeNull()
  })
})
