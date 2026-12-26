import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { dropLocks, instructionWaiting, PanelContext, roleName, setTeam } from '../../sdk'
import { DeskFrame, deskLevelOf, DeskRecordRows, pickMenu, testArea, testBoard } from '../../sdk/testing'
import { InstructionForm, Instructions } from './instructions'
import { InstructionsRow } from './instructions-cards'

import type { Board, InstructionMark, InstructionRow, InstructionTarget, InstructionUse } from '../../sdk'

const api = vi.hoisted(() => ({
  addInstruction: vi.fn(() => Promise.resolve(true)),
  editInstruction: vi.fn(() => Promise.resolve(true)),
  approveInstruction: vi.fn(() => Promise.resolve(true)),
  rejectInstruction: vi.fn(() => Promise.resolve(true)),
  noteInstruction: vi.fn(() => Promise.resolve(true)),
  run: vi.fn(() => Promise.resolve(true)),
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

const TRIAGE = 'issues.triage'
const TEXTS = 'tasks.texts'
const REQUEST = 'tasks.request'
const PLANS = 'tasks.plans'

const TARGETS: InstructionTarget[] = [
  {
    id: TRIAGE,
    title: 'Issue triage',
    does: 'the steward reads it',
    repos: 'none',
    readers: ['steward'],
    reads: [{ agent: 'steward', at: 'issue triage' }],
  },
  {
    id: TEXTS,
    title: 'Team texts',
    does: 'the coder reads it',
    repos: 'optional',
    readers: ['coder'],
    reads: [{ agent: 'coder', at: 'part code' }],
  },
  {
    id: REQUEST,
    title: 'Work request',
    does: 'the steward names it',
    repos: 'required',
    request: true,
    readers: ['steward'],
    reads: [{ agent: 'steward', at: 'deep run' }],
  },
  {
    id: PLANS,
    title: 'Plans',
    does: 'the planner reads it',
    repos: 'none',
    readers: ['planner'],
    reads: [{ agent: 'planner', at: 'session' }],
  },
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
  location.hash = ''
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
    instruction_targets: TARGETS,
    features: [{ name: 'issues', live: true, ready: true, lead: 'steward' }],
  })
  Object.values(api).forEach(f => f.mockClear())
})

afterEach(cleanup)
afterEach(() => dropLocks(''))

const form = (instruction?: InstructionRow) =>
  render(<InstructionForm instruction={instruction} onClose={() => undefined} />)

const targetField = () => screen.getByLabelText<HTMLSelectElement>(/^Target/)
const pickTarget = (id: string) => fireEvent.change(targetField(), { target: { value: id } })
const typeText = (value: string) =>
  fireEvent.change(screen.getByPlaceholderText('What sessions should do'), { target: { value } })
const saveBtn = () => screen.getByText('Save').closest('button')
const inRepos = (...repos: string[]) => ({ marks: repos.map(repo => ({ repo })) })

describe('the instruction form', () => {
  it('opens a stored instruction with its target and repos and saves them as they are', async () => {
    form(row(TEXTS, inRepos('group/pictures')))
    expect(targetField().value).toBe(TEXTS)
    expect(screen.getByLabelText('Remove group/pictures')).toBeTruthy()
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.editInstruction).toHaveBeenCalled())
    expect(api.editInstruction).toHaveBeenCalledWith(1, 'Do it', '', TEXTS, ['group/pictures'], false)
  })

  it('lists every target by its title and says what the picked one does', () => {
    form()
    expect([...targetField().options].map(o => o.textContent)).toEqual(['Pick a target', ...TARGETS.map(t => t.title)])
    expect(screen.queryByText('the steward reads it')).toBeNull()
    pickTarget(TRIAGE)
    expect(screen.getByText('the steward reads it')).toBeTruthy()
    expect(screen.getByText('reads at issue triage')).toBeTruthy()
    expect(screen.getByText('standing rule')).toBeTruthy()
    expect([...targetField().querySelectorAll('optgroup')].map(g => g.label)).toEqual(['issues', 'tasks'])
    pickTarget(REQUEST)
    expect(screen.getByText('request, done once')).toBeTruthy()
  })

  it('saves nothing without a target or a repo its target needs', async () => {
    form()
    typeText('Do it')
    expect(saveBtn()?.title).toBe('Pick a target')
    fireEvent.click(screen.getByText('Save'))
    pickTarget(REQUEST)
    expect(screen.getByText('· required')).toBeTruthy()
    expect(saveBtn()?.title).toContain('Pick a repo')
    fireEvent.click(screen.getByText('Save'))
    expect(api.addInstruction).not.toHaveBeenCalled()
    fireEvent.focus(screen.getByLabelText('Pick a repo'))
    fireEvent.click(screen.getByText('group/lesson'))
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalled())
    expect(api.addInstruction).toHaveBeenCalledWith('Do it', '', REQUEST, ['group/lesson'], false)
  })

  it('shows the repo picker only for a target that takes repos and sends none otherwise', async () => {
    form(row(TEXTS, inRepos('group/pictures')))
    expect(screen.getByText('Repos', { exact: false })).toBeTruthy()
    pickTarget(TRIAGE)
    expect(screen.queryByText('Repos', { exact: false })).toBeNull()
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.editInstruction).toHaveBeenCalled())
    expect(api.editInstruction).toHaveBeenCalledWith(1, 'Do it', '', TRIAGE, [], false)
  })

  it('leaves patrol out of the repos list', () => {
    form()
    pickTarget(TEXTS)
    fireEvent.focus(screen.getByLabelText('Every repo'))
    const repos = screen.getAllByRole('option').map(o => o.textContent)
    expect(repos).toContain('group/pictures')
    expect(repos).not.toContain('patrol')
  })

  it('asks a target of an instruction that has none', () => {
    form(row('', { state: 'off' }))
    expect(targetField().value).toBe('')
    expect(saveBtn()?.title).toBe('Pick a target')
  })

  it('counts the text limit in characters, not bytes', async () => {
    form()
    pickTarget(TRIAGE)
    const field = screen.getByPlaceholderText('What sessions should do')
    fireEvent.change(field, { target: { value: 'ы'.repeat(501) } })
    expect(screen.getByText('501 / 500 characters')).toBeTruthy()
    expect(saveBtn()?.title).toBe('Text is over 500 characters')
    fireEvent.click(screen.getByText('Save'))
    expect(api.addInstruction).not.toHaveBeenCalled()
    fireEvent.change(field, { target: { value: 'ы'.repeat(500) } })
    expect(screen.getByText('500 / 500 characters')).toBeTruthy()
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalledWith('ы'.repeat(500), '', TRIAGE, [], false))
  })

  it.each([true, false])('saves the ask-off flag %s on add and edit', async flag => {
    const { unmount } = form(row(TRIAGE, { ask_off: !flag }))
    const box = screen.getByRole('checkbox')
    expect(screen.getByText('Agents may ask to turn it off')).toBeTruthy()
    fireEvent.click(box)
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.editInstruction).toHaveBeenCalled())
    expect(api.editInstruction).toHaveBeenCalledWith(1, 'Do it', '', TRIAGE, [], flag)
    unmount()
    form()
    typeText('New')
    pickTarget(TRIAGE)
    if (flag) fireEvent.click(screen.getByRole('checkbox'))
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(api.addInstruction).toHaveBeenCalled())
    expect(api.addInstruction).toHaveBeenCalledWith('New', '', TRIAGE, [], flag)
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
  row(TEXTS, {
    id: 2,
    text: 'Quote the job',
    state: 'proposed',
    asker: 'steward',
    reason: 'duplicates keep coming',
  }),
  row(REQUEST, {
    ...inRepos('group/pictures', 'group/lesson'),
    id: 3,
    text: 'Move the client',
    state: 'off-asked',
    asker: 'coder',
    repo: 'group/lesson',
    reason: 'done in lesson, pictures still calls it',
    ask_off: true,
  }),
  row(TRIAGE, {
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
      row(TEXTS, { ...inRepos('group/pictures'), id: 5, text: 'Be brief' }),
      ...WAITING,
      row('', { id: 6, text: 'Off one', state: 'off' }),
    ]
  })

  it('keeps a typed instruction until it is saved or closed', () => {
    const typed = () => screen.queryByPlaceholderText<HTMLTextAreaElement>('What sessions should do')?.value
    const again = () => {
      cleanup()
      render(<Instructions />)
    }
    again()
    fireEvent.click(screen.getByRole('button', { name: 'New instruction' }))
    typeText('Half a rule')
    again()
    expect(typed()).toBe('Half a rule')
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    again()
    expect(typed()).toBeUndefined()
  })

  it('focuses the form Edit opens and its row again after it, but not the form of a kept draft', async () => {
    const field = () => screen.queryByPlaceholderText('What sessions should do')
    const more = () => line(5).getByRole('button', { name: 'More' })
    render(<Instructions />)
    fireEvent.pointerDown(more(), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Edit' }))
    await vi.waitFor(() => expect(document.activeElement).toBe(field()))
    typeText('Be brief, please')
    fireEvent.click(screen.getByText('Save'))
    await vi.waitFor(() => expect(field()).toBeNull())
    expect(document.activeElement).toBe(more())
    cleanup()
    localStorage.setItem('patrol:draft:instruction:5', JSON.stringify({ text: 'half' }))
    render(<Instructions />)
    expect(field()).not.toBeNull()
    expect(document.activeElement).toBe(document.body)
  })

  it('in the desk it opens the form on a press and leaves the page’s anchor', async () => {
    location.hash = '#/patrol#instruction-5'
    const { rerender } = render(<Instructions desk={{ news: 0 }} />)
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(line(5).getByText(/Be brief/)).toBeTruthy()
    rerender(<Instructions desk={{ news: 1 }} />)
    expect(document.activeElement).toBe(screen.getByPlaceholderText('What sessions should do'))
    await act(() => new Promise(done => requestAnimationFrame(() => done(undefined))))
    expect(location.hash).toBe('#/patrol#instruction-5')
    rerender(<Instructions desk={{ news: 2 }} />)
    expect(screen.queryByPlaceholderText('What sessions should do')).toBeNull()
  })

  it('keeps a changed repo note in Bridge until Cancel or its stored text', async () => {
    board.instructions = [row(REQUEST, { id: 3, marks: [{ repo: 'group/pictures', note: 'half done' }] })]
    const note = () => screen.queryByLabelText<HTMLInputElement>('Note for group/pictures')
    const type = (value: string) => fireEvent.change(note() ?? document.body, { target: { value } })
    const again = () => {
      cleanup()
      render(
        <PanelContext.Provider value={false}>
          <Instructions />
        </PanelContext.Provider>,
      )
    }
    again()
    fireEvent.click(screen.getByTitle('Edit the note'))
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
    type('almost done')
    again()
    expect(note()?.value).toBe('almost done')
    fireEvent.keyDown(note() ?? document.body, { key: 'Tab' })
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(note()).toBeNull()
    expect(document.activeElement).toBe(screen.getByTitle('Edit the note'))

    fireEvent.click(screen.getByTitle('Edit the note'))
    type('almost done')
    fireEvent.keyDown(note() ?? document.body, { key: 'Enter' })
    await vi.waitFor(() => expect(document.activeElement).toBe(screen.getByTitle('Edit the note')))

    fireEvent.click(screen.getByTitle('Edit the note'))
    type('almost done')
    type('half done')
    again()
    expect(note()).toBeNull()
  })

  it('opens a long repo list that holds a note draft', () => {
    const repos = ['group/a', 'group/b', 'group/c', 'group/d']
    board.instructions = [row(REQUEST, { id: 3, ...inRepos(...repos) })]
    localStorage.setItem('patrol:draft:instruction:3:note:group/d', JSON.stringify({ text: 'half' }))
    render(
      <PanelContext.Provider value={false}>
        <Instructions />
      </PanelContext.Provider>,
    )
    expect(screen.getByLabelText<HTMLInputElement>('Note for group/d').value).toBe('half')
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

  it('shows the target and repo chips and the ask-off mark', () => {
    render(<Instructions />)
    expect(line(3).getByText('Work request').closest('[title]')?.getAttribute('title')).toBe('the steward names it')
    expect(line(3).getByTitle('Repo group/pictures')).toBeTruthy()
    expect(line(3).getByTitle('Repo group/lesson')).toBeTruthy()
    expect(line(3).getByText('may ask off')).toBeTruthy()
    expect(line(5).getByText('Team texts')).toBeTruthy()
    expect(line(5).getByTitle('Repo group/pictures')).toBeTruthy()
    expect(line(5).queryByText('may ask off')).toBeNull()
    expect(line(6).getByText('no target')).toBeTruthy()
  })

  it('shows the marks of a request alone, and the id of a target no feature declares', () => {
    board.instructions = [...WAITING, row('gone.rule', { ...inRepos('group/lesson'), id: 8 })]
    render(<Instructions />)
    expect(line(3).getByText(/^Repos: 2 open/)).toBeTruthy()
    expect(line(8).queryByText(/^Repos:/)).toBeNull()
    expect(line(8).getByText('gone.rule')).toBeTruthy()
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

  it('shows the target of a proposal, lets you change it, and holds Approve while a required repo is missing', () => {
    board.instructions = [WAITING[0], row(REQUEST, { id: 9, text: 'Move it', state: 'proposed', asker: 'steward' })]
    render(<Instructions />)
    expect(line(2).getByText('the coder reads it')).toBeTruthy()
    expect(line(2).getByText('reads at part code')).toBeTruthy()
    expect(line(2).getByTitle('Approve').closest('button')?.getAttribute('aria-disabled')).toBeNull()
    const approve = line(9).getByTitle(/^Pick a repo/)
    expect(approve.closest('button')?.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(line(9).getByText('Change'))
    expect(screen.getByText('Edit instruction #9')).toBeTruthy()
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
      row(PLANS, { id: 7, text: 'Long one', over: true }),
      row(TEXTS, { id: 8, text: 'Over for another', over: true }),
      row(PLANS, { id: 9, text: 'Long two', over: true }),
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
    expect(screen.getByTitle('Target')).toBeTruthy()
    expect(screen.getByTitle('Repo')).toBeTruthy()
  })

  it('filters by waiting, off, target and repo', async () => {
    render(<Instructions />)
    const shown = () => [...document.querySelectorAll('[id^="instruction-"]')].map(e => e.id.slice(12))
    const pick = pickMenu
    const expectShown = (ids: string[]) => vi.waitFor(() => expect(shown()).toEqual(ids))
    await expectShown(['2', '3', '4', '5', '6'])
    await pick('State', /^Waits for you/)
    await expectShown(['2', '3', '4'])
    await pick('State', /^off/)
    await expectShown(['2', '3', '4', '6'])
    await pick('State', /^All/)
    fireEvent.pointerDown(screen.getByTitle('Target'), { button: 0, ctrlKey: false })
    expect((await screen.findAllByRole('menuitemradio')).map(i => i.textContent)).toContain('Team texts 2')
    expect(screen.getByText('issues')).toBeTruthy()
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
    await vi.waitFor(() => expect(screen.queryByRole('menuitemradio')).toBeNull())
    await vi.waitFor(() => expect(document.activeElement).toBe(screen.getByTitle('Target')))
    await pick('Target', /^Team texts/)
    await expectShown(['2', '3', '4', '5'])
    await pick('Target', /^no target/)
    await expectShown(['2', '3', '4', '6'])
    await pick('Target', /^All/)
    await pick('Repo', /^lesson/)
    await expectShown(['2', '3', '4'])
  })

  it('opens a row an anchor names even when the filters hid it', () => {
    localStorage.setItem('patrol:patrol:instructions:state', JSON.stringify('off'))
    location.hash = '#/instructions#instruction-5'
    render(<Instructions />)
    expect(document.getElementById('instruction-5')).not.toBeNull()
    location.hash = ''
  })

  it('shows a waiting row despite persisted filters', () => {
    localStorage.setItem('patrol:patrol:instructions:state', JSON.stringify('on'))
    localStorage.setItem('patrol:patrol:instructions:target-id', JSON.stringify(PLANS))
    localStorage.setItem('patrol:patrol:instructions:repo', JSON.stringify('group/lesson'))
    localStorage.setItem('patrol:patrol:instructions:author', JSON.stringify('coder'))
    render(<Instructions />)
    expect(line(2).getByTitle('Approve')).toBeTruthy()
    expect(document.getElementById('instruction-5')).toBeNull()
  })

  it('names the picked target in its filter while it has no instruction', async () => {
    localStorage.setItem('patrol:patrol:instructions:target-id', JSON.stringify(PLANS))
    board.instructions = [row(TEXTS)]
    render(<Instructions />)
    const filter = screen.getByTitle('Target')
    expect(filter.textContent).toContain('Plans')
    fireEvent.pointerDown(filter, { button: 0, ctrlKey: false })
    const items = await screen.findAllByRole('menuitemradio')
    expect(items.map(i => i.textContent)).toEqual(['All 1', 'Plans 0', 'Team texts 1'])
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

describe('Esc in a desk record', () => {
  const rows = { set: vi.fn(), turn: vi.fn() }
  const onBack = vi.fn()
  const inDesk = () => {
    cleanup()
    rows.set.mockClear()
    const page = (news: number) => (
      <PanelContext.Provider value={false}>
        <DeskFrame
          label="Desk"
          tabs={null}
          list={null}
          footer={null}
          onBack={onBack}
          detail={
            <DeskRecordRows.Provider value={rows}>
              <Instructions desk={{ news }} />
            </DeskRecordRows.Provider>
          }
        />
      </PanelContext.Provider>
    )
    const view = render(page(0))
    return { add: () => view.rerender(page(1)) }
  }
  const esc = () => {
    const at = document.activeElement
    if (at instanceof HTMLElement && at.matches('input, textarea, select'))
      return void fireEvent.keyDown(at, { key: 'Escape' })
    act(() => {
      deskLevelOf(at)?.escape()
    })
  }
  const button = (name: string) => screen.getByRole('button', { name })
  const focus = (el: HTMLElement) => act(() => el.focus())
  const text = () => screen.queryByPlaceholderText<HTMLTextAreaElement>('What sessions should do')
  const sent = () => Object.values(api).flatMap(f => f.mock.calls)

  beforeEach(() => {
    board.instructions = [
      row(REQUEST, { id: 3, marks: [{ repo: 'group/pictures', note: 'half done' }] }),
      ...WAITING.slice(0, 1),
    ]
    onBack.mockClear()
  })

  it.each([
    ['edit', 'draft:instruction:3', () => text(), 'Close'],
    ['new', 'draft:instruction:new', () => text(), 'Close'],
    [
      'note',
      'draft:instruction:3:note:group/pictures',
      () => screen.queryByLabelText('Note for group/pictures'),
      'Cancel',
    ],
    ['reason', 'draft:instruction:2:reason', () => screen.queryByLabelText('Reason'), 'Cancel'],
  ])('keeps a typed %s draft until the second press drops it', async (kind, key, field, shut) => {
    const view = inDesk()
    const origin = () => {
      if (kind === 'edit') return document.getElementById('instruction-3')
      if (kind === 'new') return screen.getByTitle('State')
      if (kind === 'note') return screen.getByTitle('Edit the note')
      return document.getElementById('instruction-2')
    }
    if (kind === 'edit') {
      const edit = rows.set.mock.calls.findLast(([el]) => el.id === 'instruction-3')?.[1]
      act(() => {
        edit?.enter?.()
      })
    } else if (kind === 'new') {
      focus(origin() ?? document.body)
      view.add()
    } else if (kind === 'note') {
      fireEvent.click(screen.getByTitle('Edit the note'))
    } else fireEvent.click(line(2).getByTitle('Reject with a reason'))
    const type = () => {
      const el = field() ?? document.body
      focus(el)
      fireEvent.change(el, { target: { value: 'typed' } })
    }
    type()
    inDesk()
    expect(field()).toHaveProperty('value', 'typed')
    focus(field() ?? document.body)
    esc()
    expect(document.activeElement).toBe(button(shut))
    expect(localStorage.getItem('patrol:' + key)).not.toBeNull()
    esc()
    await vi.waitFor(() => expect(field()).toBeNull())
    expect(localStorage.getItem('patrol:' + key)).toBeNull()
    expect(sent()).toEqual([])
    expect(onBack).not.toHaveBeenCalled()
    if (kind !== 'new') await vi.waitFor(() => expect(document.activeElement).toBe(origin()))
  })

  it('returns New instruction to where the focus was', () => {
    const view = inDesk()
    const state = screen.getByTitle('State')
    focus(state)
    view.add()
    expect(document.activeElement).toBe(text())
    esc()
    expect([text(), document.activeElement]).toEqual([null, state])
  })

  it('edits a waiting instruction by Enter and never approves it', () => {
    inDesk()
    const facts = rows.set.mock.calls.findLast(([el]) => el.id === 'instruction-2')?.[1]
    expect(facts?.label).toBe('Edit')
    act(() => {
      facts?.enter?.()
    })
    expect(screen.getByText('Edit instruction #2')).toBeTruthy()
    expect(api.approveInstruction).not.toHaveBeenCalled()
  })

  it('closes an open repo list first', () => {
    inDesk()
    act(() => {
      rows.set.mock.calls.findLast(([el]) => el.id === 'instruction-3')?.[1].enter?.()
    })
    const repos = screen.getByLabelText('Pick a repo')
    focus(repos)
    expect(screen.getByRole('listbox')).toBeTruthy()
    esc()
    expect([screen.queryByRole('listbox'), document.activeElement, !!text()]).toEqual([null, repos, true])
  })
})

describe('a request on the page', () => {
  const at = (id: number, mark: Partial<InstructionMark>, over: Partial<InstructionRow> = {}) =>
    row(REQUEST, { id, marks: [{ repo: 'group/pictures', ...mark }], ...over })

  it('starts a task only from a row with start', async () => {
    board.instructions = [
      at(4, {}, { start: true }),
      at(5, { task: 'K-1' }),
      at(6, {}, { state: 'proposed', start: true }),
    ]
    render(<Instructions />)
    expect(line(5).queryByText('Start task')).toBeNull()
    expect(line(6).getByText('Start task')).toBeTruthy()
    fireEvent.click(line(4).getByText('Start task'))
    await vi.waitFor(() => expect(api.run).toHaveBeenCalledWith('request-task', { id: 4 }))
  })

  it('shows the offer or the chat that holds it, and the reason of a declined one', () => {
    board.instructions = [
      at(4, { offer: 2 }),
      at(5, { chat: 'chat-7' }),
      at(6, {}, { state: 'off', rejected: 'not now' }),
    ]
    board.moves = [{ id: 9, at: 1, kind: 'instruction', sender: 'foreman', text: 'One upload path', ref: 'offer:2' }]
    render(<Instructions />)
    expect(document.getElementById('offer-2')?.textContent).toContain('One upload path')
    expect(line(4).getByRole('link', { name: 'One upload path' }).getAttribute('href')).toMatch(/#offer-2$/)
    expect(line(5).getByRole('link', { name: 'chat-7' })).toBeTruthy()
    expect(line(6).getByText(/not now/)).toBeTruthy()
    expect(screen.queryByText('Start task')).toBeNull()
  })
})

describe('the Patrol row', () => {
  it('counts total, waiting and over', () => {
    render(<InstructionsRow list={[row(''), ...WAITING]} use={AGENTS} />)
    expect(screen.getByText('Instructions').parentElement?.textContent).toContain('4 · 3 wait · 1 over')
  })

  it('omits zero counts', () => {
    render(<InstructionsRow list={[row(''), row(TEXTS)]} use={AGENTS.map(u => ({ ...u, over: false }))} />)
    const text = screen.getByText('Instructions').parentElement?.textContent ?? ''
    expect(text).toContain('2')
    expect(text).not.toMatch(/wait|over/)
  })
})
