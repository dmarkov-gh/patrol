import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, dropLocks, refId, yourMove } from '../../sdk'
import { ProposalActions, ProposalMark, ProposalSummary, targetLabel } from './proposals'
import { SettingCard } from './setting-proposal'

import type { Board, Proposal } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const prop = (over: Partial<Proposal> = {}): Proposal => ({
  id: 7,
  owner: 'patrol',
  author: 'patrol',
  target: 'file',
  path: 'config.yml',
  why: 'rename models.scratch to models.chat',
  state: 'open',
  at: 1,
  current: 'c'.repeat(64),
  patch: 'diff --git a/config.yml b/config.yml\n@@ -1 +1 @@\n-    scratch: opus\n+    chat: opus\n',
  ...over,
})

beforeEach(() => runMock.mockClear())
afterEach(cleanup)
afterEach(() => dropLocks(''))

const press = async (name: string) => {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }))
  })
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: /^Confirm/ }))
  })
}

describe('proposals', () => {
  it('applies with the hash of the file the page showed', async () => {
    render(<ProposalActions p={prop()} />)
    const rows = screen.getAllByRole('button').map(el => el.closest('[data-act-row]')?.getAttribute('data-act-name'))
    expect(rows).toEqual(['config.yml', 'config.yml'])
    await press('Apply')
    expect(runMock).toHaveBeenCalledWith('proposal-apply', { id: 7, sha256: 'c'.repeat(64) })
  })

  it('sends - for a file that does not exist yet', async () => {
    render(<ProposalActions p={prop({ current: '' })} />)
    await press('Apply')
    expect(runMock).toHaveBeenCalledWith('proposal-apply', { id: 7, sha256: '-' })
  })

  it('asks to delete the file of a deletion and tags the row', async () => {
    const del = prop({
      id: 9,
      delete: true,
      path: '.claude/agents/retired.md',
      target: 'repo',
      repo: 'acme/pay',
      branch: 'K-1',
    })
    render(<ProposalActions p={del} />)
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    })
    expect(screen.getByRole('button', { name: 'Confirm: Delete .claude/agents/retired.md?' })).toBeTruthy()
    cleanup()
    render(<ProposalSummary p={del} />)
    expect(screen.getByText('delete')).toBeTruthy()
    cleanup()
    render(<ProposalMark p={prop({ delete: true, owner: 'issue:3', state: 'waiting', target: 'lane' })} />)
    expect(screen.getByText('deletes at land')).toBeTruthy()
  })

  const setting = {
    agent: 'keeper',
    key: 'issues.parallel',
    value: '3',
    now: '2',
    why: 'w',
    reading: 'r',
    expect: 'e',
    risk: 'x',
    read_after: '24h',
  }

  it('asks to reject by key and value', async () => {
    const ask = async (p: Proposal, name: string) => {
      render(<ProposalActions p={p} />)
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Reject' }))
      })
      expect(screen.getByRole('button', { name })).toBeTruthy()
      cleanup()
    }
    await ask(prop({ setting }), 'Confirm: Reject issues.parallel → 3?')
    await ask(prop(), 'Confirm: Reject config.yml?')
  })

  it('turns Apply off on a refused recommendation and says why, over what the setting means', () => {
    const p = prop({ setting: { ...setting, doc: 'the shared slots' }, error: 'would also change x' })
    render(
      <>
        <SettingCard p={p} />
        <ProposalActions p={p} />
      </>,
    )
    expect(screen.getByText('the shared slots').closest('.t-claude')).toBeNull()
    expect(screen.getByRole('alert').textContent).toContain('would also change x')
    expect(screen.getByRole('button', { name: 'Apply' }).getAttribute('aria-disabled')).toBe('true')
  })

  it('blocks Reject with Apply until the proposal leaves', async () => {
    render(<ProposalActions p={prop()} />)
    await press('Apply')
    for (const b of screen.getAllByRole('button')) {
      expect(b.getAttribute('aria-disabled')).toBe('true')
      fireEvent.click(b)
    }
    expect(runMock).toHaveBeenCalledTimes(1)
  })

  it("shows patrol's reason for a failed Apply of this proposal only", () => {
    const row = (cmd: string, target: string, error: string) => ({ cmd, target, state: 'failed', error, ts: 1 })
    const commands = [row('item-resume', '7', 'other'), row('proposal-apply', '7', 'the file changed')]
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const b = { ...emptyBoard, commands, features: [] } as unknown as Board
    render(
      <BoardFixture value={b}>
        <ProposalActions p={prop()} />
      </BoardFixture>,
    )
    expect(screen.getByRole('alert').textContent).toBe('proposal-apply failed: the file changed')
  })

  it("sends the switch's own command on Apply", async () => {
    const args = { leader: 'steward', state: 'on' }
    const own = { ...setting, key: 'steward-intake', now: 'off', value: 'on', command: 'intake', args }
    const foreman = { ...own, key: 'foreman-intake', args: { leader: 'foreman', state: 'on' } }
    const cards = [
      prop({ path: 'steward-intake', patch: '', current: '', setting: own }),
      prop({ id: 8, path: 'foreman-intake', patch: '', current: '', setting: foreman }),
    ]
    const shown = (ts?: number) => {
      const commands = ts ? [{ cmd: 'intake', state: 'failed', error: 'stopping ' + ts, ts }] : []
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const b = { ...emptyBoard, commands, features: [] } as unknown as Board
      return (
        <BoardFixture value={b}>
          {cards.map(p => (
            <div key={p.id} data-testid={p.path}>
              <ProposalActions p={p} />
            </div>
          ))}
        </BoardFixture>
      )
    }
    const card = (path: string) => within(screen.getByTestId(path))
    const alerts = () => cards.map(p => card(p.path).queryByRole('alert')?.textContent)
    const off = (path: string) => card(path).getByRole('button', { name: 'Apply' }).getAttribute('aria-disabled')
    const pressOn = async (path: string, name: string) => {
      await act(async () => {
        fireEvent.click(card(path).getByRole('button', { name }))
      })
      await act(async () => {
        fireEvent.click(card(path).getByRole('button', { name: /^Confirm/ }))
      })
    }

    const { rerender } = render(shown(1))
    expect(alerts()).toEqual([undefined, undefined])

    await pressOn('steward-intake', 'Apply')
    expect(runMock.mock.calls).toEqual([['intake', args]])
    expect(off('steward-intake')).toBe('true')
    expect(off('foreman-intake')).not.toBe('true')

    rerender(shown(2))
    expect(alerts()).toEqual(['intake failed: stopping 2', undefined])
    expect(off('steward-intake')).not.toBe('true')

    cleanup()
    const again = render(shown(2))
    expect(alerts()).toEqual(['intake failed: stopping 2', undefined])

    await pressOn('foreman-intake', 'Apply')
    again.rerender(shown(3))
    expect(alerts()).toEqual([undefined, 'intake failed: stopping 3'])

    await pressOn('steward-intake', 'Reject')
    expect(runMock).toHaveBeenLastCalledWith('proposal-reject', { id: 7 })

    cleanup()
    dropLocks('')
    render(<ProposalActions p={prop({ setting: { ...own, command: 'gone' } })} />)
    expect(screen.getByRole('button', { name: 'Apply' }).getAttribute('aria-disabled')).toBe('true')
  })

  it('gives a config.yml card its buttons by what may still happen to it', () => {
    const card = { owner: 'issue:3', card: true }
    const cases: [Partial<Proposal>, string[], string][] = [
      [{}, ['Apply', 'Reject'], 'waits for your Apply'],
      [{ conflict: true, error: 'the file changed' }, ['Reject'], 'waits for your Reject'],
      [{ agreed: true }, ['Reload', 'Reject'], 'you applied it'],
      [{ state: 'waiting' }, [], 'stays for you after the land'],
    ]
    for (const [over, buttons, says] of cases) {
      const { container } = render(<ProposalMark p={prop({ ...card, ...over })} />)
      expect(screen.queryAllByRole('button').map(b => b.textContent?.trim())).toEqual(buttons)
      expect(container.textContent).toContain(says)
      cleanup()
    }
  })

  it('leaves a cut patch to the terminal', () => {
    render(<ProposalActions p={prop({ cut: true })} />)
    expect(screen.getByRole('button', { name: 'Apply' }).getAttribute('aria-disabled')).toBe('true')
  })

  it("names the command on a cut proposal's Apply", () => {
    render(<ProposalActions p={prop({ cut: true })} />)
    const tip = screen.getByRole('button', { name: 'Apply' }).getAttribute('title')
    expect(tip).toContain('scripts/patrol proposal apply 7')
    expect(tip).toContain('patrol repo root')
  })

  it('shows no buttons on a proposal that waits for its land', () => {
    render(<ProposalActions p={prop({ state: 'waiting', owner: 'issue:3' })} />)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('names git and non-git targets', () => {
    expect(targetLabel(prop({ target: 'repo', repo: 'acme/pay', branch: 'K-1' })).text).toBe('git · pay ⎇ K-1')
    expect(targetLabel(prop()).text).toBe('no git · .bak')
    expect(targetLabel(prop({ path: '~/.claude/settings.json' })).text).toBe('no git · .bak · global')
  })

  it('marks where a proposed file lands, why and by whom', () => {
    const issue = { owner: 'issue:3', author: 'item:3:coder:1', state: 'waiting' }
    const { rerender } = render(<ProposalMark p={prop({ ...issue, target: 'lane', path: 'CLAUDE.md' })} />)
    expect(screen.getByText('proposed')).toBeTruthy()
    expect(screen.getByText('patrol')).toBeTruthy()
    expect(screen.getByText('rename models.scratch to models.chat')).toBeTruthy()
    expect(screen.getByText('coder #3')).toBeTruthy()
    rerender(<ProposalMark p={prop({ ...issue, target: 'local', path: 'claude/a.md' })} />)
    expect(screen.getByText('local/')).toBeTruthy()
    rerender(<ProposalMark p={prop(issue)} />)
    expect(screen.getByText('no git')).toBeTruthy()
  })

  it('says a waiting file is written at the land, with no buttons', () => {
    const issue = { owner: 'issue:3', state: 'waiting' }
    const { rerender } = render(<ProposalMark p={prop({ ...issue, target: 'lane', path: 'CLAUDE.md' })} />)
    expect(screen.getByText('writes at land')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
    rerender(<ProposalMark p={prop({ ...issue, path: '/home/u/patrol/config.yml' })} />)
    expect(screen.getByText(/writes at land, after the landed build accepts it/)).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('says why a file outside git may not be written as proposed', () => {
    render(<ProposalMark p={prop({ owner: 'issue:3', state: 'waiting', stale: true, error: 'read: denied' })} />)
    expect(screen.getByText('the file changed since')).toBeTruthy()
    expect(screen.getByText('read: denied')).toBeTruthy()
  })

  it('offers Apply and Reject on a file the land did not write', () => {
    render(<ProposalMark p={prop({ owner: 'issue:3', failed: 'disk full' })} />)
    expect(screen.getByText('the land did not write it')).toBeTruthy()
    expect(screen.getByText('disk full')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Apply' }).hasAttribute('disabled')).toBe(false)
    expect(screen.getByRole('button', { name: 'Apply' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Reject' })).toBeTruthy()
  })

  it('says a landed or applied file is done, with no buttons', () => {
    const issue = { owner: 'issue:3', state: 'applied' }
    const { rerender } = render(<ProposalMark p={prop({ ...issue, target: 'lane', path: 'CLAUDE.md' })} />)
    expect(screen.getByText('landed')).toBeTruthy()
    rerender(<ProposalMark p={prop(issue)} />)
    expect(screen.getByText('applied')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('lists the proposals with an open delivery in Your move, whatever their state', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const b = {
      proposals: [prop({}), prop({ id: 8, state: 'waiting' }), prop({ id: 9, state: 'applied' })],
      moves: [
        { id: 3, at: 1, kind: 'proposal', sender: 'keeper', text: 'why', ref: 'proposal:7' },
        { id: 4, at: 2, kind: 'proposal', sender: 'keeper', text: 'why', ref: 'proposal:9' },
      ],
    } as unknown as Board
    const m = yourMove({ ...emptyBoard, ...b })
    expect(m.moves.map(x => refId(x.ref))).toEqual([7, 9])
  })
})

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const emptyBoard = {
  groups: [],
  chats: [],
  mrs: [],
  releases: [],
  reviews: [],
  rollouts: [],
  instructions: [],
  jobs: [],
  commands: [],
  steward: { issues: [] },
} as unknown as Board
