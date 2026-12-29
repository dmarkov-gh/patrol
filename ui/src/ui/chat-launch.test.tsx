import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ChatLaunch, ChatLaunchPanel } from './chat-launch'

import type { ChatLaunch as Launch } from '../api/roster'

const runMock = vi.hoisted(() => vi.fn(async () => true))
const startChatMock = vi.hoisted(() => vi.fn(async () => ({ ok: true })))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: runMock,
  startChat: startChatMock,
}))

const launch: Launch = {
  model: 'opus',
  effort: 'high',
  models: ['sonnet', 'opus'],
  efforts: ['medium', 'high', 'xhigh'],
  mcp: ['tracker'],
  skills: ['research', 'incident', 'rollout-check', 'task-new', 'task-start', 'chat-done'],
  files: ['_work/_agents/x/notes.md'],
  browser: 'none',
}

const trigger = () => screen.getByRole('button', { name: /^Chat/ })
const open = () => fireEvent.pointerDown(trigger(), { button: 0, ctrlKey: false })
const pick = (name: string) => fireEvent.click(screen.getByRole('radio', { name }))
const select = (name: string, value: string) =>
  fireEvent.change(screen.getByRole('combobox', { name }), { target: { value } })
const start = async (name = 'Start') =>
  act(async () => {
    fireEvent.click(screen.getByRole('button', { name }))
  })
const checked = (group: string) =>
  within(screen.getByRole('radiogroup', { name: group }))
    .getAllByRole('radio')
    .filter(r => r.getAttribute('aria-checked') === 'true')
    .map(r => r.textContent)

beforeEach(() => {
  runMock.mockClear()
  startChatMock.mockClear()
})

describe('ChatLaunch', () => {
  it('iconOnly draws no label text, the label as aria-label and the title as the tip', () => {
    render(
      <ChatLaunch cmd="agent-chat" args={{ name: 'x' }} label="Chat" iconOnly title="Open a chat" launch={launch} />,
    )
    const btn = screen.getByRole('button', { name: 'Chat' })
    expect(btn.textContent).toBe('')
    expect(btn.getAttribute('title')).toBe('Open a chat')
    expect(btn.getAttribute('aria-label')).toBe('Chat')
  })

  it('iconOnly draws only its icon, a labelled trigger keeps the chevron', () => {
    const icon = <svg data-testid="icon" />
    const { unmount } = render(<ChatLaunch cmd="chat" label="Chat" iconOnly icon={icon} launch={launch} />)
    expect(screen.getByRole('button', { name: 'Chat' }).querySelectorAll('svg')).toHaveLength(1)
    unmount()
    render(<ChatLaunch cmd="chat" label="Chat" icon={icon} launch={launch} />)
    expect(trigger().querySelectorAll('svg')).toHaveLength(2)
  })

  it('shows what the chat starts with and the caller’s files', () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'x' }} label="Chat" launch={launch} files={['cause 7']} />)
    open()
    expect(screen.getByText(/opus · high \(floor medium, ceiling xhigh\)/)).toBeTruthy()
    expect(screen.getByText('tracker')).toBeTruthy()
    expect(screen.getByText(launch.skills?.join(', ') ?? '')).toBeTruthy()
    expect(screen.getByText('_work/_agents/x/notes.md')).toBeTruthy()
    expect(screen.getByText('cause 7')).toBeTruthy()
  })

  it('starts through startChat when uploads are set', async () => {
    const file = new File(['# notes'], 'notes.md', { type: 'text/markdown' })
    const { unmount } = render(
      <ChatLaunch cmd="chat" args={{ text: 'read' }} label="Chat" launch={launch} uploads={[file]} />,
    )
    open()
    await start()
    expect(startChatMock).toHaveBeenCalledTimes(1)
    expect(startChatMock).toHaveBeenCalledWith({ text: 'read', model: 'opus', effort: 'high' }, [file])
    expect(runMock).not.toHaveBeenCalled()
    unmount()
    render(<ChatLaunch cmd="chat" args={{ text: 'read' }} label="Chat" launch={launch} />)
    open()
    await start()
    expect(startChatMock).toHaveBeenLastCalledWith({ text: 'read', model: 'opus', effort: 'high' }, [])
    expect(runMock).not.toHaveBeenCalled()
  })

  it('picks model and effort in two selects and starts with them', async () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'x' }} label="Chat" launch={launch} />)
    open()
    expect([...screen.getByRole<HTMLSelectElement>('combobox', { name: 'Model' }).options].map(o => o.value)).toEqual([
      'sonnet',
      'opus',
    ])
    select('Model', 'sonnet')
    select('Effort', 'medium')
    await start()
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'x', model: 'sonnet', effort: 'medium' })
  })

  it('starts with the launch default and no browser or mode without them', async () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'y' }} label="Chat" launch={launch} />)
    open()
    expect(screen.queryByRole('radiogroup', { name: 'Browser' })).toBeNull()
    expect(screen.queryByRole('radiogroup', { name: 'Mode' })).toBeNull()
    await start()
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'y', model: 'opus', effort: 'high' })
  })

  it('has one picked browser, starting on the caller’s value, and starts in the picked one', async () => {
    render(<ChatLaunch cmd="task-chat" args={{ task: 'K-1' }} label="Chat" launch={launch} browser="none" />)
    open()
    expect(checked('Browser')).toEqual(['None'])
    pick('Chrome')
    expect(checked('Browser')).toEqual(['Chrome'])
    await start()
    expect(runMock).toHaveBeenCalledWith('task-chat', { task: 'K-1', model: 'opus', effort: 'high', browser: 'chrome' })
  })

  it('forgets a pick when the popover closes and opens again', () => {
    render(<ChatLaunch cmd="chat" label="Chat" launch={launch} browser="none" modes={['', '/research']} />)
    open()
    pick('Chrome')
    pick('research')
    select('Model', 'sonnet')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('radiogroup', { name: 'Browser' })).toBeNull()
    open()
    expect(checked('Browser')).toEqual(['None'])
    expect(checked('Mode')).toEqual(['Chat'])
    expect(screen.getByRole<HTMLSelectElement>('combobox', { name: 'Model' }).value).toBe('opus')
  })

  it('keeps the picks across a dismissal and a remount with keep, and drops them on Cancel and a successful Start', async () => {
    const view = () => (
      <ChatLaunch
        cmd="chat"
        label="Chat"
        launch={launch}
        browser="none"
        modes={['', '/research']}
        hints={{ '': 'plain hint', '/research': 'research hint' }}
        keep="test:picks"
      />
    )
    const picks = () => [
      checked('Mode')[0],
      checked('Browser')[0],
      screen.getByRole<HTMLSelectElement>('combobox', { name: 'Model' }).value,
      screen.getByRole<HTMLSelectElement>('combobox', { name: 'Effort' }).value,
    ]
    const kept = ['research', 'Chrome', 'sonnet', 'medium']
    const defaults = ['Chat', 'None', 'opus', 'high']
    const { unmount } = render(view())
    open()
    expect(screen.getByText('plain hint')).toBeTruthy()
    pick('research')
    expect(screen.getByText('research hint')).toBeTruthy()
    pick('Chrome')
    select('Model', 'sonnet')
    select('Effort', 'medium')
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    expect(screen.queryByRole('radiogroup', { name: 'Mode' })).toBeNull()
    unmount()
    render(view())
    open()
    expect(picks()).toEqual(kept)
    startChatMock.mockResolvedValueOnce({ ok: false })
    await start('Start research')
    open()
    expect(picks()).toEqual(kept)
    vi.useFakeTimers()
    await start('Start research')
    await act(() => vi.runAllTimersAsync())
    vi.useRealTimers()
    open()
    expect(picks()).toEqual(defaults)
    pick('research')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    open()
    expect(picks()).toEqual(defaults)
  })

  it('keeps a Start button after the popover is dismissed', async () => {
    render(<ChatLaunch cmd="chat" label="Chat" launch={launch} modes={['', '/research']} keep="test:outer" />)
    const outer = () => screen.queryByRole('button', { name: /^Start / })
    const dismiss = () => fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    expect(outer()).toBeNull()
    open()
    pick('research')
    select('Model', 'sonnet')
    dismiss()
    startChatMock.mockResolvedValueOnce({ ok: false })
    await start('Start research')
    expect(startChatMock).toHaveBeenCalledWith({ model: 'sonnet', effort: 'high' }, [])
    expect(screen.queryByRole('menu')).toBeNull()
    expect(outer()).not.toBeNull()
    open()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(outer()).toBeNull()
  })

  it('puts the picked mode into the arg and names it on Start', async () => {
    render(
      <ChatLaunch
        cmd="chat"
        argsOf={(m: string) => ({ text: (m + ' hi').trim() })}
        label="Chat"
        launch={launch}
        modes={['', '/research']}
        browser="none"
      />,
    )
    open()
    expect(checked('Mode')).toEqual(['Chat'])
    pick('research')
    expect(checked('Mode')).toEqual(['research'])
    await start('Start research')
    expect(startChatMock).toHaveBeenCalledWith(
      { text: '/research hi', model: 'opus', effort: 'high', browser: 'none' },
      [],
    )
  })

  it('sends the typed name, trimmed, as the arg and only the browsers asked for', async () => {
    const field = { label: 'Branch', placeholder: 'generated' }
    render(
      <ChatLaunch
        cmd="worktree-chat"
        label="Chat"
        launch={launch}
        browser="none"
        browsers={['none', 'cmux']}
        name={field}
      />,
    )
    open()
    expect(screen.queryByRole('radio', { name: 'Chrome' })).toBeNull()
    expect(checked('Browser')).toEqual(['None'])
    const box = screen.getByRole<HTMLInputElement>('textbox', { name: 'Branch' })
    expect(box.placeholder).toBe('generated')
    fireEvent.change(box, { target: { value: '  feat/x ' } })
    pick('cmux browser')
    await start()
    expect(runMock).toHaveBeenCalledWith('worktree-chat', {
      branch: 'feat/x',
      model: 'opus',
      effort: 'high',
      browser: 'cmux',
    })
  })

  it('sends no arg for an empty name and forgets the typed one on reopen', async () => {
    const field = { label: 'Branch', placeholder: 'generated' }
    render(<ChatLaunch cmd="worktree-chat" label="Chat" launch={launch} browser="none" name={field} />)
    open()
    fireEvent.change(screen.getByRole('textbox', { name: 'Branch' }), { target: { value: 'feat/y' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    open()
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Branch' }).value).toBe('')
    await start()
    expect(runMock).toHaveBeenCalledWith('worktree-chat', {
      branch: '',
      model: 'opus',
      effort: 'high',
      browser: 'none',
    })
  })

  it('sends the picked repos, in list order, then the branch, and waits for a repo', async () => {
    const field = { label: 'Branch', placeholder: 'generated' }
    render(
      <ChatLaunch cmd="repos-chat" label="Chat" launch={launch} repos={['a/core', 'b/lesson', 'pay']} name={field} />,
    )
    open()
    const go = screen.getByRole<HTMLButtonElement>('button', { name: 'Start' })
    expect(go.disabled).toBe(true)
    expect(go.title).toBe('Pick a repo first')
    fireEvent.click(screen.getByRole('checkbox', { name: 'pay' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'a/core' }))
    expect(go.disabled).toBe(false)
    fireEvent.change(screen.getByRole('textbox', { name: 'Branch' }), { target: { value: ' feat/z ' } })
    await start()
    expect(runMock).toHaveBeenCalledWith('repos-chat', {
      repos: ['a/core', 'pay'],
      branch: 'feat/z',
      model: 'opus',
      effort: 'high',
    })
  })

  it('sends only the repos for an empty branch and forgets the pick on reopen', async () => {
    render(<ChatLaunch cmd="repos-chat" label="Chat" launch={launch} repos={['a/core', 'pay']} />)
    open()
    fireEvent.click(screen.getByRole('checkbox', { name: 'pay' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    open()
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'pay' }).checked).toBe(false)
    fireEvent.click(screen.getByRole('checkbox', { name: 'a/core' }))
    await start()
    expect(runMock).toHaveBeenCalledWith('repos-chat', { repos: ['a/core'], model: 'opus', effort: 'high' })
  })

  it('shows Fresh start and no Conversation choice without an old conversation', async () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'c1' }} label="Chat" launch={launch} />)
    open()
    expect(screen.queryByRole('radiogroup', { name: 'Conversation' })).toBeNull()
    expect(screen.getByText('Fresh start')).toBeTruthy()
    await start()
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'c1', model: 'opus', effort: 'high' })
  })

  it('draws a Conversation choice with Continue checked and no Fresh start line', () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'c2' }} label="Chat" launch={launch} resume />)
    open()
    expect(
      within(screen.getByRole('radiogroup', { name: 'Conversation' }))
        .getAllByRole('radio')
        .map(r => r.textContent),
    ).toEqual(['Continue', 'Fresh'])
    expect(checked('Conversation')).toEqual(['Continue'])
    expect(screen.queryByText('Fresh start')).toBeNull()
  })

  it('starts without session=new while Continue is checked', async () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'c2' }} label="Chat" launch={launch} resume />)
    open()
    await start()
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'c2', model: 'opus', effort: 'high' })
  })

  it('starts a new conversation with Fresh picked', async () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'c3' }} label="Chat" launch={launch} resume />)
    open()
    pick('Fresh')
    expect(checked('Conversation')).toEqual(['Fresh'])
    await start()
    expect(runMock).toHaveBeenCalledWith('agent-chat', { name: 'c3', model: 'opus', effort: 'high', session: 'new' })
  })

  it('checks Continue again when the popover opens again', () => {
    render(<ChatLaunch cmd="agent-chat" args={{ name: 'c4' }} label="Chat" launch={launch} resume />)
    open()
    pick('Fresh')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    open()
    expect(checked('Conversation')).toEqual(['Continue'])
  })

  it('opens nothing while inert and gives the reason', () => {
    render(<ChatLaunch cmd="chat" label="Chat" launch={launch} inert title="Stop the planner first" />)
    expect(trigger().getAttribute('title')).toBe('Stop the planner first')
    open()
    expect(screen.queryByText('Starts with')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
  })

  it('anchor hides the trigger and opens only through open', () => {
    const { rerender } = render(<ChatLaunch cmd="chat" label="Chat" launch={launch} anchor />)
    const t = screen.getByText('Chat', { selector: 'button' })
    expect(t.getAttribute('aria-hidden')).toBe('true')
    expect(t.getAttribute('tabindex')).toBe('-1')
    expect(screen.queryByText('Starts with')).toBeNull()
    rerender(<ChatLaunch cmd="chat" label="Chat" launch={launch} anchor open />)
    expect(screen.getByText('Starts with')).toBeTruthy()
  })

  describe('in Bridge', () => {
    beforeEach(() => {
      vi.stubGlobal('innerWidth', 1280)
      return () => vi.unstubAllGlobals()
    })
    const press = (code: string) => fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code })
    const at = () => document.activeElement?.textContent

    it('is worked by keyboard', async () => {
      const view = (shown: boolean) => (
        <>
          <button type="button">Row</button>
          <ChatLaunch
            cmd="agent-chat"
            args={{ name: 'c5' }}
            label="Chat"
            launch={launch}
            resume
            open={shown}
            onOpenChange={toggled}
          />
        </>
      )
      const toggled = vi.fn((on: boolean) => rerender(view(on)))
      const { rerender } = render(view(false))
      const row = screen.getByRole('button', { name: 'Row' })
      row.focus()
      rerender(view(true))
      await waitFor(() => expect(at()).toBe('Start'))
      press('Escape')
      await waitFor(() => expect(document.activeElement).toBe(row))
      expect(screen.queryByRole('menu')).toBeNull()

      rerender(view(true))
      await waitFor(() => expect(at()).toBe('Start'))
      press('ArrowLeft')
      expect(at()).toBe('Cancel')
      press('ArrowRight')
      expect(at()).toBe('Start')
      press('ArrowUp')
      press('ArrowRight')
      expect(checked('Effort')).toEqual(['xhigh'])
      press('ArrowDown')
      expect(at()).toBe('Start')
      press('ArrowUp')
      press('ArrowUp')
      press('ArrowUp')
      press('ArrowRight')
      expect(checked('Conversation')).toEqual(['Fresh'])
      await act(async () => void press('Enter'))
      expect(runMock).toHaveBeenCalledWith('agent-chat', {
        name: 'c5',
        model: 'opus',
        effort: 'xhigh',
        session: 'new',
      })
    })

    it('draws the panel in place with inline', () => {
      const view = (inert: boolean) => (
        <ChatLaunch
          inline
          cmd="chat"
          label="Chat"
          launch={launch}
          browser="none"
          modes={['', '/research']}
          inert={inert}
          title="patrol stopping"
        />
      )
      const { rerender } = render(view(true))
      const go = screen.getByRole('button', { name: 'Start Chat' })
      expect(screen.getAllByRole('button')).toEqual([go])
      expect(screen.queryByRole('radiogroup', { name: 'Mode' })).toBeNull()
      expect([go.getAttribute('aria-disabled'), go.title]).toEqual(['true', 'patrol stopping'])
      fireEvent.click(go)
      expect(startChatMock).not.toHaveBeenCalled()
      rerender(view(false))
      expect(go.getAttribute('aria-disabled')).toBeNull()
    })
  })
})

describe('ChatLaunchPanel', () => {
  it('renders on its own with the facts, the full skills, the bound and the files', () => {
    const noop = vi.fn()
    render(
      <ChatLaunchPanel
        launch={launch}
        modes={['', '/task-new']}
        mode=""
        onMode={noop}
        browser="cmux"
        onBrowser={noop}
        model="opus"
        effort="high"
        onModel={noop}
        onEffort={noop}
        files={['_work/K-1/task.md']}
        onCancel={noop}
        onStart={noop}
      />,
    )
    expect(checked('Mode')).toEqual(['Chat'])
    expect(checked('Browser')).toEqual(['cmux browser'])
    expect(screen.getByText('Model · Effort')).toBeTruthy()
    expect(screen.getByText(/floor medium, ceiling xhigh/)).toBeTruthy()
    expect(screen.getByText('research, incident, rollout-check, task-new, task-start, chat-done')).toBeTruthy()
    expect(screen.getByText('_work/K-1/task.md')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    expect(noop).toHaveBeenCalled()
  })
})
