import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { dropLocks, instructionWaiting, roleName, setTeam } from '../../sdk'
import { pickMenu, testArea, testBoard } from '../../sdk/testing'
import { buildTarget, InstructionForm, Instructions } from './instructions'
import { InstructionsRow } from './instructions-cards'
import { parseTarget } from './target'

import type { Board, InstructionRow, InstructionUse } from '../../sdk'

const api = vi.hoisted(() => ({
  addInstruction: vi.fn(() => Promise.resolve(true)),
  editInstruction: vi.fn(() => Promise.resolve(true)),
  approveInstruction: vi.fn(() => Promise.resolve(true)),
  rejectInstruction: vi.fn(() => Promise.resolve(true)),
}))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

let board: Board
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => board
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const meter = (agent: string, nick: string, roles: string[], over = false): InstructionUse => ({
  agent,
  nick,
  kind: agent,
  roles,
  used: over ? 2048 : 100,
  limit: 2048,
  over,
})

const AGENTS = [
  meter('coder', 'Codenick', ['step']),
  meter('reviewer', 'Inspector Gadget', ['step']),
  meter('steward', 'Stewnick', ['leader', 'area', 'step']),
  meter('planner', 'Plotnick', ['planner'], true),
]

function line(id: number) {
  const el = document.getElementById('instruction-' + id)
  if (!el) throw new Error('no line #' + id)
  return within(el)
}

const row = (target: string, over: Partial<InstructionRow> = {}): InstructionRow => ({
  id: 1,
  text: 'Do it',
  target,
  source: 'user',
  state: 'on',
  ...over,
})

beforeEach(() => {
  localStorage.clear()
  setTeam([
    {
      id: 'd',
      title: 'D',
      what: '',
      members: AGENTS.map(u => ({
        role: u.agent,
        kind: u.kind ?? '',
        nick: u.nick,
        title: u.agent,
        what: '',
        roles: u.roles,
      })),
    },
  ])
  board = testBoard({
    repos: ['group/pictures', 'group/lesson', 'patrol'],
    instruction_use: AGENTS,
    features: [{ name: 'issues', live: true, ready: true, lead: 'steward' }],
  })
  Object.values(api).forEach(f => f.mockClear())
})

afterEach(cleanup)
afterEach(() => dropLocks(''))

const form = (instruction?: InstructionRow) =>
  render(<InstructionForm instruction={instruction} onClose={() => undefined} />)

describe('the target of an instruction', () => {
  it.each([
    '',
    'agent:coder',
    'repo:group/pictures',
    'repo:group/pictures repo:group/lesson agent:coder agent:reviewer',
  ])('round-trips %j', target => {
    const { repos, agents } = parseTarget(target)
    expect(buildTarget(repos, agents)).toBe(target)
  })

  it('reads repos and agents apart', () => {
    expect(parseTarget('agent:coder repo:a/b')).toEqual({ repos: ['a/b'], agents: ['coder'] })
  })
})

describe('the instruction form', () => {
  it('opens a stored repo and agent target with its repos and agents', () => {
    form(row('repo:group/pictures agent:coder'))
    expect(screen.getByLabelText('Remove group/pictures')).toBeTruthy()
    expect(screen.getByLabelText('Remove coder')).toBeTruthy()
  })

  it('opens the everyone case with nothing picked', () => {
    form(row(''))
    expect(screen.queryByLabelText(/^Remove /)).toBeNull()
  })

  it('saves a target it was not asked to change as stored', async () => {
    form(row('agent:coder repo:group/pictures'))
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.editInstruction).toHaveBeenCalled())
    expect(api.editInstruction).toHaveBeenCalledWith(1, 'Do it', '', 'agent:coder repo:group/pictures', false)
  })

  it('saves the picked repos and agents as a target', async () => {
    form()
    fireEvent.change(screen.getByPlaceholderText('What sessions should do'), { target: { value: 'Do it' } })
    fireEvent.focus(screen.getByLabelText('Every repo'))
    fireEvent.click(screen.getByText('group/lesson'))
    fireEvent.focus(screen.getByLabelText('Everyone patrol launches'))
    fireEvent.click(screen.getByText('Codenick'))
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalled())
    expect(api.addInstruction).toHaveBeenCalledWith('Do it', '', 'repo:group/lesson agent:coder', false)
  })

  it('shows an agent as nick and id, finds it by role or feature and shows no roles', () => {
    form()
    const input = screen.getByLabelText('Everyone patrol launches')
    fireEvent.focus(input)
    for (const word of ['leader', 'issue']) {
      fireEvent.change(input, { target: { value: word } })
      const options = screen.getAllByRole('option')
      expect(options).toHaveLength(1)
      expect(options[0].textContent).toMatch(/Stewnick\s*steward$/)
      expect(options[0].textContent).not.toContain('leader')
    }
    fireEvent.change(input, { target: { value: 'gadget' } })
    expect(screen.getAllByRole('option')[0].textContent).toContain('Inspector Gadget')
  })

  it('keeps patrol first in the repos list', () => {
    form()
    fireEvent.focus(screen.getByLabelText('Every repo'))
    expect(screen.getAllByRole('option').map(o => o.textContent)).toEqual(['patrol', 'group/pictures', 'group/lesson'])
  })

  it('counts the text limit in characters, not bytes', async () => {
    form()
    const field = screen.getByPlaceholderText('What sessions should do')
    const save = () => screen.getByText('Save').closest('button')
    fireEvent.change(field, { target: { value: 'ы'.repeat(501) } })
    expect(screen.getByText('501 / 500 characters')).toBeTruthy()
    expect(save()?.title).toBe('Text is over 500 characters')
    fireEvent.click(screen.getByText('Save'))
    expect(api.addInstruction).not.toHaveBeenCalled()
    fireEvent.change(field, { target: { value: 'ы'.repeat(500) } })
    expect(screen.getByText('500 / 500 characters')).toBeTruthy()
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalledWith('ы'.repeat(500), '', '', false))
  })

  it('has no role or feature field', () => {
    form()
    expect(screen.queryByLabelText('Target')).toBeNull()
    expect(screen.queryByText(/role:|feature:/)).toBeNull()
  })

  it.each([true, false])('saves the ask-off flag %s on add and edit', async flag => {
    const { unmount } = form(row('', { ask_off: !flag }))
    const box = screen.getByRole('checkbox')
    expect(screen.getByText('Agents may ask to turn it off')).toBeTruthy()
    fireEvent.click(box)
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.editInstruction).toHaveBeenCalled())
    expect(api.editInstruction).toHaveBeenCalledWith(1, 'Do it', '', '', flag)
    unmount()
    form()
    fireEvent.change(screen.getByPlaceholderText('What sessions should do'), { target: { value: 'New' } })
    if (flag) fireEvent.click(screen.getByRole('checkbox'))
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalled())
    expect(api.addInstruction).toHaveBeenCalledWith('New', '', '', flag)
  })
})

describe('what waits for the user', () => {
  it.each([
    ['proposed', 'to approve'],
    ['off-asked', 'to turn off'],
    ['on', undefined],
    ['off', undefined],
  ])('a %s instruction waits as %s', (state, want) => {
    expect(instructionWaiting(row('', { state }))).toBe(want)
  })
})

const WAITING = [
  row('agent:coder', {
    id: 2,
    text: 'Quote the job',
    state: 'proposed',
    asker: 'steward',
    reason: 'duplicates keep coming',
  }),
  row('repo:group/pictures repo:group/lesson', {
    id: 3,
    text: 'Move the client',
    state: 'off-asked',
    asker: 'coder',
    repo: 'group/lesson',
    reason: 'done in lesson, pictures still calls it',
    ask_off: true,
  }),
  row('agent:steward', {
    id: 4,
    text: 'Take the oldest',
    state: 'off-asked',
    asker: 'steward',
    reason: 'nothing left',
  }),
]

describe('the Instructions page', () => {
  beforeEach(() => {
    board.instructions = [
      row('', { id: 5, text: 'Be brief' }),
      ...WAITING,
      row('agent:coder', { id: 6, text: 'Off one', state: 'off' }),
    ]
  })

  it('puts waiting instructions first with their reasons', () => {
    render(<Instructions />)
    const lines = [...document.querySelectorAll('[id^="instruction-"]')].map(e => e.id)
    expect(lines).toEqual(['instruction-2', 'instruction-3', 'instruction-4', 'instruction-5', 'instruction-6'])
    expect(screen.getByText('Waits for you')).toBeTruthy()
    expect(screen.getByText(/duplicates keep coming/)).toBeTruthy()
    expect(screen.getByText(/done in lesson, pictures still calls it/)).toBeTruthy()
    expect(screen.getByText(/says group\/lesson is done: drop group\/lesson/)).toBeTruthy()
    expect(screen.getByText(/nothing left/)).toBeTruthy()
  })

  it('shows repo and agent chips, everyone and the ask-off mark', () => {
    render(<Instructions />)
    expect(line(5).getByText('everyone')).toBeTruthy()
    expect(line(3).getByText('group/pictures')).toBeTruthy()
    expect(line(3).getByText('group/lesson')).toBeTruthy()
    expect(line(3).getByText('may ask off')).toBeTruthy()
    expect(line(2).getByText('Codenick')).toBeTruthy()
    expect(line(5).queryByText('may ask off')).toBeNull()
  })

  it('approves a repo done ask', async () => {
    render(<Instructions />)
    fireEvent.click(line(3).getByTitle('Drop group/lesson from it'))
    await vi.waitFor(() => expect(api.approveInstruction).toHaveBeenCalledWith(3))
  })

  it('approves a proposal', async () => {
    render(<Instructions />)
    fireEvent.click(line(2).getByTitle('Approve'))
    await vi.waitFor(() => expect(api.approveInstruction).toHaveBeenCalledWith(2))
  })

  it('sends the reason with a reject and blocks an empty one', async () => {
    render(<Instructions />)
    fireEvent.click(line(2).getByTitle('Reject with a reason'))
    expect(line(2).getByText('Send').closest('button')?.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(line(2).getByText('Send'))
    expect(api.rejectInstruction).not.toHaveBeenCalled()
    fireEvent.change(line(2).getByLabelText('Reason'), { target: { value: 'not for coders' } })
    fireEvent.click(line(2).getByText('Send'))
    await vi.waitFor(() => expect(api.rejectInstruction).toHaveBeenCalledWith(2, 'not for coders'))
  })

  it('keeps a verdict blocked after ok and frees it on a failure', async () => {
    api.rejectInstruction.mockResolvedValueOnce(false)
    render(<Instructions />)
    fireEvent.click(line(2).getByTitle('Reject with a reason'))
    fireEvent.change(line(2).getByLabelText('Reason'), { target: { value: 'no' } })
    const sendBtn = () => line(2).getByText('Send').closest('button')
    await act(async () => {
      fireEvent.click(line(2).getByText('Send'))
    })
    expect(sendBtn()?.getAttribute('aria-disabled')).toBeNull()
    await act(async () => {
      fireEvent.click(line(2).getByTitle('Approve'))
    })
    fireEvent.click(line(2).getByTitle('Approve'))
    fireEvent.click(line(2).getByText('Send'))
    expect(api.approveInstruction).toHaveBeenCalledTimes(1)
    expect(api.rejectInstruction).toHaveBeenCalledTimes(1)
    expect(sendBtn()?.getAttribute('aria-disabled')).toBe('true')
    expect(line(2).getByLabelText<HTMLInputElement>('Reason').value).toBe('no')
  })

  it('counts each waiting kind in the head', () => {
    render(<Instructions />)
    const meta = screen.getByRole('heading', { level: 1 }).parentElement?.parentElement?.nextElementSibling
    const chips = [...(meta?.children ?? [])].map(c => c.textContent ?? '')
    expect(chips.slice(0, 2)).toEqual(['1 to approve', '2 to turn off'])
    expect(chips).toHaveLength(3)
    expect(chips[2]).toMatch(/^\d+ instructions$/)
    expect(meta?.textContent).not.toContain('·')
  })

  it('names only the waiting kind present', () => {
    board.instructions = [WAITING[0], row('', { id: 5, text: 'Be brief' })]
    render(<Instructions />)
    expect(screen.getByText('1 to approve')).toBeTruthy()
    expect(screen.queryByText(/to turn off/)).toBeNull()
  })

  it('shows the limit only as a section error naming the agents past it', () => {
    board.instructions = [
      row('agent:planner', { id: 7, text: 'Long one', over: true }),
      row('agent:coder', { id: 8, text: 'Fits' }),
      row('', { id: 9, text: 'Everyone one', over: true }),
    ]
    render(<Instructions />)
    const err = screen.getByRole('alert')
    expect(err.textContent).toContain('Plotnick')
    expect(err.textContent).toContain('#7, #9 do not reach it')
    expect(err.textContent).not.toContain('Codenick')
    expect(screen.queryByText(/over the limit/)).toBeNull()
    expect(document.querySelector('svg[aria-label*="ring" i]')).toBeNull()
  })

  it('shows no error when no agent is over', () => {
    board.instruction_use = AGENTS.map(u => ({ ...u, over: false }))
    render(<Instructions />)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('has no role filter', () => {
    render(<Instructions />)
    expect(screen.queryByText('Role')).toBeNull()
    expect(screen.getByTitle('State')).toBeTruthy()
    expect(screen.getByTitle('For')).toBeTruthy()
    expect(screen.getByTitle('Repo')).toBeTruthy()
  })

  it('filters by waiting, off, agent, everyone and repo', async () => {
    render(<Instructions />)
    const shown = () => [...document.querySelectorAll('[id^="instruction-"]')].map(e => e.id.slice(12))
    const pick = pickMenu
    const expectShown = (ids: string[]) => vi.waitFor(() => expect(shown()).toEqual(ids))
    await expectShown(['2', '3', '4', '5', '6'])
    await pick('State', /^Waits for you/)
    await expectShown(['2', '3', '4'])
    await pick('State', /^off/)
    await expectShown(['6'])
    await pick('State', /^All/)
    await pick('For', /^Codenick/)
    await expectShown(['2', '6'])
    await pick('For', /^everyone/)
    await expectShown(['3', '5'])
    await pick('For', /^All/)
    await pick('Repo', /^lesson/)
    await expectShown(['3'])
  })

  it("names the From menu's authors as the rows do and filters by source", async () => {
    board.areas = [testArea('guard')]
    board.instructions = [
      row('', { id: 1, source: 'user' }),
      row('', { id: 2, source: 'area:guard' }),
      row('', { id: 3, source: 'coder' }),
    ]
    render(<Instructions />)
    const shown = () => [...document.querySelectorAll('[id^="instruction-"]')].map(e => e.id.slice(12))
    const open = () => fireEvent.pointerDown(screen.getByTitle('From'), { button: 0, ctrlKey: false })
    open()
    const items = await screen.findAllByRole('menuitemradio')
    expect(items.map(i => i.textContent)).toEqual(['All 3', 'GUARD 1', roleName('coder') + ' 1', 'You 1'])
    for (const i of items) expect(i.textContent).not.toMatch(/user|area:/)
    for (const [name, id] of [
      ['GUARD', '2'],
      ['You', '1'],
      [roleName('coder'), '3'],
    ]) {
      cleanup()
      render(<Instructions />)
      open()
      fireEvent.click(await screen.findByRole('menuitemradio', { name: new RegExp('^' + name + ' ') }))
      await vi.waitFor(() => expect(shown()).toEqual([id]))
    }
  })
})

describe('the Patrol row', () => {
  it('counts total, waiting and over', () => {
    render(<InstructionsRow list={[row(''), ...WAITING]} use={AGENTS} />)
    expect(screen.getByText('Instructions').parentElement?.textContent).toContain('4 · 3 wait · 1 over')
  })

  it('omits zero counts', () => {
    render(<InstructionsRow list={[row(''), row('agent:coder')]} use={AGENTS.map(u => ({ ...u, over: false }))} />)
    const text = screen.getByText('Instructions').parentElement?.textContent ?? ''
    expect(text).toContain('2')
    expect(text).not.toMatch(/wait|over/)
  })
})
